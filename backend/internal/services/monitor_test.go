package services

import (
	"fmt"
	"sni-gateway/internal/models"
	"testing"
	"time"
)

func TestProbeBackoff(t *testing.T) {
	now := time.Now()
	var r ProbeResult
	for i := 0; i < 2; i++ {
		if r.record(false, now, 0, true) {
			t.Fatal("premature restart")
		}
	}
	if !r.record(false, now, 0, true) || r.Attempts != 0 || !r.RetryAt.IsZero() {
		t.Fatal("skipped recovery consumed a retry")
	}
	r.attempted(now)
	if r.RetryAt != now.Add(time.Minute) {
		t.Fatal("first attempt")
	}
	for i := 0; i < 5; i++ {
		if r.record(false, now, 0, true) {
			t.Fatal("ignored cooldown")
		}
	}
	if !r.record(false, r.RetryAt, 0, true) {
		t.Fatal("restart not due")
	}
	r.attempted(r.RetryAt)
	if r.RetryAt != now.Add(3*time.Minute) {
		t.Fatal("backoff")
	}
	if r.record(true, now, 0, true) || r.Attempts != 0 || !r.RetryAt.IsZero() {
		t.Fatal("successful probe did not reset")
	}
	m := NewExitMonitor(MonitorOptions{Backup: map[string]string{"a": "b"}, Interval: time.Minute}, nil, func(name string) bool { return name == "b" })
	if m.Backup("a") != "" {
		t.Fatal("unprobed backup")
	}
	m.results["b"] = r
	if m.Backup("a") != "b" {
		t.Fatal("healthy backup")
	}
	m.invalidate(r.ID)
	if m.Backup("a") != "" {
		t.Fatal("removed runtime is still eligible")
	}
	r.Checked = now.Add(-3 * time.Minute)
	m.results["b"] = r
	if m.Backup("a") != "" {
		t.Fatal("stale backup")
	}
}

func BenchmarkPublishedLookup(b *testing.B) {
	id := uint(1)
	for _, count := range []int{1000, 50000, 200000} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			rules := make([]models.Rule, count)
			for i := range rules {
				rules[i] = models.Rule{ID: uint(i + 1), Type: "suffix", Pattern: fmt.Sprintf("site%d.example", i), Enabled: true, ExitID: &id}
			}
			table, err := NewRoutingTable(rules, []models.Exit{{ID: id, Enabled: true, Name: "west"}})
			if err != nil {
				b.Fatal(err)
			}
			host := fmt.Sprintf("api.site%d.example", count-1)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if table.ExitName(host) != "west" {
					b.Fatal("incorrect route")
				}
			}
		})
	}
}
