package model

import (
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
)

var (
	ErrRevenueReportUnavailable = errors.New("revenue report is unavailable")
	ErrRevenueReportInvalid     = errors.New("revenue report filter is invalid")
	ErrRevenueReportOverflow    = errors.New("revenue report aggregate overflows int64")
)

const (
	RevenueReportViewEvents          = "events"
	RevenueReportViewShares          = "shares"
	RevenueReportViewProviderEntries = "provider_entries"

	revenueReportShanghaiOffsetSeconds = int64(8 * 3600)
)

// RevenueReportScope carries the caller's authorization scope. Root sees all
// tenants; distributor/platform tenants see their own sales and own shares;
// compute centers see their supplied usage and three-party shares.
type RevenueReportScope struct {
	IsRoot     bool   `json:"is_root"`
	TenantID   int64  `json:"tenant_id"`
	TenantType string `json:"tenant_type"`
}

// RevenueReportFilter is the shared filter for the transaction ledger views.
// SettlementPeriod is deliberately not filterable in stage 08 because every
// share/entry is unclaimed and settlement_period is always NULL.
type RevenueReportFilter struct {
	View             string `json:"view"`
	CustomerTenantId int64  `json:"customer_tenant_id,omitempty"`
	ProviderTenantId int64  `json:"provider_tenant_id,omitempty"`
	BeneficiaryId    int64  `json:"beneficiary_id,omitempty"`
	UsagePeriod      string `json:"usage_period,omitempty"`
	ModelName        string `json:"model_name,omitempty"`
	EventType        string `json:"event_type,omitempty"`
	EntryType        string `json:"entry_type,omitempty"`
	OperationId      string `json:"operation_id,omitempty"`
	StartTimestamp   int64  `json:"start_timestamp,omitempty"`
	EndTimestamp     int64  `json:"end_timestamp,omitempty"`
	CreatedFrom      int64  `json:"created_from,omitempty"`
	CreatedTo        int64  `json:"created_to,omitempty"`
	Page             int    `json:"page"`
	PageSize         int    `json:"page_size"`
}

type RevenueEventReportRow struct {
	Id                       int64  `json:"id"`
	OperationId              string `json:"operation_id"`
	SettlementSequence       int    `json:"settlement_sequence"`
	ProjectionSeq            int64  `json:"projection_seq"`
	EventType                string `json:"event_type"`
	CustomerTenantId         int64  `json:"customer_tenant_id"`
	ProviderTenantId         int64  `json:"provider_tenant_id"`
	UserId                   int    `json:"user_id"`
	TokenId                  int    `json:"token_id"`
	ChannelId                int    `json:"channel_id"`
	ModelName                string `json:"model_name"`
	UsagePeriod              string `json:"usage_period"`
	PreConsumedQuota         int64  `json:"pre_consumed_quota"`
	FinalQuota               int64  `json:"final_quota"`
	Amount                   int64  `json:"amount"`
	ConsumptionMicroMinor    int64  `json:"consumption_micro_minor,string"`
	CommissionableAmount     int64  `json:"commissionable_amount"`
	CommissionableMicroMinor int64  `json:"commissionable_micro_minor,string"`
	Currency                 string `json:"currency"`
	FundingSourceDetail      string `json:"funding_source_detail"`
	PriceRuleSnapshot        string `json:"price_rule_snapshot"`
	OriginalEventId          *int64 `json:"original_event_id"`
	AdjustmentReason         string `json:"adjustment_reason"`
	CreatedAt                int64  `json:"created_at"`
	Username                 string `json:"username"`
	OperationCreatedAt       int64  `json:"operation_created_at"`
}

type RevenueShareReportRow struct {
	Id                  int64   `json:"id"`
	EventId             int64   `json:"event_id"`
	OperationId         string  `json:"operation_id"`
	SettlementSequence  int     `json:"settlement_sequence"`
	ProjectionSeq       int64   `json:"projection_seq"`
	EventType           string  `json:"event_type"`
	CustomerTenantId    int64   `json:"customer_tenant_id"`
	ProviderTenantId    int64   `json:"provider_tenant_id"`
	UserId              int     `json:"user_id"`
	Username            string  `json:"username"`
	ModelName           string  `json:"model_name"`
	BeneficiaryId       int64   `json:"beneficiary_id"`
	BeneficiaryType     string  `json:"beneficiary_type"`
	BeneficiaryCode     string  `json:"beneficiary_code"`
	BeneficiaryTenantId *int64  `json:"beneficiary_tenant_id"`
	RuleItemId          int64   `json:"rule_item_id"`
	RatioBps            int     `json:"ratio_bps"`
	PayableMicroMinor   int64   `json:"payable_micro_minor,string"`
	UsagePeriod         string  `json:"usage_period"`
	SettlementPeriod    *string `json:"settlement_period"`
	OriginalShareId     *int64  `json:"original_share_id"`
	RuleSnapshot        string  `json:"rule_snapshot"`
	CreatedAt           int64   `json:"created_at"`
	OperationCreatedAt  int64   `json:"operation_created_at"`
}

type RevenueProviderEntryReportRow struct {
	Id                 int64   `json:"id"`
	OperationId        string  `json:"operation_id"`
	SettlementSequence int     `json:"settlement_sequence"`
	ProjectionSeq      int64   `json:"projection_seq"`
	CustomerTenantId   int64   `json:"customer_tenant_id"`
	ProviderTenantId   int64   `json:"provider_tenant_id"`
	UserId             int     `json:"user_id"`
	Username           string  `json:"username"`
	BeneficiaryId      int64   `json:"beneficiary_id"`
	BeneficiaryType    string  `json:"beneficiary_type"`
	BeneficiaryCode    string  `json:"beneficiary_code"`
	EntryType          string  `json:"entry_type"`
	RuleItemId         int64   `json:"rule_item_id"`
	RatioBps           int     `json:"ratio_bps"`
	AmountMicroMinor   int64   `json:"amount_micro_minor,string"`
	SourceActionKey    string  `json:"source_action_key"`
	OriginalEntryId    *int64  `json:"original_entry_id"`
	SettlementPeriod   *string `json:"settlement_period"`
	UsagePeriod        string  `json:"usage_period"`
	ModelName          string  `json:"model_name"`
	OperationCreatedAt int64   `json:"operation_created_at" gorm:"column:operation_created_at"`
	CreatedAt          int64   `json:"created_at"`
}

type RevenueReportSummary struct {
	EventCount                     int64 `json:"event_count"`
	TotalAmountQuota               int64 `json:"total_amount_quota"`
	TotalConsumptionMicroMinor     int64 `json:"total_consumption_micro_minor,string"`
	TotalCommissionableAmountQuota int64 `json:"total_commissionable_amount_quota"`
	TotalCommissionableMicroMinor  int64 `json:"total_commissionable_micro_minor,string"`
	ShareCount                     int64 `json:"share_count"`
	TotalSharePayableMicroMinor    int64 `json:"total_share_payable_micro_minor,string"`
	ProviderEntryCount             int64 `json:"provider_entry_count"`
	DebtRecoveryMicroMinor         int64 `json:"debt_recovery_micro_minor,string"`
	CompensationCostMicroMinor     int64 `json:"compensation_cost_micro_minor,string"`
	TotalProviderEntryMicroMinor   int64 `json:"total_provider_entry_micro_minor,string"`
}

type RevenueReportResult struct {
	Scope    RevenueReportScope   `json:"scope"`
	Filters  RevenueReportFilter  `json:"filters"`
	Summary  RevenueReportSummary `json:"summary"`
	Items    any                  `json:"items"`
	Total    int64                `json:"total"`
	Page     int                  `json:"page"`
	PageSize int                  `json:"page_size"`
}

func normalizeRevenueReportScope(scope RevenueReportScope) (RevenueReportScope, error) {
	if scope.IsRoot {
		return scope, nil
	}
	if scope.TenantID <= 0 {
		return scope, ErrRevenueReportInvalid
	}
	switch scope.TenantType {
	case TenantTypePlatform, TenantTypeDistributor, TenantTypeComputeCenter:
		return scope, nil
	default:
		return scope, ErrRevenueReportInvalid
	}
}

func revenueReportUsagePeriod(createdAt int64) string {
	if createdAt <= 0 {
		return ""
	}
	location := time.FixedZone("Asia/Shanghai", int(revenueReportShanghaiOffsetSeconds))
	return time.Unix(createdAt, 0).In(location).Format("2006-01-02")
}

func usagePeriodRange(period string) (int64, int64, bool) {
	trimmed := strings.TrimSpace(period)
	if trimmed == "" {
		return 0, 0, true
	}
	location := time.FixedZone("Asia/Shanghai", int(revenueReportShanghaiOffsetSeconds))
	start, err := time.ParseInLocation("2006-01-02", trimmed, location)
	if err != nil {
		return 0, 0, false
	}
	end := start.AddDate(0, 0, 1)
	return start.Unix(), end.Unix(), true
}

// validateRevenueReportTimeRanges rejects inverted or negative time windows.
// StartTimestamp/EndTimestamp filter billing_operations.created_at; CreatedFrom
// and CreatedTo retain their existing ledger-row semantics.
func validateRevenueReportTimeRanges(filter RevenueReportFilter) error {
	if filter.StartTimestamp < 0 || filter.EndTimestamp < 0 {
		return ErrRevenueReportInvalid
	}
	if filter.StartTimestamp > 0 && filter.EndTimestamp > 0 && filter.StartTimestamp > filter.EndTimestamp {
		return ErrRevenueReportInvalid
	}
	if filter.CreatedFrom > 0 && filter.CreatedTo > 0 && filter.CreatedFrom > filter.CreatedTo {
		return ErrRevenueReportInvalid
	}
	return nil
}

func applyRevenueEventScope(q *gorm.DB, scope RevenueReportScope) *gorm.DB {
	if scope.IsRoot {
		return q
	}
	switch scope.TenantType {
	case TenantTypeComputeCenter:
		return q.Where(
			"(re.provider_tenant_id = ? OR EXISTS (SELECT 1 FROM revenue_shares rs_auth JOIN tenant_settlement_beneficiaries sb_auth ON sb_auth.id = rs_auth.beneficiary_id WHERE rs_auth.event_id = re.id AND sb_auth.tenant_id = ?))",
			scope.TenantID, scope.TenantID,
		)
	default:
		return q.Where(
			"(re.customer_tenant_id = ? OR EXISTS (SELECT 1 FROM revenue_shares rs_auth JOIN tenant_settlement_beneficiaries sb_auth ON sb_auth.id = rs_auth.beneficiary_id WHERE rs_auth.event_id = re.id AND sb_auth.tenant_id = ?))",
			scope.TenantID, scope.TenantID,
		)
	}
}

func applyRevenueEventFilters(q *gorm.DB, filter RevenueReportFilter) *gorm.DB {
	if filter.CustomerTenantId > 0 {
		q = q.Where("re.customer_tenant_id = ?", filter.CustomerTenantId)
	}
	if filter.ProviderTenantId > 0 {
		q = q.Where("re.provider_tenant_id = ?", filter.ProviderTenantId)
	}
	if filter.BeneficiaryId > 0 {
		q = q.Where("EXISTS (SELECT 1 FROM revenue_shares rs_filter WHERE rs_filter.event_id = re.id AND rs_filter.beneficiary_id = ?)", filter.BeneficiaryId)
	}
	if filter.UsagePeriod != "" {
		q = q.Where("re.usage_period = ?", filter.UsagePeriod)
	}
	if filter.ModelName != "" {
		q = q.Where("re.model_name = ?", filter.ModelName)
	}
	if filter.EventType != "" {
		q = q.Where("re.event_type = ?", filter.EventType)
	}
	if filter.OperationId != "" {
		q = q.Where("re.operation_id = ?", filter.OperationId)
	}
	if filter.StartTimestamp > 0 {
		q = q.Where("bo.created_at >= ?", filter.StartTimestamp)
	}
	if filter.EndTimestamp > 0 {
		q = q.Where("bo.created_at <= ?", filter.EndTimestamp)
	}
	if filter.CreatedFrom > 0 {
		q = q.Where("re.created_at >= ?", filter.CreatedFrom)
	}
	if filter.CreatedTo > 0 {
		q = q.Where("re.created_at <= ?", filter.CreatedTo)
	}
	return q
}

func revenueEventsReportQuery(scope RevenueReportScope, filter RevenueReportFilter) *gorm.DB {
	q := DB.Table("revenue_events AS re").
		Joins("LEFT JOIN billing_operations AS bo ON bo.operation_id = re.operation_id")
	q = applyRevenueEventScope(q, scope)
	return applyRevenueEventFilters(q, filter)
}

func revenueSharesReportQuery(scope RevenueReportScope, filter RevenueReportFilter) *gorm.DB {
	q := DB.Table("revenue_shares AS rs").
		Joins("JOIN revenue_events AS re ON re.id = rs.event_id").
		Joins("LEFT JOIN billing_operations AS bo ON bo.operation_id = re.operation_id").
		Joins("LEFT JOIN tenant_settlement_beneficiaries AS sb ON sb.id = rs.beneficiary_id")
	if !scope.IsRoot {
		switch scope.TenantType {
		case TenantTypeComputeCenter:
			q = q.Where("(re.provider_tenant_id = ? OR sb.tenant_id = ?)", scope.TenantID, scope.TenantID)
		default:
			q = q.Where("sb.tenant_id = ?", scope.TenantID)
		}
	}
	if filter.CustomerTenantId > 0 {
		q = q.Where("re.customer_tenant_id = ?", filter.CustomerTenantId)
	}
	if filter.ProviderTenantId > 0 {
		q = q.Where("re.provider_tenant_id = ?", filter.ProviderTenantId)
	}
	if filter.BeneficiaryId > 0 {
		q = q.Where("rs.beneficiary_id = ?", filter.BeneficiaryId)
	}
	if filter.UsagePeriod != "" {
		q = q.Where("rs.usage_period = ?", filter.UsagePeriod)
	}
	if filter.ModelName != "" {
		q = q.Where("re.model_name = ?", filter.ModelName)
	}
	if filter.EventType != "" {
		q = q.Where("re.event_type = ?", filter.EventType)
	}
	if filter.OperationId != "" {
		q = q.Where("re.operation_id = ?", filter.OperationId)
	}
	if filter.StartTimestamp > 0 {
		q = q.Where("bo.created_at >= ?", filter.StartTimestamp)
	}
	if filter.EndTimestamp > 0 {
		q = q.Where("bo.created_at <= ?", filter.EndTimestamp)
	}
	if filter.CreatedFrom > 0 {
		q = q.Where("rs.created_at >= ?", filter.CreatedFrom)
	}
	if filter.CreatedTo > 0 {
		q = q.Where("rs.created_at <= ?", filter.CreatedTo)
	}
	return q
}

func revenueProviderEntriesReportQuery(scope RevenueReportScope, filter RevenueReportFilter) (*gorm.DB, error) {
	periodStart, periodEnd, ok := usagePeriodRange(filter.UsagePeriod)
	if !ok {
		return nil, ErrRevenueReportInvalid
	}
	q := DB.Table("provider_entries AS pe").
		Joins("LEFT JOIN tenant_settlement_beneficiaries AS sb ON sb.id = pe.beneficiary_id").
		Joins("LEFT JOIN billing_operations AS bo ON bo.operation_id = pe.operation_id")
	if !scope.IsRoot {
		switch scope.TenantType {
		case TenantTypeComputeCenter:
			q = q.Where("(pe.provider_tenant_id = ? OR sb.tenant_id = ?)", scope.TenantID, scope.TenantID)
		default:
			q = q.Where("sb.tenant_id = ?", scope.TenantID)
		}
	}
	if filter.CustomerTenantId > 0 {
		q = q.Where("pe.customer_tenant_id = ?", filter.CustomerTenantId)
	}
	if filter.ProviderTenantId > 0 {
		q = q.Where("pe.provider_tenant_id = ?", filter.ProviderTenantId)
	}
	if filter.BeneficiaryId > 0 {
		q = q.Where("pe.beneficiary_id = ?", filter.BeneficiaryId)
	}
	if filter.EntryType != "" {
		q = q.Where("pe.entry_type = ?", filter.EntryType)
	}
	if filter.OperationId != "" {
		q = q.Where("pe.operation_id = ?", filter.OperationId)
	}
	if filter.StartTimestamp > 0 {
		q = q.Where("bo.created_at >= ?", filter.StartTimestamp)
	}
	if filter.EndTimestamp > 0 {
		q = q.Where("bo.created_at <= ?", filter.EndTimestamp)
	}
	if filter.ModelName != "" {
		q = q.Where("bo.model_name = ?", filter.ModelName)
	}
	if filter.UsagePeriod != "" {
		q = q.Where("bo.created_at >= ? AND bo.created_at < ?", periodStart, periodEnd)
	}
	if filter.CreatedFrom > 0 {
		q = q.Where("pe.created_at >= ?", filter.CreatedFrom)
	}
	if filter.CreatedTo > 0 {
		q = q.Where("pe.created_at <= ?", filter.CreatedTo)
	}
	return q, nil
}

// QueryRevenueReport returns one paginated transaction view plus aggregates
// for every ledger table within the caller's authorized scope.
func QueryRevenueReport(scope RevenueReportScope, filter RevenueReportFilter) (*RevenueReportResult, error) {
	if DB == nil {
		return nil, ErrRevenueReportUnavailable
	}
	normalized, err := normalizeRevenueReportScope(scope)
	if err != nil {
		return nil, err
	}
	if err := validateRevenueReportTimeRanges(filter); err != nil {
		return nil, err
	}
	filter.View = strings.TrimSpace(filter.View)
	if filter.View == "" {
		filter.View = RevenueReportViewEvents
	}
	switch filter.View {
	case RevenueReportViewEvents, RevenueReportViewShares, RevenueReportViewProviderEntries:
	default:
		return nil, ErrRevenueReportInvalid
	}
	if filter.Page <= 0 {
		filter.Page = 1
	}
	if filter.PageSize <= 0 {
		filter.PageSize = 20
	}
	if filter.PageSize > 200 {
		filter.PageSize = 200
	}
	if strings.TrimSpace(filter.UsagePeriod) != "" {
		if _, _, ok := usagePeriodRange(filter.UsagePeriod); !ok {
			return nil, ErrRevenueReportInvalid
		}
	}
	switch filter.EventType {
	case "", BillingEventTypeFinal, BillingEventTypeAdjustment, BillingEventTypeRefund:
	default:
		return nil, ErrRevenueReportInvalid
	}
	switch filter.EntryType {
	case "", ProviderEntryTypeDebtRecovery, ProviderEntryTypeCompensationCost:
	default:
		return nil, ErrRevenueReportInvalid
	}

	summary, err := summarizeRevenueReport(normalized, filter)
	if err != nil {
		return nil, err
	}
	result := &RevenueReportResult{
		Scope:    normalized,
		Filters:  filter,
		Summary:  *summary,
		Page:     filter.Page,
		PageSize: filter.PageSize,
	}
	offset := (filter.Page - 1) * filter.PageSize
	switch filter.View {
	case RevenueReportViewEvents:
		if err := revenueEventsReportQuery(normalized, filter).Count(&result.Total).Error; err != nil {
			return nil, err
		}
		rows := make([]RevenueEventReportRow, 0)
		if err := revenueEventsReportQuery(normalized, filter).
			Joins("LEFT JOIN users AS u ON u.id = re.user_id").
			Select(
				"re.id, re.operation_id, re.settlement_sequence, re.projection_seq, re.event_type, " +
					"re.customer_tenant_id, re.provider_tenant_id, re.user_id, re.token_id, re.channel_id, " +
					"re.model_name, re.usage_period, re.pre_consumed_quota, re.final_quota, re.amount, " +
					"re.consumption_micro_minor, re.commissionable_amount, re.commissionable_micro_minor, " +
					"re.currency, re.funding_source_detail, re.price_rule_snapshot, re.original_event_id, " +
					"re.adjustment_reason, re.created_at, COALESCE(u.username, '') AS username, " +
					"COALESCE(bo.created_at, 0) AS operation_created_at",
			).Order("re.projection_seq DESC, re.id DESC").Limit(filter.PageSize).Offset(offset).Scan(&rows).Error; err != nil {
			return nil, err
		}
		result.Items = rows
	case RevenueReportViewShares:
		if err := revenueSharesReportQuery(normalized, filter).Count(&result.Total).Error; err != nil {
			return nil, err
		}
		rows := make([]RevenueShareReportRow, 0)
		if err := revenueSharesReportQuery(normalized, filter).
			Joins("LEFT JOIN users AS u ON u.id = COALESCE(bo.user_id, re.user_id)").
			Select(
				"rs.id, rs.event_id, re.operation_id, re.settlement_sequence, rs.projection_seq, re.event_type, " +
					"re.customer_tenant_id, re.provider_tenant_id, COALESCE(bo.user_id, re.user_id) AS user_id, " +
					"COALESCE(u.username, '') AS username, re.model_name, rs.beneficiary_id, " +
					"COALESCE(sb.type, '') AS beneficiary_type, COALESCE(sb.code, '') AS beneficiary_code, " +
					"sb.tenant_id AS beneficiary_tenant_id, rs.rule_item_id, rs.ratio_bps, rs.payable_micro_minor, " +
					"rs.usage_period, rs.settlement_period, rs.original_share_id, rs.rule_snapshot, rs.created_at, " +
					"COALESCE(bo.created_at, 0) AS operation_created_at",
			).Order("rs.projection_seq DESC, rs.id DESC").Limit(filter.PageSize).Offset(offset).Scan(&rows).Error; err != nil {
			return nil, err
		}
		result.Items = rows
	case RevenueReportViewProviderEntries:
		q, err := revenueProviderEntriesReportQuery(normalized, filter)
		if err != nil {
			return nil, err
		}
		if err := q.Count(&result.Total).Error; err != nil {
			return nil, err
		}
		entryQuery, err := revenueProviderEntriesReportQuery(normalized, filter)
		if err != nil {
			return nil, err
		}
		rows := make([]RevenueProviderEntryReportRow, 0)
		if err := entryQuery.
			Joins("LEFT JOIN users AS u ON u.id = bo.user_id").
			Select(
				"pe.id, pe.operation_id, pe.settlement_sequence, pe.projection_seq, pe.customer_tenant_id, " +
					"pe.provider_tenant_id, COALESCE(bo.user_id, 0) AS user_id, COALESCE(u.username, '') AS username, " +
					"pe.beneficiary_id, COALESCE(sb.type, '') AS beneficiary_type, " +
					"COALESCE(sb.code, '') AS beneficiary_code, pe.entry_type, pe.rule_item_id, pe.ratio_bps, " +
					"pe.amount_micro_minor, pe.source_action_key, pe.original_entry_id, pe.settlement_period, " +
					"COALESCE(bo.model_name, '') AS model_name, COALESCE(bo.created_at, 0) AS operation_created_at, pe.created_at",
			).Order("pe.projection_seq DESC, pe.id DESC").Limit(filter.PageSize).Offset(offset).Scan(&rows).Error; err != nil {
			return nil, err
		}
		for i := range rows {
			rows[i].UsagePeriod = revenueReportUsagePeriod(rows[i].OperationCreatedAt)
		}
		result.Items = rows
	}
	return result, nil
}

func summarizeRevenueReport(scope RevenueReportScope, filter RevenueReportFilter) (*RevenueReportSummary, error) {
	var summary RevenueReportSummary
	var eventSummary struct {
		EventCount                     int64
		TotalAmountQuota               int64
		TotalConsumptionMicroMinor     int64
		TotalCommissionableAmountQuota int64
		TotalCommissionableMicroMinor  int64
	}
	if err := revenueEventsReportQuery(scope, filter).Select(
		"COUNT(*) AS event_count, " +
			"COALESCE(SUM(re.amount), 0) AS total_amount_quota, " +
			"COALESCE(SUM(re.consumption_micro_minor), 0) AS total_consumption_micro_minor, " +
			"COALESCE(SUM(re.commissionable_amount), 0) AS total_commissionable_amount_quota, " +
			"COALESCE(SUM(re.commissionable_micro_minor), 0) AS total_commissionable_micro_minor",
	).Scan(&eventSummary).Error; err != nil {
		return nil, err
	}
	summary.EventCount = eventSummary.EventCount
	summary.TotalAmountQuota = eventSummary.TotalAmountQuota
	summary.TotalConsumptionMicroMinor = eventSummary.TotalConsumptionMicroMinor
	summary.TotalCommissionableAmountQuota = eventSummary.TotalCommissionableAmountQuota
	summary.TotalCommissionableMicroMinor = eventSummary.TotalCommissionableMicroMinor

	var shareSummary struct {
		ShareCount                  int64
		TotalSharePayableMicroMinor int64
	}
	if err := revenueSharesReportQuery(scope, filter).Select(
		"COUNT(*) AS share_count, COALESCE(SUM(rs.payable_micro_minor), 0) AS total_share_payable_micro_minor",
	).Scan(&shareSummary).Error; err != nil {
		return nil, err
	}
	summary.ShareCount = shareSummary.ShareCount
	summary.TotalSharePayableMicroMinor = shareSummary.TotalSharePayableMicroMinor

	entryQuery, err := revenueProviderEntriesReportQuery(scope, filter)
	if err != nil {
		return nil, err
	}
	var entrySummary struct {
		ProviderEntryCount           int64
		DebtRecoveryMicroMinor       int64
		CompensationCostMicroMinor   int64
		TotalProviderEntryMicroMinor int64
	}
	if err := entryQuery.Select(
		"COUNT(*) AS provider_entry_count, " +
			"COALESCE(SUM(CASE WHEN pe.entry_type = 'debt_recovery' THEN pe.amount_micro_minor ELSE 0 END), 0) AS debt_recovery_micro_minor, " +
			"COALESCE(SUM(CASE WHEN pe.entry_type = 'compensation_cost' THEN pe.amount_micro_minor ELSE 0 END), 0) AS compensation_cost_micro_minor, " +
			"COALESCE(SUM(pe.amount_micro_minor), 0) AS total_provider_entry_micro_minor",
	).Scan(&entrySummary).Error; err != nil {
		return nil, err
	}
	summary.ProviderEntryCount = entrySummary.ProviderEntryCount
	summary.DebtRecoveryMicroMinor = entrySummary.DebtRecoveryMicroMinor
	summary.CompensationCostMicroMinor = entrySummary.CompensationCostMicroMinor
	summary.TotalProviderEntryMicroMinor = entrySummary.TotalProviderEntryMicroMinor
	return &summary, nil
}

// ListRevenueReportExportRows returns every authorized and filtered row for
// the requested export view. A generous bound prevents unbounded memory use.
func ListRevenueReportExportRows(scope RevenueReportScope, filter RevenueReportFilter, view string) (
	[]RevenueEventReportRow, []RevenueShareReportRow, []RevenueProviderEntryReportRow, error,
) {
	if DB == nil {
		return nil, nil, nil, ErrRevenueReportUnavailable
	}
	normalized, err := normalizeRevenueReportScope(scope)
	if err != nil {
		return nil, nil, nil, err
	}
	if err := validateRevenueReportTimeRanges(filter); err != nil {
		return nil, nil, nil, err
	}
	if strings.TrimSpace(filter.UsagePeriod) != "" {
		if _, _, ok := usagePeriodRange(filter.UsagePeriod); !ok {
			return nil, nil, nil, ErrRevenueReportInvalid
		}
	}
	switch filter.EventType {
	case "", BillingEventTypeFinal, BillingEventTypeAdjustment, BillingEventTypeRefund:
	default:
		return nil, nil, nil, ErrRevenueReportInvalid
	}
	switch filter.EntryType {
	case "", ProviderEntryTypeDebtRecovery, ProviderEntryTypeCompensationCost:
	default:
		return nil, nil, nil, ErrRevenueReportInvalid
	}
	view = strings.TrimSpace(view)
	if view == "" {
		view = "all"
	}
	switch view {
	case "all", RevenueReportViewEvents, RevenueReportViewShares, RevenueReportViewProviderEntries:
	default:
		return nil, nil, nil, ErrRevenueReportInvalid
	}
	const exportLimit = 100000
	var events []RevenueEventReportRow
	var shares []RevenueShareReportRow
	var entries []RevenueProviderEntryReportRow
	if view == "all" || view == RevenueReportViewEvents {
		events = make([]RevenueEventReportRow, 0)
		if err := revenueEventsReportQuery(normalized, filter).
			Joins("LEFT JOIN users AS u ON u.id = re.user_id").
			Select(
				"re.id, re.operation_id, re.settlement_sequence, re.projection_seq, re.event_type, " +
					"re.customer_tenant_id, re.provider_tenant_id, re.user_id, re.token_id, re.channel_id, " +
					"re.model_name, re.usage_period, re.pre_consumed_quota, re.final_quota, re.amount, " +
					"re.consumption_micro_minor, re.commissionable_amount, re.commissionable_micro_minor, " +
					"re.currency, re.funding_source_detail, re.price_rule_snapshot, re.original_event_id, " +
					"re.adjustment_reason, re.created_at, COALESCE(u.username, '') AS username, " +
					"COALESCE(bo.created_at, 0) AS operation_created_at",
			).Order("re.projection_seq ASC, re.id ASC").Limit(exportLimit + 1).Scan(&events).Error; err != nil {
			return nil, nil, nil, err
		}
		if len(events) > exportLimit {
			return nil, nil, nil, ErrRevenueReportOverflow
		}
	}
	if view == "all" || view == RevenueReportViewShares {
		shares = make([]RevenueShareReportRow, 0)
		if err := revenueSharesReportQuery(normalized, filter).
			Joins("LEFT JOIN users AS u ON u.id = COALESCE(bo.user_id, re.user_id)").
			Select(
				"rs.id, rs.event_id, re.operation_id, re.settlement_sequence, rs.projection_seq, re.event_type, " +
					"re.customer_tenant_id, re.provider_tenant_id, COALESCE(bo.user_id, re.user_id) AS user_id, " +
					"COALESCE(u.username, '') AS username, re.model_name, rs.beneficiary_id, " +
					"COALESCE(sb.type, '') AS beneficiary_type, COALESCE(sb.code, '') AS beneficiary_code, " +
					"sb.tenant_id AS beneficiary_tenant_id, rs.rule_item_id, rs.ratio_bps, rs.payable_micro_minor, " +
					"rs.usage_period, rs.settlement_period, rs.original_share_id, rs.rule_snapshot, rs.created_at, " +
					"COALESCE(bo.created_at, 0) AS operation_created_at",
			).Order("rs.projection_seq ASC, rs.id ASC").Limit(exportLimit + 1).Scan(&shares).Error; err != nil {
			return nil, nil, nil, err
		}
		if len(shares) > exportLimit {
			return nil, nil, nil, ErrRevenueReportOverflow
		}
	}
	if view == "all" || view == RevenueReportViewProviderEntries {
		entries = make([]RevenueProviderEntryReportRow, 0)
		q, err := revenueProviderEntriesReportQuery(normalized, filter)
		if err != nil {
			return nil, nil, nil, err
		}
		if err := q.Joins("LEFT JOIN users AS u ON u.id = bo.user_id").Select(
			"pe.id, pe.operation_id, pe.settlement_sequence, pe.projection_seq, pe.customer_tenant_id, " +
				"pe.provider_tenant_id, COALESCE(bo.user_id, 0) AS user_id, COALESCE(u.username, '') AS username, " +
				"pe.beneficiary_id, COALESCE(sb.type, '') AS beneficiary_type, " +
				"COALESCE(sb.code, '') AS beneficiary_code, pe.entry_type, pe.rule_item_id, pe.ratio_bps, " +
				"pe.amount_micro_minor, pe.source_action_key, pe.original_entry_id, pe.settlement_period, " +
				"COALESCE(bo.model_name, '') AS model_name, COALESCE(bo.created_at, 0) AS operation_created_at, pe.created_at",
		).Order("pe.projection_seq ASC, pe.id ASC").Limit(exportLimit + 1).Scan(&entries).Error; err != nil {
			return nil, nil, nil, err
		}
		for i := range entries {
			entries[i].UsagePeriod = revenueReportUsagePeriod(entries[i].OperationCreatedAt)
		}
		if len(entries) > exportLimit {
			return nil, nil, nil, ErrRevenueReportOverflow
		}
	}
	return events, shares, entries, nil
}
