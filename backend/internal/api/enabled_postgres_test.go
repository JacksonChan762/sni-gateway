package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sni-gateway/internal/db"
	"sni-gateway/internal/models"
	"sni-gateway/internal/services"

	"github.com/gofiber/fiber/v2"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestDisabledCreatesAndSavedSubscription(t *testing.T) {
	dsn := os.Getenv("SNI_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set SNI_TEST_DATABASE_URL to use a disposable PostgreSQL database")
	}
	database, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = pool.Close() })
	previous := db.DB
	db.DB = database
	t.Cleanup(func() { db.DB = previous })
	exec := func(sql string) {
		t.Helper()
		if err := database.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	exec("CREATE TEMP TABLE exits(id bigserial primary key,name text,runtime text,protocol text,provider text,country text,city text,status text,public_ip text,endpoint_ip text,enabled bool default true,config_json jsonb,created_at timestamptz,updated_at timestamptz)")
	exec("CREATE TEMP TABLE subscriptions(id bigserial primary key,name text,enabled bool default true,url text,exit_id bigint,interval_minutes int,created_at timestamptz,updated_at timestamptz,last_error text,last_sync_at timestamptz,last_sync_status text)")
	exec("CREATE TEMP TABLE rules(id bigserial primary key,pattern text,type text,exit_id bigint,priority int,source text,sub_id bigint,enabled bool default true,created_at timestamptz,updated_at timestamptz,folder_id bigint)")
	exit := models.Exit{Name: "disabled", ConfigJSON: "{}"}
	if err := createEnabled(&exit, &exit.ID, &exit.Enabled); err != nil || exit.Enabled {
		t.Fatal("disabled exit", err)
	}
	rule := models.Rule{Pattern: "disabled.example", Type: "exact"}
	if err := createEnabled(&rule, &rule.ID, &rule.Enabled); err != nil || rule.Enabled {
		t.Fatal("disabled rule", err)
	}
	batch := []models.Rule{{Pattern: "off.example", Type: "exact"}, {Pattern: "on.example", Type: "exact", Enabled: true}}
	if err := createRules(batch); err != nil || batch[0].Enabled || !batch[1].Enabled {
		t.Fatal("mixed batch", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) }))
	defer srv.Close()
	p, err := services.NewRoutePublisher(filepath.Join(t.TempDir(), "routes.json"))
	if err != nil {
		t.Fatal(err)
	}
	manager := services.NewSubscriptionManager(p)
	defer manager.Stop()
	app := fiber.New()
	app.Post("/", NewSubscriptionHandler(manager, p).Create)
	for _, enabled := range []bool{false, true} {
		body, _ := json.Marshal(fiber.Map{"name": "list", "url": srv.URL, "enabled": enabled})
		resp, err := app.Test(httptest.NewRequest("POST", "/", strings.NewReader(string(body))))
		if err != nil {
			t.Fatal(err)
		}
		var saved models.Subscription
		err = json.NewDecoder(resp.Body).Decode(&saved)
		resp.Body.Close()
		if err != nil || resp.StatusCode != 201 || saved.ID == 0 || saved.Enabled != enabled || enabled != (saved.LastSyncStatus == "failed") {
			t.Fatalf("saved subscription %+v %v HTTP %d", saved, err, resp.StatusCode)
		}
	}
	for table, want := range map[string]int64{"exits": 1, "subscriptions": 1, "rules": 2} {
		var got int64
		if err := database.Table(table).Where("NOT enabled").Count(&got).Error; err != nil || want != got {
			t.Fatalf("%s disabled: %d, %v", table, got, err)
		}
	}

	// Simulate a draft with no remaining dependencies while live routes still
	// reference the exit. No Docker action should be reached.
	exec(`INSERT INTO exits (id,name,enabled,runtime,protocol,provider,updated_at,config_json)
		VALUES (7,'west',true,'sing-box','wireguard','custom',now(),'{"wireguard_private_key":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=","wireguard_public_key":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=","wireguard_endpoint_ip":"203.0.113.10","wireguard_endpoint_port":"51820","wireguard_addresses":"10.2.0.2/32","wireguard_dns":"9.9.9.9:5353","wireguard_allowed_ips":"0.0.0.0/0"}')`)
	path := filepath.Join(t.TempDir(), "active.json")
	if err := os.WriteFile(path, []byte(`{"rules":[{"id":9,"pattern":"live.example","type":"exact","enabled":true,"exit_id":7}],"exits":[{"id":7,"name":"west","runtime":"sing-box","enabled":true}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	live, err := services.NewRoutePublisher(path)
	if err != nil {
		t.Fatal(err)
	}
	h := NewExitHandler(nil, live)
	app.Put("/exits/:id", h.Update)
	app.Delete("/exits/:id", h.Delete)
	for _, tc := range []struct{ method, body string }{
		{"PUT", `{"name":"renamed"}`},
		{"PUT", `{"enabled":false}`},
		{"DELETE", ""},
	} {
		req := httptest.NewRequest(tc.method, "/exits/7", strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 409 {
			t.Fatalf("expected published exit conflict for %v, got %d", tc, resp.StatusCode)
		}
	}
	var untouched models.Exit
	if err := database.First(&untouched, 7).Error; err != nil || !untouched.Enabled || untouched.Name != "west" {
		t.Fatal("published exit was mutated", err)
	}
}
