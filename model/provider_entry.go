package model

import (
	"errors"

	"gorm.io/gorm"
)

const (
	ProviderEntryTypeDebtRecovery     = "debt_recovery"
	ProviderEntryTypeCompensationCost = "compensation_cost"
)

type ProviderEntry struct {
	Id                 int64   `json:"id" gorm:"primaryKey"`
	CustomerTenantId   int64   `json:"customer_tenant_id" gorm:"not null;index"`
	ProviderTenantId   int64   `json:"provider_tenant_id" gorm:"not null;index"`
	BeneficiaryId      int64   `json:"beneficiary_id" gorm:"not null;uniqueIndex:ux_provider_entry_source,priority:3;index:idx_provider_entry_beneficiary_period_seq,priority:1"`
	ProjectionSeq      int64   `json:"projection_seq" gorm:"not null;index:idx_provider_entry_beneficiary_period_seq,priority:3"`
	RuleItemId         int64   `json:"rule_item_id" gorm:"not null"`
	OperationId        string  `json:"operation_id" gorm:"type:varchar(64);not null;uniqueIndex:ux_provider_entry_source,priority:1"`
	SettlementSequence int     `json:"settlement_sequence" gorm:"not null;uniqueIndex:ux_provider_entry_source,priority:2"`
	EntryType          string  `json:"entry_type" gorm:"type:varchar(32);not null;uniqueIndex:ux_provider_entry_source,priority:4"`
	SourceActionKey    string  `json:"source_action_key" gorm:"type:varchar(128);not null;uniqueIndex:ux_provider_entry_source,priority:5"`
	RatioBps           int     `json:"ratio_bps" gorm:"not null"`
	AmountMicroMinor   int64   `json:"amount_micro_minor,string" gorm:"type:bigint;not null"`
	OriginalEntryId    *int64  `json:"original_entry_id"`
	SettlementPeriod   *string `json:"settlement_period" gorm:"type:varchar(7);index:idx_provider_entry_beneficiary_period_seq,priority:2"`
	CreatedAt          int64   `json:"created_at" gorm:"autoCreateTime;column:created_at"`
}

func (ProviderEntry) TableName() string { return "provider_entries" }

func validateProviderEntry(entry *ProviderEntry) error {
	if entry == nil || entry.OperationId == "" || entry.SettlementSequence < 0 || entry.ProjectionSeq <= 0 ||
		entry.CustomerTenantId <= 0 || entry.ProviderTenantId <= 0 || entry.BeneficiaryId <= 0 ||
		entry.SourceActionKey == "" || entry.RatioBps < 0 || entry.RatioBps > 10000 || entry.AmountMicroMinor == 0 {
		return ErrProviderEntryInvalid
	}
	switch entry.EntryType {
	case ProviderEntryTypeDebtRecovery, ProviderEntryTypeCompensationCost:
	default:
		return ErrProviderEntryInvalid
	}
	if entry.EntryType == ProviderEntryTypeDebtRecovery && entry.RatioBps != 10000 {
		return ErrProviderEntryInvalid
	}
	if entry.AmountMicroMinor < 0 && (entry.OriginalEntryId == nil || *entry.OriginalEntryId <= 0) {
		return ErrProviderEntryInvalid
	}
	return nil
}

// AppendProviderEntryTx inserts a signed provider entry idempotently. Negative
// entries must point at an existing positive entry of the same operation,
// center and type; cumulative reversals may never exceed the original amount.
func AppendProviderEntryTx(tx *gorm.DB, entry *ProviderEntry) (*ProviderEntry, error) {
	if tx == nil || validateProviderEntry(entry) != nil {
		return nil, ErrProviderEntryInvalid
	}
	var existing ProviderEntry
	err := tx.Where(
		"operation_id = ? AND settlement_sequence = ? AND beneficiary_id = ? AND entry_type = ? AND source_action_key = ?",
		entry.OperationId, entry.SettlementSequence, entry.BeneficiaryId, entry.EntryType, entry.SourceActionKey,
	).First(&existing).Error
	if err == nil {
		if existing.AmountMicroMinor != entry.AmountMicroMinor || existing.RatioBps != entry.RatioBps ||
			existing.RuleItemId != entry.RuleItemId || !sameOptionalInt64(existing.OriginalEntryId, entry.OriginalEntryId) {
			return nil, ErrRevenueEventConflict
		}
		return &existing, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	if entry.AmountMicroMinor < 0 {
		var original ProviderEntry
		if err := lockForUpdate(tx).First(&original, *entry.OriginalEntryId).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, ErrProviderEntryInvalid
			}
			return nil, err
		}
		if original.AmountMicroMinor <= 0 || original.EntryType != entry.EntryType ||
			original.OperationId != entry.OperationId || original.CustomerTenantId != entry.CustomerTenantId ||
			original.ProviderTenantId != entry.ProviderTenantId || original.BeneficiaryId != entry.BeneficiaryId {
			return nil, ErrProviderEntryInvalid
		}
		var reversed int64
		if err := tx.Model(&ProviderEntry{}).
			Where("original_entry_id = ?", original.Id).
			Select("COALESCE(SUM(amount_micro_minor), 0)").Scan(&reversed).Error; err != nil {
			return nil, err
		}
		if reversed+entry.AmountMicroMinor < -original.AmountMicroMinor {
			return nil, ErrProviderEntryLimitExceed
		}
	}
	if err := tx.Create(entry).Error; err != nil {
		return nil, err
	}
	return entry, nil
}

func sameOptionalInt64(a, b *int64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func ListProviderEntriesByOperationTx(tx *gorm.DB, operationID string) ([]ProviderEntry, error) {
	var rows []ProviderEntry
	err := tx.Where("operation_id = ?", operationID).Order("id asc").Find(&rows).Error
	return rows, err
}

func SumProviderEntriesByOperationTypeTx(tx *gorm.DB, operationID, entryType string, beneficiaryID int64) (int64, error) {
	var total int64
	err := tx.Model(&ProviderEntry{}).
		Where("operation_id = ? AND entry_type = ? AND beneficiary_id = ?", operationID, entryType, beneficiaryID).
		Select("COALESCE(SUM(amount_micro_minor), 0)").Scan(&total).Error
	return total, err
}

func FindProviderEntryByIDTx(tx *gorm.DB, id int64, lock bool) (*ProviderEntry, error) {
	var entry ProviderEntry
	query := tx.Where("id = ?", id)
	if lock {
		query = lockForUpdate(query)
	}
	if err := query.First(&entry).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &entry, nil
}
