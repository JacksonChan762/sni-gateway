package catalogcache

import (
	"bytes"
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type sharedStub struct {
	value   []byte
	failure error
	reads   int
	writes  int
}

func (s *sharedStub) Get(ctx context.Context, key string) ([]byte, error) {
	s.reads++
	if _, ok := ctx.Deadline(); !ok {
		panic("missing deadline")
	}
	return bytes.Clone(s.value), s.failure
}

func (s *sharedStub) Set(ctx context.Context, key string, body []byte, ttl time.Duration) error {
	s.writes++
	if _, ok := ctx.Deadline(); !ok || ttl != lifetime {
		panic("expected bounded write with expiry")
	}
	s.value = bytes.Clone(body)
	return s.failure
}

const fixture = `{"source_commit":"abc","servers":[],"total":0}`

func TestLocalIsolationAndExpiry(t *testing.T) {
	cache := New(nil)
	now := time.Now()
	cache.now = func() time.Time { return now }
	q := Query{Kind: "servers", Revision: "abc", Search: "never-print-this"}
	if strings.Contains(q.key(), q.Search) {
		t.Fatal("query leaked into key")
	}
	body := []byte(fixture)
	cache.Put(t.Context(), q, body)
	body[0] = 'X'
	hit := cache.Get(t.Context(), q)
	if string(hit) != fixture {
		t.Fatal("write retained a mutable buffer")
	}
	hit[0] = 'Y'
	if string(cache.Get(t.Context(), q)) != fixture {
		t.Fatal("read shared a mutable buffer")
	}
	for _, change := range []func(*Query){
		func(q *Query) { q.Revision = "def" },
		func(q *Query) { q.Kind = "providers" },
		func(q *Query) { q.Provider = "a" },
		func(q *Query) { q.Protocol = "wireguard" },
		func(q *Query) { q.Country = "a" },
		func(q *Query) { q.Search = "b" },
		func(q *Query) { q.Offset++ },
		func(q *Query) { q.Limit++ },
	} {
		other := q
		change(&other)
		if cache.Get(t.Context(), other) != nil {
			t.Fatal("cross-query hit")
		}
	}
	now = now.Add(lifetime)
	if cache.Get(t.Context(), q) != nil {
		t.Fatal("expired value")
	}
}

func TestSharedFailureAndRecovery(t *testing.T) {
	stub := &sharedStub{failure: errors.New("offline")}
	cache := New(stub)
	now := time.Now()
	cache.now = func() time.Time { return now }
	q := Query{Kind: "servers", Revision: "abc"}
	if cache.Get(t.Context(), q) != nil || cache.Get(t.Context(), q) != nil || stub.reads != 1 {
		t.Fatal("failed reads must open a cooldown")
	}
	cache.Put(t.Context(), q, []byte(fixture))
	if stub.writes != 0 || string(cache.Get(t.Context(), q)) != fixture {
		t.Fatal("local fill failed")
	}
	now = now.Add(cooldown)
	q.Offset++
	cache.Put(t.Context(), q, []byte(fixture))
	if stub.writes != 1 || string(cache.Get(t.Context(), q)) != fixture {
		t.Fatal("local response lost on failed write")
	}
	stub.failure = nil
	now = now.Add(lifetime)
	if string(cache.Get(t.Context(), q)) != fixture || stub.reads != 2 {
		t.Fatal("shared tier did not recover")
	}
	if hits, misses, failures := cache.Stats(); hits != 3 || misses != 2 || failures != 2 {
		t.Fatal(hits, misses, failures)
	}
	for _, bad := range []string{"?", `{"source_commit":"abc","providers":[]}`, strings.Replace(fixture, "abc", "old", 1), strings.Repeat("a", maxValue+1)} {
		stub.value = []byte(bad)
		if New(stub).Get(t.Context(), q) != nil {
			t.Fatal("accepted invalid entry")
		}
	}
}

func TestConcurrentBounds(t *testing.T) {
	cache := New(nil)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			for n := range 80 {
				q := Query{Kind: "servers", Revision: "abc", Search: strconv.Itoa(i*80 + n)}
				cache.Put(t.Context(), q, []byte(fixture))
				cache.Get(t.Context(), q)
			}
		})
	}
	wg.Wait()
	if len(cache.items) != maxEntries {
		t.Fatal("entry bound not enforced")
	}
	for i := range 24 {
		q := Query{Kind: "servers", Revision: "abc", Offset: i}
		cache.Put(t.Context(), q, []byte(fixture+strings.Repeat(" ", maxValue-len(fixture))))
	}
	if cache.used > maxBytes || cache.used == 0 {
		t.Fatal("byte budget", cache.used)
	}
}
