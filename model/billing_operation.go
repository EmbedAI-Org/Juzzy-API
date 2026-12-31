package model

import (
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
)

const (
	BillingOperationStatusOpen      = "open"
	BillingOperationStatusSettling  = "settling"
	BillingOperationStatusFinalized = "finalized"
	BillingOperationStatusRefunding = "refunding"
	BillingOperationStatusRefunded  = "refunded"
	BillingOperationStatusFailed    = "failed"

	BillingAdmissionNormal    = "normal"
	BillingAdmissionLastOrder = "last_order"

	BillingFundingSourceWallet = "wallet"

	BillingCompensationPending    = "pending"
	BillingCompensationProcessing = "processing"
	BillingCompensationDone       = "done"
	BillingCompensationFailed     = "failed"
)

type BillingOperation struct {
	Id                           int64  `json:"id" gorm:"primaryKey"`
	OperationId                  string `json:"operation_id" gorm:"type:varchar(64);not null;uniqueIndex"`
	RequestId                    string `json:"request_id" gorm:"type:varchar(64);index"`
	TaskId                       *int64 `json:"task_id"`
	CustomerTenantId             int64  `json:"customer_tenant_id" gorm:"not null;index"`
	ProviderTenantId             *int64 `json:"provider_tenant_id" gorm:"index"`
	RequestedProviderTenantId    *int64 `json:"requested_provider_tenant_id"`
	UserId                       int    `json:"user_id" gorm:"not null;index"`
	TokenId                      int    `json:"token_id"`
	ChannelId                    int    `json:"channel_id"`
	ModelName                    string `json:"model_name" gorm:"type:varchar(128)"`
	ClientSource                 string `json:"client_source" gorm:"type:varchar(32);index;default:''"`
	FundingSource                string `json:"funding_source" gorm:"type:varchar(32)"`
	AdmissionMode                string `json:"admission_mode" gorm:"type:varchar(16);not null"`
	EstimatedQuota               int64  `json:"estimated_quota" gorm:"type:bigint;not null"`
	MaxChargeQuota               *int64 `json:"max_charge_quota" gorm:"type:bigint"`
	OutputLimit                  *int64 `json:"output_limit" gorm:"type:bigint"`
	ProviderExcessQuota          int64  `json:"provider_excess_quota" gorm:"type:bigint;not null;default:0"`
	FundingPolicySnapshot        string `json:"funding_policy_snapshot" gorm:"type:text"`
	PriceSnapshot                string `json:"price_snapshot" gorm:"type:text"`
	CreatedAt                    int64  `json:"created_at" gorm:"not null;index"`
	CandidateRuleBookmarks       string `json:"candidate_rule_bookmarks" gorm:"type:text"`
	PreConsumedQuota             int64  `json:"pre_consumed_quota" gorm:"type:bigint;not null"`
	ActualQuota                  int64  `json:"actual_quota" gorm:"type:bigint;not null;default:0"`
	FundingAppliedQuota          int64  `json:"funding_applied_quota" gorm:"type:bigint;not null;default:0"`
	FundingGapQuota              int64  `json:"funding_gap_quota" gorm:"type:bigint;not null;default:0"`
	CommissionableActualQuota    int64  `json:"commissionable_actual_quota" gorm:"type:bigint;not null;default:0"`
	UsageSnapshot                string `json:"usage_snapshot" gorm:"type:text"`
	RuleSnapshot                 string `json:"rule_snapshot" gorm:"type:text"`
	Status                       string `json:"status" gorm:"type:varchar(16);not null;index"`
	FailureReason                string `json:"failure_reason" gorm:"type:text"`
	NextSettlementSeq            int    `json:"next_settlement_seq" gorm:"not null;default:0"`
	PendingSettlementSeq         *int   `json:"pending_settlement_sequence" gorm:"column:pending_settlement_sequence"`
	NextRefundSeq                int    `json:"next_refund_seq" gorm:"not null;default:0"`
	NextFundingSeq               int    `json:"next_funding_seq" gorm:"not null;default:0"`
	TokenCompensationStatus      string `json:"token_compensation_status" gorm:"type:varchar(16);not null;default:pending"`
	StatsCompensationStatus      string `json:"stats_compensation_status" gorm:"type:varchar(16);not null;default:pending"`
	ConsumeLogCompensationStatus string `json:"consume_log_compensation_status" gorm:"type:varchar(16);not null;default:pending"`
	TokenCompensatedQuota        int64  `json:"token_compensated_quota" gorm:"type:bigint;not null;default:0"`
	StatsCompensatedQuota        int64  `json:"stats_compensated_quota" gorm:"type:bigint;not null;default:0"`
	StatsRequestCounted          bool   `json:"stats_request_counted" gorm:"not null;default:false"`
	CompensationRetryCount       int    `json:"compensation_retry_count" gorm:"not null;default:0"`
	CompensationError            string `json:"compensation_error" gorm:"type:text"`
	CompensationUpdatedAt        int64  `json:"compensation_updated_at" gorm:"type:bigint"`
	Version                      int64  `json:"version" gorm:"not null;default:1"`
	UpdatedAt                    int64  `json:"updated_at" gorm:"autoUpdateTime;column:updated_at"`
}

func (BillingOperation) TableName() string { return "billing_operations" }

// BillingOperationsAvailable reports whether the phase 07 database tables were
// migrated on the active database. Lightweight unit tests that only migrate
// earlier phase models keep the legacy funding path until the tables exist.
func BillingOperationsAvailable() bool {
	if DB == nil {
		return false
	}
	return DB.Migrator().HasTable(&BillingOperation{})
}

func BillingOperationStatusCompleted(status string) bool {
	switch status {
	case BillingOperationStatusFinalized, BillingOperationStatusRefunded, BillingOperationStatusFailed:
		return true
	default:
		return false
	}
}

func unixNow() int64 { return time.Now().Unix() }

var (
	ErrBillingOperationNotFound      = errors.New("billing operation not found")
	ErrBillingOperationInvalidState  = errors.New("billing operation is not in a valid state")
	ErrBillingFundingPayloadMismatch = errors.New("billing funding movement payload mismatch")
	ErrBillingOrderOutstandingDebt   = errors.New("user has outstanding billing debt")
	ErrBillingLastOrderActive        = errors.New("user already has an active last order")
	ErrBillingReceivableInvalid      = errors.New("invalid billing receivable")
)

// LockUserForBillingTx locks the user row in the global billing lock order
// (user -> operation -> lots/receivables).
func LockUserForBillingTx(tx *gorm.DB, tenantID int64, userID int) (*User, error) {
	return lockUserForWalletTx(tx, tenantID, userID)
}

func CreateBillingOperationTx(tx *gorm.DB, op *BillingOperation) error {
	if tx == nil || op == nil || op.OperationId == "" || op.CustomerTenantId <= 0 || op.UserId <= 0 {
		return ErrBillingOperationInvalidState
	}
	if op.CreatedAt == 0 {
		op.CreatedAt = unixNow()
	}
	if op.Status == "" {
		op.Status = BillingOperationStatusOpen
	}
	if op.AdmissionMode == "" {
		op.AdmissionMode = BillingAdmissionNormal
	}
	if op.FundingSource == "" {
		op.FundingSource = BillingFundingSourceWallet
	}
	if op.TokenCompensationStatus == "" {
		op.TokenCompensationStatus = BillingCompensationPending
	}
	if op.StatsCompensationStatus == "" {
		op.StatsCompensationStatus = BillingCompensationPending
	}
	if op.ConsumeLogCompensationStatus == "" {
		op.ConsumeLogCompensationStatus = BillingCompensationPending
	}
	if op.Version == 0 {
		op.Version = 1
	}
	return tx.Create(op).Error
}

func FindBillingOperationTx(tx *gorm.DB, operationID string, lock bool) (*BillingOperation, error) {
	if tx == nil || operationID == "" {
		return nil, ErrBillingOperationNotFound
	}
	var op BillingOperation
	query := tx.Where("operation_id = ?", operationID)
	if lock {
		query = lockForUpdate(query)
	}
	if err := query.First(&op).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrBillingOperationNotFound
		}
		return nil, err
	}
	return &op, nil
}

func FindBillingOperation(operationID string) (*BillingOperation, error) {
	if DB == nil {
		return nil, ErrBillingOperationNotFound
	}
	return FindBillingOperationTx(DB, operationID, false)
}

func AppendBillingFundingMovementTx(tx *gorm.DB, operationID, actionType, source, reference string, requestDelta, appliedDelta, commissionable int64) (*BillingFundingMovement, error) {
	if tx == nil || operationID == "" {
		return nil, ErrBillingOperationNotFound
	}
	op, err := FindBillingOperationTx(tx, operationID, true)
	if err != nil {
		return nil, err
	}
	seq := op.NextFundingSeq
	movement := &BillingFundingMovement{
		OperationId:      operationID,
		ActionSequence:   seq,
		ActionType:       actionType,
		FundingSource:    source,
		FundingReference: reference,
		RequestDelta:     requestDelta,
		AppliedDelta:     appliedDelta,
		Commissionable:   commissionable,
	}
	if err := tx.Create(movement).Error; err != nil {
		return nil, err
	}
	if err := tx.Model(&BillingOperation{}).Where("id = ?", op.Id).Updates(map[string]any{
		"next_funding_seq": seq + 1,
		"version":          gorm.Expr("version + 1"),
	}).Error; err != nil {
		return nil, err
	}
	op.NextFundingSeq = seq + 1
	return movement, nil
}

func RecordBillingFundingMovementAtTx(tx *gorm.DB, movement *BillingFundingMovement) (*BillingFundingMovement, error) {
	if tx == nil || movement == nil || movement.OperationId == "" || movement.ActionSequence < 0 {
		return nil, ErrBillingOperationInvalidState
	}
	var existing BillingFundingMovement
	err := tx.Where("operation_id = ? AND action_sequence = ?", movement.OperationId, movement.ActionSequence).First(&existing).Error
	if err == nil {
		if existing.ActionType != movement.ActionType || existing.FundingSource != movement.FundingSource ||
			existing.FundingReference != movement.FundingReference || existing.RequestDelta != movement.RequestDelta ||
			existing.AppliedDelta != movement.AppliedDelta || existing.Commissionable != movement.Commissionable {
			return nil, ErrBillingFundingPayloadMismatch
		}
		return &existing, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	if err := tx.Create(movement).Error; err != nil {
		return nil, err
	}
	return movement, nil
}

func CreateBillingOutboxTx(tx *gorm.DB, operationID string, settlementSequence int, payload string) (*BillingOutbox, error) {
	if tx == nil || operationID == "" || settlementSequence < 0 {
		return nil, ErrBillingOperationInvalidState
	}
	var existing BillingOutbox
	err := tx.Where("operation_id = ? AND settlement_sequence = ?", operationID, settlementSequence).First(&existing).Error
	if err == nil {
		if existing.Payload != "" && payload != "" && existing.Payload != payload {
			return nil, ErrBillingFundingPayloadMismatch
		}
		return &existing, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	row := &BillingOutbox{
		OperationId:        operationID,
		SettlementSequence: settlementSequence,
		Payload:            payload,
		Status:             BillingOutboxStatusPending,
		NextRetryAt:        unixNow(),
	}
	if err := tx.Create(row).Error; err != nil {
		return nil, err
	}
	return row, nil
}

func GetBillingLastOrderTx(tx *gorm.DB, tenantID int64, userID int) (*BillingLastOrder, error) {
	var row BillingLastOrder
	if err := tx.Where("tenant_id = ? AND user_id = ?", tenantID, userID).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &row, nil
}

func AcquireBillingLastOrderTx(tx *gorm.DB, tenantID int64, userID int, operationID string, createdAt int64) error {
	if tx == nil || tenantID <= 0 || userID <= 0 || operationID == "" {
		return ErrBillingOperationInvalidState
	}
	existing, err := GetBillingLastOrderTx(tx, tenantID, userID)
	if err != nil {
		return err
	}
	if existing != nil {
		if existing.OperationId == operationID {
			return nil
		}
		return ErrBillingLastOrderActive
	}
	if createdAt == 0 {
		createdAt = unixNow()
	}
	row := &BillingLastOrder{TenantId: tenantID, UserId: userID, OperationId: operationID, CreatedAt: createdAt}
	if err := tx.Create(row).Error; err != nil {
		if errors.Is(err, gorm.ErrDuplicatedKey) {
			return ErrBillingLastOrderActive
		}
		return err
	}
	return nil
}

func ReleaseBillingLastOrderTx(tx *gorm.DB, tenantID int64, userID int, operationID string) error {
	if tx == nil || tenantID <= 0 || userID <= 0 || operationID == "" {
		return ErrBillingOperationInvalidState
	}
	return tx.Where("tenant_id = ? AND user_id = ? AND operation_id = ?", tenantID, userID, operationID).Delete(&BillingLastOrder{}).Error
}

func BillingOutstandingDebtExistsTx(tx *gorm.DB, tenantID int64, userID int) (bool, error) {
	if tx == nil || tenantID <= 0 || userID <= 0 {
		return false, nil
	}
	if tx.Migrator().HasTable(&BillingReceivable{}) {
		var count int64
		if err := tx.Model(&BillingReceivable{}).
			Where("tenant_id = ? AND user_id = ? AND outstanding_quota > 0", tenantID, userID).
			Count(&count).Error; err != nil {
			return false, err
		}
		if count > 0 {
			return true, nil
		}
	}
	if tx.Migrator().HasTable(&WalletDebtReceivable{}) {
		var count int64
		if err := tx.Model(&WalletDebtReceivable{}).
			Where("tenant_id = ? AND user_id = ? AND status = ? AND remaining_quota > 0", tenantID, userID, WalletDebtStatusOpen).
			Count(&count).Error; err != nil {
			return false, err
		}
		if count > 0 {
			return true, nil
		}
	}
	return false, nil
}

func CreateBillingReceivableTx(tx *gorm.DB, receivable *BillingReceivable) (*BillingReceivable, error) {
	if tx == nil || receivable == nil || receivable.OperationId == "" || receivable.OriginalQuota <= 0 ||
		receivable.TenantId <= 0 || receivable.UserId <= 0 {
		return nil, ErrBillingReceivableInvalid
	}
	if receivable.SettlementSequence < 0 || receivable.RepaidQuota < 0 || receivable.WrittenOffQuota < 0 || receivable.ReversedQuota < 0 {
		return nil, ErrBillingReceivableInvalid
	}
	var existing BillingReceivable
	err := tx.Where("operation_id = ? AND settlement_sequence = ?", receivable.OperationId, receivable.SettlementSequence).First(&existing).Error
	if err == nil {
		return &existing, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	if receivable.OutstandingQuota == 0 {
		receivable.OutstandingQuota = receivable.OriginalQuota - receivable.RepaidQuota - receivable.WrittenOffQuota - receivable.ReversedQuota
	}
	if receivable.OutstandingQuota < 0 || receivable.RepaidQuota+receivable.WrittenOffQuota+receivable.ReversedQuota+receivable.OutstandingQuota != receivable.OriginalQuota {
		return nil, ErrBillingReceivableInvalid
	}
	if receivable.Version == 0 {
		receivable.Version = 1
	}
	if err := tx.Create(receivable).Error; err != nil {
		return nil, err
	}
	return receivable, nil
}

func LockBillingReceivableTx(tx *gorm.DB, id int64) (*BillingReceivable, error) {
	var receivable BillingReceivable
	if err := lockForUpdate(tx).First(&receivable, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrBillingReceivableInvalid
		}
		return nil, err
	}
	return &receivable, nil
}

func BillingOperationDebugString(op *BillingOperation) string {
	if op == nil {
		return "<nil>"
	}
	return fmt.Sprintf("operation=%s status=%s pre=%d actual=%d applied=%d gap=%d", op.OperationId, op.Status, op.PreConsumedQuota, op.ActualQuota, op.FundingAppliedQuota, op.FundingGapQuota)
}
