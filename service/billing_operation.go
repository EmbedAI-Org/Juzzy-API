package service

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/bytedance/gopkg/util/gopool"
	"gorm.io/gorm"
)

var (
	ErrBillingOperationLastOrderActive = errors.New("user already has an active last order")
	ErrBillingOperationOutstandingDebt = errors.New("user has outstanding billing debt")
	ErrBillingOperationInsufficient    = errors.New("insufficient billing quota")
	ErrBillingOperationInvalidState    = errors.New("billing operation invalid state")
)

func newBillingOperationID(userID int) string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("relay:%d:%d", userID, time.Now().UnixNano())
	}
	return fmt.Sprintf("relay:%d:%d:%s", userID, time.Now().UnixNano(), hex.EncodeToString(buf[:3]))
}

func billingOperationTokenID(info *relaycommon.RelayInfo) int {
	if info != nil && info.TokenId > 0 && !info.IsPlayground {
		return info.TokenId
	}
	return 0
}

func billingRelayChannelID(info *relaycommon.RelayInfo) int {
	if info != nil && info.ChannelMeta != nil {
		return info.ChannelId
	}
	return 0
}

func billingOperationTenantID(info *relaycommon.RelayInfo) int64 {
	if info != nil && info.CustomerTenantId > 0 {
		return info.CustomerTenantId
	}
	return model.ResolvePlatformTenantId()
}

func billingOperationPriceSnapshot(info *relaycommon.RelayInfo, createdAt int64) string {
	if info == nil {
		return "{}"
	}
	var requestContext any
	if info.TieredBillingSnapshot != nil {
		requestContext = info.TieredBillingSnapshot.RequestContext
	}
	payload := map[string]any{
		"price_data":                 info.PriceData,
		"billing_snapshot":           info.TieredBillingSnapshot,
		"request_context":            requestContext,
		"quota_per_unit":             info.PriceData.QuotaPerUnit,
		"pricing_evaluated_at":       createdAt,
		"token_price_policy_version": info.PriceData.TokenPricePolicyVersion,
	}
	if payload["quota_per_unit"] == int64(0) {
		payload["quota_per_unit"] = common.QuotaPerUnit
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return "{}"
	}
	return string(encoded)
}

func billingOperationFundingPolicySnapshot(mode string, estimated int64, maxCharge, outputLimit *int64) string {
	payload := map[string]any{
		"admission_mode":   mode,
		"estimated_quota":  estimated,
		"max_charge_quota": maxCharge,
		"output_limit":     outputLimit,
		"funding_source":   model.BillingFundingSourceWallet,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return "{}"
	}
	return string(encoded)
}

// StartBillingOperation creates the operation, checks admission, reserves the
// wallet lots and token quota in one transaction. It is the phase-07 entry
// point when the billing operation tables exist.
func StartBillingOperation(info *relaycommon.RelayInfo, estimatedQuota int64) (*model.BillingOperation, *WalletFunding, error) {
	if info == nil || info.UserId <= 0 {
		return nil, nil, errors.New("user id is required")
	}
	tenantID := billingOperationTenantID(info)
	createdAt := time.Now().Unix()
	if !info.StartTime.IsZero() {
		createdAt = info.StartTime.Unix()
	}
	opID := strings.TrimSpace(info.OperationId)
	if opID == "" {
		opID = newBillingOperationID(info.UserId)
	}
	info.OperationId = opID

	funding := &WalletFunding{tenantId: tenantID, userId: info.UserId, operationId: opID}
	var op model.BillingOperation
	var allocations []model.WalletLotAllocation
	var reserved int64
	var tokenReserved int64
	var createdOp bool

	err := model.DB.Transaction(func(tx *gorm.DB) error {
		user, err := model.LockUserForBillingTx(tx, tenantID, info.UserId)
		if err != nil {
			return err
		}
		// Idempotent replay of the same operation id returns the committed
		// operation without re-running admission or touching funds again.
		if existingOp, findErr := model.FindBillingOperationTx(tx, opID, false); findErr == nil {
			if existingOp.CustomerTenantId == tenantID && existingOp.UserId == user.Id {
				op = *existingOp
				reserved = existingOp.PreConsumedQuota
				if info.TokenId > 0 && !info.IsPlayground {
					tokenReserved = existingOp.PreConsumedQuota
				}
				allocations, _ = loadOperationWalletAllocationsTx(tx, opID)
				return nil
			}
			return model.ErrBillingOperationNotFound
		}
		hasDebt, err := model.BillingOutstandingDebtExistsTx(tx, tenantID, user.Id)
		if err != nil {
			return err
		}
		if hasDebt {
			return ErrBillingOperationOutstandingDebt
		}
		existingLast, err := model.GetBillingLastOrderTx(tx, tenantID, user.Id)
		if err != nil {
			return err
		}
		if existingLast != nil {
			return ErrBillingOperationLastOrderActive
		}

		admission := model.BillingAdmissionNormal
		reserveAmount := estimatedQuota
		maxCharge := info.BillingMaxChargeQuota
		if estimatedQuota <= 0 && (maxCharge == nil || *maxCharge <= 0) {
			reserveAmount = 0
		} else if maxCharge != nil {
			if user.Quota >= *maxCharge {
				admission = model.BillingAdmissionNormal
				reserveAmount = *maxCharge
			} else if user.Quota >= estimatedQuota && user.Quota > 0 {
				admission = model.BillingAdmissionLastOrder
				reserveAmount = user.Quota
			} else {
				return ErrBillingOperationInsufficient
			}
		} else {
			if user.Quota < estimatedQuota || user.Quota <= 0 {
				return ErrBillingOperationInsufficient
			}
			admission = model.BillingAdmissionLastOrder
			reserveAmount = user.Quota
		}

		op = model.BillingOperation{
			OperationId:                  opID,
			RequestId:                    info.RequestId,
			CustomerTenantId:             tenantID,
			UserId:                       user.Id,
			TokenId:                      billingOperationTokenID(info),
			ChannelId:                    billingRelayChannelID(info),
			ModelName:                    info.OriginModelName,
			ClientSource:                 info.ClientSource,
			FundingSource:                model.BillingFundingSourceWallet,
			AdmissionMode:                admission,
			EstimatedQuota:               estimatedQuota,
			MaxChargeQuota:               info.BillingMaxChargeQuota,
			OutputLimit:                  info.BillingOutputLimit,
			FundingPolicySnapshot:        billingOperationFundingPolicySnapshot(admission, estimatedQuota, info.BillingMaxChargeQuota, info.BillingOutputLimit),
			PriceSnapshot:                billingOperationPriceSnapshot(info, createdAt),
			CreatedAt:                    createdAt,
			PreConsumedQuota:             0,
			Status:                       model.BillingOperationStatusOpen,
			TokenCompensationStatus:      model.BillingCompensationPending,
			StatsCompensationStatus:      model.BillingCompensationPending,
			ConsumeLogCompensationStatus: model.BillingCompensationPending,
			Version:                      1,
		}
		if info.ProviderTenantId > 0 {
			pid := info.ProviderTenantId
			op.ProviderTenantId = &pid
		}
		if info.RequestedProviderTenantId > 0 {
			pid := info.RequestedProviderTenantId
			op.RequestedProviderTenantId = &pid
		}
		if err := model.CreateBillingOperationTx(tx, &op); err != nil {
			return err
		}
		createdOp = true
		if admission == model.BillingAdmissionLastOrder {
			if err := model.AcquireBillingLastOrderTx(tx, tenantID, user.Id, opID, createdAt); err != nil {
				return err
			}
		}

		if reserveAmount > 0 {
			if tx.Migrator().HasTable(&model.WalletFundingLot{}) {
				res, err := model.DebitWalletLotsTx(tx, model.DebitWalletLotsRequest{
					TenantId:    tenantID,
					UserId:      user.Id,
					Amount:      reserveAmount,
					ActionType:  model.WalletActionReserve,
					OperationId: opID,
				})
				if err != nil {
					if errors.Is(err, model.ErrWalletInsufficientBalance) {
						return ErrBillingOperationInsufficient
					}
					return err
				}
				allocations = res.Allocations
				reserved = res.WalletQuotaDeducted
				for _, alloc := range res.Allocations {
					if _, err := model.AppendBillingFundingMovementTx(tx, opID, model.BillingMovementPreConsume, alloc.SourceType, strconv.FormatInt(alloc.LotId, 10), reserveAmount, -alloc.Quota, -alloc.CommissionableQuota); err != nil {
						return err
					}
				}
				if res.DebtQuota > 0 {
					return model.ErrWalletProjectionMismatch
				}
			} else {
				query := tx.Model(&model.User{}).Where("id = ? AND tenant_id = ? AND quota >= ?", user.Id, tenantID, reserveAmount)
				result := query.Update("quota", gorm.Expr("quota - ?", reserveAmount))
				if result.Error != nil {
					return result.Error
				}
				if result.RowsAffected != 1 {
					return ErrBillingOperationInsufficient
				}
				reserved = reserveAmount
				if _, err := model.AppendBillingFundingMovementTx(tx, opID, model.BillingMovementPreConsume, model.BillingFundingSourceWallet, "", reserveAmount, -reserveAmount, 0); err != nil {
					return err
				}
			}

			if info.TokenId > 0 && !info.IsPlayground {
				ok, tokenErr := model.TryReserveTokenQuotaTx(tx, info.TokenId, tenantID, reserved, info.TokenUnlimited)
				if tokenErr != nil {
					return tokenErr
				}
				if !ok {
					return errors.New("token quota is not enough")
				}
				tokenReserved = reserved
			}
		}

		op.PreConsumedQuota = reserved
		if err := tx.Model(&model.BillingOperation{}).Where("id = ?", op.Id).Updates(map[string]any{
			"pre_consumed_quota": reserved,
			"version":            gorm.Expr("version + 1"),
		}).Error; err != nil {
			return err
		}
		op.Version++
		return nil
	})
	if err != nil {
		return nil, nil, err
	}

	if createdOp {
		if reserved > 0 {
			model.SyncUserQuotaCacheDelta(info.UserId, -reserved, "billing operation pre-consume")
		}
		if tokenReserved > 0 && info.TokenId > 0 && info.TokenKey != "" {
			model.SyncTokenQuotaCacheDelta(info.TokenId, info.TokenKey, -tokenReserved, "billing operation pre-consume")
		}
	}
	funding.consumed = reserved
	funding.tokenConsumed = tokenReserved
	funding.allocations = allocations
	return &op, funding, nil
}

// ReserveBillingOperation raises an open operation's pre-consumption. It is
// idempotent and never reorders previously consumed funding lots.
func ReserveBillingOperation(operationID string, info *relaycommon.RelayInfo, targetQuota int64, requireAvailable bool) (int64, int64, error) {
	if targetQuota <= 0 {
		return 0, 0, nil
	}
	tenantID := billingOperationTenantID(info)
	var applied int64
	var tokenApplied int64
	err := model.DB.Transaction(func(tx *gorm.DB) error {
		user, err := model.LockUserForBillingTx(tx, tenantID, info.UserId)
		if err != nil {
			return err
		}
		op, err := model.FindBillingOperationTx(tx, operationID, true)
		if err != nil {
			return err
		}
		if op.Status != model.BillingOperationStatusOpen {
			return nil
		}
		delta := targetQuota - op.PreConsumedQuota
		if delta <= 0 {
			return nil
		}
		debit := delta
		if op.AdmissionMode == model.BillingAdmissionLastOrder {
			if requireAvailable && user.Quota < delta {
				return ErrBillingOperationInsufficient
			}
			debit = min(delta, max(int64(0), user.Quota))
		} else if user.Quota < debit {
			return ErrBillingOperationInsufficient
		}
		if debit <= 0 {
			return nil
		}
		if tx.Migrator().HasTable(&model.WalletFundingLot{}) {
			res, err := model.DebitWalletLotsTx(tx, model.DebitWalletLotsRequest{
				TenantId:    tenantID,
				UserId:      user.Id,
				Amount:      debit,
				ActionType:  model.WalletActionReserve,
				OperationId: operationID,
				Note:        "re-pre-consume",
			})
			if err != nil {
				if errors.Is(err, model.ErrWalletInsufficientBalance) {
					return ErrBillingOperationInsufficient
				}
				return err
			}
			applied = res.WalletQuotaDeducted
			for _, alloc := range res.Allocations {
				if _, err := model.AppendBillingFundingMovementTx(tx, operationID, model.BillingMovementRePreConsume, alloc.SourceType, strconv.FormatInt(alloc.LotId, 10), delta, -alloc.Quota, -alloc.CommissionableQuota); err != nil {
					return err
				}
			}
		} else {
			res := tx.Model(&model.User{}).Where("id = ? AND tenant_id = ? AND quota >= ?", user.Id, tenantID, debit).Update("quota", gorm.Expr("quota - ?", debit))
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected != 1 {
				return ErrBillingOperationInsufficient
			}
			applied = debit
			if _, err := model.AppendBillingFundingMovementTx(tx, operationID, model.BillingMovementRePreConsume, model.BillingFundingSourceWallet, "", delta, -debit, 0); err != nil {
				return err
			}
		}
		if info.TokenId > 0 && !info.IsPlayground && applied > 0 {
			ok, tokenErr := model.TryReserveTokenQuotaTx(tx, info.TokenId, tenantID, applied, info.TokenUnlimited)
			if tokenErr != nil {
				return tokenErr
			}
			if !ok {
				return errors.New("token quota is not enough")
			}
			tokenApplied = applied
		}
		return tx.Model(&model.BillingOperation{}).Where("id = ?", op.Id).Updates(map[string]any{
			"pre_consumed_quota": op.PreConsumedQuota + applied,
			"version":            gorm.Expr("version + 1"),
		}).Error
	})
	if err != nil {
		return 0, 0, err
	}
	if applied > 0 {
		model.SyncUserQuotaCacheDelta(info.UserId, -applied, "billing operation re-pre-consume")
	}
	if tokenApplied > 0 && info.TokenId > 0 && info.TokenKey != "" {
		model.SyncTokenQuotaCacheDelta(info.TokenId, info.TokenKey, -tokenApplied, "billing operation re-pre-consume")
	}
	return applied, tokenApplied, nil
}

// PrepareBillingOperation records actual usage and moves the operation into
// settling so finalization/recovery can complete idempotently.
func PrepareBillingOperation(operationID string, actualQuota int64, usageSnapshot string) (*model.BillingOperation, error) {
	return PrepareBillingOperationWithProvider(operationID, actualQuota, usageSnapshot, 0)
}

// PrepareBillingOperationWithProvider records the final provider tenant (when
// known) together with actual usage and moves the operation into settling.
func PrepareBillingOperationWithProvider(operationID string, actualQuota int64, usageSnapshot string, providerTenantID int64) (*model.BillingOperation, error) {
	if actualQuota < 0 {
		actualQuota = 0
	}
	var out *model.BillingOperation
	err := model.DB.Transaction(func(tx *gorm.DB) error {
		op, err := model.FindBillingOperationTx(tx, operationID, true)
		if err != nil {
			return err
		}
		switch op.Status {
		case model.BillingOperationStatusFinalized, model.BillingOperationStatusRefunded, model.BillingOperationStatusFailed:
			out = op
			return nil
		case model.BillingOperationStatusRefunding:
			return ErrBillingOperationInvalidState
		}
		if usageSnapshot == "" {
			usageSnapshot = fmt.Sprintf(`{"actual_quota":%d}`, actualQuota)
		}
		updates := map[string]any{
			"status":         model.BillingOperationStatusSettling,
			"actual_quota":   actualQuota,
			"usage_snapshot": usageSnapshot,
			"version":        gorm.Expr("version + 1"),
		}
		if providerTenantID > 0 && op.ProviderTenantId == nil {
			updates["provider_tenant_id"] = providerTenantID
		}
		if err := tx.Model(&model.BillingOperation{}).Where("id = ?", op.Id).Updates(updates).Error; err != nil {
			return err
		}
		op.Status = model.BillingOperationStatusSettling
		op.ActualQuota = actualQuota
		op.UsageSnapshot = usageSnapshot
		out = op
		return nil
	})
	return out, err
}

func loadOperationWalletAllocationsTx(tx *gorm.DB, operationID string) ([]model.WalletLotAllocation, error) {
	if tx == nil || !tx.Migrator().HasTable(&model.WalletFundingAction{}) {
		return nil, nil
	}
	var actions []model.WalletFundingAction
	if err := tx.Where("operation_id = ?", operationID).
		Where("action_type IN ?", []string{model.WalletActionReserve, model.WalletActionSettleDebit, model.WalletActionSettleRefund, model.WalletActionRefund}).
		Order("id asc").Find(&actions).Error; err != nil {
		return nil, err
	}
	allocs := make([]model.WalletLotAllocation, 0)
	for _, action := range actions {
		switch {
		case action.QuotaDelta < 0:
			allocs = append(allocs, model.WalletLotAllocation{
				LotId:               action.FundingLotId,
				SourceType:          action.SourceType,
				Quota:               -action.QuotaDelta,
				CommissionableQuota: max(int64(0), -action.CommissionableDelta),
			})
		case action.QuotaDelta > 0 && len(allocs) > 0:
			remaining := action.QuotaDelta
			for i := len(allocs) - 1; i >= 0 && remaining > 0; i-- {
				take := min(remaining, allocs[i].Quota)
				allocs[i].Quota -= take
				allocs[i].CommissionableQuota = min(allocs[i].CommissionableQuota, allocs[i].Quota)
				remaining -= take
			}
			for i := len(allocs) - 1; i >= 0; i-- {
				if allocs[i].Quota == 0 {
					allocs = append(allocs[:i], allocs[i+1:]...)
				}
			}
		}
	}
	return allocs, nil
}

func operationCommissionableTx(tx *gorm.DB, operationID string) (int64, error) {
	if tx.Migrator().HasTable(&model.BillingFundingMovement{}) {
		var movements []model.BillingFundingMovement
		if err := tx.Where("operation_id = ?", operationID).
			Where("action_type IN ?", []string{model.BillingMovementPreConsume, model.BillingMovementRePreConsume, model.BillingMovementSettle, model.BillingMovementAdjustment}).
			Find(&movements).Error; err != nil {
			return 0, err
		}
		var total int64
		for _, movement := range movements {
			total -= movement.Commissionable
		}
		if total < 0 {
			total = 0
		}
		return total, nil
	}
	if !tx.Migrator().HasTable(&model.WalletFundingAction{}) {
		return 0, nil
	}
	var actions []model.WalletFundingAction
	if err := tx.Where("operation_id = ?", operationID).
		Where("action_type IN ?", []string{model.WalletActionReserve, model.WalletActionSettleDebit, model.WalletActionSettleRefund, model.WalletActionRefund}).
		Find(&actions).Error; err != nil {
		return 0, err
	}
	var total int64
	for _, action := range actions {
		total -= action.CommissionableDelta
	}
	if total < 0 {
		total = 0
	}
	return total, nil
}

func debitOperationWalletTx(tx *gorm.DB, tenantID int64, userID int, operationID string, amount int64, actionType string) ([]model.WalletLotAllocation, error) {
	if amount <= 0 {
		return nil, nil
	}
	if actionType == "" {
		actionType = model.WalletActionSettleDebit
	}
	if tx.Migrator().HasTable(&model.WalletFundingLot{}) {
		res, err := model.DebitWalletLotsTx(tx, model.DebitWalletLotsRequest{
			TenantId:    tenantID,
			UserId:      userID,
			Amount:      amount,
			ActionType:  actionType,
			OperationId: operationID,
		})
		if err != nil {
			return nil, err
		}
		if res.DebtQuota > 0 {
			return nil, model.ErrWalletProjectionMismatch
		}
		return res.Allocations, nil
	}
	result := tx.Model(&model.User{}).Where("id = ? AND tenant_id = ? AND quota >= ?", userID, tenantID, amount).Update("quota", gorm.Expr("quota - ?", amount))
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected != 1 {
		return nil, model.ErrWalletInsufficientBalance
	}
	return []model.WalletLotAllocation{{SourceType: model.BillingFundingSourceWallet, Quota: amount}}, nil
}

func refundOperationWalletTx(tx *gorm.DB, tenantID int64, userID int, operationID string, refundQuota int64, allocations []model.WalletLotAllocation) ([]model.WalletLotAllocation, error) {
	return refundOperationWalletWithActionTx(tx, tenantID, userID, operationID, refundQuota, allocations, model.WalletActionSettleRefund)
}

func refundOperationWalletWithActionTx(tx *gorm.DB, tenantID int64, userID int, operationID string, refundQuota int64, allocations []model.WalletLotAllocation, actionType string) ([]model.WalletLotAllocation, error) {
	if actionType == "" {
		actionType = model.WalletActionSettleRefund
	}
	if refundQuota <= 0 {
		return nil, nil
	}
	refundAllocs := sliceAllocationsForRefund(allocationsForRefundable(allocations), refundQuota)
	if len(refundAllocs) == 0 {
		// Legacy rows without lot actions: refund through the raw projection.
		result := tx.Model(&model.User{}).Where("id = ? AND tenant_id = ? AND quota <= ?", userID, tenantID, common.MaxQuota-refundQuota).Update("quota", gorm.Expr("quota + ?", refundQuota))
		if result.Error != nil {
			return nil, result.Error
		}
		if result.RowsAffected != 1 {
			return nil, model.ErrWalletProjectionMismatch
		}
		return []model.WalletLotAllocation{{SourceType: model.BillingFundingSourceWallet, Quota: refundQuota}}, nil
	}
	if tx.Migrator().HasTable(&model.WalletFundingLot{}) {
		if _, err := model.RefundWalletLotsTx(tx, model.RefundWalletLotsRequest{
			TenantId:    tenantID,
			UserId:      userID,
			Allocations: refundAllocs,
			RepayDebt:   true,
			ActionType:  actionType,
			OperationId: operationID,
		}); err != nil {
			return nil, err
		}
		return refundAllocs, nil
	}
	return nil, model.ErrWalletProjectionMismatch
}

func allocationsForRefundable(in []model.WalletLotAllocation) []model.WalletLotAllocation {
	out := make([]model.WalletLotAllocation, 0, len(in))
	for _, a := range in {
		if a.Quota > 0 {
			out = append(out, a)
		}
	}
	return out
}

func settlementSequenceFor(op *model.BillingOperation) int {
	if op.PendingSettlementSeq != nil {
		return *op.PendingSettlementSeq
	}
	return op.NextSettlementSeq
}

// FinalizeBillingOperation completes the final settlement transaction and
// releases a last-order reservation. It is idempotent for finalized ops.
func FinalizeBillingOperation(operationID string) (*model.BillingOperation, error) {
	var finalized *model.BillingOperation
	var userQuotaDelta int64
	err := model.DB.Transaction(func(tx *gorm.DB) error {
		user, op, err := lockUserAndBillingOperationTx(tx, operationID)
		if err != nil {
			return err
		}
		if op.Status == model.BillingOperationStatusFinalized {
			finalized = op
			return nil
		}
		if op.Status == model.BillingOperationStatusRefunded || op.Status == model.BillingOperationStatusFailed {
			finalized = op
			return nil
		}
		if op.Status == model.BillingOperationStatusRefunding {
			return ErrBillingOperationInvalidState
		}

		rawActual := op.ActualQuota
		charge := rawActual
		providerExcess := int64(0)
		if op.AdmissionMode == model.BillingAdmissionNormal && op.MaxChargeQuota != nil && charge > *op.MaxChargeQuota {
			providerExcess = charge - *op.MaxChargeQuota
			charge = *op.MaxChargeQuota
		}
		delta := charge - op.PreConsumedQuota
		gap := int64(0)
		var walletDelta int64
		quotaBefore := user.Quota
		var walletApplied int64
		var moveAllocations []model.WalletLotAllocation
		var moveApplied []int64

		if delta > 0 {
			debit := delta
			if op.AdmissionMode == model.BillingAdmissionLastOrder {
				var user model.User
				if err := tx.Select("quota").First(&user, op.UserId).Error; err != nil {
					return err
				}
				debit = min(delta, max(int64(0), user.Quota))
				gap = delta - debit
			}
			if debit > 0 {
				allocs, err := debitOperationWalletTx(tx, op.CustomerTenantId, op.UserId, operationID, debit, model.BillingMovementSettle)
				if err != nil {
					if errors.Is(err, model.ErrWalletInsufficientBalance) {
						if op.AdmissionMode == model.BillingAdmissionNormal {
							providerExcess += charge - op.PreConsumedQuota
							charge = op.PreConsumedQuota
							delta = 0
							debit = 0
							gap = 0
						} else {
							return err
						}
					} else {
						return err
					}
				} else {
					walletDelta = debit
					moveAllocations = allocs
					for _, alloc := range allocs {
						moveApplied = append(moveApplied, -alloc.Quota)
					}
				}
			}
		} else if delta < 0 {
			refund := -delta
			allocs, err := loadOperationWalletAllocationsTx(tx, operationID)
			if err != nil {
				return err
			}
			refunded, err := refundOperationWalletTx(tx, op.CustomerTenantId, op.UserId, operationID, refund, allocs)
			if err != nil {
				return err
			}
			if allocationsTotal(refunded) < refund {
				return model.ErrWalletProjectionMismatch
			}
			walletDelta = -refund
			moveAllocations = refunded
			for _, alloc := range refunded {
				moveApplied = append(moveApplied, alloc.Quota)
			}
		}
		_ = walletDelta
		if walletDelta != 0 {
			quotaAfter, err := readUserQuotaTx(tx, op.UserId)
			if err != nil {
				return err
			}
			userQuotaDelta = quotaAfter - quotaBefore
		}
		walletApplied = charge - gap
		fundingGap := charge - walletApplied

		if len(moveAllocations) > 0 {
			for i, alloc := range moveAllocations {
				actionType := model.BillingMovementSettle
				if delta < 0 {
					actionType = model.BillingMovementSettle
				}
				ref := ""
				if alloc.LotId > 0 {
					ref = strconv.FormatInt(alloc.LotId, 10)
				}
				comm := int64(0)
				if len(moveApplied) > i {
					if moveApplied[i] < 0 {
						comm = -alloc.CommissionableQuota
					} else {
						comm = alloc.CommissionableQuota
					}
				}
				if _, err := model.AppendBillingFundingMovementTx(tx, operationID, actionType, alloc.SourceType, ref, delta, moveApplied[i], comm); err != nil {
					return err
				}
			}
		} else if delta != 0 && walletApplied != op.PreConsumedQuota {
			appliedDelta := walletApplied - op.PreConsumedQuota
			if _, err := model.AppendBillingFundingMovementTx(tx, operationID, model.BillingMovementSettle, model.BillingFundingSourceWallet, "", delta, appliedDelta, 0); err != nil {
				return err
			}
		}

		commissionable, err := operationCommissionableTx(tx, operationID)
		if err != nil {
			return err
		}
		if commissionable > walletApplied {
			commissionable = walletApplied
		}

		seq := settlementSequenceFor(op)
		if fundingGap > 0 {
			providerTenantID := int64(0)
			if op.ProviderTenantId != nil {
				providerTenantID = *op.ProviderTenantId
			}
			if _, err := model.CreateBillingReceivableTx(tx, &model.BillingReceivable{
				TenantId:           op.CustomerTenantId,
				UserId:             op.UserId,
				ProviderTenantId:   providerTenantID,
				OperationId:        operationID,
				SettlementSequence: seq,
				RuleSnapshotRef:    operationID,
				OriginalQuota:      fundingGap,
				OutstandingQuota:   fundingGap,
				Version:            1,
			}); err != nil {
				return err
			}
			if tx.Migrator().HasTable(&model.WalletDebtReceivable{}) {
				var existingDebt model.WalletDebtReceivable
				err := tx.Where("operation_id = ?", operationID).First(&existingDebt).Error
				if errors.Is(err, gorm.ErrRecordNotFound) {
					if err := model.CreateWalletDebtReceivableTx(tx, &model.WalletDebtReceivable{
						TenantId:         op.CustomerTenantId,
						UserId:           op.UserId,
						ProviderTenantId: providerTenantID,
						OperationId:      operationID,
						PrincipalQuota:   fundingGap,
						RemainingQuota:   fundingGap,
						Status:           model.WalletDebtStatusOpen,
					}); err != nil {
						return err
					}
				} else if err != nil {
					return err
				}
			}
		}

		payload, _ := json.Marshal(map[string]any{
			"operation_id":          operationID,
			"settlement_sequence":   seq,
			"event_type":            model.BillingEventTypeFinal,
			"amount":                charge,
			"commissionable_amount": commissionable,
			"final_quota":           charge,
			"actual_quota":          charge,
			"pre_consumed_quota":    op.PreConsumedQuota,
			"funding_applied":       walletApplied,
			"funding_gap":           fundingGap,
			"provider_excess":       providerExcess,
			"admission_mode":        op.AdmissionMode,
			"provider_tenant_id":    op.ProviderTenantId,
			"customer_tenant_id":    op.CustomerTenantId,
			"user_id":               op.UserId,
			"model_name":            op.ModelName,
			"channel_id":            op.ChannelId,
			"token_id":              op.TokenId,
			"created_at":            op.CreatedAt,
		})
		outbox, err := model.CreateBillingOutboxTx(tx, operationID, seq, string(payload))
		if err != nil {
			return err
		}
		_ = outbox

		if err := tx.Model(&model.BillingOperation{}).Where("id = ?", op.Id).Updates(map[string]any{
			"status":                      model.BillingOperationStatusFinalized,
			"actual_quota":                charge,
			"funding_applied_quota":       walletApplied,
			"funding_gap_quota":           fundingGap,
			"commissionable_actual_quota": commissionable,
			"provider_excess_quota":       op.ProviderExcessQuota + providerExcess,
			"next_settlement_seq":         seq + 1,
			"pending_settlement_sequence": nil,
			"failure_reason":              "",
			"version":                     gorm.Expr("version + 1"),
		}).Error; err != nil {
			return err
		}
		if op.AdmissionMode == model.BillingAdmissionLastOrder {
			if err := model.ReleaseBillingLastOrderTx(tx, op.CustomerTenantId, op.UserId, operationID); err != nil {
				return err
			}
		}
		op.Status = model.BillingOperationStatusFinalized
		op.ActualQuota = charge
		op.FundingAppliedQuota = walletApplied
		op.FundingGapQuota = fundingGap
		op.CommissionableActualQuota = commissionable
		op.ProviderExcessQuota += providerExcess
		op.NextSettlementSeq = seq + 1
		op.PendingSettlementSeq = nil
		finalized = op
		return nil
	})
	if err != nil {
		return nil, err
	}
	if finalized != nil && userQuotaDelta != 0 {
		model.SyncUserQuotaCacheDelta(finalized.UserId, userQuotaDelta, "billing operation settle")
	}
	if finalized != nil && finalized.Status == model.BillingOperationStatusFinalized {
		_ = applyBillingCompensation(operationID, finalized.ActualQuota)
	}
	return finalized, err
}

// CancelBillingOperation performs the two-phase failure refund. Phase one CASes
// open -> refunding and commits; phase two refunds funds + writes movement +
// refunded in one transaction. A phase-two failure leaves refunding persisted
// with an independent failure reason for recovery.
func CancelBillingOperation(operationID, reason string) (*model.BillingOperation, error) {
	op, err := model.FindBillingOperation(operationID)
	if err != nil {
		return nil, err
	}
	if op.Status == model.BillingOperationStatusFailed || op.Status == model.BillingOperationStatusRefunded {
		return op, nil
	}
	if op.Status == model.BillingOperationStatusFinalized {
		return op, nil
	}
	if op.PreConsumedQuota == 0 && op.Status == model.BillingOperationStatusOpen {
		if err := model.DB.Model(&model.BillingOperation{}).
			Where("id = ? AND status = ?", op.Id, model.BillingOperationStatusOpen).
			Updates(map[string]any{
				"status":         model.BillingOperationStatusFailed,
				"failure_reason": reason,
				"version":        gorm.Expr("version + 1"),
			}).Error; err != nil {
			return nil, err
		}
		if op.AdmissionMode == model.BillingAdmissionLastOrder {
			_ = model.DB.Transaction(func(tx *gorm.DB) error {
				return model.ReleaseBillingLastOrderTx(tx, op.CustomerTenantId, op.UserId, operationID)
			})
		}
		return model.FindBillingOperation(operationID)
	}

	// Phase 1: commit refunding state.
	first := model.DB.Model(&model.BillingOperation{}).
		Where("id = ? AND status IN ?", op.Id, []string{model.BillingOperationStatusOpen, model.BillingOperationStatusRefunding}).
		Updates(map[string]any{
			"status":         model.BillingOperationStatusRefunding,
			"failure_reason": reason,
			"version":        gorm.Expr("version + 1"),
		})
	if first.Error != nil {
		return nil, first.Error
	}
	if first.RowsAffected == 0 {
		current, err := model.FindBillingOperation(operationID)
		if err != nil {
			return nil, err
		}
		if current.Status != model.BillingOperationStatusRefunding {
			return current, nil
		}
	}

	// Phase 2: refund and finalize.
	var userQuotaDelta int64
	secondErr := model.DB.Transaction(func(tx *gorm.DB) error {
		user, op, err := lockUserAndBillingOperationTx(tx, operationID)
		if err != nil {
			return err
		}
		if op.Status == model.BillingOperationStatusRefunded || op.Status == model.BillingOperationStatusFailed {
			return nil
		}
		if op.Status != model.BillingOperationStatusRefunding {
			return ErrBillingOperationInvalidState
		}
		if op.PreConsumedQuota > 0 {
			quotaBefore := user.Quota
			allocs, err := loadOperationWalletAllocationsTx(tx, operationID)
			if err != nil {
				return err
			}
			refunded, err := refundOperationWalletTx(tx, op.CustomerTenantId, op.UserId, operationID, op.PreConsumedQuota, allocs)
			if err != nil {
				return err
			}
			if allocationsTotal(refunded) < op.PreConsumedQuota {
				return model.ErrWalletProjectionMismatch
			}
			for _, alloc := range refunded {
				ref := ""
				if alloc.LotId > 0 {
					ref = strconv.FormatInt(alloc.LotId, 10)
				}
				if _, err := model.AppendBillingFundingMovementTx(tx, operationID, model.BillingMovementFailRefund, alloc.SourceType, ref, -op.PreConsumedQuota, alloc.Quota, alloc.CommissionableQuota); err != nil {
					return err
				}
			}
			quotaAfter, err := readUserQuotaTx(tx, op.UserId)
			if err != nil {
				return err
			}
			userQuotaDelta = quotaAfter - quotaBefore
		}
		if err := tx.Model(&model.BillingOperation{}).Where("id = ?", op.Id).Updates(map[string]any{
			"status":                model.BillingOperationStatusRefunded,
			"funding_applied_quota": 0,
			"funding_gap_quota":     0,
			"next_refund_seq":       op.NextRefundSeq + 1,
			"version":               gorm.Expr("version + 1"),
		}).Error; err != nil {
			return err
		}
		if op.AdmissionMode == model.BillingAdmissionLastOrder {
			if err := model.ReleaseBillingLastOrderTx(tx, op.CustomerTenantId, op.UserId, operationID); err != nil {
				return err
			}
		}
		return nil
	})
	if secondErr != nil {
		// Persist failure reason independently of the rolled-back transaction.
		_ = model.DB.Model(&model.BillingOperation{}).
			Where("operation_id = ? AND status = ?", operationID, model.BillingOperationStatusRefunding).
			Updates(map[string]any{"failure_reason": reason + ": " + secondErr.Error(), "version": gorm.Expr("version + 1")}).Error
		return nil, secondErr
	}
	if userQuotaDelta != 0 {
		model.SyncUserQuotaCacheDelta(op.UserId, userQuotaDelta, "billing operation refund")
	}
	_ = applyBillingCompensation(operationID, 0)
	return model.FindBillingOperation(operationID)
}

// applyBillingCompensation runs the deterministic token compensation right
// after a money transition. Stats and consume-log compensations are completed
// by the request path (RecordBillingStats / ConfirmBillingConsumeLog) or by
// RecoverPendingBillingCompensations after a crash.
func applyBillingCompensation(operationID string, tokenTarget int64) error {
	_ = tokenTarget
	return CompensateBillingToken(operationID)
}

// lockUserAndBillingOperationTx acquires locks in the global billing order:
// user row first, then the operation row.
func lockUserAndBillingOperationTx(tx *gorm.DB, operationID string) (*model.User, *model.BillingOperation, error) {
	peek, err := model.FindBillingOperationTx(tx, operationID, false)
	if err != nil {
		return nil, nil, err
	}
	user, err := model.LockUserForBillingTx(tx, peek.CustomerTenantId, peek.UserId)
	if err != nil {
		return nil, nil, err
	}
	op, err := model.FindBillingOperationTx(tx, operationID, true)
	if err != nil {
		return nil, nil, err
	}
	return user, op, nil
}

// readUserQuotaTx returns the committed wallet projection inside tx so callers
// can mirror the exact net change into the read cache after commit.
func readUserQuotaTx(tx *gorm.DB, userID int) (int64, error) {
	var user model.User
	if err := tx.Select("quota").First(&user, userID).Error; err != nil {
		return 0, err
	}
	return user.Quota, nil
}

// LinkBillingOperationTask records the durable task id on the operation
// created when the task was admitted.
func LinkBillingOperationTask(operationID string, taskID int64) {
	if model.DB == nil || operationID == "" || taskID <= 0 || !model.BillingOperationsAvailable() {
		return
	}
	_ = model.DB.Model(&model.BillingOperation{}).
		Where("operation_id = ? AND task_id IS NULL", operationID).
		Update("task_id", taskID).Error
}

// AdjustFinalizedBillingOperation applies a late quota adjustment (asynchronous
// task settlement or task failure refund) to the same operation_id created at
// admission. It reuses the pending settlement sequence and writes a new outbox
// row so phase 08 projects an adjustment/refund event for the delta only.
// Increases beyond the user's available balance are absorbed by the provider
// (provider_excess_quota) and never create a receivable.
func AdjustFinalizedBillingOperation(operationID string, actualQuota int64, reason string) (*model.BillingOperation, error) {
	if model.DB == nil || operationID == "" {
		return nil, model.ErrBillingOperationNotFound
	}
	if actualQuota < 0 {
		actualQuota = 0
	}
	op, err := model.FindBillingOperation(operationID)
	if err != nil {
		return nil, err
	}
	switch op.Status {
	case model.BillingOperationStatusOpen, model.BillingOperationStatusSettling:
		if _, err := PrepareBillingOperationWithProvider(operationID, actualQuota, "", 0); err != nil {
			return nil, err
		}
		return FinalizeBillingOperation(operationID)
	case model.BillingOperationStatusFinalized:
		return adjustFinalizedBillingOperationTx(operationID, actualQuota, reason)
	default:
		return op, nil
	}
}

func adjustFinalizedBillingOperationTx(operationID string, actualQuota int64, reason string) (*model.BillingOperation, error) {
	var result *model.BillingOperation
	var userQuotaDelta int64
	err := model.DB.Transaction(func(tx *gorm.DB) error {
		user, op, err := lockUserAndBillingOperationTx(tx, operationID)
		if err != nil {
			return err
		}
		if op.Status != model.BillingOperationStatusFinalized {
			result = op
			return nil
		}
		if actualQuota == op.ActualQuota {
			result = op
			return nil
		}

		oldActual := op.ActualQuota
		oldApplied := op.FundingAppliedQuota
		oldGap := op.FundingGapQuota
		charge := actualQuota
		providerExcess := int64(0)
		newApplied := oldApplied
		newGap := oldGap
		walletDelta := int64(0)
		quotaBefore := user.Quota
		var moveAllocs []model.WalletLotAllocation

		if actualQuota > oldActual {
			delta := actualQuota - oldActual
			available := max(int64(0), user.Quota)
			payable := min(delta, available)
			providerExcess = delta - payable
			charge = oldActual + payable
			if payable > 0 {
				allocs, err := debitOperationWalletTx(tx, op.CustomerTenantId, op.UserId, operationID, payable, model.WalletActionSettleDebit)
				if err != nil {
					return err
				}
				moveAllocs = allocs
				walletDelta = payable
				newApplied = oldApplied + payable
			}
		} else {
			reduce := oldActual - actualQuota
			if oldGap > 0 {
				gapCut := min(reduce, oldGap)
				if err := reduceOperationGapTx(tx, op, gapCut); err != nil {
					return err
				}
				newGap -= gapCut
				reduce -= gapCut
			}
			refund := min(reduce, oldApplied)
			if refund > 0 {
				allocs, err := loadOperationWalletAllocationsTx(tx, operationID)
				if err != nil {
					return err
				}
				refunded, err := refundOperationWalletWithActionTx(tx, op.CustomerTenantId, op.UserId, operationID, refund, allocs, model.WalletActionSettleRefund)
				if err != nil {
					return err
				}
				if allocationsTotal(refunded) < refund {
					return model.ErrWalletProjectionMismatch
				}
				moveAllocs = refunded
				walletDelta = -refund
				newApplied = oldApplied - refund
				charge = oldActual - (oldGap - newGap) - refund
			} else {
				charge = oldActual - (oldGap - newGap)
			}
		}

		if len(moveAllocs) > 0 {
			for _, alloc := range moveAllocs {
				ref := ""
				if alloc.LotId > 0 {
					ref = strconv.FormatInt(alloc.LotId, 10)
				}
				if walletDelta < 0 {
					if _, err := model.AppendBillingFundingMovementTx(tx, operationID, model.BillingMovementAdjustment, alloc.SourceType, ref, actualQuota-oldActual, alloc.Quota, alloc.CommissionableQuota); err != nil {
						return err
					}
				} else {
					if _, err := model.AppendBillingFundingMovementTx(tx, operationID, model.BillingMovementAdjustment, alloc.SourceType, ref, actualQuota-oldActual, -alloc.Quota, -alloc.CommissionableQuota); err != nil {
						return err
					}
				}
			}
		}
		if walletDelta != 0 {
			quotaAfter, err := readUserQuotaTx(tx, op.UserId)
			if err != nil {
				return err
			}
			userQuotaDelta = quotaAfter - quotaBefore
		}

		commissionable, err := operationCommissionableTx(tx, operationID)
		if err != nil {
			return err
		}
		if commissionable > newApplied {
			commissionable = newApplied
		}
		if commissionable < 0 {
			commissionable = 0
		}

		seq := settlementSequenceFor(op)
		eventType := model.BillingEventTypeAdjustment
		amountDelta := charge - oldActual
		if amountDelta < 0 {
			eventType = model.BillingEventTypeRefund
		}
		payload, _ := json.Marshal(map[string]any{
			"operation_id":          operationID,
			"settlement_sequence":   seq,
			"event_type":            eventType,
			"amount":                amountDelta,
			"commissionable_amount": commissionable - op.CommissionableActualQuota,
			"final_quota":           charge,
			"actual_quota":          charge,
			"pre_consumed_quota":    op.PreConsumedQuota,
			"funding_applied":       newApplied,
			"funding_gap":           newGap,
			"provider_excess":       providerExcess,
			"reason":                reason,
			"admission_mode":        op.AdmissionMode,
			"provider_tenant_id":    op.ProviderTenantId,
			"customer_tenant_id":    op.CustomerTenantId,
			"user_id":               op.UserId,
			"model_name":            op.ModelName,
			"channel_id":            op.ChannelId,
			"token_id":              op.TokenId,
			"created_at":            op.CreatedAt,
		})
		if _, err := model.CreateBillingOutboxTx(tx, operationID, seq, string(payload)); err != nil {
			return err
		}

		usageSnapshot := op.UsageSnapshot
		if updated, err := json.Marshal(map[string]any{"actual_quota": charge, "reported_quota": actualQuota, "reason": reason}); err == nil {
			usageSnapshot = string(updated)
		}
		if err := tx.Model(&model.BillingOperation{}).Where("id = ?", op.Id).Updates(map[string]any{
			"status":                      model.BillingOperationStatusFinalized,
			"actual_quota":                charge,
			"funding_applied_quota":       newApplied,
			"funding_gap_quota":           newGap,
			"commissionable_actual_quota": commissionable,
			"provider_excess_quota":       op.ProviderExcessQuota + providerExcess,
			"usage_snapshot":              usageSnapshot,
			"next_settlement_seq":         seq + 1,
			"pending_settlement_sequence": nil,
			"token_compensation_status":   model.BillingCompensationPending,
			"stats_compensation_status":   model.BillingCompensationPending,
			"compensation_updated_at":     time.Now().Unix(),
			"version":                     gorm.Expr("version + 1"),
		}).Error; err != nil {
			return err
		}
		op.Status = model.BillingOperationStatusFinalized
		op.ActualQuota = charge
		op.FundingAppliedQuota = newApplied
		op.FundingGapQuota = newGap
		op.CommissionableActualQuota = commissionable
		op.ProviderExcessQuota += providerExcess
		op.NextSettlementSeq = seq + 1
		op.PendingSettlementSeq = nil
		op.TokenCompensationStatus = model.BillingCompensationPending
		op.StatsCompensationStatus = model.BillingCompensationPending
		result = op
		return nil
	})
	if err != nil {
		return nil, err
	}
	if result != nil && userQuotaDelta != 0 {
		model.SyncUserQuotaCacheDelta(result.UserId, userQuotaDelta, "billing operation adjustment")
	}
	if result != nil && result.Status == model.BillingOperationStatusFinalized {
		_ = applyBillingCompensation(operationID, result.ActualQuota)
	}
	return result, nil
}

// reduceOperationGapTx removes a late-adjustment portion of an unpaid gap from
// the operation's receivable rows.
func reduceOperationGapTx(tx *gorm.DB, op *model.BillingOperation, gapCut int64) error {
	if gapCut <= 0 || op == nil {
		return nil
	}
	if tx.Migrator().HasTable(&model.BillingReceivable{}) {
		var receivable model.BillingReceivable
		if err := tx.Where("operation_id = ? AND settlement_sequence = ?", op.OperationId, 0).First(&receivable).Error; err == nil {
			cut := min(gapCut, receivable.OutstandingQuota)
			if cut > 0 {
				if err := tx.Model(&model.BillingReceivable{}).Where("id = ?", receivable.Id).Updates(map[string]any{
					"outstanding_quota": gorm.Expr("outstanding_quota - ?", cut),
					"reversed_quota":    gorm.Expr("reversed_quota + ?", cut),
					"version":           gorm.Expr("version + 1"),
				}).Error; err != nil {
					return err
				}
			}
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
	}
	if tx.Migrator().HasTable(&model.WalletDebtReceivable{}) {
		var debt model.WalletDebtReceivable
		if err := tx.Where("operation_id = ?", op.OperationId).First(&debt).Error; err == nil {
			cut := min(gapCut, debt.RemainingQuota)
			if cut > 0 {
				newRemaining := debt.RemainingQuota - cut
				status := debt.Status
				if newRemaining == 0 {
					status = model.WalletDebtStatusRepaid
				}
				if err := tx.Model(&model.WalletDebtReceivable{}).Where("id = ?", debt.Id).Updates(map[string]any{
					"remaining_quota": newRemaining,
					"status":          status,
				}).Error; err != nil {
					return err
				}
			}
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
	}
	return nil
}

// RecoverPendingBillingOperations scans open/settling/refunding operations.
// It is safe to run repeatedly and from multiple nodes.
func RecoverPendingBillingOperations(limit int) (int, error) {
	if limit <= 0 {
		limit = 100
	}
	var ops []model.BillingOperation
	if err := model.DB.Where("status IN ?", []string{
		model.BillingOperationStatusOpen,
		model.BillingOperationStatusSettling,
		model.BillingOperationStatusRefunding,
	}).Order("id asc").Limit(limit).Find(&ops).Error; err != nil {
		return 0, err
	}
	processed := 0
	for i := range ops {
		op := &ops[i]
		switch op.Status {
		case model.BillingOperationStatusRefunding:
			if _, err := CancelBillingOperation(op.OperationId, op.FailureReason); err != nil {
				continue
			}
			processed++
		case model.BillingOperationStatusSettling:
			if _, err := FinalizeBillingOperation(op.OperationId); err != nil {
				continue
			}
			processed++
		case model.BillingOperationStatusOpen:
			if op.FailureReason != "" && op.ActualQuota == 0 {
				if _, err := CancelBillingOperation(op.OperationId, op.FailureReason); err != nil {
					continue
				}
				processed++
			} else if op.UsageSnapshot != "" {
				if _, err := FinalizeBillingOperation(op.OperationId); err != nil {
					continue
				}
				processed++
			}
		}
	}
	return processed, nil
}

// RecoverBillingOperations is kept as a short alias used by callers/tests.
func RecoverBillingOperations(limit int) (int, error) {
	return RecoverPendingBillingOperations(limit)
}

// RunBillingMaintenanceOnce runs one crash-recovery pass over pending billing
// operations and post-commit compensations. It is safe to run on every node.
func RunBillingMaintenanceOnce() {
	if model.DB == nil || !model.BillingOperationsAvailable() {
		return
	}
	if _, err := RecoverPendingBillingOperations(100); err != nil {
		common.SysLog(common.LogText("billing operation recovery failed: %s", err.Error()))
	}
	if _, err := RecoverPendingBillingCompensations(100); err != nil {
		common.SysLog(common.LogText("billing compensation recovery failed: %s", err.Error()))
	}
}

var billingRecoveryOnce sync.Once

// StartBillingRecoveryWorker starts the background billing recovery loop.
func StartBillingRecoveryWorker() {
	billingRecoveryOnce.Do(func() {
		gopool.Go(func() {
			ticker := time.NewTicker(30 * time.Second)
			defer ticker.Stop()
			RunBillingMaintenanceOnce()
			for range ticker.C {
				RunBillingMaintenanceOnce()
			}
		})
	})
}
