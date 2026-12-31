package service

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type revenueReportFixture struct {
	db            *gorm.DB
	sellerA       *model.Tenant
	sellerB       *model.Tenant
	centerA       *model.Tenant
	centerB       *model.Tenant
	benefCenterA  *model.TenantSettlementBeneficiary
	benefSellerA  *model.TenantSettlementBeneficiary
	benefPlatform *model.TenantSettlementBeneficiary
	benefCenterB  *model.TenantSettlementBeneficiary
	eventA        *model.RevenueEvent
	eventB        *model.RevenueEvent
	eventC        *model.RevenueEvent
	shareA        *model.RevenueShare
	entryA        *model.ProviderEntry
	entryB        *model.ProviderEntry
}

func seedReportBeneficiary(t *testing.T, db *gorm.DB, typ string, tenantID int64, code string) *model.TenantSettlementBeneficiary {
	t.Helper()
	tenant := tenantID
	beneficiary := &model.TenantSettlementBeneficiary{
		Type:     typ,
		Code:     code,
		TenantId: &tenant,
		Status:   model.TenantSettlementBeneficiaryActive,
	}
	require.NoError(t, db.Create(beneficiary).Error)
	return beneficiary
}

func seedRevenueReportFixture(t *testing.T) *revenueReportFixture {
	t.Helper()
	db, platform, _ := setupBillingOperationTestDB(t)
	sellerA := createRevenueTenant(t, db, "report-seller-a", model.TenantTypeDistributor)
	sellerB := createRevenueTenant(t, db, "report-seller-b", model.TenantTypeDistributor)
	centerA := createRevenueTenant(t, db, "report-center-a", model.TenantTypeComputeCenter)
	centerB := createRevenueTenant(t, db, "report-center-b", model.TenantTypeComputeCenter)

	benefCenterA := seedReportBeneficiary(t, db, model.TenantSettlementBeneficiaryComputeCenter, centerA.Id, "report-ben-center-a")
	benefSellerA := seedReportBeneficiary(t, db, model.TenantSettlementBeneficiaryDistributor, sellerA.Id, "report-ben-seller-a")
	benefPlatform := seedReportBeneficiary(t, db, model.TenantSettlementBeneficiaryPlatform, platform.Id, "report-ben-platform")
	benefCenterB := seedReportBeneficiary(t, db, model.TenantSettlementBeneficiaryComputeCenter, centerB.Id, "report-ben-center-b")

	day := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC).Unix()
	eventA := &model.RevenueEvent{
		OperationId:              "report-op-a",
		SettlementSequence:       0,
		ProjectionSeq:            101,
		EventType:                model.BillingEventTypeFinal,
		CustomerTenantId:         sellerA.Id,
		ProviderTenantId:         centerA.Id,
		UserId:                   1,
		TokenId:                  2,
		ChannelId:                3,
		ModelName:                "report-model-a",
		UsagePeriod:              "2026-12-30",
		PreConsumedQuota:         150,
		FinalQuota:               120,
		Amount:                   120,
		ConsumptionMicroMinor:    24000,
		CommissionableAmount:     120,
		CommissionableMicroMinor: 24000,
		Currency:                 model.RevenueCurrencyCNY,
		CreatedAt:                day,
	}
	require.NoError(t, db.Create(eventA).Error)

	eventB := &model.RevenueEvent{
		OperationId:              "report-op-b",
		SettlementSequence:       0,
		ProjectionSeq:            102,
		EventType:                model.BillingEventTypeFinal,
		CustomerTenantId:         sellerB.Id,
		ProviderTenantId:         centerB.Id,
		UserId:                   4,
		ModelName:                "report-model-b",
		UsagePeriod:              "2026-12-29",
		PreConsumedQuota:         80,
		FinalQuota:               80,
		Amount:                   80,
		ConsumptionMicroMinor:    16000,
		CommissionableAmount:     80,
		CommissionableMicroMinor: 16000,
		Currency:                 model.RevenueCurrencyCNY,
		CreatedAt:                day - 86400,
	}
	require.NoError(t, db.Create(eventB).Error)

	originalID := eventA.Id
	eventC := &model.RevenueEvent{
		OperationId:              "report-op-c",
		SettlementSequence:       1,
		ProjectionSeq:            103,
		EventType:                model.BillingEventTypeAdjustment,
		CustomerTenantId:         sellerA.Id,
		ProviderTenantId:         centerA.Id,
		UserId:                   1,
		ModelName:                "report-model-a",
		UsagePeriod:              "2026-12-30",
		FinalQuota:               100,
		Amount:                   -20,
		ConsumptionMicroMinor:    -4000,
		CommissionableAmount:     -20,
		CommissionableMicroMinor: -4000,
		Currency:                 model.RevenueCurrencyCNY,
		OriginalEventId:          &originalID,
		AdjustmentReason:         "late usage correction",
		CreatedAt:                day + 60,
	}
	require.NoError(t, db.Create(eventC).Error)

	shareA := &model.RevenueShare{
		EventId:           eventA.Id,
		BeneficiaryId:     benefCenterA.Id,
		RuleItemId:        11,
		RatioBps:          6000,
		PayableMicroMinor: 14400,
		UsagePeriod:       "2026-12-30",
		ProjectionSeq:     101,
		RuleSnapshot:      "{}",
		CreatedAt:         day,
	}
	require.NoError(t, db.Create(shareA).Error)
	for _, share := range []*model.RevenueShare{
		{EventId: eventA.Id, BeneficiaryId: benefSellerA.Id, RuleItemId: 12, RatioBps: 2000, PayableMicroMinor: 4800, UsagePeriod: "2026-12-30", ProjectionSeq: 101, CreatedAt: day},
		{EventId: eventA.Id, BeneficiaryId: benefPlatform.Id, RuleItemId: 13, RatioBps: 2000, PayableMicroMinor: 4800, UsagePeriod: "2026-12-30", ProjectionSeq: 101, CreatedAt: day},
		{EventId: eventB.Id, BeneficiaryId: benefCenterB.Id, RuleItemId: 21, RatioBps: 10000, PayableMicroMinor: 16000, UsagePeriod: "2026-12-29", ProjectionSeq: 102, CreatedAt: day - 86400},
		{EventId: eventC.Id, BeneficiaryId: benefCenterA.Id, RuleItemId: 31, RatioBps: 6000, PayableMicroMinor: -2400, UsagePeriod: "2026-12-30", ProjectionSeq: 103, OriginalShareId: &shareA.Id, CreatedAt: day + 60},
	} {
		require.NoError(t, db.Create(share).Error)
	}

	require.NoError(t, db.Create(&model.BillingOperation{
		OperationId:      "report-op-a",
		CustomerTenantId: sellerA.Id,
		UserId:           1,
		ModelName:        "report-model-a",
		AdmissionMode:    "prepaid",
		Status:           model.BillingOperationStatusFinalized,
		CreatedAt:        day,
	}).Error)
	entryA := &model.ProviderEntry{
		CustomerTenantId:   sellerA.Id,
		ProviderTenantId:   centerA.Id,
		BeneficiaryId:      benefCenterA.Id,
		ProjectionSeq:      201,
		RuleItemId:         11,
		OperationId:        "report-op-a",
		SettlementSequence: 1,
		EntryType:          model.ProviderEntryTypeDebtRecovery,
		SourceActionKey:    "repay_action:1",
		RatioBps:           10000,
		AmountMicroMinor:   1000,
		CreatedAt:          day + 120,
	}
	require.NoError(t, db.Create(entryA).Error)

	require.NoError(t, db.Create(&model.BillingOperation{
		OperationId:      "report-op-b",
		CustomerTenantId: sellerB.Id,
		UserId:           4,
		ModelName:        "report-model-b",
		AdmissionMode:    "prepaid",
		Status:           model.BillingOperationStatusFinalized,
		CreatedAt:        day - 86400,
	}).Error)
	entryB := &model.ProviderEntry{
		CustomerTenantId:   sellerB.Id,
		ProviderTenantId:   centerB.Id,
		BeneficiaryId:      benefCenterB.Id,
		ProjectionSeq:      202,
		RuleItemId:         21,
		OperationId:        "report-op-b",
		SettlementSequence: 0,
		EntryType:          model.ProviderEntryTypeCompensationCost,
		SourceActionKey:    "comp:0:1:pos",
		RatioBps:           6000,
		AmountMicroMinor:   2000,
		CreatedAt:          day - 86400,
	}
	require.NoError(t, db.Create(entryB).Error)

	return &revenueReportFixture{
		db: db, sellerA: sellerA, sellerB: sellerB, centerA: centerA, centerB: centerB,
		benefCenterA: benefCenterA, benefSellerA: benefSellerA, benefPlatform: benefPlatform, benefCenterB: benefCenterB,
		eventA: eventA, eventB: eventB, eventC: eventC, shareA: shareA, entryA: entryA, entryB: entryB,
	}
}

func reportRowIDs(t *testing.T, items any) []int64 {
	t.Helper()
	raw, err := json.Marshal(items)
	require.NoError(t, err)
	var rows []struct {
		Id int64 `json:"id"`
	}
	require.NoError(t, json.Unmarshal(raw, &rows))
	ids := make([]int64, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.Id)
	}
	return ids
}

func TestRevenueReportRootScopeAndFilters(t *testing.T) {
	fx := seedRevenueReportFixture(t)
	root := RootRevenueReportScope()

	result, err := model.QueryRevenueReport(root, model.RevenueReportFilter{})
	require.NoError(t, err)
	assert.Equal(t, int64(3), result.Total)
	ids := reportRowIDs(t, result.Items)
	assert.Contains(t, ids, fx.eventA.Id)
	assert.Contains(t, ids, fx.eventB.Id)
	assert.Contains(t, ids, fx.eventC.Id)

	// Newest projection first.
	assert.Equal(t, fx.eventC.Id, ids[0])

	// Summary aggregates span every ledger table in scope, not just the page.
	assert.Equal(t, int64(3), result.Summary.EventCount)
	assert.Equal(t, int64(180), result.Summary.TotalAmountQuota)
	assert.Equal(t, int64(36000), result.Summary.TotalConsumptionMicroMinor)
	assert.Equal(t, int64(5), result.Summary.ShareCount)
	assert.Equal(t, int64(37600), result.Summary.TotalSharePayableMicroMinor)
	assert.Equal(t, int64(2), result.Summary.ProviderEntryCount)
	assert.Equal(t, int64(1000), result.Summary.DebtRecoveryMicroMinor)
	assert.Equal(t, int64(2000), result.Summary.CompensationCostMicroMinor)

	filtered, err := model.QueryRevenueReport(root, model.RevenueReportFilter{
		CustomerTenantId: fx.sellerA.Id,
		ModelName:        "report-model-a",
		UsagePeriod:      "2026-12-30",
	})
	require.NoError(t, err)
	assert.Equal(t, int64(2), filtered.Total)
	assert.ElementsMatch(t, []int64{fx.eventA.Id, fx.eventC.Id}, reportRowIDs(t, filtered.Items))

	onlyAdjustment, err := model.QueryRevenueReport(root, model.RevenueReportFilter{EventType: model.BillingEventTypeAdjustment})
	require.NoError(t, err)
	assert.Equal(t, int64(1), onlyAdjustment.Total)
	assert.Equal(t, []int64{fx.eventC.Id}, reportRowIDs(t, onlyAdjustment.Items))

	// Pagination: total stays global while items are one page; out-of-range page is empty.
	paged, err := model.QueryRevenueReport(root, model.RevenueReportFilter{Page: 2, PageSize: 2})
	require.NoError(t, err)
	assert.Equal(t, int64(3), paged.Total)
	assert.Len(t, reportRowIDs(t, paged.Items), 1)
	empty, err := model.QueryRevenueReport(root, model.RevenueReportFilter{Page: 9, PageSize: 2})
	require.NoError(t, err)
	assert.Equal(t, int64(3), empty.Total)
	assert.Empty(t, reportRowIDs(t, empty.Items))
	rawItems, err := json.Marshal(empty.Items)
	require.NoError(t, err)
	assert.Equal(t, "[]", string(rawItems))

	// Provider entries view: settlement_period is NULL and usage_period is derived from operation created_at.
	entries, err := model.QueryRevenueReport(root, model.RevenueReportFilter{View: model.RevenueReportViewProviderEntries})
	require.NoError(t, err)
	assert.Equal(t, int64(2), entries.Total)
	raw, err := json.Marshal(entries.Items)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"usage_period":"2026-12-30"`)
	assert.Contains(t, string(raw), `"usage_period":"2026-12-29"`)
	assert.Contains(t, string(raw), `"settlement_period":null`)

	// Shares view: pending stage 08 shares never carry settlement_period.
	shares, err := model.QueryRevenueReport(root, model.RevenueReportFilter{View: model.RevenueReportViewShares})
	require.NoError(t, err)
	assert.Equal(t, int64(5), shares.Total)
	shareRaw, err := json.Marshal(shares.Items)
	require.NoError(t, err)
	assert.Contains(t, string(shareRaw), `"settlement_period":null`)

	// The retired USD field and settlement period cannot be used as filters.
	_, err = model.QueryRevenueReport(root, model.RevenueReportFilter{UsagePeriod: "2026-12-32"})
	require.ErrorIs(t, err, model.ErrRevenueReportInvalid)
	_, err = model.QueryRevenueReport(root, model.RevenueReportFilter{View: "settlement"})
	require.ErrorIs(t, err, model.ErrRevenueReportInvalid)
	_, err = model.QueryRevenueReport(root, model.RevenueReportFilter{EventType: "refunded"})
	require.ErrorIs(t, err, model.ErrRevenueReportInvalid)
	_, err = model.QueryRevenueReport(root, model.RevenueReportFilter{EntryType: "payout"})
	require.ErrorIs(t, err, model.ErrRevenueReportInvalid)
}

func TestRevenueReportTenantAuthorizationScopes(t *testing.T) {
	fx := seedRevenueReportFixture(t)

	sellerAScope := model.RevenueReportScope{TenantID: fx.sellerA.Id, TenantType: model.TenantTypeDistributor}
	events, err := model.QueryRevenueReport(sellerAScope, model.RevenueReportFilter{})
	require.NoError(t, err)
	assert.Equal(t, int64(2), events.Total)
	assert.ElementsMatch(t, []int64{fx.eventA.Id, fx.eventC.Id}, reportRowIDs(t, events.Items))

	shares, err := model.QueryRevenueReport(sellerAScope, model.RevenueReportFilter{View: model.RevenueReportViewShares})
	require.NoError(t, err)
	assert.Equal(t, int64(1), shares.Total)
	assert.Equal(t, int64(1), shares.Summary.ShareCount)
	assert.EqualValues(t, 4800, shares.Summary.TotalSharePayableMicroMinor)
	var shareRows []model.RevenueShareReportRow
	rawShares, err := json.Marshal(shares.Items)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(rawShares, &shareRows))
	require.Len(t, shareRows, 1)
	assert.Equal(t, fx.eventA.Id, shareRows[0].EventId)
	assert.Equal(t, fx.benefSellerA.Id, shareRows[0].BeneficiaryId)
	assert.Equal(t, 2000, shareRows[0].RatioBps)
	assert.EqualValues(t, 4800, shareRows[0].PayableMicroMinor)

	// A distributor may not see the provider's internal recovery/compensation ledger.
	entries, err := model.QueryRevenueReport(sellerAScope, model.RevenueReportFilter{View: model.RevenueReportViewProviderEntries})
	require.NoError(t, err)
	assert.Equal(t, int64(0), entries.Total)
	assert.Equal(t, int64(0), entries.Summary.ProviderEntryCount)

	// Cross-tenant filters only narrow the authorized scope, never widen it.
	crossFiltered, err := model.QueryRevenueReport(sellerAScope, model.RevenueReportFilter{CustomerTenantId: fx.sellerB.Id})
	require.NoError(t, err)
	assert.Equal(t, int64(0), crossFiltered.Total)

	centerAScope := model.RevenueReportScope{TenantID: fx.centerA.Id, TenantType: model.TenantTypeComputeCenter}
	centerEvents, err := model.QueryRevenueReport(centerAScope, model.RevenueReportFilter{})
	require.NoError(t, err)
	assert.Equal(t, int64(2), centerEvents.Total)
	for _, id := range reportRowIDs(t, centerEvents.Items) {
		assert.NotEqual(t, fx.eventB.Id, id)
	}

	centerShares, err := model.QueryRevenueReport(centerAScope, model.RevenueReportFilter{View: model.RevenueReportViewShares})
	require.NoError(t, err)
	rawCenterShares, err := json.Marshal(centerShares.Items)
	require.NoError(t, err)
	var centerShareRows []model.RevenueShareReportRow
	require.NoError(t, json.Unmarshal(rawCenterShares, &centerShareRows))
	for _, row := range centerShareRows {
		assert.NotEqual(t, fx.eventB.Id, row.EventId)
	}
	assert.GreaterOrEqual(t, len(centerShareRows), 3)

	centerEntries, err := model.QueryRevenueReport(centerAScope, model.RevenueReportFilter{View: model.RevenueReportViewProviderEntries})
	require.NoError(t, err)
	assert.Equal(t, int64(1), centerEntries.Total)
	rawCenterEntries, err := json.Marshal(centerEntries.Items)
	require.NoError(t, err)
	assert.Contains(t, string(rawCenterEntries), fmt.Sprintf(`"id":%d`, fx.entryA.Id))
	assert.NotContains(t, string(rawCenterEntries), fmt.Sprintf(`"id":%d`, fx.entryB.Id))

	centerBScope := model.RevenueReportScope{TenantID: fx.centerB.Id, TenantType: model.TenantTypeComputeCenter}
	centerBEvents, err := model.QueryRevenueReport(centerBScope, model.RevenueReportFilter{})
	require.NoError(t, err)
	assert.Equal(t, int64(1), centerBEvents.Total)
	assert.Equal(t, []int64{fx.eventB.Id}, reportRowIDs(t, centerBEvents.Items))
	centerBEntries, err := model.QueryRevenueReport(centerBScope, model.RevenueReportFilter{View: model.RevenueReportViewProviderEntries})
	require.NoError(t, err)
	assert.Equal(t, int64(1), centerBEntries.Total)
	rawCenterBEntries, err := json.Marshal(centerBEntries.Items)
	require.NoError(t, err)
	assert.Contains(t, string(rawCenterBEntries), fmt.Sprintf(`"id":%d`, fx.entryB.Id))

	// Invalid/non-tenant scope is rejected.
	_, err = model.QueryRevenueReport(model.RevenueReportScope{TenantID: 0, TenantType: model.TenantTypeDistributor}, model.RevenueReportFilter{})
	require.ErrorIs(t, err, model.ErrRevenueReportInvalid)
	_, err = model.QueryRevenueReport(model.RevenueReportScope{TenantID: fx.sellerA.Id, TenantType: "unknown"}, model.RevenueReportFilter{})
	require.ErrorIs(t, err, model.ErrRevenueReportInvalid)
}

func TestRevenueReportUsagePeriodShanghaiBoundary(t *testing.T) {
	db, _, _ := setupBillingOperationTestDB(t)
	seller := createRevenueTenant(t, db, "report-tz-seller", model.TenantTypeDistributor)
	center := createRevenueTenant(t, db, "report-tz-center", model.TenantTypeComputeCenter)
	beneficiary := seedReportBeneficiary(t, db, model.TenantSettlementBeneficiaryComputeCenter, center.Id, "report-tz-ben")

	// 2026-12-30 23:30 UTC is 2026-12-31 07:30 in Asia/Shanghai.
	lateUTC := time.Date(2026, 12, 30, 23, 30, 0, 0, time.UTC).Unix()
	sameDayUTC := time.Date(2026, 12, 30, 15, 30, 0, 0, time.UTC).Unix()
	require.Equal(t, "2026-12-31", time.Unix(lateUTC, 0).In(time.FixedZone("Asia/Shanghai", 8*3600)).Format("2006-01-02"))
	require.Equal(t, "2026-12-30", time.Unix(sameDayUTC, 0).In(time.FixedZone("Asia/Shanghai", 8*3600)).Format("2006-01-02"))

	for i, createdAt := range []int64{lateUTC, sameDayUTC} {
		operationID := fmt.Sprintf("report-tz-op-%d", i)
		require.NoError(t, db.Create(&model.BillingOperation{
			OperationId:      operationID,
			CustomerTenantId: seller.Id,
			UserId:           1,
			ModelName:        "report-tz-model",
			AdmissionMode:    "prepaid",
			Status:           model.BillingOperationStatusFinalized,
			CreatedAt:        createdAt,
		}).Error)
		require.NoError(t, db.Create(&model.ProviderEntry{
			CustomerTenantId:   seller.Id,
			ProviderTenantId:   center.Id,
			BeneficiaryId:      beneficiary.Id,
			ProjectionSeq:      int64(300 + i),
			RuleItemId:         1,
			OperationId:        operationID,
			SettlementSequence: 0,
			EntryType:          model.ProviderEntryTypeCompensationCost,
			SourceActionKey:    fmt.Sprintf("comp:%d:0:pos", i),
			RatioBps:           6000,
			AmountMicroMinor:   2000,
			CreatedAt:          createdAt,
		}).Error)
	}

	scope := RootRevenueReportScope()
	nextDay, err := model.QueryRevenueReport(scope, model.RevenueReportFilter{
		View:        model.RevenueReportViewProviderEntries,
		UsagePeriod: "2026-12-31",
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), nextDay.Total)
	rawNext, err := json.Marshal(nextDay.Items)
	require.NoError(t, err)
	assert.Contains(t, string(rawNext), `"usage_period":"2026-12-31"`)
	assert.Contains(t, string(rawNext), `"operation_id":"report-tz-op-0"`)
	assert.NotContains(t, string(rawNext), `"operation_id":"report-tz-op-1"`)

	previousDay, err := model.QueryRevenueReport(scope, model.RevenueReportFilter{
		View:        model.RevenueReportViewProviderEntries,
		UsagePeriod: "2026-12-30",
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), previousDay.Total)
	rawPrev, err := json.Marshal(previousDay.Items)
	require.NoError(t, err)
	assert.Contains(t, string(rawPrev), `"operation_id":"report-tz-op-1"`)
}

func TestRevenueReportCSVExportPrecisionAndSafety(t *testing.T) {
	fx := seedRevenueReportFixture(t)

	// Large signed values exactly at/above Number.MAX_SAFE_INTEGER must survive
	// JSON and CSV without float conversion or scientific notation.
	bigEvent := &model.RevenueEvent{
		OperationId:              "report-op-big",
		SettlementSequence:       0,
		ProjectionSeq:            104,
		EventType:                model.BillingEventTypeFinal,
		CustomerTenantId:         fx.sellerA.Id,
		ProviderTenantId:         fx.centerA.Id,
		UserId:                   1,
		ModelName:                "+model-formula",
		UsagePeriod:              "2026-12-31",
		FinalQuota:               1,
		Amount:                   1,
		ConsumptionMicroMinor:    9007199254740993,
		CommissionableAmount:     1,
		CommissionableMicroMinor: 9007199254740993,
		Currency:                 model.RevenueCurrencyCNY,
		AdjustmentReason:         "=SUM(A1:A2)",
		CreatedAt:                time.Date(2026, 12, 31, 1, 0, 0, 0, time.UTC).Unix(),
	}
	require.NoError(t, fx.db.Create(bigEvent).Error)
	bigShare := &model.RevenueShare{
		EventId:           bigEvent.Id,
		BeneficiaryId:     fx.benefCenterA.Id,
		RuleItemId:        11,
		RatioBps:          6000,
		PayableMicroMinor: -9007199254740993,
		UsagePeriod:       "2026-12-31",
		ProjectionSeq:     104,
		CreatedAt:         time.Date(2026, 12, 31, 1, 0, 0, 0, time.UTC).Unix(),
	}
	require.NoError(t, fx.db.Create(bigShare).Error)
	zeroShare := &model.RevenueShare{
		EventId:           bigEvent.Id,
		BeneficiaryId:     fx.benefPlatform.Id,
		RuleItemId:        12,
		RatioBps:          4000,
		PayableMicroMinor: 0,
		UsagePeriod:       "2026-12-31",
		ProjectionSeq:     104,
		CreatedAt:         time.Date(2026, 12, 31, 1, 0, 0, 0, time.UTC).Unix(),
	}
	require.NoError(t, fx.db.Create(zeroShare).Error)

	root := RootRevenueReportScope()
	page, err := model.QueryRevenueReport(root, model.RevenueReportFilter{
		ModelName:   "+model-formula",
		UsagePeriod: "2026-12-31",
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), page.Total)
	jsonBytes, err := json.Marshal(page)
	require.NoError(t, err)
	assert.Contains(t, string(jsonBytes), `"consumption_micro_minor":"9007199254740993"`)
	assert.Contains(t, string(jsonBytes), `"commissionable_micro_minor":"9007199254740993"`)

	sharesPage, err := model.QueryRevenueReport(root, model.RevenueReportFilter{
		View:        model.RevenueReportViewShares,
		ModelName:   "+model-formula",
		UsagePeriod: "2026-12-31",
	})
	require.NoError(t, err)
	sharesJSON, err := json.Marshal(sharesPage)
	require.NoError(t, err)
	assert.Contains(t, string(sharesJSON), `"payable_micro_minor":"-9007199254740993"`)
	assert.Contains(t, string(sharesJSON), `"payable_micro_minor":"0"`)

	// Export for the distributor scope never leaks the other seller's rows.
	sellerScope := model.RevenueReportScope{TenantID: fx.sellerA.Id, TenantType: model.TenantTypeDistributor}
	csvBytes, err := ExportRevenueReportCSV(sellerScope, model.RevenueReportFilter{}, "all")
	require.NoError(t, err)
	rows := parseCSV(t, csvBytes)
	require.NotEmpty(t, rows)
	for _, row := range rows[1:] {
		assert.NotEqual(t, "report-op-b", row[3])
		if row[0] == "event" {
			assert.NotEqual(t, fmt.Sprintf("%d", fx.eventB.Id), row[1])
		}
		if row[0] == "share" {
			assert.Equal(t, "report-ben-seller-a", row[12])
			assert.Equal(t, "4800", row[26])
		}
	}

	// Distributor share export contains only the distributor's own share rows.
	sellerShareCSV, err := ExportRevenueReportCSV(sellerScope, model.RevenueReportFilter{}, model.RevenueReportViewShares)
	require.NoError(t, err)
	sellerShareRows := parseCSV(t, sellerShareCSV)
	require.Len(t, sellerShareRows, 2)
	assert.Equal(t, "report-ben-seller-a", sellerShareRows[1][12])
	assert.Equal(t, "4800", sellerShareRows[1][26])
	assert.Equal(t, "2000", sellerShareRows[1][28])

	// Root export with the big event included: exact integers and formula-safe text.
	bigCSV, err := ExportRevenueReportCSV(root, model.RevenueReportFilter{UsagePeriod: "2026-12-31"}, "all")
	require.NoError(t, err)
	bigRows := parseCSV(t, bigCSV)
	var foundEvent, foundNegativeShare, foundZeroShare bool
	for _, row := range bigRows[1:] {
		switch row[0] {
		case "event":
			foundEvent = true
			assert.Equal(t, "9007199254740993", row[23])
			assert.Equal(t, "9007199254740993", row[25])
			assert.Equal(t, "'+model-formula", row[17])
			assert.Equal(t, "'=SUM(A1:A2)", row[32])
		case "share":
			if row[26] == "-9007199254740993" {
				foundNegativeShare = true
				assert.Equal(t, "", row[19]) // settlement_period reserved and empty
			}
			if row[26] == "0" {
				foundZeroShare = true
			}
		}
	}
	assert.True(t, foundEvent, "big event row must be exported")
	assert.True(t, foundNegativeShare, "negative big share must be exported")
	assert.True(t, foundZeroShare, "zero share must be exported")

	// Export narrowed by view only emits that record type.
	sharesOnly, err := ExportRevenueReportCSV(root, model.RevenueReportFilter{UsagePeriod: "2026-12-31"}, model.RevenueReportViewShares)
	require.NoError(t, err)
	shareRows := parseCSV(t, sharesOnly)
	for _, row := range shareRows[1:] {
		assert.Equal(t, "share", row[0])
	}

	// Export format rejects unknown views and bad filters.
	_, err = ExportRevenueReportCSV(root, model.RevenueReportFilter{}, "unknown")
	require.ErrorIs(t, err, model.ErrRevenueReportInvalid)
	_, err = ExportRevenueReportCSV(root, model.RevenueReportFilter{UsagePeriod: "2026/12/31"}, "all")
	require.ErrorIs(t, err, model.ErrRevenueReportInvalid)

	filename := RevenueReportExportFilename(time.Date(2026, 12, 30, 19, 5, 6, 0, time.UTC), "revenue-report")
	assert.Equal(t, "revenue-report-20261230-190506.csv", filename)
}

func TestRevenueReportJsonPrecisionAndNoSensitiveFields(t *testing.T) {
	seedRevenueReportFixture(t)
	root := RootRevenueReportScope()
	result, err := model.QueryRevenueReport(root, model.RevenueReportFilter{})
	require.NoError(t, err)
	raw, err := json.Marshal(result)
	require.NoError(t, err)
	body := string(raw)
	assert.Contains(t, body, `"total_consumption_micro_minor":"36000"`)
	assert.Contains(t, body, `"total_share_payable_micro_minor":"37600"`)
	for _, forbidden := range []string{"email", "ip_address", "token_key", "api_key", "password"} {
		assert.NotContains(t, strings.ToLower(body), forbidden)
	}
}

func parseCSV(t *testing.T, data []byte) [][]string {
	t.Helper()
	reader := csv.NewReader(bytes.NewReader(data))
	rows, err := reader.ReadAll()
	require.NoError(t, err)
	return rows
}

func TestRevenueReportOperationTimeAndUserColumns(t *testing.T) {
	fx := seedRevenueReportFixture(t)
	day := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC).Unix()

	userA := &model.User{Id: 101, TenantId: fx.sellerA.Id, Username: "report_user_a", Password: "hashed-password-1234", AffCode: "report-aff-a", Role: 1, Status: 1}
	userB := &model.User{Id: 102, TenantId: fx.sellerB.Id, Username: "report_user_b", Password: "hashed-password-1234", AffCode: "report-aff-b", Role: 1, Status: 1}
	require.NoError(t, fx.db.Create(userA).Error)
	require.NoError(t, fx.db.Create(userB).Error)
	require.NoError(t, fx.db.Create(&model.BillingOperation{
		OperationId:      "report-op-c",
		CustomerTenantId: fx.sellerA.Id,
		UserId:           userA.Id,
		ModelName:        "report-model-a",
		AdmissionMode:    "prepaid",
		Status:           model.BillingOperationStatusFinalized,
		CreatedAt:        day,
	}).Error)
	require.NoError(t, fx.db.Model(&model.BillingOperation{}).Where("operation_id = ?", "report-op-a").Update("user_id", userA.Id).Error)
	require.NoError(t, fx.db.Model(&model.BillingOperation{}).Where("operation_id = ?", "report-op-b").Update("user_id", userB.Id).Error)
	require.NoError(t, fx.db.Model(&model.RevenueEvent{}).Where("operation_id IN ?", []string{"report-op-a", "report-op-c"}).Update("user_id", userA.Id).Error)
	require.NoError(t, fx.db.Model(&model.RevenueEvent{}).Where("operation_id = ?", "report-op-b").Update("user_id", userB.Id).Error)

	root := RootRevenueReportScope()

	// Second-level boundary: >= start and <= end, filtered on billing_operations.created_at
	// rather than revenue_events.created_at (eventC was projected 60s after the operation).
	window, err := model.QueryRevenueReport(root, model.RevenueReportFilter{StartTimestamp: day, EndTimestamp: day})
	require.NoError(t, err)
	assert.Equal(t, int64(2), window.Total)
	assert.Equal(t, int64(2), window.Summary.EventCount)
	assert.Equal(t, int64(4), window.Summary.ShareCount)
	assert.Equal(t, int64(1), window.Summary.ProviderEntryCount)
	windowRaw, err := json.Marshal(window.Items)
	require.NoError(t, err)
	assert.Contains(t, string(windowRaw), `"operation_id":"report-op-a"`)
	assert.NotContains(t, string(windowRaw), `"operation_id":"report-op-b"`)
	assert.Contains(t, string(windowRaw), `"username":"report_user_a"`)
	assert.Contains(t, string(windowRaw), fmt.Sprintf(`"operation_created_at":%d`, day))

	// Excluding the exact second removes every row in the window.
	afterWindow, err := model.QueryRevenueReport(root, model.RevenueReportFilter{StartTimestamp: day + 1, EndTimestamp: day + 1})
	require.NoError(t, err)
	assert.Equal(t, int64(0), afterWindow.Total)
	assert.Equal(t, int64(0), afterWindow.Summary.ShareCount)
	assert.Equal(t, int64(0), afterWindow.Summary.ProviderEntryCount)
	// End is inclusive at the exact second.
	exactEnd, err := model.QueryRevenueReport(root, model.RevenueReportFilter{EndTimestamp: day})
	require.NoError(t, err)
	assert.Equal(t, int64(3), exactEnd.Total)
	exactStart, err := model.QueryRevenueReport(root, model.RevenueReportFilter{StartTimestamp: day})
	require.NoError(t, err)
	assert.Equal(t, int64(2), exactStart.Total)

	shares, err := model.QueryRevenueReport(root, model.RevenueReportFilter{
		View: model.RevenueReportViewShares, StartTimestamp: day, EndTimestamp: day,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(4), shares.Total)
	sharesRaw, err := json.Marshal(shares.Items)
	require.NoError(t, err)
	assert.Contains(t, string(sharesRaw), `"username":"report_user_a"`)
	assert.Contains(t, string(sharesRaw), `"user_id":101`)
	assert.Contains(t, string(sharesRaw), fmt.Sprintf(`"operation_created_at":%d`, day))

	entries, err := model.QueryRevenueReport(root, model.RevenueReportFilter{
		View: model.RevenueReportViewProviderEntries, StartTimestamp: day, EndTimestamp: day,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), entries.Total)
	entriesRaw, err := json.Marshal(entries.Items)
	require.NoError(t, err)
	assert.Contains(t, string(entriesRaw), `"username":"report_user_a"`)
	assert.Contains(t, string(entriesRaw), `"user_id":101`)
	assert.Contains(t, string(entriesRaw), fmt.Sprintf(`"operation_created_at":%d`, day))

	// Cross-tenant scope still isolates the operation-time filter.
	sellerA := model.RevenueReportScope{TenantID: fx.sellerA.Id, TenantType: model.TenantTypeDistributor}
	sellerB := model.RevenueReportScope{TenantID: fx.sellerB.Id, TenantType: model.TenantTypeDistributor}
	sellerARows, err := model.QueryRevenueReport(sellerA, model.RevenueReportFilter{StartTimestamp: day})
	require.NoError(t, err)
	assert.Equal(t, int64(2), sellerARows.Total)
	assert.NotContains(t, string(mustJSON(t, sellerARows.Items)), "report-op-b")
	sellerBRows, err := model.QueryRevenueReport(sellerB, model.RevenueReportFilter{StartTimestamp: day - 86400, EndTimestamp: day - 86400})
	require.NoError(t, err)
	assert.Equal(t, int64(1), sellerBRows.Total)
	assert.Contains(t, string(mustJSON(t, sellerBRows.Items)), `"username":"report_user_b"`)

	// Inverted windows are rejected.
	_, err = model.QueryRevenueReport(root, model.RevenueReportFilter{StartTimestamp: day + 1, EndTimestamp: day})
	require.ErrorIs(t, err, model.ErrRevenueReportInvalid)
	_, _, _, err = model.ListRevenueReportExportRows(root, model.RevenueReportFilter{StartTimestamp: day + 1, EndTimestamp: day}, "all")
	require.ErrorIs(t, err, model.ErrRevenueReportInvalid)

	// CSV export carries the same filter, user and operation-time columns.
	csvBytes, err := ExportRevenueReportCSV(root, model.RevenueReportFilter{StartTimestamp: day, EndTimestamp: day}, "all")
	require.NoError(t, err)
	rows := parseCSV(t, csvBytes)
	require.Greater(t, len(rows), 1)
	header := rows[0]
	assert.Equal(t, "username", header[len(header)-2])
	assert.Equal(t, "operation_created_at", header[len(header)-1])
	sawEvent, sawShare, sawEntry := false, false, false
	for _, row := range rows[1:] {
		assert.NotEqual(t, "report-op-b", row[3])
		assert.Equal(t, "report_user_a", row[len(row)-2])
		assert.Equal(t, fmt.Sprintf("%d", day), row[len(row)-1])
		switch row[0] {
		case "event":
			sawEvent = true
		case "share":
			sawShare = true
			assert.Equal(t, "101", row[14])
		case "provider_entry":
			sawEntry = true
			assert.Equal(t, "101", row[14])
		}
	}
	assert.True(t, sawEvent && sawShare && sawEntry, "windowed CSV should include all three record types")
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	require.NoError(t, err)
	return raw
}
