package model

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	TenantOwnerInvitationStatusPending  = "pending"
	TenantOwnerInvitationStatusAccepted = "accepted"
	TenantOwnerInvitationStatusRevoked  = "revoked"

	TenantOwnerInvitationTTLSeconds int64 = 72 * 3600
	TenantDomainChallengeTTLSeconds int64 = 3600

	// TenantRootDomainSettingKey stores the Root-configured base domain used
	// to generate first-phase platform subdomains for new tenants.
	TenantRootDomainSettingKey = "tenant_root_domain"
)

var (
	ErrTenantNotFound               = errors.New("tenant not found")
	ErrTenantCodeExists             = errors.New("tenant code already exists")
	ErrTenantCodeInvalid            = errors.New("tenant code is invalid")
	ErrTenantCodeReserved           = errors.New("tenant code is reserved")
	ErrTenantTypeInvalid            = errors.New("tenant type is invalid")
	ErrTenantCodeImmutable          = errors.New("tenant code cannot be changed")
	ErrTenantTypeImmutable          = errors.New("tenant type cannot be changed")
	ErrTenantStatusImmutable        = errors.New("tenant status can only be changed through enable or disable")
	ErrPlatformTenantProtected      = errors.New("platform tenant cannot be changed this way")
	ErrTenantNotDisabled            = errors.New("tenant must be disabled first")
	ErrTenantHasActiveUsers         = errors.New("tenant still has non-owner users")
	ErrTenantHasBalance             = errors.New("tenant owner still has unsettled balance")
	ErrTenantHasUnsettledAccounting = errors.New("tenant still has unsettled accounting")
	ErrTenantDomainDuplicate        = errors.New("tenant domain already exists")
	ErrTenantDomainInvalid          = errors.New("tenant domain is invalid")
	ErrTenantDomainChallengeExpired = errors.New("domain verification challenge has expired")
	ErrTenantDomainChallengeInvalid = errors.New("domain verification challenge is invalid")
	ErrTenantDomainInUse            = errors.New("tenant domain is still in use")
	ErrOwnerInvitationNotFound      = errors.New("owner invitation not found")
	ErrOwnerInvitationNotPending    = errors.New("owner invitation is no longer pending")
	ErrOwnerInvitationExpired       = errors.New("owner invitation has expired")
	ErrOwnerInvitationHostMismatch  = errors.New("owner invitation host does not match tenant site")
	ErrOwnerAlreadyAssigned         = errors.New("user is already an owner of this tenant")
	ErrOwnerNotFound                = errors.New("tenant owner not found")
	ErrLastOwnerRemoval             = errors.New("cannot remove the last owner of an enabled tenant")
	ErrTenantUserNotAvailable       = errors.New("user is not available for this tenant")
	ErrOwnerEmailInUse              = errors.New("email is already an active user of this tenant")
	ErrOwnerUsernameInvalid         = errors.New("username is invalid")
	ErrOwnerUsernameInUse           = errors.New("username is already in use in this tenant")
	ErrSettlementRuleInvalid        = errors.New("settlement rule is invalid")
	ErrSettlementRuleContinuity     = errors.New("default settlement rule cannot lapse without a successor")
	ErrTenantSiteDomainRequired     = errors.New("tenant requires a verified site domain")
	ErrTenantOwnerRequired          = errors.New("tenant requires at least one active owner")
	ErrTenantDefaultRuleRequired    = errors.New("tenant requires a valid default settlement rule")
	ErrTenantAlreadyEnabled         = errors.New("tenant is already enabled")
)

var tenantCodePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$`)
var tenantPrefixPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// reservedTenantCodes lists every first path segment already used by the
// backend or dashboard frontend, plus the Midjourney relay mode names. A tenant
// code becomes the first URL path segment in path mode, so it may never
// collide with a built-in route.
var reservedTenantCodes = []string{
	"api", "v1", "v1beta", "pg", "mj", "dashboard", "assets",
	"health", "healthz", "ready", "readyz",
	"fast", "relax", "turbo", "stealth", "niji",
	"docs", "login", "logout", "forbidden", "console",
	"sign-in", "sign-up", "register", "forgot-password", "reset", "oauth", "otp",
	"user", "owner-invitation", "about", "pricing", "rankings", "privacy-policy",
	"user-agreement", "setup",
	"channels", "keys", "models", "playground", "profile", "redemption-codes",
	"request-processing", "security", "subscriptions", "system-info",
	"system-settings", "task-plugins", "tenant", "tenants", "usage-logs", "users",
	"wallet", "errors", "chat2link", "401", "403", "404", "500", "503",
	"favicon.ico", "robots.txt", "manifest.json",
}

// ReservedTenantCodes returns a copy of the reserved top-level path segments.
func ReservedTenantCodes() []string {
	out := make([]string, len(reservedTenantCodes))
	copy(out, reservedTenantCodes)
	return out
}

// IsReservedTenantCode reports whether code is a reserved top-level path.
func IsReservedTenantCode(code string) bool {
	code = normalizeTenantCode(code)
	for _, reserved := range reservedTenantCodes {
		if code == reserved {
			return true
		}
	}
	return false
}

// CreateTenantInput carries the Root-controlled fields for creating a new
// distributor or compute-center tenant. Platform creation is always rejected.
type CreateTenantInput struct {
	Code         string `json:"code"`
	Type         string `json:"type"`
	Name         string `json:"name"`
	PlatformName string `json:"platform_name"`
	LogoUrl      string `json:"logo_url"`
	BrandConfig  string `json:"brand_config"`
	Prefix       string `json:"prefix"`
	RootDomain   string `json:"root_domain"`
	SiteHost     string `json:"site_host"`
	ApiHost      string `json:"api_host"`
}

// UpdateTenantInput carries editable tenant fields. Code, Type and Status are
// accepted only so conflicting attempts can be rejected explicitly.
type UpdateTenantInput struct {
	Code         string  `json:"code"`
	Type         string  `json:"type"`
	Name         *string `json:"name"`
	PlatformName *string `json:"platform_name"`
	LogoUrl      *string `json:"logo_url"`
	BrandConfig  *string `json:"brand_config"`
	Status       *int    `json:"status"`
}

func normalizeTenantCode(code string) string {
	return strings.ToLower(strings.TrimSpace(code))
}

func validateTenantType(tenantType string) error {
	switch tenantType {
	case TenantTypeDistributor, TenantTypeComputeCenter:
		return nil
	default:
		return ErrTenantTypeInvalid
	}
}

func validateTenantHostname(host string) (string, error) {
	normalized := NormalizeTenantHost(host)
	if normalized == "" || len(normalized) > 253 || strings.ContainsAny(normalized, " /\\:@?#") {
		return "", ErrTenantDomainInvalid
	}
	labels := strings.Split(normalized, ".")
	if len(labels) < 2 {
		return "", ErrTenantDomainInvalid
	}
	for _, label := range labels {
		if label == "" || len(label) > 63 {
			return "", ErrTenantDomainInvalid
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return "", ErrTenantDomainInvalid
		}
		for _, r := range label {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
				return "", ErrTenantDomainInvalid
			}
		}
	}
	return normalized, nil
}

func normalizeTenantOrigin(host, origin string) (string, error) {
	origin = strings.TrimSpace(origin)
	if origin == "" {
		return "https://" + host, nil
	}
	origin = strings.TrimSuffix(origin, "/")
	lower := strings.ToLower(origin)
	var scheme, rest string
	switch {
	case strings.HasPrefix(lower, "https://"):
		scheme, rest = "https", origin[len("https://"):]
	case strings.HasPrefix(lower, "http://"):
		scheme, rest = "http", origin[len("http://"):]
	default:
		return "", ErrTenantDomainInvalid
	}
	if strings.ContainsAny(rest, "/?#") {
		return "", ErrTenantDomainInvalid
	}
	if NormalizeTenantHost(rest) != host {
		return "", ErrTenantDomainInvalid
	}
	return scheme + "://" + host, nil
}

func tenantRootDomainTx(tx *gorm.DB) string {
	var setting TenantSetting
	platformID := resolvePlatformTenantIdWithTx(tx)
	if platformID <= 0 {
		return ""
	}
	if err := tx.Where(map[string]any{"tenant_id": platformID, "key": TenantRootDomainSettingKey}).First(&setting).Error; err != nil {
		return ""
	}
	root := strings.ToLower(strings.TrimSpace(setting.ValueJson))
	root = strings.Trim(root, `"`)
	return NormalizeTenantHost(root)
}

func setTenantRootDomainTx(tx *gorm.DB, rootDomain string) error {
	normalized, err := validateTenantHostname(rootDomain)
	if err != nil {
		return ErrTenantDomainInvalid
	}
	platformID := resolvePlatformTenantIdWithTx(tx)
	if platformID <= 0 {
		return ErrTenantNotFound
	}
	setting := TenantSetting{TenantId: platformID, Key: TenantRootDomainSettingKey, ValueJson: normalized, Version: 1}
	return tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value_json", "updated_at"}),
	}).Create(&setting).Error
}

// generateTenantSubdomainHosts builds the first-phase pair of platform
// subdomains for a tenant prefix. The prefix must be a single DNS label that
// does not itself end in "-api" to keep site and API hosts unambiguous.
func generateTenantSubdomainHosts(prefix, rootDomain string) (string, string, error) {
	prefix = strings.ToLower(strings.TrimSpace(prefix))
	rootDomain, err := validateTenantHostname(rootDomain)
	if err != nil {
		return "", "", ErrTenantDomainInvalid
	}
	if !tenantPrefixPattern.MatchString(prefix) || len(prefix)+len("-api") > 63 || strings.HasSuffix(prefix, "-api") {
		return "", "", ErrTenantDomainInvalid
	}
	return prefix + "." + rootDomain, prefix + "-api." + rootDomain, nil
}

func tenantHostMatchesRootSubdomain(host, purpose, rootDomain string) bool {
	if rootDomain == "" || host == rootDomain || !strings.HasSuffix(host, "."+rootDomain) {
		return false
	}
	prefix := strings.TrimSuffix(host, "."+rootDomain)
	if strings.Contains(prefix, ".") || !tenantPrefixPattern.MatchString(prefix) {
		return false
	}
	if purpose == TenantDomainPurposeAPI {
		if !strings.HasSuffix(prefix, "-api") {
			return false
		}
		base := strings.TrimSuffix(prefix, "-api")
		return base != "" && !strings.HasSuffix(base, "-api") && len(base) <= 63
	}
	return !strings.HasSuffix(prefix, "-api")
}

func generateRandomHexToken(bytesLen int) (string, error) {
	buf := make([]byte, bytesLen)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func hashTenantToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func tokenHashMatches(storedHash, token string) bool {
	if storedHash == "" || token == "" {
		return false
	}
	expected := hashTenantToken(token)
	if len(expected) != len(storedHash) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(expected), []byte(storedHash)) == 1
}

func generateTenantUsernameTx(tx *gorm.DB, tenantID int64, email string) (string, error) {
	local := email
	if idx := strings.Index(email, "@"); idx > 0 {
		local = email[:idx]
	}
	local = strings.ToLower(local)
	var builder strings.Builder
	for _, r := range local {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			builder.WriteRune(r)
		}
	}
	base := strings.Trim(builder.String(), "-_")
	if base == "" {
		base = "owner"
	}
	if len(base) > 20 {
		base = base[:20]
	}
	for attempt := 0; attempt < 8; attempt++ {
		candidate := base
		if attempt > 0 {
			suffix, err := generateRandomHexToken(2)
			if err != nil {
				return "", err
			}
			keep := 20 - 1 - len(suffix)
			prefix := base
			if len(prefix) > keep {
				prefix = prefix[:keep]
			}
			candidate = prefix + "-" + suffix
		}
		var count int64
		if err := tx.Unscoped().Model(&User{}).Where("tenant_id = ? AND username = ?", tenantID, candidate).Count(&count).Error; err != nil {
			return "", err
		}
		if count == 0 {
			return candidate, nil
		}
	}
	return "", ErrTenantUserNotAvailable
}

// CreateTenant creates a disabled distributor or compute-center tenant. When
// a subdomain prefix (or explicit hosts) is supplied, the matching pending
// domain rows are created in the same transaction.
func CreateTenant(input CreateTenantInput) (*Tenant, []TenantDomain, error) {
	code := normalizeTenantCode(input.Code)
	if !tenantCodePattern.MatchString(code) {
		return nil, nil, ErrTenantCodeInvalid
	}
	if IsReservedTenantCode(code) {
		return nil, nil, ErrTenantCodeReserved
	}
	if err := validateTenantType(input.Type); err != nil {
		return nil, nil, err
	}
	if strings.TrimSpace(input.Name) == "" {
		return nil, nil, ErrTenantDomainInvalid
	}
	var siteHost, apiHost string
	autoVerify := false
	rootDomain := ""
	if strings.TrimSpace(input.Prefix) != "" {
		rootDomain = strings.TrimSpace(input.RootDomain)
		if rootDomain != "" {
			normalized, err := validateTenantHostname(rootDomain)
			if err != nil {
				return nil, nil, ErrTenantDomainInvalid
			}
			rootDomain = normalized
		} else {
			rootDomain = tenantRootDomainTx(DB)
		}
		if rootDomain == "" {
			return nil, nil, ErrTenantDomainInvalid
		}
		var err error
		siteHost, apiHost, err = generateTenantSubdomainHosts(input.Prefix, rootDomain)
		if err != nil {
			return nil, nil, err
		}
		autoVerify = true
	} else if strings.TrimSpace(input.SiteHost) != "" || strings.TrimSpace(input.ApiHost) != "" {
		if strings.TrimSpace(input.SiteHost) == "" || strings.TrimSpace(input.ApiHost) == "" {
			return nil, nil, ErrTenantDomainInvalid
		}
		var err error
		siteHost, err = validateTenantHostname(input.SiteHost)
		if err != nil {
			return nil, nil, err
		}
		apiHost, err = validateTenantHostname(input.ApiHost)
		if err != nil {
			return nil, nil, err
		}
		if siteHost == apiHost {
			return nil, nil, ErrTenantDomainInvalid
		}
	}
	// Phase 3 path mode: no domain is required. Empty prefix/hosts creates the
	// tenant with no domain rows; the tenant is reached at /<code>.

	var tenant Tenant
	var domains []TenantDomain
	now := time.Now().Unix()
	err := DB.Transaction(func(tx *gorm.DB) error {
		var existing int64
		if err := tx.Unscoped().Model(&Tenant{}).Where("code = ?", code).Count(&existing).Error; err != nil {
			return err
		}
		if existing > 0 {
			return ErrTenantCodeExists
		}
		if strings.TrimSpace(input.RootDomain) != "" {
			if err := setTenantRootDomainTx(tx, input.RootDomain); err != nil {
				return err
			}
		}
		tenant = Tenant{
			Code:         code,
			Type:         input.Type,
			Name:         strings.TrimSpace(input.Name),
			PlatformName: strings.TrimSpace(input.PlatformName),
			LogoUrl:      strings.TrimSpace(input.LogoUrl),
			Status:       TenantStatusDisabled,
			BrandConfig:  input.BrandConfig,
		}
		if tenant.PlatformName == "" {
			tenant.PlatformName = tenant.Name
		}
		if err := tx.Create(&tenant).Error; err != nil {
			return err
		}
		for _, pair := range []struct{ host, purpose string }{{siteHost, TenantDomainPurposeSite}, {apiHost, TenantDomainPurposeAPI}} {
			if pair.host == "" {
				continue
			}
			var count int64
			if err := tx.Model(&TenantDomain{}).Where("host = ?", pair.host).Count(&count).Error; err != nil {
				return err
			}
			if count > 0 {
				return ErrTenantDomainDuplicate
			}
			domain := TenantDomain{
				TenantId:     &tenant.Id,
				Host:         pair.host,
				PublicOrigin: "https://" + pair.host,
				Purpose:      pair.purpose,
				Status:       TenantDomainStatusPending,
				Version:      1,
				CreatedAt:    now,
				UpdatedAt:    now,
			}
			if autoVerify {
				verified := now
				domain.DomainVerifiedAt = &verified
			}
			if err := tx.Create(&domain).Error; err != nil {
				return err
			}
			domains = append(domains, domain)
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return &tenant, domains, nil
}

func GetTenantAdminById(id int64) (*Tenant, []TenantDomain, error) {
	if id <= 0 {
		return nil, nil, ErrTenantNotFound
	}
	var tenant Tenant
	if err := DB.First(&tenant, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, ErrTenantNotFound
		}
		return nil, nil, err
	}
	domains, err := ListTenantDomains(id)
	if err != nil {
		return nil, nil, err
	}
	return &tenant, domains, nil
}

func ListTenants() ([]Tenant, error) {
	var tenants []Tenant
	if err := DB.Order("id desc").Find(&tenants).Error; err != nil {
		return nil, err
	}
	return tenants, nil
}

func UpdateTenant(id int64, input UpdateTenantInput) (*Tenant, error) {
	var tenant Tenant
	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := lockForUpdate(tx).First(&tenant, id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrTenantNotFound
			}
			return err
		}
		if normalized := normalizeTenantCode(input.Code); normalized != "" && normalized != tenant.Code {
			return ErrTenantCodeImmutable
		}
		if strings.TrimSpace(input.Type) != "" && strings.TrimSpace(input.Type) != tenant.Type {
			return ErrTenantTypeImmutable
		}
		if input.Status != nil && *input.Status != tenant.Status {
			return ErrTenantStatusImmutable
		}
		updates := map[string]any{}
		if input.Name != nil {
			name := strings.TrimSpace(*input.Name)
			if name == "" {
				return ErrTenantDomainInvalid
			}
			updates["name"] = name
		}
		if input.PlatformName != nil {
			updates["platform_name"] = strings.TrimSpace(*input.PlatformName)
		}
		if input.LogoUrl != nil {
			updates["logo_url"] = strings.TrimSpace(*input.LogoUrl)
		}
		if input.BrandConfig != nil {
			updates["brand_config"] = *input.BrandConfig
		}
		if len(updates) > 0 {
			updates["updated_at"] = time.Now().Unix()
			if err := tx.Model(&Tenant{}).Where("id = ?", id).Updates(updates).Error; err != nil {
				return err
			}
		}
		return tx.First(&tenant, id).Error
	})
	if err != nil {
		return nil, err
	}
	return &tenant, nil
}

// DisableTenant switches a non-platform tenant to disabled and revokes its
// sessions. The platform tenant is protected from generic lifecycle actions.
func DisableTenant(id int64) (*Tenant, error) {
	var tenant Tenant
	now := time.Now().Unix()
	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := lockForUpdate(tx).First(&tenant, id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrTenantNotFound
			}
			return err
		}
		if tenant.Type == TenantTypePlatform {
			return ErrPlatformTenantProtected
		}
		if tenant.Status == TenantStatusDisabled {
			return nil
		}
		if err := tx.Model(&Tenant{}).Where("id = ?", id).Updates(map[string]any{
			"status": TenantStatusDisabled, "updated_at": now,
		}).Error; err != nil {
			return err
		}
		if err := revokeTenantSessionsTx(tx, id, "tenant_disabled"); err != nil {
			return err
		}
		tenant.Status = TenantStatusDisabled
		tenant.UpdatedAt = now
		return nil
	})
	if err != nil {
		return nil, err
	}
	_ = RevokeTenantSessions(id, "tenant_disabled")
	return &tenant, nil
}

func tenantHasActiveOwnerTx(tx *gorm.DB, tenantID int64) (bool, error) {
	var count int64
	err := tx.Table("tenant_members AS m").
		Joins("JOIN users AS u ON u.id = m.user_id").
		Where("m.tenant_id = ? AND m.role = ? AND u.tenant_id = ? AND u.status = ? AND u.deleted_at IS NULL",
			tenantID, "owner", tenantID, common.UserStatusEnabled).
		Count(&count).Error
	return count > 0, err
}

func verifiedPendingDomainTx(tx *gorm.DB, tenantID int64, purpose string) (*TenantDomain, error) {
	var domain TenantDomain
	err := lockForUpdate(tx).
		Where("tenant_id = ? AND purpose = ? AND status = ? AND domain_verified_at IS NOT NULL AND domain_verified_at > 0",
			tenantID, purpose, TenantDomainStatusPending).
		Order("id desc").First(&domain).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &domain, nil
}

func activeDomainForPurposeTx(tx *gorm.DB, tenant *Tenant, purpose string) (*TenantDomain, error) {
	pointer := DomainByIdentityDomainPointer(tenant, purpose)
	if pointer == nil {
		return nil, nil
	}
	var domain TenantDomain
	if err := lockForUpdate(tx).First(&domain, *pointer).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrDomainPointerMismatch
		}
		return nil, err
	}
	if domain.TenantId == nil || *domain.TenantId != tenant.Id || domain.Purpose != purpose {
		return nil, ErrDomainPointerMismatch
	}
	if !tenantDomainVerified(&domain) {
		return nil, ErrDomainNotVerified
	}
	return &domain, nil
}

// EnableTenant enforces every lifecycle gate in one transaction and switches
// a first-time tenant's verified domains to active with matching pointers.
func EnableTenant(id int64) (*Tenant, error) {
	var tenant Tenant
	now := time.Now().Unix()
	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := lockForUpdate(tx).First(&tenant, id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrTenantNotFound
			}
			return err
		}
		if tenant.Type == TenantTypePlatform {
			return ErrPlatformTenantProtected
		}
		if err := validateTenantType(tenant.Type); err != nil {
			return err
		}
		if tenant.Status == TenantStatusEnabled {
			// Re-validate gates even when already enabled so corrupted state is caught.
			return ErrTenantAlreadyEnabled
		}
		// Domain bindings are optional in path mode. A broken pointer (only one
		// side set, or pointing at a foreign/unverified row) is still rejected.
		if (tenant.ActiveDomainId == nil) != (tenant.ActiveApiDomainId == nil) {
			return ErrDomainPointerMismatch
		}
		firstEnable := tenant.ActiveDomainId == nil && tenant.ActiveApiDomainId == nil
		var siteDomain, apiDomain *TenantDomain
		if firstEnable {
			pendingSite, err := verifiedPendingDomainTx(tx, tenant.Id, TenantDomainPurposeSite)
			if err != nil {
				return err
			}
			pendingAPI, err := verifiedPendingDomainTx(tx, tenant.Id, TenantDomainPurposeAPI)
			if err != nil {
				return err
			}
			// Legacy domain mode: activate the verified pair when both exist.
			// Without them the tenant still enables in path mode with empty
			// domain pointers.
			if pendingSite != nil && pendingAPI != nil {
				siteDomain, apiDomain = pendingSite, pendingAPI
			}
		} else {
			var err error
			siteDomain, err = activeDomainForPurposeTx(tx, &tenant, TenantDomainPurposeSite)
			if err != nil {
				return err
			}
			apiDomain, err = activeDomainForPurposeTx(tx, &tenant, TenantDomainPurposeAPI)
			if err != nil {
				return err
			}
			if siteDomain == nil || apiDomain == nil {
				return ErrDomainPointerMismatch
			}
			if siteDomain.Status != TenantDomainStatusActive || apiDomain.Status != TenantDomainStatusActive {
				return ErrDomainPointerMismatch
			}
		}
		if siteDomain != nil && apiDomain != nil {
			if siteDomain.Id == apiDomain.Id || siteDomain.Purpose != TenantDomainPurposeSite || apiDomain.Purpose != TenantDomainPurposeAPI {
				return ErrDomainPurposeInvalid
			}
			if !tenantDomainVerified(siteDomain) || !tenantDomainVerified(apiDomain) {
				return ErrDomainNotVerified
			}
			if firstEnable {
				for _, domain := range []*TenantDomain{siteDomain, apiDomain} {
					result := tx.Model(&TenantDomain{}).Where("id = ? AND version = ?", domain.Id, domain.Version).Updates(map[string]any{
						"status":           TenantDomainStatusActive,
						"grace_until":      nil,
						"retired_at":       nil,
						"first_enabled_at": firstEnabledOrNow(domain.FirstEnabledAt, now),
						"updated_at":       now,
						"version":          domain.Version + 1,
					})
					if result.Error != nil {
						return result.Error
					}
					if result.RowsAffected != 1 {
						return ErrDomainVersionConflict
					}
				}
			}
		}
		hasOwner, err := tenantHasActiveOwnerTx(tx, tenant.Id)
		if err != nil {
			return err
		}
		if !hasOwner {
			return ErrTenantOwnerRequired
		}
		validRule, err := hasValidDefaultSettlementRuleTx(tx, tenant.Id, now)
		if err != nil {
			return err
		}
		if !validRule {
			return ErrTenantDefaultRuleRequired
		}
		updates := map[string]any{"status": TenantStatusEnabled, "updated_at": now}
		if firstEnable && siteDomain != nil && apiDomain != nil {
			updates["active_domain_id"] = siteDomain.Id
			updates["active_api_domain_id"] = apiDomain.Id
		}
		if err := tx.Model(&Tenant{}).Where("id = ?", tenant.Id).Updates(updates).Error; err != nil {
			return err
		}
		tenant.Status = TenantStatusEnabled
		if firstEnable && siteDomain != nil && apiDomain != nil {
			tenant.ActiveDomainId = &siteDomain.Id
			tenant.ActiveApiDomainId = &apiDomain.Id
		}
		tenant.UpdatedAt = now
		return nil
	})
	if err != nil {
		return nil, err
	}
	SyncTenantRoutingCache()
	return &tenant, nil
}

// SoftDeleteTenant removes a disabled non-platform tenant after verifying that
// only owners remain, no owner has balance, all owner credentials are revoked,
// and every domain binding is retired while preserving historical host rows.
func SoftDeleteTenant(id int64, operatorID int) error {
	now := time.Now().Unix()
	ownerIDs := make([]int, 0)
	err := DB.Transaction(func(tx *gorm.DB) error {
		var tenant Tenant
		if err := lockForUpdate(tx.Unscoped()).First(&tenant, id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrTenantNotFound
			}
			return err
		}
		if tenant.Type == TenantTypePlatform {
			return ErrPlatformTenantProtected
		}
		if tenant.DeletedAt.Valid {
			return ErrTenantNotFound
		}
		if tenant.Status != TenantStatusDisabled {
			return ErrTenantNotDisabled
		}
		var members []TenantMember
		if err := lockForUpdate(tx).Where("tenant_id = ?", id).Find(&members).Error; err != nil {
			return err
		}
		ownerSet := map[int]bool{}
		for _, member := range members {
			if member.Role == "owner" {
				ownerSet[member.UserId] = true
			}
		}
		var users []User
		if err := lockForUpdate(tx.Unscoped()).Where("tenant_id = ? AND deleted_at IS NULL", id).Find(&users).Error; err != nil {
			return err
		}
		for _, user := range users {
			if !ownerSet[user.Id] {
				return ErrTenantHasActiveUsers
			}
			if user.Quota != 0 || user.AffQuota != 0 {
				return ErrTenantHasBalance
			}
			ownerIDs = append(ownerIDs, user.Id)
		}
		var tenantUserIDs []int
		if err := tx.Unscoped().Model(&User{}).Where("tenant_id = ?", id).Pluck("id", &tenantUserIDs).Error; err != nil {
			return err
		}
		if len(tenantUserIDs) > 0 {
			var pendingTopUps int64
			if err := tx.Model(&TopUp{}).
				Where("user_id IN ? AND status = ?", tenantUserIDs, common.TopUpStatusPending).
				Count(&pendingTopUps).Error; err != nil {
				return err
			}
			if pendingTopUps > 0 {
				return ErrTenantHasUnsettledAccounting
			}
			var pendingSubscriptionOrders int64
			if err := tx.Model(&SubscriptionOrder{}).
				Where("user_id IN ? AND status = ?", tenantUserIDs, common.TopUpStatusPending).
				Count(&pendingSubscriptionOrders).Error; err != nil {
				return err
			}
			if pendingSubscriptionOrders > 0 {
				return ErrTenantHasUnsettledAccounting
			}
		}
		for _, userID := range ownerIDs {
			authVersion, err := IncrementUserAuthVersionWithTx(tx, userID)
			if err != nil {
				return err
			}
			if err := tx.Unscoped().Model(&User{}).Where("id = ?", userID).Updates(map[string]any{
				"status":       common.UserStatusDisabled,
				"auth_version": authVersion,
			}).Error; err != nil {
				return err
			}
			if err := tx.Model(&UserSession{}).
				Where("user_id = ? AND status = ?", userID, UserSessionStatusActive).
				Updates(map[string]any{
					"status":         UserSessionStatusRevoked,
					"revoked_at":     now,
					"revoked_reason": "tenant_soft_deleted",
				}).Error; err != nil {
				return err
			}
			if _, err := DeleteUserAccessTokensWithTx(tx, userID); err != nil {
				return err
			}
			if err := tx.Unscoped().Where("user_id = ?", userID).Delete(&Token{}).Error; err != nil {
				return err
			}
			if err := tx.Unscoped().Where("user_id = ?", userID).Delete(&AuthFlow{}).Error; err != nil {
				return err
			}
		}
		if err := tx.Model(&TenantOwnerInvitation{}).
			Where("tenant_id = ? AND status = ?", id, TenantOwnerInvitationStatusPending).
			Updates(map[string]any{"status": TenantOwnerInvitationStatusRevoked, "version": gorm.Expr("version + 1")}).Error; err != nil {
			return err
		}
		if err := tx.Where("tenant_id = ?", id).Delete(&TenantMember{}).Error; err != nil {
			return err
		}
		var domains []TenantDomain
		if err := lockForUpdate(tx).Where("tenant_id = ? AND status IN ?", id,
			[]string{TenantDomainStatusPending, TenantDomainStatusActive, TenantDomainStatusGrace}).Find(&domains).Error; err != nil {
			return err
		}
		for _, domain := range domains {
			if err := tx.Model(&TenantDomain{}).Where("id = ?", domain.Id).Updates(map[string]any{
				"status":                  TenantDomainStatusRetired,
				"retired_at":              now,
				"grace_until":             nil,
				"verification_token_hash": "",
				"verification_expires_at": nil,
				"updated_at":              now,
				"version":                 domain.Version + 1,
			}).Error; err != nil {
				return err
			}
		}
		if err := tx.Model(&Tenant{}).Where("id = ?", id).Updates(map[string]any{
			"status":               TenantStatusDisabled,
			"active_domain_id":     nil,
			"active_api_domain_id": nil,
			"updated_at":           now,
			"deleted_at":           time.Unix(now, 0),
		}).Error; err != nil {
			return err
		}
		var remaining []User
		if err := tx.Unscoped().Select("id").Where("tenant_id = ? AND deleted_at IS NULL", id).Find(&remaining).Error; err != nil {
			return err
		}
		for _, user := range remaining {
			if !ownerSet[user.Id] {
				return ErrTenantHasActiveUsers
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, userID := range ownerIDs {
		_ = invalidateUserCache(userID)
	}
	_ = RevokeTenantSessions(id, "tenant_soft_deleted")
	SyncTenantRoutingCache()
	return nil
}

// ListTenantDomains returns every domain row that belongs to tenantID,
// including retired and released history rows.
func ListTenantDomains(tenantID int64) ([]TenantDomain, error) {
	var domains []TenantDomain
	if err := DB.Where("tenant_id = ?", tenantID).Order("id asc").Find(&domains).Error; err != nil {
		return nil, err
	}
	return domains, nil
}

// BindTenantDomain attaches a site or API host to tenantID. First-phase
// platform subdomains are recorded verified immediately; other hosts stay
// pending until the challenge flow succeeds.
func BindTenantDomain(tenantID int64, purpose, host, publicOrigin string) (*TenantDomain, error) {
	if purpose != TenantDomainPurposeSite && purpose != TenantDomainPurposeAPI {
		return nil, ErrDomainPurposeInvalid
	}
	normalized, err := validateTenantHostname(host)
	if err != nil {
		return nil, err
	}
	origin, err := normalizeTenantOrigin(normalized, publicOrigin)
	if err != nil {
		return nil, err
	}
	var domain TenantDomain
	now := time.Now().Unix()
	err = DB.Transaction(func(tx *gorm.DB) error {
		var tenant Tenant
		if err := lockForUpdate(tx).First(&tenant, tenantID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrTenantNotFound
			}
			return err
		}
		var existing int64
		if err := tx.Model(&TenantDomain{}).Where("host = ?", normalized).Count(&existing).Error; err != nil {
			return err
		}
		if existing > 0 {
			return ErrTenantDomainDuplicate
		}
		autoVerify := tenantHostMatchesRootSubdomain(normalized, purpose, tenantRootDomainTx(tx))
		domain = TenantDomain{
			TenantId:     &tenant.Id,
			Host:         normalized,
			PublicOrigin: origin,
			Purpose:      purpose,
			Status:       TenantDomainStatusPending,
			Version:      1,
			CreatedAt:    now,
			UpdatedAt:    now,
		}
		if autoVerify {
			verified := now
			domain.DomainVerifiedAt = &verified
		}
		if err := tx.Create(&domain).Error; err != nil {
			return err
		}
		if autoVerify && tenant.Status == TenantStatusEnabled {
			if tenant.Type == TenantTypePlatform {
				otherPurpose := TenantDomainPurposeSite
				if purpose == TenantDomainPurposeSite {
					otherPurpose = TenantDomainPurposeAPI
				}
				otherPointer := DomainByIdentityDomainPointer(&tenant, otherPurpose)
				otherPending, err := verifiedPendingDomainTx(tx, tenant.Id, otherPurpose)
				if err != nil {
					return err
				}
				if otherPointer != nil || otherPending != nil {
					if _, err := changeDomainTx(tx, tenant.Id, domain.Id); err != nil {
						return err
					}
					if otherPending != nil {
						if _, err := changeDomainTx(tx, tenant.Id, otherPending.Id); err != nil {
							return err
						}
					}
					if err := tx.First(&domain, domain.Id).Error; err != nil {
						return err
					}
				}
			} else {
				if _, err := changeDomainTx(tx, tenant.Id, domain.Id); err != nil {
					return err
				}
				if err := tx.First(&domain, domain.Id).Error; err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if domain.Status == TenantDomainStatusActive {
		SyncTenantRoutingCache()
	}
	return &domain, nil
}

// DomainVerificationChallenge is returned once when Root begins domain
// ownership verification. The token is stored only as a digest.
type DomainVerificationChallenge struct {
	DomainID  int64  `json:"domain_id"`
	Host      string `json:"host"`
	Purpose   string `json:"purpose"`
	Method    string `json:"method"`
	RecordKey string `json:"record_key"`
	Token     string `json:"token"`
	ExpiresAt int64  `json:"expires_at"`
}

func GenerateDomainVerificationChallenge(tenantID, domainID int64) (*DomainVerificationChallenge, error) {
	rawToken, err := generateRandomHexToken(24)
	if err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	expiresAt := now + TenantDomainChallengeTTLSeconds
	var challenge DomainVerificationChallenge
	err = DB.Transaction(func(tx *gorm.DB) error {
		var domain TenantDomain
		if err := lockForUpdate(tx).First(&domain, domainID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrDomainNotFound
			}
			return err
		}
		if domain.TenantId == nil || *domain.TenantId != tenantID {
			return ErrDomainOwnershipMismatch
		}
		if domain.Status != TenantDomainStatusPending {
			return ErrDomainNotTransferable
		}
		if domain.DomainVerifiedAt != nil && *domain.DomainVerifiedAt > 0 {
			return ErrDomainNotTransferable
		}
		if err := tx.Model(&TenantDomain{}).Where("id = ? AND version = ?", domain.Id, domain.Version).Updates(map[string]any{
			"verification_token_hash": hashTenantToken(rawToken),
			"verification_expires_at": expiresAt,
			"updated_at":              now,
			"version":                 domain.Version + 1,
		}).Error; err != nil {
			return err
		}
		challenge = DomainVerificationChallenge{
			DomainID:  domain.Id,
			Host:      domain.Host,
			Purpose:   domain.Purpose,
			Method:    "dns_txt",
			RecordKey: "_juzzy-verify." + domain.Host,
			Token:     rawToken,
			ExpiresAt: expiresAt,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &challenge, nil
}

// ConfirmDomainVerification checks the challenge token and records
// domain_verified_at while keeping a disabled tenant's domain pending. For an
// enabled tenant the verified domain is activated through the stage-02 swap.
func ConfirmDomainVerification(tenantID, domainID int64, token string) (*TenantDomain, error) {
	now := time.Now().Unix()
	var domain TenantDomain
	changed := false
	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := lockForUpdate(tx).First(&domain, domainID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrDomainNotFound
			}
			return err
		}
		if domain.TenantId == nil || *domain.TenantId != tenantID {
			return ErrDomainOwnershipMismatch
		}
		if domain.Status != TenantDomainStatusPending {
			return ErrDomainNotTransferable
		}
		if domain.VerificationTokenHash == "" || domain.VerificationExpiresAt == nil || *domain.VerificationExpiresAt <= now {
			return ErrTenantDomainChallengeExpired
		}
		if !tokenHashMatches(domain.VerificationTokenHash, strings.TrimSpace(token)) {
			return ErrTenantDomainChallengeInvalid
		}
		verified := domain.DomainVerifiedAt
		if verified == nil || *verified <= 0 {
			verified = &now
		}
		updates := map[string]any{
			"domain_verified_at":      verified,
			"verification_token_hash": "",
			"verification_expires_at": nil,
			"updated_at":              now,
			"version":                 domain.Version + 1,
		}
		result := tx.Model(&TenantDomain{}).Where("id = ? AND version = ?", domain.Id, domain.Version).Updates(updates)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrDomainVersionConflict
		}
		domain.DomainVerifiedAt = verified
		domain.VerificationTokenHash = ""
		domain.VerificationExpiresAt = nil
		domain.Version++
		domain.UpdatedAt = now
		var tenant Tenant
		if err := lockForUpdate(tx).First(&tenant, tenantID).Error; err != nil {
			return err
		}
		if tenant.Status == TenantStatusEnabled {
			if tenant.Type == TenantTypePlatform {
				otherPurpose := TenantDomainPurposeSite
				if domain.Purpose == TenantDomainPurposeSite {
					otherPurpose = TenantDomainPurposeAPI
				}
				otherPointer := DomainByIdentityDomainPointer(&tenant, otherPurpose)
				if otherPointer != nil {
					if _, err := changeDomainTx(tx, tenantID, domainID); err != nil {
						return err
					}
					changed = true
				}
			} else {
				if _, err := changeDomainTx(tx, tenantID, domainID); err != nil {
					return err
				}
				changed = true
			}
		}
		if changed {
			if err := tx.First(&domain, domainID).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if changed {
		SyncTenantRoutingCache()
	}
	return &domain, nil
}

// ReleaseUnusedDomain releases a pending domain that is not referenced by the
// tenant's active pointers. The row stays for host history.
func ReleaseUnusedDomain(tenantID, domainID int64) (*TenantDomain, error) {
	now := time.Now().Unix()
	var domain TenantDomain
	err := DB.Transaction(func(tx *gorm.DB) error {
		var tenant Tenant
		if err := lockForUpdate(tx).First(&tenant, tenantID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrTenantNotFound
			}
			return err
		}
		if err := lockForUpdate(tx).First(&domain, domainID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrDomainNotFound
			}
			return err
		}
		if domain.TenantId == nil || *domain.TenantId != tenantID {
			return ErrDomainOwnershipMismatch
		}
		if domain.Status == TenantDomainStatusActive || domain.Status == TenantDomainStatusGrace ||
			DomainByIdentityDomainPointer(&tenant, domain.Purpose) != nil && *DomainByIdentityDomainPointer(&tenant, domain.Purpose) == domainID {
			return ErrTenantDomainInUse
		}
		if domain.Status == TenantDomainStatusReleased {
			return nil
		}
		if domain.Status != TenantDomainStatusPending {
			return ErrDomainNotTransferable
		}
		if err := tx.Model(&TenantDomain{}).Where("id = ? AND version = ?", domain.Id, domain.Version).Updates(map[string]any{
			"status":                  TenantDomainStatusReleased,
			"retired_at":              now,
			"verification_token_hash": "",
			"verification_expires_at": nil,
			"updated_at":              now,
			"version":                 domain.Version + 1,
		}).Error; err != nil {
			return err
		}
		return tx.First(&domain, domainID).Error
	})
	if err != nil {
		return nil, err
	}
	return &domain, nil
}

// TransferUsedDomain moves a retired domain to another enabled tenant using
// the stage-02 transfer transaction and publishes session revocations.
func TransferUsedDomain(targetTenantID, fromTenantID, domainID int64, operatorID int, reason, verificationRef string) error {
	if targetTenantID == 0 || fromTenantID == 0 || domainID == 0 {
		return ErrDomainNotFound
	}
	if err := TransferDomain(fromTenantID, targetTenantID, domainID, operatorID, reason, verificationRef); err != nil {
		return err
	}
	SyncTenantRoutingCache()
	return nil
}

// OwnerInvitationResult carries the one-time activation token, which is never
// persisted in plaintext.
type OwnerInvitationResult struct {
	Invitation     *TenantOwnerInvitation `json:"invitation"`
	User           *User                  `json:"user"`
	Token          string                 `json:"token"`
	ActivationPath string                 `json:"activation_path"`
	SiteHost       string                 `json:"site_host"`
	SiteOrigin     string                 `json:"site_origin"`
	ExpiresAt      int64                  `json:"expires_at"`
}

func verifiedSiteDomainForActivationTx(tx *gorm.DB, tenantID int64) (*TenantDomain, error) {
	var domain TenantDomain
	err := tx.Where("tenant_id = ? AND purpose = ? AND status IN ? AND domain_verified_at IS NOT NULL AND domain_verified_at > 0",
		tenantID, TenantDomainPurposeSite, []string{TenantDomainStatusPending, TenantDomainStatusActive, TenantDomainStatusGrace}).
		Order("CASE WHEN status = 'active' THEN 0 WHEN status = 'pending' THEN 1 ELSE 2 END, id desc").
		First(&domain).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrTenantSiteDomainRequired
	}
	if err != nil {
		return nil, err
	}
	return &domain, nil
}

// ownerInvitationSiteTx returns the verified site host when the tenant has a
// legacy domain binding, otherwise the path-mode site origin ServerAddress/code.
func ownerInvitationSiteTx(tx *gorm.DB, tenant *Tenant) (string, string, error) {
	if tenant == nil || tenant.Id <= 0 {
		return "", "", ErrTenantNotFound
	}
	siteDomain, err := verifiedSiteDomainForActivationTx(tx, tenant.Id)
	if err == nil {
		return siteDomain.Host, siteDomain.PublicOrigin, nil
	}
	if !errors.Is(err, ErrTenantSiteDomainRequired) {
		return "", "", err
	}
	return "", strings.TrimRight(system_setting.ServerAddress, "/") + "/" + tenant.Code, nil
}

func hostMatchesTenantSiteTx(tx *gorm.DB, tenantID int64, host string) (*TenantDomain, error) {
	normalized := NormalizeTenantHost(host)
	if normalized == "" {
		return nil, ErrOwnerInvitationHostMismatch
	}
	var domain TenantDomain
	err := tx.Where("tenant_id = ? AND purpose = ? AND host = ? AND status IN ? AND domain_verified_at IS NOT NULL AND domain_verified_at > 0",
		tenantID, TenantDomainPurposeSite, normalized, []string{TenantDomainStatusPending, TenantDomainStatusActive}).
		First(&domain).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrOwnerInvitationHostMismatch
	}
	if err != nil {
		return nil, err
	}
	return &domain, nil
}

func newOwnerInvitationTx(tx *gorm.DB, tenantID int64, userID int, email string, operatorID int, now int64) (*TenantOwnerInvitation, string, error) {
	rawToken, err := generateRandomHexToken(32)
	if err != nil {
		return nil, "", err
	}
	invitation := TenantOwnerInvitation{
		TenantId:        tenantID,
		UserId:          userID,
		NormalizedEmail: email,
		TokenHash:       hashTenantToken(rawToken),
		ExpiresAt:       now + TenantOwnerInvitationTTLSeconds,
		Status:          TenantOwnerInvitationStatusPending,
		CreatedRootId:   operatorID,
		Version:         1,
		CreatedAt:       now,
	}
	if err := tx.Create(&invitation).Error; err != nil {
		return nil, "", err
	}
	return &invitation, rawToken, nil
}

func revokePendingOwnerInvitationsTx(tx *gorm.DB, tenantID int64) error {
	return tx.Model(&TenantOwnerInvitation{}).
		Where("tenant_id = ? AND status = ?", tenantID, TenantOwnerInvitationStatusPending).
		Updates(map[string]any{"status": TenantOwnerInvitationStatusRevoked, "version": gorm.Expr("version + 1")}).Error
}

// CreateOwnerInvitation creates (or reuses the pending) Owner user, owner
// membership and a one-time invitation for the tenant's verified site origin.
func CreateOwnerInvitation(tenantID int64, email string, operatorID int) (*OwnerInvitationResult, error) {
	normalized := normalizeTenantEmail(email)
	if normalized == nil {
		return nil, ErrTenantUserNotAvailable
	}
	emailValue := *normalized
	now := time.Now().Unix()
	var result OwnerInvitationResult
	err := DB.Transaction(func(tx *gorm.DB) error {
		var tenant Tenant
		if err := lockForUpdate(tx).First(&tenant, tenantID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrTenantNotFound
			}
			return err
		}
		if tenant.Type == TenantTypePlatform {
			return ErrPlatformTenantProtected
		}
		siteHost, siteOrigin, err := ownerInvitationSiteTx(tx, &tenant)
		if err != nil {
			return err
		}
		if err := revokePendingOwnerInvitationsTx(tx, tenantID); err != nil {
			return err
		}
		var user User
		err = tx.Unscoped().Where("tenant_id = ? AND normalized_email = ?", tenantID, emailValue).First(&user).Error
		switch {
		case err == nil:
			if user.DeletedAt.Valid {
				return ErrOwnerEmailInUse
			}
			if user.Status == common.UserStatusEnabled {
				return ErrOwnerEmailInUse
			}
		case errors.Is(err, gorm.ErrRecordNotFound):
			username, err := generateTenantUsernameTx(tx, tenantID, emailValue)
			if err != nil {
				return err
			}
			affSuffix, err := generateRandomHexToken(6)
			if err != nil {
				return err
			}
			user = User{
				TenantId:        tenantID,
				Username:        username,
				DisplayName:     username,
				Email:           emailValue,
				NormalizedEmail: &emailValue,
				Password:        "",
				Role:            common.RoleCommonUser,
				Status:          common.UserStatusDisabled,
				AuthVersion:     1,
				AffCode:         "own-" + affSuffix,
				CreatedAt:       now,
			}
			if err := tx.Create(&user).Error; err != nil {
				return err
			}
		default:
			return err
		}
		var member TenantMember
		memberErr := tx.Where("tenant_id = ? AND user_id = ?", tenantID, user.Id).First(&member).Error
		if errors.Is(memberErr, gorm.ErrRecordNotFound) {
			member = TenantMember{TenantId: tenantID, UserId: user.Id, Role: "owner", CreatedAt: now}
			if err := tx.Create(&member).Error; err != nil {
				return err
			}
		} else if memberErr != nil {
			return memberErr
		} else if member.Role != "owner" {
			if err := tx.Model(&TenantMember{}).Where("id = ?", member.Id).Update("role", "owner").Error; err != nil {
				return err
			}
		}
		invitation, rawToken, err := newOwnerInvitationTx(tx, tenantID, user.Id, emailValue, operatorID, now)
		if err != nil {
			return err
		}
		result = OwnerInvitationResult{
			Invitation:     invitation,
			User:           &user,
			Token:          rawToken,
			ActivationPath: "/owner-invitation?token=" + rawToken,
			SiteHost:       siteHost,
			SiteOrigin:     siteOrigin,
			ExpiresAt:      invitation.ExpiresAt,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}

// TenantOwnerAccountResult is the Root-facing summary returned after creating
// an Owner account directly with a username and password. It never contains
// the password hash.
type TenantOwnerAccountResult struct {
	TenantId           int64  `json:"tenant_id"`
	UserId             int    `json:"user_id"`
	Username           string `json:"username"`
	Email              string `json:"email"`
	Status             int    `json:"status"`
	Role               string `json:"role"`
	RevokedInvitations int64  `json:"revoked_invitations"`
}

func validateOwnerAccountUsername(username string) (string, error) {
	username = strings.TrimSpace(username)
	if username == "" || utf8.RuneCountInString(username) > 20 || strings.Contains(username, "@") {
		return "", ErrOwnerUsernameInvalid
	}
	for _, r := range username {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return "", ErrOwnerUsernameInvalid
		}
	}
	if err := ValidateUserIdentityAllowed(username, ""); err != nil {
		return "", ErrOwnerUsernameInvalid
	}
	return username, nil
}

func isUniqueConstraintViolation(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "duplicate entry") ||
		strings.Contains(message, "duplicate key") ||
		strings.Contains(message, "unique constraint") ||
		strings.Contains(message, "ux_tenant_username")
}

// CreateTenantOwnerAccount creates an enabled Owner user and its owner
// membership in one transaction. The username is unique within the tenant and
// the account has no email yet, so it signs in with the username until an email
// is bound. Any pending email invitation for the tenant is revoked in the same
// transaction so an old invitation token cannot activate another owner later.
func CreateTenantOwnerAccount(tenantID int64, username, password string, operatorID int) (*TenantOwnerAccountResult, error) {
	cleanUsername, err := validateOwnerAccountUsername(username)
	if err != nil {
		return nil, err
	}
	if err := common.ValidateNewAccountPassword(password); err != nil {
		return nil, err
	}
	passwordHash, err := common.HashAccountPassword(password)
	if err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	var result TenantOwnerAccountResult
	err = DB.Transaction(func(tx *gorm.DB) error {
		var tenant Tenant
		if err := lockForUpdate(tx).First(&tenant, tenantID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrTenantNotFound
			}
			return err
		}
		if tenant.Type == TenantTypePlatform {
			return ErrPlatformTenantProtected
		}
		var existing User
		err := tx.Unscoped().Where("tenant_id = ? AND username = ?", tenantID, cleanUsername).First(&existing).Error
		if err == nil {
			return ErrOwnerUsernameInUse
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		affSuffix, err := generateRandomHexToken(6)
		if err != nil {
			return err
		}
		user := User{
			TenantId:    tenantID,
			Username:    cleanUsername,
			DisplayName: cleanUsername,
			Password:    passwordHash,
			Role:        common.RoleCommonUser,
			Status:      common.UserStatusEnabled,
			AuthVersion: 1,
			AffCode:     "own-" + affSuffix,
			Quota:       0,
			CreatedAt:   now,
		}
		if err := tx.Create(&user).Error; err != nil {
			if isUniqueConstraintViolation(err) {
				return ErrOwnerUsernameInUse
			}
			return err
		}
		member := TenantMember{TenantId: tenantID, UserId: user.Id, Role: "owner", CreatedAt: now}
		if err := tx.Create(&member).Error; err != nil {
			return err
		}
		revoke := tx.Model(&TenantOwnerInvitation{}).
			Where("tenant_id = ? AND status = ?", tenantID, TenantOwnerInvitationStatusPending).
			Updates(map[string]any{
				"status":  TenantOwnerInvitationStatusRevoked,
				"version": gorm.Expr("version + 1"),
			})
		if revoke.Error != nil {
			return revoke.Error
		}
		result = TenantOwnerAccountResult{
			TenantId:           tenantID,
			UserId:             user.Id,
			Username:           user.Username,
			Email:              user.Email,
			Status:             user.Status,
			Role:               "owner",
			RevokedInvitations: revoke.RowsAffected,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	var created User
	if err := DB.Where("id = ?", result.UserId).First(&created).Error; err == nil {
		created.FinishInsert(0)
	}
	_ = invalidateUserCache(result.UserId)
	return &result, nil
}

// RevokeOwnerInvitation revokes every pending invitation of tenantID and
// immediately invalidates the old tokens.
func RevokeOwnerInvitation(tenantID int64) (int64, error) {
	var affected int64
	err := DB.Transaction(func(tx *gorm.DB) error {
		var tenant Tenant
		if err := lockForUpdate(tx).First(&tenant, tenantID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrTenantNotFound
			}
			return err
		}
		result := tx.Model(&TenantOwnerInvitation{}).
			Where("tenant_id = ? AND status = ?", tenantID, TenantOwnerInvitationStatusPending).
			Updates(map[string]any{"status": TenantOwnerInvitationStatusRevoked, "version": gorm.Expr("version + 1")})
		if result.Error != nil {
			return result.Error
		}
		affected = result.RowsAffected
		return nil
	})
	if err != nil {
		return 0, err
	}
	return affected, nil
}

// ReissueOwnerInvitation revokes the current pending invitation and issues a
// fresh token for the same pending Owner user.
func ReissueOwnerInvitation(tenantID int64, operatorID int) (*OwnerInvitationResult, error) {
	now := time.Now().Unix()
	var result OwnerInvitationResult
	err := DB.Transaction(func(tx *gorm.DB) error {
		var tenant Tenant
		if err := lockForUpdate(tx).First(&tenant, tenantID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrTenantNotFound
			}
			return err
		}
		if tenant.Type == TenantTypePlatform {
			return ErrPlatformTenantProtected
		}
		siteHost, siteOrigin, err := ownerInvitationSiteTx(tx, &tenant)
		if err != nil {
			return err
		}
		var pending TenantOwnerInvitation
		if err := lockForUpdate(tx).Where("tenant_id = ? AND status <> ?", tenantID, TenantOwnerInvitationStatusAccepted).
			Order("id desc").First(&pending).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrOwnerInvitationNotFound
			}
			return err
		}
		if err := revokePendingOwnerInvitationsTx(tx, tenantID); err != nil {
			return err
		}
		var user User
		if err := tx.First(&user, pending.UserId).Error; err != nil {
			return ErrOwnerInvitationNotFound
		}
		if user.TenantId != tenantID {
			return ErrTenantOwnershipMismatch
		}
		invitation, rawToken, err := newOwnerInvitationTx(tx, tenantID, user.Id, pending.NormalizedEmail, operatorID, now)
		if err != nil {
			return err
		}
		result = OwnerInvitationResult{
			Invitation:     invitation,
			User:           &user,
			Token:          rawToken,
			ActivationPath: "/owner-invitation?token=" + rawToken,
			SiteHost:       siteHost,
			SiteOrigin:     siteOrigin,
			ExpiresAt:      invitation.ExpiresAt,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}

func lookupPendingOwnerInvitationTx(tx *gorm.DB, tenantID int64, token string, host string) (*TenantOwnerInvitation, *User, error) {
	hash := hashTenantToken(strings.TrimSpace(token))
	if strings.TrimSpace(token) == "" {
		return nil, nil, ErrOwnerInvitationNotFound
	}
	var invitation TenantOwnerInvitation
	query := lockForUpdate(tx).Where("token_hash = ?", hash)
	if tenantID > 0 {
		query = query.Where("tenant_id = ?", tenantID)
	}
	if err := query.First(&invitation).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, ErrOwnerInvitationNotFound
		}
		return nil, nil, err
	}
	if invitation.Status != TenantOwnerInvitationStatusPending {
		return nil, nil, ErrOwnerInvitationNotPending
	}
	now := time.Now().Unix()
	if invitation.ExpiresAt <= now {
		return nil, nil, ErrOwnerInvitationExpired
	}
	var tenant Tenant
	if err := tx.First(&tenant, invitation.TenantId).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, ErrTenantNotFound
		}
		return nil, nil, err
	}
	siteHost, _, err := ownerInvitationSiteTx(tx, &tenant)
	if err != nil {
		return nil, nil, err
	}
	// Path-mode tenants have no bound site domain; the invitation token itself
	// scopes activation to the tenant path.
	if siteHost != "" {
		if _, err := hostMatchesTenantSiteTx(tx, tenant.Id, host); err != nil {
			return nil, nil, err
		}
	}
	var user User
	if err := tx.First(&user, invitation.UserId).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, ErrOwnerInvitationNotFound
		}
		return nil, nil, err
	}
	if user.TenantId != tenant.Id {
		return nil, nil, ErrTenantOwnershipMismatch
	}
	return &invitation, &user, nil
}

// VerifyOwnerInvitation validates a one-time token and its Host without
// creating any login session, returning the pending account email.
func VerifyOwnerInvitation(tenantID int64, token, host string) (*TenantOwnerInvitation, *User, error) {
	var invitation TenantOwnerInvitation
	var user User
	err := DB.Transaction(func(tx *gorm.DB) error {
		found, foundUser, err := lookupPendingOwnerInvitationTx(tx, tenantID, token, host)
		if err != nil {
			return err
		}
		invitation, user = *found, *foundUser
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return &invitation, &user, nil
}

// ActivateOwnerInvitation consumes a pending invitation exactly once, sets the
// password and enables the Owner user inside one transaction.
func ActivateOwnerInvitation(tenantID int64, token, password, host string) (*User, error) {
	if err := common.ValidateNewAccountPassword(password); err != nil {
		return nil, err
	}
	passwordHash, err := common.HashAccountPassword(password)
	if err != nil {
		return nil, err
	}
	var activated User
	now := time.Now().Unix()
	err = DB.Transaction(func(tx *gorm.DB) error {
		invitation, user, err := lookupPendingOwnerInvitationTx(tx, tenantID, token, host)
		if err != nil {
			return err
		}
		authVersion, err := IncrementUserAuthVersionWithTx(tx, user.Id)
		if err != nil {
			return err
		}
		userUpdates := map[string]any{
			"password":         passwordHash,
			"status":           common.UserStatusEnabled,
			"auth_version":     authVersion,
			"email":            invitation.NormalizedEmail,
			"normalized_email": invitation.NormalizedEmail,
		}
		if err := tx.Unscoped().Model(&User{}).Where("id = ? AND tenant_id = ?", user.Id, invitation.TenantId).Updates(userUpdates).Error; err != nil {
			return err
		}
		result := tx.Model(&TenantOwnerInvitation{}).
			Where("id = ? AND status = ? AND version = ?", invitation.Id, TenantOwnerInvitationStatusPending, invitation.Version).
			Updates(map[string]any{
				"status":      TenantOwnerInvitationStatusAccepted,
				"accepted_at": now,
				"version":     invitation.Version + 1,
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrOwnerInvitationNotPending
		}
		var count int64
		if err := tx.Model(&TenantMember{}).Where("tenant_id = ? AND user_id = ? AND role = ?", invitation.TenantId, user.Id, "owner").Count(&count).Error; err != nil {
			return err
		}
		if count == 0 {
			if err := tx.Create(&TenantMember{TenantId: invitation.TenantId, UserId: user.Id, Role: "owner", CreatedAt: now}).Error; err != nil {
				return err
			}
		}
		if err := tx.First(&activated, user.Id).Error; err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	_ = invalidateUserCache(activated.Id)
	return &activated, nil
}

// TenantMemberView is the Root-facing member listing row.
type TenantMemberView struct {
	TenantId int64  `json:"tenant_id"`
	UserId   int    `json:"user_id"`
	Username string `json:"username"`
	Email    string `json:"email"`
	Role     string `json:"role"`
	Status   int    `json:"status"`
}

func ListTenantMembers(tenantID int64) ([]TenantMemberView, error) {
	rows := make([]TenantMemberView, 0)
	err := DB.Table("tenant_members AS m").
		Select("m.tenant_id, m.user_id, u.username, u.email, m.role, u.status").
		Joins("JOIN users AS u ON u.id = m.user_id").
		Where("m.tenant_id = ? AND u.deleted_at IS NULL", tenantID).
		Order("m.id asc").Scan(&rows).Error
	return rows, err
}

// AssignTenantOwner grants owner membership to an existing enabled user that
// already belongs to tenantID. Duplicate or cross-tenant assignments fail.
func AssignTenantOwner(tenantID int64, userID int, operatorID int) error {
	now := time.Now().Unix()
	return DB.Transaction(func(tx *gorm.DB) error {
		var tenant Tenant
		if err := lockForUpdate(tx).First(&tenant, tenantID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrTenantNotFound
			}
			return err
		}
		if tenant.Type == TenantTypePlatform {
			return ErrPlatformTenantProtected
		}
		var user User
		if err := lockForUpdate(tx).First(&user, userID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrTenantUserNotAvailable
			}
			return err
		}
		if user.TenantId != tenantID || user.Status != common.UserStatusEnabled {
			return ErrTenantUserNotAvailable
		}
		var member TenantMember
		err := tx.Where("tenant_id = ? AND user_id = ?", tenantID, userID).First(&member).Error
		if err == nil {
			if member.Role == "owner" {
				return ErrOwnerAlreadyAssigned
			}
			return tx.Model(&TenantMember{}).Where("id = ?", member.Id).Update("role", "owner").Error
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		return tx.Create(&TenantMember{TenantId: tenantID, UserId: userID, Role: "owner", CreatedAt: now}).Error
	})
}

// RemoveTenantOwner removes an owner membership. An enabled tenant must always
// retain at least one owner.
func RemoveTenantOwner(tenantID int64, userID int, operatorID int) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		var tenant Tenant
		if err := lockForUpdate(tx).First(&tenant, tenantID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrTenantNotFound
			}
			return err
		}
		if tenant.Type == TenantTypePlatform {
			return ErrPlatformTenantProtected
		}
		var member TenantMember
		if err := lockForUpdate(tx).Where("tenant_id = ? AND user_id = ?", tenantID, userID).First(&member).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrOwnerNotFound
			}
			return err
		}
		if member.Role != "owner" {
			return ErrOwnerNotFound
		}
		if tenant.Status == TenantStatusEnabled {
			var owners int64
			if err := tx.Model(&TenantMember{}).Where("tenant_id = ? AND role = ?", tenantID, "owner").Count(&owners).Error; err != nil {
				return err
			}
			if owners <= 1 {
				return ErrLastOwnerRemoval
			}
		}
		return tx.Where("id = ?", member.Id).Delete(&TenantMember{}).Error
	})
}

// SettlementRuleItemInput describes one beneficiary share of a tenant default
// settlement rule.
type SettlementRuleItemInput struct {
	BeneficiaryID int64  `json:"beneficiary_id"`
	Type          string `json:"type"`
	Code          string `json:"code"`
	TenantID      *int64 `json:"tenant_id"`
	InvestorRef   string `json:"investor_ref"`
	RatioBps      int    `json:"ratio_bps"`
}

type UpsertSettlementRuleInput struct {
	ValidFrom int64                     `json:"valid_from"`
	ValidTo   *int64                    `json:"valid_to"`
	Items     []SettlementRuleItemInput `json:"items"`
}

type SettlementRuleView struct {
	Scope         TenantSettlementScope         `json:"scope"`
	Rule          *TenantSettlementRule         `json:"rule"`
	Items         []TenantSettlementRuleItem    `json:"items"`
	Beneficiaries []TenantSettlementBeneficiary `json:"beneficiaries"`
}

func defaultSettlementScopeKey(tenantID int64) string {
	return "tenant:" + itoa64(tenantID) + ":provider:" + itoa64(tenantID) + ":default"
}

func itoa64(value int64) string {
	if value == 0 {
		return "0"
	}
	negative := value < 0
	if negative {
		value = -value
	}
	var buf [20]byte
	i := len(buf)
	for value > 0 {
		i--
		buf[i] = byte('0' + value%10)
		value /= 10
	}
	if negative {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func currentDefaultRuleTx(tx *gorm.DB, scopeID int64, now int64) (*TenantSettlementRule, error) {
	var rule TenantSettlementRule
	err := tx.Where("scope_id = ? AND status = ? AND valid_from <= ? AND (valid_to IS NULL OR valid_to > ?)",
		scopeID, "active", now, now).Order("valid_from desc").First(&rule).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &rule, nil
}

func ruleRatioTotalTx(tx *gorm.DB, ruleID int64) (int, int, error) {
	var items []TenantSettlementRuleItem
	if err := tx.Where("rule_id = ?", ruleID).Find(&items).Error; err != nil {
		return 0, 0, err
	}
	total := 0
	for _, item := range items {
		total += item.RatioBps
	}
	return total, len(items), nil
}

func validDefaultSettlementRuleItemsTx(tx *gorm.DB, ruleID int64) (bool, error) {
	total, count, err := ruleRatioTotalTx(tx, ruleID)
	if err != nil {
		return false, err
	}
	if count == 0 || total != 10000 {
		return false, nil
	}
	var inactive int64
	if err := tx.Table("tenant_settlement_rule_items AS i").
		Joins("JOIN tenant_settlement_beneficiaries AS b ON b.id = i.beneficiary_id").
		Where("i.rule_id = ? AND b.status <> ?", ruleID, "active").Count(&inactive).Error; err != nil {
		return false, err
	}
	return inactive == 0, nil
}

func hasValidDefaultSettlementRuleTx(tx *gorm.DB, tenantID, now int64) (bool, error) {
	var scope TenantSettlementScope
	err := tx.Where("scope_key = ?", defaultSettlementScopeKey(tenantID)).First(&scope).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if scope.Status != "active" || scope.TenantId != tenantID || scope.RuleType != "default" {
		return false, nil
	}
	var rules []TenantSettlementRule
	if err := tx.Where("scope_id = ? AND status = ?", scope.Id, "active").
		Order("valid_from asc").Find(&rules).Error; err != nil {
		return false, err
	}
	start := -1
	for i := range rules {
		if rules[i].ValidFrom <= now && (rules[i].ValidTo == nil || *rules[i].ValidTo > now) {
			start = i
		}
	}
	if start < 0 {
		return false, nil
	}
	// The effective rule and any scheduled successors must cover the tenant
	// without a gap and end with an open-ended rule; otherwise an enabled
	// tenant would eventually be left without a valid default rule.
	coveredUntil := now
	for i := start; i < len(rules); i++ {
		rule := &rules[i]
		if rule.ValidFrom > coveredUntil {
			return false, nil
		}
		validItems, err := validDefaultSettlementRuleItemsTx(tx, rule.Id)
		if err != nil {
			return false, err
		}
		if !validItems {
			return false, nil
		}
		if rule.ValidTo == nil {
			return true, nil
		}
		if *rule.ValidTo > coveredUntil {
			coveredUntil = *rule.ValidTo
		}
	}
	return false, nil
}

func settlementRuleViewWithDB(db *gorm.DB, scope TenantSettlementScope, rule *TenantSettlementRule) (*SettlementRuleView, error) {
	view := &SettlementRuleView{Scope: scope, Rule: rule}
	if err := db.Where("rule_id = ?", rule.Id).Order("sort_order asc, id asc").Find(&view.Items).Error; err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(view.Items))
	for _, item := range view.Items {
		ids = append(ids, item.BeneficiaryId)
	}
	if len(ids) > 0 {
		if err := db.Where("id IN ?", ids).Find(&view.Beneficiaries).Error; err != nil {
			return nil, err
		}
	}
	return view, nil
}

// GetDefaultSettlementRule returns the currently effective default rule for
// tenantID, if any.
func GetDefaultSettlementRule(tenantID int64) (*SettlementRuleView, error) {
	var scope TenantSettlementScope
	if err := DB.Where("scope_key = ?", defaultSettlementScopeKey(tenantID)).First(&scope).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrSettlementRuleInvalid
		}
		return nil, err
	}
	rule, err := currentDefaultRuleTx(DB, scope.Id, time.Now().Unix())
	if err != nil {
		return nil, err
	}
	if rule == nil {
		return nil, ErrSettlementRuleInvalid
	}
	return settlementRuleViewWithDB(DB, scope, rule)
}

// UpsertDefaultSettlementRule writes a successor default rule whose ratio_bps
// sum to exactly 10000 and closes the previous open rule at the new start.
// A rule that starts in the future is only accepted when the previous rule
// remains continuous up to that point.
func UpsertDefaultSettlementRule(tenantID int64, input UpsertSettlementRuleInput) (*SettlementRuleView, error) {
	if len(input.Items) == 0 {
		return nil, ErrSettlementRuleInvalid
	}
	total := 0
	seen := map[int64]bool{}
	seenCodes := map[string]bool{}
	for _, item := range input.Items {
		if item.RatioBps <= 0 {
			return nil, ErrSettlementRuleInvalid
		}
		if item.BeneficiaryID > 0 {
			if seen[item.BeneficiaryID] {
				return nil, ErrSettlementRuleInvalid
			}
			seen[item.BeneficiaryID] = true
		} else {
			code := strings.TrimSpace(item.Code)
			if code == "" || strings.TrimSpace(item.Type) == "" {
				return nil, ErrSettlementRuleInvalid
			}
			if seenCodes[code] {
				return nil, ErrSettlementRuleInvalid
			}
			seenCodes[code] = true
		}
		total += item.RatioBps
	}
	if total != 10000 {
		return nil, ErrSettlementRuleInvalid
	}
	now := time.Now().Unix()
	validFrom := input.ValidFrom
	if validFrom <= 0 {
		validFrom = now
	}
	if validFrom < now {
		return nil, ErrSettlementRuleInvalid
	}
	if input.ValidTo != nil && *input.ValidTo <= validFrom {
		return nil, ErrSettlementRuleInvalid
	}
	var result *SettlementRuleView
	err := DB.Transaction(func(tx *gorm.DB) error {
		var tenant Tenant
		if err := lockForUpdate(tx).First(&tenant, tenantID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrTenantNotFound
			}
			return err
		}
		// An enabled tenant cannot save a last rule that expires without a
		// successor; every new rule becomes the latest rule for this scope.
		if tenant.Status == TenantStatusEnabled && input.ValidTo != nil {
			return ErrSettlementRuleContinuity
		}
		scopeKey := defaultSettlementScopeKey(tenantID)
		var scope TenantSettlementScope
		err := lockForUpdate(tx).Where("scope_key = ?", scopeKey).First(&scope).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			scope = TenantSettlementScope{
				TenantId:         tenantID,
				ProviderTenantId: &tenantID,
				RuleType:         "default",
				Specificity:      0,
				Status:           "active",
				ScopeKey:         scopeKey,
				CreatedAt:        now,
			}
			if err := tx.Create(&scope).Error; err != nil {
				return err
			}
		} else if err != nil {
			return err
		} else if scope.TenantId != tenantID || scope.RuleType != "default" {
			return ErrSettlementRuleInvalid
		}
		var latest TenantSettlementRule
		latestErr := tx.Where("scope_id = ?", scope.Id).Order("valid_from desc").First(&latest).Error
		if latestErr == nil && validFrom <= latest.ValidFrom {
			return ErrSettlementRuleInvalid
		}
		if latestErr != nil && !errors.Is(latestErr, gorm.ErrRecordNotFound) {
			return latestErr
		}
		// Close every open rule at the successor's start time so there is no overlap.
		var openRules []TenantSettlementRule
		if err := lockForUpdate(tx).Where("scope_id = ? AND status = ? AND (valid_to IS NULL OR valid_to > ?)", scope.Id, "active", validFrom).Find(&openRules).Error; err != nil {
			return err
		}
		for _, open := range openRules {
			if open.ValidFrom >= validFrom {
				return ErrSettlementRuleInvalid
			}
			if err := tx.Model(&TenantSettlementRule{}).Where("id = ? AND version = ?", open.Id, open.Version).Updates(map[string]any{
				"valid_to": validFrom, "version": open.Version + 1,
			}).Error; err != nil {
				return err
			}
		}
		// Ensure the rule effective at the requested start has continuity: if
		// the successor starts in the future, the currently effective rule must
		// still cover now and stay valid until the successor begins.
		if validFrom > now {
			current, err := currentDefaultRuleTx(tx, scope.Id, now)
			if err != nil {
				return err
			}
			if current == nil || (current.ValidTo != nil && *current.ValidTo < validFrom) {
				return ErrSettlementRuleContinuity
			}
		}
		rule := TenantSettlementRule{
			ScopeId:   scope.Id,
			ValidFrom: validFrom,
			ValidTo:   input.ValidTo,
			Version:   1,
			Status:    "active",
			CreatedAt: now,
		}
		if err := tx.Create(&rule).Error; err != nil {
			return err
		}
		for i, item := range input.Items {
			beneficiaryID := item.BeneficiaryID
			if beneficiaryID > 0 {
				var beneficiary TenantSettlementBeneficiary
				if err := tx.First(&beneficiary, beneficiaryID).Error; err != nil {
					return ErrSettlementRuleInvalid
				}
				if beneficiary.Status != "active" {
					return ErrSettlementRuleInvalid
				}
			} else {
				code := strings.TrimSpace(item.Code)
				var beneficiary TenantSettlementBeneficiary
				err := tx.Where("code = ?", code).First(&beneficiary).Error
				if errors.Is(err, gorm.ErrRecordNotFound) {
					beneficiary = TenantSettlementBeneficiary{
						Type:        item.Type,
						Code:        code,
						TenantId:    item.TenantID,
						InvestorRef: item.InvestorRef,
						Status:      "active",
						CreatedAt:   now,
					}
					if err := tx.Create(&beneficiary).Error; err != nil {
						return err
					}
				} else if err != nil {
					return err
				} else if beneficiary.Status != "active" {
					return ErrSettlementRuleInvalid
				}
				beneficiaryID = beneficiary.Id
			}
			if err := tx.Create(&TenantSettlementRuleItem{
				RuleId:        rule.Id,
				BeneficiaryId: beneficiaryID,
				RatioBps:      item.RatioBps,
				SortOrder:     i,
				CreatedAt:     now,
			}).Error; err != nil {
				return err
			}
		}
		view, err := settlementRuleViewWithDB(tx, scope, &rule)
		if err != nil {
			return err
		}
		result = view
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}
