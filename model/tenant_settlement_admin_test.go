package model

import (
	"fmt"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupSettlementAdminTestDB(t *testing.T) (*gorm.DB, *Tenant, *Tenant, *Tenant) {
	t.Helper()
	prevDB := DB
	prevType := common.MainDatabaseType()

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)

	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	DB = db
	require.NoError(t, db.AutoMigrate(
		&Tenant{},
		&TenantSettlementScope{},
		&TenantSettlementRule{},
		&TenantSettlementBeneficiary{},
		&TenantSettlementRuleItem{},
		&TenantModel{},
		&TenantModelSource{},
		&Model{},
		&BillingOperation{},
		&RevenueEvent{},
	))

	platform := &Tenant{Code: "platform", Type: TenantTypePlatform, Name: "Platform", Status: TenantStatusEnabled}
	dist := &Tenant{Code: "dist-1", Type: TenantTypeDistributor, Name: "Distributor 1", Status: TenantStatusEnabled}
	center := &Tenant{Code: "center-1", Type: TenantTypeComputeCenter, Name: "Center 1", Status: TenantStatusEnabled}
	require.NoError(t, db.Create(platform).Error)
	require.NoError(t, db.Create(dist).Error)
	require.NoError(t, db.Create(center).Error)
	require.NoError(t, db.Create(&Model{ModelName: "Coria3.6", Status: 1}).Error)

	t.Cleanup(func() {
		DB = prevDB
		common.SetMainDatabaseType(prevType)
		_ = sqlDB.Close()
	})
	return db, platform, dist, center
}

func TestExclusiveSettlementRulePublishVersionAndDisableCoverage(t *testing.T) {
	db, _, dist, center := setupSettlementAdminTestDB(t)

	// 1. Beneficiary backfill runs on the explicit initialization/migration path,
	// then options list returns enabled providers and active beneficiaries.
	require.NoError(t, EnsureTenantBeneficiaries())
	opts, err := GetSettlementRuleOptions(dist.Id)
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(opts.Providers), 3)
	require.GreaterOrEqual(t, len(opts.Beneficiaries), 3)

	var platformB, centerB int64
	for _, b := range opts.Beneficiaries {
		if b.Code == "platform" {
			platformB = b.Id
		}
		if b.Code == center.Code {
			centerB = b.Id
		}
	}
	require.Positive(t, platformB)
	require.Positive(t, centerB)

	// 2. Reject ratio != 10000 and invalid beneficiary.
	_, err = PublishExclusiveSettlementRule(dist.Id, PublishExclusiveSettlementRuleInput{
		ProviderTenantID: center.Id,
		ModelName:        "Coria3.6",
		Items: []ExclusiveSettlementRuleItemInput{
			{BeneficiaryID: platformB, RatioBps: 5000},
		},
	})
	require.ErrorIs(t, err, ErrSettlementRuleInvalid)

	_, err = PublishExclusiveSettlementRule(dist.Id, PublishExclusiveSettlementRuleInput{
		ProviderTenantID: center.Id,
		ModelName:        "Coria3.6",
		Items: []ExclusiveSettlementRuleItemInput{
			{BeneficiaryID: 999999, RatioBps: 10000},
		},
	})
	require.ErrorIs(t, err, ErrSettlementRuleInvalid)

	// 3. Publish v1 (immediately effective), then publish v2 (closes v1 valid_to atomically).
	v1, err := PublishExclusiveSettlementRule(dist.Id, PublishExclusiveSettlementRuleInput{
		ProviderTenantID: center.Id,
		ModelName:        "Coria3.6",
		Items: []ExclusiveSettlementRuleItemInput{
			{BeneficiaryID: platformB, RatioBps: 3000},
			{BeneficiaryID: centerB, RatioBps: 7000},
		},
	})
	require.NoError(t, err)
	require.NotNil(t, v1.CurrentRule)
	assert.EqualValues(t, 1, v1.CurrentRule.Rule.Version)
	assert.Nil(t, v1.CurrentRule.Rule.ValidTo)

	v2, err := PublishExclusiveSettlementRule(dist.Id, PublishExclusiveSettlementRuleInput{
		ProviderTenantID: center.Id,
		ModelName:        "Coria3.6",
		Items: []ExclusiveSettlementRuleItemInput{
			{BeneficiaryID: platformB, RatioBps: 2000},
			{BeneficiaryID: centerB, RatioBps: 8000},
		},
	})
	require.NoError(t, err)
	require.Len(t, v2.History, 2)
	assert.EqualValues(t, 2, v2.History[0].Rule.Version)
	assert.NotNil(t, v2.History[1].Rule.ValidTo, "v1 must be closed at v2.ValidFrom")
	assert.EqualValues(t, v2.History[0].Rule.ValidFrom, *v2.History[1].Rule.ValidTo)

	// 4. Active external provider model source blocks disabling the exclusive rule and lists affected model.
	require.NoError(t, db.Create(&TenantModelSource{
		TenantId:         dist.Id,
		ModelName:        "Coria3.6",
		ProviderTenantId: center.Id,
		Status:           "active",
	}).Error)

	_, err = DisableExclusiveSettlementRule(dist.Id, v2.Scope.Id)
	var covErr *SettlementRuleCoverageError
	require.ErrorAs(t, err, &covErr)
	assert.Equal(t, []string{"Coria3.6"}, covErr.AffectedModels)

	// Scope remains active after rolled-back disable.
	listResp, err := ListTenantSettlementRules(dist.Id)
	require.NoError(t, err)
	require.Len(t, listResp.ExclusiveRules, 1)
	assert.Equal(t, TenantSettlementScopeStatusActive, listResp.ExclusiveRules[0].Scope.Status)

	// 5. Removing active model source allows atomic disable.
	require.NoError(t, db.Where("tenant_id = ? AND model_name = ?", dist.Id, "Coria3.6").Delete(&TenantModelSource{}).Error)
	disabled, err := DisableExclusiveSettlementRule(dist.Id, v2.Scope.Id)
	require.NoError(t, err)
	assert.Equal(t, "disabled", disabled.Scope.Status)
}

func TestEnsureTenantBeneficiariesBackfillsNullTenantOnly(t *testing.T) {
	db, platform, dist, center := setupSettlementAdminTestDB(t)

	nullOwner := &TenantSettlementBeneficiary{
		Type:   TenantTypeDistributor,
		Code:   dist.Code,
		Status: TenantSettlementBeneficiaryActive,
	}
	require.NoError(t, db.Create(nullOwner).Error)
	require.Nil(t, nullOwner.TenantId)

	preservedTenantID := platform.Id
	preserved := &TenantSettlementBeneficiary{
		Type:     TenantTypeComputeCenter,
		Code:     center.Code,
		TenantId: &preservedTenantID,
		Status:   TenantSettlementBeneficiaryActive,
	}
	require.NoError(t, db.Create(preserved).Error)

	require.NoError(t, EnsureTenantBeneficiaries())
	require.NoError(t, EnsureTenantBeneficiaries())

	var backfilled TenantSettlementBeneficiary
	require.NoError(t, db.First(&backfilled, "id = ?", nullOwner.Id).Error)
	require.NotNil(t, backfilled.TenantId)
	assert.EqualValues(t, dist.Id, *backfilled.TenantId)
	assert.Equal(t, TenantSettlementBeneficiaryActive, backfilled.Status)

	var preservedAfter TenantSettlementBeneficiary
	require.NoError(t, db.First(&preservedAfter, "id = ?", preserved.Id).Error)
	require.NotNil(t, preservedAfter.TenantId)
	assert.EqualValues(t, platform.Id, *preservedAfter.TenantId, "existing non-null tenant ownership must not be overwritten")

	var created TenantSettlementBeneficiary
	require.NoError(t, db.First(&created, "code = ?", "platform").Error)
	require.NotNil(t, created.TenantId)
	assert.EqualValues(t, platform.Id, *created.TenantId)
	assert.Equal(t, TenantSettlementBeneficiaryActive, created.Status)

	var count int64
	require.NoError(t, db.Model(&TenantSettlementBeneficiary{}).Count(&count).Error)
	assert.EqualValues(t, 3, count, "repeated ensure must be idempotent")
}
