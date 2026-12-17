package api

import (
	"encoding/json"
	"strings"
	"testing"

	"sni-gateway/internal/models"
	"sni-gateway/internal/singbox"
)

func TestProxyExitRoundTrip(t *testing.T) {
	for protocol, kind := range map[string]string{"socks5": "socks", "http": "http"} {
		t.Run(protocol, func(t *testing.T) {
			req := CreateExitRequest{
				Protocol: protocol, Runtime: "sing-box", Provider: "custom",
				Proxy: &singbox.Upstream{Server: "proxy.example.org", Port: 8080, Username: "user", Password: " secret "},
			}
			if err := validateExitRequest(req); err != nil {
				t.Fatal(err)
			}
			raw, err := buildExitConfigJSON(req)
			if err != nil {
				t.Fatal(err)
			}
			exit := models.Exit{Protocol: protocol, Runtime: req.Runtime, Provider: req.Provider, ConfigJSON: raw}
			if err := normalizeExitConfig(&exit); err != nil {
				t.Fatal(err)
			}
			if err := validateExitConfig(&exit); err != nil {
				t.Fatal(err)
			}
			y, err := buildExitConfigYAML(&exit)
			if err != nil {
				t.Fatal(err)
			}
			copyReq := CreateExitRequest{ConfigYAML: y}
			if err := applyYAMLToExitRequest(&copyReq); err != nil || copyReq.Proxy == nil || *copyReq.Proxy != *req.Proxy {
				t.Fatal("lost proxy settings during YAML round trip")
			}
			data, err := singbox.BuildExitConfig(exit)
			if err != nil {
				t.Fatal(err)
			}
			var config struct {
				Outbounds []map[string]any
			}
			if err := json.Unmarshal(data, &config); err != nil || len(config.Outbounds) != 1 {
				t.Fatal("expected a single outbound")
			}
			out := config.Outbounds[0]
			if out["type"] != kind || out["password"] != req.Proxy.Password || out["domain_resolver"] != "bootstrap" {
				t.Fatal("wrong outbound configuration")
			}
			if !strings.Contains(string(data), `"ip_is_private":true`) || !strings.Contains(string(data), `"detour":"vpn"`) {
				t.Fatal("missing protected route or proxy DNS")
			}
		})
	}
}

func TestRejectInvalidProxy(t *testing.T) {
	for _, p := range []*singbox.Upstream{
		nil,
		{Server: "example.org"},
		{Server: "http://host:123", Port: 80},
		{Server: "example.org", Port: 80, Username: "user"},
		{Server: "example.org", Port: 80, Username: "u:p", Password: "pass"},
	} {
		req := CreateExitRequest{Protocol: "http", Runtime: "sing-box", Provider: "custom", Proxy: p}
		if validateExitRequest(req) == nil {
			t.Fatal("accepted invalid proxy")
		}
	}
}
