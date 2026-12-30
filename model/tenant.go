package model

import (
	"strings"
	"time"

	"gorm.io/gorm"
)

const (
	TenantTypePlatform         = "platform"
	TenantTypeDistributor      = "distributor"
	TenantTypeComputeCenter    = "compute_center"
	TenantStatusDisabled       = 0
	TenantStatusEnabled        = 1
	TenantDomainPurposeSite    = "site"
	TenantDomainPurposeAPI     = "api"
	TenantDomainStatusPending  = "pending"
	TenantDomainStatusActive   = "active"
	TenantDomainStatusGrace    = "grace"
	TenantDomainStatusRetired  = "retired"
	TenantDomainStatusReleased = "released"
)

type Tenant struct {
	Id                int64          `json:"id" gorm:"primaryKey"`
	Code              string         `json:"code" gorm:"type:varchar(64);not null;uniqueIndex"`
	Type              string         `json:"type" gorm:"type:varchar(32);not null;index"`
	Name              string         `json:"name" gorm:"type:varchar(128);not null"`
	PlatformName      string         `json:"platform_name" gorm:"type:varchar(128)"`
	LogoUrl           string         `json:"logo_url" gorm:"type:varchar(512)"`
	Status            int            `json:"status" gorm:"type:int;not null;default:0;index"`
	ActiveDomainId    *int64         `json:"active_domain_id" gorm:"uniqueIndex"`
	ActiveApiDomainId *int64         `json:"active_api_domain_id" gorm:"uniqueIndex"`
	BrandConfig       string         `json:"brand_config" gorm:"type:text"`
	CreatedAt         int64          `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt         int64          `json:"updated_at" gorm:"autoUpdateTime"`
	DeletedAt         gorm.DeletedAt `json:"-" gorm:"index"`
}

type TenantDomain struct {
	Id                    int64  `json:"id" gorm:"primaryKey"`
	TenantId              *int64 `json:"tenant_id" gorm:"index"`
	Host                  string `json:"host" gorm:"type:varchar(253);not null;uniqueIndex"`
	PublicOrigin          string `json:"public_origin" gorm:"type:varchar(512);not null"`
	Purpose               string `json:"purpose" gorm:"type:varchar(8);not null;index"`
	GraceUntil            *int64 `json:"grace_until" gorm:"index"`
	Status                string `json:"status" gorm:"type:varchar(16);not null;index"`
	DomainVerifiedAt      *int64 `json:"domain_verified_at"`
	FirstEnabledAt        *int64 `json:"first_enabled_at"`
	RetiredAt             *int64 `json:"retired_at"`
	VerificationTokenHash string `json:"-" gorm:"type:char(64)"`
	VerificationExpiresAt *int64 `json:"verification_expires_at"`
	Version               int64  `json:"version" gorm:"not null;default:1"`
	CreatedAt             int64  `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt             int64  `json:"updated_at" gorm:"autoUpdateTime"`
}

type TenantMember struct {
	Id        int64  `json:"id" gorm:"primaryKey"`
	TenantId  int64  `json:"tenant_id" gorm:"not null;uniqueIndex:ux_tenant_member,priority:1"`
	UserId    int    `json:"user_id" gorm:"not null;uniqueIndex:ux_tenant_member,priority:2"`
	Role      string `json:"role" gorm:"type:varchar(32);not null"`
	CreatedAt int64  `json:"created_at" gorm:"autoCreateTime"`
}

type TenantOwnerInvitation struct {
	Id              int64  `json:"id" gorm:"primaryKey"`
	TenantId        int64  `json:"tenant_id" gorm:"not null;index"`
	UserId          int    `json:"user_id" gorm:"not null"`
	NormalizedEmail string `json:"normalized_email" gorm:"type:varchar(320);not null"`
	TokenHash       string `json:"-" gorm:"type:char(64);not null;uniqueIndex"`
	ExpiresAt       int64  `json:"expires_at" gorm:"not null"`
	Status          string `json:"status" gorm:"type:varchar(16);not null;index"`
	CreatedRootId   int    `json:"created_root_id" gorm:"not null"`
	AcceptedAt      *int64 `json:"accepted_at"`
	Version         int64  `json:"version" gorm:"not null;default:1"`
	CreatedAt       int64  `json:"created_at" gorm:"autoCreateTime"`
}

type TenantSetting struct {
	Id        int64  `json:"id" gorm:"primaryKey"`
	TenantId  int64  `json:"tenant_id" gorm:"not null;uniqueIndex:ux_tenant_setting,priority:1"`
	Key       string `json:"key" gorm:"type:varchar(128);not null;uniqueIndex:ux_tenant_setting,priority:2"`
	ValueJson string `json:"value_json" gorm:"type:text"`
	Version   int64  `json:"version" gorm:"not null;default:1"`
	CreatedAt int64  `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt int64  `json:"updated_at" gorm:"autoUpdateTime"`
}

func (member *TenantMember) BeforeCreate(tx *gorm.DB) error {
	return validateUserTenantOwnership(tx, member.TenantId, member.UserId)
}

func validateUserTenantOwnership(tx *gorm.DB, tenantID int64, userID int) error {
	if tx == nil || tenantID <= 0 || userID <= 0 {
		return ErrTenantOwnershipMismatch
	}
	var user User
	if err := tx.Select("id", "tenant_id").First(&user, userID).Error; err != nil {
		return err
	}
	if user.TenantId != tenantID {
		return ErrTenantOwnershipMismatch
	}
	return nil
}

func normalizeTenantEmail(email string) *string {
	email = strings.TrimSpace(email)
	if email == "" {
		return nil
	}
	normalized := strings.ToLower(email)
	return &normalized
}

func unixTimePtr(value time.Time) *int64 {
	unix := value.Unix()
	return &unix
}

// IsTenantManagementMember reports whether userID holds an owner/admin role in
// tenantID. Such members are allowed to manage tenant-scoped PATs and use
// management-only authentication features.
func IsTenantManagementMember(tenantID int64, userID int) bool {
	if tenantID <= 0 || userID <= 0 || DB == nil {
		return false
	}
	var member TenantMember
	if err := DB.Where("tenant_id = ? AND user_id = ?", tenantID, userID).First(&member).Error; err != nil {
		return false
	}
	return member.Role == "owner" || member.Role == "admin"
}

// IsTenantOwner reports whether userID holds the owner member role inside
// tenantID. Platform Root accounts do not hold owner membership.
func IsTenantOwner(tenantID int64, userID int) bool {
	if tenantID <= 0 || userID <= 0 || DB == nil {
		return false
	}
	var member TenantMember
	if err := DB.Where("tenant_id = ? AND user_id = ?", tenantID, userID).First(&member).Error; err != nil {
		return false
	}
	return member.Role == "owner"
}
