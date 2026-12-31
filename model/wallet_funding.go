package model

import (
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const (
	WalletLotSourceCustomerPaid       = "customer_paid"
	WalletLotSourceMerchantPrepaid    = "merchant_prepaid"
	WalletLotSourceManualCompensation = "manual_compensation"

	WalletLotStatusActive     = "active"
	WalletLotStatusExhausted  = "exhausted"
	WalletLotStatusWrittenOff = "written_off"
	WalletLotStatusRefunded   = "refunded"

	WalletActionCredit          = "credit"
	WalletActionReserve         = "reserve"
	WalletActionSettleDebit     = "settle_debit"
	WalletActionSettleRefund    = "settle_refund"
	WalletActionRefund          = "refund"
	WalletActionRepayDebt       = "repay_debt"
	WalletActionWriteoff        = "writeoff"
	WalletActionPaymentReversal = "payment_reversal"
	WalletActionCompensation    = "compensation"
	WalletActionHoldAdjustment  = "hold_adjustment"
	WalletActionDebtIncurred    = "debt_incurred"
	WalletActionDebtReversed    = "debt_reversed"

	WalletDebtStatusOpen       = "open"
	WalletDebtStatusRepaid     = "repaid"
	WalletDebtStatusWrittenOff = "written_off"

	WalletHoldStatusActive   = "active"
	WalletHoldStatusResolved = "resolved"

	WalletPendingEventPaymentCredit  = "payment_credit"
	WalletPendingEventPrepaidRedeem  = "prepaid_redeem"
	WalletPendingEventRefund         = "refund"
	WalletPendingEventInFlightSettle = "in_flight_settle"

	WalletPendingStatusPending  = "pending"
	WalletPendingStatusReplayed = "replayed"
	WalletPendingStatusFailed   = "failed"

	// QuotaPerMinorUnit converts 1 CNY fen (0.01 CNY) to quota: 500000 / 100 = 5000.
	QuotaPerMinorUnit int64 = common.QuotaPerUnit / 100
)

var (
	ErrWalletFrozen                = common.NewMessage("wallet is frozen due to funding projection mismatch")
	ErrWalletProjectionMismatch    = common.NewMessage("wallet projection mismatch")
	ErrWalletFundingSourceRequired = common.NewMessage("valid funding source is required")
	ErrWalletLotNotFound           = common.NewMessage("wallet funding lot not found")
	ErrWalletInsufficientBalance   = common.NewMessage("insufficient wallet balance")
	ErrWalletDebtExists            = common.NewMessage("outstanding wallet debt exists")
	ErrWalletHoldNotFound          = common.NewMessage("wallet funding hold not found")
	ErrWalletHoldStillMismatch     = common.NewMessage("wallet projection mismatch still exists")
	ErrWalletPendingEventInvalid   = common.NewMessage("invalid wallet pending event")
	ErrWalletTenantMismatch        = common.NewMessage("wallet user does not belong to target tenant")
	ErrWalletReversalNotAllowed    = common.NewMessage("wallet payment reversal failed")
)

type WalletFundingLot struct {
	Id                      int64  `json:"id" gorm:"primaryKey"`
	TenantId                int64  `json:"tenant_id" gorm:"not null;index;index:idx_wfl_tenant_user,priority:1"`
	UserId                  int    `json:"user_id" gorm:"not null;index;index:idx_wfl_tenant_user,priority:2"`
	SourceType              string `json:"source_type" gorm:"type:varchar(32);not null;index"`
	SourceKey               string `json:"source_key" gorm:"type:varchar(128);not null;uniqueIndex"`
	RefType                 string `json:"ref_type" gorm:"type:varchar(32)"`
	RefId                   int64  `json:"ref_id" gorm:"index"`
	NetCollectedMinor       int64  `json:"net_collected_minor" gorm:"type:bigint;not null;default:0"`
	IssuedQuota             int64  `json:"issued_quota" gorm:"type:bigint;not null"`
	RemainingQuota          int64  `json:"remaining_quota" gorm:"type:bigint;not null"`
	CommissionableRemaining int64  `json:"commissionable_remaining" gorm:"type:bigint;not null"`
	Status                  string `json:"status" gorm:"type:varchar(16);not null"`
	Version                 int64  `json:"version" gorm:"not null;default:1"`
	CreatedAt               int64  `json:"created_at" gorm:"autoCreateTime;column:created_at"`
	UpdatedAt               int64  `json:"updated_at" gorm:"autoUpdateTime;column:updated_at"`
}

func (WalletFundingLot) TableName() string {
	return "wallet_funding_lots"
}

type WalletFundingAction struct {
	Id                  int64   `json:"id" gorm:"primaryKey"`
	TenantId            int64   `json:"tenant_id" gorm:"not null;index;index:idx_wfa_tenant_user,priority:1"`
	UserId              int     `json:"user_id" gorm:"not null;index;index:idx_wfa_tenant_user,priority:2"`
	FundingLotId        int64   `json:"funding_lot_id" gorm:"index"`
	ActionType          string  `json:"action_type" gorm:"type:varchar(32);not null;index"`
	ActionKey           *string `json:"action_key,omitempty" gorm:"type:varchar(160);uniqueIndex"`
	SourceType          string  `json:"source_type" gorm:"type:varchar(32)"`
	QuotaDelta          int64   `json:"quota_delta" gorm:"type:bigint;not null"`
	CommissionableDelta int64   `json:"commissionable_delta" gorm:"type:bigint;not null;default:0"`
	RefType             string  `json:"ref_type" gorm:"type:varchar(32)"`
	RefId               int64   `json:"ref_id" gorm:"index"`
	OperationId         string  `json:"operation_id" gorm:"type:varchar(128);index"`
	ProviderTenantId    int64   `json:"provider_tenant_id" gorm:"not null;default:0"`
	Note                string  `json:"note" gorm:"type:text"`
	CreatedAt           int64   `json:"created_at" gorm:"autoCreateTime;column:created_at"`

	// Display-only fields populated by ListWalletFundingActions so the ledger
	// can show gross credited quota, auto debt offset and net wallet movement.
	CreditedQuota int64 `json:"credited_quota,omitempty" gorm:"-"`
	RepaidQuota   int64 `json:"repaid_quota,omitempty" gorm:"-"`
	WalletQuota   int64 `json:"wallet_quota,omitempty" gorm:"-"`
}

func (WalletFundingAction) TableName() string {
	return "wallet_funding_actions"
}

func splitRepayActionKey(actionKey string) (sourceKey string, receivableID int64, ok bool) {
	if !strings.HasPrefix(actionKey, "repay:") {
		return "", 0, false
	}
	rest := strings.TrimPrefix(actionKey, "repay:")
	idx := strings.LastIndex(rest, ":")
	if idx <= 0 || idx == len(rest)-1 {
		return "", 0, false
	}
	id, err := strconv.ParseInt(rest[idx+1:], 10, 64)
	if err != nil || id <= 0 {
		return "", 0, false
	}
	return rest[:idx], id, true
}

type WalletDebtReceivable struct {
	Id               int64  `json:"id" gorm:"primaryKey"`
	TenantId         int64  `json:"tenant_id" gorm:"not null;index;index:idx_wdr_tenant_user,priority:1"`
	UserId           int    `json:"user_id" gorm:"not null;index;index:idx_wdr_tenant_user,priority:2"`
	ProviderTenantId int64  `json:"provider_tenant_id" gorm:"not null;default:0;index"`
	OperationId      string `json:"operation_id" gorm:"type:varchar(128);index"`
	PrincipalQuota   int64  `json:"principal_quota" gorm:"type:bigint;not null"`
	RemainingQuota   int64  `json:"remaining_quota" gorm:"type:bigint;not null"`
	Status           string `json:"status" gorm:"type:varchar(16);not null;index"`
	CreatedAt        int64  `json:"created_at" gorm:"autoCreateTime;column:created_at"`
	UpdatedAt        int64  `json:"updated_at" gorm:"autoUpdateTime;column:updated_at"`
}

func (WalletDebtReceivable) TableName() string {
	return "wallet_debt_receivables"
}

type WalletDebtRepayment struct {
	Id               int64  `json:"id" gorm:"primaryKey"`
	TenantId         int64  `json:"tenant_id" gorm:"not null;index"`
	UserId           int    `json:"user_id" gorm:"not null;index"`
	ReceivableId     int64  `json:"receivable_id" gorm:"not null;index"`
	ProviderTenantId int64  `json:"provider_tenant_id" gorm:"not null;default:0"`
	SourceType       string `json:"source_type" gorm:"type:varchar(32);not null"`
	SourceRefType    string `json:"source_ref_type" gorm:"type:varchar(32);not null"`
	SourceRefId      int64  `json:"source_ref_id" gorm:"not null;index"`
	SourceKey        string `json:"source_key" gorm:"type:varchar(128);index"`
	FundingLotId     int64  `json:"funding_lot_id" gorm:"index"`
	RepaidQuota      int64  `json:"repaid_quota" gorm:"type:bigint;not null"`
	Reversed         bool   `json:"reversed" gorm:"not null;default:false"`
	ReversedAt       *int64 `json:"reversed_at,omitempty"`
	CreatedAt        int64  `json:"created_at" gorm:"autoCreateTime;column:created_at"`
}

func (WalletDebtRepayment) TableName() string {
	return "wallet_debt_repayments"
}

type WalletFundingHold struct {
	Id                int64  `json:"id" gorm:"primaryKey"`
	TenantId          int64  `json:"tenant_id" gorm:"not null;index"`
	UserId            int    `json:"user_id" gorm:"not null;index"`
	UserQuotaObserved int64  `json:"user_quota_observed" gorm:"type:bigint;not null"`
	LotSumObserved    int64  `json:"lot_sum_observed" gorm:"type:bigint;not null"`
	DiscrepancyQuota  int64  `json:"discrepancy_quota" gorm:"type:bigint;not null"`
	Reason            string `json:"reason" gorm:"type:text;not null"`
	Status            string `json:"status" gorm:"type:varchar(16);not null;index"`
	ResolvedBy        int    `json:"resolved_by"`
	ResolvedAt        *int64 `json:"resolved_at,omitempty"`
	ResolveNote       string `json:"resolve_note" gorm:"type:text"`
	CreatedAt         int64  `json:"created_at" gorm:"autoCreateTime;column:created_at"`
	UpdatedAt         int64  `json:"updated_at" gorm:"autoUpdateTime;column:updated_at"`
}

func (WalletFundingHold) TableName() string {
	return "wallet_funding_holds"
}

type WalletPendingEvent struct {
	Id                int64  `json:"id" gorm:"primaryKey"`
	TenantId          int64  `json:"tenant_id" gorm:"not null;index"`
	UserId            int    `json:"user_id" gorm:"not null;index"`
	HoldId            int64  `json:"hold_id" gorm:"index"`
	EventType         string `json:"event_type" gorm:"type:varchar(32);not null"`
	IdempotencyKey    string `json:"idempotency_key" gorm:"type:varchar(160);not null;uniqueIndex"`
	SourceType        string `json:"source_type" gorm:"type:varchar(32)"`
	RefType           string `json:"ref_type" gorm:"type:varchar(32)"`
	RefId             int64  `json:"ref_id" gorm:"index"`
	ActionSequence    int    `json:"action_sequence" gorm:"not null;default:0"`
	NetCollectedMinor int64  `json:"net_collected_minor" gorm:"type:bigint;not null;default:0"`
	QuotaAmount       int64  `json:"quota_amount" gorm:"type:bigint;not null"`
	PayloadJson       string `json:"payload_json" gorm:"type:text"`
	Status            string `json:"status" gorm:"type:varchar(16);not null;index"`
	LastError         string `json:"last_error" gorm:"type:text"`
	ReplayedAt        *int64 `json:"replayed_at,omitempty"`
	CreatedAt         int64  `json:"created_at" gorm:"autoCreateTime;column:created_at"`
	UpdatedAt         int64  `json:"updated_at" gorm:"autoUpdateTime;column:updated_at"`
}

func (WalletPendingEvent) TableName() string {
	return "wallet_pending_events"
}

type WalletLotAllocation struct {
	LotId               int64  `json:"lot_id"`
	SourceType          string `json:"source_type"`
	Quota               int64  `json:"quota"`
	CommissionableQuota int64  `json:"commissionable_quota"`
}

type CreditWalletLotRequest struct {
	TenantId          int64
	UserId            int
	SourceType        string
	SourceKey         string
	RefType           string
	RefId             int64
	NetCollectedMinor int64
	IssuedQuota       int64
	RepayDebt         bool
	ActionType        string
	OperationId       string
	Note              string
}

type CreditWalletLotResult struct {
	Lot              *WalletFundingLot
	RepaidQuota      int64
	WalletQuotaAdded int64
	Repayments       []WalletDebtRepayment
	IdempotentReplay bool
}

type DebitWalletLotsRequest struct {
	TenantId    int64
	UserId      int
	Amount      int64
	ActionType  string
	OperationId string
	Note        string
	// AllowDebt admits a negative-balance charge by recording the uncovered
	// part as an open WalletDebtReceivable instead of failing the debit.
	AllowDebt bool
}

type DebitWalletLotsResult struct {
	Allocations         []WalletLotAllocation
	DebtQuota           int64
	DebtReceivableId    int64
	WalletQuotaDeducted int64
}

type RefundWalletLotsRequest struct {
	TenantId       int64
	UserId         int
	Quota          int64
	Allocations    []WalletLotAllocation
	RepayDebt      bool
	ActionKey      string
	ActionType     string
	RefType        string
	RefId          int64
	OperationId    string
	Note           string
	AllowPartialOk bool
}

type RefundWalletLotsResult struct {
	RepaidQuota      int64
	WalletQuotaAdded int64
	Repayments       []WalletDebtRepayment
	IdempotentReplay bool
}

type WalletReconcileFinding struct {
	TenantId          int64 `json:"tenant_id"`
	UserId            int   `json:"user_id"`
	UserQuotaObserved int64 `json:"user_quota_observed"`
	LotSumObserved    int64 `json:"lot_sum_observed"`
	DiscrepancyQuota  int64 `json:"discrepancy_quota"`
	HoldId            int64 `json:"hold_id"`
	NewlyFrozen       bool  `json:"newly_frozen"`
}

type WalletSummary struct {
	TenantId                int64              `json:"tenant_id"`
	UserId                  int                `json:"user_id"`
	Quota                   int64              `json:"quota"`
	CustomerPaidQuota       int64              `json:"customer_paid_quota"`
	MerchantPrepaidQuota    int64              `json:"merchant_prepaid_quota"`
	ManualCompensationQuota int64              `json:"manual_compensation_quota"`
	OutstandingDebtQuota    int64              `json:"outstanding_debt_quota"`
	Frozen                  bool               `json:"frozen"`
	HoldId                  int64              `json:"hold_id,omitempty"`
	HoldReason              string             `json:"hold_reason,omitempty"`
	PendingReplayCount      int64              `json:"pending_replay_count"`
	Lots                    []WalletFundingLot `json:"lots"`
}

func IsValidWalletLotSourceType(sourceType string) bool {
	switch sourceType {
	case WalletLotSourceCustomerPaid, WalletLotSourceMerchantPrepaid, WalletLotSourceManualCompensation:
		return true
	default:
		return false
	}
}

func strPtrIfNonEmpty(s string) *string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return &s
}

func IsUserWalletFrozenTx(tx *gorm.DB, tenantID int64, userID int) (bool, *WalletFundingHold, error) {
	if tx == nil || userID <= 0 {
		return false, nil, nil
	}
	var hold WalletFundingHold
	q := tx.Where("user_id = ? AND status = ?", userID, WalletHoldStatusActive)
	if tenantID > 0 {
		q = q.Where("tenant_id = ?", tenantID)
	}
	err := q.Order("id desc").First(&hold).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil, nil
	}
	if err != nil {
		return false, nil, err
	}
	return true, &hold, nil
}

func IsUserWalletFrozen(userID int) (bool, *WalletFundingHold, error) {
	if DB == nil || userID <= 0 {
		return false, nil, nil
	}
	if !DB.Migrator().HasTable(&WalletFundingHold{}) {
		return false, nil, nil
	}
	return IsUserWalletFrozenTx(DB, 0, userID)
}

func lockUserForWalletTx(tx *gorm.DB, tenantID int64, userID int) (*User, error) {
	var user User
	if err := lockForUpdate(tx).Unscoped().First(&user, userID).Error; err != nil {
		return nil, err
	}
	if tenantID > 0 && user.TenantId != tenantID {
		return nil, ErrWalletTenantMismatch
	}
	return &user, nil
}

// VerifyWalletProjectionTx asserts the P0 invariant:
// users.quota == SUM(wallet_funding_lots.remaining_quota) and every lot
// obeys 0 <= commissionable_remaining <= remaining_quota <= issued_quota.
// Callers must hold the user row lock in tx.
func VerifyWalletProjectionTx(tx *gorm.DB, tenantID int64, userID int) (int64, int64, error) {
	var user User
	if err := tx.Unscoped().Select("id", "tenant_id", "quota").First(&user, userID).Error; err != nil {
		return 0, 0, err
	}
	if tenantID > 0 && user.TenantId != tenantID {
		return user.Quota, 0, ErrWalletTenantMismatch
	}
	var lots []WalletFundingLot
	if err := lockForUpdate(tx).
		Where("tenant_id = ? AND user_id = ?", user.TenantId, user.Id).
		Order("id asc").
		Find(&lots).Error; err != nil {
		return user.Quota, 0, err
	}
	var lotSum int64
	for _, lot := range lots {
		if lot.IssuedQuota < 0 || lot.RemainingQuota < 0 || lot.CommissionableRemaining < 0 {
			return user.Quota, lotSum, ErrWalletProjectionMismatch
		}
		if lot.RemainingQuota > lot.IssuedQuota || lot.CommissionableRemaining > lot.RemainingQuota {
			return user.Quota, lotSum, ErrWalletProjectionMismatch
		}
		if lot.SourceType == WalletLotSourceManualCompensation && (lot.CommissionableRemaining != 0 || lot.NetCollectedMinor != 0) {
			return user.Quota, lotSum, ErrWalletProjectionMismatch
		}
		if lot.SourceType != WalletLotSourceManualCompensation {
			maxComm, err := MinorToQuotaStrict(lot.NetCollectedMinor)
			if err != nil || lot.CommissionableRemaining > maxComm {
				return user.Quota, lotSum, ErrWalletProjectionMismatch
			}
		}
		lotSum += lot.RemainingQuota
	}
	if user.Quota != lotSum {
		return user.Quota, lotSum, ErrWalletProjectionMismatch
	}
	return user.Quota, lotSum, nil
}

// MinorToQuotaStrict converts CNY integer fen (minor units) to quota
// using paid_minor * 5000 with strict overflow validation.
func MinorToQuotaStrict(minor int64) (int64, error) {
	if minor < 0 {
		return 0, ErrInvalidTopUpQuota
	}
	if minor > common.MaxWalletQuota/QuotaPerMinorUnit {
		return 0, ErrTopUpQuotaLimitExceeded
	}
	return minor * QuotaPerMinorUnit, nil
}

// CreateWalletDebtReceivableTx records an unpaid receivable for a user.
func CreateWalletDebtReceivableTx(tx *gorm.DB, receivable *WalletDebtReceivable) error {
	if receivable == nil || receivable.TenantId <= 0 || receivable.UserId <= 0 || receivable.PrincipalQuota <= 0 {
		return ErrInvalidTopUpQuota
	}
	if receivable.RemainingQuota <= 0 {
		receivable.RemainingQuota = receivable.PrincipalQuota
	}
	if receivable.Status == "" {
		receivable.Status = WalletDebtStatusOpen
	}
	return tx.Create(receivable).Error
}

func repayOutstandingDebtTx(
	tx *gorm.DB,
	tenantID int64,
	userID int,
	availableQuota int64,
	sourceType string,
	refType string,
	refID int64,
	sourceKey string,
	fundingLotID int64,
	operationID string,
) (int64, []WalletDebtRepayment, error) {
	if availableQuota <= 0 || sourceType == WalletLotSourceManualCompensation {
		return 0, nil, nil
	}
	var receivables []WalletDebtReceivable
	if err := lockForUpdate(tx).
		Where("tenant_id = ? AND user_id = ? AND status = ? AND remaining_quota > 0", tenantID, userID, WalletDebtStatusOpen).
		Order("id asc").
		Find(&receivables).Error; err != nil {
		return 0, nil, err
	}
	if len(receivables) == 0 {
		return 0, nil, nil
	}
	// Repay in creation order (created_at ASC, id ASC) after acquiring locks in id ASC order.
	sort.Slice(receivables, func(i, j int) bool {
		if receivables[i].CreatedAt != receivables[j].CreatedAt {
			return receivables[i].CreatedAt < receivables[j].CreatedAt
		}
		return receivables[i].Id < receivables[j].Id
	})

	var totalRepaid int64
	repayments := make([]WalletDebtRepayment, 0, len(receivables))
	remaining := availableQuota
	actionLine := 0
	for i := range receivables {
		if remaining <= 0 {
			break
		}
		rec := &receivables[i]
		pay := min(remaining, rec.RemainingQuota)
		newRem := rec.RemainingQuota - pay
		newStatus := WalletDebtStatusOpen
		if newRem == 0 {
			newStatus = WalletDebtStatusRepaid
		}
		if err := tx.Model(&WalletDebtReceivable{}).
			Where("id = ? AND remaining_quota = ?", rec.Id, rec.RemainingQuota).
			Updates(map[string]any{
				"remaining_quota": newRem,
				"status":          newStatus,
			}).Error; err != nil {
			return 0, nil, err
		}
		if rec.OperationId != "" && tx.Migrator().HasTable(&BillingReceivable{}) {
			var billingReceivables []BillingReceivable
			if err := lockForUpdate(tx).
				Where("operation_id = ? AND outstanding_quota > 0", rec.OperationId).
				Order("settlement_sequence asc, id asc").Find(&billingReceivables).Error; err != nil {
				return 0, nil, err
			}
			left := pay
			for j := range billingReceivables {
				if left <= 0 {
					break
				}
				br := &billingReceivables[j]
				take := min(left, br.OutstandingQuota)
				if take <= 0 {
					continue
				}
				newOut := br.OutstandingQuota - take
				updateResult := tx.Model(&BillingReceivable{}).
					Where("id = ? AND outstanding_quota >= ?", br.Id, take).
					Updates(map[string]any{
						"repaid_quota":      gorm.Expr("repaid_quota + ?", take),
						"outstanding_quota": gorm.Expr("outstanding_quota - ?", take),
						"version":           gorm.Expr("version + 1"),
					})
				if updateResult.Error != nil {
					return 0, nil, updateResult.Error
				}
				if updateResult.RowsAffected != 1 {
					return 0, nil, ErrBillingReceivableInvalid
				}
				var orderID int64
				if refType == "topup" {
					orderID = refID
				}
				action := &BillingReceivableAction{
					TenantId:              br.TenantId,
					UserId:                br.UserId,
					ReceivableId:          br.Id,
					OperationId:           br.OperationId,
					ActionType:            BillingReceivableActionRepay,
					SourceType:            sourceType,
					RequestKey:            billingReceivableRepayRequestKey(sourceKey),
					RequestHash:           billingReceivableActionHash("repay", br.OperationId, br.Id, take, sourceKey),
					LineNo:                actionLine,
					Quota:                 take,
					OutstandingAfterQuota: newOut,
					OrderId:               orderID,
					FundingLotId:          fundingLotID,
					AdjustmentSequence:    br.SettlementSequence,
				}
				recordedAction, err := AppendBillingReceivableActionTx(tx, action)
				if err != nil {
					return 0, nil, err
				}
				if err := createDebtRecoveryOutboxTx(tx, br.OperationId, br.ProviderTenantId, recordedAction, take); err != nil {
					return 0, nil, err
				}
				actionLine++
				left -= take
			}
		}
		repayment := WalletDebtRepayment{
			TenantId:         tenantID,
			UserId:           userID,
			ReceivableId:     rec.Id,
			ProviderTenantId: rec.ProviderTenantId,
			SourceType:       sourceType,
			SourceRefType:    refType,
			SourceRefId:      refID,
			SourceKey:        sourceKey,
			FundingLotId:     fundingLotID,
			RepaidQuota:      pay,
		}
		if err := tx.Create(&repayment).Error; err != nil {
			return 0, nil, err
		}
		actionKey := fmt.Sprintf("repay:%s:%d", sourceKey, rec.Id)
		action := WalletFundingAction{
			TenantId:            tenantID,
			UserId:              userID,
			FundingLotId:        fundingLotID,
			ActionType:          WalletActionRepayDebt,
			ActionKey:           strPtrIfNonEmpty(actionKey),
			SourceType:          sourceType,
			QuotaDelta:          0,
			CommissionableDelta: -pay,
			RefType:             refType,
			RefId:               refID,
			OperationId:         operationID,
			ProviderTenantId:    rec.ProviderTenantId,
			Note:                fmt.Sprintf("auto repay debt receivable=%d quota=%d", rec.Id, pay),
		}
		if err := tx.Create(&action).Error; err != nil {
			return 0, nil, err
		}
		repayments = append(repayments, repayment)
		totalRepaid += pay
		remaining -= pay
	}
	return totalRepaid, repayments, nil
}

// CreditWalletWithLotTx is the sole sanctioned path to add wallet quota.
// It enforces source validation, idempotency by SourceKey, active hold check,
// automatic debt repayment (excluding manual_compensation), atomic overflow-safe
// users.quota projection update, and P0 projection invariant verification.
func CreditWalletWithLotTx(tx *gorm.DB, req CreditWalletLotRequest) (*CreditWalletLotResult, error) {
	if tx == nil {
		return nil, errors.New("transaction is required")
	}
	if req.TenantId <= 0 || req.UserId <= 0 || req.IssuedQuota <= 0 {
		return nil, ErrInvalidTopUpQuota
	}
	if !IsValidWalletLotSourceType(req.SourceType) || strings.TrimSpace(req.SourceKey) == "" {
		return nil, ErrWalletFundingSourceRequired
	}
	if err := common.ValidateWalletQuota(req.IssuedQuota); err != nil {
		return nil, ErrTopUpQuotaLimitExceeded
	}
	if req.SourceType == WalletLotSourceManualCompensation {
		if req.NetCollectedMinor != 0 {
			return nil, ErrWalletFundingSourceRequired
		}
	} else {
		if req.NetCollectedMinor < 0 {
			return nil, ErrInvalidTopUpQuota
		}
		maxComm, err := MinorToQuotaStrict(req.NetCollectedMinor)
		if err != nil {
			return nil, err
		}
		if req.IssuedQuota > maxComm && maxComm > 0 {
			// Commissionable remaining is capped at NetCollectedMinor * 5000.
		}
	}

	// Lock user row first (global lock order: user -> lots -> receivables).
	user, err := lockUserForWalletTx(tx, req.TenantId, req.UserId)
	if err != nil {
		return nil, err
	}

	// Idempotency check by SourceKey (lot or full-debt-repayment action).
	var existingLot WalletFundingLot
	if err := tx.Where("source_key = ?", req.SourceKey).First(&existingLot).Error; err == nil {
		var existingRepayments []WalletDebtRepayment
		_ = tx.Where("source_key = ? AND reversed = ?", req.SourceKey, false).Find(&existingRepayments).Error
		var repaid int64
		for _, r := range existingRepayments {
			repaid += r.RepaidQuota
		}
		return &CreditWalletLotResult{
			Lot:              &existingLot,
			RepaidQuota:      repaid,
			WalletQuotaAdded: existingLot.IssuedQuota,
			Repayments:       existingRepayments,
			IdempotentReplay: true,
		}, nil
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	var existingRepayments []WalletDebtRepayment
	if err := tx.Where("source_key = ? AND reversed = ?", req.SourceKey, false).Find(&existingRepayments).Error; err != nil {
		return nil, err
	}
	if len(existingRepayments) > 0 {
		var repaid int64
		for _, r := range existingRepayments {
			repaid += r.RepaidQuota
		}
		return &CreditWalletLotResult{
			RepaidQuota:      repaid,
			WalletQuotaAdded: 0,
			Repayments:       existingRepayments,
			IdempotentReplay: true,
		}, nil
	}

	// Reject direct crediting while frozen so callers defer into WalletPendingEvent.
	frozen, _, err := IsUserWalletFrozenTx(tx, user.TenantId, user.Id)
	if err != nil {
		return nil, err
	}
	if frozen {
		return nil, ErrWalletFrozen
	}

	// Verify P0 invariant BEFORE mutation.
	if _, _, err := VerifyWalletProjectionTx(tx, user.TenantId, user.Id); err != nil {
		return nil, err
	}

	var repaidQuota int64
	var repayments []WalletDebtRepayment
	if req.RepayDebt && req.SourceType != WalletLotSourceManualCompensation {
		repaidQuota, repayments, err = repayOutstandingDebtTx(
			tx, user.TenantId, user.Id, req.IssuedQuota,
			req.SourceType, req.RefType, req.RefId, req.SourceKey, 0, req.OperationId,
		)
		if err != nil {
			return nil, err
		}
	}

	walletCredit := req.IssuedQuota - repaidQuota
	result := &CreditWalletLotResult{
		RepaidQuota:      repaidQuota,
		WalletQuotaAdded: walletCredit,
		Repayments:       repayments,
	}

	if walletCredit > 0 {
		var commissionable int64
		if req.SourceType != WalletLotSourceManualCompensation {
			maxComm, err := MinorToQuotaStrict(req.NetCollectedMinor)
			if err != nil {
				return nil, err
			}
			commAfterRepay := max(int64(0), maxComm-repaidQuota)
			commissionable = min(walletCredit, commAfterRepay)
		}
		lot := &WalletFundingLot{
			TenantId:                user.TenantId,
			UserId:                  user.Id,
			SourceType:              req.SourceType,
			SourceKey:               req.SourceKey,
			RefType:                 req.RefType,
			RefId:                   req.RefId,
			NetCollectedMinor:       req.NetCollectedMinor,
			IssuedQuota:             walletCredit,
			RemainingQuota:          walletCredit,
			CommissionableRemaining: commissionable,
			Status:                  WalletLotStatusActive,
			Version:                 1,
		}
		if err := tx.Create(lot).Error; err != nil {
			return nil, err
		}
		if err := creditTopUpQuota(tx, user.Id, walletCredit, nil); err != nil {
			return nil, err
		}
		actionType := req.ActionType
		if actionType == "" {
			if req.SourceType == WalletLotSourceManualCompensation {
				actionType = WalletActionCompensation
			} else {
				actionType = WalletActionCredit
			}
		}
		actionKey := fmt.Sprintf("credit:%s", req.SourceKey)
		action := WalletFundingAction{
			TenantId:            user.TenantId,
			UserId:              user.Id,
			FundingLotId:        lot.Id,
			ActionType:          actionType,
			ActionKey:           strPtrIfNonEmpty(actionKey),
			SourceType:          req.SourceType,
			QuotaDelta:          walletCredit,
			CommissionableDelta: commissionable,
			RefType:             req.RefType,
			RefId:               req.RefId,
			OperationId:         req.OperationId,
			Note:                req.Note,
		}
		if err := tx.Create(&action).Error; err != nil {
			return nil, err
		}
		result.Lot = lot
	}

	// Verify P0 invariant AFTER mutation.
	if _, _, err := VerifyWalletProjectionTx(tx, user.TenantId, user.Id); err != nil {
		return nil, err
	}
	return result, nil
}

// DebitWalletLotsTx consumes wallet quota from lots in strict business order:
// manual_compensation first, then customer_paid / merchant_prepaid (oldest first).
// Frozen wallets and projection mismatches are rejected and rolled back.
func DebitWalletLotsTx(tx *gorm.DB, req DebitWalletLotsRequest) (*DebitWalletLotsResult, error) {
	if tx == nil {
		return nil, errors.New("transaction is required")
	}
	if req.UserId <= 0 || req.Amount < 0 {
		return nil, ErrInvalidTopUpQuota
	}
	if req.Amount == 0 {
		return &DebitWalletLotsResult{}, nil
	}
	if err := common.ValidateWalletQuota(req.Amount); err != nil {
		return nil, ErrWalletQuotaLimitExceeded
	}

	user, err := lockUserForWalletTx(tx, req.TenantId, req.UserId)
	if err != nil {
		return nil, err
	}

	frozen, _, err := IsUserWalletFrozenTx(tx, user.TenantId, user.Id)
	if err != nil {
		return nil, err
	}
	if frozen {
		return nil, ErrWalletFrozen
	}

	// Verify P0 invariant before debit.
	if _, _, err := VerifyWalletProjectionTx(tx, user.TenantId, user.Id); err != nil {
		return nil, err
	}
	if !req.AllowDebt && user.Quota < req.Amount {
		return nil, ErrWalletInsufficientBalance
	}

	// Lock all active lots in fixed ID order.
	var lots []WalletFundingLot
	if err := lockForUpdate(tx).
		Where("tenant_id = ? AND user_id = ? AND remaining_quota > 0", user.TenantId, user.Id).
		Order("id asc").
		Find(&lots).Error; err != nil {
		return nil, err
	}

	// Business consumption order: manual_compensation first, then paid/prepaid, oldest first.
	sort.Slice(lots, func(i, j int) bool {
		pi := lotConsumptionPriority(lots[i].SourceType)
		pj := lotConsumptionPriority(lots[j].SourceType)
		if pi != pj {
			return pi < pj
		}
		if lots[i].CreatedAt != lots[j].CreatedAt {
			return lots[i].CreatedAt < lots[j].CreatedAt
		}
		return lots[i].Id < lots[j].Id
	})

	remaining := req.Amount
	allocations := make([]WalletLotAllocation, 0, len(lots))
	actionType := req.ActionType
	if actionType == "" {
		actionType = WalletActionReserve
	}

	for i := range lots {
		if remaining <= 0 {
			break
		}
		lot := &lots[i]
		deduct := min(remaining, lot.RemainingQuota)
		commDeduct := min(deduct, lot.CommissionableRemaining)
		newRem := lot.RemainingQuota - deduct
		newComm := lot.CommissionableRemaining - commDeduct
		newStatus := lot.Status
		if newRem == 0 {
			newStatus = WalletLotStatusExhausted
		}
		res := tx.Model(&WalletFundingLot{}).
			Where("id = ? AND version = ? AND remaining_quota >= ?", lot.Id, lot.Version, deduct).
			Updates(map[string]any{
				"remaining_quota":          newRem,
				"commissionable_remaining": newComm,
				"status":                   newStatus,
				"version":                  gorm.Expr("version + 1"),
			})
		if res.Error != nil {
			return nil, res.Error
		}
		if res.RowsAffected != 1 {
			return nil, ErrWalletProjectionMismatch
		}
		action := WalletFundingAction{
			TenantId:            user.TenantId,
			UserId:              user.Id,
			FundingLotId:        lot.Id,
			ActionType:          actionType,
			SourceType:          lot.SourceType,
			QuotaDelta:          -deduct,
			CommissionableDelta: -commDeduct,
			OperationId:         req.OperationId,
			Note:                req.Note,
		}
		if err := tx.Create(&action).Error; err != nil {
			return nil, err
		}
		allocations = append(allocations, WalletLotAllocation{
			LotId:               lot.Id,
			SourceType:          lot.SourceType,
			Quota:               deduct,
			CommissionableQuota: commDeduct,
		})
		remaining -= deduct
	}

	var debtQuota int64
	var debtReceivableID int64
	if remaining > 0 {
		if !req.AllowDebt {
			return nil, ErrWalletInsufficientBalance
		}
		debtQuota = remaining
		rec := &WalletDebtReceivable{
			TenantId:       user.TenantId,
			UserId:         user.Id,
			OperationId:    req.OperationId,
			PrincipalQuota: debtQuota,
			RemainingQuota: debtQuota,
			Status:         WalletDebtStatusOpen,
		}
		if err := tx.Create(rec).Error; err != nil {
			return nil, err
		}
		debtReceivableID = rec.Id
		action := WalletFundingAction{
			TenantId:    user.TenantId,
			UserId:      user.Id,
			ActionType:  WalletActionDebtIncurred,
			QuotaDelta:  0,
			OperationId: req.OperationId,
			Note:        fmt.Sprintf("debt receivable=%d quota=%d", rec.Id, debtQuota),
		}
		if req.Note != "" {
			action.Note += ": " + req.Note
		}
		if err := tx.Create(&action).Error; err != nil {
			return nil, err
		}
		remaining = 0
	}

	covered := req.Amount - debtQuota
	if covered > 0 {
		res := tx.Model(&User{}).
			Where("id = ? AND quota >= ?", user.Id, covered).
			Update("quota", gorm.Expr("quota - ?", covered))
		if res.Error != nil {
			return nil, res.Error
		}
		if res.RowsAffected != 1 {
			return nil, ErrWalletInsufficientBalance
		}
	}

	if _, _, err := VerifyWalletProjectionTx(tx, user.TenantId, user.Id); err != nil {
		return nil, err
	}
	return &DebitWalletLotsResult{
		Allocations:         allocations,
		DebtQuota:           debtQuota,
		DebtReceivableId:    debtReceivableID,
		WalletQuotaDeducted: covered,
	}, nil
}

// ReverseOpenWalletDebt reduces open debt receivables for a user (oldest
// first) by amount and returns how much debt was cleared. It is used when a
// refund reverses debt that an earlier debit incurred in the same operation.
func ReverseOpenWalletDebt(tx *gorm.DB, tenantID int64, userID int, amount int64, operationID string) (int64, error) {
	if amount <= 0 {
		return 0, nil
	}
	if tx == nil {
		return 0, errors.New("transaction is required")
	}
	var receivables []WalletDebtReceivable
	if err := lockForUpdate(tx).
		Where("tenant_id = ? AND user_id = ? AND status = ? AND remaining_quota > 0", tenantID, userID, WalletDebtStatusOpen).
		Order("id asc").Find(&receivables).Error; err != nil {
		return 0, err
	}
	remaining := amount
	var cleared int64
	for i := range receivables {
		if remaining <= 0 {
			break
		}
		rec := &receivables[i]
		pay := min(remaining, rec.RemainingQuota)
		newRem := rec.RemainingQuota - pay
		status := WalletDebtStatusOpen
		if newRem == 0 {
			status = WalletDebtStatusRepaid
		}
		if err := tx.Model(&WalletDebtReceivable{}).
			Where("id = ? AND remaining_quota = ?", rec.Id, rec.RemainingQuota).
			Updates(map[string]any{"remaining_quota": newRem, "status": status}).Error; err != nil {
			return 0, err
		}
		remaining -= pay
		cleared += pay
	}
	return cleared, nil
}

// RefundWalletQuota restores refunded quota to the most recently consumed
// funding lots. It is used by asynchronous task refunds where the original
// per-lot allocations are not available; debt (when repayDebt is true) is
// paid before the remainder is restored to lots.
func RefundWalletQuota(req RefundWalletLotsRequest) (*RefundWalletLotsResult, error) {
	if req.Quota <= 0 {
		return &RefundWalletLotsResult{}, nil
	}
	var result *RefundWalletLotsResult
	err := DB.Transaction(func(tx *gorm.DB) error {
		user, err := lockUserForWalletTx(tx, req.TenantId, req.UserId)
		if err != nil {
			return err
		}
		if _, _, err := VerifyWalletProjectionTx(tx, user.TenantId, user.Id); err != nil {
			return err
		}
		var lots []WalletFundingLot
		if err := lockForUpdate(tx).
			Where("tenant_id = ? AND user_id = ? AND remaining_quota < issued_quota", user.TenantId, user.Id).
			Order("updated_at desc, id desc").Find(&lots).Error; err != nil {
			return err
		}
		remaining := req.Quota
		allocs := make([]WalletLotAllocation, 0, len(lots))
		for i := range lots {
			if remaining <= 0 {
				break
			}
			lot := lots[i]
			capacity := lot.IssuedQuota - lot.RemainingQuota
			if capacity <= 0 {
				continue
			}
			take := min(remaining, capacity)
			maxComm := int64(0)
			if lot.SourceType != WalletLotSourceManualCompensation {
				maxComm, err = MinorToQuotaStrict(lot.NetCollectedMinor)
				if err != nil {
					return err
				}
			}
			commCap := max(int64(0), maxComm-lot.CommissionableRemaining)
			if lot.SourceType == WalletLotSourceManualCompensation {
				commCap = 0
			}
			allocs = append(allocs, WalletLotAllocation{
				LotId:               lot.Id,
				SourceType:          lot.SourceType,
				Quota:               take,
				CommissionableQuota: min(take, commCap),
			})
			remaining -= take
		}
		if remaining > 0 {
			return ErrWalletProjectionMismatch
		}
		if len(allocs) == 0 {
			return nil
		}
		res, err := RefundWalletLotsTx(tx, RefundWalletLotsRequest{
			TenantId:    req.TenantId,
			UserId:      req.UserId,
			Allocations: allocs,
			RepayDebt:   req.RepayDebt,
			ActionType:  req.ActionType,
			OperationId: req.OperationId,
			Note:        req.Note,
			RefType:     req.RefType,
			RefId:       req.RefId,
		})
		if err != nil {
			return err
		}
		result = res
		return nil
	})
	if err != nil {
		return nil, err
	}
	if result == nil {
		result = &RefundWalletLotsResult{}
	}
	return result, nil
}

func lotConsumptionPriority(sourceType string) int {
	if sourceType == WalletLotSourceManualCompensation {
		return 0
	}
	return 1
}

// RefundWalletLotsTx restores refunded quota back to original funding lots.
// Paid/prepaid refunds repay open debt first when req.RepayDebt is true;
// manual_compensation refunds never repay debt and never increase monthly limits.
func RefundWalletLotsTx(tx *gorm.DB, req RefundWalletLotsRequest) (*RefundWalletLotsResult, error) {
	if tx == nil {
		return nil, errors.New("transaction is required")
	}
	if req.UserId <= 0 || len(req.Allocations) == 0 {
		return &RefundWalletLotsResult{}, nil
	}

	user, err := lockUserForWalletTx(tx, req.TenantId, req.UserId)
	if err != nil {
		return nil, err
	}

	if strings.TrimSpace(req.ActionKey) != "" {
		var existing WalletFundingAction
		if err := tx.Where("action_key = ?", req.ActionKey).First(&existing).Error; err == nil {
			return &RefundWalletLotsResult{IdempotentReplay: true}, nil
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
	}

	frozen, _, err := IsUserWalletFrozenTx(tx, user.TenantId, user.Id)
	if err != nil {
		return nil, err
	}
	if frozen {
		return nil, ErrWalletFrozen
	}

	if _, _, err := VerifyWalletProjectionTx(tx, user.TenantId, user.Id); err != nil {
		return nil, err
	}

	// Sort allocations by LotId ASC to preserve global lock ordering.
	sorted := make([]WalletLotAllocation, len(req.Allocations))
	copy(sorted, req.Allocations)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].LotId < sorted[j].LotId })

	actionType := req.ActionType
	if actionType == "" {
		actionType = WalletActionRefund
	}

	var totalAdded int64
	var totalRepaid int64
	var allRepayments []WalletDebtRepayment

	for idx, alloc := range sorted {
		if alloc.Quota <= 0 {
			continue
		}
		var lot WalletFundingLot
		if err := lockForUpdate(tx).Where("id = ? AND tenant_id = ? AND user_id = ?", alloc.LotId, user.TenantId, user.Id).First(&lot).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, ErrWalletLotNotFound
			}
			return nil, err
		}

		repaidForLot := int64(0)
		if req.RepayDebt && lot.SourceType != WalletLotSourceManualCompensation {
			repaySourceKey := req.ActionKey
			if repaySourceKey == "" {
				repaySourceKey = fmt.Sprintf("refund:%s:%d:%d", req.OperationId, lot.Id, idx)
			} else {
				repaySourceKey = fmt.Sprintf("%s:lot:%d", repaySourceKey, lot.Id)
			}
			repaid, reps, err := repayOutstandingDebtTx(
				tx, user.TenantId, user.Id, alloc.Quota,
				lot.SourceType, req.RefType, req.RefId, repaySourceKey, lot.Id, req.OperationId,
			)
			if err != nil {
				return nil, err
			}
			repaidForLot = repaid
			totalRepaid += repaid
			allRepayments = append(allRepayments, reps...)
		}

		restoreQuota := alloc.Quota - repaidForLot
		if restoreQuota <= 0 {
			continue
		}
		if lot.RemainingQuota+restoreQuota > lot.IssuedQuota {
			return nil, ErrWalletProjectionMismatch
		}
		var restoreComm int64
		if lot.SourceType != WalletLotSourceManualCompensation {
			maxComm, err := MinorToQuotaStrict(lot.NetCollectedMinor)
			if err != nil {
				return nil, err
			}
			commCandidate := alloc.CommissionableQuota
			if commCandidate <= 0 {
				commCandidate = alloc.Quota
			}
			commCandidate = max(int64(0), commCandidate-repaidForLot)
			restoreComm = min(restoreQuota, commCandidate)
			if lot.CommissionableRemaining+restoreComm > maxComm {
				restoreComm = max(int64(0), maxComm-lot.CommissionableRemaining)
			}
		}

		res := tx.Model(&WalletFundingLot{}).
			Where("id = ? AND version = ?", lot.Id, lot.Version).
			Updates(map[string]any{
				"remaining_quota":          lot.RemainingQuota + restoreQuota,
				"commissionable_remaining": lot.CommissionableRemaining + restoreComm,
				"status":                   WalletLotStatusActive,
				"version":                  gorm.Expr("version + 1"),
			})
		if res.Error != nil {
			return nil, res.Error
		}
		if res.RowsAffected != 1 {
			return nil, ErrWalletProjectionMismatch
		}

		var ak *string
		if strings.TrimSpace(req.ActionKey) != "" {
			if idx == 0 {
				ak = strPtrIfNonEmpty(req.ActionKey)
			} else {
				ak = strPtrIfNonEmpty(fmt.Sprintf("%s#%d", req.ActionKey, idx))
			}
		}
		action := WalletFundingAction{
			TenantId:            user.TenantId,
			UserId:              user.Id,
			FundingLotId:        lot.Id,
			ActionType:          actionType,
			ActionKey:           ak,
			SourceType:          lot.SourceType,
			QuotaDelta:          restoreQuota,
			CommissionableDelta: restoreComm,
			RefType:             req.RefType,
			RefId:               req.RefId,
			OperationId:         req.OperationId,
			Note:                req.Note,
		}
		if err := tx.Create(&action).Error; err != nil {
			return nil, err
		}
		totalAdded += restoreQuota
	}

	if totalAdded > 0 {
		if err := creditTopUpQuota(tx, user.Id, totalAdded, nil); err != nil {
			return nil, err
		}
	}

	if _, _, err := VerifyWalletProjectionTx(tx, user.TenantId, user.Id); err != nil {
		return nil, err
	}
	return &RefundWalletLotsResult{
		RepaidQuota:      totalRepaid,
		WalletQuotaAdded: totalAdded,
		Repayments:       allRepayments,
	}, nil
}

// ReconcileWalletProjection checks users.quota == SUM(wallet_funding_lots.remaining_quota)
// using a single consistent JOIN/subquery snapshot (REPEATABLE READ on PostgreSQL).
// Any mismatch is re-verified under user row lock and recorded as an active WalletFundingHold
// without ever auto-modifying users.quota.
func ReconcileWalletProjection(tenantID int64, userID int) ([]WalletReconcileFinding, error) {
	if DB == nil {
		return nil, errors.New("database not initialized")
	}

	type mismatchRow struct {
		TenantId  int64 `gorm:"column:tenant_id"`
		UserId    int   `gorm:"column:user_id"`
		UserQuota int64 `gorm:"column:user_quota"`
		LotSum    int64 `gorm:"column:lot_sum"`
	}

	var candidates []mismatchRow
	readSnapshot := func(tx *gorm.DB) error {
		args := []any{}
		where := []string{"1 = 1"}
		if tenantID > 0 {
			where = append(where, "u.tenant_id = ?")
			args = append(args, tenantID)
		}
		if userID > 0 {
			where = append(where, "u.id = ?")
			args = append(args, userID)
		}
		query := fmt.Sprintf(`
SELECT u.tenant_id AS tenant_id, u.id AS user_id, u.quota AS user_quota, COALESCE(l.lot_sum, 0) AS lot_sum
FROM users u
LEFT JOIN (
	SELECT tenant_id, user_id, COALESCE(SUM(remaining_quota), 0) AS lot_sum
	FROM wallet_funding_lots
	GROUP BY tenant_id, user_id
) l ON l.tenant_id = u.tenant_id AND l.user_id = u.id
WHERE %s AND u.quota <> COALESCE(l.lot_sum, 0)
ORDER BY u.id ASC`, strings.Join(where, " AND "))
		return tx.Raw(query, args...).Scan(&candidates).Error
	}

	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		if err := DB.Transaction(readSnapshot, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}); err != nil {
			return nil, err
		}
	} else {
		if err := readSnapshot(DB); err != nil {
			return nil, err
		}
	}

	findings := make([]WalletReconcileFinding, 0, len(candidates))
	for _, cand := range candidates {
		var finding *WalletReconcileFinding
		err := DB.Transaction(func(tx *gorm.DB) error {
			user, err := lockUserForWalletTx(tx, cand.TenantId, cand.UserId)
			if err != nil {
				return err
			}
			uQuota, lotSum, verifyErr := VerifyWalletProjectionTx(tx, user.TenantId, user.Id)
			if verifyErr == nil {
				// Race resolved cleanly under lock; do not false-positive freeze.
				return nil
			}
			var existing WalletFundingHold
			err = lockForUpdate(tx).
				Where("tenant_id = ? AND user_id = ? AND status = ?", user.TenantId, user.Id, WalletHoldStatusActive).
				Order("id desc").
				First(&existing).Error
			if err == nil {
				finding = &WalletReconcileFinding{
					TenantId:          user.TenantId,
					UserId:            user.Id,
					UserQuotaObserved: uQuota,
					LotSumObserved:    lotSum,
					DiscrepancyQuota:  uQuota - lotSum,
					HoldId:            existing.Id,
					NewlyFrozen:       false,
				}
				return nil
			}
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			hold := WalletFundingHold{
				TenantId:          user.TenantId,
				UserId:            user.Id,
				UserQuotaObserved: uQuota,
				LotSumObserved:    lotSum,
				DiscrepancyQuota:  uQuota - lotSum,
				Reason:            fmt.Sprintf("wallet projection mismatch: users.quota=%d lot_sum=%d", uQuota, lotSum),
				Status:            WalletHoldStatusActive,
			}
			if err := tx.Create(&hold).Error; err != nil {
				return err
			}
			common.SysError(common.LogText("CRITICAL wallet projection mismatch frozen: tenant_id=%d user_id=%d user_quota=%d lot_sum=%d hold_id=%d",
				user.TenantId, user.Id, uQuota, lotSum, hold.Id))
			finding = &WalletReconcileFinding{
				TenantId:          user.TenantId,
				UserId:            user.Id,
				UserQuotaObserved: uQuota,
				LotSumObserved:    lotSum,
				DiscrepancyQuota:  uQuota - lotSum,
				HoldId:            hold.Id,
				NewlyFrozen:       true,
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		if finding != nil {
			findings = append(findings, *finding)
		}
	}
	return findings, nil
}

// RecordWalletPendingEvent durably stores a payment/refund/in-flight settle event
// received while a wallet is frozen. Callers must ONLY acknowledge webhook receipt
// after this independent transaction commits.
func RecordWalletPendingEvent(event *WalletPendingEvent) (*WalletPendingEvent, bool, error) {
	if DB == nil {
		return nil, false, errors.New("database not initialized")
	}
	if event == nil || event.TenantId <= 0 || event.UserId <= 0 || strings.TrimSpace(event.IdempotencyKey) == "" {
		return nil, false, ErrWalletPendingEventInvalid
	}
	var saved WalletPendingEvent
	var duplicate bool
	err := DB.Transaction(func(tx *gorm.DB) error {
		var existing WalletPendingEvent
		if err := tx.Where("idempotency_key = ?", event.IdempotencyKey).First(&existing).Error; err == nil {
			saved = existing
			duplicate = true
			return nil
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if event.HoldId == 0 {
			if _, hold, err := IsUserWalletFrozenTx(tx, event.TenantId, event.UserId); err == nil && hold != nil {
				event.HoldId = hold.Id
			}
		}
		if event.Status == "" {
			event.Status = WalletPendingStatusPending
		}
		if err := tx.Create(event).Error; err != nil {
			// Concurrent duplicate insert hits unique index -> read existing idempotently.
			var retry WalletPendingEvent
			if rerr := tx.Where("idempotency_key = ?", event.IdempotencyKey).First(&retry).Error; rerr == nil {
				saved = retry
				duplicate = true
				return nil
			}
			return err
		}
		saved = *event
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	return &saved, duplicate, nil
}

type WalletPendingReplayPayload struct {
	SourceKey        string                `json:"source_key,omitempty"`
	OperationId      string                `json:"operation_id,omitempty"`
	Allocations      []WalletLotAllocation `json:"allocations,omitempty"`
	RepayDebt        bool                  `json:"repay_debt,omitempty"`
	AllowDebt        bool                  `json:"allow_debt,omitempty"`
	ReverseDebtQuota int64                 `json:"reverse_debt_quota,omitempty"`
	Note             string                `json:"note,omitempty"`
}

// ResolveWalletFundingHold verifies under row lock that the user's P0 projection
// has been corrected by Root, unfreezes the hold, and automatically replays all
// pending events in order (each taking effect at most once).
func ResolveWalletFundingHold(holdID int64, rootUserID int, reason string, adjustmentNote string) (*WalletFundingHold, int, error) {
	if DB == nil {
		return nil, 0, errors.New("database not initialized")
	}
	if holdID <= 0 {
		return nil, 0, ErrWalletHoldNotFound
	}
	if strings.TrimSpace(reason) == "" {
		return nil, 0, ErrCompensationReasonRequired
	}
	var resolved WalletFundingHold
	err := DB.Transaction(func(tx *gorm.DB) error {
		var hold WalletFundingHold
		if err := lockForUpdate(tx).First(&hold, holdID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrWalletHoldNotFound
			}
			return err
		}
		if hold.Status == WalletHoldStatusResolved {
			resolved = hold
			return nil
		}
		user, err := lockUserForWalletTx(tx, hold.TenantId, hold.UserId)
		if err != nil {
			return err
		}
		if _, _, err := VerifyWalletProjectionTx(tx, user.TenantId, user.Id); err != nil {
			return ErrWalletHoldStillMismatch
		}
		now := time.Now().Unix()
		note := strings.TrimSpace(reason)
		if strings.TrimSpace(adjustmentNote) != "" {
			note = note + " | " + strings.TrimSpace(adjustmentNote)
		}
		if err := tx.Model(&WalletFundingHold{}).Where("id = ?", hold.Id).Updates(map[string]any{
			"status":       WalletHoldStatusResolved,
			"resolved_by":  rootUserID,
			"resolved_at":  now,
			"resolve_note": note,
		}).Error; err != nil {
			return err
		}
		hold.Status = WalletHoldStatusResolved
		hold.ResolvedBy = rootUserID
		hold.ResolvedAt = &now
		hold.ResolveNote = note
		resolved = hold
		return nil
	})
	if err != nil {
		return nil, 0, err
	}

	replayed, err := ReplayPendingWalletEvents(resolved.TenantId, resolved.UserId)
	if err != nil {
		return &resolved, replayed, err
	}
	return &resolved, replayed, nil
}

// ReplayPendingWalletEvents replays pending events for an unfrozen user in id order.
// Every event executes inside its own idempotent transaction and is marked replayed
// in the same transaction so crashes before or after never double-credit.
func ReplayPendingWalletEvents(tenantID int64, userID int) (int, error) {
	if DB == nil {
		return 0, errors.New("database not initialized")
	}
	var events []WalletPendingEvent
	if err := DB.Where("tenant_id = ? AND user_id = ? AND status = ?", tenantID, userID, WalletPendingStatusPending).
		Order("id asc").
		Find(&events).Error; err != nil {
		return 0, err
	}
	replayedCount := 0
	for _, ev := range events {
		var didReplay bool
		var delta int64
		err := DB.Transaction(func(tx *gorm.DB) error {
			var current WalletPendingEvent
			if err := lockForUpdate(tx).First(&current, ev.Id).Error; err != nil {
				return err
			}
			if current.Status == WalletPendingStatusReplayed {
				return nil
			}
			var payload WalletPendingReplayPayload
			if strings.TrimSpace(current.PayloadJson) != "" {
				_ = common.UnmarshalJsonStr(current.PayloadJson, &payload)
			}
			switch current.EventType {
			case WalletPendingEventPaymentCredit, WalletPendingEventPrepaidRedeem:
				sourceKey := payload.SourceKey
				if sourceKey == "" {
					sourceKey = current.IdempotencyKey
				}
				res, err := CreditWalletWithLotTx(tx, CreditWalletLotRequest{
					TenantId:          current.TenantId,
					UserId:            current.UserId,
					SourceType:        current.SourceType,
					SourceKey:         sourceKey,
					RefType:           current.RefType,
					RefId:             current.RefId,
					NetCollectedMinor: current.NetCollectedMinor,
					IssuedQuota:       current.QuotaAmount,
					RepayDebt:         true,
					OperationId:       payload.OperationId,
					Note:              payload.Note,
				})
				if err != nil {
					return err
				}
				if !res.IdempotentReplay {
					delta = res.WalletQuotaAdded
				}
				if current.EventType == WalletPendingEventPaymentCredit && current.RefType == "topup" && current.RefId > 0 && tx.Migrator().HasTable(&TopUp{}) {
					if err := tx.Model(&TopUp{}).Where("id = ?", current.RefId).Updates(map[string]any{
						"status":              common.TopUpStatusSuccess,
						"complete_time":       time.Now().Unix(),
						"net_collected_minor": current.NetCollectedMinor,
					}).Error; err != nil {
						return err
					}
				}
			case WalletPendingEventRefund:
				res, err := RefundWalletLotsTx(tx, RefundWalletLotsRequest{
					TenantId:    current.TenantId,
					UserId:      current.UserId,
					Allocations: payload.Allocations,
					RepayDebt:   payload.RepayDebt,
					ActionKey:   current.IdempotencyKey,
					RefType:     current.RefType,
					RefId:       current.RefId,
					OperationId: payload.OperationId,
					Note:        payload.Note,
				})
				if err != nil {
					return err
				}
				if !res.IdempotentReplay {
					delta = res.WalletQuotaAdded
				}
			case WalletPendingEventInFlightSettle:
				if payload.ReverseDebtQuota > 0 {
					if _, err := ReverseOpenWalletDebt(tx, current.TenantId, current.UserId, payload.ReverseDebtQuota, payload.OperationId); err != nil {
						return err
					}
				}
				if current.QuotaAmount > 0 {
					// Additional debit for in-flight settle.
					res, err := DebitWalletLotsTx(tx, DebitWalletLotsRequest{
						TenantId:    current.TenantId,
						UserId:      current.UserId,
						Amount:      current.QuotaAmount,
						ActionType:  WalletActionSettleDebit,
						OperationId: payload.OperationId,
						AllowDebt:   payload.AllowDebt,
						Note:        payload.Note,
					})
					if err != nil {
						return err
					}
					delta = -res.WalletQuotaDeducted
				} else if current.QuotaAmount < 0 && len(payload.Allocations) > 0 {
					res, err := RefundWalletLotsTx(tx, RefundWalletLotsRequest{
						TenantId:    current.TenantId,
						UserId:      current.UserId,
						Allocations: payload.Allocations,
						RepayDebt:   payload.RepayDebt,
						ActionKey:   current.IdempotencyKey,
						ActionType:  WalletActionSettleRefund,
						RefType:     current.RefType,
						RefId:       current.RefId,
						OperationId: payload.OperationId,
						Note:        payload.Note,
					})
					if err != nil {
						return err
					}
					if !res.IdempotentReplay {
						delta = res.WalletQuotaAdded
					}
				}
			default:
				return ErrWalletPendingEventInvalid
			}
			now := time.Now().Unix()
			if err := tx.Model(&WalletPendingEvent{}).Where("id = ?", current.Id).Updates(map[string]any{
				"status":      WalletPendingStatusReplayed,
				"replayed_at": now,
				"last_error":  "",
			}).Error; err != nil {
				return err
			}
			didReplay = true
			return nil
		})
		if err != nil {
			_ = DB.Model(&WalletPendingEvent{}).Where("id = ?", ev.Id).Update("last_error", err.Error()).Error
			return replayedCount, err
		}
		if didReplay {
			replayedCount++
			if delta != 0 {
				SyncUserQuotaCacheDelta(userID, delta, "wallet pending replay")
			}
		}
	}
	return replayedCount, nil
}

func SyncUserQuotaCacheDelta(userId int, delta int64, operation string) {
	if delta == 0 {
		return
	}
	if err := cacheIncrUserQuota(userId, delta); err != nil {
		common.SysLog(common.LogText("failed to sync %s delta to user quota cache: %s", operation, err.Error()))
	}
}

func GetWalletSummary(tenantID int64, userID int) (*WalletSummary, error) {
	if DB == nil {
		return nil, errors.New("database not initialized")
	}
	var user User
	if err := DB.Select("id", "tenant_id", "quota").First(&user, userID).Error; err != nil {
		return nil, err
	}
	if tenantID > 0 && user.TenantId != tenantID {
		return nil, ErrWalletTenantMismatch
	}
	summary := &WalletSummary{
		TenantId: user.TenantId,
		UserId:   user.Id,
		Quota:    user.Quota,
		Lots:     []WalletFundingLot{},
	}
	var lots []WalletFundingLot
	if err := DB.Where("tenant_id = ? AND user_id = ?", user.TenantId, user.Id).Order("id desc").Find(&lots).Error; err != nil {
		return nil, err
	}
	summary.Lots = make([]WalletFundingLot, 0, len(lots))
	for _, lot := range lots {
		switch lot.SourceType {
		case WalletLotSourceCustomerPaid:
			summary.CustomerPaidQuota += lot.RemainingQuota
		case WalletLotSourceMerchantPrepaid:
			summary.MerchantPrepaidQuota += lot.RemainingQuota
		case WalletLotSourceManualCompensation:
			summary.ManualCompensationQuota += lot.RemainingQuota
		}
		if lot.SourceType != WalletLotSourceMerchantPrepaid {
			summary.Lots = append(summary.Lots, lot)
		}
	}
	var debtSum int64
	if err := DB.Model(&WalletDebtReceivable{}).
		Where("tenant_id = ? AND user_id = ? AND status = ?", user.TenantId, user.Id, WalletDebtStatusOpen).
		Select("COALESCE(SUM(remaining_quota), 0)").
		Scan(&debtSum).Error; err != nil {
		return nil, err
	}
	summary.OutstandingDebtQuota = debtSum

	if frozen, hold, err := IsUserWalletFrozenTx(DB, user.TenantId, user.Id); err == nil && frozen && hold != nil {
		summary.Frozen = true
		summary.HoldId = hold.Id
		summary.HoldReason = hold.Reason
	}
	var pendingCount int64
	if err := DB.Model(&WalletPendingEvent{}).
		Where("tenant_id = ? AND user_id = ? AND status = ?", user.TenantId, user.Id, WalletPendingStatusPending).
		Count(&pendingCount).Error; err == nil {
		summary.PendingReplayCount = pendingCount
	}
	return summary, nil
}

func ListWalletFundingActions(tenantID int64, userID int, page int, pageSize int) ([]WalletFundingAction, int64, error) {
	if DB == nil {
		return nil, 0, errors.New("database not initialized")
	}
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 100 {
		pageSize = 20
	}
	q := DB.Model(&WalletFundingAction{}).
		Where("tenant_id = ? AND user_id = ?", tenantID, userID).
		Where("COALESCE(source_type, '') <> ?", WalletLotSourceMerchantPrepaid)
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var items []WalletFundingAction
	if err := q.Order("id desc").Offset((page - 1) * pageSize).Limit(pageSize).Find(&items).Error; err != nil {
		return nil, 0, err
	}
	if err := enrichWalletFundingActions(tenantID, userID, items); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// enrichWalletFundingActions fills display-only credited/repaid/wallet columns
// by correlating credit actions with their debt repayments. Stored action rows
// keep their net quota_delta so wallet projections remain unchanged.
func enrichWalletFundingActions(tenantID int64, userID int, items []WalletFundingAction) error {
	if len(items) == 0 {
		return nil
	}
	lotIDs := make([]int64, 0, len(items))
	for i := range items {
		if items[i].FundingLotId > 0 {
			lotIDs = append(lotIDs, items[i].FundingLotId)
		}
	}
	lotSourceKeys := map[int64]string{}
	if len(lotIDs) > 0 {
		var lots []WalletFundingLot
		if err := DB.Select("id", "source_key").Where("tenant_id = ? AND user_id = ? AND id IN ?", tenantID, userID, lotIDs).Find(&lots).Error; err != nil {
			return err
		}
		for i := range lots {
			lotSourceKeys[lots[i].Id] = lots[i].SourceKey
		}
	}

	type itemMeta struct {
		sourceKey    string
		receivableID int64
		isRepay      bool
	}
	metas := make([]itemMeta, len(items))
	sourceKeySet := map[string]struct{}{}
	for i := range items {
		action := &items[i]
		if action.ActionType == WalletActionRepayDebt && action.ActionKey != nil {
			if sourceKey, receivableID, ok := splitRepayActionKey(*action.ActionKey); ok {
				metas[i] = itemMeta{sourceKey: sourceKey, receivableID: receivableID, isRepay: true}
				sourceKeySet[sourceKey] = struct{}{}
				continue
			}
		}
		if sourceKey := lotSourceKeys[action.FundingLotId]; sourceKey != "" {
			metas[i].sourceKey = sourceKey
			if action.QuotaDelta > 0 {
				sourceKeySet[sourceKey] = struct{}{}
			}
		}
	}

	repaidBySource := map[string]int64{}
	repaidBySourceReceivable := map[string]int64{}
	if len(sourceKeySet) > 0 {
		sourceKeys := make([]string, 0, len(sourceKeySet))
		for key := range sourceKeySet {
			sourceKeys = append(sourceKeys, key)
		}
		var repayments []WalletDebtRepayment
		if err := DB.Where("tenant_id = ? AND user_id = ? AND reversed = ? AND source_key IN ?", tenantID, userID, false, sourceKeys).
			Find(&repayments).Error; err != nil {
			return err
		}
		for i := range repayments {
			rep := &repayments[i]
			repaidBySource[rep.SourceKey] += rep.RepaidQuota
			key := fmt.Sprintf("%s:%d", rep.SourceKey, rep.ReceivableId)
			repaidBySourceReceivable[key] += rep.RepaidQuota
		}
	}

	for i := range items {
		action := &items[i]
		meta := metas[i]
		if meta.isRepay {
			key := fmt.Sprintf("%s:%d", meta.sourceKey, meta.receivableID)
			repaid := repaidBySourceReceivable[key]
			if repaid > 0 {
				action.RepaidQuota = repaid
			}
			continue
		}
		if action.QuotaDelta <= 0 || meta.sourceKey == "" {
			continue
		}
		var repaid int64
		if action.SourceType != WalletLotSourceManualCompensation {
			repaid = repaidBySource[meta.sourceKey]
		}
		action.RepaidQuota = repaid
		action.CreditedQuota = action.QuotaDelta + repaid
		action.WalletQuota = action.QuotaDelta
	}
	return nil
}

func ListWalletFundingHolds(status string, tenantID int64, userID int, page int, pageSize int) ([]WalletFundingHold, int64, int64, error) {
	if DB == nil {
		return nil, 0, 0, errors.New("database not initialized")
	}
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 100 {
		pageSize = 20
	}
	q := DB.Model(&WalletFundingHold{})
	if status != "" {
		q = q.Where("status = ?", status)
	}
	if tenantID > 0 {
		q = q.Where("tenant_id = ?", tenantID)
	}
	if userID > 0 {
		q = q.Where("user_id = ?", userID)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, 0, err
	}
	var items []WalletFundingHold
	if err := q.Order("id desc").Offset((page - 1) * pageSize).Limit(pageSize).Find(&items).Error; err != nil {
		return nil, 0, 0, err
	}
	var pendingReplayCount int64
	pq := DB.Model(&WalletPendingEvent{}).Where("status = ?", WalletPendingStatusPending)
	if tenantID > 0 {
		pq = pq.Where("tenant_id = ?", tenantID)
	}
	if userID > 0 {
		pq = pq.Where("user_id = ?", userID)
	}
	if err := pq.Count(&pendingReplayCount).Error; err != nil {
		return nil, 0, 0, err
	}
	return items, total, pendingReplayCount, nil
}
