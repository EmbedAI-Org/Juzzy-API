package model

import "github.com/QuantumNous/new-api/common"

type Setup struct {
	ID            uint   `json:"id" gorm:"primaryKey"`
	Version       string `json:"version" gorm:"type:varchar(50);not null"`
	InitializedAt int64  `json:"initialized_at" gorm:"type:bigint;not null"`
}

type SetupState struct {
	Status               bool
	RootInit             bool
	RootBootstrapPending bool
}

// ReadSetupState derives setup state from durable records on every call. It is
// safe for concurrent requests and observes activation committed by any node.
func ReadSetupState() (SetupState, error) {
	var setupRecords, roots, activatedRoots int64
	if err := DB.Model(&Setup{}).Count(&setupRecords).Error; err != nil {
		return SetupState{}, err
	}
	if err := DB.Model(&User{}).Where("role = ?", common.RoleRootUser).Count(&roots).Error; err != nil {
		return SetupState{}, err
	}
	if err := DB.Model(&User{}).Where("role = ? AND status = ?", common.RoleRootUser, common.UserStatusEnabled).Count(&activatedRoots).Error; err != nil {
		return SetupState{}, err
	}
	state := SetupState{Status: setupRecords > 0 && activatedRoots == 1, RootInit: roots > 0}
	if !state.Status {
		var pending int64
		if err := DB.Model(&RootBootstrapToken{}).
			Where("status IN ?", []string{RootBootstrapStatusPending, RootBootstrapStatusClaimed}).Count(&pending).Error; err != nil {
			return SetupState{}, err
		}
		state.RootBootstrapPending = pending == 1
	}
	return state, nil
}

func GetSetup() *Setup {
	var setup Setup
	err := DB.First(&setup).Error
	if err != nil {
		return nil
	}
	return &setup
}
