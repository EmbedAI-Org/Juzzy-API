package service

import (
	"fmt"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type revenueRuleBeneficiarySpec struct {
	Type        string
	TenantID    *int64
	InvestorRef string
	RatioBps    int
}

func createRevenueTenant(t *testing.T, db *gorm.DB, code, tenantType string) *model.Tenant {
	t.Helper()
	tenant := &model.Tenant{
		Code:   fmt.Sprintf("%s-%d", code, testSettlementSeedCounter.Add(1)),
		Type:   tenantType,
		Name:   code,
		Status: model.TenantStatusEnabled,
	}
	require.NoError(t, db.Create(tenant).Error)
	return tenant
}

func seedRevenueScopeRule(t *testing.T, db *gorm.DB, tenantID, providerID int64, modelName *string,
	ruleType string, specificity int, specs []revenueRuleBeneficiarySpec) (*model.TenantSettlementScope, *model.TenantSettlementRule) {
	t.Helper()
	seq := testSettlementSeedCounter.Add(1)
	items := make([]model.TenantSettlementRuleItem, 0, len(specs))
	total := 0
	for i, spec := range specs {
		total += spec.RatioBps
		beneficiary := model.TenantSettlementBeneficiary{
			Type:        spec.Type,
			Code:        fmt.Sprintf("revenue-ben-%d-%d-%d-%d", tenantID, providerID, seq, i),
			TenantId:    spec.TenantID,
			InvestorRef: spec.InvestorRef,
			Status:      model.TenantSettlementBeneficiaryActive,
		}
		require.NoError(t, db.Create(&beneficiary).Error)
		items = append(items, model.TenantSettlementRuleItem{BeneficiaryId: beneficiary.Id, RatioBps: spec.RatioBps, SortOrder: i})
	}
	require.Equal(t, 10000, total, "settlement rule ratios must total 10000")
	if ruleType == "" {
		switch {
		case modelName != nil && *modelName != "":
			ruleType = model.TenantSettlementScopeModelProvider
			specificity = 3
		case providerID != tenantID:
			ruleType = "provider"
			specificity = 2
		default:
			ruleType = model.TenantSettlementScopeDefault
			specificity = 0
		}
	}
	provider := providerID
	scopeKey := fmt.Sprintf("revenue:%d:%d:%d:%s", tenantID, providerID, seq, ruleType)
	if modelName != nil && *modelName != "" {
		scopeKey += ":" + *modelName
	}
	scope := model.TenantSettlementScope{
		TenantId:         tenantID,
		ModelName:        modelName,
		ProviderTenantId: &provider,
		RuleType:         ruleType,
		Specificity:      specificity,
		Status:           model.TenantSettlementScopeStatusActive,
		ScopeKey:         scopeKey,
	}
	require.NoError(t, db.Create(&scope).Error)
	rule := model.TenantSettlementRule{ScopeId: scope.Id, ValidFrom: 0, Version: 1, Status: model.TenantSettlementRuleStatusActive}
	require.NoError(t, db.Create(&rule).Error)
	for i := range items {
		items[i].RuleId = rule.Id
		require.NoError(t, db.Create(&items[i]).Error)
	}
	return &scope, &rule
}

func seedThreeWayRevenueRule(t *testing.T, db *gorm.DB, sellerID, providerID, distributorID, platformID int64,
	centerBps, distributorBps, platformBps int) (*model.TenantSettlementScope, *model.TenantSettlementRule) {
	t.Helper()
	modelName := "test-model"
	provider := providerID
	distributor := distributorID
	platform := platformID
	return seedRevenueScopeRule(t, db, sellerID, providerID, &modelName,
		model.TenantSettlementScopeModelProvider, 3, []revenueRuleBeneficiarySpec{
			{Type: model.TenantSettlementBeneficiaryComputeCenter, TenantID: &provider, RatioBps: centerBps},
			{Type: model.TenantSettlementBeneficiaryDistributor, TenantID: &distributor, RatioBps: distributorBps},
			{Type: model.TenantSettlementBeneficiaryPlatform, TenantID: &platform, RatioBps: platformBps},
		})
}

func seedCenterOnlyRevenueRule(t *testing.T, db *gorm.DB, sellerID, providerID int64) (*model.TenantSettlementScope, *model.TenantSettlementRule) {
	t.Helper()
	modelName := "test-model"
	provider := providerID
	return seedRevenueScopeRule(t, db, sellerID, providerID, &modelName,
		model.TenantSettlementScopeModelProvider, 3, []revenueRuleBeneficiarySpec{
			{Type: model.TenantSettlementBeneficiaryComputeCenter, TenantID: &provider, RatioBps: 10000},
		})
}

func revenueRelayInfo(tenantID int64, userID int, providerID int64, estimated int64) *relaycommon.RelayInfo {
	info := testRelayInfo(tenantID, userID, estimated)
	if providerID > 0 {
		info.ProviderTenantId = providerID
	}
	return info
}

func runRevenueOperation(t *testing.T, info *relaycommon.RelayInfo, estimated, actual, providerID int64) *model.BillingOperation {
	t.Helper()
	op, _, err := StartBillingOperation(info, estimated)
	require.NoError(t, err)
	_, freezeErr := PrepareBillingOperationWithProvider(op.OperationId, actual, "", providerID)
	require.NoError(t, freezeErr)
	final, err := FinalizeBillingOperation(op.OperationId)
	require.NoError(t, err)
	require.Equal(t, model.BillingOperationStatusFinalized, final.Status)
	return final
}

func listRevenueEvents(t *testing.T, operationID string) []model.RevenueEvent {
	t.Helper()
	var events []model.RevenueEvent
	require.NoError(t, model.DB.Where("operation_id = ?", operationID).Order("settlement_sequence asc, id asc").Find(&events).Error)
	return events
}

func listRevenueShares(t *testing.T, eventID int64) []model.RevenueShare {
	t.Helper()
	var shares []model.RevenueShare
	require.NoError(t, model.DB.Where("event_id = ?", eventID).Order("beneficiary_id asc").Find(&shares).Error)
	return shares
}

func listProviderEntries(t *testing.T, operationID string) []model.ProviderEntry {
	t.Helper()
	var entries []model.ProviderEntry
	require.NoError(t, model.DB.Where("operation_id = ?", operationID).Order("id asc").Find(&entries).Error)
	return entries
}

func microForQuota(quota int64) int64 {
	return quota * 200
}

func TestFirstSettlementAmount(t *testing.T) {
	db, seller, user := setupBillingOperationTestDB(t)
	center := createRevenueTenant(t, db, "center", model.TenantTypeComputeCenter)
	seedCenterOnlyRevenueRule(t, db, seller.Id, center.Id)
	creditTestWallet(t, seller.Id, user.Id, model.WalletLotSourceCustomerPaid, "paid:first", 1, 1000)

	cases := []int64{120, 80}
	for i, actual := range cases {
		info := revenueRelayInfo(seller.Id, user.Id, center.Id, 150)
		info.OperationId = fmt.Sprintf("op:first:%d", i)
		info.BillingMaxChargeQuota = int64Ptr(150)
		op := runRevenueOperation(t, info, 150, actual, center.Id)
		events := listRevenueEvents(t, op.OperationId)
		require.Len(t, events, 1)
		assert.Equal(t, model.BillingEventTypeFinal, events[0].EventType)
		assert.EqualValues(t, actual, events[0].Amount)
		assert.EqualValues(t, actual, events[0].CommissionableAmount)
		assert.EqualValues(t, 150, events[0].PreConsumedQuota)
		assert.EqualValues(t, actual, events[0].FinalQuota)
		shares := listRevenueShares(t, events[0].Id)
		require.Len(t, shares, 1)
		assert.EqualValues(t, microForQuota(actual), shares[0].PayableMicroMinor)
		assert.Nil(t, shares[0].SettlementPeriod)
		// Pre-consumed difference is not recorded as a second event.
		assert.Len(t, listRevenueEvents(t, op.OperationId), 1)
	}
}

func TestCommissionableOnlyPaid(t *testing.T) {
	db, seller, user := setupBillingOperationTestDB(t)
	center := createRevenueTenant(t, db, "center", model.TenantTypeComputeCenter)
	seedCenterOnlyRevenueRule(t, db, seller.Id, center.Id)
	creditTestWallet(t, seller.Id, user.Id, model.WalletLotSourceManualCompensation, "comp:only-paid", 0, 50)
	creditTestWallet(t, seller.Id, user.Id, model.WalletLotSourceCustomerPaid, "paid:only-paid", 1, 70)

	info := revenueRelayInfo(seller.Id, user.Id, center.Id, 120)
	info.OperationId = "op:only-paid"
	info.BillingMaxChargeQuota = int64Ptr(120)
	op := runRevenueOperation(t, info, 120, 120, center.Id)
	events := listRevenueEvents(t, op.OperationId)
	require.Len(t, events, 1)
	assert.EqualValues(t, 120, events[0].Amount)
	assert.EqualValues(t, 70, events[0].CommissionableAmount)
	shares := listRevenueShares(t, events[0].Id)
	require.Len(t, shares, 1)
	assert.EqualValues(t, microForQuota(70), shares[0].PayableMicroMinor)

	entries := listProviderEntries(t, op.OperationId)
	require.Len(t, entries, 1)
	assert.Equal(t, model.ProviderEntryTypeCompensationCost, entries[0].EntryType)
	assert.EqualValues(t, microForQuota(50), entries[0].AmountMicroMinor) // 100% center rule
}

func TestPureManualCompensationHasNoShares(t *testing.T) {
	db, seller, user := setupBillingOperationTestDB(t)
	center := createRevenueTenant(t, db, "center", model.TenantTypeComputeCenter)
	seedCenterOnlyRevenueRule(t, db, seller.Id, center.Id)
	creditTestWallet(t, seller.Id, user.Id, model.WalletLotSourceManualCompensation, "comp:pure", 0, 50)

	info := revenueRelayInfo(seller.Id, user.Id, center.Id, 50)
	info.OperationId = "op:pure-comp"
	info.BillingMaxChargeQuota = int64Ptr(50)
	op := runRevenueOperation(t, info, 50, 50, center.Id)
	events := listRevenueEvents(t, op.OperationId)
	require.Len(t, events, 1)
	assert.EqualValues(t, 50, events[0].Amount)
	assert.EqualValues(t, 0, events[0].CommissionableAmount)
	assert.Empty(t, listRevenueShares(t, events[0].Id))
	entries := listProviderEntries(t, op.OperationId)
	require.Len(t, entries, 1)
	assert.Equal(t, model.ProviderEntryTypeCompensationCost, entries[0].EntryType)
	assert.EqualValues(t, microForQuota(50), entries[0].AmountMicroMinor)
}

func TestZeroConsumptionLateAdjustment(t *testing.T) {
	db, seller, user := setupBillingOperationTestDB(t)
	center := createRevenueTenant(t, db, "center", model.TenantTypeComputeCenter)
	seedCenterOnlyRevenueRule(t, db, seller.Id, center.Id)
	creditTestWallet(t, seller.Id, user.Id, model.WalletLotSourceCustomerPaid, "paid:zero", 1, 100)

	info := revenueRelayInfo(seller.Id, user.Id, center.Id, 0)
	info.OperationId = "op:zero-late"
	op := runRevenueOperation(t, info, 0, 0, center.Id)
	assert.Empty(t, listRevenueEvents(t, op.OperationId))
	var outbox model.BillingOutbox
	require.NoError(t, db.Where("operation_id = ? AND settlement_sequence = 0", op.OperationId).First(&outbox).Error)
	assert.Equal(t, model.BillingOutboxStatusDone, outbox.Status)

	adjusted, err := AdjustFinalizedBillingOperation(op.OperationId, 30, "late consumption")
	require.NoError(t, err)
	require.Equal(t, model.BillingOperationStatusFinalized, adjusted.Status)
	events := listRevenueEvents(t, op.OperationId)
	require.Len(t, events, 1)
	assert.Equal(t, 1, events[0].SettlementSequence)
	assert.Equal(t, model.BillingEventTypeAdjustment, events[0].EventType)
	assert.EqualValues(t, 30, events[0].Amount)
	assert.EqualValues(t, 30, events[0].CommissionableAmount)
	assert.Nil(t, events[0].OriginalEventId)
	shares := listRevenueShares(t, events[0].Id)
	require.Len(t, shares, 1)
	assert.EqualValues(t, microForQuota(30), shares[0].PayableMicroMinor)
	assert.Nil(t, shares[0].OriginalShareId)
}

func TestRefundNegativeEvent(t *testing.T) {
	db, seller, user := setupBillingOperationTestDB(t)
	center := createRevenueTenant(t, db, "center", model.TenantTypeComputeCenter)
	distributor := createRevenueTenant(t, db, "dist", model.TenantTypeDistributor)
	platform := createRevenueTenant(t, db, "platform2", model.TenantTypePlatform)
	seedThreeWayRevenueRule(t, db, seller.Id, center.Id, distributor.Id, platform.Id, 6000, 2000, 2000)
	creditTestWallet(t, seller.Id, user.Id, model.WalletLotSourceCustomerPaid, "paid:refund", 1, 120)

	info := revenueRelayInfo(seller.Id, user.Id, center.Id, 120)
	info.OperationId = "op:refund"
	info.BillingMaxChargeQuota = int64Ptr(120)
	op := runRevenueOperation(t, info, 120, 120, center.Id)
	events := listRevenueEvents(t, op.OperationId)
	require.Len(t, events, 1)
	firstShares := listRevenueShares(t, events[0].Id)
	require.Len(t, firstShares, 3)

	_, err := AdjustFinalizedBillingOperation(op.OperationId, 0, "full ledger refund")
	require.NoError(t, err)
	events = listRevenueEvents(t, op.OperationId)
	require.Len(t, events, 2)
	refund := events[1]
	assert.Equal(t, model.BillingEventTypeRefund, refund.EventType)
	assert.EqualValues(t, -120, refund.Amount)
	assert.EqualValues(t, -120, refund.CommissionableAmount)
	require.NotNil(t, refund.OriginalEventId)
	assert.Equal(t, events[0].Id, *refund.OriginalEventId)
	assert.NotEmpty(t, refund.AdjustmentReason)

	refundShares := listRevenueShares(t, refund.Id)
	require.Len(t, refundShares, 3)
	byBeneficiary := map[int64]model.RevenueShare{}
	for _, share := range refundShares {
		byBeneficiary[share.BeneficiaryId] = share
	}
	for _, first := range firstShares {
		ref, ok := byBeneficiary[first.BeneficiaryId]
		require.True(t, ok)
		assert.EqualValues(t, -first.PayableMicroMinor, ref.PayableMicroMinor)
		require.NotNil(t, ref.OriginalShareId)
		assert.Equal(t, first.Id, *ref.OriginalShareId)
		assert.Nil(t, ref.SettlementPeriod)
	}
	var wallet model.User
	require.NoError(t, db.First(&wallet, user.Id).Error)
	assert.EqualValues(t, 120, wallet.Quota)
}

func TestOriginalShareIdLinking(t *testing.T) {
	t.Run("partial refund and re-commission links to first non-zero event", func(t *testing.T) {
		db, seller, user := setupBillingOperationTestDB(t)
		center := createRevenueTenant(t, db, "center", model.TenantTypeComputeCenter)
		distributor := createRevenueTenant(t, db, "dist", model.TenantTypeDistributor)
		platform := createRevenueTenant(t, db, "platform2", model.TenantTypePlatform)
		seedThreeWayRevenueRule(t, db, seller.Id, center.Id, distributor.Id, platform.Id, 6000, 2000, 2000)
		creditTestWallet(t, seller.Id, user.Id, model.WalletLotSourceManualCompensation, "comp:link", 0, 50)
		creditTestWallet(t, seller.Id, user.Id, model.WalletLotSourceCustomerPaid, "paid:link", 1, 70)

		info := revenueRelayInfo(seller.Id, user.Id, center.Id, 120)
		info.OperationId = "op:link"
		info.BillingMaxChargeQuota = int64Ptr(120)
		op := runRevenueOperation(t, info, 120, 120, center.Id)
		events := listRevenueEvents(t, op.OperationId)
		require.Len(t, events, 1)
		firstShares := listRevenueShares(t, events[0].Id)
		require.Len(t, firstShares, 3)
		for _, share := range firstShares {
			assert.Nil(t, share.OriginalShareId)
		}

		// Refund the paid 70 quota: the operation stays at 50 quota of
		// compensation consumption and becomes fully non-commissionable.
		_, err := AdjustFinalizedBillingOperation(op.OperationId, 50, "refund paid portion")
		require.NoError(t, err)
		events = listRevenueEvents(t, op.OperationId)
		require.Len(t, events, 2)
		assert.EqualValues(t, -70, events[1].CommissionableAmount)
		firstByBeneficiary := map[int64]int64{}
		for _, share := range firstShares {
			firstByBeneficiary[share.BeneficiaryId] = share.Id
		}
		for _, share := range listRevenueShares(t, events[1].Id) {
			require.NotNil(t, share.OriginalShareId)
			assert.Equal(t, firstByBeneficiary[share.BeneficiaryId], *share.OriginalShareId)
		}

		// Re-charge 50 quota from the paid lot; shares must link back to the
		// first non-zero event (the final), not the intermediate refund.
		_, err = AdjustFinalizedBillingOperation(op.OperationId, 100, "late paid usage")
		require.NoError(t, err)
		events = listRevenueEvents(t, op.OperationId)
		require.Len(t, events, 3)
		assert.EqualValues(t, 50, events[2].CommissionableAmount)
		for _, share := range listRevenueShares(t, events[2].Id) {
			require.NotNil(t, share.OriginalShareId)
			assert.Equal(t, firstByBeneficiary[share.BeneficiaryId], *share.OriginalShareId)
		}
	})

	t.Run("early zero-commission event does not fabricate zero shares", func(t *testing.T) {
		db, seller, user := setupBillingOperationTestDB(t)
		center := createRevenueTenant(t, db, "center", model.TenantTypeComputeCenter)
		distributor := createRevenueTenant(t, db, "dist", model.TenantTypeDistributor)
		platform := createRevenueTenant(t, db, "platform2", model.TenantTypePlatform)
		seedThreeWayRevenueRule(t, db, seller.Id, center.Id, distributor.Id, platform.Id, 6000, 2000, 2000)
		creditTestWallet(t, seller.Id, user.Id, model.WalletLotSourceManualCompensation, "comp:early-zero", 0, 50)
		creditTestWallet(t, seller.Id, user.Id, model.WalletLotSourceCustomerPaid, "paid:early-zero", 1, 60)

		info := revenueRelayInfo(seller.Id, user.Id, center.Id, 50)
		info.OperationId = "op:early-zero"
		info.BillingMaxChargeQuota = int64Ptr(50)
		op := runRevenueOperation(t, info, 50, 50, center.Id)
		events := listRevenueEvents(t, op.OperationId)
		require.Len(t, events, 1)
		assert.EqualValues(t, 0, events[0].CommissionableAmount)
		assert.Empty(t, listRevenueShares(t, events[0].Id))

		_, err := AdjustFinalizedBillingOperation(op.OperationId, 100, "late paid consumption")
		require.NoError(t, err)
		events = listRevenueEvents(t, op.OperationId)
		require.Len(t, events, 2)
		assert.EqualValues(t, 50, events[1].CommissionableAmount)
		shares := listRevenueShares(t, events[1].Id)
		require.Len(t, shares, 3)
		for _, share := range shares {
			assert.Nil(t, share.OriginalShareId)
		}
	})
}

func TestCommissionableAttributeAdjustment(t *testing.T) {
	db, seller, user := setupBillingOperationTestDB(t)
	center := createRevenueTenant(t, db, "center", model.TenantTypeComputeCenter)
	distributor := createRevenueTenant(t, db, "dist", model.TenantTypeDistributor)
	platform := createRevenueTenant(t, db, "platform2", model.TenantTypePlatform)
	seedThreeWayRevenueRule(t, db, seller.Id, center.Id, distributor.Id, platform.Id, 6000, 2000, 2000)
	creditTestWallet(t, seller.Id, user.Id, model.WalletLotSourceManualCompensation, "comp:attr", 0, 50)
	creditTestWallet(t, seller.Id, user.Id, model.WalletLotSourceCustomerPaid, "paid:attr", 1, 70)

	info := revenueRelayInfo(seller.Id, user.Id, center.Id, 120)
	info.OperationId = "op:attr"
	info.BillingMaxChargeQuota = int64Ptr(120)
	op := runRevenueOperation(t, info, 120, 120, center.Id)
	events := listRevenueEvents(t, op.OperationId)
	require.Len(t, events, 1)
	var walletBefore model.User
	require.NoError(t, db.First(&walletBefore, user.Id).Error)
	firstShares := listRevenueShares(t, events[0].Id)
	require.Len(t, firstShares, 3)
	firstShareByBeneficiary := map[int64]int64{}
	for _, share := range firstShares {
		firstShareByBeneficiary[share.BeneficiaryId] = share.Id
	}

	// Decrease commissionable by 20 while total consumption is unchanged.
	_, err := AdjustFinalizedBillingOperationCommissionable(op.OperationId, 50, "attribute decrease")
	require.NoError(t, err)
	events = listRevenueEvents(t, op.OperationId)
	require.Len(t, events, 2)
	assert.Equal(t, model.BillingEventTypeAdjustment, events[1].EventType)
	assert.EqualValues(t, 0, events[1].Amount)
	assert.EqualValues(t, -20, events[1].CommissionableAmount)
	decShares := listRevenueShares(t, events[1].Id)
	require.Len(t, decShares, 3)
	var decSum int64
	for _, share := range decShares {
		decSum += share.PayableMicroMinor
		require.NotNil(t, share.OriginalShareId)
		assert.Equal(t, firstShareByBeneficiary[share.BeneficiaryId], *share.OriginalShareId)
	}
	assert.EqualValues(t, microForQuota(-20), decSum)

	// Increase commissionable back by 20.
	_, err = AdjustFinalizedBillingOperationCommissionable(op.OperationId, 70, "attribute increase")
	require.NoError(t, err)
	events = listRevenueEvents(t, op.OperationId)
	require.Len(t, events, 3)
	assert.EqualValues(t, 0, events[2].Amount)
	assert.EqualValues(t, 20, events[2].CommissionableAmount)
	incShares := listRevenueShares(t, events[2].Id)
	require.Len(t, incShares, 3)
	var incSum int64
	for _, share := range incShares {
		incSum += share.PayableMicroMinor
	}
	assert.EqualValues(t, microForQuota(20), incSum)

	// Cumulative commissionable can never exceed paid consumed quota (70).
	_, err = AdjustFinalizedBillingOperationCommissionable(op.OperationId, 71, "over paid cap")
	assert.ErrorIs(t, err, ErrBillingProjectionInvalidAmount)

	var walletAfter model.User
	require.NoError(t, db.First(&walletAfter, user.Id).Error)
	assert.Equal(t, walletBefore.Quota, walletAfter.Quota)
	var totalAmount, totalComm int64
	require.NoError(t, db.Model(&model.RevenueEvent{}).Where("operation_id = ?", op.OperationId).
		Select("COALESCE(SUM(amount),0), COALESCE(SUM(commissionable_amount),0)").Row().Scan(&totalAmount, &totalComm))
	assert.EqualValues(t, 120, totalAmount)
	assert.EqualValues(t, 70, totalComm)
}

func TestMixedDebtRecoveryCompensationCostAndReversal(t *testing.T) {
	db, seller, user := setupBillingOperationTestDB(t)
	center := createRevenueTenant(t, db, "center", model.TenantTypeComputeCenter)
	distributor := createRevenueTenant(t, db, "dist", model.TenantTypeDistributor)
	platform := createRevenueTenant(t, db, "platform2", model.TenantTypePlatform)
	seedThreeWayRevenueRule(t, db, seller.Id, center.Id, distributor.Id, platform.Id, 6000, 2000, 2000)
	creditTestWallet(t, seller.Id, user.Id, model.WalletLotSourceManualCompensation, "comp:mixed", 0, 50)
	creditTestWallet(t, seller.Id, user.Id, model.WalletLotSourceCustomerPaid, "paid:mixed", 1, 65)

	// 120 consumption = 50 compensation + 65 paid + 5 debt.
	info := revenueRelayInfo(seller.Id, user.Id, center.Id, 100)
	info.OperationId = "op:mixed"
	op := runRevenueOperation(t, info, 100, 120, center.Id)
	require.EqualValues(t, 5, op.FundingGapQuota)
	require.EqualValues(t, 65, op.CommissionableActualQuota)

	events := listRevenueEvents(t, op.OperationId)
	require.Len(t, events, 1)
	assert.EqualValues(t, 120, events[0].Amount)
	assert.EqualValues(t, 65, events[0].CommissionableAmount)
	shares := listRevenueShares(t, events[0].Id)
	shareSum := int64(0)
	var centerShareID int64
	centerBeneficiaryID := int64(0)
	var centerTenant model.TenantSettlementBeneficiary
	require.NoError(t, db.Where("type = ? AND tenant_id = ?", model.TenantSettlementBeneficiaryComputeCenter, center.Id).First(&centerTenant).Error)
	centerBeneficiaryID = centerTenant.Id
	for _, share := range shares {
		shareSum += share.PayableMicroMinor
		if share.BeneficiaryId == centerBeneficiaryID {
			centerShareID = share.PayableMicroMinor
			assert.EqualValues(t, microForQuota(39), share.PayableMicroMinor)
		}
	}
	assert.EqualValues(t, microForQuota(65), shareSum)
	assert.EqualValues(t, microForQuota(39), centerShareID)

	entries := listProviderEntries(t, op.OperationId)
	require.Len(t, entries, 1)
	assert.Equal(t, model.ProviderEntryTypeCompensationCost, entries[0].EntryType)
	assert.EqualValues(t, microForQuota(30), entries[0].AmountMicroMinor)

	// Center initially owes ordinary 39 + compensation cost 30 = 69 quota.
	centerTotal := microForQuota(39) + microForQuota(30)
	assert.EqualValues(t, microForQuota(69), centerTotal)

	// Repay the 5 quota debt: recovery entry goes 100% to the original center.
	_, err := CreditWalletWithLot(model.CreditWalletLotRequest{
		TenantId:          seller.Id,
		UserId:            user.Id,
		SourceType:        model.WalletLotSourceCustomerPaid,
		SourceKey:         "paid:mixed:repay",
		RefType:           "topup",
		RefId:             99,
		NetCollectedMinor: 1,
		IssuedQuota:       5,
		RepayDebt:         true,
	})
	require.NoError(t, err)

	var receivable model.BillingReceivable
	require.NoError(t, db.Where("operation_id = ?", op.OperationId).First(&receivable).Error)
	assert.EqualValues(t, 0, receivable.OutstandingQuota)
	assert.EqualValues(t, 5, receivable.RepaidQuota)

	entries = listProviderEntries(t, op.OperationId)
	require.Len(t, entries, 2)
	recovery := entries[1]
	assert.Equal(t, model.ProviderEntryTypeDebtRecovery, recovery.EntryType)
	assert.EqualValues(t, microForQuota(5), recovery.AmountMicroMinor)
	assert.EqualValues(t, 10000, recovery.RatioBps)
	assert.EqualValues(t, centerBeneficiaryID, recovery.BeneficiaryId)
	// Recovery must not create a new revenue event or shares.
	assert.Len(t, listRevenueEvents(t, op.OperationId), 1)
	// Center total becomes 69 + 5 = 74 quota.
	assert.EqualValues(t, microForQuota(74), centerTotal+recovery.AmountMicroMinor)

	// Reversing the recovery restores debt and reverses only the entry.
	require.NoError(t, ReverseBillingProviderEntry(recovery.Id, recovery.AmountMicroMinor, "payment reversal"))
	entries = listProviderEntries(t, op.OperationId)
	require.Len(t, entries, 3)
	assert.EqualValues(t, -recovery.AmountMicroMinor, entries[2].AmountMicroMinor)
	require.NotNil(t, entries[2].OriginalEntryId)
	assert.Equal(t, recovery.Id, *entries[2].OriginalEntryId)

	require.NoError(t, db.Where("operation_id = ?", op.OperationId).First(&receivable).Error)
	assert.EqualValues(t, 5, receivable.OutstandingQuota)
	assert.EqualValues(t, 0, receivable.RepaidQuota)
	var debt model.WalletDebtReceivable
	require.NoError(t, db.Where("operation_id = ?", op.OperationId).First(&debt).Error)
	assert.EqualValues(t, 5, debt.RemainingQuota)
	assert.Equal(t, model.WalletDebtStatusOpen, debt.Status)
	var netEntries int64
	for _, entry := range entries {
		netEntries += entry.AmountMicroMinor
	}
	assert.EqualValues(t, microForQuota(30), netEntries)

	// Duplicate full reversal is rejected.
	assert.ErrorIs(t, ReverseBillingProviderEntry(recovery.Id, recovery.AmountMicroMinor, "duplicate reversal"), model.ErrProviderEntryLimitExceed)
}

func TestCompensationCostReversalOnCompensationRefund(t *testing.T) {
	db, seller, user := setupBillingOperationTestDB(t)
	center := createRevenueTenant(t, db, "center", model.TenantTypeComputeCenter)
	distributor := createRevenueTenant(t, db, "dist", model.TenantTypeDistributor)
	platform := createRevenueTenant(t, db, "platform2", model.TenantTypePlatform)
	seedThreeWayRevenueRule(t, db, seller.Id, center.Id, distributor.Id, platform.Id, 6000, 2000, 2000)
	creditTestWallet(t, seller.Id, user.Id, model.WalletLotSourceManualCompensation, "comp:cost-rev", 0, 50)
	creditTestWallet(t, seller.Id, user.Id, model.WalletLotSourceCustomerPaid, "paid:cost-rev", 1, 70)

	info := revenueRelayInfo(seller.Id, user.Id, center.Id, 120)
	info.OperationId = "op:cost-rev"
	info.BillingMaxChargeQuota = int64Ptr(120)
	op := runRevenueOperation(t, info, 120, 120, center.Id)
	entries := listProviderEntries(t, op.OperationId)
	require.Len(t, entries, 1)
	assert.EqualValues(t, microForQuota(30), entries[0].AmountMicroMinor)

	// Refund 10 quota paid consumption: compensation consumption stays 50 so
	// the compensation cost entry must not change.
	_, err := AdjustFinalizedBillingOperation(op.OperationId, 110, "refund paid 10")
	require.NoError(t, err)
	entries = listProviderEntries(t, op.OperationId)
	require.Len(t, entries, 1)
	assert.EqualValues(t, microForQuota(30), entries[0].AmountMicroMinor)

	// Refund 80 quota total (70 paid + 10 compensation): cost drops from 30 to 24.
	_, err = AdjustFinalizedBillingOperation(op.OperationId, 40, "refund paid and compensation")
	require.NoError(t, err)
	entries = listProviderEntries(t, op.OperationId)
	require.Len(t, entries, 2)
	assert.EqualValues(t, -microForQuota(6), entries[1].AmountMicroMinor)
	require.NotNil(t, entries[1].OriginalEntryId)
	assert.Equal(t, entries[0].Id, *entries[1].OriginalEntryId)
	var net int64
	for _, entry := range entries {
		net += entry.AmountMicroMinor
	}
	assert.EqualValues(t, microForQuota(24), net)
}

func TestWriteOffLeavesOrdinarySharesUnchanged(t *testing.T) {
	db, seller, user := setupBillingOperationTestDB(t)
	center := createRevenueTenant(t, db, "center", model.TenantTypeComputeCenter)
	distributor := createRevenueTenant(t, db, "dist", model.TenantTypeDistributor)
	platform := createRevenueTenant(t, db, "platform2", model.TenantTypePlatform)
	seedThreeWayRevenueRule(t, db, seller.Id, center.Id, distributor.Id, platform.Id, 6000, 2000, 2000)
	creditTestWallet(t, seller.Id, user.Id, model.WalletLotSourceCustomerPaid, "paid:writeoff", 1, 115)

	info := revenueRelayInfo(seller.Id, user.Id, center.Id, 100)
	info.OperationId = "op:writeoff"
	op := runRevenueOperation(t, info, 100, 120, center.Id)
	events := listRevenueEvents(t, op.OperationId)
	require.Len(t, events, 1)
	sharesBefore := listRevenueShares(t, events[0].Id)
	require.Len(t, sharesBefore, 3)

	var rec model.BillingReceivable
	require.NoError(t, db.Where("operation_id = ?", op.OperationId).First(&rec).Error)
	require.EqualValues(t, 5, rec.OutstandingQuota)
	_, err := model.WriteOffBillingReceivable(rec.Id, 5, 1, "uncollectible")
	require.NoError(t, err)
	sharesAfter := listRevenueShares(t, events[0].Id)
	require.Len(t, sharesAfter, 3)
	for i := range sharesBefore {
		assert.Equal(t, sharesBefore[i].PayableMicroMinor, sharesAfter[i].PayableMicroMinor)
	}
	entries := listProviderEntries(t, op.OperationId)
	assert.Empty(t, entries)
}

var _ = time.Now
var _ = common.QuotaPerUnit

func TestOriginalShareIdLinkingBoundaries(t *testing.T) {
	db, seller, user := setupBillingOperationTestDB(t)
	center := createRevenueTenant(t, db, "center", model.TenantTypeComputeCenter)
	distributor := createRevenueTenant(t, db, "dist", model.TenantTypeDistributor)
	platform := createRevenueTenant(t, db, "platform2", model.TenantTypePlatform)
	modelName := "test-model"
	provider := center.Id
	dist := distributor.Id
	plat := platform.Id
	_, rule := seedRevenueScopeRule(t, db, seller.Id, center.Id, &modelName,
		model.TenantSettlementScopeModelProvider, 3, []revenueRuleBeneficiarySpec{
			{Type: model.TenantSettlementBeneficiaryComputeCenter, TenantID: &provider, RatioBps: 6000},
			{Type: model.TenantSettlementBeneficiaryDistributor, TenantID: &dist, RatioBps: 3999},
			{Type: model.TenantSettlementBeneficiaryPlatform, TenantID: &plat, RatioBps: 1},
		})
	creditTestWallet(t, seller.Id, user.Id, model.WalletLotSourceCustomerPaid, "paid:link-boundary", 1, 1000)

	info := revenueRelayInfo(seller.Id, user.Id, center.Id, 1)
	info.OperationId = "op:link-boundary"
	info.BillingMaxChargeQuota = int64Ptr(1)
	op := runRevenueOperation(t, info, 1, 1, center.Id)
	events := listRevenueEvents(t, op.OperationId)
	require.Len(t, events, 1)
	firstShares := listRevenueShares(t, events[0].Id)
	require.Len(t, firstShares, 2, "1 bps beneficiary has zero micro_minor and must not get a fabricated share")

	var centerBeneficiaryID, distBeneficiaryID, platformBeneficiaryID int64
	var items []model.TenantSettlementRuleItem
	require.NoError(t, db.Where("rule_id = ?", rule.Id).Find(&items).Error)
	require.Len(t, items, 3)
	for _, item := range items {
		var beneficiary model.TenantSettlementBeneficiary
		require.NoError(t, db.First(&beneficiary, item.BeneficiaryId).Error)
		switch beneficiary.Type {
		case model.TenantSettlementBeneficiaryComputeCenter:
			centerBeneficiaryID = beneficiary.Id
		case model.TenantSettlementBeneficiaryDistributor:
			distBeneficiaryID = beneficiary.Id
		case model.TenantSettlementBeneficiaryPlatform:
			platformBeneficiaryID = beneficiary.Id
		}
	}
	require.NotZero(t, centerBeneficiaryID)
	require.NotZero(t, distBeneficiaryID)
	require.NotZero(t, platformBeneficiaryID)

	firstShareByBeneficiary := map[int64]model.RevenueShare{}
	for _, share := range firstShares {
		firstShareByBeneficiary[share.BeneficiaryId] = share
	}
	firstCenterShare, hasCenter := firstShareByBeneficiary[centerBeneficiaryID]
	require.True(t, hasCenter)
	firstDistShare, hasDist := firstShareByBeneficiary[distBeneficiaryID]
	require.True(t, hasDist)
	_, hasPlatform := firstShareByBeneficiary[platformBeneficiaryID]
	require.False(t, hasPlatform)

	// Grow commissionable usage so the 1 bps beneficiary now receives micro_minor.
	_, err := AdjustFinalizedBillingOperation(op.OperationId, 100, "late paid usage")
	require.NoError(t, err)
	events = listRevenueEvents(t, op.OperationId)
	require.Len(t, events, 2)
	require.EqualValues(t, 99, events[1].CommissionableAmount)
	secondShares := listRevenueShares(t, events[1].Id)
	require.Len(t, secondShares, 3)
	for _, share := range secondShares {
		switch share.BeneficiaryId {
		case centerBeneficiaryID:
			require.NotNil(t, share.OriginalShareId)
			assert.Equal(t, firstCenterShare.Id, *share.OriginalShareId)
		case distBeneficiaryID:
			require.NotNil(t, share.OriginalShareId)
			assert.Equal(t, firstDistShare.Id, *share.OriginalShareId)
		case platformBeneficiaryID:
			assert.Nil(t, share.OriginalShareId, "no zero share exists in the first event, so the link stays empty")
		}
	}

	// Build a synthetic later event to exercise direct share-link validation.
	syntheticEvent, err := model.CreateRevenueEventTx(db, &model.RevenueEvent{
		OperationId: op.OperationId, SettlementSequence: 50, ProjectionSeq: 9001,
		EventType: model.BillingEventTypeAdjustment, CustomerTenantId: seller.Id,
		ProviderTenantId: center.Id, ModelName: modelName, UsagePeriod: events[0].UsagePeriod,
		Amount: 1, ConsumptionMicroMinor: 200, CommissionableAmount: 1,
		CommissionableMicroMinor: 200, Currency: model.RevenueCurrencyCNY,
		AdjustmentReason: "synthetic boundary event",
	})
	require.NoError(t, err)

	// Cross-beneficiary link is rejected.
	_, err = model.CreateRevenueShareTx(db, &model.RevenueShare{
		EventId: syntheticEvent.Id, BeneficiaryId: platformBeneficiaryID, RuleItemId: 99,
		RatioBps: 100, PayableMicroMinor: 1, UsagePeriod: syntheticEvent.UsagePeriod,
		ProjectionSeq: 9001, OriginalShareId: &firstCenterShare.Id,
	})
	assert.ErrorIs(t, err, model.ErrRevenueShareInvalid)

	// Cross-operation link is rejected.
	otherInfo := revenueRelayInfo(seller.Id, user.Id, center.Id, 1)
	otherInfo.OperationId = "op:link-boundary-other"
	otherInfo.BillingMaxChargeQuota = int64Ptr(1)
	otherOp := runRevenueOperation(t, otherInfo, 1, 1, center.Id)
	otherEvents := listRevenueEvents(t, otherOp.OperationId)
	require.Len(t, otherEvents, 1)
	otherShares := listRevenueShares(t, otherEvents[0].Id)
	require.NotEmpty(t, otherShares)
	var otherDistShareID int64
	for _, share := range otherShares {
		if share.BeneficiaryId == distBeneficiaryID {
			otherDistShareID = share.Id
		}
	}
	require.NotZero(t, otherDistShareID)
	_, err = model.CreateRevenueShareTx(db, &model.RevenueShare{
		EventId: syntheticEvent.Id, BeneficiaryId: distBeneficiaryID, RuleItemId: 99,
		RatioBps: 100, PayableMicroMinor: 1, UsagePeriod: syntheticEvent.UsagePeriod,
		ProjectionSeq: 9001, OriginalShareId: &otherDistShareID,
	})
	assert.ErrorIs(t, err, model.ErrRevenueShareInvalid)

	// Linking to a later adjustment share (instead of the first commissionable
	// event's share) is rejected.
	var secondDistShare model.RevenueShare
	require.NoError(t, db.Where("event_id = ? AND beneficiary_id = ?", events[1].Id, distBeneficiaryID).First(&secondDistShare).Error)
	_, err = model.CreateRevenueShareTx(db, &model.RevenueShare{
		EventId: syntheticEvent.Id, BeneficiaryId: distBeneficiaryID, RuleItemId: 99,
		RatioBps: 100, PayableMicroMinor: 1, UsagePeriod: syntheticEvent.UsagePeriod,
		ProjectionSeq: 9001, OriginalShareId: &secondDistShare.Id,
	})
	assert.ErrorIs(t, err, model.ErrRevenueShareInvalid)

	// A valid link to the first commissionable event share still succeeds.
	validShare, err := model.CreateRevenueShareTx(db, &model.RevenueShare{
		EventId: syntheticEvent.Id, BeneficiaryId: distBeneficiaryID, RuleItemId: 99,
		RatioBps: 100, PayableMicroMinor: 1, UsagePeriod: syntheticEvent.UsagePeriod,
		ProjectionSeq: 9001, OriginalShareId: &firstDistShare.Id,
	})
	require.NoError(t, err)
	require.NotNil(t, validShare)
}

func TestMicroMinorJSONRoundTripPrecision(t *testing.T) {
	event := model.RevenueEvent{
		Id: 1, OperationId: "op:json-precision", SettlementSequence: 0, ProjectionSeq: 1,
		EventType: model.BillingEventTypeFinal, CustomerTenantId: 1, ProviderTenantId: 2,
		Amount: 1, ConsumptionMicroMinor: 9007199254740993,
		CommissionableAmount: -1, CommissionableMicroMinor: -9007199254740993,
		Currency: model.RevenueCurrencyCNY,
	}
	encoded, err := common.Marshal(event)
	require.NoError(t, err)
	assert.Contains(t, string(encoded), `"consumption_micro_minor":"9007199254740993"`)
	assert.Contains(t, string(encoded), `"commissionable_micro_minor":"-9007199254740993"`)

	var decoded model.RevenueEvent
	require.NoError(t, common.Unmarshal(encoded, &decoded))
	assert.Equal(t, int64(9007199254740993), decoded.ConsumptionMicroMinor)
	assert.Equal(t, int64(-9007199254740993), decoded.CommissionableMicroMinor)

	share := model.RevenueShare{
		Id: 1, EventId: 1, BeneficiaryId: 1, RuleItemId: 1, RatioBps: 5000,
		PayableMicroMinor: -9007199254740993, UsagePeriod: "2026-12-30", ProjectionSeq: 1,
	}
	shareJSON, err := common.Marshal(share)
	require.NoError(t, err)
	assert.Contains(t, string(shareJSON), `"payable_micro_minor":"-9007199254740993"`)
	var decodedShare model.RevenueShare
	require.NoError(t, common.Unmarshal(shareJSON, &decodedShare))
	assert.Equal(t, int64(-9007199254740993), decodedShare.PayableMicroMinor)

	zeroEvent := model.RevenueEvent{ConsumptionMicroMinor: 0, CommissionableMicroMinor: 0}
	zeroJSON, err := common.Marshal(zeroEvent)
	require.NoError(t, err)
	assert.Contains(t, string(zeroJSON), `"consumption_micro_minor":"0"`)
	assert.Contains(t, string(zeroJSON), `"commissionable_micro_minor":"0"`)

	assert.Equal(t, "9007199254740993", formatMicroMinor(9007199254740993))
	assert.Equal(t, "-9007199254740993", formatMicroMinor(-9007199254740993))
	assert.Equal(t, "0", formatMicroMinor(0))
}

func TestCommissionableNetCollectedCap(t *testing.T) {
	db, seller, user := setupBillingOperationTestDB(t)
	center := createRevenueTenant(t, db, "center", model.TenantTypeComputeCenter)
	seedCenterOnlyRevenueRule(t, db, seller.Id, center.Id)
	// 1 fen actual net collection caps commissionable at 1_000_000 micro_minor
	// (5000 quota); the extra issued quota stays non-commissionable.
	creditTestWallet(t, seller.Id, user.Id, model.WalletLotSourceCustomerPaid, "paid:net-cap", 1, 10000)

	info := revenueRelayInfo(seller.Id, user.Id, center.Id, 10000)
	info.OperationId = "op:net-cap"
	info.BillingMaxChargeQuota = int64Ptr(10000)
	op := runRevenueOperation(t, info, 10000, 10000, center.Id)
	require.EqualValues(t, 10000, op.FundingAppliedQuota)
	require.EqualValues(t, 5000, op.CommissionableActualQuota)

	events := listRevenueEvents(t, op.OperationId)
	require.Len(t, events, 1)
	assert.EqualValues(t, 5000, events[0].CommissionableAmount)
	assert.EqualValues(t, 1_000_000, events[0].CommissionableMicroMinor)

	// Quota cap (paid consumed 10000) would allow 5001, but the paid lot net
	// collection cap (1 fen = 1_000_000 micro_minor) must reject it.
	_, err := AdjustFinalizedBillingOperationCommissionable(op.OperationId, 5001, "over net collected cap")
	require.ErrorIs(t, err, ErrBillingProjectionInvalidAmount)
	assert.Len(t, listRevenueEvents(t, op.OperationId), 1)

	// Direct outbox projection uses the same cumulative net collection check.
	payload := buildTestOutboxPayload(op.OperationId, op.NextSettlementSeq, op, center.Id, 0, 1, nil)
	outbox, err := model.CreateBillingOutboxTx(db, op.OperationId, op.NextSettlementSeq, EncodeBillingOutboxPayload(payload))
	require.NoError(t, err)
	err = ProjectBillingOutbox(outbox.Id, "worker-net-cap")
	require.ErrorIs(t, err, ErrBillingProjectionInvalidAmount)
	assert.Len(t, listRevenueEvents(t, op.OperationId), 1)
	require.NoError(t, db.Where("id = ?", outbox.Id).Delete(&model.BillingOutbox{}).Error)

	// Decreasing commissionable remains within the net cap and is allowed.
	_, err = AdjustFinalizedBillingOperationCommissionable(op.OperationId, 4000, "within net cap")
	require.NoError(t, err)
	events = listRevenueEvents(t, op.OperationId)
	require.Len(t, events, 2)
	assert.EqualValues(t, -1000, events[1].CommissionableAmount)
	assert.EqualValues(t, -200_000, events[1].CommissionableMicroMinor)

	// If a later order refund lowers the lot net collection, decreasing
	// commissionable must still be projectable.
	require.NoError(t, db.Model(&model.WalletFundingLot{}).
		Where("user_id = ? AND source_key = ?", user.Id, "paid:net-cap").
		Update("net_collected_minor", 0).Error)
	_, err = AdjustFinalizedBillingOperationCommissionable(op.OperationId, 3000, "decrease after net collection drop")
	require.NoError(t, err)
	_, err = AdjustFinalizedBillingOperationCommissionable(op.OperationId, 4000, "increase after net collection drop")
	require.ErrorIs(t, err, ErrBillingProjectionInvalidAmount)
}
