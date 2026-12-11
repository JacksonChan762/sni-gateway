// Package catalogcache stores disposable responses from the public VPN server
// directory. It never participates in routing, authorization or exit selection.
package catalogcache

import (
	"bytes"
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

const (
	maxEntries = 128
	maxBytes   = 4 << 20
	maxValue   = 256 << 10
	lifetime   = 5 * time.Minute
	timeout    = 50 * time.Millisecond
	cooldown   = 30 * time.Second
)

// Shared is the optional second tier. A missing key returns nil, nil.
// Implementations must be concurrency safe, honor context deadlines, set TTL
// atomically with the value and never retain the caller's mutable buffer.
type Shared interface {
	Get(context.Context, string) ([]byte, error)
	Set(context.Context, string, []byte, time.Duration) error
}

// Query contains only fields that affect the response. No raw URL or headers.
type Query struct {
	Kind, Revision, Provider, Protocol, Country, Search string
	Offset, Limit                                       int
}

func (q Query) key() string {
	// Length prefixes avoid ambiguous concatenation or invalid UTF-8 folding.
	h := sha256.New()
	for _, s := range []string{q.Revision, q.Provider, q.Protocol, q.Country, q.Search, strconv.Itoa(q.Offset), strconv.Itoa(q.Limit)} {
		h.Write([]byte(strconv.Itoa(len(s))))
		h.Write([]byte{':'})
		h.Write([]byte(s))
	}
	return "sni:catalog:v1:" + q.Kind + ":" + hex.EncodeToString(h.Sum(nil))
}

type entry struct {
	key     string
	body    []byte
	expires time.Time
}

type Cache struct {
	mu         sync.Mutex
	items      map[string]*list.Element
	order      list.List
	used       int
	shared     Shared
	retryAfter atomic.Int64
	now        func() time.Time
	hits       atomic.Uint64
	misses     atomic.Uint64
	failures   atomic.Uint64
}

func New(shared Shared) *Cache {
	return &Cache{items: make(map[string]*list.Element), shared: shared, now: time.Now}
}

func (c *Cache) Stats() (hits, misses, failures uint64) {
	return c.hits.Load(), c.misses.Load(), c.failures.Load()
}

func (c *Cache) remove(e *list.Element) {
	item := c.order.Remove(e).(entry)
	c.used -= len(item.body)
	delete(c.items, item.key)
}

func (c *Cache) local(key string) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e := c.items[key]; e != nil {
		item := e.Value.(entry)
		if c.now().Before(item.expires) {
			c.order.MoveToFront(e)
			return bytes.Clone(item.body)
		}
		c.remove(e)
	}
	return nil
}

func (c *Cache) remember(key string, body []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if old := c.items[key]; old != nil {
		c.remove(old)
	}
	for len(c.items) >= maxEntries || c.used+len(body) > maxBytes {
		c.remove(c.order.Back())
	}
	c.items[key] = c.order.PushFront(entry{key, bytes.Clone(body), c.now().Add(lifetime)})
	c.used += len(body)
}

func (c *Cache) available() bool {
	return c.shared != nil && c.now().UnixNano() >= c.retryAfter.Load()
}

func (c *Cache) pause() {
	c.failures.Add(1)
	c.retryAfter.Store(c.now().Add(cooldown).UnixNano())
}

// Reject stale revisions, invalid JSON and cross-endpoint values. The shared
// store must be private and trusted, just like the catalog file on disk.
func valid(q Query, body []byte) bool {
	if len(body) == 0 || len(body) > maxValue || q.Revision == "" {
		return false
	}
	var header struct {
		Commit    string          `json:"source_commit"`
		Providers json.RawMessage `json:"providers"`
		Countries json.RawMessage `json:"countries"`
		Cities    json.RawMessage `json:"cities"`
		Servers   json.RawMessage `json:"servers"`
		Total     *int            `json:"total"`
	}
	if json.Unmarshal(body, &header) != nil || header.Commit != q.Revision {
		return false
	}
	array := func(raw json.RawMessage) bool { return len(raw) > 0 && raw[0] == '[' }
	switch q.Kind {
	case "providers":
		return array(header.Providers)
	case "locations":
		return array(header.Countries) && array(header.Cities)
	case "servers":
		return array(header.Servers) && header.Total != nil && *header.Total >= 0
	}
	return false
}

func (c *Cache) Get(ctx context.Context, q Query) []byte {
	key := q.key()
	if body := c.local(key); body != nil {
		c.hits.Add(1)
		return body
	}
	if c.available() && ctx.Err() == nil {
		op, cancel := context.WithTimeout(ctx, timeout)
		body, err := c.shared.Get(op, key)
		cancel()
		if err != nil {
			if ctx.Err() == nil {
				c.pause()
			}
		} else if valid(q, body) {
			c.remember(key, body)
			c.hits.Add(1)
			return body
		}
	}
	c.misses.Add(1)
	return nil
}

func (c *Cache) Put(ctx context.Context, q Query, body []byte) {
	if !valid(q, body) {
		return
	}
	key := q.key()
	c.remember(key, body)
	if c.available() && ctx.Err() == nil {
		op, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		if err := c.shared.Set(op, key, bytes.Clone(body), lifetime); err != nil && ctx.Err() == nil {
			c.pause()
		}
	}
}
