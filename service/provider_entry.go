package service

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
)

// ReverseBillingProviderEntry appends a negative provider entry that reverses
// part of an existing positive entry. Debt recovery reversals also restore the
// original receivable and wallet debt remaining quota; compensation cost
// reversals only reverse the entry itself.
func ReverseBillingProviderEntry(entryID, amountMicroMinor int64, reason string) error {
	if model.DB == nil || entryID <= 0 || amountMicroMinor <= 0 {
		return model.ErrProviderEntryInvalid
	}
	if strings.TrimSpace(reason) == "" {
		reason = "provider entry reversal"
	}
	projectedSeq := -1
	operationID := ""
	err := model.DB.Transaction(func(tx *gorm.DB) error {
		// Follow the global lock order: user -> operation/entry -> receivable.
		originalPeek, err := model.FindProviderEntryByIDTx(tx, entryID, false)
		if err != nil {
			return err
		}
		if originalPeek == nil || originalPeek.AmountMicroMinor <= 0 {
			return model.ErrProviderEntryInvalid
		}
		opPeek, err := model.FindBillingOperationTx(tx, originalPeek.OperationId, false)
		if err != nil {
			return err
		}
		if _, err := model.LockUserForBillingTx(tx, opPeek.CustomerTenantId, opPeek.UserId); err != nil {
			return err
		}
		original, err := model.FindProviderEntryByIDTx(tx, entryID, true)
		if err != nil {
			return err
		}
		if original == nil || original.AmountMicroMinor <= 0 {
			return model.ErrProviderEntryInvalid
		}
		var reversed int64
		if err := tx.Model(&model.ProviderEntry{}).
			Where("original_entry_id = ?", original.Id).
			Select("COALESCE(SUM(amount_micro_minor), 0)").Scan(&reversed).Error; err != nil {
			return err
		}
		remaining := original.AmountMicroMinor + reversed
		if amountMicroMinor > remaining || remaining <= 0 {
			return model.ErrProviderEntryLimitExceed
		}
		op, err := model.FindBillingOperationTx(tx, original.OperationId, true)
		if err != nil {
			return err
		}
		snapshot, err := model.DecodeSettlementRuleSnapshot(op.RuleSnapshot)
		if err != nil || snapshot == nil {
			return model.ErrSettlementRuleFreezeMissing
		}
		if _, ok := snapshot.FindCenterBeneficiary(original.ProviderTenantId); !ok {
			return model.ErrSettlementRuleFreezeMissing
		}
		seq := op.NextSettlementSeq
		if original.EntryType == model.ProviderEntryTypeDebtRecovery {
			actionID, ok := parseRepayActionSourceKey(original.SourceActionKey)
			if !ok {
				return model.ErrProviderEntryInvalid
			}
			quota := int64(0)
			if amountMicroMinor < remaining {
				quota, err = model.MicroMinorToQuota(amountMicroMinor, model.OperationQuotaPerUnit(op.PriceSnapshot))
				if err != nil {
					return err
				}
				if quota <= 0 {
					quota = 1
				}
			}
			if _, err := model.ReverseBillingReceivableRepayTx(tx, actionID, quota,
				fmt.Sprintf("reverse_provider_entry:%d:%d", original.Id, seq), reason); err != nil {
				return err
			}
		}
		providerID := original.ProviderTenantId
		originalID := original.Id
		payload := BillingOutboxPayload{
			OperationId:        original.OperationId,
			SettlementSequence: seq,
			EntryOnly:          true,
			ProviderTenantId:   &providerID,
			CustomerTenantId:   op.CustomerTenantId,
			UserId:             op.UserId,
			ModelName:          op.ModelName,
			ChannelId:          op.ChannelId,
			TokenId:            op.TokenId,
			CreatedAt:          op.CreatedAt,
			PriceRuleSnapshot:  op.PriceSnapshot,
			ProviderEntries: []BillingProviderEntryPayload{{
				EntryType:        original.EntryType,
				BeneficiaryId:    original.BeneficiaryId,
				RuleItemId:       original.RuleItemId,
				RatioBps:         original.RatioBps,
				AmountMicroMinor: -amountMicroMinor,
				SourceActionKey:  fmt.Sprintf("reverse_entry:%d:%d", original.Id, seq),
				OriginalEntryId:  &originalID,
			}},
		}
		if _, err := model.CreateBillingOutboxTx(tx, original.OperationId, seq, EncodeBillingOutboxPayload(payload)); err != nil {
			return err
		}
		if err := tx.Model(&model.BillingOperation{}).Where("id = ?", op.Id).Updates(map[string]any{
			"next_settlement_seq": seq + 1,
			"version":             gorm.Expr("version + 1"),
		}).Error; err != nil {
			return err
		}
		operationID = original.OperationId
		projectedSeq = seq
		return nil
	})
	if err != nil {
		return err
	}
	if projectedSeq >= 0 {
		_ = ProjectPendingBillingOutboxByOperationSeq(operationID, projectedSeq)
	}
	return nil
}

func parseRepayActionSourceKey(key string) (int64, bool) {
	const prefix = "repay_action:"
	if !strings.HasPrefix(key, prefix) {
		return 0, false
	}
	id, err := strconv.ParseInt(strings.TrimPrefix(key, prefix), 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}
