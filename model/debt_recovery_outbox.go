package model

import (
	"errors"
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// createDebtRecoveryOutboxTx writes an entry-only recovery outbox for one
// repayment action. It freezes the original operation's supplying center from
// the operation rule snapshot and converts the repaid quota with the original
// price snapshot.
func createDebtRecoveryOutboxTx(tx *gorm.DB, operationID string, providerTenantID int64, action *BillingReceivableAction, quota int64) error {
	if tx == nil || operationID == "" || quota <= 0 || action == nil {
		return nil
	}
	if !tx.Migrator().HasTable(&BillingOutbox{}) || !tx.Migrator().HasTable(&ProviderEntry{}) {
		return nil
	}
	op, err := FindBillingOperationTx(tx, operationID, true)
	if err != nil {
		if errors.Is(err, ErrBillingOperationNotFound) {
			return nil
		}
		return err
	}
	if op.Status != BillingOperationStatusFinalized {
		return ErrBillingOperationInvalidState
	}
	if op.PendingSettlementSeq != nil {
		return ErrBillingOperationInvalidState
	}
	snapshot, err := DecodeSettlementRuleSnapshot(op.RuleSnapshot)
	if err != nil || snapshot == nil {
		return ErrSettlementRuleFreezeMissing
	}
	provider := providerTenantID
	if provider <= 0 && op.ProviderTenantId != nil {
		provider = *op.ProviderTenantId
	}
	if provider <= 0 {
		provider = op.CustomerTenantId
	}
	center, ok := snapshot.FindCenterBeneficiary(provider)
	if !ok {
		return ErrSettlementRuleFreezeMissing
	}
	micro, err := QuotaToMicroMinor(quota, OperationQuotaPerUnit(op.PriceSnapshot))
	if err != nil {
		return err
	}
	if micro <= 0 {
		return ErrRevenueEventInvalid
	}
	seq := op.NextSettlementSeq
	providerCopy := provider
	payload := BillingOutboxPayload{
		OperationId:        operationID,
		SettlementSequence: seq,
		EntryOnly:          true,
		ProviderTenantId:   &providerCopy,
		CustomerTenantId:   op.CustomerTenantId,
		UserId:             op.UserId,
		ModelName:          op.ModelName,
		ChannelId:          op.ChannelId,
		TokenId:            op.TokenId,
		CreatedAt:          op.CreatedAt,
		PriceRuleSnapshot:  op.PriceSnapshot,
		ProviderEntries: []BillingProviderEntryPayload{{
			EntryType:        ProviderEntryTypeDebtRecovery,
			BeneficiaryId:    center.BeneficiaryId,
			RuleItemId:       center.RuleItemId,
			RatioBps:         10000,
			AmountMicroMinor: micro,
			SourceActionKey:  fmt.Sprintf("repay_action:%d", action.Id),
		}},
	}
	encoded, err := common.Marshal(payload)
	if err != nil {
		return err
	}
	if _, err := CreateBillingOutboxTx(tx, operationID, seq, string(encoded)); err != nil {
		return err
	}
	return tx.Model(&BillingOperation{}).Where("id = ?", op.Id).Updates(map[string]any{
		"next_settlement_seq": seq + 1,
		"version":             gorm.Expr("version + 1"),
	}).Error
}
