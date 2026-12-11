package api

import (
	"fmt"
	"runtime"
	"runtime/metrics"
	"sni-gateway/internal/db"
	"sni-gateway/internal/services"
	"sort"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
)

func (s *Server) SetMonitor(m *services.ExitMonitor) { s.monitor = m }

// Prometheus text exposition on the authenticated admin listener only.
func (s *Server) metrics(c *fiber.Ctx) error {
	var b strings.Builder
	metric := func(name, kind string, value any) {
		fmt.Fprintf(&b, "# TYPE sni_%s %s\nsni_%s %v\n", name, kind, name, value)
	}
	stats := s.ingress.TLSStats()
	access := s.ingress.AccessStats()
	up, down, failovers := s.ingress.Traffic()
	metric("tls_active", "gauge", stats.Active)
	metric("tls_limit", "gauge", stats.Limit)
	metric("tls_rejected_total", "counter", stats.Rejected)
	metric("access_allowed_total", "counter", access.Allowed)
	metric("access_denied_total", "counter", access.Denied)
	metric("exit_dial_failures_total", "counter", access.ExitDialFailures)
	metric("failovers_total", "counter", failovers)
	metric("client_bytes_read_total", "counter", up)
	metric("client_bytes_written_total", "counter", down)
	metric("goroutines", "gauge", runtime.NumGoroutine())
	samples := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}, {Name: "/memory/classes/total:bytes"}, {Name: "/memory/classes/heap/released:bytes"}}
	metrics.Read(samples)
	metric("heap_bytes", "gauge", samples[0].Value.Uint64())
	metric("go_memory_bytes", "gauge", samples[1].Value.Uint64()-samples[2].Value.Uint64())
	if cpu, ok := processCPU(); ok {
		metric("process_cpu_seconds_total", "counter", cpu)
	}
	if pool, err := db.DB.DB(); err == nil {
		state := pool.Stats()
		metric("db_in_use", "gauge", state.InUse)
		metric("db_max_open", "gauge", state.MaxOpenConnections)
		metric("db_wait_total", "counter", state.WaitCount)
		metric("db_wait_seconds_total", "counter", state.WaitDuration.Seconds())
	}
	if s.catalog != nil {
		hits, misses, failures := s.catalog.Stats()
		metric("catalog_cache_hits_total", "counter", hits)
		metric("catalog_cache_misses_total", "counter", misses)
		metric("catalog_cache_errors_total", "counter", failures)
	}
	if s.monitor != nil {
		results := s.monitor.Results()
		names := make([]string, 0, len(results))
		for key := range results {
			names = append(names, key)
		}
		sort.Strings(names)
		for _, key := range names {
			r := results[key]
			ok := 0
			if r.Healthy {
				ok = 1
			}
			fmt.Fprintf(&b, "sni_exit_probe_success{exit=%q} %d\nsni_exit_probe_seconds{exit=%q} %g\nsni_exit_probe_age_seconds{exit=%q} %g\n", key, ok, key, r.Duration.Seconds(), key, time.Since(r.Checked).Seconds())
		}
	}
	c.Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	return c.SendString(b.String())
}
