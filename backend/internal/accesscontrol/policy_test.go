package accesscontrol

import (
	"context"
	"errors"
	"net/netip"
	"testing"
)

type countryMap map[netip.Addr]string

func (m countryMap) Country(ip netip.Addr) string { return m[ip] }

func TestAccessPolicy(t *testing.T) {
	settings := DefaultSettings()
	settings.Enabled = true
	settings.Manual = []ManualEntry{{Network: "192.0.2.42/24"}, {Network: "2001:db8::2"}}
	settings.CountryFilter.Enabled = true
	settings.AllowedCountries = []string{"tw", "HK"}
	policy, err := compile(settings)
	if err != nil {
		t.Fatal(err)
	}
	if got := policy.settings.Manual[0].Network; got != "192.0.2.0/24" {
		t.Errorf("canonical network = %q", got)
	}
	geo := countryMap{
		netip.MustParseAddr("192.0.2.1"):    "TW",
		netip.MustParseAddr("192.0.2.2"):    "US",
		netip.MustParseAddr("198.51.100.1"): "TW",
		netip.MustParseAddr("2001:db8::2"):  "HK",
	}
	for _, tc := range []struct {
		ip   string
		want bool
	}{
		{"::ffff:192.0.2.1", true},
		{"192.0.2.2", false},
		{"192.0.2.3", false},
		{"198.51.100.1", false},
		{"2001:db8::2", true},
		{"2001:db8::3", false},
		{"127.0.0.1", false},
	} {
		if got := policy.decide(netip.MustParseAddr(tc.ip), geo).Allowed; got != tc.want {
			t.Errorf("%s: allowed = %v, want %v", tc.ip, got, tc.want)
		}
	}
	if policy.decide(netip.MustParseAddr("192.0.2.1"), nil).Allowed {
		t.Fatal("missing GeoIP allowed a country-filtered connection")
	}
	settings.AllowedCountries = nil
	policy, err = compile(settings)
	if err != nil {
		t.Fatal(err)
	}
	if policy.decide(netip.MustParseAddr("192.0.2.1"), geo).Allowed {
		t.Fatal("empty country list allowed traffic")
	}
}

func TestInvalidPolicyRejected(t *testing.T) {
	for _, entries := range [][]ManualEntry{
		{{Network: "not-an-ip"}}, {{Network: "::ffff:192.0.2.1/95"}},
		{{Network: "fe80::1%eth0"}}, {{Network: "192.0.2.1"}, {Network: "::ffff:192.0.2.1/128"}},
	} {
		settings := DefaultSettings()
		settings.Manual = entries
		if _, err := compile(settings); err == nil {
			t.Errorf("accepted invalid entries: %+v", entries)
		}
	}
	settings := DefaultSettings()
	settings.AllowedCountries = []string{"ZZ"}
	if _, err := compile(settings); err == nil {
		t.Error("accepted unknown ISO code")
	}
}

type testStore struct {
	saveErr error
}

func (*testStore) LoadOrCreate(_ context.Context, state State) (State, error) { return state, nil }
func (s *testStore) Save(context.Context, uint64, State) error                { return s.saveErr }

func TestOnlyPersistedPolicyBecomesActive(t *testing.T) {
	ctx := context.Background()
	store := &testStore{saveErr: errors.New("storage unavailable")}
	m, err := New(ctx, store, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	ip := netip.MustParseAddr("192.0.2.1")
	settings := DefaultSettings()
	settings.Enabled = true
	settings.Manual = []ManualEntry{{Network: ip.String()}}
	if _, err := m.Update(ctx, m.State().Revision, settings); err == nil || m.Allowed(ip) {
		t.Fatal("failed save changed live policy")
	}
	store.saveErr = nil
	saved, err := m.Update(ctx, m.State().Revision, settings)
	if err != nil || !m.Allowed(ip) {
		t.Fatalf("saved policy should allow IP: %v", err)
	}
	settings.Manual[0].Network = "192.0.2.2"
	saved.Settings.Manual[0].Network = "192.0.2.3"
	if m.State().Settings.Manual[0].Network != ip.String() {
		t.Fatal("live settings changed through a shared slice")
	}
	if _, err := m.Update(ctx, saved.Revision-1, settings); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale write = %v", err)
	}
}

func TestFreshAndLegacyDefaults(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		ctx := context.Background()
		m, err := New(ctx, &testStore{}, legacy, nil)
		if err != nil {
			t.Fatal(err)
		}
		ip := netip.MustParseAddr("192.0.2.1")
		if m.Allowed(ip) != legacy {
			t.Errorf("unexpected initial decision for legacy=%v", legacy)
		}
		settings := DefaultSettings()
		settings.Enabled = true
		if _, err := m.Update(ctx, m.State().Revision, settings); !errors.Is(err, ErrInvalidSettings) {
			t.Errorf("enabling without a trusted source returned %v", err)
		}
	}
}

func TestExplicitCountryOnlyPolicy(t *testing.T) {
	ctx := context.Background()
	hk := netip.MustParseAddr("192.0.2.1")
	us := netip.MustParseAddr("192.0.2.2")
	geo := countryMap{hk: "HK", us: "US"}
	m, err := New(ctx, &testStore{}, false, geo)
	if err != nil {
		t.Fatal(err)
	}
	settings := DefaultSettings()
	settings.Enabled = true
	manualEnabled := false
	settings.ManualIPAllowlistEnabled = &manualEnabled
	settings.CountryFilter.Enabled = true
	settings.AllowedCountries = []string{"HK"}
	legacy, err := compile(settings)
	if err != nil || legacy.decide(hk, geo).Allowed {
		t.Fatal("legacy country-only configuration must remain blocked")
	}
	settings.CountryFilter.Standalone = true
	state, err := m.Update(ctx, m.State().Revision, settings)
	if err != nil || !m.Allowed(hk) || m.Allowed(us) || m.Allowed(netip.MustParseAddr("2001:db8::1")) {
		t.Fatalf("unexpected country-only policy: %+v, %v", state, err)
	}
	p, err := compile(settings)
	if err != nil || p.decide(hk, nil).Allowed {
		t.Fatal("country-only policy must fail closed without a database")
	}
}

func TestManualAllowlistToggleRetainsEntriesAndDefaults(t *testing.T) {
	ctx := context.Background()
	m, err := New(ctx, &testStore{}, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	ip := netip.MustParseAddr("192.0.2.1")
	settings := DefaultSettings()
	settings.Enabled = true
	settings.Manual = []ManualEntry{{Network: ip.String()}}

	state, err := m.Update(ctx, m.State().Revision, settings)
	if err != nil || !m.Allowed(ip) {
		t.Fatalf("legacy settings should allow the manual IP: %v", err)
	}
	manualEnabled := false
	settings.ManualIPAllowlistEnabled = &manualEnabled
	state, err = m.Update(ctx, state.Revision, settings)
	if err != nil || m.Allowed(ip) || len(state.Settings.Manual) != 1 {
		t.Fatalf("disabling the allowlist should retain its entries and deny their IPs: %+v, %v", state, err)
	}
	manualEnabled = true
	*state.Settings.ManualIPAllowlistEnabled = true
	if m.Allowed(ip) {
		t.Fatal("live toggle was modified through an external pointer")
	}

	settings.ManualIPAllowlistEnabled = nil
	state, err = m.Update(ctx, state.Revision, settings)
	if err != nil || m.Allowed(ip) {
		t.Fatalf("an older client re-enabled the allowlist by omitting the toggle: %+v, %v", state, err)
	}
	settings.ManualIPAllowlistEnabled = &manualEnabled
	if _, err := m.Update(ctx, state.Revision, settings); err != nil || !m.Allowed(ip) {
		t.Fatalf("re-enabled allowlist should accept the saved IP: %v", err)
	}
}

func BenchmarkIPCheck(b *testing.B) {
	settings := DefaultSettings()
	settings.Enabled = true
	for i := 0; i < 1000; i++ {
		ip := netip.AddrFrom4([4]byte{198, 51, byte(i / 256), byte(i % 256)})
		settings.Manual = append(settings.Manual, ManualEntry{Network: ip.String()})
	}
	settings.Manual = append(settings.Manual, ManualEntry{Network: "2001:db8::/48"})
	policy, err := compile(settings)
	if err != nil {
		b.Fatal(err)
	}
	ip := netip.MustParseAddr("2001:db8::1")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !policy.decide(ip, nil).Allowed {
			b.Fatal("trusted IP rejected")
		}
	}
}
