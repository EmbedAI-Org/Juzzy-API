package model

import (
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"golang.org/x/net/idna"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	databaseCompatibilityModeEnv = "DATABASE_COMPATIBILITY_MODE"
	rootBootstrapTokenFileEnv    = "ROOT_BOOTSTRAP_TOKEN_FILE"
)

var platformTenantId atomic.Int64
var platformSiteOrigin atomic.Value
var platformAPIOrigin atomic.Value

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

func applyPlatformTenantScope(query *gorm.DB) *gorm.DB {
	if tenantID := GetPlatformTenantId(); tenantID > 0 {
		return query.Where("tenant_id = ?", tenantID)
	}
	subquery := query.Session(&gorm.Session{NewDB: true}).Model(&Tenant{}).Select("id").
		Where("type = ? AND status = ?", TenantTypePlatform, TenantStatusEnabled)
	return query.Where("tenant_id IN (?)", subquery)
}

func GetPlatformSiteOrigin() string {
	value, _ := platformSiteOrigin.Load().(string)
	return value
}

func GetPlatformAPIOrigin() string {
	value, _ := platformAPIOrigin.Load().(string)
	return value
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

type platformDomainConfig struct {
	Host         string
	PublicOrigin string
	Purpose      string
}

func loadPlatformDomainConfig(purpose string) (platformDomainConfig, error) {
	var hostEnv, originEnv string
	if purpose == TenantDomainPurposeSite {
		hostEnv, originEnv = "PLATFORM_SITE_HOST", "PLATFORM_SITE_ORIGIN"
	} else {
		hostEnv, originEnv = "PLATFORM_API_HOST", "PLATFORM_API_ORIGIN"
	}
	host, err := normalizePlatformHost(os.Getenv(hostEnv))
	if err != nil {
		return platformDomainConfig{}, fmt.Errorf("%s: %w", hostEnv, err)
	}
	origin, err := normalizePlatformOrigin(os.Getenv(originEnv), host)
	if err != nil {
		return platformDomainConfig{}, fmt.Errorf("%s: %w", originEnv, err)
	}
	return platformDomainConfig{Host: host, PublicOrigin: origin, Purpose: purpose}, nil
}

func normalizePlatformHost(raw string) (string, error) {
	raw = strings.ToLower(strings.TrimSpace(raw))
	raw = strings.TrimSuffix(raw, ".")
	if raw == "" || len(raw) > 253 || strings.Contains(raw, "://") || strings.ContainsAny(raw, "/?#@") {
		return "", errors.New("host must be a non-empty host without scheme, path, credentials, query, or fragment")
	}
	parsed, err := url.Parse("https://" + raw)
	if err != nil || parsed.Hostname() == "" {
		return "", errors.New("invalid host")
	}
	hostname, err := idna.Lookup.ToASCII(parsed.Hostname())
	if err != nil {
		return "", fmt.Errorf("invalid IDNA host: %w", err)
	}
	hostname = strings.ToLower(strings.TrimSuffix(hostname, "."))
	port := parsed.Port()
	if port != "" {
		number, err := strconv.Atoi(port)
		if err != nil || number < 1 || number > 65535 {
			return "", errors.New("invalid host port")
		}
	}
	if port == "443" {
		// Platform origins are HTTPS by default; an explicit default port is the
		// same public site and must not create a second domain identity.
		port = ""
	}
	if strings.Contains(hostname, ":") {
		hostname = "[" + hostname + "]"
	}
	if port != "" {
		return hostname + ":" + port, nil
	}
	return hostname, nil
}

func normalizePlatformOrigin(raw, host string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = "https://" + host
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Path != "" && parsed.Path != "/") {
		return "", errors.New("origin must contain only scheme and host")
	}
	if parsed.Scheme != "https" && !(parsed.Scheme == "http" && common.GetEnvOrDefaultBool("ALLOW_INSECURE_HTTP", false)) {
		return "", errors.New("origin must use HTTPS")
	}
	normalizedHost, err := normalizePlatformHost(parsed.Host)
	if err != nil || normalizedHost != host {
		return "", errors.New("origin host does not match configured host")
	}
	return parsed.Scheme + "://" + normalizedHost, nil
}

func loadPlatformEnvironment() (platformDomainConfig, platformDomainConfig, string, error) {
	site, err := loadPlatformDomainConfig(TenantDomainPurposeSite)
	if err != nil {
		return platformDomainConfig{}, platformDomainConfig{}, "", err
	}
	api, err := loadPlatformDomainConfig(TenantDomainPurposeAPI)
	if err != nil {
		return platformDomainConfig{}, platformDomainConfig{}, "", err
	}
	if site.Host == api.Host {
		return platformDomainConfig{}, platformDomainConfig{}, "", errors.New("platform site and API hosts must be different")
	}
	rootEmail := strings.TrimSpace(os.Getenv("ROOT_EMAIL"))
	address, err := mail.ParseAddress(rootEmail)
	if err != nil || address.Address != rootEmail || len(rootEmail) > 320 {
		return platformDomainConfig{}, platformDomainConfig{}, "", errors.New("ROOT_EMAIL must be a valid email address")
	}
	return site, api, rootEmail, nil
}

func InitPlatformData() error {
	site, api, rootEmail, err := loadPlatformEnvironment()
	if err != nil {
		return err
	}

	err = DB.Transaction(func(tx *gorm.DB) error {
		tenant, created, err := initPlatformTenant(tx)
		if err != nil {
			return err
		}
		if err := lockForUpdate(tx).First(tenant, tenant.Id).Error; err != nil {
			return err
		}
		siteDomain, err := initPlatformDomain(tx, tenant.Id, site)
		if err != nil {
			return err
		}
		apiDomain, err := initPlatformDomain(tx, tenant.Id, api)
		if err != nil {
			return err
		}
		if siteDomain.Id == apiDomain.Id {
			return errors.New("platform site and API domain records must be different")
		}
		if tenant.Status != TenantStatusEnabled {
			return errors.New("platform tenant is not enabled")
		}
		if tenant.ActiveDomainId == nil || tenant.ActiveApiDomainId == nil {
			if !created {
				return errors.New("existing platform tenant has uninitialized domain pointers; refusing to repair them")
			}
			if tenant.ActiveDomainId != nil || tenant.ActiveApiDomainId != nil {
				return errors.New("platform domain pointers must be initialized together; refusing to repair a partial pointer state")
			}
			result := tx.Model(&Tenant{}).
				Where("id = ? AND active_domain_id IS NULL AND active_api_domain_id IS NULL", tenant.Id).
				Updates(map[string]any{"active_domain_id": siteDomain.Id, "active_api_domain_id": apiDomain.Id})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return errors.New("platform domain pointers changed during initialization")
			}
		} else if *tenant.ActiveDomainId == *tenant.ActiveApiDomainId ||
			*tenant.ActiveDomainId != siteDomain.Id || *tenant.ActiveApiDomainId != apiDomain.Id {
			return errors.New("platform domain pointers conflict with the configured site/API domains; refusing to overwrite existing pointers")
		}
		if err := initPlatformRoot(tx, tenant.Id, rootEmail); err != nil {
			return err
		}
		if err := initPlatformBeneficiaryAndRule(tx, tenant.Id); err != nil {
			return err
		}
		return initPlatformCurrency(tx)
	})
	if err != nil {
		return err
	}
	_, err = loadPlatformTenant()
	return err
}

func initPlatformTenant(tx *gorm.DB) (*Tenant, bool, error) {
	var tenant Tenant
	err := tx.Where("code = ?", "platform").First(&tenant).Error
	if err == nil {
		if tenant.Type != TenantTypePlatform {
			return nil, false, errors.New("platform tenant code is occupied by another tenant type")
		}
		// Existing state is never classified from affected-row semantics: MySQL
		// clientFoundRows can report a matched row for a no-op conflict update.
		return &tenant, false, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, err
	}

	candidate := Tenant{Code: "platform", Type: TenantTypePlatform, Name: "Juzzy", PlatformName: common.SystemName, Status: TenantStatusEnabled}
	result := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "code"}}, DoNothing: true}).Create(&candidate)
	if result.Error != nil {
		return nil, false, result.Error
	}
	if err := tx.Where("code = ?", "platform").First(&tenant).Error; err != nil {
		return nil, false, err
	}
	if tenant.Type != TenantTypePlatform {
		return nil, false, errors.New("platform tenant code is occupied by another tenant type")
	}
	// A concurrent first-start conflict may still use driver-specific affected
	// rows, but then the winner has already supplied non-nil pointers. Existing
	// deployments always take the authoritative read above.
	return &tenant, result.RowsAffected == 1, nil
}

func initPlatformDomain(tx *gorm.DB, tenantID int64, config platformDomainConfig) (*TenantDomain, error) {
	now := time.Now()
	candidate := TenantDomain{
		TenantId: &tenantID, Host: config.Host, PublicOrigin: config.PublicOrigin, Purpose: config.Purpose,
		Status: TenantDomainStatusActive, DomainVerifiedAt: unixTimePtr(now), FirstEnabledAt: unixTimePtr(now), Version: 1,
	}
	if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "host"}}, DoNothing: true}).Create(&candidate).Error; err != nil {
		return nil, err
	}
	var domain TenantDomain
	if err := tx.Where("host = ?", config.Host).First(&domain).Error; err != nil {
		return nil, err
	}
	if domain.TenantId == nil || *domain.TenantId != tenantID || domain.Purpose != config.Purpose || domain.PublicOrigin != config.PublicOrigin || domain.Status != TenantDomainStatusActive {
		return nil, fmt.Errorf("platform host %s conflicts with existing domain state", config.Host)
	}
	return &domain, nil
}

func initPlatformRoot(tx *gorm.DB, tenantID int64, email string) error {
	var root User
	err := tx.Unscoped().Where("tenant_id = ? AND username = ?", tenantID, "root").First(&root).Error
	created := false
	if errors.Is(err, gorm.ErrRecordNotFound) {
		normalized := normalizeTenantEmail(email)
		root = User{
			TenantId: tenantID, Username: "root", DisplayName: "Root User", Role: common.RoleRootUser,
			Status: common.UserStatusDisabled, Email: email, NormalizedEmail: normalized, AccountType: UserAccountTypePersonal,
			VerificationStatus: UserVerificationStatusUnverified, Quota: 0, AuthVersion: 1, AffCode: "root-" + common.GetRandomString(12),
		}
		if err := tx.Create(&root).Error; err != nil {
			return err
		}
		created = true
	} else if err != nil {
		return err
	}
	if root.Role != common.RoleRootUser || root.TenantId != tenantID {
		return errors.New("platform root identity conflict")
	}
	var bootstrap RootBootstrapToken
	err = tx.Where("tenant_id = ? AND user_id = ?", tenantID, root.Id).First(&bootstrap).Error
	if err == nil {
		if created {
			return errors.New("new platform root cannot have an existing bootstrap token")
		}
		if root.Status == common.UserStatusEnabled && bootstrap.Status != RootBootstrapStatusActivated {
			return errors.New("activated platform root has an invalid bootstrap state")
		}
		return nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	if root.Status == common.UserStatusEnabled {
		return errors.New("activated platform root is missing its bootstrap record")
	}
	token, err := readRootBootstrapToken(os.Getenv(rootBootstrapTokenFileEnv))
	if err != nil {
		return err
	}
	bootstrap = RootBootstrapToken{
		TenantId: tenantID, UserId: int64(root.Id), TokenHash: rootBootstrapTokenDigest(token),
		Status: RootBootstrapStatusPending, Version: 1, CreatedAt: time.Now().Unix(), ExpiresAt: time.Now().Add(15 * time.Minute).Unix(),
	}
	return tx.Create(&bootstrap).Error
}

func readRootBootstrapToken(path string) ([]byte, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("%s is required for the initial root bootstrap", rootBootstrapTokenFileEnv)
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("%s is unavailable: %w", rootBootstrapTokenFileEnv, err)
	}
	if !info.Mode().IsRegular() || info.Size() < 43 || info.Size() > 128 || info.Mode().Perm()&0o077 != 0 {
		return nil, errors.New("root bootstrap token file must be a regular 0600/0400 file containing a 32-byte token")
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read root bootstrap token file: %w", err)
	}
	encoded := strings.TrimSpace(string(content))
	decoded, err := decodeRootBootstrapToken(encoded)
	if err != nil {
		return nil, errors.New("root bootstrap token must decode to exactly 32 bytes")
	}
	return decoded, nil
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
		{Key: "USDExchangeRate", Value: "1"},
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
	if tenant.ActiveDomainId == nil || tenant.ActiveApiDomainId == nil || *tenant.ActiveDomainId == *tenant.ActiveApiDomainId {
		return nil, errors.New("platform site and API domain pointers must be present and different")
	}
	site, err := loadActivePlatformDomain(*tenant.ActiveDomainId, tenant.Id, TenantDomainPurposeSite)
	if err != nil {
		return nil, err
	}
	api, err := loadActivePlatformDomain(*tenant.ActiveApiDomainId, tenant.Id, TenantDomainPurposeAPI)
	if err != nil {
		return nil, err
	}
	if site.Host == api.Host {
		return nil, errors.New("platform site and API hosts must be different")
	}
	platformTenantId.Store(tenant.Id)
	platformSiteOrigin.Store(site.PublicOrigin)
	platformAPIOrigin.Store(api.PublicOrigin)
	return tenant, nil
}

func loadActivePlatformDomain(domainID, tenantID int64, purpose string) (*TenantDomain, error) {
	var domain TenantDomain
	if err := DB.First(&domain, domainID).Error; err != nil {
		return nil, fmt.Errorf("platform %s domain pointer is invalid: %w", purpose, err)
	}
	if domain.TenantId == nil || *domain.TenantId != tenantID || domain.Purpose != purpose || domain.Status != TenantDomainStatusActive || domain.DomainVerifiedAt == nil {
		return nil, fmt.Errorf("platform %s domain pointer failed tenant, purpose, verification, or active-state validation", purpose)
	}
	return &domain, nil
}
