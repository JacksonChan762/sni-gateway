package services

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"sni-gateway/internal/db"
	"sni-gateway/internal/models"

	"github.com/robfig/cron/v3"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type SubscriptionManager struct {
	ctx       context.Context
	cancel    context.CancelFunc
	mu        sync.Mutex
	downloads chan struct{}
	active    map[uint]chan struct{}
	jobs      sync.WaitGroup
	stopping  bool
	client    *http.Client
	cron      *cron.Cron
	entries   map[uint]cron.EntryID
	configGen Publisher
}

func NewSubscriptionManager(configGen Publisher) *SubscriptionManager {
	ctx, cancel := context.WithCancel(context.Background())
	return &SubscriptionManager{
		ctx: ctx, cancel: cancel,
		downloads: make(chan struct{}, 4), active: make(map[uint]chan struct{}),
		client:    &http.Client{Timeout: 30 * time.Second},
		cron:      cron.New(),
		entries:   make(map[uint]cron.EntryID),
		configGen: configGen,
	}
}

func (sm *SubscriptionManager) Start() {
	sm.cron.Start()
	sm.loadExistingSubscriptions()
}

func (sm *SubscriptionManager) Cancel() {
	sm.mu.Lock()
	sm.stopping = true
	sm.cancel()
	sm.mu.Unlock()
}

func (sm *SubscriptionManager) Stop() {
	sm.Cancel()
	<-sm.cron.Stop().Done()
	sm.jobs.Wait()
	sm.client.CloseIdleConnections()
}

func (sm *SubscriptionManager) loadExistingSubscriptions() {
	var subs []models.Subscription
	if err := db.DB.Where("enabled = true").Find(&subs).Error; err != nil {
		log.Printf("Failed to load subscriptions: %v", err)
		return
	}
	for _, sub := range subs {
		sm.Schedule(sub)
	}
}

func (sm *SubscriptionManager) Schedule(sub models.Subscription) {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	if entry, ok := sm.entries[sub.ID]; ok {
		sm.cron.Remove(entry)
	}

	delete(sm.entries, sub.ID)
	if sm.stopping || !sub.Enabled || sub.IntervalMinutes <= 0 {
		return
	}
	spec := fmt.Sprintf("@every %dm", sub.IntervalMinutes)
	id, err := sm.cron.AddFunc(spec, func() {
		sm.SyncSubscription(sub.ID)
	})
	if err != nil {
		log.Printf("Failed to schedule subscription %d: %v", sub.ID, err)
		return
	}
	sm.entries[sub.ID] = id
}

func (sm *SubscriptionManager) Unschedule(subID uint) {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	if entry, ok := sm.entries[subID]; ok {
		sm.cron.Remove(entry)
		delete(sm.entries, subID)
	}
}

func (sm *SubscriptionManager) SyncSubscription(subID uint) error {
	return sm.SyncConfirmed(subID, "")
}

// Confirm only the exact downloaded replacement reviewed by the operator.
// Empty or malformed feeds can never erase rules, even with confirmation.
type SyncReview struct {
	Digest        string
	Before, After int
}

func (r *SyncReview) Error() string {
	if r.After*2 >= r.Before {
		return "subscription changed after review; retry sync to review the current list"
	}
	return fmt.Sprintf("subscription would shrink from %d to %d rules; confirm the downloaded list before replacing", r.Before, r.After)
}

func checkReplacement(existing, parsed int, body []byte, confirmation string) error {
	if parsed == 0 {
		return errors.New("no valid rules in subscription; previous rules retained")
	}
	if parsed*2 < existing || confirmation != "" {
		digest := fmt.Sprintf("%x", sha256.Sum256(body))
		if digest != confirmation {
			return &SyncReview{digest, existing, parsed}
		}
	}
	return nil
}

func (sm *SubscriptionManager) SyncConfirmed(subID uint, confirmation string) error {
	return sm.sync(subID, confirmation, false)
}

// SyncAfterEdit waits out a download made with old settings. Each attempt
// reads the current subscription only after acquiring its per-ID slot.
func (sm *SubscriptionManager) SyncAfterEdit(subID uint) error {
	return sm.sync(subID, "", true)
}

func (sm *SubscriptionManager) sync(subID uint, confirmation string, wait bool) error {
	for {
		sm.mu.Lock()
		done := sm.active[subID]
		if sm.stopping || (done != nil && !wait) {
			sm.mu.Unlock()
			return errors.New("sync already running or shutting down")
		}
		if done == nil {
			sm.active[subID] = make(chan struct{})
			sm.jobs.Add(1)
			sm.mu.Unlock()
			break
		}
		sm.mu.Unlock()
		select {
		case <-sm.ctx.Done():
			return sm.ctx.Err()
		case <-done:
		}
	}
	defer func() {
		sm.mu.Lock()
		close(sm.active[subID])
		delete(sm.active, subID)
		sm.mu.Unlock()
		sm.jobs.Done()
	}()
	select {
	case sm.downloads <- struct{}{}:
		defer func() { <-sm.downloads }()
	case <-sm.ctx.Done():
		return sm.ctx.Err()
	}
	var sub models.Subscription
	if err := db.DB.WithContext(sm.ctx).First(&sub, subID).Error; err != nil {
		return err
	}

	log.Printf("Syncing subscription %d", subID)

	if !sub.Enabled {
		return fmt.Errorf("subscription %d is disabled", subID)
	}
	body, err := fetchSubscriptionContext(sm.ctx, sm.client, sub.URL)
	if err != nil {
		sm.updateSyncStatus(&sub, "failed", err.Error())
		return err
	}
	parsed := ParseListFile(string(body))
	changed := false
	// Keep IDs for unchanged rules so equal-priority overlaps remain stable.
	err = db.DB.WithContext(sm.ctx).Transaction(func(tx *gorm.DB) error {
		// Discard downloads made stale by edits, disabling, or deletion.
		var current models.Subscription
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&current, sub.ID).Error; err != nil {
			return err
		}
		if !current.Enabled || !current.UpdatedAt.Equal(sub.UpdatedAt) {
			return fmt.Errorf("subscription changed during download; retry sync")
		}
		var existing []models.Rule
		if err := tx.Select("id", "pattern", "type", "exit_id", "priority", "enabled").
			Where("source = 'subscription' AND sub_id = ?", sub.ID).Order("id ASC").Find(&existing).Error; err != nil {
			return err
		}
		if err := checkReplacement(len(existing), len(parsed), body, confirmation); err != nil {
			return err
		}
		plan := planSubscriptionSync(existing, parsed, sub.ID, sub.ExitID)
		changed = len(plan.insert) > 0 || len(plan.remove) > 0 || len(plan.update) > 0
		for start := 0; start < len(plan.remove); start += 500 {
			end := min(start+500, len(plan.remove))
			if err := tx.Where("id IN ?", plan.remove[start:end]).Delete(&models.Rule{}).Error; err != nil {
				return err
			}
		}
		for start := 0; start < len(plan.update); start += 500 {
			end := min(start+500, len(plan.update))
			if err := tx.Model(&models.Rule{}).Where("id IN ?", plan.update[start:end]).Updates(map[string]interface{}{
				"exit_id": sub.ExitID, "priority": 50, "enabled": true,
			}).Error; err != nil {
				return err
			}
		}
		if len(plan.insert) > 0 {
			return tx.CreateInBatches(&plan.insert, 500).Error
		}
		return nil
	})
	if err != nil {
		sm.updateSyncStatus(&sub, "failed", err.Error())
		return err
	}
	if changed && sm.configGen != nil {
		sm.configGen.InvalidatePending()
	}

	// Retry a previous publish failure even when the downloaded list is unchanged.
	needsPublish := changed || strings.HasPrefix(sub.LastError, "publish failed:")
	if needsPublish && sm.configGen != nil {
		if err := PublishSubscription(sm.configGen, sub.ID); err != nil {
			sm.updateSyncStatus(&sub, "failed", fmt.Sprintf("publish failed: %v", err))
			return err
		}
	}

	sm.updateSyncStatus(&sub, "success", "")
	log.Printf("Subscription %d synced: %d rules", subID, len(parsed))
	return nil
}

func PublishSubscription(p Publisher, id uint) error {
	isolated, ok := p.(interface{ ApplySubscription(uint) error })
	if !ok {
		return errors.New("subscription changes saved; manual publication required")
	}
	return isolated.ApplySubscription(id)
}

type subscriptionSyncPlan struct {
	insert []models.Rule
	update []uint
	remove []uint
}

func planSubscriptionSync(existing []models.Rule, parsed []ParsedRule, subID uint, exitID *uint) subscriptionSyncPlan {
	plan := subscriptionSyncPlan{}
	byKey := make(map[ParsedRule]models.Rule, len(existing))
	for _, rule := range existing {
		key := ParsedRule{Pattern: rule.Pattern, Type: rule.Type}
		if _, present := byKey[key]; present {
			plan.remove = append(plan.remove, rule.ID)
		} else {
			byKey[key] = rule
		}
	}
	for _, key := range parsed {
		if rule, present := byKey[key]; present {
			delete(byKey, key)
			if !sameExitID(rule.ExitID, exitID) || rule.Priority != 50 || !rule.Enabled {
				plan.update = append(plan.update, rule.ID)
			}
		} else {
			plan.insert = append(plan.insert, models.Rule{
				Pattern: key.Pattern, Type: key.Type, ExitID: exitID,
				Source: "subscription", SubID: &subID, Enabled: true, Priority: 50,
			})
		}
	}
	for _, rule := range byKey {
		plan.remove = append(plan.remove, rule.ID)
	}
	return plan
}

func sameExitID(a, b *uint) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

func (sm *SubscriptionManager) updateSyncStatus(sub *models.Subscription, status, errMsg string) {
	now := time.Now()
	sub.LastSyncAt = &now
	sub.LastSyncStatus = status
	sub.LastError = errMsg
	// Update only sync metadata, preserving concurrent edits and deleted rows.
	if err := db.DB.WithContext(sm.ctx).Model(&models.Subscription{}).Where("id = ? AND updated_at = ?", sub.ID, sub.UpdatedAt).Updates(map[string]interface{}{
		"last_sync_at": now, "last_sync_status": status, "last_error": errMsg,
	}).Error; err != nil {
		log.Printf("Failed to update subscription %d sync status: %v", sub.ID, err)
	}
}

const maxSubscriptionBytes = 10 * 1024 * 1024

func fetchSubscription(client *http.Client, url string) ([]byte, error) {
	return fetchSubscriptionContext(context.Background(), client, url)
}

func fetchSubscriptionContext(ctx context.Context, client *http.Client, url string) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, errors.New("invalid subscription URL")
	}
	resp, err := client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, context.DeadlineExceeded
		}
		return nil, errors.New("subscription download failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSubscriptionBytes+1))
	if err != nil {
		return nil, errors.New("subscription read failed")
	}
	if len(body) > maxSubscriptionBytes {
		return nil, fmt.Errorf("subscription exceeds 10 MiB limit")
	}
	return body, nil
}
