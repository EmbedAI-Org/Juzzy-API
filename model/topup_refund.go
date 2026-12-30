package model

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

var (
	ErrTopUpRefundNotAllowed     = common.NewMessage("top-up order cannot be refunded")
	ErrTopUpNothingToRefund      = common.NewMessage("top-up order has no refundable paid balance")
	ErrTopUpRefundExceedsBalance = common.NewMessage("top-up refund exceeds refundable paid balance")
)

// PaidTopUpRefundRequest records an original-order refund of the remaining
// customer-paid wallet balance of a successful top-up order. RefundMinor == 0
// refunds every whole minor unit (fen) still held in the original funding lot.
type PaidTopUpRefundRequest struct {
	TenantID    int64
	TradeNo     string
	RefundMinor int64
	Reason      string
	OperatorID  int
}

type PaidTopUpRefundResult struct {
	TopUp         *TopUp
	UserID        int
	RefundedMinor int64
	RefundedQuota int64
	AlreadyDone   bool
}

// RefundPaidTopUpOrder refunds a successful paid top-up through its original
// order, then synchronizes the user quota cache after commit.
func RefundPaidTopUpOrder(req PaidTopUpRefundRequest) (*PaidTopUpRefundResult, error) {
	var result *PaidTopUpRefundResult
	err := DB.Transaction(func(tx *gorm.DB) error {
		var txErr error
		result, txErr = RefundPaidTopUpOrderTx(tx, req)
		return txErr
	})
	if err != nil {
		return nil, err
	}
	if result != nil && !result.AlreadyDone && result.RefundedQuota > 0 {
		SyncUserQuotaCacheDelta(result.UserID, -result.RefundedQuota, "paid topup refund")
	}
	return result, nil
}

// RefundPaidTopUpOrderTx performs the original-order refund atomically:
// it reduces the order net collected amount, the original customer_paid lot
// (remaining, commissionable remaining and net collected), and the users.quota
// projection inside one transaction. Historical consumption and revenue shares
// are never touched, and the P0 wallet projection is verified before commit.
func RefundPaidTopUpOrderTx(tx *gorm.DB, req PaidTopUpRefundRequest) (*PaidTopUpRefundResult, error) {
	if tx == nil {
		return nil, errors.New("transaction is required")
	}
	req.TradeNo = strings.TrimSpace(req.TradeNo)
	if req.TenantID <= 0 || req.TradeNo == "" || req.RefundMinor < 0 {
		return nil, ErrTopUpRefundNotAllowed
	}

	var probe TopUp
	if err := tx.Where("tenant_id = ? AND trade_no = ?", req.TenantID, req.TradeNo).Order("id desc").First(&probe).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrTopUpNotFound
		}
		return nil, err
	}
	if probe.OrderType != "" && probe.OrderType != PaymentOrderTypeTopUp {
		return nil, ErrTopUpRefundNotAllowed
	}
	// Global wallet lock order: user row first, then order and funding lots.
	user, err := lockUserForWalletTx(tx, req.TenantID, probe.UserId)
	if err != nil {
		return nil, err
	}
	var topUp TopUp
	if err := lockForUpdate(tx).Where("id = ? AND tenant_id = ?", probe.Id, req.TenantID).First(&topUp).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrTopUpNotFound
		}
		return nil, err
	}
	if topUp.OrderType != "" && topUp.OrderType != PaymentOrderTypeTopUp {
		return nil, ErrTopUpRefundNotAllowed
	}
	if topUp.Status != common.TopUpStatusSuccess {
		return nil, ErrTopUpStatusInvalid
	}
	paidMinor := paidTopUpPaidMinor(&topUp)
	if paidMinor <= 0 {
		return nil, ErrTopUpRefundNotAllowed
	}
	if topUp.RefundedMinor < 0 || topUp.RefundedMinor > paidMinor {
		return nil, ErrWalletProjectionMismatch
	}
	remainingOrderMinor := paidMinor - topUp.RefundedMinor

	sourceKey := fmt.Sprintf("topup:%d:customer_paid", topUp.Id)
	var lot WalletFundingLot
	err = lockForUpdate(tx).Where(
		"tenant_id = ? AND user_id = ? AND source_type = ? AND source_key = ?",
		user.TenantId, user.Id, WalletLotSourceCustomerPaid, sourceKey,
	).First(&lot).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = lockForUpdate(tx).Where(
			"tenant_id = ? AND user_id = ? AND source_type = ? AND ref_type = ? AND ref_id = ?",
			user.TenantId, user.Id, WalletLotSourceCustomerPaid, "topup", int64(topUp.Id),
		).Order("id asc").First(&lot).Error
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		if topUp.RefundedMinor > 0 {
			return &PaidTopUpRefundResult{TopUp: &topUp, UserID: topUp.UserId, AlreadyDone: true}, nil
		}
		return nil, ErrTopUpNothingToRefund
	}
	if err != nil {
		return nil, err
	}
	if remainingOrderMinor <= 0 {
		if lot.RemainingQuota > 0 {
			return nil, ErrWalletProjectionMismatch
		}
		return &PaidTopUpRefundResult{TopUp: &topUp, UserID: topUp.UserId, AlreadyDone: true}, nil
	}
	if lot.RemainingQuota <= 0 {
		if topUp.RefundedMinor > 0 {
			return &PaidTopUpRefundResult{TopUp: &topUp, UserID: topUp.UserId, AlreadyDone: true}, nil
		}
		return nil, ErrTopUpNothingToRefund
	}

	frozen, _, err := IsUserWalletFrozenTx(tx, user.TenantId, user.Id)
	if err != nil {
		return nil, err
	}
	if frozen {
		return nil, ErrWalletFrozen
	}
	var pendingEvents int64
	if err := tx.Model(&WalletPendingEvent{}).
		Where("tenant_id = ? AND user_id = ? AND status = ?", user.TenantId, user.Id, WalletPendingStatusPending).
		Count(&pendingEvents).Error; err != nil {
		return nil, err
	}
	if pendingEvents > 0 {
		return nil, ErrWalletPendingEventInvalid
	}
	if _, _, err := VerifyWalletProjectionTx(tx, user.TenantId, user.Id); err != nil {
		return nil, err
	}

	refundableMaxMinor := lot.RemainingQuota / QuotaPerMinorUnit
	if refundableMaxMinor > remainingOrderMinor {
		refundableMaxMinor = remainingOrderMinor
	}
	refundMinor := req.RefundMinor
	if refundMinor == 0 {
		refundMinor = refundableMaxMinor
	}
	if refundMinor <= 0 {
		if topUp.RefundedMinor > 0 && lot.RemainingQuota < QuotaPerMinorUnit {
			return &PaidTopUpRefundResult{TopUp: &topUp, UserID: topUp.UserId, AlreadyDone: true}, nil
		}
		return nil, ErrTopUpNothingToRefund
	}
	if refundMinor > refundableMaxMinor {
		return nil, ErrTopUpRefundExceedsBalance
	}
	if refundMinor > common.MaxWalletQuota/QuotaPerMinorUnit {
		return nil, ErrWalletQuotaLimitExceeded
	}
	refundQuota := refundMinor * QuotaPerMinorUnit
	if refundQuota <= 0 || refundQuota > lot.RemainingQuota {
		return nil, ErrTopUpRefundExceedsBalance
	}

	newOrderNet := remainingOrderMinor - refundMinor
	// Refunded money must still leave the order's net collected amount covering
	// every commissionable quota already consumed from this lot.
	priorRefundQuota := topUp.RefundedMinor * QuotaPerMinorUnit
	commissionableConsumed := lot.IssuedQuota - lot.RemainingQuota - priorRefundQuota
	if commissionableConsumed < 0 {
		commissionableConsumed = 0
	}
	if commissionableConsumed > 0 && newOrderNet*QuotaPerMinorUnit < commissionableConsumed {
		return nil, ErrTopUpRefundExceedsBalance
	}
	newLotNet := lot.NetCollectedMinor - refundMinor
	if newLotNet < 0 {
		return nil, ErrWalletProjectionMismatch
	}

	refundComm := min(refundQuota, lot.CommissionableRemaining)
	newRemaining := lot.RemainingQuota - refundQuota
	newCommissionable := lot.CommissionableRemaining - refundComm
	newStatus := WalletLotStatusActive
	if newRemaining == 0 {
		newStatus = WalletLotStatusRefunded
	}
	now := time.Now().Unix()

	res := tx.Model(&WalletFundingLot{}).
		Where("id = ? AND version = ?", lot.Id, lot.Version).
		Updates(map[string]any{
			"remaining_quota":          newRemaining,
			"commissionable_remaining": newCommissionable,
			"net_collected_minor":      newLotNet,
			"status":                   newStatus,
			"version":                  lot.Version + 1,
			"updated_at":               now,
		})
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected != 1 {
		return nil, ErrWalletProjectionMismatch
	}

	res = tx.Model(&User{}).
		Where("id = ? AND quota >= ?", user.Id, refundQuota).
		Update("quota", gorm.Expr("quota - ?", refundQuota))
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected != 1 {
		return nil, ErrWalletProjectionMismatch
	}

	newRefundedMinor := topUp.RefundedMinor + refundMinor
	res = tx.Model(&TopUp{}).
		Where("id = ? AND tenant_id = ?", topUp.Id, topUp.TenantId).
		Updates(map[string]any{
			"refunded_minor":      newRefundedMinor,
			"net_collected_minor": newOrderNet,
		})
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected != 1 {
		return nil, ErrTopUpNotFound
	}

	var existingRefundActions int64
	if err := tx.Model(&WalletFundingAction{}).
		Where("tenant_id = ? AND user_id = ? AND funding_lot_id = ? AND action_type = ?",
			user.TenantId, user.Id, lot.Id, WalletActionRefund).
		Count(&existingRefundActions).Error; err != nil {
		return nil, err
	}
	actionKey := fmt.Sprintf("paid_topup_refund:%d:lot:%d:seq:%d", topUp.Id, lot.Id, existingRefundActions+1)
	note := strings.TrimSpace(req.Reason)
	if note == "" {
		note = "original top-up order refund"
	}
	action := WalletFundingAction{
		TenantId:            user.TenantId,
		UserId:              user.Id,
		FundingLotId:        lot.Id,
		ActionType:          WalletActionRefund,
		ActionKey:           &actionKey,
		SourceType:          WalletLotSourceCustomerPaid,
		QuotaDelta:          -refundQuota,
		CommissionableDelta: -refundComm,
		RefType:             "topup",
		RefId:               int64(topUp.Id),
		OperationId:         fmt.Sprintf("topup_refund:%d", topUp.Id),
		Note:                note,
		CreatedAt:           now,
	}
	if err := tx.Create(&action).Error; err != nil {
		return nil, err
	}

	if _, _, err := VerifyWalletProjectionTx(tx, user.TenantId, user.Id); err != nil {
		return nil, err
	}

	topUp.RefundedMinor = newRefundedMinor
	topUp.NetCollectedMinor = newOrderNet
	lot.RemainingQuota = newRemaining
	lot.CommissionableRemaining = newCommissionable
	lot.NetCollectedMinor = newLotNet
	lot.Status = newStatus
	lot.Version++
	return &PaidTopUpRefundResult{
		TopUp:         &topUp,
		UserID:        user.Id,
		RefundedMinor: refundMinor,
		RefundedQuota: refundQuota,
	}, nil
}
