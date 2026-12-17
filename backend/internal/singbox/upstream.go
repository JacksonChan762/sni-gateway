package singbox

import (
	"encoding/json"
	"errors"
	"net/netip"
	"strings"

	"sni-gateway/internal/models"
)

type Upstream struct {
	Server   string `json:"server" yaml:"server"`
	Port     uint16 `json:"port" yaml:"port"`
	Username string `json:"username,omitempty" yaml:"username,omitempty"`
	Password string `json:"password,omitempty" yaml:"password,omitempty"`
}

func IsProxy(protocol string) bool {
	return protocol == "socks5" || protocol == "http"
}

func buildUpstream(exit models.Exit) ([]byte, error) {
	var p Upstream
	if exit.Provider != "custom" || exit.Runtime != "sing-box" {
		return nil, errors.New("proxy exits require custom provider and sing-box runtime")
	}
	if json.Unmarshal([]byte(exit.ConfigJSON), &p) != nil || p.Port == 0 {
		return nil, errors.New("proxy requires a server and port from 1 to 65535")
	}
	ip, err := netip.ParseAddr(p.Server)
	if (err != nil && !validWireguardHostname(p.Server)) || ip.Zone() != "" || ip.IsUnspecified() || ip.IsMulticast() {
		return nil, errors.New("invalid proxy server, enter a hostname or IP without scheme or port")
	}
	if (p.Username == "") != (p.Password == "") || strings.ContainsAny(p.Username+p.Password, "\r\n\x00") ||
		(exit.Protocol == "http" && strings.Contains(p.Username, ":")) ||
		(exit.Protocol == "socks5" && (len(p.Username) > 255 || len(p.Password) > 255)) {
		return nil, errors.New("invalid proxy credentials, supply both username and password or neither")
	}
	out := map[string]any{"type": "http", "tag": "vpn", "server": p.Server, "server_port": p.Port}
	if exit.Protocol == "socks5" {
		out["type"], out["version"], out["network"] = "socks", "5", "tcp"
	}
	if p.Username != "" {
		out["username"], out["password"] = p.Username, p.Password
	}
	// HTTPS DNS works through TCP-only proxies. Only resolve the proxy itself locally.
	servers := []any{map[string]any{
		"type": "https", "tag": "proxy-dns", "server": "1.1.1.1", "detour": "vpn",
		"tls": map[string]any{"enabled": true, "server_name": "cloudflare-dns.com"},
	}}
	if !ip.IsValid() {
		servers = append(servers, map[string]any{"type": "local", "tag": "bootstrap"})
		out["domain_resolver"] = "bootstrap"
	}
	return json.Marshal(map[string]any{
		"log":       map[string]any{"disabled": true},
		"inbounds":  []any{map[string]any{"type": "socks", "tag": "ingress", "listen": "0.0.0.0", "listen_port": 1080}},
		"outbounds": []any{out},
		"dns":       map[string]any{"servers": servers, "final": "proxy-dns", "strategy": "ipv4_only"},
		"route":     protectedRoute("proxy-dns"),
	})
}
