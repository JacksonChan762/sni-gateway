package db

import (
	"context"
	"log"
	"time"

	"gorm.io/gorm"
)

// Remove only history rows and keep the most recent publication even if old.
// Work in short batches to bound locks and allow cancellation between batches.
func PruneHistory(ctx context.Context, database *gorm.DB, before time.Time) error {
	for _, statement := range []string{
		"DELETE FROM exit_runtime_events WHERE id IN (SELECT id FROM exit_runtime_events WHERE created_at < ? ORDER BY created_at,id LIMIT 500)",
		"DELETE FROM publish_histories WHERE id IN (SELECT id FROM publish_histories WHERE created_at < ? AND id <> (SELECT id FROM publish_histories ORDER BY created_at DESC,id DESC LIMIT 1) ORDER BY created_at,id LIMIT 500)",
	} {
		for {
			result := database.WithContext(ctx).Exec(statement, before)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected < 500 {
				break
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
	return nil
}

func RunRetention(ctx context.Context, days int) {
	if days <= 0 {
		return
	}
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()
	for {
		if err := PruneHistory(ctx, DB, time.Now().AddDate(0, 0, -days)); err != nil && ctx.Err() == nil {
			log.Printf("History cleanup: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
