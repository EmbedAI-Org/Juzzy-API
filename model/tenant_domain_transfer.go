package model

import "errors"

const (
	AccountDeletionStatusPending    = "pending"
	AccountDeletionStatusClearing   = "clearing"
	AccountDeletionStatusAnonymized = "anonymized"
	AccountDeletionStatusFailed     = "failed"

	DeletedEmailDomain = "deleted.invalid"
)

var (
	ErrDomainNotFound             = errors.New("tenant domain not found")
	ErrDomainOwnershipMismatch    = errors.New("tenant domain ownership mismatch")
	ErrDomainPurposeInvalid       = errors.New("tenant domain purpose is invalid")
	ErrDomainNotVerified          = errors.New("tenant domain is not verified")
	ErrDomainNotTransferable      = errors.New("tenant domain cannot be transferred")
	ErrPlatformDomainImmutable    = errors.New("platform domains cannot be transferred")
	ErrTenantDisabled             = errors.New("tenant is disabled")
	ErrDomainPointerMismatch      = errors.New("tenant domain pointer is inconsistent")
	ErrDomainVersionConflict      = errors.New("tenant domain was updated concurrently")
	ErrAccountDeletionNotFound    = errors.New("account deletion request not found")
	ErrAccountDeletionForbidden   = errors.New("account deletion is not permitted")
	ErrAccountDeletionInProgress  = errors.New("account deletion is already in progress")
	ErrAccountDeletionHasFunds    = errors.New("account has billing history and cannot be anonymized")
	ErrAccountDeletionProofStale  = errors.New("account deletion proof is stale or already used")
	ErrAccountDeletionAnonymousID = errors.New("account deletion anonymized identity conflict")
)

// DomainTransfer is the immutable audit record for a Root-initiated domain
// transfer between tenants. Rows are append-only.
type DomainTransfer struct {
	Id                   int64  `json:"id" gorm:"primaryKey"`
	TenantDomainId       int64  `json:"tenant_domain_id" gorm:"not null;index"`
	FromTenantId         int64  `json:"from_tenant_id" gorm:"not null"`
	ToTenantId           int64  `json:"to_tenant_id" gorm:"not null"`
	OriginalPublicOrigin string `json:"original_public_origin" gorm:"type:varchar(512)"`
	OperatorId           int    `json:"operator_id" gorm:"not null"`
	Reason               string `json:"reason" gorm:"type:text"`
	VerificationRef      string `json:"verification_ref" gorm:"type:varchar(256)"`
	CreatedAt            int64  `json:"created_at" gorm:"autoCreateTime;column:created_at"`
}

// AccountDeletionWriteoff records quota written off while deleting an account.
// Stage 02 only defines the structure; billing semantics land in stage 04.
type AccountDeletionWriteoff struct {
	Id              int64  `json:"id" gorm:"primaryKey"`
	TenantId        int64  `json:"tenant_id" gorm:"not null;index"`
	UserId          int    `json:"user_id" gorm:"not null;uniqueIndex:ux_deletion_writeoff,priority:1"`
	FundingLotId    int64  `json:"funding_lot_id" gorm:"not null;uniqueIndex:ux_deletion_writeoff,priority:2"`
	ActionSeq       int    `json:"action_sequence" gorm:"not null;uniqueIndex:ux_deletion_writeoff,priority:3"`
	Quota           int64  `json:"quota" gorm:"type:bigint;not null"`
	CompensationRef string `json:"compensation_ref" gorm:"type:varchar(256)"`
	OperatorId      int    `json:"operator_id" gorm:"not null"`
	CreatedAt       int64  `json:"created_at" gorm:"autoCreateTime;column:created_at"`
}

// AccountDeletionRequest tracks the one-at-a-time deletion workflow for a
// user. Clearing status keeps accounts with billing history pending until
// stage 04/08 settlement completes.
type AccountDeletionRequest struct {
	Id                 int64   `json:"id" gorm:"primaryKey"`
	TenantId           int64   `json:"tenant_id" gorm:"not null;index"`
	UserId             int     `json:"user_id" gorm:"not null;index"`
	AnonymizedUsername *string `json:"-" gorm:"type:varchar(20);uniqueIndex:ux_deletion_username"`
	OperatorId         int     `json:"operator_id" gorm:"not null"`
	AuthProofRef       string  `json:"auth_proof_ref" gorm:"type:varchar(256)"`
	AuthProofExpiresAt int64   `json:"auth_proof_expires_at" gorm:"not null"`
	Status             string  `json:"status" gorm:"type:varchar(16);not null;index"`
	FundingClearedAt   *int64  `json:"funding_cleared_at"`
	FailureReason      string  `json:"failure_reason" gorm:"type:text"`
	CreatedAt          int64   `json:"created_at" gorm:"autoCreateTime;column:created_at"`
	UpdatedAt          int64   `json:"updated_at" gorm:"autoUpdateTime;column:updated_at"`
}
