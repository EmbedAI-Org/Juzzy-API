package model

const (
	UserAccountTypePersonal          = "personal"
	UserAccountTypeEnterprise        = "enterprise"
	UserVerificationStatusUnverified = "unverified"
)

type EnterpriseProfile struct {
	Id           int64  `json:"id" gorm:"primaryKey"`
	TenantId     int64  `json:"tenant_id" gorm:"not null"`
	UserId       int    `json:"user_id" gorm:"not null;uniqueIndex"`
	Name         string `json:"name" gorm:"type:varchar(256)"`
	Contact      string `json:"contact" gorm:"type:varchar(128)"`
	BusinessData string `json:"business_data" gorm:"type:text"`
	CreatedAt    int64  `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt    int64  `json:"updated_at" gorm:"autoUpdateTime"`
}

type UserVerification struct {
	Id            int64   `json:"id" gorm:"primaryKey"`
	TenantId      int64   `json:"tenant_id" gorm:"not null"`
	UserId        int     `json:"user_id" gorm:"not null;index"`
	Type          string  `json:"type" gorm:"type:varchar(32);not null"`
	Status        string  `json:"status" gorm:"type:varchar(16);not null;index"`
	ProviderRef   string  `json:"provider_ref" gorm:"type:varchar(256)"`
	ExternalRef   *string `json:"external_ref" gorm:"type:varchar(256);uniqueIndex"`
	SubmittedAt   *int64  `json:"submitted_at"`
	ReviewedAt    *int64  `json:"reviewed_at"`
	ExpiresAt     *int64  `json:"expires_at"`
	FailureReason string  `json:"failure_reason" gorm:"type:text"`
	ReviewerId    *int    `json:"reviewer_id"`
	Version       int64   `json:"version" gorm:"not null;default:1"`
	CreatedAt     int64   `json:"created_at" gorm:"autoCreateTime"`
}
