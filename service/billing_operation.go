package service

import (
	"crypto/rand"
	"encoding/hex"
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
	encoded, err := common.Marshal(payload)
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
	encoded, err := common.Marshal(payload)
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
		if strings.TrimSpace(op.ModelName) != "" {
			candidates := make([]int64, 0, 4)
			requiredProvider := int64(0)
			if info.RequestedProviderTenantId > 0 {
				// An explicit compute-center request pins one provider.
				candidates = append(candidates, info.RequestedProviderTenantId)
				requiredProvider = info.RequestedProviderTenantId
			} else {
				if info.ProviderTenantId > 0 {
					// The distributor already selected a concrete channel. Its
					// supplying center must be covered before the operation is
					// admitted; other authorized centers stay bookmarked for
					// retries within this request.
					candidates = append(candidates, info.ProviderTenantId)
					requiredProvider = info.ProviderTenantId
				}
				if tx.Migrator().HasTable(&model.Tenant{}) && tx.Migrator().HasTable(&model.TenantModelSource{}) {
					allowed, allowErr := model.AuthorizedProviderTenantIdsForModelTx(tx, tenantID, op.ModelName)
					if allowErr != nil {
						return allowErr
					}
					candidates = append(candidates, allowed...)
				} else {
					candidates = append(candidates, tenantID)
				}
			}
			bookmarks, bookmarkErr := SelectCandidateRuleBookmarksTx(tx, tenantID, op.ModelName, candidates, requiredProvider, createdAt)
			if bookmarkErr != nil {
				return bookmarkErr
			}
			op.CandidateRuleBookmarks = model.EncodeCandidateRuleBookmarks(bookmarks)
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
	var freezeFailure error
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
		providerID := providerTenantID
		if providerID <= 0 {
			providerID = providerTenantIDForOperation(op, nil)
		}
		wasFrozen := strings.TrimSpace(op.RuleSnapshot) != ""
		if _, freezeErr := FreezeSettlementRuleAtFinalProviderTx(tx, op, providerID, op.CreatedAt); freezeErr != nil {
			freezeFailure = freezeErr
			op.FailureReason = freezeErr.Error()
		}
		updates := map[string]any{
			"status":         model.BillingOperationStatusSettling,
			"actual_quota":   actualQuota,
			"usage_snapshot": usageSnapshot,
			"version":        gorm.Expr("version + 1"),
		}
		if freezeFailure != nil {
			updates["failure_reason"] = freezeFailure.Error()
		} else if !wasFrozen && providerID > 0 && (op.ProviderTenantId == nil || *op.ProviderTenantId != providerID) {
			// Before the terminal rule snapshot is frozen, a retry may switch to
			// another bookmarked provider; keep provider id and snapshot in sync.
			updates["provider_tenant_id"] = providerID
			op.ProviderTenantId = &providerID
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
	if err != nil {
		return out, err
	}
	return out, freezeFailure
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
	projectedSeq := -1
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
		if strings.TrimSpace(op.ModelName) != "" && strings.TrimSpace(op.RuleSnapshot) == "" {
			return model.ErrSettlementRuleFreezeMissing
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

		fundingDetailRaw, _, detailErr := BuildFundingSourceDetailTx(tx, operationID, OperationQuotaPerUnit(op.PriceSnapshot))
		if detailErr != nil {
			return detailErr
		}
		providerID := providerTenantIDForOperation(op, nil)
		payload := BillingOutboxPayload{
			OperationId:          operationID,
			SettlementSequence:   seq,
			EventType:            model.BillingEventTypeFinal,
			Amount:               charge,
			CommissionableAmount: commissionable,
			FinalQuota:           charge,
			ActualQuota:          charge,
			PreConsumedQuota:     op.PreConsumedQuota,
			FundingApplied:       walletApplied,
			FundingGap:           fundingGap,
			ProviderExcess:       providerExcess,
			AdmissionMode:        op.AdmissionMode,
			ProviderTenantId:     &providerID,
			CustomerTenantId:     op.CustomerTenantId,
			UserId:               op.UserId,
			ModelName:            op.ModelName,
			ChannelId:            op.ChannelId,
			TokenId:              op.TokenId,
			CreatedAt:            op.CreatedAt,
			FundingSourceDetail:  fundingDetailRaw,
			PriceRuleSnapshot:    op.PriceSnapshot,
		}
		if _, err := model.CreateBillingOutboxTx(tx, operationID, seq, EncodeBillingOutboxPayload(payload)); err != nil {
			return err
		}
		projectedSeq = seq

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
	if projectedSeq >= 0 && finalized != nil && finalized.Status == model.BillingOperationStatusFinalized {
		_ = ProjectPendingBillingOutboxByOperationSeq(operationID, projectedSeq)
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
	projectedSeq := -1
	err := model.DB.Transaction(func(tx *gorm.DB) error {
		user, op, err := lockUserAndBillingOperationTx(tx, operationID)
		if err != nil {
			return err
		}
		if op.Status != model.BillingOperationStatusFinalized {
			result = op
			return nil
		}
		res, delta, seq, changed, err := applyFinalizedBillingAdjustmentInTx(tx, user, op, actualQuota, reason)
		if err != nil {
			return err
		}
		result = res
		userQuotaDelta = delta
		if changed {
			projectedSeq = seq
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	postFinalizedBillingMutation(result, userQuotaDelta, projectedSeq, operationID, "billing operation adjustment")
	return result, nil
}

// postFinalizedBillingMutation performs the post-commit side effects shared by
// late quota adjustments and commissionable attribute corrections.
func postFinalizedBillingMutation(result *model.BillingOperation, userQuotaDelta int64, projectedSeq int, operationID, cacheReason string) {
	if result != nil && userQuotaDelta != 0 {
		model.SyncUserQuotaCacheDelta(result.UserId, userQuotaDelta, cacheReason)
	}
	if result != nil && result.Status == model.BillingOperationStatusFinalized {
		_ = applyBillingCompensation(operationID, result.ActualQuota)
	}
	if projectedSeq >= 0 && result != nil && result.Status == model.BillingOperationStatusFinalized {
		_ = ProjectPendingBillingOutboxByOperationSeq(operationID, projectedSeq)
	}
}

// applyFinalizedBillingAdjustmentInTx applies a late quota adjustment inside an
// existing transaction that already holds the user and operation row locks.
func applyFinalizedBillingAdjustmentInTx(tx *gorm.DB, user *model.User, op *model.BillingOperation, actualQuota int64, reason string) (*model.BillingOperation, int64, int, bool, error) {
	if strings.TrimSpace(op.ModelName) != "" && strings.TrimSpace(op.RuleSnapshot) == "" {
		return nil, 0, -1, false, model.ErrSettlementRuleFreezeMissing
	}
	oldActual := op.ActualQuota
	oldApplied := op.FundingAppliedQuota
	oldGap := op.FundingGapQuota
	seq := settlementSequenceFor(op)
	charge := actualQuota
	providerExcess := int64(0)
	newApplied := oldApplied
	newGap := oldGap
	walletDelta := int64(0)
	userQuotaDelta := int64(0)
	quotaBefore := user.Quota
	var moveAllocs []model.WalletLotAllocation

	if actualQuota > oldActual {
		delta := actualQuota - oldActual
		available := max(int64(0), user.Quota)
		payable := min(delta, available)
		providerExcess = delta - payable
		charge = oldActual + payable
		if payable > 0 {
			allocs, err := debitOperationWalletTx(tx, op.CustomerTenantId, op.UserId, op.OperationId, payable, model.WalletActionSettleDebit)
			if err != nil {
				return nil, 0, -1, false, err
			}
			moveAllocs = allocs
			walletDelta = payable
			newApplied = oldApplied + payable
		}
	} else if actualQuota < oldActual {
		reduce := oldActual - actualQuota
		if oldGap > 0 {
			gapCut := min(reduce, oldGap)
			appliedGapCut, err := model.ReduceBillingReceivableGapTx(tx, op.OperationId, gapCut, seq, reason)
			if err != nil {
				return nil, 0, -1, false, err
			}
			newGap -= appliedGapCut
			reduce -= appliedGapCut
		}
		refund := min(reduce, oldApplied)
		if refund > 0 {
			allocs, err := loadOperationWalletAllocationsTx(tx, op.OperationId)
			if err != nil {
				return nil, 0, -1, false, err
			}
			refunded, err := refundOperationWalletWithActionTx(tx, op.CustomerTenantId, op.UserId, op.OperationId, refund, allocs, model.WalletActionSettleRefund)
			if err != nil {
				return nil, 0, -1, false, err
			}
			if allocationsTotal(refunded) < refund {
				return nil, 0, -1, false, model.ErrWalletProjectionMismatch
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
				if _, err := model.AppendBillingFundingMovementTx(tx, op.OperationId, model.BillingMovementAdjustment, alloc.SourceType, ref, actualQuota-oldActual, alloc.Quota, alloc.CommissionableQuota); err != nil {
					return nil, 0, -1, false, err
				}
			} else {
				if _, err := model.AppendBillingFundingMovementTx(tx, op.OperationId, model.BillingMovementAdjustment, alloc.SourceType, ref, actualQuota-oldActual, -alloc.Quota, -alloc.CommissionableQuota); err != nil {
					return nil, 0, -1, false, err
				}
			}
		}
	}
	if walletDelta != 0 {
		quotaAfter, err := readUserQuotaTx(tx, op.UserId)
		if err != nil {
			return nil, 0, -1, false, err
		}
		userQuotaDelta = quotaAfter - quotaBefore
	}

	commissionable, err := operationCommissionableTx(tx, op.OperationId)
	if err != nil {
		return nil, 0, -1, false, err
	}
	if commissionable > newApplied {
		commissionable = newApplied
	}
	if commissionable < 0 {
		commissionable = 0
	}

	amountDelta := charge - oldActual
	commissionableDelta := commissionable - op.CommissionableActualQuota
	if amountDelta == 0 && commissionableDelta == 0 {
		return op, userQuotaDelta, -1, false, nil
	}

	eventType := model.BillingEventTypeAdjustment
	if amountDelta < 0 {
		eventType = model.BillingEventTypeRefund
	}
	if strings.TrimSpace(reason) == "" {
		reason = "late quota adjustment"
	}
	fundingDetailRaw, _, detailErr := BuildFundingSourceDetailTx(tx, op.OperationId, OperationQuotaPerUnit(op.PriceSnapshot))
	if detailErr != nil {
		return nil, 0, -1, false, detailErr
	}
	providerID := providerTenantIDForOperation(op, nil)
	payload := BillingOutboxPayload{
		OperationId:          op.OperationId,
		SettlementSequence:   seq,
		EventType:            eventType,
		Amount:               amountDelta,
		CommissionableAmount: commissionableDelta,
		FinalQuota:           charge,
		ActualQuota:          charge,
		PreConsumedQuota:     op.PreConsumedQuota,
		FundingApplied:       newApplied,
		FundingGap:           newGap,
		ProviderExcess:       providerExcess,
		Reason:               reason,
		AdmissionMode:        op.AdmissionMode,
		ProviderTenantId:     &providerID,
		CustomerTenantId:     op.CustomerTenantId,
		UserId:               op.UserId,
		ModelName:            op.ModelName,
		ChannelId:            op.ChannelId,
		TokenId:              op.TokenId,
		CreatedAt:            op.CreatedAt,
		FundingSourceDetail:  fundingDetailRaw,
		PriceRuleSnapshot:    op.PriceSnapshot,
	}
	if _, err := model.CreateBillingOutboxTx(tx, op.OperationId, seq, EncodeBillingOutboxPayload(payload)); err != nil {
		return nil, 0, -1, false, err
	}

	usageSnapshot := op.UsageSnapshot
	if updated, err := common.Marshal(map[string]any{"actual_quota": charge, "reported_quota": actualQuota, "reason": reason}); err == nil {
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
		return nil, 0, -1, false, err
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
	return op, userQuotaDelta, seq, true, nil
}

// AdjustFinalizedBillingOperationCommissionable applies an audited correction
// to the commissionable attribute of a finalized operation without changing
// total consumption. It writes an adjustment movement (zero applied delta), an
// amount=0 adjustment event and the corresponding positive/negative shares.
func AdjustFinalizedBillingOperationCommissionable(operationID string, targetCommissionable int64, reason string) (*model.BillingOperation, error) {
	if model.DB == nil || operationID == "" {
		return nil, model.ErrBillingOperationNotFound
	}
	if targetCommissionable < 0 {
		return nil, ErrBillingProjectionInvalidAmount
	}
	if strings.TrimSpace(reason) == "" {
		reason = "commissionable attribute correction"
	}
	var result *model.BillingOperation
	projectedSeq := -1
	err := model.DB.Transaction(func(tx *gorm.DB) error {
		_, op, err := lockUserAndBillingOperationTx(tx, operationID)
		if err != nil {
			return err
		}
		if op.Status != model.BillingOperationStatusFinalized {
			result = op
			return nil
		}
		if strings.TrimSpace(op.ModelName) != "" && strings.TrimSpace(op.RuleSnapshot) == "" {
			return model.ErrSettlementRuleFreezeMissing
		}
		delta := targetCommissionable - op.CommissionableActualQuota
		if delta == 0 {
			result = op
			return nil
		}
		_, detail, err := BuildFundingSourceDetailTx(tx, operationID, OperationQuotaPerUnit(op.PriceSnapshot))
		if err != nil {
			return err
		}
		if targetCommissionable > op.FundingAppliedQuota || targetCommissionable > detail.paidConsumedQuota() {
			return ErrBillingProjectionInvalidAmount
		}
		quotaPerUnit := OperationQuotaPerUnit(op.PriceSnapshot)
		deltaMicro, err := QuotaToMicroMinor(delta, quotaPerUnit)
		if err != nil {
			return err
		}
		var priorCommMicro int64
		if err := tx.Model(&model.RevenueEvent{}).
			Where("operation_id = ?", operationID).
			Select("COALESCE(SUM(commissionable_micro_minor), 0)").
			Row().Scan(&priorCommMicro); err != nil {
			return err
		}
		netCapMicro, err := operationNetCollectedCapMicroMinorTx(tx, operationID)
		if err != nil {
			return err
		}
		if err := commissionableMicroWithinNetCap(priorCommMicro, deltaMicro, netCapMicro); err != nil {
			return err
		}
		if _, err := model.AppendBillingFundingMovementTx(tx, operationID, model.BillingMovementAdjustment, "", "", 0, 0, -delta); err != nil {
			return err
		}
		seq := settlementSequenceFor(op)
		fundingDetailRaw, _, err := BuildFundingSourceDetailTx(tx, operationID, OperationQuotaPerUnit(op.PriceSnapshot))
		if err != nil {
			return err
		}
		providerID := providerTenantIDForOperation(op, nil)
		payload := BillingOutboxPayload{
			OperationId:          operationID,
			SettlementSequence:   seq,
			EventType:            model.BillingEventTypeAdjustment,
			Amount:               0,
			CommissionableAmount: delta,
			FinalQuota:           op.ActualQuota,
			ActualQuota:          op.ActualQuota,
			PreConsumedQuota:     op.PreConsumedQuota,
			FundingApplied:       op.FundingAppliedQuota,
			FundingGap:           op.FundingGapQuota,
			Reason:               reason,
			AdmissionMode:        op.AdmissionMode,
			ProviderTenantId:     &providerID,
			CustomerTenantId:     op.CustomerTenantId,
			UserId:               op.UserId,
			ModelName:            op.ModelName,
			ChannelId:            op.ChannelId,
			TokenId:              op.TokenId,
			CreatedAt:            op.CreatedAt,
			FundingSourceDetail:  fundingDetailRaw,
			PriceRuleSnapshot:    op.PriceSnapshot,
		}
		if _, err := model.CreateBillingOutboxTx(tx, operationID, seq, EncodeBillingOutboxPayload(payload)); err != nil {
			return err
		}
		if err := tx.Model(&model.BillingOperation{}).Where("id = ?", op.Id).Updates(map[string]any{
			"status":                      model.BillingOperationStatusFinalized,
			"commissionable_actual_quota": targetCommissionable,
			"next_settlement_seq":         seq + 1,
			"pending_settlement_sequence": nil,
			"token_compensation_status":   model.BillingCompensationPending,
			"stats_compensation_status":   model.BillingCompensationPending,
			"compensation_updated_at":     time.Now().Unix(),
			"version":                     gorm.Expr("version + 1"),
		}).Error; err != nil {
			return err
		}
		op.CommissionableActualQuota = targetCommissionable
		op.NextSettlementSeq = seq + 1
		op.PendingSettlementSeq = nil
		result = op
		projectedSeq = seq
		return nil
	})
	if err != nil {
		return nil, err
	}
	postFinalizedBillingMutation(result, 0, projectedSeq, operationID, "billing commissionable correction")
	return result, nil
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
	if _, err := RunBillingProjectionPass(200); err != nil {
		common.SysLog(common.LogText("billing revenue projection recovery failed: %s", err.Error()))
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
