package model

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	databaseCompatibilityModeEnv = "DATABASE_COMPATIBILITY_MODE"
)

var platformTenantId atomic.Int64

func GetPlatformTenantId() int64 {
	return platformTenantId.Load()
}

func ResolvePlatformTenantId() int64 {
	if tenantID := GetPlatformTenantId(); tenantID > 0 {
		return tenantID
	}
	if DB == nil {
		return 0
	}
	var tenant Tenant
	if err := DB.Where("type = ? AND status = ?", TenantTypePlatform, TenantStatusEnabled).First(&tenant).Error; err != nil {
		return 0
	}
	return tenant.Id
}

func applyTenantScope(query *gorm.DB, tenantID int64) *gorm.DB {
	if tenantID > 0 {
		return query.Where("tenant_id = ?", tenantID)
	}
	return applyPlatformTenantScope(query)
}

func applyPlatformTenantScope(query *gorm.DB) *gorm.DB {
	if tenantID := GetPlatformTenantId(); tenantID > 0 {
		return query.Where("tenant_id = ?", tenantID)
	}
	subquery := query.Session(&gorm.Session{NewDB: true}).Model(&Tenant{}).Select("id").
		Where("type = ? AND status = ?", TenantTypePlatform, TenantStatusEnabled)
	return query.Where("tenant_id IN (?)", subquery)
}

func validateDatabaseVersion() error {
	return validateDatabaseVersionForDB(DB, common.MainDatabaseType())
}

func validateDatabaseVersionForDB(db *gorm.DB, dbType common.DatabaseType) error {
	if db == nil {
		return fmt.Errorf("database version probe failed: nil database")
	}
	var version string
	var err error
	switch dbType {
	case common.DatabaseTypePostgreSQL:
		err = db.Raw("SHOW server_version").Scan(&version).Error
	case common.DatabaseTypeMySQL:
		err = db.Raw("SELECT VERSION()").Scan(&version).Error
	case common.DatabaseTypeSQLite:
		err = db.Raw("SELECT sqlite_version()").Scan(&version).Error
	default:
		return fmt.Errorf("unsupported primary database type %q", dbType)
	}
	return validateDatabaseVersionValue(dbType, version, common.GetEnvOrDefaultBool(databaseCompatibilityModeEnv, false), err)
}

func validateDatabaseVersionValue(dbType common.DatabaseType, version string, compatibility bool, probeErr error) error {
	if probeErr != nil {
		return fmt.Errorf("database version probe failed: %w", probeErr)
	}
	major, minor, err := parseDatabaseVersion(version)
	if err != nil {
		return fmt.Errorf("database version probe failed: %w", err)
	}
	if !compatibility && dbType != common.DatabaseTypePostgreSQL {
		return fmt.Errorf("production requires PostgreSQL 16 or newer; got %s", dbType)
	}
	switch dbType {
	case common.DatabaseTypePostgreSQL:
		if major < 16 {
			return fmt.Errorf("PostgreSQL 16 or newer is required; got %s", version)
		}
	case common.DatabaseTypeMySQL:
		if !compatibility {
			return fmt.Errorf("MySQL is only allowed in database compatibility mode")
		}
		if major < 8 || (major == 8 && minor < 4) {
			return fmt.Errorf("MySQL 8.4 LTS or newer is required; got %s", version)
		}
	case common.DatabaseTypeSQLite:
		if !compatibility {
			return fmt.Errorf("SQLite is only allowed in database compatibility mode")
		}
	default:
		return fmt.Errorf("unsupported primary database type %q", dbType)
	}
	return nil
}

func parseDatabaseVersion(version string) (int, int, error) {
	version = strings.TrimSpace(version)
	if version == "" {
		return 0, 0, errors.New("empty database version")
	}
	parts := strings.Split(version, ".")
	if len(parts) < 2 {
		return 0, 0, fmt.Errorf("invalid database version %q", version)
	}
	major, err := strconv.Atoi(parts[0])
	if err != nil {
		return 0, 0, fmt.Errorf("invalid database version %q", version)
	}
	minorText := parts[1]
	for i, r := range minorText {
		if r < '0' || r > '9' {
			minorText = minorText[:i]
			break
		}
	}
	if minorText == "" {
		return 0, 0, fmt.Errorf("invalid database version %q", version)
	}
	minor, err := strconv.Atoi(minorText)
	if err != nil {
		return 0, 0, fmt.Errorf("invalid database version %q", version)
	}
	return major, minor, nil
}

func InitPlatformData() error {
	err := DB.Transaction(func(tx *gorm.DB) error {
		tenant, err := initPlatformTenant(tx)
		if err != nil {
			return err
		}
		if err := lockForUpdate(tx).First(tenant, tenant.Id).Error; err != nil {
			return err
		}
		if tenant.Status != TenantStatusEnabled {
			return errors.New("platform tenant is not enabled")
		}
		if err := initPlatformBeneficiaryAndRule(tx, tenant.Id); err != nil {
			return err
		}
		if err := ensureTenantBeneficiariesTx(tx); err != nil {
			return err
		}
		if err := initPlatformCurrency(tx); err != nil {
			return err
		}
		return backfillLegacyChannelProviderTenants(tx, tenant.Id)
	})
	if err != nil {
		return err
	}
	_, err = loadPlatformTenant()
	return err
}

// backfillLegacyChannelProviderTenants assigns channels created before
// provider ownership existed (provider_tenant_id = 0) to the platform tenant
// so existing platform channels keep routing after the schema upgrade. New
// channels always receive an explicit provider and are never reset here.
func backfillLegacyChannelProviderTenants(tx *gorm.DB, platformTenantID int64) error {
	if tx == nil || platformTenantID <= 0 || tx.Migrator() == nil {
		return nil
	}
	if !tx.Migrator().HasTable(&Channel{}) || !tx.Migrator().HasColumn(&Channel{}, "provider_tenant_id") {
		return nil
	}
	return tx.Session(&gorm.Session{SkipHooks: true}).
		Model(&Channel{}).
		Where("provider_tenant_id = ?", 0).
		Update("provider_tenant_id", platformTenantID).Error
}

func initPlatformTenant(tx *gorm.DB) (*Tenant, error) {
	var tenant Tenant
	err := tx.Where("code = ?", "platform").First(&tenant).Error
	if err == nil {
		if tenant.Type != TenantTypePlatform {
			return nil, errors.New("platform tenant code is occupied by another tenant type")
		}
		// Existing state is never classified from affected-row semantics: MySQL
		// clientFoundRows can report a matched row for a no-op conflict update.
		return &tenant, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	candidate := Tenant{Code: "platform", Type: TenantTypePlatform, Name: "Juzzy", PlatformName: common.SystemName, Status: TenantStatusEnabled}
	result := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "code"}}, DoNothing: true}).Create(&candidate)
	if result.Error != nil {
		return nil, result.Error
	}
	if err := tx.Where("code = ?", "platform").First(&tenant).Error; err != nil {
		return nil, err
	}
	if tenant.Type != TenantTypePlatform {
		return nil, errors.New("platform tenant code is occupied by another tenant type")
	}
	return &tenant, nil
}

func initPlatformBeneficiaryAndRule(tx *gorm.DB, tenantID int64) error {
	beneficiary := TenantSettlementBeneficiary{Type: TenantTypePlatform, Code: "platform", TenantId: &tenantID, Status: "active"}
	if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "code"}}, DoNothing: true}).Create(&beneficiary).Error; err != nil {
		return err
	}
	if err := tx.Where("code = ?", "platform").First(&beneficiary).Error; err != nil {
		return err
	}
	if beneficiary.Type != TenantTypePlatform || beneficiary.TenantId == nil || *beneficiary.TenantId != tenantID {
		return errors.New("platform beneficiary conflict")
	}
	scopeKey := fmt.Sprintf("tenant:%d:provider:%d:default", tenantID, tenantID)
	scope := TenantSettlementScope{TenantId: tenantID, ProviderTenantId: &tenantID, RuleType: "default", Specificity: 0, Status: "active", ScopeKey: scopeKey}
	if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "scope_key"}}, DoNothing: true}).Create(&scope).Error; err != nil {
		return err
	}
	if err := tx.Where("scope_key = ?", scopeKey).First(&scope).Error; err != nil {
		return err
	}
	if scope.TenantId != tenantID || scope.ProviderTenantId == nil || *scope.ProviderTenantId != tenantID || scope.RuleType != "default" || scope.Status != "active" {
		return errors.New("platform default rule scope conflict")
	}
	rule := TenantSettlementRule{ScopeId: scope.Id, ValidFrom: 0, Version: 1, Status: "active"}
	if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "scope_id"}, {Name: "valid_from"}}, DoNothing: true}).Create(&rule).Error; err != nil {
		return err
	}
	if err := tx.Where("scope_id = ? AND valid_from = ?", scope.Id, 0).First(&rule).Error; err != nil {
		return err
	}
	if rule.Status != "active" || rule.ValidTo != nil {
		return errors.New("platform default rule must be active without an end time")
	}
	item := TenantSettlementRuleItem{RuleId: rule.Id, BeneficiaryId: beneficiary.Id, RatioBps: 10000}
	if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "rule_id"}, {Name: "beneficiary_id"}}, DoNothing: true}).Create(&item).Error; err != nil {
		return err
	}
	var items []TenantSettlementRuleItem
	if err := tx.Where("rule_id = ?", rule.Id).Find(&items).Error; err != nil {
		return err
	}
	if len(items) != 1 || items[0].BeneficiaryId != beneficiary.Id || items[0].RatioBps != 10000 {
		return errors.New("platform default rule must assign 100% to the platform beneficiary")
	}
	return nil
}

func initPlatformCurrency(tx *gorm.DB) error {
	options := []Option{
		{Key: "general_setting.quota_display_type", Value: operation_setting.QuotaDisplayTypeCNY},
	}
	for _, option := range options {
		if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "key"}}, DoNothing: true}).Create(&option).Error; err != nil {
			return err
		}
	}
	return nil
}

func loadPlatformTenant() (*Tenant, error) {
	var tenants []Tenant
	if err := DB.Where("type = ?", TenantTypePlatform).Find(&tenants).Error; err != nil {
		return nil, err
	}
	if len(tenants) != 1 || tenants[0].Status != TenantStatusEnabled {
		return nil, errors.New("exactly one enabled platform tenant is required")
	}
	tenant := &tenants[0]
	if err := validatePlatformDomains(tenant); err != nil {
		return nil, err
	}
	platformTenantId.Store(tenant.Id)
	return tenant, nil
}

// Stage 01 starts without domains. Once configured, both bindings must be usable.
func validatePlatformDomains(tenant *Tenant) error {
	site, api := tenant.ActiveDomainId, tenant.ActiveApiDomainId
	if site == nil && api == nil {
		return nil
	}
	if site == nil || api == nil || *site == *api {
		return errors.New("platform site and API pointers must both be empty or reference distinct domains")
	}
	var domains []TenantDomain
	if err := DB.Where("id IN ?", []int64{*site, *api}).Find(&domains).Error; err != nil {
		return err
	}
	if len(domains) != 2 {
		return errors.New("platform site or API domain not found")
	}
	for _, d := range domains {
		purpose := TenantDomainPurposeSite
		if d.Id == *api {
			purpose = TenantDomainPurposeAPI
		}
		if d.TenantId == nil || *d.TenantId != tenant.Id || d.Purpose != purpose || d.Status != TenantDomainStatusActive || d.DomainVerifiedAt == nil || *d.DomainVerifiedAt <= 0 {
			return fmt.Errorf("platform %s domain must be owned by platform, verified, active and match its purpose", purpose)
		}
	}
	return nil
}
