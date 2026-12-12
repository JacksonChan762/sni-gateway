package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"sni-gateway/internal/config"
	"sni-gateway/internal/db"
	"sni-gateway/internal/gateway"

	"github.com/golang-jwt/jwt/v5"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestDashboardStatsReportsConfiguredTLSLimit(t *testing.T) {
	// The dashboard's existing database counts do not need a live PostgreSQL server.
	database, err := gorm.Open(postgres.Open("host=127.0.0.1 dbname=sni_gateway"), &gorm.Config{
		DryRun: true, DisableAutomaticPing: true, Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	previousDB := db.DB
	t.Cleanup(func() { db.DB = previousDB })
	db.DB = database

	cfg := &config.Config{JWTSecret: "dashboard-test-secret"}
	ingress := &gateway.Server{MaxConnections: 4096}
	server := NewServer(cfg, nil, nil, nil, ingress, nil)
	req := httptest.NewRequest(http.MethodGet, "/api/stats", nil)
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"exp": time.Now().Add(time.Minute).Unix()})
	signed, err := token.SignedString([]byte(cfg.JWTSecret))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+signed)
	response, err := server.app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("dashboard stats returned status %d", response.StatusCode)
	}
	for _, authorized := range []bool{false, true} {
		req := httptest.NewRequest(http.MethodGet, "/api/metrics", nil)
		if authorized {
			req.Header.Set("Authorization", "Bearer "+signed)
		}
		resp, err := server.app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if authorized {
			if resp.StatusCode != 200 || !strings.Contains(string(body), "sni_tls_limit 4096") || !strings.Contains(string(body), "sni_heap_bytes") || strings.Contains(string(body), signed) {
				t.Fatal("metrics", resp.StatusCode, string(body))
			}
		} else if resp.StatusCode == 200 || strings.Contains(string(body), "sni_tls_limit") {
			t.Fatal("metrics require authentication")
		}
	}
	var stats struct {
		TLS gateway.TLSStats `json:"tls"`
	}
	if err := json.NewDecoder(response.Body).Decode(&stats); err != nil {
		t.Fatal(err)
	}
	if want := (gateway.TLSStats{Limit: 4096}); stats.TLS != want {
		t.Fatalf("TLS stats = %+v, want %+v", stats.TLS, want)
	}
}

func TestLivenessAndReadinessBeforeIngressStarts(t *testing.T) {
	server := NewServer(&config.Config{}, nil, nil, nil, &gateway.Server{}, nil)
	for path, want := range map[string]int{"/health": 200, "/ready": 503} {
		response, err := server.app.Test(httptest.NewRequest(http.MethodGet, path, nil))
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != want {
			t.Fatalf("%s: %d", path, response.StatusCode)
		}
	}
}

func TestConsoleHTTPResponses(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("public/assets", 0755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"index.html":              "<!doctype html><div id=root></div>",
		"assets/index-AbC.js":     "export default 42",
		"assets/index-D4f.css":    "body{margin:0}",
		"favicon.svg":             "<svg/>",
		"THIRD_PARTY_NOTICES.txt": "licenses",
	} {
		if err := os.WriteFile("public/"+name, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	server := NewServer(&config.Config{}, nil, nil, nil, &gateway.Server{}, nil)
	for _, tc := range []struct {
		url, mime, prefix string
		status            int
	}{
		{"/", "text/html", "<!doctype html>", 200},
		{"/assets/index-AbC.js", "javascript", "export default", 200},
		{"/assets/index-AbC.js?v=2", "javascript", "export default", 200},
		{"/assets/index-D4f.css", "text/css", "body{", 200},
		{"/favicon.svg", "image/svg+xml", "<svg", 200},
		{"/THIRD_PARTY_NOTICES.txt", "text/plain", "licenses", 200},
		{"/assets/expired.js", "", "", 404},
		{"/assets/missing", "", "", 404},
		{"/missing.css", "", "", 404},
		{"/rules", "text/html", "<!doctype html>", 200},
		{"/access-control", "text/html", "<!doctype html>", 200},
	} {
		resp, err := server.app.Test(httptest.NewRequest(http.MethodGet, tc.url, nil))
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		mime := resp.Header.Get("Content-Type")
		if err != nil || resp.StatusCode != tc.status || !strings.Contains(mime, tc.mime) || !strings.HasPrefix(string(body), tc.prefix) {
			t.Errorf("%s: got %d %q %.48q, read error %v", tc.url, resp.StatusCode, mime, body, err)
		}
	}
}
