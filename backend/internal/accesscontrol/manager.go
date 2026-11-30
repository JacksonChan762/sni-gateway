package accesscontrol

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
)

var ErrConflict = errors.New("access-control settings changed; reload and try again")

type State struct {
	Revision    uint64   `json:"revision"`
	Initialized bool     `json:"initialized"`
	Legacy      bool     `json:"legacy"`
	Settings    Settings `json:"settings"`
}

func (s State) Mode() string {
	switch {
	case s.Settings.Enabled:
		return "protected"
	case s.Initialized || s.Legacy:
		return "unprotected"
	default:
		return "setup_required"
	}
}

type Store interface {
	LoadOrCreate(context.Context, State) (State, error)
	Save(context.Context, uint64, State) error
}

type snapshot struct {
	state  State
	policy *policy
	mode   string
}

type Manager struct {
	store  Store
	geo    countryLookup
	mu     sync.Mutex // Serialize durable and in-memory writes.
	active atomic.Pointer[snapshot]
}

func New(ctx context.Context, store Store, legacy bool, geo countryLookup) (*Manager, error) {
	state, err := store.LoadOrCreate(ctx, State{Revision: 1, Legacy: legacy, Settings: DefaultSettings()})
	if err != nil {
		return nil, err
	}
	p, err := compile(state.Settings)
	if err != nil {
		return nil, err
	}
	m := &Manager{store: store, geo: geo}
	m.publish(state, p)
	return m, nil
}

func (m *Manager) publish(state State, p *policy) {
	state.Settings = p.settings
	m.active.Store(&snapshot{state: state, policy: p, mode: state.Mode()})
}

func (m *Manager) State() State { return cloneState(m.active.Load().state) }

func (m *Manager) ControlDConfig() ControlDSettings {
	control := m.active.Load().state.Settings.ControlD
	control.EndpointIDs = slices.Clone(control.EndpointIDs)
	return control
}

func cloneState(state State) State {
	manualEnabled := state.Settings.manualAllowlistEnabled()
	state.Settings.ManualIPAllowlistEnabled = &manualEnabled
	state.Settings.Manual = slices.Clone(state.Settings.Manual)
	state.Settings.AllowedCountries = slices.Clone(state.Settings.AllowedCountries)
	state.Settings.ControlD.EndpointIDs = slices.Clone(state.Settings.ControlD.EndpointIDs)
	return state
}

func (m *Manager) Update(ctx context.Context, expected uint64, settings Settings) (State, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	state := m.active.Load().state
	if expected != state.Revision {
		return State{}, ErrConflict
	}
	if settings.ManualIPAllowlistEnabled == nil {
		settings.ManualIPAllowlistEnabled = state.Settings.ManualIPAllowlistEnabled
	}
	p, err := compile(settings)
	if err != nil {
		return State{}, err
	}
	hasManualEntries := p.settings.manualAllowlistEnabled() && len(p.settings.Manual) > 0
	if !state.Settings.Enabled && p.settings.Enabled && !hasManualEntries && !p.settings.ControlD.Enabled {
		return State{}, invalid("enable the manual allowlist with an IP or CIDR, or select a Control D endpoint and enable checks")
	}
	state.Settings = p.settings
	state.Revision++
	state.Initialized = state.Initialized || p.settings.Enabled
	if err := m.store.Save(ctx, expected, state); err != nil {
		return State{}, err
	}
	m.publish(state, p)
	return cloneState(state), nil
}

func (m *Manager) Allowed(ip netip.Addr) bool { return m.decision(ip).Allowed }

// Preview includes the country lookup when available even if country filtering is off.
func (m *Manager) Preview(ip netip.Addr) Decision {
	result := m.decision(ip)
	if result.Country == "" && ip.IsValid() && ip.Zone() == "" && m.geo != nil {
		result.Country = m.geo.Country(ip.Unmap())
	}
	return result
}

func (m *Manager) decision(ip netip.Addr) Decision {
	s := m.active.Load()
	if !ip.IsValid() || ip.Zone() != "" {
		return Decision{Reason: "invalid_ip"}
	}
	switch s.mode {
	case "protected":
		return s.policy.decide(ip, m.geo)
	case "unprotected":
		return Decision{Allowed: true, Reason: "enforcement_disabled"}
	default:
		return Decision{Reason: "setup_required"}
	}
}
