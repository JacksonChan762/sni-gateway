package accesscontrol

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
)

const maxManualEntries = 2048

var ErrInvalidSettings = errors.New("invalid access-control settings")

type ManualEntry struct {
	Network     string `json:"network"`
	Description string `json:"description"`
}

type CountryFilter struct {
	Enabled bool `json:"enabled"`
	// Standalone must be explicitly enabled; legacy policies never broaden access.
	Standalone bool `json:"standalone,omitempty"`
}

type Settings struct {
	Enabled                  bool             `json:"enabled"`
	ManualIPAllowlistEnabled *bool            `json:"manual_ip_allowlist_enabled,omitempty"`
	Manual                   []ManualEntry    `json:"manual_ip_allowlist"`
	CountryFilter            CountryFilter    `json:"country_filter"`
	AllowedCountries         []string         `json:"allowed_countries"`
}

// Policies saved before the toggle was added already enforce their manual entries.
func (s Settings) manualAllowlistEnabled() bool {
	return s.ManualIPAllowlistEnabled == nil || *s.ManualIPAllowlistEnabled
}

func DefaultSettings() Settings {
	return Settings{
		Manual:           []ManualEntry{},
		AllowedCountries: []string{},
	}
}

type countryLookup interface{ Country(netip.Addr) string }

type Decision struct {
	Allowed     bool   `json:"allowed"`
	Reason      string `json:"reason"`
	ManualMatch bool   `json:"manual_match"`
	Country     string `json:"country,omitempty"`
}

type policy struct {
	settings  Settings
	exact     map[netip.Addr]struct{}
	prefixes  map[netip.Prefix]struct{}
	v4Lengths []int
	v6Lengths []int
	countries map[string]struct{}
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidSettings, fmt.Sprintf(format, args...))
}

func compile(settings Settings) (*policy, error) {
	if len(settings.Manual) > maxManualEntries {
		return nil, invalid("use at most %d manual entries", maxManualEntries)
	}
	if len(settings.AllowedCountries) > 249 {
		return nil, invalid("too many country codes")
	}
	canonical := DefaultSettings()
	canonical.Enabled = settings.Enabled
	manualEnabled := settings.manualAllowlistEnabled()
	canonical.ManualIPAllowlistEnabled = &manualEnabled
	canonical.CountryFilter = settings.CountryFilter
	if !canonical.CountryFilter.Enabled || manualEnabled {
		canonical.CountryFilter.Standalone = false
	}
	p := &policy{
		settings: canonical, exact: make(map[netip.Addr]struct{}),
		prefixes: make(map[netip.Prefix]struct{}), countries: make(map[string]struct{}),
	}
	for i, entry := range settings.Manual {
		network, err := parseNetwork(strings.TrimSpace(entry.Network))
		if err != nil {
			return nil, invalid("manual entry %d: %v", i+1, err)
		}
		if _, duplicate := p.prefixes[network]; duplicate {
			return nil, invalid("manual entry %d duplicates %s", i+1, network)
		}
		p.prefixes[network] = struct{}{}
		entry.Network = network.String()
		if network.Bits() == network.Addr().BitLen() {
			p.exact[network.Addr()] = struct{}{}
			entry.Network = network.Addr().String()
		} else {
			lengths := &p.v6Lengths
			if network.Addr().Is4() {
				lengths = &p.v4Lengths
			}
			if !slices.Contains(*lengths, network.Bits()) {
				*lengths = append(*lengths, network.Bits())
			}
		}
		entry.Description = strings.TrimSpace(entry.Description)
		if len(entry.Description) > 200 {
			return nil, invalid("manual entry %d description must be at most 200 bytes", i+1)
		}
		p.settings.Manual = append(p.settings.Manual, entry)
	}
	for _, raw := range settings.AllowedCountries {
		code := strings.ToUpper(strings.TrimSpace(raw))
		if !validCountry(code) {
			return nil, invalid("use valid ISO 3166-1 alpha-2 country codes")
		}
		if _, exists := p.countries[code]; !exists {
			p.countries[code] = struct{}{}
			p.settings.AllowedCountries = append(p.settings.AllowedCountries, code)
		}
	}
	slices.Sort(p.settings.AllowedCountries)
	return p, nil
}

func parseNetwork(value string) (netip.Prefix, error) {
	if ip, err := netip.ParseAddr(value); err == nil && ip.Zone() == "" {
		ip = ip.Unmap()
		return netip.PrefixFrom(ip, ip.BitLen()), nil
	}
	if prefix, err := netip.ParsePrefix(value); err == nil {
		if prefix.Addr().Is4In6() {
			if prefix.Bits() < 96 {
				return netip.Prefix{}, errors.New("IPv4-mapped CIDR must use at least 96 prefix bits")
			}
			prefix = netip.PrefixFrom(prefix.Addr().Unmap(), prefix.Bits()-96)
		}
		return prefix.Masked(), nil
	}
	return netip.Prefix{}, errors.New("enter an IPv4 or IPv6 address or CIDR")
}

func (p *policy) manualMatch(ip netip.Addr) bool {
	if _, ok := p.exact[ip]; ok {
		return true
	}
	lengths := p.v6Lengths
	if ip.Is4() {
		lengths = p.v4Lengths
	}
	for _, bits := range lengths {
		if _, ok := p.prefixes[netip.PrefixFrom(ip, bits).Masked()]; ok {
			return true
		}
	}
	return false
}

func (p *policy) decide(ip netip.Addr, geo countryLookup) Decision {
	if !ip.IsValid() || ip.Zone() != "" {
		return Decision{Reason: "invalid_ip"}
	}
	manualEnabled := p.settings.manualAllowlistEnabled()
	countryOnly := p.settings.CountryFilter.Enabled && p.settings.CountryFilter.Standalone && !manualEnabled
	if !manualEnabled && !countryOnly {
		return Decision{Reason: "manual_allowlist_disabled"}
	}
	ip = ip.Unmap()
	result := Decision{}
	if p.settings.CountryFilter.Enabled {
		if geo != nil {
			result.Country = geo.Country(ip)
		}
		if _, allowed := p.countries[result.Country]; !allowed {
			result.Reason = "country_denied"
			return result
		}
	}
	if countryOnly {
		result.Allowed = true
		result.Reason = "country_allowlist"
		return result
	}
	result.ManualMatch = p.manualMatch(ip)
	if !result.ManualMatch {
		result.Reason = "untrusted_ip"
		return result
	}
	result.Allowed = true
	result.Reason = "manual_allowlist"
	return result
}
