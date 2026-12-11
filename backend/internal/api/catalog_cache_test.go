package api

import (
	"encoding/json"
	"io"
	"net/http/httptest"
	"testing"
	"time"

	"sni-gateway/internal/catalog"
	"sni-gateway/internal/config"

	"github.com/golang-jwt/jwt/v5"
)

func TestCatalogCacheBehindAuth(t *testing.T) {
	cfg := &config.Config{JWTSecret: "catalog-test"}
	s := NewServer(cfg, nil, nil, nil, nil, nil)
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"exp": time.Now().Add(time.Minute).Unix()})
	signed, err := token.SignedString([]byte(cfg.JWTSecret))
	if err != nil {
		t.Fatal(err)
	}
	request := func(path string, authorized bool, status int) string {
		t.Helper()
		req := httptest.NewRequest("GET", "/api/providers"+path, nil)
		if authorized {
			req.Header.Set("Authorization", "Bearer "+signed)
		}
		resp, err := s.app.Test(req, 10000)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != status || !json.Valid(body) {
			t.Fatalf("%s status %d err %v", path, resp.StatusCode, err)
		}
		return string(body)
	}
	var result struct{ Providers []catalog.Provider }
	if err := json.Unmarshal([]byte(request("", true, 200)), &result); err != nil || len(result.Providers) == 0 {
		t.Fatal("expected provider list", err)
	}
	query := "?protocol=wireguard&provider=" + result.Providers[0].Name
	for _, path := range []string{"", "/locations" + query, "/servers" + query + "&limit=5"} {
		first := request(path, true, 200)
		if first != request(path, true, 200) {
			t.Fatal("cache changed API response")
		}
		request(path, false, 401)
	}
	request("/servers"+query+"&limit=101", true, 400)
	request("/servers"+query+"&limit=101", true, 400)
	if hits, misses, _ := s.catalog.Stats(); hits != 4 || misses != 5 {
		t.Fatal(hits, misses)
	}
}
