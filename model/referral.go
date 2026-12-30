package model

import (
	"errors"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	ReferralStatusCompleted = "completed"
)

type ReferralRelationship struct {
	Id            int64  `json:"id" gorm:"primaryKey"`
	TenantId      int64  `json:"tenant_id" gorm:"not null;uniqueIndex:ux_referral_invitee,priority:1"`
	InviterUserId int    `json:"inviter_user_id" gorm:"not null;index"`
	InviteeUserId int    `json:"invitee_user_id" gorm:"not null;uniqueIndex:ux_referral_invitee,priority:2"`
	InviteCode    string `json:"invite_code" gorm:"type:varchar(32)"`
	Status        string `json:"status" gorm:"type:varchar(16);not null"`
	CompletedAt   int64  `json:"completed_at" gorm:"type:bigint;not null;default:0"`
	CreatedAt     int64  `json:"created_at" gorm:"autoCreateTime;column:created_at"`
}

func (ReferralRelationship) TableName() string {
	return "referral_relationships"
}

// GetValidInviterInTenant resolves an affiliate code strictly within the same
// tenant. Invalid, disabled, cross-tenant or self references are ignored.
func GetValidInviterInTenant(tenantID int64, affCode string, inviteeUserId int) (int, error) {
	affCode = strings.TrimSpace(affCode)
	if tenantID <= 0 || affCode == "" {
		return 0, nil
	}
	var inviter User
	err := DB.Select("id", "tenant_id", "status").Where("tenant_id = ? AND aff_code = ?", tenantID, affCode).First(&inviter).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if inviter.Status != common.UserStatusEnabled {
		return 0, nil
	}
	if inviteeUserId != 0 && inviter.Id == inviteeUserId {
		return 0, nil
	}
	if inviter.TenantId != tenantID {
		return 0, nil
	}
	return inviter.Id, nil
}

// RecordReferralRelationshipTx persists the registration-time invite relation.
// It is insert-only: a retry for the same invitee never rewrites or duplicates
// the relation, and rewards are never issued from the relation.
func RecordReferralRelationshipTx(tx *gorm.DB, tenantID int64, inviterUserId int, inviteeUserId int, inviteCode string) error {
	if tenantID <= 0 || inviterUserId <= 0 || inviteeUserId <= 0 || inviterUserId == inviteeUserId {
		return nil
	}
	rel := ReferralRelationship{
		TenantId:      tenantID,
		InviterUserId: inviterUserId,
		InviteeUserId: inviteeUserId,
		InviteCode:    strings.TrimSpace(inviteCode),
		Status:        ReferralStatusCompleted,
		CompletedAt:   common.GetTimestamp(),
	}
	return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&rel).Error
}
