package model

import (
	"errors"

	"gorm.io/gorm"
)

var (
	ErrRevenueEventInvalid      = errors.New("revenue event is invalid")
	ErrRevenueEventConflict     = errors.New("revenue event payload mismatch")
	ErrRevenueShareInvalid      = errors.New("revenue share is invalid")
	ErrProviderEntryInvalid     = errors.New("provider entry is invalid")
	ErrProviderEntryLimitExceed = errors.New("provider entry reversal exceeds original amount")
)

const (
	RevenueCurrencyCNY = "CNY"
)

type RevenueEvent struct {
	Id                       int64  `json:"id" gorm:"primaryKey"`
	OperationId              string `json:"operation_id" gorm:"type:varchar(64);not null;uniqueIndex:ux_revenue_event_op_settle_seq,priority:1"`
	SettlementSequence       int    `json:"settlement_sequence" gorm:"not null;uniqueIndex:ux_revenue_event_op_settle_seq,priority:2"`
	ProjectionSeq            int64  `json:"projection_seq" gorm:"not null;index"`
	EventType                string `json:"event_type" gorm:"type:varchar(16);not null;index"`
	CustomerTenantId         int64  `json:"customer_tenant_id" gorm:"not null;index"`
	ProviderTenantId         int64  `json:"provider_tenant_id" gorm:"not null;index"`
	UserId                   int    `json:"user_id" gorm:"index"`
	TokenId                  int    `json:"token_id"`
	ChannelId                int    `json:"channel_id"`
	ModelName                string `json:"model_name" gorm:"type:varchar(128)"`
	UsagePeriod              string `json:"usage_period" gorm:"type:varchar(10);index"`
	PreConsumedQuota         int64  `json:"pre_consumed_quota" gorm:"type:bigint"`
	FinalQuota               int64  `json:"final_quota" gorm:"type:bigint"`
	Amount                   int64  `json:"amount" gorm:"type:bigint;not null"`
	ConsumptionMicroMinor    int64  `json:"consumption_micro_minor,string" gorm:"type:bigint;not null"`
	CommissionableAmount     int64  `json:"commissionable_amount" gorm:"type:bigint;not null"`
	CommissionableMicroMinor int64  `json:"commissionable_micro_minor,string" gorm:"type:bigint;not null"`
	Currency                 string `json:"currency" gorm:"type:varchar(8);not null"`
	FundingSourceDetail      string `json:"funding_source_detail" gorm:"type:text"`
	PriceRuleSnapshot        string `json:"price_rule_snapshot" gorm:"type:text"`
	OriginalEventId          *int64 `json:"original_event_id"`
	AdjustmentReason         string `json:"adjustment_reason" gorm:"type:text"`
	CreatedAt                int64  `json:"created_at" gorm:"autoCreateTime;column:created_at"`
}

func (RevenueEvent) TableName() string { return "revenue_events" }

type RevenueShare struct {
	Id                int64   `json:"id" gorm:"primaryKey"`
	EventId           int64   `json:"event_id" gorm:"not null;uniqueIndex:ux_event_beneficiary,priority:1;index"`
	BeneficiaryId     int64   `json:"beneficiary_id" gorm:"not null;uniqueIndex:ux_event_beneficiary,priority:2;index:idx_revenue_share_beneficiary_period,priority:1"`
	RuleItemId        int64   `json:"rule_item_id" gorm:"not null"`
	RatioBps          int     `json:"ratio_bps" gorm:"not null"`
	PayableMicroMinor int64   `json:"payable_micro_minor,string" gorm:"type:bigint;not null"`
	UsagePeriod       string  `json:"usage_period" gorm:"type:varchar(10);index:idx_revenue_share_beneficiary_period,priority:2"`
	SettlementPeriod  *string `json:"settlement_period" gorm:"type:varchar(7)"`
	ProjectionSeq     int64   `json:"projection_seq" gorm:"not null;index"`
	OriginalShareId   *int64  `json:"original_share_id"`
	RuleSnapshot      string  `json:"rule_snapshot" gorm:"type:text"`
	CreatedAt         int64   `json:"created_at" gorm:"autoCreateTime;column:created_at"`
}

func (RevenueShare) TableName() string { return "revenue_shares" }

func validateRevenueEvent(event *RevenueEvent) error {
	if event == nil || event.OperationId == "" || event.SettlementSequence < 0 || event.ProjectionSeq <= 0 {
		return ErrRevenueEventInvalid
	}
	switch event.EventType {
	case BillingEventTypeFinal, BillingEventTypeAdjustment, BillingEventTypeRefund:
	default:
		return ErrRevenueEventInvalid
	}
	if event.CustomerTenantId <= 0 || event.ProviderTenantId <= 0 || event.Currency != RevenueCurrencyCNY {
		return ErrRevenueEventInvalid
	}
	if event.EventType != BillingEventTypeFinal && event.AdjustmentReason == "" {
		return ErrRevenueEventInvalid
	}
	if event.Amount == 0 && event.CommissionableAmount == 0 {
		return ErrRevenueEventInvalid
	}
	return nil
}

// CreateRevenueEventTx inserts an event idempotently by (operation_id,
// settlement_sequence). Replaying the same payload returns the stored row; a
// different payload is rejected.
func CreateRevenueEventTx(tx *gorm.DB, event *RevenueEvent) (*RevenueEvent, error) {
	if tx == nil || validateRevenueEvent(event) != nil {
		return nil, ErrRevenueEventInvalid
	}
	var existing RevenueEvent
	err := tx.Where("operation_id = ? AND settlement_sequence = ?", event.OperationId, event.SettlementSequence).First(&existing).Error
	if err == nil {
		if existing.EventType != event.EventType || existing.Amount != event.Amount ||
			existing.CommissionableAmount != event.CommissionableAmount || existing.FinalQuota != event.FinalQuota ||
			existing.ConsumptionMicroMinor != event.ConsumptionMicroMinor || existing.CommissionableMicroMinor != event.CommissionableMicroMinor ||
			existing.CustomerTenantId != event.CustomerTenantId || existing.ProviderTenantId != event.ProviderTenantId ||
			existing.ModelName != event.ModelName || existing.UsagePeriod != event.UsagePeriod ||
			existing.Currency != event.Currency || !sameOptionalInt64(existing.OriginalEventId, event.OriginalEventId) {
			return nil, ErrRevenueEventConflict
		}
		return &existing, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	if err := tx.Create(event).Error; err != nil {
		return nil, err
	}
	return event, nil
}

func FindRevenueEventByOperationSeqTx(tx *gorm.DB, operationID string, settlementSequence int) (*RevenueEvent, error) {
	var event RevenueEvent
	if err := tx.Where("operation_id = ? AND settlement_sequence = ?", operationID, settlementSequence).First(&event).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &event, nil
}

// FindFirstNonZeroRevenueEventTx returns the first event for an operation that
// carries a non-zero amount or commissionable amount.
func FindFirstNonZeroRevenueEventTx(tx *gorm.DB, operationID string) (*RevenueEvent, error) {
	var event RevenueEvent
	err := tx.Where("operation_id = ? AND (amount <> 0 OR commissionable_amount <> 0)", operationID).
		Order("settlement_sequence asc, id asc").First(&event).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &event, nil
}

// FindFirstCommissionableRevenueEventTx returns the first event for an
// operation with a non-zero commissionable micro minor amount.
func FindFirstCommissionableRevenueEventTx(tx *gorm.DB, operationID string) (*RevenueEvent, error) {
	var event RevenueEvent
	err := tx.Where("operation_id = ? AND commissionable_micro_minor <> 0", operationID).
		Order("settlement_sequence asc, id asc").First(&event).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &event, nil
}

func CreateRevenueShareTx(tx *gorm.DB, share *RevenueShare) (*RevenueShare, error) {
	if tx == nil || share == nil || share.EventId <= 0 || share.BeneficiaryId <= 0 ||
		share.ProjectionSeq <= 0 || share.PayableMicroMinor == 0 || share.RatioBps <= 0 {
		return nil, ErrRevenueShareInvalid
	}
	var existing RevenueShare
	err := tx.Where("event_id = ? AND beneficiary_id = ?", share.EventId, share.BeneficiaryId).First(&existing).Error
	if err == nil {
		if existing.PayableMicroMinor != share.PayableMicroMinor || existing.RuleItemId != share.RuleItemId || existing.RatioBps != share.RatioBps ||
			!sameOptionalInt64(existing.OriginalShareId, share.OriginalShareId) {
			return nil, ErrRevenueEventConflict
		}
		return &existing, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	if share.OriginalShareId != nil {
		if err := validateOriginalRevenueShareTx(tx, share); err != nil {
			return nil, err
		}
	}
	if err := tx.Create(share).Error; err != nil {
		return nil, err
	}
	return share, nil
}

func validateOriginalRevenueShareTx(tx *gorm.DB, share *RevenueShare) error {
	var current RevenueEvent
	if err := tx.First(&current, share.EventId).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrRevenueShareInvalid
		}
		return err
	}
	var original RevenueShare
	if err := tx.First(&original, *share.OriginalShareId).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrRevenueShareInvalid
		}
		return err
	}
	if original.BeneficiaryId != share.BeneficiaryId || original.EventId == share.EventId {
		return ErrRevenueShareInvalid
	}
	var originalEvent RevenueEvent
	if err := tx.First(&originalEvent, original.EventId).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrRevenueShareInvalid
		}
		return err
	}
	if originalEvent.OperationId != current.OperationId {
		return ErrRevenueShareInvalid
	}
	if originalEvent.CommissionableMicroMinor == 0 || current.SettlementSequence <= originalEvent.SettlementSequence {
		return ErrRevenueShareInvalid
	}
	var earlierCommissionable int64
	if err := tx.Model(&RevenueEvent{}).
		Where("operation_id = ? AND settlement_sequence < ? AND commissionable_micro_minor <> 0", current.OperationId, originalEvent.SettlementSequence).
		Count(&earlierCommissionable).Error; err != nil {
		return err
	}
	if earlierCommissionable > 0 {
		return ErrRevenueShareInvalid
	}
	return nil
}

func ListRevenueSharesByEventTx(tx *gorm.DB, eventID int64) ([]RevenueShare, error) {
	var shares []RevenueShare
	err := tx.Where("event_id = ?", eventID).Order("beneficiary_id asc").Find(&shares).Error
	return shares, err
}

func FindRevenueShareByEventBeneficiaryTx(tx *gorm.DB, eventID, beneficiaryID int64) (*RevenueShare, error) {
	var share RevenueShare
	err := tx.Where("event_id = ? AND beneficiary_id = ?", eventID, beneficiaryID).First(&share).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &share, nil
}
