package service

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func seedTestBeneficiary(t *testing.T, db *gorm.DB, typ string, tenantID *int64, investorRef string) *model.TenantSettlementBeneficiary {
	t.Helper()
	beneficiary := &model.TenantSettlementBeneficiary{
		Type:        typ,
		Code:        fmt.Sprintf("rule-test-ben-%d", testSettlementSeedCounter.Add(1)),
		TenantId:    tenantID,
		InvestorRef: investorRef,
		Status:      model.TenantSettlementBeneficiaryActive,
	}
	require.NoError(t, db.Create(beneficiary).Error)
	return beneficiary
}

func seedTestScope(t *testing.T, db *gorm.DB, tenantID int64, modelName *string, providerID *int64, ruleType string, specificity int) *model.TenantSettlementScope {
	t.Helper()
	seq := testSettlementSeedCounter.Add(1)
	scopeKey := fmt.Sprintf("rule-test-scope-%d-%d", tenantID, seq)
	if modelName != nil {
		scopeKey += ":" + *modelName
	}
	if providerID != nil {
		scopeKey += fmt.Sprintf(":p%d", *providerID)
	}
	scope := &model.TenantSettlementScope{
		TenantId:         tenantID,
		ModelName:        modelName,
		ProviderTenantId: providerID,
		RuleType:         ruleType,
		Specificity:      specificity,
		Status:           model.TenantSettlementScopeStatusActive,
		ScopeKey:         scopeKey,
	}
	require.NoError(t, db.Create(scope).Error)
	return scope
}

func TestRuleOverlapRejected(t *testing.T) {
	db, _, _ := setupBillingOperationTestDB(t)
	tenant := createRevenueTenant(t, db, "rule-overlap-seller", model.TenantTypePlatform)
	scope := seedTestScope(t, db, tenant.Id, nil, &tenant.Id, model.TenantSettlementScopeDefault, 0)
	beneficiary := seedTestBeneficiary(t, db, model.TenantSettlementBeneficiaryPlatform, &tenant.Id, "")
	item := model.TenantSettlementRuleItem{BeneficiaryId: beneficiary.Id, RatioBps: 10000}

	end2000 := int64(2000)
	rule1, err := model.CreateSettlementRuleVersionTx(db, scope.Id, 1000, &end2000, []model.TenantSettlementRuleItem{item})
	require.NoError(t, err)
	require.EqualValues(t, 1, rule1.Version)

	end2500 := int64(2500)
	_, err = model.CreateSettlementRuleVersionTx(db, scope.Id, 1500, &end2500, []model.TenantSettlementRuleItem{item})
	assert.ErrorIs(t, err, model.ErrSettlementRuleOverlap)

	end3000 := int64(3000)
	rule2, err := model.CreateSettlementRuleVersionTx(db, scope.Id, 2000, &end3000, []model.TenantSettlementRuleItem{item})
	require.NoError(t, err)
	require.EqualValues(t, 2, rule2.Version)

	// Half-open interval selection.
	bookmark, err := model.SelectSettlementRuleBookmarkTx(db, tenant.Id, "test-model", tenant.Id, 1999)
	require.NoError(t, err)
	require.NotNil(t, bookmark)
	assert.Equal(t, rule1.Id, bookmark.RuleId)
	bookmark, err = model.SelectSettlementRuleBookmarkTx(db, tenant.Id, "test-model", tenant.Id, 2000)
	require.NoError(t, err)
	require.NotNil(t, bookmark)
	assert.Equal(t, rule2.Id, bookmark.RuleId)

	// Concurrent overlapping publications: exactly one succeeds.
	conScope := seedTestScope(t, db, tenant.Id, nil, &tenant.Id, model.TenantSettlementScopeDefault, 0)
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		from := int64(5000 + i*500)
		to := int64(6000 + i*500)
		go func(idx int, validFrom, validTo int64) {
			defer wg.Done()
			errs[idx] = db.Transaction(func(tx *gorm.DB) error {
				_, err := model.CreateSettlementRuleVersionTx(tx, conScope.Id, validFrom, &validTo, []model.TenantSettlementRuleItem{item})
				return err
			})
		}(i, from, to)
	}
	wg.Wait()
	successes := 0
	for _, err := range errs {
		if err == nil {
			successes++
		} else {
			assert.ErrorIs(t, err, model.ErrSettlementRuleOverlap)
		}
	}
	assert.Equal(t, 1, successes)
}

func TestRuleFreezeAtFinalProvider(t *testing.T) {
	db, seller, user := setupBillingOperationTestDB(t)
	centerA := createRevenueTenant(t, db, "centerA", model.TenantTypeComputeCenter)
	centerB := createRevenueTenant(t, db, "centerB", model.TenantTypeComputeCenter)
	distributor := createRevenueTenant(t, db, "dist", model.TenantTypeDistributor)

	modelName := "test-model"
	require.NoError(t, db.Create(&model.TenantModelSource{TenantId: seller.Id, ModelName: modelName, ProviderTenantId: centerA.Id, Status: model.TenantModelSourceActive}).Error)
	require.NoError(t, db.Create(&model.TenantModelSource{TenantId: seller.Id, ModelName: modelName, ProviderTenantId: centerB.Id, Status: model.TenantModelSourceActive}).Error)

	providerA := centerA.Id
	providerB := centerB.Id
	dist := distributor.Id
	platform := seller.Id
	_, ruleA := seedRevenueScopeRule(t, db, seller.Id, centerA.Id, &modelName, model.TenantSettlementScopeModelProvider, 3, []revenueRuleBeneficiarySpec{
		{Type: model.TenantSettlementBeneficiaryComputeCenter, TenantID: &providerA, RatioBps: 6000},
		{Type: model.TenantSettlementBeneficiaryDistributor, TenantID: &dist, RatioBps: 2000},
		{Type: model.TenantSettlementBeneficiaryPlatform, TenantID: &platform, RatioBps: 2000},
	})
	scopeB, ruleB := seedRevenueScopeRule(t, db, seller.Id, centerB.Id, &modelName, model.TenantSettlementScopeModelProvider, 3, []revenueRuleBeneficiarySpec{
		{Type: model.TenantSettlementBeneficiaryComputeCenter, TenantID: &providerB, RatioBps: 7000},
		{Type: model.TenantSettlementBeneficiaryDistributor, TenantID: &dist, RatioBps: 1000},
		{Type: model.TenantSettlementBeneficiaryPlatform, TenantID: &platform, RatioBps: 2000},
	})
	creditTestWallet(t, seller.Id, user.Id, model.WalletLotSourceCustomerPaid, "paid:freeze", 1, 1000)

	// Operation created with provider A bookmarks A and B.
	info := revenueRelayInfo(seller.Id, user.Id, centerA.Id, 100)
	info.OperationId = "op:freeze-switch"
	info.BillingMaxChargeQuota = int64Ptr(100)
	op, _, err := StartBillingOperation(info, 100)
	require.NoError(t, err)
	bookmarks, err := model.DecodeCandidateRuleBookmarks(op.CandidateRuleBookmarks)
	require.NoError(t, err)
	require.Len(t, bookmarks, 3)
	var bookmarkA, bookmarkB *model.SettlementRuleBookmark
	for i := range bookmarks {
		switch bookmarks[i].ProviderTenantId {
		case centerA.Id:
			bookmarkA = &bookmarks[i]
		case centerB.Id:
			bookmarkB = &bookmarks[i]
		}
	}
	require.NotNil(t, bookmarkA)
	require.NotNil(t, bookmarkB)
	assert.Equal(t, ruleA.Id, bookmarkA.RuleId)
	assert.Equal(t, ruleB.Id, bookmarkB.RuleId)

	// Deleting a referenced candidate rule must be rejected.
	assert.ErrorIs(t, model.DeleteTenantSettlementRule(ruleA.Id), model.ErrSettlementRuleReferenced)

	// Publish a newer B rule at the same second after admission. Freezing on
	// final provider B must use the candidate bookmark, not reselect.
	require.NoError(t, db.Model(&model.TenantSettlementRule{}).Where("id = ?", ruleB.Id).Update("valid_to", op.CreatedAt).Error)
	beneficiaryNew := seedTestBeneficiary(t, db, model.TenantSettlementBeneficiaryComputeCenter, &providerB, "")
	newRule, err := model.CreateSettlementRuleVersionTx(db, scopeB.Id, op.CreatedAt, nil, []model.TenantSettlementRuleItem{{BeneficiaryId: beneficiaryNew.Id, RatioBps: 10000}})
	require.NoError(t, err)
	require.NotEqual(t, ruleB.Id, newRule.Id)

	_, freezeErr := PrepareBillingOperationWithProvider(op.OperationId, 80, "", centerB.Id)
	require.NoError(t, freezeErr)
	var stored model.BillingOperation
	require.NoError(t, db.Where("operation_id = ?", op.OperationId).First(&stored).Error)
	snapshot, err := model.DecodeSettlementRuleSnapshot(stored.RuleSnapshot)
	require.NoError(t, err)
	require.NotNil(t, snapshot)
	assert.Equal(t, ruleB.Id, snapshot.RuleId)
	assert.Equal(t, ruleB.Version, snapshot.Version)
	assert.Equal(t, centerB.Id, snapshot.ProviderTenantId)
	require.Len(t, snapshot.Items, 3)
	assert.Equal(t, 7000, snapshot.Items[0].RatioBps)

	// Snapshot is never reselected even if the live rule changes.
	require.NoError(t, db.Model(&model.TenantSettlementRule{}).Where("id = ?", newRule.Id).Update("valid_to", op.CreatedAt+1).Error)
	_, err = FinalizeBillingOperation(op.OperationId)
	require.NoError(t, err)
	events := listRevenueEvents(t, op.OperationId)
	require.Len(t, events, 1)
	shares := listRevenueShares(t, events[0].Id)
	require.Len(t, shares, 3)
	var center70 int64
	for _, share := range shares {
		if share.BeneficiaryId == snapshot.Items[0].BeneficiaryId {
			center70 = share.PayableMicroMinor
		}
	}
	assert.EqualValues(t, microForQuota(80)*7000/10000, center70)
}

func TestMissingCandidateBookmarkKeepsOperationSettling(t *testing.T) {
	db, seller, user := setupBillingOperationTestDB(t)
	center := createRevenueTenant(t, db, "center", model.TenantTypeComputeCenter)
	seedCenterOnlyRevenueRule(t, db, seller.Id, center.Id)
	creditTestWallet(t, seller.Id, user.Id, model.WalletLotSourceCustomerPaid, "paid:freeze-missing", 1, 100)

	info := revenueRelayInfo(seller.Id, user.Id, center.Id, 50)
	info.OperationId = "op:freeze-missing"
	info.BillingMaxChargeQuota = int64Ptr(50)
	op, _, err := StartBillingOperation(info, 50)
	require.NoError(t, err)
	require.NoError(t, db.Model(&model.BillingOperation{}).Where("id = ?", op.Id).Update("candidate_rule_bookmarks", "").Error)

	prepared, freezeErr := PrepareBillingOperationWithProvider(op.OperationId, 40, "", center.Id)
	assert.ErrorIs(t, freezeErr, model.ErrSettlementRuleFreezeMissing)
	require.NotNil(t, prepared)
	assert.Equal(t, model.BillingOperationStatusSettling, prepared.Status)
	assert.Empty(t, prepared.RuleSnapshot)
	assert.NotEmpty(t, prepared.FailureReason)

	_, err = FinalizeBillingOperation(op.OperationId)
	assert.ErrorIs(t, err, model.ErrSettlementRuleFreezeMissing)
	stored, err := model.FindBillingOperation(op.OperationId)
	require.NoError(t, err)
	assert.Equal(t, model.BillingOperationStatusSettling, stored.Status)
	assert.Empty(t, listRevenueEvents(t, op.OperationId))
}

func TestPlatformExternalCenterNoFallback(t *testing.T) {
	db, platform, _ := setupBillingOperationTestDB(t)
	center := createRevenueTenant(t, db, "external-center", model.TenantTypeComputeCenter)

	choice, err := model.SelectSettlementRuleBookmarkTx(db, platform.Id, "test-model", center.Id, time.Now().Unix())
	require.NoError(t, err)
	assert.Nil(t, choice, "platform external center must not fall back to the platform default rule")

	_, err = SelectCandidateRuleBookmarksTx(db, platform.Id, "test-model", []int64{center.Id}, center.Id, time.Now().Unix())
	assert.ErrorIs(t, err, model.ErrTenantModelRuleNotCovered)

	_, err = SelectCandidateRuleBookmarksTx(db, platform.Id, "test-model", []int64{center.Id}, 0, time.Now().Unix())
	assert.ErrorIs(t, err, model.ErrTenantModelRuleNotCovered)

	covered, err := model.CheckSettlementRuleCoverage(platform.Id, "test-model", center.Id)
	require.NoError(t, err)
	assert.False(t, covered)
}

func TestDistributorExternalCenterNoFallback(t *testing.T) {
	db, _, _ := setupBillingOperationTestDB(t)
	distributor := createRevenueTenant(t, db, "dist-seller", model.TenantTypeDistributor)
	center := createRevenueTenant(t, db, "external-center", model.TenantTypeComputeCenter)
	investorTenant := createRevenueTenant(t, db, "investor", model.TenantTypeDistributor)

	// Distributor default rule (100% distributor) must never cover an external center.
	seedRevenueScopeRule(t, db, distributor.Id, distributor.Id, nil, model.TenantSettlementScopeDefault, 0, []revenueRuleBeneficiarySpec{
		{Type: model.TenantSettlementBeneficiaryDistributor, TenantID: &distributor.Id, RatioBps: 10000},
	})
	choice, err := model.SelectSettlementRuleBookmarkTx(db, distributor.Id, "test-model", center.Id, time.Now().Unix())
	require.NoError(t, err)
	assert.Nil(t, choice)

	_, err = SelectCandidateRuleBookmarksTx(db, distributor.Id, "test-model", []int64{center.Id}, center.Id, time.Now().Unix())
	assert.ErrorIs(t, err, model.ErrTenantModelRuleNotCovered)
	_, err = SelectCandidateRuleBookmarksTx(db, distributor.Id, "test-model", []int64{center.Id}, 0, time.Now().Unix())
	assert.ErrorIs(t, err, model.ErrTenantModelRuleNotCovered)

	// Add an explicit rule naming the actual center plus distributor and investor.
	modelName := "test-model"
	provider := center.Id
	dist := distributor.Id
	_, rule := seedRevenueScopeRule(t, db, distributor.Id, center.Id, &modelName, model.TenantSettlementScopeModelProvider, 3, []revenueRuleBeneficiarySpec{
		{Type: model.TenantSettlementBeneficiaryComputeCenter, TenantID: &provider, RatioBps: 5000},
		{Type: model.TenantSettlementBeneficiaryDistributor, TenantID: &dist, RatioBps: 3000},
		{Type: model.TenantSettlementBeneficiaryInvestor, TenantID: &investorTenant.Id, InvestorRef: "inv-1", RatioBps: 2000},
	})
	bookmark, err := model.SelectSettlementRuleBookmarkTx(db, distributor.Id, modelName, center.Id, time.Now().Unix())
	require.NoError(t, err)
	require.NotNil(t, bookmark)
	assert.Equal(t, rule.Id, bookmark.RuleId)
	snapshot, err := model.LoadSettlementRuleSnapshotTx(db, bookmark, time.Now().Unix())
	require.NoError(t, err)
	require.Len(t, snapshot.Items, 3)
	total := 0
	types := map[string]int{}
	for _, item := range snapshot.Items {
		total += item.RatioBps
		types[item.BeneficiaryType] = item.RatioBps
	}
	assert.Equal(t, 10000, total)
	assert.Equal(t, 5000, types[model.TenantSettlementBeneficiaryComputeCenter])
	assert.Equal(t, 3000, types[model.TenantSettlementBeneficiaryDistributor])
	assert.Equal(t, 2000, types[model.TenantSettlementBeneficiaryInvestor])
}

func TestRuleSpecificityPrecedence(t *testing.T) {
	db, _, _ := setupBillingOperationTestDB(t)
	seller := createRevenueTenant(t, db, "spec-seller", model.TenantTypeDistributor)
	dist := seller.Id
	provider := seller.Id
	modelName := "test-model"

	seedRevenueScopeRule(t, db, seller.Id, seller.Id, nil, model.TenantSettlementScopeDefault, 0, []revenueRuleBeneficiarySpec{
		{Type: model.TenantSettlementBeneficiaryDistributor, TenantID: &dist, RatioBps: 10000},
	})
	choice, err := model.SelectSettlementRuleBookmarkTx(db, seller.Id, modelName, provider, time.Now().Unix())
	require.NoError(t, err)
	require.NotNil(t, choice)
	assert.Equal(t, 0, choice.Specificity)

	// model-only scope, provider nil.
	modelOnlyScope := seedTestScope(t, db, seller.Id, &modelName, nil, model.TenantSettlementScopeModel, 1)
	modelBen := seedTestBeneficiary(t, db, model.TenantSettlementBeneficiaryDistributor, &dist, "")
	_, err = model.CreateSettlementRuleVersionTx(db, modelOnlyScope.Id, 0, nil, []model.TenantSettlementRuleItem{{BeneficiaryId: modelBen.Id, RatioBps: 10000}})
	require.NoError(t, err)
	choice, err = model.SelectSettlementRuleBookmarkTx(db, seller.Id, modelName, provider, time.Now().Unix())
	require.NoError(t, err)
	require.NotNil(t, choice)
	assert.Equal(t, 1, choice.Specificity)

	// provider-only scope.
	providerOnlyScope := seedTestScope(t, db, seller.Id, nil, &provider, "provider", 2)
	providerBen := seedTestBeneficiary(t, db, model.TenantSettlementBeneficiaryDistributor, &dist, "")
	_, err = model.CreateSettlementRuleVersionTx(db, providerOnlyScope.Id, 0, nil, []model.TenantSettlementRuleItem{{BeneficiaryId: providerBen.Id, RatioBps: 10000}})
	require.NoError(t, err)
	choice, err = model.SelectSettlementRuleBookmarkTx(db, seller.Id, modelName, provider, time.Now().Unix())
	require.NoError(t, err)
	require.NotNil(t, choice)
	assert.Equal(t, 2, choice.Specificity)

	// model + provider scope.
	modelProviderScope := seedTestScope(t, db, seller.Id, &modelName, &provider, model.TenantSettlementScopeModelProvider, 3)
	mpBen := seedTestBeneficiary(t, db, model.TenantSettlementBeneficiaryDistributor, &dist, "")
	_, err = model.CreateSettlementRuleVersionTx(db, modelProviderScope.Id, 0, nil, []model.TenantSettlementRuleItem{{BeneficiaryId: mpBen.Id, RatioBps: 10000}})
	require.NoError(t, err)
	choice, err = model.SelectSettlementRuleBookmarkTx(db, seller.Id, modelName, provider, time.Now().Unix())
	require.NoError(t, err)
	require.NotNil(t, choice)
	assert.Equal(t, 3, choice.Specificity)
}

func TestFrozenRuleSnapshotNotReselectedByDifferentProvider(t *testing.T) {
	db, seller, user := setupBillingOperationTestDB(t)
	centerA := createRevenueTenant(t, db, "centerA-immutable", model.TenantTypeComputeCenter)
	centerB := createRevenueTenant(t, db, "centerB-immutable", model.TenantTypeComputeCenter)
	distributor := createRevenueTenant(t, db, "dist-immutable", model.TenantTypeDistributor)

	modelName := "test-model"
	require.NoError(t, db.Create(&model.TenantModelSource{TenantId: seller.Id, ModelName: modelName, ProviderTenantId: centerA.Id, Status: model.TenantModelSourceActive}).Error)
	require.NoError(t, db.Create(&model.TenantModelSource{TenantId: seller.Id, ModelName: modelName, ProviderTenantId: centerB.Id, Status: model.TenantModelSourceActive}).Error)

	providerA := centerA.Id
	providerB := centerB.Id
	dist := distributor.Id
	platform := seller.Id
	_, ruleA := seedRevenueScopeRule(t, db, seller.Id, centerA.Id, &modelName, model.TenantSettlementScopeModelProvider, 3, []revenueRuleBeneficiarySpec{
		{Type: model.TenantSettlementBeneficiaryComputeCenter, TenantID: &providerA, RatioBps: 6000},
		{Type: model.TenantSettlementBeneficiaryDistributor, TenantID: &dist, RatioBps: 2000},
		{Type: model.TenantSettlementBeneficiaryPlatform, TenantID: &platform, RatioBps: 2000},
	})
	_, ruleB := seedRevenueScopeRule(t, db, seller.Id, centerB.Id, &modelName, model.TenantSettlementScopeModelProvider, 3, []revenueRuleBeneficiarySpec{
		{Type: model.TenantSettlementBeneficiaryComputeCenter, TenantID: &providerB, RatioBps: 7000},
		{Type: model.TenantSettlementBeneficiaryDistributor, TenantID: &dist, RatioBps: 1000},
		{Type: model.TenantSettlementBeneficiaryPlatform, TenantID: &platform, RatioBps: 2000},
	})
	creditTestWallet(t, seller.Id, user.Id, model.WalletLotSourceCustomerPaid, "paid:freeze-immutable", 1, 1000)

	info := revenueRelayInfo(seller.Id, user.Id, centerB.Id, 100)
	info.OperationId = "op:freeze-immutable"
	info.BillingMaxChargeQuota = int64Ptr(100)
	op, _, err := StartBillingOperation(info, 100)
	require.NoError(t, err)

	_, freezeErr := PrepareBillingOperationWithProvider(op.OperationId, 80, "", centerB.Id)
	require.NoError(t, freezeErr)
	stored, err := model.FindBillingOperation(op.OperationId)
	require.NoError(t, err)
	firstSnapshot, err := model.DecodeSettlementRuleSnapshot(stored.RuleSnapshot)
	require.NoError(t, err)
	require.NotNil(t, firstSnapshot)
	assert.Equal(t, ruleB.Id, firstSnapshot.RuleId)
	assert.Equal(t, centerB.Id, firstSnapshot.ProviderTenantId)

	// A retry or recovery path supplying a different provider must reuse the
	// already frozen snapshot instead of reselecting provider A's rule.
	secondSnapshot, err := FreezeSettlementRuleAtFinalProviderTx(db, stored, centerA.Id, stored.CreatedAt)
	require.NoError(t, err)
	require.NotNil(t, secondSnapshot)
	assert.Equal(t, ruleB.Id, secondSnapshot.RuleId)
	assert.NotEqual(t, ruleA.Id, secondSnapshot.RuleId)
	assert.Equal(t, centerB.Id, secondSnapshot.ProviderTenantId)
	assert.Len(t, secondSnapshot.Items, 3)
	assert.Equal(t, 7000, secondSnapshot.Items[0].RatioBps)

	again, err := PrepareBillingOperationWithProvider(op.OperationId, 75, "", centerA.Id)
	require.NoError(t, err)
	assert.Equal(t, model.BillingOperationStatusSettling, again.Status)
	require.NoError(t, db.Where("operation_id = ?", op.OperationId).First(&stored).Error)
	persisted, err := model.DecodeSettlementRuleSnapshot(stored.RuleSnapshot)
	require.NoError(t, err)
	assert.Equal(t, ruleB.Id, persisted.RuleId)
	assert.Equal(t, centerB.Id, persisted.ProviderTenantId)
}

func TestRetrySwitchProviderFinalizesProjectionAndEntries(t *testing.T) {
	db, seller, user := setupBillingOperationTestDB(t)
	centerA := createRevenueTenant(t, db, "switch-center-a", model.TenantTypeComputeCenter)
	centerB := createRevenueTenant(t, db, "switch-center-b", model.TenantTypeComputeCenter)
	distributor := createRevenueTenant(t, db, "switch-dist", model.TenantTypeDistributor)

	modelName := "test-model"
	for _, center := range []*model.Tenant{centerA, centerB} {
		require.NoError(t, db.Create(&model.TenantModelSource{
			TenantId: seller.Id, ModelName: modelName, ProviderTenantId: center.Id,
			Status: model.TenantModelSourceActive,
		}).Error)
	}
	providerA, providerB := centerA.Id, centerB.Id
	dist := distributor.Id
	platform := seller.Id
	seedRevenueScopeRule(t, db, seller.Id, centerA.Id, &modelName, model.TenantSettlementScopeModelProvider, 3, []revenueRuleBeneficiarySpec{
		{Type: model.TenantSettlementBeneficiaryComputeCenter, TenantID: &providerA, RatioBps: 6000},
		{Type: model.TenantSettlementBeneficiaryDistributor, TenantID: &dist, RatioBps: 2000},
		{Type: model.TenantSettlementBeneficiaryPlatform, TenantID: &platform, RatioBps: 2000},
	})
	seedRevenueScopeRule(t, db, seller.Id, centerB.Id, &modelName, model.TenantSettlementScopeModelProvider, 3, []revenueRuleBeneficiarySpec{
		{Type: model.TenantSettlementBeneficiaryComputeCenter, TenantID: &providerB, RatioBps: 7000},
		{Type: model.TenantSettlementBeneficiaryDistributor, TenantID: &dist, RatioBps: 1000},
		{Type: model.TenantSettlementBeneficiaryPlatform, TenantID: &platform, RatioBps: 2000},
	})
	creditTestWallet(t, seller.Id, user.Id, model.WalletLotSourceManualCompensation, "comp:switch", 0, 50)
	creditTestWallet(t, seller.Id, user.Id, model.WalletLotSourceCustomerPaid, "paid:switch", 1, 65)

	info := revenueRelayInfo(seller.Id, user.Id, centerA.Id, 100)
	info.OperationId = "op:switch-e2e"
	op, _, err := StartBillingOperation(info, 100)
	require.NoError(t, err)
	require.NotNil(t, op.ProviderTenantId)
	require.Equal(t, centerA.Id, *op.ProviderTenantId)

	// Retry routing selects center B before the terminal snapshot is frozen.
	prepared, freezeErr := PrepareBillingOperationWithProvider(op.OperationId, 120, "", centerB.Id)
	require.NoError(t, freezeErr)
	require.NotNil(t, prepared.ProviderTenantId)
	assert.Equal(t, centerB.Id, *prepared.ProviderTenantId)

	stored, err := model.FindBillingOperation(op.OperationId)
	require.NoError(t, err)
	require.NotNil(t, stored.ProviderTenantId)
	assert.Equal(t, centerB.Id, *stored.ProviderTenantId)
	snapshot, err := model.DecodeSettlementRuleSnapshot(stored.RuleSnapshot)
	require.NoError(t, err)
	assert.Equal(t, centerB.Id, snapshot.ProviderTenantId)
	require.Len(t, snapshot.Items, 3)
	ratioByBeneficiary := map[int64]int{}
	var centerBeneficiary int64
	for _, item := range snapshot.Items {
		ratioByBeneficiary[item.BeneficiaryId] = item.RatioBps
		if item.BeneficiaryType == model.TenantSettlementBeneficiaryComputeCenter {
			centerBeneficiary = item.BeneficiaryId
		}
	}
	require.NotZero(t, centerBeneficiary)
	assert.Equal(t, 7000, ratioByBeneficiary[centerBeneficiary])

	// Once frozen, a later provider hint must not rewrite provider or snapshot.
	again, err := PrepareBillingOperationWithProvider(op.OperationId, 120, "", centerA.Id)
	require.NoError(t, err)
	require.NotNil(t, again.ProviderTenantId)
	assert.Equal(t, centerB.Id, *again.ProviderTenantId)

	finalized, err := FinalizeBillingOperation(op.OperationId)
	require.NoError(t, err)
	require.Equal(t, model.BillingOperationStatusFinalized, finalized.Status)
	assert.EqualValues(t, 5, finalized.FundingGapQuota)
	assert.EqualValues(t, 65, finalized.CommissionableActualQuota)

	events := listRevenueEvents(t, op.OperationId)
	require.Len(t, events, 1)
	assert.Equal(t, centerB.Id, events[0].ProviderTenantId)
	assert.EqualValues(t, 120, events[0].Amount)
	assert.EqualValues(t, 65, events[0].CommissionableAmount)

	shares := listRevenueShares(t, events[0].Id)
	require.Len(t, shares, 3)
	var shareTotal, centerShare int64
	for _, share := range shares {
		assert.Equal(t, ratioByBeneficiary[share.BeneficiaryId], share.RatioBps)
		shareTotal += share.PayableMicroMinor
		if share.BeneficiaryId == centerBeneficiary {
			centerShare = share.PayableMicroMinor
		}
	}
	assert.EqualValues(t, microForQuota(65), shareTotal)
	assert.EqualValues(t, microForQuota(65)*7000/10000, centerShare)

	entries := listProviderEntries(t, op.OperationId)
	require.Len(t, entries, 1)
	comp := entries[0]
	assert.Equal(t, model.ProviderEntryTypeCompensationCost, comp.EntryType)
	assert.Equal(t, centerB.Id, comp.ProviderTenantId)
	assert.Equal(t, centerBeneficiary, comp.BeneficiaryId)
	assert.Equal(t, 7000, comp.RatioBps)
	assert.EqualValues(t, microForQuota(50)*7000/10000, comp.AmountMicroMinor)

	// Debt recovery after finalization must also belong to center B and must
	// not create a second consumption event.
	_, err = CreditWalletWithLot(model.CreditWalletLotRequest{
		TenantId: seller.Id, UserId: user.Id,
		SourceType: model.WalletLotSourceCustomerPaid, SourceKey: "paid:switch:repay",
		RefType: "topup", RefId: 99, NetCollectedMinor: 1, IssuedQuota: 5, RepayDebt: true,
	})
	require.NoError(t, err)
	entries = listProviderEntries(t, op.OperationId)
	require.Len(t, entries, 2)
	recovery := entries[1]
	assert.Equal(t, model.ProviderEntryTypeDebtRecovery, recovery.EntryType)
	assert.Equal(t, centerB.Id, recovery.ProviderTenantId)
	assert.Equal(t, centerBeneficiary, recovery.BeneficiaryId)
	assert.EqualValues(t, microForQuota(5), recovery.AmountMicroMinor)
	assert.Len(t, listRevenueEvents(t, op.OperationId), 1)
}
