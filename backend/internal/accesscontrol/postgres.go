package accesscontrol

import (
	"context"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const policyID = 1

// PolicyRecord is a singleton. Credentials and traffic data are never stored here.
type PolicyRecord struct {
	ID       uint   `gorm:"primaryKey;autoIncrement:false"`
	Revision uint64 `gorm:"not null"`
	State    State  `gorm:"serializer:json;type:jsonb;not null"`
}

type PostgresStore struct{ DB *gorm.DB }

func (s PostgresStore) LoadOrCreate(ctx context.Context, defaults State) (State, error) {
	db := s.DB.WithContext(ctx)
	row := PolicyRecord{ID: policyID, Revision: defaults.Revision, State: defaults}
	if err := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
		return State{}, err
	}
	if err := db.First(&row, policyID).Error; err != nil {
		return State{}, err
	}
	row.State.Revision = row.Revision
	return row.State, nil
}

func (s PostgresStore) Save(ctx context.Context, expected uint64, state State) error {
	result := s.DB.WithContext(ctx).Model(&PolicyRecord{}).
		Where("id = ? AND revision = ?", policyID, expected).
		UpdateColumns(PolicyRecord{Revision: state.Revision, State: state})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrConflict
	}
	return nil
}
