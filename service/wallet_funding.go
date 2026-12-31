package service

import (
	"errors"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
)

// CreditWalletWithLot executes a source-backed wallet credit inside a DB transaction
// and synchronizes the user quota cache on commit.
func CreditWalletWithLot(req model.CreditWalletLotRequest) (*model.CreditWalletLotResult, error) {
	var result *model.CreditWalletLotResult
	err := model.DB.Transaction(func(tx *gorm.DB) error {
		var txErr error
		result, txErr = model.CreditWalletWithLotTx(tx, req)
		return txErr
	})
	if err != nil {
		return nil, err
	}
	if result != nil && !result.IdempotentReplay && result.WalletQuotaAdded > 0 {
		model.SyncUserQuotaCacheDelta(req.UserId, result.WalletQuotaAdded, "wallet lot credit/refund")
	}
	if result != nil && model.BillingOperationsAvailable() {
		_, _ = RunBillingProjectionPass(50)
	}
	return result, nil
}

// DebitWalletLots atomically deducts from a user's funding lots (manual_compensation first,
// then customer_paid/merchant_prepaid) and updates users.quota with P0 verification.
func DebitWalletLots(req model.DebitWalletLotsRequest) (*model.DebitWalletLotsResult, error) {
	var result *model.DebitWalletLotsResult
	err := model.DB.Transaction(func(tx *gorm.DB) error {
		var txErr error
		result, txErr = model.DebitWalletLotsTx(tx, req)
		return txErr
	})
	if err != nil {
		return nil, err
	}
	if result != nil && result.WalletQuotaDeducted > 0 {
		model.SyncUserQuotaCacheDelta(req.UserId, -result.WalletQuotaDeducted, "wallet lot debit")
	}
	return result, nil
}

// RefundWalletLots restores refunded quota to original funding lots (or repays debt first
// for paid/prepaid sources) with P0 verification.
func RefundWalletLots(req model.RefundWalletLotsRequest) (*model.RefundWalletLotsResult, error) {
	var result *model.RefundWalletLotsResult
	err := model.DB.Transaction(func(tx *gorm.DB) error {
		var txErr error
		result, txErr = model.RefundWalletLotsTx(tx, req)
		return txErr
	})
	if err != nil {
		return nil, err
	}
	if result != nil && !result.IdempotentReplay && result.WalletQuotaAdded > 0 {
		model.SyncUserQuotaCacheDelta(req.UserId, result.WalletQuotaAdded, "wallet lot credit/refund")
	}
	if result != nil && model.BillingOperationsAvailable() {
		_, _ = RunBillingProjectionPass(50)
	}
	return result, nil
}

// ReceivePaymentCreditWithHoldGuard tries to credit a verified payment/prepaid receipt.
// If the user wallet is frozen or has a projection discrepancy, it persists a durable
// WalletPendingEvent in an independent transaction before confirming receipt.
// Returns (creditResult, deferredPendingEvent, err).
func ReceivePaymentCreditWithHoldGuard(req model.CreditWalletLotRequest, eventType string, idempotencyKey string, actionSeq int) (*model.CreditWalletLotResult, *model.WalletPendingEvent, error) {
	res, err := CreditWalletWithLot(req)
	if err == nil {
		return res, nil, nil
	}
	if !errors.Is(err, model.ErrWalletFrozen) && !errors.Is(err, model.ErrWalletProjectionMismatch) {
		return nil, nil, err
	}
	// If mismatch wasn't frozen yet, trigger reconciliation to freeze first.
	if errors.Is(err, model.ErrWalletProjectionMismatch) {
		_, _ = model.ReconcileWalletProjection(req.TenantId, req.UserId)
	}
	payloadBytes, _ := common.Marshal(model.WalletPendingReplayPayload{
		SourceKey:   req.SourceKey,
		OperationId: req.OperationId,
		RepayDebt:   req.RepayDebt,
		Note:        req.Note,
	})
	pending, _, perr := model.RecordWalletPendingEvent(&model.WalletPendingEvent{
		TenantId:          req.TenantId,
		UserId:            req.UserId,
		EventType:         eventType,
		IdempotencyKey:    idempotencyKey,
		SourceType:        req.SourceType,
		RefType:           req.RefType,
		RefId:             req.RefId,
		ActionSequence:    actionSeq,
		NetCollectedMinor: req.NetCollectedMinor,
		QuotaAmount:       req.IssuedQuota,
		PayloadJson:       string(payloadBytes),
		Status:            model.WalletPendingStatusPending,
	})
	if perr != nil {
		return nil, nil, perr
	}
	return nil, pending, nil
}

// ReceiveRefundWithHoldGuard attempts to apply a refund to original lots, and defers
// durably into WalletPendingEvent when the wallet is frozen or mismatched.
func ReceiveRefundWithHoldGuard(req model.RefundWalletLotsRequest, idempotencyKey string, actionSeq int) (*model.RefundWalletLotsResult, *model.WalletPendingEvent, error) {
	res, err := RefundWalletLots(req)
	if err == nil {
		return res, nil, nil
	}
	if !errors.Is(err, model.ErrWalletFrozen) && !errors.Is(err, model.ErrWalletProjectionMismatch) {
		return nil, nil, err
	}
	if errors.Is(err, model.ErrWalletProjectionMismatch) {
		_, _ = model.ReconcileWalletProjection(req.TenantId, req.UserId)
	}
	var totalQuota int64
	for _, a := range req.Allocations {
		totalQuota += a.Quota
	}
	payloadBytes, _ := common.Marshal(model.WalletPendingReplayPayload{
		OperationId: req.OperationId,
		Allocations: req.Allocations,
		RepayDebt:   req.RepayDebt,
		Note:        req.Note,
	})
	pending, _, perr := model.RecordWalletPendingEvent(&model.WalletPendingEvent{
		TenantId:       req.TenantId,
		UserId:         req.UserId,
		EventType:      model.WalletPendingEventRefund,
		IdempotencyKey: idempotencyKey,
		RefType:        req.RefType,
		RefId:          req.RefId,
		ActionSequence: actionSeq,
		QuotaAmount:    totalQuota,
		PayloadJson:    string(payloadBytes),
		Status:         model.WalletPendingStatusPending,
	})
	if perr != nil {
		return nil, nil, perr
	}
	return nil, pending, nil
}

func ReconcileWalletProjection(tenantID int64, userID int) ([]model.WalletReconcileFinding, error) {
	return model.ReconcileWalletProjection(tenantID, userID)
}

func ResolveWalletFundingHold(holdID int64, rootUserID int, reason string, adjustmentNote string) (*model.WalletFundingHold, int, error) {
	return model.ResolveWalletFundingHold(holdID, rootUserID, reason, adjustmentNote)
}

func IssueManualCompensation(req model.ManualCompensationRequest) (*model.ManualCompensation, *model.WalletFundingLot, bool, error) {
	return model.IssueManualCompensation(req)
}
