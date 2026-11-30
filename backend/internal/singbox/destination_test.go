package singbox

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestExitRoutesCheckResolvedDestinations(t *testing.T) {
	wireguard, err := BuildExitConfig(wireguardExit("0.0.0.0/0, ::/0"))
	if err != nil {
		t.Fatal(err)
	}
	gluetun, err := BuildGluetunProxyConfig()
	if err != nil {
		t.Fatal(err)
	}
	profiles := []struct {
		name, resolver string
		config         []byte
	}{
		{"wireguard", "vpn-dns", wireguard}, {"gluetun", "gluetun-dns", gluetun},
	}
	for _, profile := range profiles {
		t.Run(profile.name, func(t *testing.T) {
			var config struct {
				Route struct {
					Final string `json:"final"`
					Rules []struct {
						Inbound []string `json:"inbound"`
						Action  string   `json:"action"`
						Server  string   `json:"server"`
						Private bool     `json:"ip_is_private"`
						CIDR    []string `json:"ip_cidr"`
					} `json:"rules"`
				} `json:"route"`
			}
			if err := json.Unmarshal(profile.config, &config); err != nil {
				t.Fatal(err)
			}
			rules := config.Route.Rules
			if config.Route.Final != "vpn" || len(rules) != 2 {
				t.Fatalf("unexpected exit route: %+v", config.Route)
			}
			if rules[0].Action != "resolve" || rules[0].Server != profile.resolver || !slices.Contains(rules[0].Inbound, "ingress") {
				t.Fatalf("SOCKS destination must resolve first via the exit: %+v", rules[0])
			}
			if rules[1].Action != "reject" || !rules[1].Private || !slices.Contains(rules[1].CIDR, "169.254.0.0/16") ||
				!slices.Contains(rules[1].CIDR, "100.64.0.0/10") || !slices.Contains(rules[1].CIDR, "fc00::/7") {
				t.Fatalf("missing private destination protection: %+v", rules[1])
			}
		})
	}
}
