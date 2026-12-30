package model

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type platformInitFixture struct {
	db *gorm.DB
}

func setupPlatformInitTest(t *testing.T) *platformInitFixture {
	t.Helper()
	directory := t.TempDir()
	dsn := filepath.Join(directory, "phase01.db") + "?_txlock=immediate&_pragma=busy_timeout(5000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(8)
	require.NoError(t, db.AutoMigrate(
		&Tenant{}, &TenantDomain{}, &TenantMember{}, &TenantOwnerInvitation{}, &TenantSetting{},
		&EnterpriseProfile{}, &UserVerification{}, &TenantSettlementScope{}, &TenantSettlementRule{},
		&TenantSettlementBeneficiary{}, &TenantSettlementRuleItem{}, &User{}, &Token{},
		&UserSession{}, &UserAccessToken{},
		&ExternalIdentityClaim{}, &UserOAuthBinding{}, &AuthFlow{}, &TwoFA{}, &TwoFABackupCode{}, &Setup{}, &Option{}, &SystemTask{},
	))

	oldDB, oldLogDB := DB, LOG_DB
	oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
	oldTenantID := GetPlatformTenantId()
	DB, LOG_DB = db, db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	platformTenantId.Store(0)
	t.Cleanup(func() {
		DB, LOG_DB = oldDB, oldLogDB
		common.SetDatabaseTypes(oldMain, oldLog)
		platformTenantId.Store(oldTenantID)
		require.NoError(t, sqlDB.Close())
	})
	return &platformInitFixture{db: db}
}

func TestVersionGateRejects(t *testing.T) {
	probeErr := errors.New("probe unavailable")
	for _, tc := range []struct {
		name          string
		kind          common.DatabaseType
		version       string
		compatibility bool
		probeErr      error
		want          string
	}{
		{"low postgres", common.DatabaseTypePostgreSQL, "15.8", false, nil, "16 or newer"},
		{"non postgres production", common.DatabaseTypeMySQL, "8.4.3", false, nil, "production requires PostgreSQL"},
		{"sqlite production", common.DatabaseTypeSQLite, "3.46.1", false, nil, "production requires PostgreSQL"},
		{"low mysql compatibility", common.DatabaseTypeMySQL, "8.0.36", true, nil, "8.4 LTS"},
		{"probe failure", common.DatabaseTypePostgreSQL, "", false, probeErr, "probe failed"},
		{"invalid version", common.DatabaseTypePostgreSQL, "unknown", false, nil, "probe failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := validateDatabaseVersionValue(tc.kind, tc.version, tc.compatibility, tc.probeErr)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
		})
	}
	require.NoError(t, validateDatabaseVersionValue(common.DatabaseTypePostgreSQL, "16.3", false, nil))
	require.NoError(t, validateDatabaseVersionValue(common.DatabaseTypeMySQL, "8.4.3", true, nil))
	require.NoError(t, validateDatabaseVersionValue(common.DatabaseTypeSQLite, "3.46.1", true, nil))
}

func TestInitPlatformIdempotent(t *testing.T) {
	fixture := setupPlatformInitTest(t)
	require.NoError(t, InitPlatformData())
	require.NoError(t, InitPlatformData())

	for model, table := range map[any]string{
		&Tenant{}: "platform tenant", &User{}: "root", &TenantDomain{}: "domains",
		&TenantSettlementBeneficiary{}: "beneficiary", &TenantSettlementScope{}: "scope",
		&TenantSettlementRule{}: "rule", &TenantSettlementRuleItem{}: "rule item",
	} {
		var count int64
		require.NoError(t, fixture.db.Model(model).Count(&count).Error, table)
		if table == "domains" || table == "root" {
			assert.Zero(t, count, table)
		} else {
			assert.EqualValues(t, 1, count, table)
		}
	}
	var item TenantSettlementRuleItem
	require.NoError(t, fixture.db.First(&item).Error)
	assert.Equal(t, 10000, item.RatioBps)
	var currency Option
	require.NoError(t, fixture.db.Where(commonKeyCol+" = ?", "general_setting.quota_display_type").First(&currency).Error)
	assert.Equal(t, operation_setting.QuotaDisplayTypeCNY, currency.Value)
	var exchangeRate Option
	require.NoError(t, fixture.db.Where(commonKeyCol+" = ?", "USDExchangeRate").First(&exchangeRate).Error)
	assert.Equal(t, "1", exchangeRate.Value)

	// Simulate a fresh process loading the persisted options. CNY is the native
	// display unit for a new deployment, so 500000 quota must be exactly ¥1.
	savedConfigs := config.GlobalConfig.ExportAllConfigs()
	oldExchangeRate := operation_setting.USDExchangeRate
	common.OptionMapRWMutex.Lock()
	oldOptions := common.OptionMap
	common.OptionMap = make(map[string]string)
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(savedConfigs))
		operation_setting.USDExchangeRate = oldExchangeRate
		common.OptionMapRWMutex.Lock()
		common.OptionMap = oldOptions
		common.OptionMapRWMutex.Unlock()
	})
	require.NoError(t, LoadOptionsFromDatabase())
	assert.Equal(t, operation_setting.QuotaDisplayTypeCNY, operation_setting.GetQuotaDisplayType())
	assert.Equal(t, 1.0, operation_setting.USDExchangeRate)
	assert.Equal(t, 1.0, float64(common.QuotaPerUnit)/float64(common.QuotaPerUnit)*operation_setting.GetUsdToCurrencyRate(operation_setting.USDExchangeRate))
}

func TestInitPlatformRejectsCorruptedDefaultRule(t *testing.T) {
	setupPlatformInitTest(t)
	require.NoError(t, InitPlatformData())
	require.NoError(t, DB.Model(&TenantSettlementRuleItem{}).Where("1 = 1").Update("ratio_bps", 9000).Error)
	err := InitPlatformData()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "100%")
	require.NoError(t, DB.Model(&TenantSettlementRuleItem{}).Where("1 = 1").Update("ratio_bps", 10000).Error)
	require.NoError(t, InitPlatformData())
}

func TestConcurrentFirstStartup(t *testing.T) {
	fixture := setupPlatformInitTest(t)
	var wait sync.WaitGroup
	errorsByNode := make([]error, 2)
	for i := range 2 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			errorsByNode[i] = InitPlatformData()
		}()
	}
	wait.Wait()
	for _, err := range errorsByNode {
		require.NoError(t, err)
	}
	var tenantCount, rootCount, domainCount int64
	require.NoError(t, fixture.db.Model(&Tenant{}).Count(&tenantCount).Error)
	require.NoError(t, fixture.db.Model(&User{}).Count(&rootCount).Error)
	require.NoError(t, fixture.db.Model(&TenantDomain{}).Count(&domainCount).Error)
	assert.EqualValues(t, 1, tenantCount)
	assert.Zero(t, rootCount)
	assert.Zero(t, domainCount)
}

func TestInitDBHelperProcess(t *testing.T) {
	if os.Getenv("PHASE01_INITDB_HELPER") != "1" {
		return
	}
	common.IsMasterNode = true
	common.RedisEnabled = false
	if dsn := os.Getenv("PHASE01_SQLITE_DSN"); dsn != "" {
		common.SQLitePath = dsn
	}
	if err := InitDB(); err != nil {
		fmt.Fprintf(os.Stderr, "InitDB failed: %v\n", err)
		os.Exit(2)
	}
	os.Exit(0)
}

func TestInitDBFreshDatabaseOmitsRetiredRedemptionTables(t *testing.T) {
	dsn := filepath.Join(t.TempDir(), "fresh.db") + "?_pragma=busy_timeout(10000)&_txlock=immediate"
	command := exec.Command(os.Args[0], "-test.run=^TestInitDBHelperProcess$")
	command.Env = append(os.Environ(),
		"PHASE01_INITDB_HELPER=1", "PHASE01_SQLITE_DSN="+dsn,
		"SQL_DSN=local", "LOG_SQL_DSN=", "DATABASE_COMPATIBILITY_MODE=true",
	)
	output, err := command.CombinedOutput()
	require.NoError(t, err, "InitDB helper output:\n%s", string(output))

	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	assert.True(t, db.Migrator().HasTable("users"))
	assert.True(t, db.Migrator().HasTable("top_ups"))
	assert.False(t, db.Migrator().HasTable("redemptions"))
	assert.False(t, db.Migrator().HasTable("merchant_prepaid_orders"))
}

func TestConcurrentEmptyDatabaseInitDBAcrossProcesses(t *testing.T) {
	cases := []struct{ name, dsn, sqliteDSN string }{{name: "sqlite", dsn: "local", sqliteDSN: filepath.Join(t.TempDir(), "empty.db") + "?_pragma=busy_timeout(30000)&_pragma=journal_mode(WAL)&_txlock=immediate"}}
	if dsn := os.Getenv("PHASE01_TEST_POSTGRES_DSN"); dsn != "" {
		cases = append(cases, struct{ name, dsn, sqliteDSN string }{"postgres", dsn, ""})
	}
	if dsn := os.Getenv("PHASE01_TEST_MYSQL_DSN"); dsn != "" {
		cases = append(cases, struct{ name, dsn, sqliteDSN string }{"mysql", dsn, ""})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			baseEnv := append(os.Environ(),
				"PHASE01_INITDB_HELPER=1", "PHASE01_SQLITE_DSN="+tc.sqliteDSN,
				"SQL_DSN="+tc.dsn, "LOG_SQL_DSN=", "DATABASE_COMPATIBILITY_MODE=true",
			)
			commands := []*exec.Cmd{
				exec.Command(os.Args[0], "-test.run=^TestInitDBHelperProcess$"),
				exec.Command(os.Args[0], "-test.run=^TestInitDBHelperProcess$"),
			}
			outputs := make([]bytes.Buffer, len(commands))
			for i, command := range commands {
				command.Env = baseEnv
				command.Stdout, command.Stderr = &outputs[i], &outputs[i]
				require.NoError(t, command.Start())
			}
			for i, command := range commands {
				err := command.Wait()
				require.NoError(t, err, "process %d output:\n%s", i, outputs[i].String())
			}
		})
	}
}

func TestActiveDomainIdUnique(t *testing.T) {
	setupPlatformInitTest(t)
	require.NoError(t, InitPlatformData())
	platform, err := loadPlatformTenant()
	require.NoError(t, err)
	assert.Nil(t, platform.ActiveDomainId)
	assert.Nil(t, platform.ActiveApiDomainId)
	site, api := int64(11), int64(12)
	platform.ActiveDomainId, platform.ActiveApiDomainId = &site, &api
	require.NoError(t, DB.Save(platform).Error)
	other := Tenant{Code: "other", Type: TenantTypeDistributor, Name: "Other", Status: TenantStatusEnabled, ActiveDomainId: platform.ActiveDomainId}
	require.Error(t, DB.Create(&other).Error)
	other.ActiveDomainId = nil
	other.ActiveApiDomainId = platform.ActiveApiDomainId
	require.Error(t, DB.Create(&other).Error)
}

func TestUserTenantConstraints(t *testing.T) {
	setupPlatformInitTest(t)
	require.NoError(t, InitPlatformData())
	other := Tenant{Code: "other", Type: TenantTypeDistributor, Name: "Other", Status: TenantStatusEnabled}
	require.NoError(t, DB.Create(&other).Error)
	email := "Person@Test.invalid"
	first := User{TenantId: GetPlatformTenantId(), Username: "same-user", Password: "hash", Email: email, AffCode: "first"}
	require.NoError(t, DB.Create(&first).Error)
	duplicate := User{TenantId: first.TenantId, Username: "same-user", Password: "hash", AffCode: "duplicate-name"}
	require.Error(t, DB.Create(&duplicate).Error)
	duplicate = User{TenantId: first.TenantId, Username: "other-user", Password: "hash", Email: "person@test.INVALID", AffCode: "duplicate-email"}
	require.Error(t, DB.Create(&duplicate).Error)
	crossTenant := User{TenantId: other.Id, Username: "same-user", Password: "hash", Email: email, AffCode: "cross-tenant"}
	require.NoError(t, DB.Create(&crossTenant).Error)
	for i := range 2 {
		user := User{TenantId: other.Id, Username: fmt.Sprintf("no-email-%d", i), Password: "hash", AffCode: fmt.Sprintf("no-email-%d", i)}
		require.NoError(t, DB.Create(&user).Error)
		assert.Nil(t, user.NormalizedEmail)
	}

	mismatchedBinding := UserOAuthBinding{TenantId: GetPlatformTenantId(), UserId: crossTenant.Id, ProviderId: 19, ProviderUserId: "cross-user"}
	require.ErrorIs(t, CreateUserOAuthBinding(&mismatchedBinding), ErrTenantOwnershipMismatch)
	require.ErrorIs(t, ClaimExternalIdentityWithTx(DB, GetPlatformTenantId(), "review", "cross-user", crossTenant.Id), ErrTenantOwnershipMismatch)
	require.ErrorIs(t, DB.Create(&TenantMember{TenantId: GetPlatformTenantId(), UserId: crossTenant.Id, Role: "member"}).Error, ErrTenantOwnershipMismatch)
	mismatchedToken := Token{TenantId: GetPlatformTenantId(), UserId: crossTenant.Id, Key: "mismatched-token", Name: "mismatch"}
	require.ErrorIs(t, mismatchedToken.Insert(), ErrTenantOwnershipMismatch)

	validOtherToken := Token{TenantId: other.Id, UserId: crossTenant.Id, Key: "other-tenant-token", Name: "other", Status: common.TokenStatusEnabled, ExpiredTime: -1, RemainQuota: 1}
	require.NoError(t, validOtherToken.Insert())
	// Stage 02: a key is valid for its owner's tenant; the request entry tenant
	// is enforced by middleware instead of restricting keys to the platform.
	_, err := ValidateUserToken(validOtherToken.Key)
	assert.NoError(t, err)

	validBinding := UserOAuthBinding{TenantId: other.Id, UserId: crossTenant.Id, ProviderId: 20, ProviderUserId: "legacy-mismatch"}
	require.NoError(t, DB.Create(&validBinding).Error)
	require.NoError(t, DB.Model(&UserOAuthBinding{}).Where("id = ?", validBinding.Id).UpdateColumn("tenant_id", GetPlatformTenantId()).Error)
	_, err = GetUserByOAuthBinding(GetPlatformTenantId(), 20, "legacy-mismatch")
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
}

func TestConcurrentSetup(t *testing.T) {
	oldOptions := common.OptionMap
	oldSelf, oldDemo := operation_setting.SelfUseModeEnabled, operation_setting.DemoSiteEnabled
	common.OptionMap = make(map[string]string)
	t.Cleanup(func() {
		common.OptionMap = oldOptions
		operation_setting.SelfUseModeEnabled = oldSelf
		operation_setting.DemoSiteEnabled = oldDemo
	})
	setupPlatformInitTest(t)
	require.NoError(t, InitPlatformData())
	state, err := ReadSetupState()
	require.NoError(t, err)
	require.False(t, state.Status)
	var wg sync.WaitGroup
	results := make([]error, 2)
	for i := range results {
		wg.Go(func() { results[i] = CompleteSetup(fmt.Sprintf("admin%d", i), "Correct-Horse-123!", false, false) })
	}
	wg.Wait()
	require.NotEqual(t, results[0] == nil, results[1] == nil)
	require.NoError(t, InitPlatformData())
	state, err = ReadSetupState()
	require.NoError(t, err)
	require.True(t, state.Status && state.RootInit)
	require.ErrorIs(t, CompleteSetup("another", "Correct-Horse-123!", true, false), ErrSetupComplete)
	var users []User
	require.NoError(t, DB.Find(&users).Error)
	require.Len(t, users, 1)
	assert.Equal(t, GetPlatformTenantId(), users[0].TenantId)
	assert.Zero(t, users[0].Quota)
	assert.Equal(t, common.RoleRootUser, users[0].Role)
	assert.True(t, common.ValidatePasswordAndHash("Correct-Horse-123!", users[0].Password))
}

func TestPlatformDomainPointersOnAllNodes(t *testing.T) {
	setupPlatformInitTest(t)
	require.NoError(t, InitPlatformData())
	tenant, err := loadPlatformTenant()
	require.NoError(t, err)
	now := common.GetTimestamp()
	site := TenantDomain{TenantId: &tenant.Id, Host: "site.test", Status: TenantDomainStatusActive, Purpose: TenantDomainPurposeSite, DomainVerifiedAt: &now}
	api := TenantDomain{TenantId: &tenant.Id, Host: "api.test", Status: TenantDomainStatusActive, Purpose: TenantDomainPurposeAPI, DomainVerifiedAt: &now}
	require.NoError(t, DB.Create(&site).Error)
	require.NoError(t, DB.Create(&api).Error)
	missing := api.Id + 100
	for _, tc := range []struct {
		name      string
		site, api *int64
		change    map[string]any
		valid     bool
	}{
		{"empty", nil, nil, nil, true},
		{"valid", &site.Id, &api.Id, nil, true},
		{"site only", &site.Id, nil, nil, false},
		{"API only", nil, &api.Id, nil, false},
		{"swapped", &api.Id, &site.Id, nil, false},
		{"same", &site.Id, &site.Id, nil, false},
		{"dangling", &site.Id, &missing, nil, false},
		{"unverified", &site.Id, &api.Id, map[string]any{"domain_verified_at": nil}, false},
		{"other tenant", &site.Id, &api.Id, map[string]any{"tenant_id": tenant.Id + 1}, false},
		{"retired", &site.Id, &api.Id, map[string]any{"status": TenantDomainStatusRetired}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.NoError(t, DB.Model(&Tenant{}).Where("id = ?", tenant.Id).Updates(map[string]any{"active_domain_id": tc.site, "active_api_domain_id": tc.api}).Error)
			if tc.change != nil {
				require.NoError(t, DB.Model(&TenantDomain{}).Where("id = ?", api.Id).Updates(tc.change).Error)
				t.Cleanup(func() { require.NoError(t, DB.Save(&api).Error) })
			}
			for _, master := range []bool{false, true} {
				platformTenantId.Store(0)
				var err error
				if master {
					err = InitPlatformData()
				} else {
					_, err = loadPlatformTenant()
				}
				if tc.valid {
					require.NoError(t, err)
					require.Equal(t, tenant.Id, GetPlatformTenantId())
				} else {
					require.Error(t, err)
					require.Zero(t, GetPlatformTenantId())
				}
			}
		})
	}
}
