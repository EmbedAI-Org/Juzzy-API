package model

import (
	"errors"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Setup struct {
	ID            uint   `json:"id" gorm:"primaryKey"`
	Version       string `json:"version" gorm:"type:varchar(50);not null"`
	InitializedAt int64  `json:"initialized_at" gorm:"type:bigint;not null"`
}

type SetupState struct {
	Status   bool
	RootInit bool
}

// ReadSetupState derives setup state from durable records on every call. It is
// safe for concurrent requests and observes setup committed by any node.
func ReadSetupState() (SetupState, error) {
	var count int64
	if err := DB.Model(&Setup{}).Count(&count).Error; err != nil {
		return SetupState{}, err
	}
	var roots int64
	if err := DB.Unscoped().Model(&User{}).Where("role = ?", common.RoleRootUser).Count(&roots).Error; err != nil {
		return SetupState{}, err
	}
	// Never reopen public registration on account suspension or deletion.
	return SetupState{Status: count > 0 || roots > 0, RootInit: roots > 0}, nil
}

var ErrSetupComplete = errors.New("setup already complete")

func CompleteSetup(username, password string, selfUse, demo bool) error {
	if err := ValidateUserIdentityAllowed(username, ""); err != nil {
		return err
	}
	hash, err := common.HashAccountPassword(password)
	if err != nil {
		return err
	}
	options := []Option{{Key: "SelfUseModeEnabled", Value: strconv.FormatBool(selfUse)}, {Key: "DemoSiteEnabled", Value: strconv.FormatBool(demo)}}
	err = DB.Transaction(func(tx *gorm.DB) error {
		var platform Tenant
		if err := lockForUpdate(tx).Where("type = ? AND status = ?", TenantTypePlatform, TenantStatusEnabled).First(&platform).Error; err != nil {
			return err
		}
		var count int64
		if err := tx.Model(&Setup{}).Count(&count).Error; err != nil {
			return err
		}
		if count != 0 {
			return ErrSetupComplete
		}
		if err := tx.Unscoped().Model(&User{}).Where("role = ?", common.RoleRootUser).Count(&count).Error; err != nil {
			return err
		}
		if count != 0 {
			return ErrSetupComplete
		}
		// Fixed primary key also protects engines without SELECT FOR UPDATE.
		if err := tx.Create(&Setup{ID: 1, Version: common.Version, InitializedAt: time.Now().Unix()}).Error; err != nil {
			return err
		}
		root := User{
			TenantId: platform.Id, Username: username, Password: hash,
			Role: common.RoleRootUser, Status: common.UserStatusEnabled,
			DisplayName: "Root User", Quota: 0, AuthVersion: 1, AffCode: "root-" + common.GetRandomString(12),
		}
		if err := tx.Create(&root).Error; err != nil {
			return err
		}
		return tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "key"}}, DoUpdates: clause.AssignmentColumns([]string{"value"})}).Create(&options).Error
	})
	if err != nil {
		return err
	}
	for _, o := range options {
		if err := updateOptionMap(o.Key, o.Value); err != nil {
			return err
		}
	}
	BumpSyncTopic(SyncTopicOptions)
	return nil
}

func GetSetup() *Setup {
	var setup Setup
	err := DB.First(&setup).Error
	if err != nil {
		return nil
	}
	return &setup
}
