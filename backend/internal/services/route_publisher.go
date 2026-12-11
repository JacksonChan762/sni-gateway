package services

import (
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"gorm.io/gorm"
	"sni-gateway/internal/db"
	"sni-gateway/internal/models"
	"sni-gateway/internal/provider"
	"sni-gateway/internal/singbox"
)

type Publisher interface {
	Preview() (string, error)
	Apply() (string, error)
	Rollback() error
	HasPendingChanges() (bool, error)
	InvalidatePending()
	WriteHistory(version, status, message, config string)
}

type routeSnapshot struct {
	Rules []models.Rule `json:"rules"`
	Exits []models.Exit `json:"exits"`
}

// RoutePublisher keeps the active table separate from edits in the database.
type RoutePublisher struct {
	mu           sync.Mutex // serializes publication, rollback, and pending checks
	path         string
	active       atomic.Pointer[RoutingTable]
	published    [32]byte
	draft        *RoutingTable
	draftUntil   time.Time
	pending      bool
	pendingUntil time.Time
}

func NewRoutePublisher(path string) (*RoutePublisher, error) {
	p := &RoutePublisher{path: path}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		data = []byte(`{"rules":[],"exits":[]}`)
	} else if err != nil {
		return nil, err
	}
	table, digest, err := tableFromSnapshot(data)
	if err != nil {
		return nil, fmt.Errorf("load published routes: %w", err)
	}
	p.active.Store(table)
	p.published = digest
	return p, nil
}

func tableFromSnapshot(data []byte) (*RoutingTable, [32]byte, error) {
	var snapshot routeSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return nil, [32]byte{}, err
	}
	table, err := NewRoutingTable(snapshot.Rules, snapshot.Exits)
	return table, routeDigest(snapshot), err
}

// The snapshot queries and subscription merge share a deterministic order.
// Hash only routing fields so a folder move, timestamps or JSON indentation
// cannot create a pending change. Reuse one scratch buffer across all rows.
func routeDigest(s routeSnapshot) [32]byte {
	h := sha256.New()
	buf := make([]byte, 0, 384)
	number := func(n uint) { buf = binary.AppendUvarint(buf, uint64(n)) }
	field := func(value string) {
		number(uint(len(value)))
		buf = append(buf, value...)
	}
	ref := func(id *uint) {
		if id == nil {
			number(0)
		} else {
			number(*id)
		}
	}
	flag := func(value bool) {
		if value {
			number(1)
		} else {
			number(0)
		}
	}
	flush := func() {
		h.Write(buf)
		buf = buf[:0]
	}
	number(uint(len(s.Rules)))
	for _, rule := range s.Rules {
		number(rule.ID)
		field(rule.Pattern)
		field(rule.Type)
		ref(rule.ExitID)
		buf = binary.AppendVarint(buf, int64(rule.Priority))
		field(rule.Source)
		ref(rule.SubID)
		flag(rule.Enabled)
		flush()
	}
	number(uint(len(s.Exits)))
	for _, exit := range s.Exits {
		number(exit.ID)
		field(exit.Name)
		field(exit.Runtime)
		flag(exit.Enabled)
		flush()
	}
	flush()
	var digest [32]byte
	h.Sum(digest[:0])
	return digest
}

// readRoutes uses one consistent database view. A nonzero subscription ID
// limits automatic publication to that source, including removals.
func readRoutes(subID uint, validate bool) (routeSnapshot, error) {
	var snapshot routeSnapshot
	var configuredExits []models.Exit
	err := db.DB.Transaction(func(tx *gorm.DB) error {
		q := tx.Omit("FolderID").Where("enabled = true")
		if subID != 0 {
			q = q.Where("source = 'subscription' AND sub_id = ?", subID)
		}
		if err := q.Order("priority DESC, id ASC").Find(&snapshot.Rules).Error; err != nil {
			return err
		}
		q = tx.Where("enabled = true").Order("id ASC")
		if !validate {
			q = q.Select("id", "name", "runtime", "enabled")
		}
		return q.Find(&configuredExits).Error
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return snapshot, err
	}
	exitByID := make(map[uint]models.Exit, len(configuredExits))
	for _, exit := range configuredExits {
		exitByID[exit.ID] = exit
		snapshot.Exits = append(snapshot.Exits, models.Exit{ID: exit.ID, Name: exit.Name, Runtime: exit.Runtime, Enabled: exit.Enabled})
	}
	if !validate {
		return snapshot, nil
	}
	checked := make(map[uint]bool)
	for _, rule := range snapshot.Rules {
		if rule.ExitID == nil {
			return snapshot, fmt.Errorf("enabled rule %d has no exit; assign one or disable the rule", rule.ID)
		}
		if checked[*rule.ExitID] {
			continue
		}
		exit, exists := exitByID[*rule.ExitID]
		if !exists {
			return snapshot, fmt.Errorf("enabled rule %d references a disabled or missing exit", rule.ID)
		}
		if exit.Runtime != "sing-box" && exit.Runtime != "gluetun" {
			return snapshot, fmt.Errorf("rule %d uses legacy exit %q; edit it with a complete WireGuard configuration", rule.ID, exit.Name)
		}
		var err error
		if exit.Runtime == "gluetun" {
			err = provider.Validate(exit)
		} else {
			_, err = singbox.BuildExitConfig(exit)
		}
		if err != nil {
			return snapshot, fmt.Errorf("rule %d uses invalid exit %q: %w", rule.ID, exit.Name, err)
		}
		checked[*rule.ExitID] = true
	}
	return snapshot, nil
}

func compileRoutes(snapshot routeSnapshot) (*RoutingTable, []byte, error) {
	table, err := NewRoutingTable(snapshot.Rules, snapshot.Exits)
	if err != nil {
		return nil, nil, err
	}
	data, err := json.MarshalIndent(snapshot, "", "  ")
	return table, data, err
}

func (p *RoutePublisher) Preview() (string, error) {
	snapshot, err := readRoutes(0, true)
	if err != nil {
		return "", err
	}
	_, data, err := compileRoutes(snapshot)
	return string(data), err
}

func (p *RoutePublisher) Apply() (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	snapshot, err := readRoutes(0, true)
	if err != nil {
		return "", err
	}
	return p.commit(snapshot, false)
}

// ApplySubscription never takes manual rules or other subscriptions from the
// working copy. Only add an exit if required by the incoming subscription.
func (p *RoutePublisher) ApplySubscription(id uint) (err error) {
	if id == 0 {
		return errors.New("missing subscription ID")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	previous := p.published
	defer func() {
		if err == nil && previous == p.published {
			return
		}
		status := "success"
		if err != nil {
			status = "failed"
		}
		p.WriteHistory(fmt.Sprintf("v%d", time.Now().UnixNano()), status, fmt.Sprintf("Subscription %d publication %s", id, status), "")
	}()
	var live routeSnapshot
	data, err := os.ReadFile(p.path)
	if err == nil {
		if err := json.Unmarshal(data, &live); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	update, err := readRoutes(id, true)
	if err != nil {
		return err
	}
	merged, err := mergeSubscription(live, update, id)
	if err != nil {
		return err
	}
	_, err = p.commit(merged, true)
	return err
}

func mergeSubscription(live, update routeSnapshot, id uint) (routeSnapshot, error) {
	var rules []models.Rule
	for _, r := range live.Rules {
		if r.Source != "subscription" || r.SubID == nil || *r.SubID != id {
			rules = append(rules, r)
		}
	}
	required := map[uint]bool{}
	for _, r := range update.Rules {
		if r.Source != "subscription" || r.SubID == nil || *r.SubID != id {
			return live, errors.New("unexpected subscription source")
		}
		if r.ExitID != nil {
			required[*r.ExitID] = true
		}
		rules = append(rules, r)
	}
	known := map[uint]models.Exit{}
	names := map[string]uint{}
	for _, e := range live.Exits {
		known[e.ID] = e
		names[e.Name] = e.ID
	}
	for _, e := range update.Exits {
		if !required[e.ID] {
			continue
		}
		delete(required, e.ID)
		if previous, ok := known[e.ID]; ok {
			if previous.Name != e.Name || previous.Runtime != e.Runtime {
				return live, errors.New("publish the changed exit before syncing")
			}
			continue
		}
		if _, exists := names[e.Name]; exists {
			return live, errors.New("publish the replaced exit before syncing")
		}
		live.Exits = append(live.Exits, e)
	}
	if len(required) != 0 {
		return live, errors.New("subscription exit is disabled or missing")
	}
	sort.Slice(live.Exits, func(i, j int) bool { return live.Exits[i].ID < live.Exits[j].ID })
	sort.Slice(rules, func(i, j int) bool {
		if rules[i].Priority == rules[j].Priority {
			return rules[i].ID < rules[j].ID
		}
		return rules[i].Priority > rules[j].Priority
	})
	if rules == nil {
		rules = []models.Rule{}
	}
	live.Rules = rules
	return live, nil
}

func (p *RoutePublisher) commit(snapshot routeSnapshot, partial bool) (string, error) {
	table, data, err := compileRoutes(snapshot)
	if err != nil {
		return "", err
	}
	digest := routeDigest(snapshot)
	if partial && digest == p.published {
		return "", nil
	}
	old, readErr := os.ReadFile(p.path)
	if readErr != nil && !os.IsNotExist(readErr) {
		return "", readErr
	}
	if err := os.MkdirAll(filepath.Dir(p.path), 0700); err != nil {
		return "", err
	}
	if readErr == nil {
		if err := p.archive(old); err != nil {
			return "", err
		}
		if err := writePrivateFile(p.path+".bak", old); err != nil {
			return "", err
		}
	}
	if err := writePrivateFile(p.path, data); err != nil {
		return "", err
	}
	p.active.Store(table)
	p.published = digest
	p.pending = false
	p.pendingUntil = time.Now().Add(5 * time.Minute)
	if partial {
		p.pendingUntil = time.Time{}
		return "", nil
	}
	return string(data), nil
}

func (p *RoutePublisher) Rollback() error {
	return p.RollbackRevision("")
}

func (p *RoutePublisher) RollbackRevision(id string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	path := p.path + ".bak"
	if id != "" {
		if !revisionID.MatchString(id) {
			return ErrUnavailableRevision
		}
		path = filepath.Join(p.path+".history", id+".json")
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return ErrUnavailableRevision
	}
	if err != nil {
		return err
	}
	table, digest, err := tableFromSnapshot(data)
	if err != nil {
		return err
	}
	if err := checkRevisionExits(table); err != nil {
		return err
	}
	current, err := os.ReadFile(p.path)
	if err != nil {
		return err
	}
	if err := p.archive(current); err != nil {
		return err
	}
	if err := writePrivateFile(p.path, data); err != nil {
		return err
	}
	if err := writePrivateFile(p.path+".bak", current); err != nil {
		return errors.Join(err, writePrivateFile(p.path, current))
	}
	p.active.Store(table)
	p.published = digest
	p.pendingUntil = time.Time{}
	return nil
}

func (p *RoutePublisher) HasPendingChanges() (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if time.Now().Before(p.pendingUntil) {
		return p.pending, nil
	}
	// All local routing changes invalidate immediately. Recheck external
	// edits periodically, without recompiling or rereading the live file.
	snapshot, err := readRoutes(0, false)
	if err != nil {
		return false, err
	}
	p.pending = routeDigest(snapshot) != p.published
	p.pendingUntil = time.Now().Add(5 * time.Minute)
	return p.pending, nil
}

// DraftTable is immutable and separate from the live routing table. It never
// holds credentials. Runtime status is fetched for just the matched exit.
func (p *RoutePublisher) DraftTable() (*RoutingTable, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.draft != nil && time.Now().Before(p.draftUntil) {
		return p.draft, nil
	}
	snapshot, err := readRoutes(0, false)
	if err != nil {
		return nil, err
	}
	table, err := NewRoutingTable(snapshot.Rules, snapshot.Exits)
	if err != nil {
		return nil, err
	}
	p.draft = table
	p.draftUntil = time.Now().Add(30 * time.Second)
	return table, nil
}

func (p *RoutePublisher) ExitName(host string) string {
	return p.active.Load().ExitName(host)
}

func (p *RoutePublisher) PublishedExit(name string) bool {
	for _, exit := range p.active.Load().exits {
		if exit.Name == name {
			return true
		}
	}
	return false
}

func (p *RoutePublisher) HasPublishedRoutes() bool {
	table := p.active.Load()
	return len(table.exact) > 0 || len(table.suffix) > 0
}

func (p *RoutePublisher) InvalidatePending() {
	p.mu.Lock()
	p.pendingUntil = time.Time{}
	p.draft = nil
	p.mu.Unlock()
}

func (p *RoutePublisher) WriteHistory(version, status, message, config string) {
	if err := db.DB.Create(&models.PublishHistory{Version: version, Status: status, Message: message, Config: config}).Error; err != nil {
		log.Printf("Could not record publication: %v", err)
	}
}

func writePrivateFile(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".routes-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := f.Chmod(0600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
