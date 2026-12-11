package db

import (
	"context"
	"fmt"

	"gorm.io/gorm"
)

// EnsureRuleIndexes runs outside the schema migration transaction so large
// installations can keep serving reads and writes during the initial build.
func EnsureRuleIndexes(ctx context.Context, database *gorm.DB) error {
	conn := database.WithContext(ctx)
	for _, statement := range []string{
		"CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_rules_exit_id ON rules (exit_id)",
		"CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_rules_cursor ON rules (priority DESC, id ASC)",
		"CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_rules_source_cursor ON rules (source, priority DESC, id ASC)",
		"CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_rules_subscription ON rules (sub_id, id) WHERE source = 'subscription'",
		"CREATE EXTENSION IF NOT EXISTS pg_trgm",
		"CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_rules_pattern_trgm ON rules USING gin (pattern gin_trgm_ops)",
	} {
		if err := conn.Exec(statement).Error; err != nil {
			return err
		}
	}

	// IF NOT EXISTS also skips invalid indexes left by a canceled build.
	var valid int64
	err := conn.Raw(`SELECT count(*) FROM pg_index
		WHERE indrelid = 'rules'::regclass AND indisvalid
		AND indexrelid IN (to_regclass('idx_rules_exit_id'), to_regclass('idx_rules_cursor'),
			to_regclass('idx_rules_source_cursor'), to_regclass('idx_rules_subscription'),
			to_regclass('idx_rules_pattern_trgm'))`).Scan(&valid).Error
	if err != nil {
		return err
	}
	if valid != 5 {
		return fmt.Errorf("only %d of 5 rule indexes are valid; check for interrupted builds", valid)
	}
	return nil
}
