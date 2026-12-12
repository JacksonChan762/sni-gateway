package services

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"sni-gateway/internal/db"
	"sni-gateway/internal/models"
)

var (
	ErrPublishedExit       = errors.New("exit is still in published routes; remap or disable its rules and publish first")
	ErrUnavailableRevision = errors.New("route revision unavailable")
	revisionID             = regexp.MustCompile(`^[0-9]{19}-[a-f0-9]{16}$`)
)

// WithExitChange serializes destructive edits with publication and rollback.
// Include shadowed rules, since a later subscription removal may reveal one.
func (p *RoutePublisher) WithExitChange(id uint, change func() error) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.active.Load().referenced[id] {
		return ErrPublishedExit
	}
	return change()
}

type Revision struct {
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"created_at"`
}

func (p *RoutePublisher) Revisions() ([]Revision, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.revisions()
}

func (p *RoutePublisher) revisions() ([]Revision, error) {
	out := []Revision{}
	files, err := os.ReadDir(p.path + ".history")
	if os.IsNotExist(err) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	// ReadDir sorts by name. The fixed-width timestamp comes first.
	for i := len(files) - 1; i >= 0; i-- {
		f := files[i]
		id, ok := strings.CutSuffix(f.Name(), ".json")
		if !ok || !f.Type().IsRegular() || !revisionID.MatchString(id) {
			continue
		}
		if ns, err := strconv.ParseInt(id[:19], 10, 64); err == nil {
			out = append(out, Revision{id, time.Unix(0, ns).UTC()})
		}
	}
	return out, nil
}

func (p *RoutePublisher) archive(data []byte) error {
	dir := p.path + ".history"
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	hash := sha256.Sum256(data)
	id := fmt.Sprintf("%019d-%x", time.Now().UnixNano(), hash[:8])
	if err := writePrivateFile(filepath.Join(dir, id+".json"), data); err != nil {
		return err
	}
	list, err := p.revisions()
	if err != nil {
		return err
	}
	for i := 5; i < len(list); i++ {
		if err := os.Remove(filepath.Join(dir, list[i].ID+".json")); err != nil {
			return err
		}
	}
	return nil
}

// A revision restores only routing. Deleted, renamed or disabled runtimes
// cannot be brought back by restoring a snapshot.
func checkRevisionExits(table *RoutingTable) error {
	if len(table.referenced) == 0 {
		return nil
	}
	var exits []models.Exit
	if err := db.DB.Select("id", "name", "runtime").Where("enabled").Find(&exits).Error; err != nil {
		return err
	}
	found := 0
	for _, e := range exits {
		old := table.exits[e.ID]
		if table.referenced[e.ID] && old.Name == e.Name && old.Runtime == e.Runtime {
			found++
		}
	}
	if found != len(table.referenced) {
		return fmt.Errorf("%w: an exit has changed or is disabled", ErrUnavailableRevision)
	}
	return nil
}
