package service

import (
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
)

// SelectCandidateRuleBookmarksTx resolves and bookmarks the settlement rule
// each candidate provider would use at operation creation time. Uncovered
// candidates are returned in the error only when they are the explicitly
// required provider; automatic candidates without coverage are omitted.
func SelectCandidateRuleBookmarksTx(tx *gorm.DB, tenantID int64, modelName string, candidates []int64, requiredProvider int64, at int64) ([]model.SettlementRuleBookmark, error) {
	if tx == nil || tenantID <= 0 || strings.TrimSpace(modelName) == "" {
		return nil, model.ErrSettlementRuleInvalid
	}
	if at <= 0 {
		at = nowUnix()
	}
	seen := map[int64]bool{}
	ordered := make([]int64, 0, len(candidates)+1)
	for _, id := range candidates {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		ordered = append(ordered, id)
	}
	if requiredProvider > 0 && !seen[requiredProvider] {
		seen[requiredProvider] = true
		ordered = append(ordered, requiredProvider)
	}
	bookmarks := make([]model.SettlementRuleBookmark, 0, len(ordered))
	hasRequired := requiredProvider <= 0
	for _, providerID := range ordered {
		bookmark, err := model.SelectSettlementRuleBookmarkTx(tx, tenantID, modelName, providerID, at)
		if err != nil {
			return nil, err
		}
		if bookmark == nil {
			if providerID == requiredProvider {
				return nil, model.ErrTenantModelRuleNotCovered
			}
			continue
		}
		if providerID == requiredProvider {
			hasRequired = true
		}
		bookmarks = append(bookmarks, *bookmark)
	}
	if !hasRequired || len(bookmarks) == 0 {
		return nil, model.ErrTenantModelRuleNotCovered
	}
	return bookmarks, nil
}

// FreezeSettlementRuleAtFinalProviderTx freezes the final provider's bookmarked
// rule version and items into the operation. It never reselects current rules
// or reads current beneficiaries' active status.
func FreezeSettlementRuleAtFinalProviderTx(tx *gorm.DB, op *model.BillingOperation, providerTenantID int64, frozenAt int64) (*model.SettlementRuleSnapshot, error) {
	if tx == nil || op == nil || providerTenantID <= 0 {
		return nil, model.ErrSettlementRuleFreezeMissing
	}
	if strings.TrimSpace(op.RuleSnapshot) != "" {
		existing, err := model.DecodeSettlementRuleSnapshot(op.RuleSnapshot)
		if err != nil || existing == nil {
			return nil, model.ErrSettlementRuleFreezeMissing
		}
		// A frozen terminal snapshot is immutable. Later recovery or retries
		// must reuse it even if a caller supplies a different provider hint.
		return existing, nil
	}
	bookmark, err := model.FindCandidateRuleBookmark(op.CandidateRuleBookmarks, providerTenantID)
	if err != nil || bookmark == nil {
		return nil, model.ErrSettlementRuleFreezeMissing
	}
	if frozenAt <= 0 {
		frozenAt = op.CreatedAt
	}
	snapshot, err := model.LoadSettlementRuleSnapshotTx(tx, bookmark, frozenAt)
	if err != nil {
		return nil, err
	}
	encoded := model.EncodeSettlementRuleSnapshot(snapshot)
	updates := map[string]any{"rule_snapshot": encoded}
	if err := tx.Model(&model.BillingOperation{}).Where("id = ?", op.Id).Updates(updates).Error; err != nil {
		return nil, err
	}
	op.RuleSnapshot = encoded
	return snapshot, nil
}

// OperationRuleSnapshot returns the frozen rule snapshot stored on an
// operation, or an error when the snapshot is missing/corrupted.
func OperationRuleSnapshot(operationID string) (*model.SettlementRuleSnapshot, error) {
	op, err := model.FindBillingOperation(operationID)
	if err != nil {
		return nil, err
	}
	return OperationRuleSnapshotFromOperation(op)
}

func OperationRuleSnapshotFromOperation(op *model.BillingOperation) (*model.SettlementRuleSnapshot, error) {
	if op == nil || strings.TrimSpace(op.RuleSnapshot) == "" {
		return nil, model.ErrSettlementRuleFreezeMissing
	}
	snapshot, err := model.DecodeSettlementRuleSnapshot(op.RuleSnapshot)
	if err != nil {
		return nil, model.ErrSettlementRuleFreezeMissing
	}
	return snapshot, nil
}

func nowUnix() int64 {
	return common.GetTimestamp()
}
