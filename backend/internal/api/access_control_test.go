package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"sni-gateway/internal/accesscontrol"
	"sni-gateway/internal/config"
	"sni-gateway/internal/gateway"

	"github.com/golang-jwt/jwt/v5"
)

type accessTestStore struct{}

func (accessTestStore) LoadOrCreate(_ context.Context, state accesscontrol.State) (accesscontrol.State, error) {
	return state, nil
}

func (accessTestStore) Save(context.Context, uint64, accesscontrol.State) error { return nil }

func TestAccessControlRequiresJWTAndNeverReturnsCredentials(t *testing.T) {
	const secret = "provider-token-value"
	cfg := &config.Config{JWTSecret: "test-signing-secret"}
	manager, err := accesscontrol.New(context.Background(), accessTestStore{}, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	ingress := &gateway.Server{Access: manager}
	handler := NewAccessHandler(manager, accesscontrol.NewGeoIP("", time.Hour), accesscontrol.NewControlD(manager, secret), ingress)
	server := NewServer(cfg, nil, nil, nil, ingress, handler)
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"exp": time.Now().Add(time.Minute).Unix()})
	signed, err := token.SignedString([]byte(cfg.JWTSecret))
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path, body string, authenticated bool, expected int) map[string]any {
		t.Helper()
		req := httptest.NewRequest(method, "/api/access-control"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if authenticated {
			req.Header.Set("Authorization", "Bearer "+signed)
		}
		res, err := server.app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != expected {
			t.Fatalf("%s %s returned %d, want %d", method, path, res.StatusCode, expected)
		}
		var result map[string]any
		if authenticated {
			if err := json.NewDecoder(res.Body).Decode(&result); err != nil {
				t.Fatal(err)
			}
			encoded, _ := json.Marshal(result)
			if strings.Contains(string(encoded), secret) {
				t.Fatal("API exposed token")
			}
		}
		return result
	}
	request("GET", "", "", false, http.StatusUnauthorized)
	request("PUT", "", "{}", false, http.StatusUnauthorized)
	initial := request("GET", "", "", true, http.StatusOK)
	if initial["mode"] != "setup_required" {
		t.Fatalf("initial mode = %v", initial["mode"])
	}
	settings := accesscontrol.DefaultSettings()
	settings.Enabled = true
	settings.Manual = []accesscontrol.ManualEntry{{Network: "192.0.2.5"}}
	update, err := json.Marshal(map[string]any{"revision": 1, "settings": settings})
	if err != nil {
		t.Fatal(err)
	}
	if result := request("PUT", "", string(update), true, http.StatusOK); result["mode"] != "protected" {
		t.Fatalf("saved mode = %v", result["mode"])
	}
	request("PUT", "", string(update), true, http.StatusConflict)
	request("PUT", "", `{"revision":2,"settings":{"country_filter":{"enabled":false},"control_d":{"enabled":false,"timeout_seconds":2,"refresh_interval_seconds":60}}}`, true, http.StatusBadRequest)
	if result := request("POST", "/preview", `{"ip":"::ffff:192.0.2.5"}`, true, http.StatusOK); result["allowed"] != true {
		t.Fatalf("manual policy preview = %+v", result)
	}
	controlDOnly := `{"revision":2,"settings":{"enabled":true,"manual_ip_allowlist_enabled":false,"manual_ip_allowlist":[{"network":"192.0.2.5"}],"country_filter":{"enabled":false},"control_d":{"enabled":true,"endpoint_ids":["chosen"],"timeout_seconds":2,"refresh_interval_seconds":60}}}`
	result := request("PUT", "", controlDOnly, true, http.StatusOK)
	if settings, ok := result["settings"].(map[string]any); !ok || settings["manual_ip_allowlist_enabled"] != false {
		t.Fatalf("allowlist toggle missing from saved policy: %+v", result)
	}
	if preview := request("POST", "/preview", `{"ip":"192.0.2.5"}`, true, http.StatusOK); preview["allowed"] != false {
		t.Fatalf("Control D-only policy preview = %+v", preview)
	}
}
