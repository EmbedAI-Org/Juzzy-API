package model

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/glebarez/sqlite"
	"github.com/pquerna/otp/totp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type platformInitFixture struct {
	token string
	db    *gorm.DB
}

func setupPlatformInitTest(t *testing.T) *platformInitFixture {
	t.Helper()
	random := make([]byte, 32)
	_, err := rand.Read(random)
	require.NoError(t, err)
	token := hex.EncodeToString(random)
	directory := t.TempDir()
	tokenPath := filepath.Join(directory, "root-token")
	require.NoError(t, os.WriteFile(tokenPath, []byte(token), 0o600))

	t.Setenv(databaseCompatibilityModeEnv, "true")
	t.Setenv("PLATFORM_SITE_HOST", "site.test")
	t.Setenv("PLATFORM_API_HOST", "api.test")
	t.Setenv("PLATFORM_SITE_ORIGIN", "https://site.test")
	t.Setenv("PLATFORM_API_ORIGIN", "https://api.test")
	t.Setenv("ROOT_EMAIL", "Root@Test.invalid")
	t.Setenv(rootBootstrapTokenFileEnv, tokenPath)

	dsn := filepath.Join(directory, "phase01.db") + "?_txlock=immediate&_pragma=busy_timeout(5000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(8)
	require.NoError(t, db.AutoMigrate(
		&Tenant{}, &TenantDomain{}, &TenantMember{}, &TenantOwnerInvitation{}, &TenantSetting{},
		&EnterpriseProfile{}, &UserVerification{}, &TenantSettlementScope{}, &TenantSettlementRule{},
		&TenantSettlementBeneficiary{}, &TenantSettlementRuleItem{}, &RootBootstrapToken{}, &User{}, &Token{},
		&ExternalIdentityClaim{}, &UserOAuthBinding{}, &AuthFlow{}, &TwoFA{}, &TwoFABackupCode{}, &Setup{}, &Option{},
	))

	oldDB, oldLogDB := DB, LOG_DB
	oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
	oldTenantID := GetPlatformTenantId()
	oldSite, oldAPI := GetPlatformSiteOrigin(), GetPlatformAPIOrigin()
	DB, LOG_DB = db, db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	platformTenantId.Store(0)
	t.Cleanup(func() {
		DB, LOG_DB = oldDB, oldLogDB
		common.SetDatabaseTypes(oldMain, oldLog)
		platformTenantId.Store(oldTenantID)
		platformSiteOrigin.Store(oldSite)
		platformAPIOrigin.Store(oldAPI)
		require.NoError(t, sqlDB.Close())
	})
	return &platformInitFixture{token: token, db: db}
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
	require.NoError(t, os.Remove(os.Getenv(rootBootstrapTokenFileEnv)))
	require.NoError(t, InitPlatformData())

	for model, table := range map[any]string{
		&Tenant{}: "platform tenant", &User{}: "root", &TenantDomain{}: "domains",
		&TenantSettlementBeneficiary{}: "beneficiary", &TenantSettlementScope{}: "scope",
		&TenantSettlementRule{}: "rule", &TenantSettlementRuleItem{}: "rule item",
	} {
		var count int64
		require.NoError(t, fixture.db.Model(model).Count(&count).Error, table)
		if table == "domains" {
			assert.EqualValues(t, 2, count, table)
		} else {
			assert.EqualValues(t, 1, count, table)
		}
	}
	var root User
	require.NoError(t, fixture.db.Where("username = ?", "root").First(&root).Error)
	assert.Equal(t, common.UserStatusDisabled, root.Status)
	assert.Zero(t, root.Quota)
	assert.Empty(t, root.Password)
	assert.Equal(t, GetPlatformTenantId(), root.TenantId)
	assert.Equal(t, "root@test.invalid", *root.NormalizedEmail)
	assert.Equal(t, UserAccountTypePersonal, root.AccountType)
	assert.Equal(t, UserVerificationStatusUnverified, root.VerificationStatus)

	tenant, err := loadPlatformTenant()
	require.NoError(t, err)
	assert.NotEqual(t, *tenant.ActiveDomainId, *tenant.ActiveApiDomainId)
	assert.Equal(t, "https://site.test", GetPlatformSiteOrigin())
	assert.Equal(t, "https://api.test", GetPlatformAPIOrigin())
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
	assert.EqualValues(t, 1, rootCount)
	assert.EqualValues(t, 2, domainCount)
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
			tokenPath := filepath.Join(t.TempDir(), "root-token")
			random := make([]byte, 32)
			_, err := rand.Read(random)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(tokenPath, []byte(hex.EncodeToString(random)), 0o600))
			baseEnv := append(os.Environ(),
				"PHASE01_INITDB_HELPER=1", "PHASE01_SQLITE_DSN="+tc.sqliteDSN,
				"SQL_DSN="+tc.dsn, "LOG_SQL_DSN=", "DATABASE_COMPATIBILITY_MODE=true",
				"PLATFORM_SITE_HOST=site.test", "PLATFORM_API_HOST=api.test",
				"PLATFORM_SITE_ORIGIN=https://site.test", "PLATFORM_API_ORIGIN=https://api.test",
				"ROOT_EMAIL=root@test.invalid", "ROOT_BOOTSTRAP_TOKEN_FILE="+tokenPath,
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
	other := Tenant{Code: "other", Type: TenantTypeDistributor, Name: "Other", Status: TenantStatusEnabled, ActiveDomainId: platform.ActiveDomainId}
	require.Error(t, DB.Create(&other).Error)
	other.ActiveDomainId = nil
	other.ActiveApiDomainId = platform.ActiveApiDomainId
	require.Error(t, DB.Create(&other).Error)
}

func TestLoadPlatformTenantRejectsInvalidPointers(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*Tenant, *TenantDomain)
	}{
		{"missing site", func(tenant *Tenant, _ *TenantDomain) { tenant.ActiveDomainId = nil }},
		{"missing api", func(tenant *Tenant, _ *TenantDomain) { tenant.ActiveApiDomainId = nil }},
		{"same pointers", func(tenant *Tenant, _ *TenantDomain) { tenant.ActiveApiDomainId = tenant.ActiveDomainId }},
		{"wrong purpose", func(tenant *Tenant, domain *TenantDomain) { domain.Purpose = TenantDomainPurposeAPI }},
		{"retired", func(_ *Tenant, domain *TenantDomain) { domain.Status = TenantDomainStatusRetired }},
		{"cross tenant", func(_ *Tenant, domain *TenantDomain) { other := int64(domain.Id + 100); domain.TenantId = &other }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupPlatformInitTest(t)
			require.NoError(t, InitPlatformData())
			tenant, err := loadPlatformTenant()
			require.NoError(t, err)
			var domain TenantDomain
			require.NoError(t, DB.First(&domain, *tenant.ActiveDomainId).Error)
			tc.mutate(tenant, &domain)
			require.NoError(t, DB.Save(tenant).Error)
			require.NoError(t, DB.Save(&domain).Error)
			_, err = loadPlatformTenant()
			require.Error(t, err)
		})
	}
}

func TestInitPlatformRejectsInvalidExistingPointers(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*Tenant, *TenantDomain, *TenantDomain)
	}{
		{"missing site", func(tenant *Tenant, _ *TenantDomain, _ *TenantDomain) { tenant.ActiveDomainId = nil }},
		{"missing api", func(tenant *Tenant, _ *TenantDomain, _ *TenantDomain) { tenant.ActiveApiDomainId = nil }},
		{"both missing", func(tenant *Tenant, _ *TenantDomain, _ *TenantDomain) {
			tenant.ActiveDomainId, tenant.ActiveApiDomainId = nil, nil
		}},
		{"same pointers", func(tenant *Tenant, site *TenantDomain, _ *TenantDomain) { tenant.ActiveApiDomainId = &site.Id }},
		{"swapped", func(tenant *Tenant, site *TenantDomain, api *TenantDomain) {
			tenant.ActiveDomainId, tenant.ActiveApiDomainId = &api.Id, &site.Id
		}},
		{"dangling", func(tenant *Tenant, _ *TenantDomain, api *TenantDomain) {
			invalid := api.Id + 100
			tenant.ActiveDomainId = &invalid
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupPlatformInitTest(t)
			require.NoError(t, InitPlatformData())
			tenant, err := loadPlatformTenant()
			require.NoError(t, err)
			var site, api TenantDomain
			require.NoError(t, DB.First(&site, *tenant.ActiveDomainId).Error)
			require.NoError(t, DB.First(&api, *tenant.ActiveApiDomainId).Error)
			tc.mutate(tenant, &site, &api)
			require.NoError(t, DB.Save(tenant).Error)
			expectedSite, expectedAPI := tenant.ActiveDomainId, tenant.ActiveApiDomainId
			require.Error(t, InitPlatformData())
			require.NoError(t, DB.First(tenant, tenant.Id).Error)
			assert.Equal(t, expectedSite, tenant.ActiveDomainId)
			assert.Equal(t, expectedAPI, tenant.ActiveApiDomainId)
		})
	}
}

func TestPlatformHostCanonicalizesHTTPSDefaultPort(t *testing.T) {
	host, err := normalizePlatformHost("SITE.TEST:443")
	require.NoError(t, err)
	assert.Equal(t, "site.test", host)
	origin, err := normalizePlatformOrigin("https://site.test:443", host)
	require.NoError(t, err)
	assert.Equal(t, "https://site.test", origin)
	other, err := normalizePlatformHost("site.test:444")
	require.NoError(t, err)
	assert.NotEqual(t, host, other)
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
	_, err := ValidateUserToken(validOtherToken.Key)
	assert.ErrorIs(t, err, ErrTokenInvalid)

	validBinding := UserOAuthBinding{TenantId: other.Id, UserId: crossTenant.Id, ProviderId: 20, ProviderUserId: "legacy-mismatch"}
	require.NoError(t, DB.Create(&validBinding).Error)
	require.NoError(t, DB.Model(&UserOAuthBinding{}).Where("id = ?", validBinding.Id).UpdateColumn("tenant_id", GetPlatformTenantId()).Error)
	_, err = GetUserByOAuthBinding(GetPlatformTenantId(), 20, "legacy-mismatch")
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
}

func TestRootBootstrapActivation(t *testing.T) {
	fixture := setupPlatformInitTest(t)
	require.NoError(t, InitPlatformData())
	var sqlLogs bytes.Buffer
	previousDebug := common.DebugEnabled
	common.DebugEnabled = true
	t.Cleanup(func() { common.DebugEnabled = previousDebug })
	DB = DB.Session(&gorm.Session{Logger: newGormLogger(&sqlLogs)}).Debug()
	claim, err := ClaimRootBootstrap(fixture.token)
	require.NoError(t, err)
	assert.NotEmpty(t, claim.SessionToken)
	assert.NotEmpty(t, claim.CSRFToken)
	_, err = ClaimRootBootstrap(fixture.token)
	assert.ErrorIs(t, err, ErrRootBootstrapInvalid)

	_, err = EnrollRootBootstrap(claim.SessionToken, "wrong-csrf", "Correct-Horse-123!")
	assert.ErrorIs(t, err, ErrRootBootstrapInvalid)
	enrollment, err := EnrollRootBootstrap(claim.SessionToken, claim.CSRFToken, "Correct-Horse-123!")
	require.NoError(t, err)
	assert.NotEmpty(t, enrollment.Secret)
	assert.NotEmpty(t, enrollment.BackupCodes)
	var root User
	require.NoError(t, DB.Where("username = ?", "root").First(&root).Error)
	assert.Equal(t, common.UserStatusDisabled, root.Status)

	err = ActivateRootBootstrap(claim.SessionToken, claim.CSRFToken, enrollment.FlowToken, "000000")
	assert.ErrorIs(t, err, ErrRootBootstrapCodeInvalid)
	code, err := totp.GenerateCode(enrollment.Secret, time.Now())
	require.NoError(t, err)
	require.NoError(t, ActivateRootBootstrap(claim.SessionToken, claim.CSRFToken, enrollment.FlowToken, code))
	require.NoError(t, DB.First(&root, root.Id).Error)
	assert.Equal(t, common.UserStatusEnabled, root.Status)
	assert.True(t, common.ValidatePasswordAndHash("Correct-Horse-123!", root.Password))
	assert.NotContains(t, root.Password, "Correct-Horse-123!")
	enabled, err := IsTwoFAEnabled(root.Id)
	require.NoError(t, err)
	assert.True(t, enabled)
	assert.NotNil(t, GetSetup())
	assert.ErrorIs(t, ActivateRootBootstrap(claim.SessionToken, claim.CSRFToken, enrollment.FlowToken, code), ErrRootBootstrapInvalid)

	passwordHash, authVersion := root.Password, root.AuthVersion
	require.NoError(t, os.Remove(os.Getenv(rootBootstrapTokenFileEnv)))
	require.NoError(t, InitPlatformData())
	require.NoError(t, DB.First(&root, root.Id).Error)
	assert.Equal(t, passwordHash, root.Password)
	assert.Equal(t, authVersion, root.AuthVersion)
	enabled, err = IsTwoFAEnabled(root.Id)
	require.NoError(t, err)
	assert.True(t, enabled)
	var activatedBootstrap RootBootstrapToken
	require.NoError(t, DB.First(&activatedBootstrap).Error)
	require.NoError(t, os.WriteFile(os.Getenv(rootBootstrapTokenFileEnv), []byte(strings.Repeat("01", 32)), 0o600))
	require.Error(t, ReissueRootBootstrapFromFile())
	var unchangedBootstrap RootBootstrapToken
	require.NoError(t, DB.First(&unchangedBootstrap, activatedBootstrap.Id).Error)
	assert.Equal(t, activatedBootstrap.TokenHash, unchangedBootstrap.TokenHash)
	assert.Equal(t, activatedBootstrap.Version, unchangedBootstrap.Version)
	logOutput := sqlLogs.String()
	for _, secret := range []string{
		fixture.token, claim.SessionToken, claim.CSRFToken, enrollment.FlowToken,
		enrollment.Secret, enrollment.QRCodeData, root.Password, "Correct-Horse-123!",
	} {
		require.NotEmpty(t, secret)
		assert.NotContains(t, logOutput, secret)
	}
}

func TestRootBootstrapConcurrentClaim(t *testing.T) {
	fixture := setupPlatformInitTest(t)
	require.NoError(t, InitPlatformData())
	start := make(chan struct{})
	claims := make([]*RootBootstrapClaim, 2)
	errs := make([]error, 2)
	var wait sync.WaitGroup
	for i := range 2 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			claims[i], errs[i] = ClaimRootBootstrap(fixture.token)
		}()
	}
	close(start)
	wait.Wait()
	succeeded := 0
	for i := range 2 {
		if errs[i] == nil {
			succeeded++
			assert.NotNil(t, claims[i])
		} else {
			assert.ErrorIs(t, errs[i], ErrRootBootstrapInvalid)
		}
	}
	assert.Equal(t, 1, succeeded)
}

func TestRootBootstrapRejectsMissingKeyAndExpiry(t *testing.T) {
	fixture := setupPlatformInitTest(t)
	require.NoError(t, os.Remove(os.Getenv(rootBootstrapTokenFileEnv)))
	err := InitPlatformData()
	require.Error(t, err)
	assert.Contains(t, err.Error(), rootBootstrapTokenFileEnv)

	fixture = setupPlatformInitTest(t)
	require.NoError(t, InitPlatformData())
	require.NoError(t, DB.Model(&RootBootstrapToken{}).Where("1 = 1").Update("expires_at", time.Now().Add(-time.Second).Unix()).Error)
	_, err = ClaimRootBootstrap(fixture.token)
	assert.ErrorIs(t, err, ErrRootBootstrapInvalid)
}

func TestRootBootstrapReissueRevokesExpiredTokenAndSessions(t *testing.T) {
	fixture := setupPlatformInitTest(t)
	require.NoError(t, InitPlatformData())
	oldClaim, err := ClaimRootBootstrap(fixture.token)
	require.NoError(t, err)
	_, err = EnrollRootBootstrap(oldClaim.SessionToken, oldClaim.CSRFToken, "Old-Bootstrap-Password-123!")
	require.NoError(t, err)
	var before RootBootstrapToken
	require.NoError(t, DB.First(&before).Error)
	require.NoError(t, DB.Model(&RootBootstrapToken{}).Where("id = ?", before.Id).Update("expires_at", time.Now().Add(-time.Second).Unix()).Error)

	// Reissuing the same secret must not extend its lifetime.
	require.Error(t, ReissueRootBootstrapFromFile())
	newRandom := make([]byte, 32)
	_, err = rand.Read(newRandom)
	require.NoError(t, err)
	newToken := hex.EncodeToString(newRandom)
	require.NoError(t, os.WriteFile(os.Getenv(rootBootstrapTokenFileEnv), []byte(newToken), 0o600))
	require.NoError(t, ReissueRootBootstrapFromFile())

	var after RootBootstrapToken
	require.NoError(t, DB.First(&after, before.Id).Error)
	assert.Equal(t, before.Version+1, after.Version)
	assert.Equal(t, RootBootstrapStatusPending, after.Status)
	assert.NotEqual(t, before.TokenHash, after.TokenHash)
	assert.Greater(t, after.ExpiresAt, time.Now().Unix())
	assert.Nil(t, after.ClaimedAt)
	var pendingFactors int64
	require.NoError(t, DB.Model(&TwoFA{}).Where("user_id = ?", before.UserId).Count(&pendingFactors).Error)
	assert.Zero(t, pendingFactors)

	_, err = ClaimRootBootstrap(fixture.token)
	assert.ErrorIs(t, err, ErrRootBootstrapInvalid)
	_, err = EnrollRootBootstrap(oldClaim.SessionToken, oldClaim.CSRFToken, "Another-Password-123!")
	assert.ErrorIs(t, err, ErrRootBootstrapInvalid)
	newClaim, err := ClaimRootBootstrap(newToken)
	require.NoError(t, err)
	_, err = EnrollRootBootstrap(newClaim.SessionToken, newClaim.CSRFToken, "New-Bootstrap-Password-123!")
	require.NoError(t, err)
}

func TestRootBootstrapTokenFileValidation(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content string
		mode    os.FileMode
	}{
		{"short", "abc", 0o600},
		{"group readable", strings.Repeat("01", 32), 0o640},
		{"invalid encoding", strings.Repeat("x", 64), 0o600},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "token")
			require.NoError(t, os.WriteFile(path, []byte(tc.content), tc.mode))
			_, err := readRootBootstrapToken(path)
			require.Error(t, err)
		})
	}
}
