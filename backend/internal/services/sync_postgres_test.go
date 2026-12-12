package services

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"sni-gateway/internal/db"
	"sni-gateway/internal/models"
)

// Run the download, diff, SQL transaction, snapshot and rollback paths against
// one session of temporary tables. Avoid migrations or writes to public tables.
func TestIsolatedSyncPostgres(t *testing.T) {
	dsn := os.Getenv("SNI_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	database, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	defer pool.Close()
	old := db.DB
	db.DB = database
	defer func() { db.DB = old }()
	exec := func(query string, args ...any) {
		t.Helper()
		if err := database.Exec(query, args...).Error; err != nil {
			t.Fatal(err)
		}
	}
	exec("CREATE TEMP TABLE exits(id bigint primary key,name text,enabled bool,runtime text,protocol text,provider text,config_json jsonb)")
	exec("CREATE TEMP TABLE subscriptions(id bigint primary key,enabled bool,url text,exit_id bigint,updated_at timestamptz,last_error text,last_sync_at timestamptz,last_sync_status text)")
	exec("CREATE TEMP TABLE rules(id bigserial primary key,pattern text,type text,exit_id bigint,priority int,source text,sub_id bigint,enabled bool,created_at timestamptz,updated_at timestamptz,folder_id bigint)")
	exec("CREATE TEMP TABLE publish_histories(id bigserial primary key,created_at timestamptz,version text,status text,message text,config text)")
	exec("CREATE TEMP TABLE exit_runtime_events(id bigint primary key,created_at timestamptz)")
	exec("INSERT INTO exits VALUES (1,'west',true,'sing-box','wireguard','custom',?::jsonb)", `{"wireguard_private_key":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=","wireguard_public_key":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=","wireguard_endpoint_ip":"203.0.113.10","wireguard_endpoint_port":"51820","wireguard_addresses":"10.2.0.2/32","wireguard_dns":"9.9.9.9:5353","wireguard_allowed_ips":"0.0.0.0/0"}`)
	exec("INSERT INTO rules (pattern,type,exit_id,priority,source,enabled) VALUES ('live.example','exact',1,100,'manual',true)")
	var feed atomic.Value
	feed.Store("a.example\nb.example\nc.example")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(feed.Load().(string))) }))
	defer srv.Close()
	exec("INSERT INTO subscriptions (id,enabled,url,exit_id,updated_at) VALUES (1,true,?,1,now())", srv.URL)
	path := filepath.Join(t.TempDir(), "routes.json")
	p, err := NewRoutePublisher(path)
	if err != nil {
		t.Fatal(err)
	}
	config, err := p.Apply()
	if err != nil || strings.Contains(config, "private_key") {
		t.Fatalf("unexpected publication: %v", err)
	}
	if err := p.WithExitChange(1, func() error { t.Fatal("live exit changed"); return nil }); !errors.Is(err, ErrPublishedExit) {
		t.Fatal("live exit not protected", err)
	}
	exec("UPDATE exits SET enabled=false")
	if _, err := p.Apply(); err == nil || p.ExitName("live.example") != "west" {
		t.Fatal("published a disabled exit")
	}
	exec("UPDATE exits SET enabled=true")
	exec("UPDATE rules SET exit_id=NULL")
	if _, err := p.Preview(); err == nil {
		t.Fatal("unassigned rule passed validation")
	}
	exec("UPDATE rules SET exit_id=1")
	first, err := p.DraftTable()
	if err != nil {
		t.Fatal(err)
	}
	if second, err := p.DraftTable(); err != nil || first != second {
		t.Fatal("draft cache miss")
	}
	exec("UPDATE rules SET pattern='draft.example' WHERE source='manual'")
	p.InvalidatePending()
	draft, err := p.DraftTable()
	if err != nil || draft == first || draft.ExitName("draft.example") != "west" {
		t.Fatal("stale draft")
	}
	manager := NewSubscriptionManager(p)
	defer manager.Stop()
	if err := manager.SyncSubscription(1); err != nil {
		t.Fatal(err)
	}
	if p.ExitName("a.example") != "west" || p.ExitName("live.example") != "west" || p.ExitName("draft.example") != "" {
		t.Fatal("subscription published a draft or removed live route")
	}
	if pending, err := p.HasPendingChanges(); err != nil || !pending {
		t.Fatal("draft disappeared")
	}
	feed.Store("<html>unavailable</html>")
	if manager.SyncSubscription(1) == nil {
		t.Fatal("accepted bad response")
	}
	var count int64
	if err := database.Model(&models.Rule{}).Where("source='subscription'").Count(&count).Error; err != nil || count != 3 {
		t.Fatal("failed fetch removed rules")
	}
	feed.Store("d.example")
	var review *SyncReview
	if !errors.As(manager.SyncSubscription(1), &review) {
		t.Fatal("large removal did not require confirmation")
	}
	feed.Store("d.example\ne.example\nf.example")
	if err := manager.SyncConfirmed(1, review.Digest); err == nil || p.ExitName("a.example") != "west" {
		t.Fatal("a different feed bypassed digest confirmation")
	}
	feed.Store("d.example")
	if err := manager.SyncConfirmed(1, review.Digest); err != nil {
		t.Fatal(err)
	}
	if p.ExitName("a.example") != "" || p.ExitName("d.example") != "west" {
		t.Fatal("confirmed update missing")
	}
	if err := p.Rollback(); err != nil || p.ExitName("a.example") != "west" {
		t.Fatal("rollback failed")
	}
	if _, err := p.Apply(); err != nil {
		t.Fatal(err)
	}
	if pending, err := p.HasPendingChanges(); err != nil || pending {
		t.Fatal("unexpected pending revision")
	}
	// Disable/remove that subscription without publishing a second manual edit.
	exec("UPDATE rules SET pattern='later.example' WHERE source='manual'")
	exec("DELETE FROM rules WHERE source='subscription'")
	p.InvalidatePending()
	if err := p.ApplySubscription(1); err != nil || p.ExitName("d.example") != "" || p.ExitName("draft.example") != "west" || p.ExitName("later.example") != "" {
		t.Fatal("isolated removal failed", err)
	}
	reloaded, err := NewRoutePublisher(path)
	if err != nil || reloaded.ExitName("draft.example") != "west" {
		t.Fatal("persisted routes changed after restart")
	}
	if err := database.Model(&models.PublishHistory{}).Where("status='success' AND message LIKE 'Subscription %'").Count(&count).Error; err != nil || count != 3 {
		t.Fatalf("subscription history: %d, %v", count, err)
	}
	list, err := reloaded.Revisions()
	if err != nil || len(list) != 5 {
		t.Fatal("archive after restart", list, err)
	}
	oldest := list[4].ID
	exec("UPDATE exits SET name='renamed'")
	if err := reloaded.RollbackRevision(oldest); !errors.Is(err, ErrUnavailableRevision) {
		t.Fatal("restored renamed exit", err)
	}
	exec("UPDATE exits SET name='west'")
	if err := reloaded.RollbackRevision(oldest); err != nil || reloaded.ExitName("live.example") != "west" {
		t.Fatal("selected rollback", err)
	}
	if err := reloaded.RollbackRevision(oldest); !errors.Is(err, ErrUnavailableRevision) {
		t.Fatal("revision should have expired", err)
	}
	if err := reloaded.RollbackRevision("../routes"); !errors.Is(err, ErrUnavailableRevision) {
		t.Fatal("unexpected revision accepted", err)
	}
	manager.configGen = reloaded
	// Block an old download while settings change, then release it. Only the
	// new URL may supply rules, even if the first request finishes later.
	started, release := make(chan struct{}), make(chan struct{})
	oldFeed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-release:
			_, _ = w.Write([]byte("stale.example"))
		case <-r.Context().Done():
		}
	}))
	defer oldFeed.Close()
	defer oldFeed.CloseClientConnections()
	exec("UPDATE subscriptions SET url=?, updated_at=now()", oldFeed.URL)
	oldDone, newDone := make(chan error, 1), make(chan error, 1)
	go func() { oldDone <- manager.SyncSubscription(1) }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("old download did not start")
	}
	feed.Store("fresh.example")
	exec("UPDATE subscriptions SET url=?, updated_at=now()", srv.URL)
	go func() { newDone <- manager.SyncAfterEdit(1) }()
	close(release)
	if err := <-oldDone; err == nil {
		t.Fatal("stale download was committed")
	}
	if err := <-newDone; err != nil || reloaded.ExitName("fresh.example") != "west" || reloaded.ExitName("stale.example") != "" {
		t.Fatal("edit did not sync the new feed", err)
	}
	exec("TRUNCATE publish_histories")
	exec("INSERT INTO publish_histories (id,created_at) VALUES (1,now()-interval '10 days'),(2,now()-interval '8 days')")
	exec("INSERT INTO exit_runtime_events VALUES (1,now()-interval '10 days'),(2,now())")
	if err := db.PruneHistory(t.Context(), database, time.Now().AddDate(0, 0, -7)); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"publish_histories", "exit_runtime_events"} {
		var ids []int
		if err := database.Table(name).Pluck("id", &ids).Error; err != nil || len(ids) != 1 || ids[0] != 2 {
			t.Fatalf("retention %s %v %v", name, ids, err)
		}
	}
}

func TestEditedSubscriptionWaitsForOldJobAndCancels(t *testing.T) {
	sm := NewSubscriptionManager(nil)
	sm.active[1] = make(chan struct{})
	if sm.SyncSubscription(1) == nil {
		t.Fatal("duplicate scheduled job accepted")
	}
	done := make(chan error, 1)
	go func() { done <- sm.SyncAfterEdit(1) }()
	select {
	case <-done:
		t.Fatal("edit sync dropped while an old download was running")
	case <-time.After(25 * time.Millisecond):
	}
	sm.Stop()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("edit sync did not stop")
	}
}
