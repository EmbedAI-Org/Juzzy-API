package model

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func openSettlementRulesMatrixDB(t *testing.T, dialect, dsn string) *gorm.DB {
	t.Helper()
	var driver gorm.Dialector
	switch dialect {
	case "sqlite":
		driver = sqlite.Open(filepath.Join(t.TempDir(), "settlement-rules.db") + "?_pragma=busy_timeout(10000)")
	case "mysql":
		driver = mysql.Open(dsn)
	case "postgres":
		driver = postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true})
	default:
		t.Fatalf("unsupported dialect %s", dialect)
	}
	db, err := gorm.Open(driver, &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	if dialect == "sqlite" {
		sqlDB.SetMaxOpenConns(1)
	} else {
		sqlDB.SetMaxOpenConns(4)
	}
	prevDB := DB
	prevType := common.MainDatabaseType()
	DB = db
	common.SetMainDatabaseType(common.DatabaseType(dialect))
	require.NoError(t, db.AutoMigrate(
		&Tenant{},
		&TenantSettlementScope{},
		&TenantSettlementRule{},
		&TenantSettlementBeneficiary{},
		&TenantSettlementRuleItem{},
		&TenantModel{},
		&TenantModelSource{},
		&Model{},
	))
	t.Cleanup(func() {
		DB = prevDB
		common.SetMainDatabaseType(prevType)
		_ = db.Migrator().DropTable(
			&TenantSettlementRuleItem{},
			&TenantSettlementRule{},
			&TenantSettlementScope{},
			&TenantSettlementBeneficiary{},
			&TenantModelSource{},
			&TenantModel{},
			&Model{},
			&Tenant{},
		)
		_ = sqlDB.Close()
	})
	return db
}

func forEachSettlementRulesDialect(t *testing.T, fn func(t *testing.T, db *gorm.DB)) {
	t.Helper()
	for _, dialect := range []struct{ kind, env string }{
		{"sqlite", ""},
		{"mysql", "TEST_MYSQL_DSN"},
		{"postgres", "TEST_POSTGRES_DSN"},
	} {
		t.Run(dialect.kind, func(t *testing.T) {
			dsn := ""
			if dialect.env != "" {
				dsn = os.Getenv(dialect.env)
				if dsn == "" {
					t.Skip("set " + dialect.env + " to run this database")
				}
			}
			db := openSettlementRulesMatrixDB(t, dialect.kind, dsn)
			fn(t, db)
		})
	}
}

func settlementSnapshotRatios(snapshot *SettlementRuleSnapshot) map[int64]int {
	ratios := make(map[int64]int, len(snapshot.Items))
	for _, item := range snapshot.Items {
		ratios[item.BeneficiaryId] = item.RatioBps
	}
	return ratios
}

func seedSettlementRuleTestTenants(t *testing.T, db *gorm.DB) (*Tenant, *Tenant, *Tenant, *Tenant) {
	t.Helper()
	platform := &Tenant{Code: "platform", Type: TenantTypePlatform, Name: "Platform", Status: TenantStatusEnabled}
	dist := &Tenant{Code: "dist-1", Type: TenantTypeDistributor, Name: "Distributor 1", Status: TenantStatusEnabled}
	center := &Tenant{Code: "center-1", Type: TenantTypeComputeCenter, Name: "Center 1", Status: TenantStatusEnabled}
	otherDist := &Tenant{Code: "dist-2", Type: TenantTypeDistributor, Name: "Distributor 2", Status: TenantStatusEnabled}
	require.NoError(t, db.Create(platform).Error)
	require.NoError(t, db.Create(dist).Error)
	require.NoError(t, db.Create(center).Error)
	require.NoError(t, db.Create(otherDist).Error)
	require.NoError(t, db.Create(&Model{ModelName: "Coria3.6", Status: 1}).Error)
	require.NoError(t, EnsureTenantBeneficiaries())
	return platform, dist, center, otherDist
}

func beneficiaryByCode(t *testing.T, db *gorm.DB, code string) TenantSettlementBeneficiary {
	t.Helper()
	var beneficiary TenantSettlementBeneficiary
	require.NoError(t, db.Where("code = ?", code).First(&beneficiary).Error)
	return beneficiary
}

func TestDefaultSettlementRuleVersioningPreservesFrozenBookmark(t *testing.T) {
	forEachSettlementRulesDialect(t, func(t *testing.T, db *gorm.DB) {
		_, dist, _, _ := seedSettlementRuleTestTenants(t, db)
		platformB := beneficiaryByCode(t, db, "platform")
		distB := beneficiaryByCode(t, db, "dist-1")

		v1, err := UpsertDefaultSettlementRule(dist.Id, UpsertSettlementRuleInput{
			Items: []SettlementRuleItemInput{
				{BeneficiaryID: platformB.Id, RatioBps: 3000},
				{BeneficiaryID: distB.Id, RatioBps: 7000},
			},
		})
		require.NoError(t, err)
		require.NotNil(t, v1.Rule)
		assert.EqualValues(t, 1, v1.Rule.Version)
		assert.Nil(t, v1.Rule.ValidTo)

		at := v1.Rule.ValidFrom
		var bookmark *SettlementRuleBookmark
		var firstSnapshot *SettlementRuleSnapshot
		require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
			var err error
			bookmark, err = SelectSettlementRuleBookmarkTx(tx, dist.Id, "Coria3.6", dist.Id, at)
			if err != nil {
				return err
			}
			firstSnapshot, err = LoadSettlementRuleSnapshotTx(tx, bookmark, at)
			return err
		}))
		require.NotNil(t, bookmark)
		assert.Equal(t, v1.Rule.Id, bookmark.RuleId)
		assert.EqualValues(t, 1, bookmark.Version)
		require.NotNil(t, firstSnapshot)
		assert.Equal(t, map[int64]int{
			platformB.Id: 3000,
			distB.Id:     7000,
		}, settlementSnapshotRatios(firstSnapshot))

		// A second save in the same second must create version 2 with a
		// strictly later valid_from and leave version 1 untouched.
		v2, err := UpsertDefaultSettlementRule(dist.Id, UpsertSettlementRuleInput{
			Items: []SettlementRuleItemInput{
				{BeneficiaryID: platformB.Id, RatioBps: 5000},
				{BeneficiaryID: distB.Id, RatioBps: 5000},
			},
		})
		require.NoError(t, err)
		require.NotNil(t, v2.Rule)
		assert.EqualValues(t, 2, v2.Rule.Version)
		assert.Greater(t, v2.Rule.ValidFrom, v1.Rule.ValidFrom)

		var storedV1 TenantSettlementRule
		require.NoError(t, db.First(&storedV1, v1.Rule.Id).Error)
		assert.EqualValues(t, 1, storedV1.Version, "closing the old rule must not rewrite its version")
		require.NotNil(t, storedV1.ValidTo)
		assert.EqualValues(t, v2.Rule.ValidFrom, *storedV1.ValidTo)

		list, err := ListTenantSettlementRules(dist.Id)
		require.NoError(t, err)
		require.NotNil(t, list.DefaultRule)
		require.Len(t, list.DefaultRule.History, 2)
		assert.EqualValues(t, 2, list.DefaultRule.History[0].Rule.Version)
		assert.EqualValues(t, 1, list.DefaultRule.History[1].Rule.Version)
		assert.Equal(t, v2.Rule.ValidFrom, *list.DefaultRule.History[1].Rule.ValidTo)

		// The old bookmark must still freeze version 1 with its original ratios.
		var frozenOld *SettlementRuleSnapshot
		require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
			var err error
			frozenOld, err = LoadSettlementRuleSnapshotTx(tx, bookmark, at)
			return err
		}))
		require.NotNil(t, frozenOld)
		assert.Equal(t, v1.Rule.Id, frozenOld.RuleId)
		assert.EqualValues(t, 1, frozenOld.Version)
		assert.Equal(t, map[int64]int{
			platformB.Id: 3000,
			distB.Id:     7000,
		}, settlementSnapshotRatios(frozenOld))

		// A third immediate save increments deterministically without duplicate versions.
		v3, err := UpsertDefaultSettlementRule(dist.Id, UpsertSettlementRuleInput{
			Items: []SettlementRuleItemInput{
				{BeneficiaryID: platformB.Id, RatioBps: 6000},
				{BeneficiaryID: distB.Id, RatioBps: 4000},
			},
		})
		require.NoError(t, err)
		assert.EqualValues(t, 3, v3.Rule.Version)
		assert.Greater(t, v3.Rule.ValidFrom, v2.Rule.ValidFrom)

		list, err = ListTenantSettlementRules(dist.Id)
		require.NoError(t, err)
		require.Len(t, list.DefaultRule.History, 3)
		assert.Equal(t, []int64{3, 2, 1}, []int64{
			list.DefaultRule.History[0].Rule.Version,
			list.DefaultRule.History[1].Rule.Version,
			list.DefaultRule.History[2].Rule.Version,
		})
	})
}

func TestExclusiveSettlementRuleIdentitySameSecondAndModelCatalog(t *testing.T) {
	forEachSettlementRulesDialect(t, func(t *testing.T, db *gorm.DB) {
		platform, dist, center, otherDist := seedSettlementRuleTestTenants(t, db)
		platformB := beneficiaryByCode(t, db, "platform")
		centerB := beneficiaryByCode(t, db, "center-1")

		v1, err := PublishExclusiveSettlementRule(dist.Id, PublishExclusiveSettlementRuleInput{
			ProviderTenantID: center.Id,
			ModelName:        "Coria3.6",
			Items: []ExclusiveSettlementRuleItemInput{
				{BeneficiaryID: platformB.Id, RatioBps: 3000},
				{BeneficiaryID: centerB.Id, RatioBps: 7000},
			},
		})
		require.NoError(t, err)
		require.NotNil(t, v1.CurrentRule)
		assert.EqualValues(t, 1, v1.CurrentRule.Rule.Version)

		at := v1.CurrentRule.Rule.ValidFrom
		var bookmark *SettlementRuleBookmark
		require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
			var err error
			bookmark, err = SelectSettlementRuleBookmarkTx(tx, dist.Id, "Coria3.6", center.Id, at)
			return err
		}))
		require.NotNil(t, bookmark)
		assert.Equal(t, v1.CurrentRule.Rule.Id, bookmark.RuleId)
		assert.EqualValues(t, 1, bookmark.Version)

		// Immediate same-second publish keeps interval continuity and version order.
		v2, err := PublishExclusiveSettlementRule(dist.Id, PublishExclusiveSettlementRuleInput{
			ProviderTenantID: center.Id,
			ModelName:        "Coria3.6",
			Items: []ExclusiveSettlementRuleItemInput{
				{BeneficiaryID: platformB.Id, RatioBps: 4000},
				{BeneficiaryID: centerB.Id, RatioBps: 6000},
			},
		})
		require.NoError(t, err)
		require.NotNil(t, v2.CurrentRule)
		assert.Equal(t, v1.Scope.Id, v2.Scope.Id)
		assert.EqualValues(t, 2, v2.CurrentRule.Rule.Version)
		assert.Greater(t, v2.CurrentRule.Rule.ValidFrom, at)
		require.Len(t, v2.History, 2)
		assert.EqualValues(t, 2, v2.History[0].Rule.Version)
		assert.EqualValues(t, 1, v2.History[1].Rule.Version)
		require.NotNil(t, v2.History[1].Rule.ValidTo)
		assert.EqualValues(t, v2.CurrentRule.Rule.ValidFrom, *v2.History[1].Rule.ValidTo)
		assert.EqualValues(t, 1, v2.History[1].Rule.Version)

		// Editing an existing scope must supply its pinned identity.
		v3, err := PublishExclusiveSettlementRule(dist.Id, PublishExclusiveSettlementRuleInput{
			ScopeID:          v2.Scope.Id,
			ProviderTenantID: center.Id,
			ModelName:        "Coria3.6",
			Items: []ExclusiveSettlementRuleItemInput{
				{BeneficiaryID: platformB.Id, RatioBps: 5000},
				{BeneficiaryID: centerB.Id, RatioBps: 5000},
			},
		})
		require.NoError(t, err)
		assert.Equal(t, v2.Scope.Id, v3.Scope.Id)
		assert.EqualValues(t, 3, v3.CurrentRule.Rule.Version)
		require.Len(t, v3.History, 3)
		assert.EqualValues(t, 3, v3.History[0].Rule.Version)

		// Changing provider or model while editing the same scope is rejected.
		_, err = PublishExclusiveSettlementRule(dist.Id, PublishExclusiveSettlementRuleInput{
			ScopeID:          v3.Scope.Id,
			ProviderTenantID: platform.Id,
			ModelName:        "Coria3.6",
			Items: []ExclusiveSettlementRuleItemInput{
				{BeneficiaryID: platformB.Id, RatioBps: 5000},
				{BeneficiaryID: centerB.Id, RatioBps: 5000},
			},
		})
		require.ErrorIs(t, err, ErrSettlementRuleScopeIdentityLocked)

		_, err = PublishExclusiveSettlementRule(dist.Id, PublishExclusiveSettlementRuleInput{
			ScopeID:          v3.Scope.Id,
			ProviderTenantID: center.Id,
			ModelName:        "",
			Items: []ExclusiveSettlementRuleItemInput{
				{BeneficiaryID: platformB.Id, RatioBps: 5000},
				{BeneficiaryID: centerB.Id, RatioBps: 5000},
			},
		})
		require.ErrorIs(t, err, ErrSettlementRuleScopeIdentityLocked)

		// A scope id from another tenant cannot be addressed.
		_, err = PublishExclusiveSettlementRule(otherDist.Id, PublishExclusiveSettlementRuleInput{
			ScopeID:          v3.Scope.Id,
			ProviderTenantID: center.Id,
			ModelName:        "Coria3.6",
			Items: []ExclusiveSettlementRuleItemInput{
				{BeneficiaryID: platformB.Id, RatioBps: 5000},
				{BeneficiaryID: centerB.Id, RatioBps: 5000},
			},
		})
		require.ErrorIs(t, err, ErrSettlementRuleScopeNotFound)

		// Model name length and catalog validation.
		_, err = PublishExclusiveSettlementRule(dist.Id, PublishExclusiveSettlementRuleInput{
			ProviderTenantID: center.Id,
			ModelName:        strings.Repeat("m", 129),
			Items: []ExclusiveSettlementRuleItemInput{
				{BeneficiaryID: platformB.Id, RatioBps: 5000},
				{BeneficiaryID: centerB.Id, RatioBps: 5000},
			},
		})
		require.ErrorIs(t, err, ErrSettlementRuleInvalid)

		_, err = PublishExclusiveSettlementRule(dist.Id, PublishExclusiveSettlementRuleInput{
			ProviderTenantID: center.Id,
			ModelName:        "MissingModel",
			Items: []ExclusiveSettlementRuleItemInput{
				{BeneficiaryID: platformB.Id, RatioBps: 5000},
				{BeneficiaryID: centerB.Id, RatioBps: 5000},
			},
		})
		require.ErrorIs(t, err, ErrSettlementRuleInvalid)

		// The old bookmark still freezes version 1 with its original ratios.
		var frozenOld *SettlementRuleSnapshot
		require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
			var err error
			frozenOld, err = LoadSettlementRuleSnapshotTx(tx, bookmark, at)
			return err
		}))
		require.NotNil(t, frozenOld)
		assert.EqualValues(t, 1, frozenOld.Version)
		assert.Equal(t, map[int64]int{
			platformB.Id: 3000,
			centerB.Id:   7000,
		}, settlementSnapshotRatios(frozenOld))

		// Base list view returns deterministic history ordering.
		list, err := ListTenantSettlementRules(dist.Id)
		require.NoError(t, err)
		require.Len(t, list.ExclusiveRules, 1)
		require.Len(t, list.ExclusiveRules[0].History, 3)
		assert.Equal(t, []int64{3, 2, 1}, []int64{
			list.ExclusiveRules[0].History[0].Rule.Version,
			list.ExclusiveRules[0].History[1].Rule.Version,
			list.ExclusiveRules[0].History[2].Rule.Version,
		})
	})
}

func TestSettlementRuleOptionsIsReadOnlyAndEnsureBackfills(t *testing.T) {
	db, _, dist, _ := setupSettlementAdminTestDB(t)
	db = db.Session(&gorm.Session{})
	var before int64
	require.NoError(t, DB.Model(&TenantSettlementBeneficiary{}).Count(&before).Error)
	require.Zero(t, before)

	opts, err := GetSettlementRuleOptions(dist.Id)
	require.NoError(t, err)
	assert.Empty(t, opts.Beneficiaries)

	var afterRead int64
	require.NoError(t, DB.Model(&TenantSettlementBeneficiary{}).Count(&afterRead).Error)
	assert.Zero(t, afterRead, "options endpoint must not write beneficiaries")

	require.NoError(t, EnsureTenantBeneficiaries())
	var afterEnsure int64
	require.NoError(t, DB.Model(&TenantSettlementBeneficiary{}).Count(&afterEnsure).Error)
	assert.GreaterOrEqual(t, afterEnsure, int64(3))

	opts, err = GetSettlementRuleOptions(dist.Id)
	require.NoError(t, err)
	assert.NotEmpty(t, opts.Beneficiaries)
}
