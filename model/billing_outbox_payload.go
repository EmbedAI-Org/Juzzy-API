package model

// BillingProviderEntryPayload describes one explicit provider entry (or
// reversal) carried by an entry-only recovery outbox.
type BillingProviderEntryPayload struct {
	EntryType        string `json:"entry_type"`
	BeneficiaryId    int64  `json:"beneficiary_id"`
	RuleItemId       int64  `json:"rule_item_id"`
	RatioBps         int    `json:"ratio_bps"`
	AmountMicroMinor int64  `json:"amount_micro_minor,string"`
	SourceActionKey  string `json:"source_action_key"`
	OriginalEntryId  *int64 `json:"original_entry_id,omitempty"`
}

// BillingOutboxPayload is the complete, immutable payload stored in
// billing_outbox and consumed by the revenue projection worker.
type BillingOutboxPayload struct {
	OperationId          string                        `json:"operation_id"`
	SettlementSequence   int                           `json:"settlement_sequence"`
	EventType            string                        `json:"event_type"`
	EntryOnly            bool                          `json:"entry_only,omitempty"`
	Amount               int64                         `json:"amount"`
	CommissionableAmount int64                         `json:"commissionable_amount"`
	FinalQuota           int64                         `json:"final_quota"`
	ActualQuota          int64                         `json:"actual_quota"`
	PreConsumedQuota     int64                         `json:"pre_consumed_quota"`
	FundingApplied       int64                         `json:"funding_applied"`
	FundingGap           int64                         `json:"funding_gap"`
	ProviderExcess       int64                         `json:"provider_excess"`
	Reason               string                        `json:"reason,omitempty"`
	AdmissionMode        string                        `json:"admission_mode,omitempty"`
	ProviderTenantId     *int64                        `json:"provider_tenant_id"`
	CustomerTenantId     int64                         `json:"customer_tenant_id,omitempty"`
	UserId               int                           `json:"user_id,omitempty"`
	ModelName            string                        `json:"model_name,omitempty"`
	ChannelId            int                           `json:"channel_id,omitempty"`
	TokenId              int                           `json:"token_id,omitempty"`
	CreatedAt            int64                         `json:"created_at,omitempty"`
	FundingSourceDetail  string                        `json:"funding_source_detail,omitempty"`
	PriceRuleSnapshot    string                        `json:"price_rule_snapshot,omitempty"`
	ProviderEntries      []BillingProviderEntryPayload `json:"provider_entries,omitempty"`
}
