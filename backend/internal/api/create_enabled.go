package api

import (
	"sni-gateway/internal/db"
	"sni-gateway/internal/models"

	"gorm.io/gorm"
)

// GORM replaces false with the schema default on insert. Keep the existing
// database defaults for older clients and correct explicit false in the same
// transaction, before any scheduler or runtime can see the new rows.
func createEnabled(row any, id *uint, enabled *bool) error {
	if *enabled {
		return db.DB.Create(row).Error
	}
	return db.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(row).Error; err != nil {
			return err
		}
		*enabled = false
		return tx.Model(row).Where("id = ?", *id).UpdateColumn("enabled", false).Error
	})
}

func createRules(rules []models.Rule) error {
	var disabled []int
	for i := range rules {
		if !rules[i].Enabled {
			disabled = append(disabled, i)
		}
	}
	if len(disabled) == 0 {
		return db.DB.Create(&rules).Error
	}
	return db.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&rules).Error; err != nil {
			return err
		}
		ids := make([]uint, 0, len(disabled))
		for _, i := range disabled {
			rules[i].Enabled = false
			ids = append(ids, rules[i].ID)
		}
		return tx.Model(&models.Rule{}).Where("id IN ?", ids).UpdateColumn("enabled", false).Error
	})
}
