package model

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

type PaidTopUpInput struct {
	TenantId        int64
	UserId          int
	TradeNo         string
	PaymentProvider string
	PaymentMethod   string
	PaidMinor       int64
}

type CompletedPaidTopUp struct {
	TopUp         *TopUp
	Credit        *CreditWalletLotResult
	AlreadyDone   bool
	PendingReplay bool
}

// CreatePaidTopUpOrderTx creates a top-up order with frozen payment snapshots
// (paid_minor, quota_per_unit, quota_to_credit) and the global payment order key
// in the same transaction.
func CreatePaidTopUpOrderTx(tx *gorm.DB, in PaidTopUpInput) (*TopUp, error) {
	if tx == nil {
		return nil, errors.New("transaction is required")
	}
	in.TradeNo = strings.TrimSpace(in.TradeNo)
	if in.TenantId <= 0 || in.UserId <= 0 || in.TradeNo == "" || in.PaidMinor <= 0 || in.PaymentProvider == "" {
		return nil, ErrInvalidTopUpQuota
	}
	quotaToCredit, err := MinorToQuotaStrict(in.PaidMinor)
	if err != nil {
		return nil, err
	}
	topUp := &TopUp{
		TenantId:        in.TenantId,
		UserId:          in.UserId,
		Amount:          in.PaidMinor / 100,
		Money:           float64(in.PaidMinor) / 100,
		TradeNo:         in.TradeNo,
		PaymentMethod:   in.PaymentMethod,
		PaymentProvider: in.PaymentProvider,
		CreateTime:      common.GetTimestamp(),
		Status:          common.TopUpStatusPending,
		OrderType:       PaymentOrderTypeTopUp,
		PaidMinor:       in.PaidMinor,
		QuotaPerUnit:    common.QuotaPerUnit,
		QuotaToCredit:   quotaToCredit,
	}
	if err := tx.Create(topUp).Error; err != nil {
		if isUniqueConstraintError(err) {
			return nil, ErrPaymentOrderKeyExists
		}
		return nil, err
	}
	if err := CreatePaymentOrderKeyTx(tx, &PaymentOrderKey{
		TenantId:   in.TenantId,
		OrderType:  PaymentOrderTypeTopUp,
		TradeNo:    in.TradeNo,
		OrderTable: PaymentOrderTableTopUp,
		OrderId:    int64(topUp.Id),
	}); err != nil {
		return nil, err
	}
	return topUp, nil
}

func paidTopUpQuotaSnapshot(topUp *TopUp) (int64, error) {
	if topUp.QuotaToCredit > 0 {
		if err := common.ValidateWalletQuota(topUp.QuotaToCredit); err != nil {
			return 0, ErrTopUpQuotaLimitExceeded
		}
		return topUp.QuotaToCredit, nil
	}
	if topUp.PaidMinor > 0 {
		return MinorToQuotaStrict(topUp.PaidMinor)
	}
	// Legacy rows created before the payment snapshot existed.
	quota, err := common.WalletQuotaFromDecimalStrict(decimal.NewFromInt(topUp.Amount).Mul(decimal.NewFromInt(common.QuotaPerUnit)))
	if err != nil || quota <= 0 {
		return 0, ErrInvalidTopUpQuota
	}
	return quota, nil
}

func paidTopUpPaidMinor(topUp *TopUp) int64 {
	if topUp == nil {
		return 0
	}
	if topUp.PaidMinor > 0 {
		return topUp.PaidMinor
	}
	if topUp.Money > 0 {
		return int64(topUp.Money*100 + 0.5)
	}
	return 0
}

func paidTopUpCreditRequest(topUp *TopUp, quotaToCredit int64) CreditWalletLotRequest {
	paidMinor := paidTopUpPaidMinor(topUp)
	return CreditWalletLotRequest{
		TenantId:          topUp.TenantId,
		UserId:            topUp.UserId,
		SourceType:        WalletLotSourceCustomerPaid,
		SourceKey:         fmt.Sprintf("topup:%d:customer_paid", topUp.Id),
		RefType:           "topup",
		RefId:             int64(topUp.Id),
		NetCollectedMinor: paidMinor,
		IssuedQuota:       quotaToCredit,
		RepayDebt:         true,
		OperationId:       fmt.Sprintf("topup:%d", topUp.Id),
		Note:              "paid top-up",
	}
}

// CompletePaidTopUp settles a verified payment callback. It resolves the unique
// business order via payment_order_keys(order_type, trade_no), validates the
// persisted provider and order snapshot, marks the order successful, and
// credits wallet funding lots (repaying debt first). When the wallet is frozen
// or the projection is inconsistent, a durable pending event is recorded in an
// independent transaction before acknowledging receipt; the replay is idempotent
// by source key.
func CompletePaidTopUp(orderType, tradeNo, expectedProvider, actualPaymentMethod string, verifiedMinor int64) (*CompletedPaidTopUp, error) {
	orderType, tradeNo = strings.TrimSpace(orderType), strings.TrimSpace(tradeNo)
	topUp := &TopUp{}
	alreadyDone := false
	var credit *CreditWalletLotResult
	creditErr := DB.Transaction(func(tx *gorm.DB) error {
		key, err := FindPaymentOrderKeyTx(tx, orderType, tradeNo)
		if err != nil {
			return err
		}
		if key.OrderType != PaymentOrderTypeTopUp || key.OrderTable != PaymentOrderTableTopUp {
			return ErrPaymentOrderTypeUnsupported
		}
		if err := lockForUpdate(tx).Where("id = ?", key.OrderId).First(topUp).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrTopUpNotFound
			}
			return err
		}
		if topUp.TenantId != 0 && topUp.TenantId != key.TenantId {
			return ErrPaymentOrderTenantMismatch
		}
		if expectedProvider != "" && topUp.PaymentProvider != expectedProvider {
			return ErrPaymentMethodMismatch
		}
		if topUp.Status == common.TopUpStatusSuccess {
			alreadyDone = true
			return nil
		}
		if topUp.Status != common.TopUpStatusPending {
			return ErrTopUpStatusInvalid
		}
		if topUp.PaidMinor > 0 && verifiedMinor != PaymentAmountSkipVerification {
			if verifiedMinor <= 0 || verifiedMinor != topUp.PaidMinor {
				return ErrPaymentAmountMismatch
			}
		}
		quotaSnapshot, quotaErr := paidTopUpQuotaSnapshot(topUp)
		if quotaErr != nil {
			return quotaErr
		}
		maxCurrentQuota, capErr := topUpQuotaMaxCurrent(quotaSnapshot)
		if capErr != nil {
			return capErr
		}
		var walletUser User
		if err := tx.Select("id", "quota").First(&walletUser, topUp.UserId).Error; err != nil {
			return err
		}
		if walletUser.Quota > maxCurrentQuota {
			return ErrTopUpQuotaLimitExceeded
		}
		if actualPaymentMethod != "" && actualPaymentMethod != topUp.PaymentMethod {
			topUp.PaymentMethod = actualPaymentMethod
		}
		req := paidTopUpCreditRequest(topUp, quotaSnapshot)
		res, creditTxErr := CreditWalletWithLotTx(tx, req)
		if creditTxErr != nil {
			return creditTxErr
		}
		now := common.GetTimestamp()
		if err := tx.Model(&TopUp{}).Where("id = ?", topUp.Id).Updates(map[string]any{
			"status":              common.TopUpStatusSuccess,
			"complete_time":       now,
			"payment_method":      topUp.PaymentMethod,
			"net_collected_minor": req.NetCollectedMinor,
		}).Error; err != nil {
			return err
		}
		topUp.CompleteTime = now
		topUp.Status = common.TopUpStatusSuccess
		topUp.NetCollectedMinor = req.NetCollectedMinor
		credit = res
		return nil
	})
	if creditErr == nil {
		if alreadyDone {
			return &CompletedPaidTopUp{TopUp: topUp, AlreadyDone: true}, nil
		}
		if credit != nil && !credit.IdempotentReplay && credit.WalletQuotaAdded > 0 {
			SyncUserQuotaCacheDelta(topUp.UserId, credit.WalletQuotaAdded, "paid topup")
		}
		return &CompletedPaidTopUp{TopUp: topUp, Credit: credit, AlreadyDone: alreadyDone}, nil
	}
	if !errors.Is(creditErr, ErrWalletFrozen) && !errors.Is(creditErr, ErrWalletProjectionMismatch) {
		return nil, creditErr
	}
	if errors.Is(creditErr, ErrWalletProjectionMismatch) {
		_, _ = ReconcileWalletProjection(topUp.TenantId, topUp.UserId)
	}
	quotaToCredit, err := paidTopUpQuotaSnapshot(topUp)
	if err != nil {
		return nil, err
	}
	req := paidTopUpCreditRequest(topUp, quotaToCredit)
	payloadBytes, _ := json.Marshal(WalletPendingReplayPayload{
		SourceKey:   req.SourceKey,
		OperationId: req.OperationId,
		RepayDebt:   true,
		Note:        req.Note,
	})
	pending, _, perr := RecordWalletPendingEvent(&WalletPendingEvent{
		TenantId:          topUp.TenantId,
		UserId:            topUp.UserId,
		EventType:         WalletPendingEventPaymentCredit,
		IdempotencyKey:    fmt.Sprintf("topup:%d", topUp.Id),
		SourceType:        WalletLotSourceCustomerPaid,
		RefType:           "topup",
		RefId:             int64(topUp.Id),
		ActionSequence:    1,
		NetCollectedMinor: req.NetCollectedMinor,
		QuotaAmount:       quotaToCredit,
		PayloadJson:       string(payloadBytes),
		Status:            WalletPendingStatusPending,
	})
	if perr != nil {
		return nil, perr
	}
	return &CompletedPaidTopUp{TopUp: topUp, PendingReplay: pending != nil, AlreadyDone: alreadyDone}, nil
}

// CreatePaidTopUpOrder creates a paid top-up order outside of an existing
// transaction, deriving the tenant from the user record when needed.
func CreatePaidTopUpOrder(in PaidTopUpInput) (*TopUp, error) {
	var order *TopUp
	err := DB.Transaction(func(tx *gorm.DB) error {
		if in.TenantId == 0 && in.UserId > 0 {
			var user User
			if err := tx.Select("tenant_id").First(&user, in.UserId).Error; err != nil {
				return err
			}
			in.TenantId = user.TenantId
		}
		var txErr error
		order, txErr = CreatePaidTopUpOrderTx(tx, in)
		return txErr
	})
	return order, err
}
