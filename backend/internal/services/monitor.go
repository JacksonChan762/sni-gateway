package services

import (
	"context"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"sni-gateway/internal/db"
	"sni-gateway/internal/models"
)

type MonitorOptions struct {
	Interval      time.Duration
	Recover       bool
	Backup        map[string]string
	RetentionDays int
}

func LoadMonitorOptions() (MonitorOptions, error) {
	o := MonitorOptions{Backup: make(map[string]string)}
	if raw := os.Getenv("HISTORY_RETENTION_DAYS"); raw != "" {
		days, err := strconv.Atoi(raw)
		if err != nil || days < 0 || days > 36500 {
			return o, fmt.Errorf("invalid HISTORY_RETENTION_DAYS")
		}
		o.RetentionDays = days
	}
	if raw := os.Getenv("EXIT_HEALTH_INTERVAL"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d < 0 || (d > 0 && d < 30*time.Second) {
			return o, fmt.Errorf("EXIT_HEALTH_INTERVAL must be 0 or at least 30s")
		}
		o.Interval = d
	}
	if raw := os.Getenv("EXIT_AUTO_RECOVER"); raw != "" {
		v, err := strconv.ParseBool(raw)
		if err != nil {
			return o, fmt.Errorf("invalid EXIT_AUTO_RECOVER")
		}
		o.Recover = v
	}
	if raw := strings.TrimSpace(os.Getenv("EXIT_FAILOVER")); raw != "" {
		for _, pair := range strings.Split(raw, ",") {
			from, to, ok := strings.Cut(pair, "=")
			from, to = strings.TrimSpace(from), strings.TrimSpace(to)
			if !ok || from == "" || to == "" || from == to || o.Backup[from] != "" || strings.Contains(to, "=") {
				return o, fmt.Errorf("invalid EXIT_FAILOVER mapping")
			}
			o.Backup[from] = to
		}
	}
	if (o.Recover || len(o.Backup) > 0) && o.Interval == 0 {
		return o, fmt.Errorf("set EXIT_HEALTH_INTERVAL to enable recovery or failover")
	}
	return o, nil
}

type ProbeResult struct {
	ID                 uint
	Healthy            bool
	Checked            time.Time
	Duration           time.Duration
	Failures, Attempts int
	RetryAt            time.Time
}

func (r *ProbeResult) record(ok bool, now time.Time, duration time.Duration, recoverEnabled bool) bool {
	r.Healthy, r.Checked, r.Duration = ok, now, duration
	if ok {
		r.Failures, r.Attempts, r.RetryAt = 0, 0, time.Time{}
		return false
	}
	r.Failures++
	if !recoverEnabled || r.Failures < 3 || now.Before(r.RetryAt) {
		return false
	}
	return true
}

func (r *ProbeResult) attempted(now time.Time) {
	r.RetryAt = now.Add(min(30*time.Minute, time.Minute<<min(r.Attempts, 5)))
	r.Attempts++
	r.Failures = 0
}

type ExitMonitor struct {
	opts      MonitorOptions
	manager   *ExitManager
	published func(string) bool
	mu        sync.RWMutex
	results   map[string]ProbeResult
}

func NewExitMonitor(o MonitorOptions, em *ExitManager, published func(string) bool) *ExitMonitor {
	m := &ExitMonitor{opts: o, manager: em, published: published, results: make(map[string]ProbeResult)}
	if em != nil {
		em.invalidateProbe = m.invalidate
	}
	return m
}

func (m *ExitMonitor) invalidate(id uint) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for name, r := range m.results {
		if r.ID == id {
			delete(m.results, name)
		}
	}
}

func (m *ExitMonitor) Results() map[string]ProbeResult {
	m.mu.RLock()
	defer m.mu.RUnlock()
	copy := make(map[string]ProbeResult, len(m.results))
	for name, r := range m.results {
		copy[name] = r
	}
	return copy
}

func (m *ExitMonitor) Backup(primary string) string {
	name := m.opts.Backup[primary]
	if name == "" || !m.published(name) {
		return ""
	}
	m.mu.RLock()
	r := m.results[name]
	m.mu.RUnlock()
	if r.Healthy && time.Since(r.Checked) <= 2*m.opts.Interval {
		return name
	}
	return ""
}

func (m *ExitMonitor) Run(ctx context.Context) {
	if m.opts.Interval == 0 {
		return
	}
	ticker := time.NewTicker(m.opts.Interval)
	defer ticker.Stop()
	for {
		if err := m.scan(ctx); err != nil && ctx.Err() == nil {
			log.Printf("VPN probe scan: %v", err)
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return
		}
	}
}

func (m *ExitMonitor) scan(ctx context.Context) error {
	var exits []models.Exit
	if err := db.DB.WithContext(ctx).Select("id", "name", "runtime", "updated_at").Where("enabled AND status IN ? AND runtime IN ?", []string{"running", "unhealthy"}, []string{"sing-box", "gluetun"}).Find(&exits).Error; err != nil {
		return err
	}
	active := make(map[string]uint, len(exits))
	for _, e := range exits {
		active[e.Name] = e.ID
	}
	m.mu.Lock()
	for name, r := range m.results {
		if active[name] != r.ID {
			delete(m.results, name)
		}
	}
	m.mu.Unlock()

	slots := make(chan struct{}, 4)
	var workers sync.WaitGroup
	defer workers.Wait()
	for _, e := range exits {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			return ctx.Err()
		}
		workers.Go(func() { defer func() { <-slots }(); m.check(ctx, e) })
	}
	return nil
}

func (m *ExitMonitor) check(ctx context.Context, e models.Exit) {
	m.mu.RLock()
	result := m.results[e.Name]
	m.mu.RUnlock()
	if result.ID != e.ID {
		result = ProbeResult{ID: e.ID}
	}
	start := time.Now()
	ip, err := probeSingBoxPublicIPContext(ctx, e.Name)
	if err != nil && ctx.Err() == nil {
		ip, err = probeViaExit(ctx, e.Name, "checkip.amazonaws.com")
	}
	if ctx.Err() != nil {
		return
	}
	// Recheck identity under the lifecycle lock. Never restart an exit stopped,
	// renamed or edited while a probe was in flight.
	em := m.manager
	unlock, ok := em.tryLockExit(e.ID)
	if !ok {
		return
	}
	defer unlock()
	var current models.Exit
	if db.DB.WithContext(ctx).Where("id = ? AND name = ? AND enabled AND updated_at = ? AND status IN ?", e.ID, e.Name, e.UpdatedAt, []string{"running", "unhealthy"}).First(&current).Error != nil {
		return
	}
	restart := result.record(err == nil, time.Now(), time.Since(start), m.opts.Recover)
	m.mu.Lock()
	m.results[e.Name] = result
	m.mu.Unlock()
	if !m.opts.Recover {
		return
	}
	if restart && em.docker != nil {
		recovery, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		err = em.recoverRuntime(recovery, current, func() {
			result.attempted(time.Now())
			m.mu.Lock()
			m.results[e.Name] = result
			m.mu.Unlock()
		})
		if err == nil {
			ip, err = probeProviderPublicIPFor(recovery, current.Name, 25*time.Second)
		}
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			em.logEventContext(ctx, e.ID, "health_recovery", "failed", "VPN unavailable after recovery attempt")
		} else {
			em.logEventContext(ctx, e.ID, "health_recovery", "success", "VPN probe succeeded after restart")
			result.record(true, time.Now(), time.Since(start), false)
			m.mu.Lock()
			m.results[e.Name] = result
			m.mu.Unlock()
		}
	}
	if err == nil && (current.Status != "running" || current.PublicIP != ip) {
		em.saveDDNSStatus(ctx, current, "running", ip)
	}
	if err != nil && (restart || result.Failures >= 3) && current.Status == "running" {
		em.saveDDNSStatus(ctx, current, "unhealthy", "")
	}
}

func (em *ExitManager) recoverRuntime(ctx context.Context, e models.Exit, attempted func()) error {
	names := []string{"singbox-" + e.Name}
	if e.Runtime == "gluetun" {
		names = append([]string{"gluetun-" + e.Name}, names...)
	}
	for _, name := range names {
		state, err := em.docker.GetContainerStatus(ctx, name)
		if err != nil {
			return err
		}
		if state != "running" {
			return fmt.Errorf("runtime is not running")
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	attempted()
	for _, name := range names {
		if err := em.docker.RestartContainer(ctx, name); err != nil {
			return err
		}
		if err := em.docker.WaitForContainerRunning(ctx, name); err != nil {
			return err
		}
	}
	return nil
}
