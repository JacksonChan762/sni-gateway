package singbox

// protectedRoute resolves in the exit, checks the resolved address set, and
// dials that same set through the VPN. Bootstrap DNS for the tunnel is separate.
func protectedRoute(resolver string) map[string]any {
	return map[string]any{
		"final":                   "vpn",
		"default_domain_resolver": resolver,
		"rules": []any{
			map[string]any{"inbound": []string{"ingress"}, "action": "resolve", "server": resolver},
			map[string]any{
				"inbound":       []string{"ingress"},
				"ip_is_private": true,
				"ip_cidr": []string{
					"0.0.0.0/8", "100.64.0.0/10", "169.254.0.0/16", "192.0.0.0/24",
					"198.18.0.0/15", "224.0.0.0/4", "240.0.0.0/4",
					"::/96", "::ffff:0:0:0/96", "64:ff9b::/96", "64:ff9b:1::/48",
					"2001::/32", "2002::/16", "fc00::/7", "fe80::/10", "ff00::/8",
				},
				"action": "reject",
			},
		},
	}
}
