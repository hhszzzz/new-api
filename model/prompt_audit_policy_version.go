package model

import (
	"errors"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type PromptAuditPolicyVersion struct {
	ConfigVersion string `json:"config_version" gorm:"type:varchar(64);primaryKey"`
	Snapshot      string `json:"snapshot" gorm:"type:text"`
	CreatedAt     int64  `json:"created_at"`
}

func StorePromptAuditPolicyVersion(tx *gorm.DB, version, snapshot string) error {
	if tx == nil || version == "" || snapshot == "" {
		return nil
	}
	policy := PromptAuditPolicyVersion{ConfigVersion: version, Snapshot: snapshot, CreatedAt: common.GetTimestamp()}
	return tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "config_version"}}, DoNothing: true}).Create(&policy).Error
}

func LoadPromptAuditPolicyVersion(db *gorm.DB, audit *PromptAudit) error {
	if db == nil || audit == nil || audit.ConfigVersion == "" || audit.PolicySnapshot != "" {
		return nil
	}
	var policy PromptAuditPolicyVersion
	err := db.Select("snapshot").Where("config_version = ?", audit.ConfigVersion).First(&policy).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	audit.PolicySnapshot = policy.Snapshot
	return nil
}
