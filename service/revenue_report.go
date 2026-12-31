package service

import (
	"bytes"
	"encoding/csv"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/model"
)

// ResolveTenantRevenueReportScope builds the report scope for a tenant console
// account. The tenant type determines whether the caller is a distributor
// (own sales/own shares) or a compute center (supplied usage/three-party
// shares). Root is handled separately by an explicit root scope.
func ResolveTenantRevenueReportScope(tenantID int64) (model.RevenueReportScope, error) {
	if tenantID <= 0 {
		return model.RevenueReportScope{}, model.ErrRevenueReportInvalid
	}
	tenant, err := model.GetTenantById(tenantID)
	if err != nil {
		return model.RevenueReportScope{}, err
	}
	if tenant == nil {
		return model.RevenueReportScope{}, model.ErrRevenueReportInvalid
	}
	return model.RevenueReportScope{
		IsRoot:     false,
		TenantID:   tenantID,
		TenantType: tenant.Type,
	}, nil
}

// RootRevenueReportScope returns the unrestricted root report scope.
func RootRevenueReportScope() model.RevenueReportScope {
	return model.RevenueReportScope{IsRoot: true, TenantType: model.TenantTypePlatform}
}

// ExportRevenueReportCSV exports all authorized transaction rows as a single
// CSV with a record_type column. All *_micro_minor values are emitted from
// their exact integer representation (never via float/Number conversion), so
// values such as 9007199254740993 and -9007199254740993 round-trip exactly.
func ExportRevenueReportCSV(scope model.RevenueReportScope, filter model.RevenueReportFilter, view string) ([]byte, error) {
	events, shares, entries, err := model.ListRevenueReportExportRows(scope, filter, view)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	writer := csv.NewWriter(&buf)
	header := []string{
		"record_type", "record_id", "event_id", "operation_id", "settlement_sequence",
		"projection_seq", "event_type", "entry_type", "customer_tenant_id", "provider_tenant_id",
		"beneficiary_id", "beneficiary_type", "beneficiary_code", "beneficiary_tenant_id",
		"user_id", "token_id", "channel_id", "model_name", "usage_period", "settlement_period",
		"pre_consumed_quota", "final_quota", "event_amount_quota", "consumption_micro_minor",
		"commissionable_amount", "commissionable_micro_minor", "payable_micro_minor",
		"entry_amount_micro_minor", "ratio_bps", "rule_item_id", "source_action_key",
		"original_record_id", "adjustment_reason", "currency", "created_at",
		"username", "operation_created_at",
	}
	if err := writer.Write(header); err != nil {
		return nil, err
	}
	for _, row := range events {
		original := ""
		if row.OriginalEventId != nil {
			original = strconv.FormatInt(*row.OriginalEventId, 10)
		}
		record := []string{
			"event",
			strconv.FormatInt(row.Id, 10),
			"",
			csvSafeText(row.OperationId),
			strconv.Itoa(row.SettlementSequence),
			strconv.FormatInt(row.ProjectionSeq, 10),
			csvSafeText(row.EventType),
			"",
			strconv.FormatInt(row.CustomerTenantId, 10),
			strconv.FormatInt(row.ProviderTenantId, 10),
			"", "", "", "",
			strconv.Itoa(row.UserId),
			strconv.Itoa(row.TokenId),
			strconv.Itoa(row.ChannelId),
			csvSafeText(row.ModelName),
			csvSafeText(row.UsagePeriod),
			"",
			strconv.FormatInt(row.PreConsumedQuota, 10),
			strconv.FormatInt(row.FinalQuota, 10),
			strconv.FormatInt(row.Amount, 10),
			strconv.FormatInt(row.ConsumptionMicroMinor, 10),
			strconv.FormatInt(row.CommissionableAmount, 10),
			strconv.FormatInt(row.CommissionableMicroMinor, 10),
			"", "",
			"", "",
			"",
			original,
			csvSafeText(row.AdjustmentReason),
			csvSafeText(row.Currency),
			strconv.FormatInt(row.CreatedAt, 10),
			csvSafeText(row.Username),
			strconv.FormatInt(row.OperationCreatedAt, 10),
		}
		if err := writer.Write(record); err != nil {
			return nil, err
		}
	}
	for _, row := range shares {
		original := ""
		if row.OriginalShareId != nil {
			original = strconv.FormatInt(*row.OriginalShareId, 10)
		}
		beneficiaryTenant := ""
		if row.BeneficiaryTenantId != nil {
			beneficiaryTenant = strconv.FormatInt(*row.BeneficiaryTenantId, 10)
		}
		record := []string{
			"share",
			strconv.FormatInt(row.Id, 10),
			strconv.FormatInt(row.EventId, 10),
			csvSafeText(row.OperationId),
			strconv.Itoa(row.SettlementSequence),
			strconv.FormatInt(row.ProjectionSeq, 10),
			csvSafeText(row.EventType),
			"",
			strconv.FormatInt(row.CustomerTenantId, 10),
			strconv.FormatInt(row.ProviderTenantId, 10),
			strconv.FormatInt(row.BeneficiaryId, 10),
			csvSafeText(row.BeneficiaryType),
			csvSafeText(row.BeneficiaryCode),
			beneficiaryTenant,
			strconv.Itoa(row.UserId), "", "",
			csvSafeText(row.ModelName),
			csvSafeText(row.UsagePeriod),
			csvOptionalString(row.SettlementPeriod),
			"", "", "",
			"", "", "",
			strconv.FormatInt(row.PayableMicroMinor, 10),
			"",
			strconv.Itoa(row.RatioBps),
			strconv.FormatInt(row.RuleItemId, 10),
			"",
			original,
			"",
			"CNY",
			strconv.FormatInt(row.CreatedAt, 10),
			csvSafeText(row.Username),
			strconv.FormatInt(row.OperationCreatedAt, 10),
		}
		if err := writer.Write(record); err != nil {
			return nil, err
		}
	}
	for _, row := range entries {
		original := ""
		if row.OriginalEntryId != nil {
			original = strconv.FormatInt(*row.OriginalEntryId, 10)
		}
		record := []string{
			"provider_entry",
			strconv.FormatInt(row.Id, 10),
			"",
			csvSafeText(row.OperationId),
			strconv.Itoa(row.SettlementSequence),
			strconv.FormatInt(row.ProjectionSeq, 10),
			"",
			csvSafeText(row.EntryType),
			strconv.FormatInt(row.CustomerTenantId, 10),
			strconv.FormatInt(row.ProviderTenantId, 10),
			strconv.FormatInt(row.BeneficiaryId, 10),
			csvSafeText(row.BeneficiaryType),
			csvSafeText(row.BeneficiaryCode),
			"",
			strconv.Itoa(row.UserId), "", "",
			csvSafeText(row.ModelName),
			csvSafeText(row.UsagePeriod),
			csvOptionalString(row.SettlementPeriod),
			"", "", "",
			"", "", "",
			"",
			strconv.FormatInt(row.AmountMicroMinor, 10),
			strconv.Itoa(row.RatioBps),
			strconv.FormatInt(row.RuleItemId, 10),
			csvSafeText(row.SourceActionKey),
			original,
			"",
			"CNY",
			strconv.FormatInt(row.CreatedAt, 10),
			csvSafeText(row.Username),
			strconv.FormatInt(row.OperationCreatedAt, 10),
		}
		if err := writer.Write(record); err != nil {
			return nil, err
		}
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func csvOptionalString(value *string) string {
	if value == nil {
		return ""
	}
	return csvSafeText(*value)
}

// csvSafeText neutralizes spreadsheet formula prefixes for free-text cells
// while leaving numeric/micro_minor columns untouched (they bypass this helper).
func csvSafeText(value string) string {
	if value == "" {
		return ""
	}
	switch value[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + value
	}
	return value
}

// RevenueReportExportFilename builds a stable, filesystem-safe CSV filename.
func RevenueReportExportFilename(now time.Time, prefix string) string {
	if strings.TrimSpace(prefix) == "" {
		prefix = "revenue-report"
	}
	return prefix + "-" + now.Format("20060102-150405") + ".csv"
}
