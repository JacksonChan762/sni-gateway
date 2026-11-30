package accesscontrol

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const controlDCooldown = 5 * time.Second
const maxControlDResponse = 4 << 20

var (
	ErrControlDBusy     = errors.New("Control D check is busy or rate-limited")
	ErrControlDToken    = errors.New("configure a read-only Control D token on the server")
	ErrControlDDisabled = errors.New("enable Control D diagnostics and select endpoints first")
)

type Device struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type ControlDStatus struct {
	State           string     `json:"state"`
	TokenConfigured bool       `json:"token_configured"`
	LastSuccessful  *time.Time `json:"last_successful_sync"`
	Next            *time.Time `json:"next_scheduled_sync"`
	FailedEndpoints int        `json:"failed_endpoints"`
	Error           string     `json:"error,omitempty"`
}

type endpointCheck struct {
	lastSuccess time.Time
	next        time.Time
	failures    int
	error       string
}

// ControlD performs read-only diagnostics. Known IP records are never used as
// grants: the provider's public schema does not prove authorization or freshness.
type ControlD struct {
	manager *Manager
	token   string
	base    string
	client  *http.Client

	mu        sync.Mutex
	busy      bool
	available time.Time
	checks    map[string]endpointCheck
}

func NewControlD(manager *Manager, token string) *ControlD {
	return &ControlD{
		manager: manager, token: strings.TrimSpace(token), base: "https://api.controld.com",
		client: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
		checks: make(map[string]endpointCheck),
	}
}

func (c *ControlD) Status() ControlDStatus {
	cfg := c.manager.ControlDConfig()
	status := ControlDStatus{State: "disabled", TokenConfigured: c.token != ""}
	if !cfg.Enabled {
		return status
	}
	status.State = "unverified"
	if c.token == "" {
		status.Error = ErrControlDToken.Error()
		return status
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	var last, next time.Time
	for _, id := range cfg.EndpointIDs {
		check := c.checks[id]
		if check.failures != 0 {
			status.FailedEndpoints++
			status.Error = check.error
		}
		if check.lastSuccess.After(last) {
			last = check.lastSuccess
		}
		due := check.next
		if due.Before(c.available) {
			due = c.available
		}
		if due.IsZero() {
			due = time.Now()
		}
		if next.IsZero() || due.Before(next) {
			next = due
		}
	}
	if !last.IsZero() {
		status.LastSuccessful = &last
	}
	if !next.IsZero() {
		status.Next = &next
	}
	return status
}

func (c *ControlD) Run(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_ = c.check(ctx, false)
		}
	}
}

func (c *ControlD) Devices(ctx context.Context) ([]Device, error) {
	cfg := c.manager.ControlDConfig()
	c.mu.Lock()
	err := c.startLocked()
	c.mu.Unlock()
	if err != nil {
		return nil, err
	}

	var result struct {
		Success bool `json:"success"`
		Body    struct {
			Devices *[]struct {
				ID   string `json:"PK"`
				Name string `json:"name"`
			} `json:"devices"`
		} `json:"body"`
	}
	retry, err := c.get(ctx, "/devices", cfg.Timeout, &result)
	c.mu.Lock()
	c.finishLocked(retry)
	c.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if !result.Success || result.Body.Devices == nil {
		return nil, errors.New("unexpected Control D devices response")
	}
	devices := make([]Device, 0, len(*result.Body.Devices))
	seen := make(map[string]bool)
	for _, row := range *result.Body.Devices {
		if !validEndpointID(row.ID) || seen[row.ID] {
			return nil, errors.New("unexpected Control D device identifier")
		}
		seen[row.ID] = true
		name := row.Name
		if strings.Contains(name, c.token) {
			name = ""
		}
		devices = append(devices, Device{ID: row.ID, Name: name})
	}
	return devices, nil
}

// Probe checks one selected endpoint immediately, sharing the scheduler's budget
// and honoring failed endpoint backoff.
func (c *ControlD) Probe(ctx context.Context) error { return c.check(ctx, true) }

func (c *ControlD) check(ctx context.Context, force bool) error {
	cfg := c.manager.ControlDConfig()
	c.mu.Lock()
	for id := range c.checks {
		if !slices.Contains(cfg.EndpointIDs, id) {
			delete(c.checks, id)
		}
	}
	if !cfg.Enabled || len(cfg.EndpointIDs) == 0 {
		clear(c.checks)
		c.mu.Unlock()
		return ErrControlDDisabled
	}
	now := time.Now()
	var id string
	var selected endpointCheck
	for _, candidate := range cfg.EndpointIDs {
		check := c.checks[candidate]
		if check.next.After(now) && (!force || check.failures != 0) {
			continue
		}
		if id == "" || check.next.Before(selected.next) {
			id, selected = candidate, check
		}
	}
	if id == "" {
		c.mu.Unlock()
		return ErrControlDBusy
	}
	if err := c.startLocked(); err != nil {
		c.mu.Unlock()
		return err
	}
	c.mu.Unlock()

	var response struct {
		Success *bool `json:"success"`
	}
	retry, err := c.get(ctx, "/access?"+url.Values{"device_id": {id}}.Encode(), cfg.Timeout, &response)
	if err == nil && (response.Success == nil || !*response.Success) {
		err = errors.New("unexpected Control D Known IPs response")
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.finishLocked(retry)
	now = time.Now()
	if err == nil {
		c.checks[id] = endpointCheck{lastSuccess: now, next: now.Add(time.Duration(cfg.Refresh) * time.Second)}
		return nil
	}
	selected.failures++
	selected.error = err.Error()
	backoff := min(30*time.Second<<min(selected.failures-1, 6), 30*time.Minute)
	jitter := time.Duration(rand.Int63n(int64(backoff/4) + 1))
	selected.next = now.Add(backoff + jitter)
	if retry.After(selected.next) {
		selected.next = retry
	}
	c.checks[id] = selected
	return err
}

func (c *ControlD) startLocked() error {
	if c.token == "" {
		return ErrControlDToken
	}
	now := time.Now()
	if c.busy || now.Before(c.available) {
		return ErrControlDBusy
	}
	c.busy = true
	c.available = now.Add(controlDCooldown)
	return nil
}

func (c *ControlD) finishLocked(retry time.Time) {
	c.busy = false
	if retry.After(c.available) {
		c.available = retry
	}
}

func (c *ControlD) get(ctx context.Context, path string, timeout int, result any) (time.Time, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return time.Time{}, errors.New("could not start Control D request")
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	res, err := c.client.Do(req)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return time.Time{}, errors.New("Control D request timed out")
		}
		return time.Time{}, errors.New("Control D request failed")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		var retry time.Time
		switch res.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			retry = time.Now().Add(5 * time.Minute)
		case http.StatusTooManyRequests, http.StatusServiceUnavailable:
			retry = parseRetryAfter(res.Header.Get("Retry-After"), time.Now())
			if retry.IsZero() {
				retry = time.Now().Add(60 * time.Second)
			}
		}
		return retry, fmt.Errorf("Control D returned HTTP %d", res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxControlDResponse+1))
	if err != nil || len(body) > maxControlDResponse || json.Unmarshal(body, result) != nil {
		return time.Time{}, errors.New("invalid or oversized Control D response")
	}
	return time.Time{}, nil
}

func parseRetryAfter(value string, now time.Time) time.Time {
	if sec, err := strconv.ParseInt(value, 10, 64); err == nil && sec >= 0 && sec <= (1<<63-1)/int64(time.Second) {
		return now.Add(time.Duration(sec) * time.Second)
	}
	retry, _ := http.ParseTime(value)
	return retry
}
