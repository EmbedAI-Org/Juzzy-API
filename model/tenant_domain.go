package model

import (
	"errors"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const (
	// TenantDomainGraceDurationSeconds fixes the API grace window at 30 days
	// from the moment a replacement API domain is activated.
	TenantDomainGraceDurationSeconds int64 = 30 * 24 * 3600
)

// NormalizeTenantHost lowercases a request host and removes any port and
// trailing dot so domain lookups are exact.
func NormalizeTenantHost(host string) string {
	host = strings.TrimSpace(strings.ToLower(host))
	if host == "" {
		return ""
	}
	if strings.HasPrefix(host, "[") {
		if end := strings.Index(host, "]"); end > 0 {
			return host[:end+1]
		}
	}
	if idx := strings.LastIndex(host, ":"); idx > 0 && !strings.Contains(host[idx:], "]") {
		host = host[:idx]
	}
	return strings.TrimSuffix(host, ".")
}

func GetTenantById(id int64) (*Tenant, error) {
	if id <= 0 {
		return nil, ErrDomainNotFound
	}
	var tenant Tenant
	if err := DB.First(&tenant, id).Error; err != nil {
		return nil, err
	}
	return &tenant, nil
}

// GetTenantByCode resolves a tenant from its stable public code (the first
// URL path segment in path mode). Soft-deleted tenants are excluded.
func GetTenantByCode(code string) (*Tenant, error) {
	code = normalizeTenantCode(code)
	if code == "" {
		return nil, ErrTenantNotFound
	}
	var tenant Tenant
	if err := DB.Where("code = ?", code).First(&tenant).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrTenantNotFound
		}
		return nil, err
	}
	return &tenant, nil
}

func GetTenantDomainById(id int64) (*TenantDomain, error) {
	if id <= 0 {
		return nil, ErrDomainNotFound
	}
	var domain TenantDomain
	if err := DB.First(&domain, id).Error; err != nil {
		return nil, err
	}
	return &domain, nil
}

// LookupTenantDomainByHost returns the unique domain row for host regardless of
// status. Callers must apply status/pointer policy.
func LookupTenantDomainByHost(host string) (*TenantDomain, error) {
	normalized := NormalizeTenantHost(host)
	if normalized == "" {
		return nil, ErrDomainNotFound
	}
	var domain TenantDomain
	err := DB.Where("host = ?", normalized).First(&domain).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrDomainNotFound
	}
	if err != nil {
		return nil, err
	}
	return &domain, nil
}

// DomainByIdentityDomainPointer returns the domain referenced by the tenant's
// active pointer for the given purpose, or nil when none is configured.
func DomainByIdentityDomainPointer(tenant *Tenant, purpose string) *int64 {
	if tenant == nil {
		return nil
	}
	if purpose == TenantDomainPurposeAPI {
		return tenant.ActiveApiDomainId
	}
	return tenant.ActiveDomainId
}

func tenantDomainPointerMatches(tenant *Tenant, domain *TenantDomain) bool {
	if tenant == nil || domain == nil {
		return false
	}
	switch domain.Purpose {
	case TenantDomainPurposeSite:
		return tenant.ActiveDomainId != nil && *tenant.ActiveDomainId == domain.Id
	case TenantDomainPurposeAPI:
		return tenant.ActiveApiDomainId != nil && *tenant.ActiveApiDomainId == domain.Id
	default:
		return false
	}
}

func tenantDomainVerified(domain *TenantDomain) bool {
	return domain != nil && domain.DomainVerifiedAt != nil && *domain.DomainVerifiedAt > 0
}

// ValidateTenantDomainForRouting checks pointer consistency and tenant state
// for an active domain.
func ValidateTenantDomainForRouting(tenant *Tenant, domain *TenantDomain, now int64) error {
	if tenant == nil || domain == nil {
		return ErrDomainNotFound
	}
	if tenant.DeletedAt.Valid || tenant.Status != TenantStatusEnabled {
		return ErrTenantDisabled
	}
	if domain.TenantId == nil || *domain.TenantId != tenant.Id {
		return ErrDomainOwnershipMismatch
	}
	if domain.Purpose != TenantDomainPurposeSite && domain.Purpose != TenantDomainPurposeAPI {
		return ErrDomainPurposeInvalid
	}
	if !tenantDomainVerified(domain) {
		return ErrDomainNotVerified
	}
	switch domain.Status {
	case TenantDomainStatusActive:
		if !tenantDomainPointerMatches(tenant, domain) {
			return ErrDomainPointerMismatch
		}
		return nil
	case TenantDomainStatusGrace:
		if domain.Purpose != TenantDomainPurposeAPI {
			return ErrDomainPointerMismatch
		}
		if domain.GraceUntil == nil || now >= *domain.GraceUntil {
			return ErrDomainNotTransferable
		}
		if tenant.ActiveApiDomainId == nil {
			return ErrDomainPointerMismatch
		}
		var current TenantDomain
		if err := DB.First(&current, *tenant.ActiveApiDomainId).Error; err != nil {
			return ErrDomainPointerMismatch
		}
		if current.TenantId == nil || *current.TenantId != tenant.Id || current.Purpose != TenantDomainPurposeAPI ||
			current.Status != TenantDomainStatusActive || !tenantDomainVerified(&current) || current.Id == domain.Id {
			return ErrDomainPointerMismatch
		}
		return nil
	default:
		return ErrDomainNotTransferable
	}
}

// ChangeDomainTx activates newDomainID for tenantID within the caller's
// transaction. The previous site domain retires immediately (and sessions for
// the tenant are revoked), while a previous API domain enters a fixed grace
// window. Concurrent and replayed calls never extend grace.
func ChangeDomainTx(tx *gorm.DB, tenantID, newDomainID int64) error {
	_, err := changeDomainTx(tx, tenantID, newDomainID)
	return err
}

// changeDomainTx activates newDomainID and reports whether an existing site
// domain was retired (its sessions are revoked in the same transaction).
func changeDomainTx(tx *gorm.DB, tenantID, newDomainID int64) (bool, error) {
	if tx == nil || tenantID <= 0 || newDomainID <= 0 {
		return false, ErrDomainNotFound
	}
	var tenant Tenant
	if err := lockForUpdate(tx).First(&tenant, tenantID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, ErrDomainNotFound
		}
		return false, err
	}
	if tenant.Status != TenantStatusEnabled {
		return false, ErrTenantDisabled
	}
	var newDomain TenantDomain
	if err := lockForUpdate(tx).First(&newDomain, newDomainID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, ErrDomainNotFound
		}
		return false, err
	}
	if newDomain.TenantId == nil || *newDomain.TenantId != tenantID {
		return false, ErrDomainOwnershipMismatch
	}
	if newDomain.Purpose != TenantDomainPurposeSite && newDomain.Purpose != TenantDomainPurposeAPI {
		return false, ErrDomainPurposeInvalid
	}
	if !tenantDomainVerified(&newDomain) {
		return false, ErrDomainNotVerified
	}
	oldPointer := DomainByIdentityDomainPointer(&tenant, newDomain.Purpose)
	if oldPointer != nil && *oldPointer == newDomainID && newDomain.Status == TenantDomainStatusActive {
		return false, nil
	}
	if newDomain.Status != TenantDomainStatusPending {
		return false, ErrDomainPurposeInvalid
	}

	now := time.Now().Unix()
	retiredSite := false
	if oldPointer != nil {
		var oldDomain TenantDomain
		if err := lockForUpdate(tx).First(&oldDomain, *oldPointer).Error; err != nil {
			return false, ErrDomainPointerMismatch
		}
		if oldDomain.TenantId == nil || *oldDomain.TenantId != tenantID || oldDomain.Purpose != newDomain.Purpose {
			return false, ErrDomainPointerMismatch
		}
		updates := map[string]any{"version": oldDomain.Version + 1, "updated_at": now}
		revokeSessions := false
		switch newDomain.Purpose {
		case TenantDomainPurposeSite:
			updates["status"] = TenantDomainStatusRetired
			updates["retired_at"] = now
			revokeSessions = true
			retiredSite = true
		case TenantDomainPurposeAPI:
			graceUntil := now + TenantDomainGraceDurationSeconds
			if oldDomain.Status == TenantDomainStatusGrace && oldDomain.GraceUntil != nil && *oldDomain.GraceUntil < graceUntil {
				graceUntil = *oldDomain.GraceUntil
			}
			updates["status"] = TenantDomainStatusGrace
			updates["grace_until"] = graceUntil
		}
		result := tx.Model(&TenantDomain{}).Where("id = ? AND version = ?", oldDomain.Id, oldDomain.Version).Updates(updates)
		if result.Error != nil {
			return false, result.Error
		}
		if result.RowsAffected != 1 {
			return false, ErrDomainVersionConflict
		}
		if revokeSessions {
			if err := revokeTenantSessionsTx(tx, tenantID, "site_domain_changed"); err != nil {
				return false, err
			}
		}
	}

	domainUpdates := map[string]any{
		"status":           TenantDomainStatusActive,
		"grace_until":      nil,
		"retired_at":       nil,
		"version":          newDomain.Version + 1,
		"updated_at":       now,
		"first_enabled_at": firstEnabledOrNow(newDomain.FirstEnabledAt, now),
	}
	result := tx.Model(&TenantDomain{}).Where("id = ? AND version = ?", newDomain.Id, newDomain.Version).Updates(domainUpdates)
	if result.Error != nil {
		return false, result.Error
	}
	if result.RowsAffected != 1 {
		return false, ErrDomainVersionConflict
	}
	pointerColumn := "active_domain_id"
	if newDomain.Purpose == TenantDomainPurposeAPI {
		pointerColumn = "active_api_domain_id"
	}
	if err := tx.Model(&Tenant{}).Where("id = ?", tenantID).Update(pointerColumn, newDomainID).Error; err != nil {
		return false, err
	}
	return retiredSite, nil
}

func firstEnabledOrNow(existing *int64, now int64) int64 {
	if existing != nil && *existing > 0 {
		return *existing
	}
	return now
}

// TransferDomainTx moves a retired, verified, non-platform domain to another
// enabled tenant and records an immutable audit row. The source tenant's
// current domains are left untouched.
func TransferDomainTx(tx *gorm.DB, fromTenantID, toTenantID int64, domainID int64, operatorID int, reason, verificationRef string) error {
	if tx == nil || fromTenantID <= 0 || toTenantID <= 0 || domainID <= 0 {
		return ErrDomainNotFound
	}
	if fromTenantID == toTenantID {
		return ErrDomainOwnershipMismatch
	}
	platformID := resolvePlatformTenantIdWithTx(tx)
	if platformID > 0 && (fromTenantID == platformID || toTenantID == platformID) {
		return ErrPlatformDomainImmutable
	}
	// Lock tenants in a stable order to avoid deadlocks.
	firstID, secondID := fromTenantID, toTenantID
	if firstID > secondID {
		firstID, secondID = secondID, firstID
	}
	tenants := make(map[int64]*Tenant, 2)
	for _, id := range []int64{firstID, secondID} {
		var tenant Tenant
		if err := lockForUpdate(tx).First(&tenant, id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrDomainNotFound
			}
			return err
		}
		if tenant.Status != TenantStatusEnabled || tenant.DeletedAt.Valid {
			return ErrTenantDisabled
		}
		tenants[id] = &tenant
	}
	fromTenant, toTenant := tenants[fromTenantID], tenants[toTenantID]

	var domain TenantDomain
	if err := lockForUpdate(tx).First(&domain, domainID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrDomainNotFound
		}
		return err
	}
	if domain.TenantId == nil || *domain.TenantId != fromTenantID {
		return ErrDomainOwnershipMismatch
	}
	if domain.Purpose != TenantDomainPurposeSite && domain.Purpose != TenantDomainPurposeAPI {
		return ErrDomainPurposeInvalid
	}
	if !tenantDomainVerified(&domain) {
		return ErrDomainNotVerified
	}
	if domain.Status != TenantDomainStatusRetired {
		return ErrDomainNotTransferable
	}
	if DomainByIdentityDomainPointer(fromTenant, domain.Purpose) != nil && *DomainByIdentityDomainPointer(fromTenant, domain.Purpose) == domainID {
		return ErrDomainPointerMismatch
	}

	now := time.Now().Unix()
	newDomain := domain
	newDomain.TenantId = &toTenantID
	newDomain.Status = TenantDomainStatusActive
	newDomain.GraceUntil = nil
	newDomain.RetiredAt = nil
	newDomain.DomainVerifiedAt = domain.DomainVerifiedAt
	newDomain.FirstEnabledAt = ptrInt64(firstEnabledOrNow(domain.FirstEnabledAt, now))
	newDomain.Version = domain.Version + 1
	newDomain.UpdatedAt = now

	// Apply the target tenant's existing same-purpose domain change rules.
	if oldPointer := DomainByIdentityDomainPointer(toTenant, domain.Purpose); oldPointer != nil {
		var oldDomain TenantDomain
		if err := lockForUpdate(tx).First(&oldDomain, *oldPointer).Error; err != nil {
			return ErrDomainPointerMismatch
		}
		if oldDomain.TenantId == nil || *oldDomain.TenantId != toTenantID || oldDomain.Purpose != domain.Purpose {
			return ErrDomainPointerMismatch
		}
		updates := map[string]any{"version": oldDomain.Version + 1, "updated_at": now}
		switch domain.Purpose {
		case TenantDomainPurposeSite:
			updates["status"] = TenantDomainStatusRetired
			updates["retired_at"] = now
			if err := revokeTenantSessionsTx(tx, toTenantID, "site_domain_changed"); err != nil {
				return err
			}
		case TenantDomainPurposeAPI:
			graceUntil := now + TenantDomainGraceDurationSeconds
			if oldDomain.Status == TenantDomainStatusGrace && oldDomain.GraceUntil != nil && *oldDomain.GraceUntil < graceUntil {
				graceUntil = *oldDomain.GraceUntil
			}
			updates["status"] = TenantDomainStatusGrace
			updates["grace_until"] = graceUntil
		}
		result := tx.Model(&TenantDomain{}).Where("id = ? AND version = ?", oldDomain.Id, oldDomain.Version).Updates(updates)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrDomainVersionConflict
		}
	}

	transferResult := tx.Model(&TenantDomain{}).Where("id = ? AND version = ?", domain.Id, domain.Version).Updates(map[string]any{
		"tenant_id":        toTenantID,
		"status":           TenantDomainStatusActive,
		"grace_until":      nil,
		"retired_at":       nil,
		"first_enabled_at": newDomain.FirstEnabledAt,
		"version":          newDomain.Version,
		"updated_at":       now,
	})
	if transferResult.Error != nil {
		return transferResult.Error
	}
	if transferResult.RowsAffected != 1 {
		return ErrDomainVersionConflict
	}
	pointerColumn := "active_domain_id"
	if domain.Purpose == TenantDomainPurposeAPI {
		pointerColumn = "active_api_domain_id"
	}
	if err := tx.Model(&Tenant{}).Where("id = ?", toTenantID).Update(pointerColumn, domainID).Error; err != nil {
		return err
	}
	transfer := DomainTransfer{
		TenantDomainId:       domain.Id,
		FromTenantId:         fromTenantID,
		ToTenantId:           toTenantID,
		OriginalPublicOrigin: domain.PublicOrigin,
		OperatorId:           operatorID,
		Reason:               reason,
		VerificationRef:      verificationRef,
		CreatedAt:            now,
	}
	return tx.Create(&transfer).Error
}

func ptrInt64(value int64) *int64 {
	return &value
}

func resolvePlatformTenantIdWithTx(tx *gorm.DB) int64 {
	if tenantID := GetPlatformTenantId(); tenantID > 0 {
		return tenantID
	}
	var tenant Tenant
	if err := tx.Where("type = ?", TenantTypePlatform).First(&tenant).Error; err != nil {
		return 0
	}
	return tenant.Id
}

// revokeTenantSessionsTx marks every live session owned by the tenant's users
// as revoked. Cache tombstones are written after the transaction commits by
// RevokeTenantSessions.
func revokeTenantSessionsTx(tx *gorm.DB, tenantID int64, reason string) error {
	if tx == nil || tenantID <= 0 {
		return nil
	}
	now := time.Now().Unix()
	subQuery := tx.Model(&User{}).Select("id").Where("tenant_id = ?", tenantID)
	return tx.Model(&UserSession{}).
		Where("user_id IN (?) AND status = ?", subQuery, UserSessionStatusActive).
		Updates(map[string]any{
			"status":         UserSessionStatusRevoked,
			"revoked_at":     now,
			"revoked_reason": reason,
		}).Error
}

// RevokeTenantSessions publishes session revocations after the domain change
// transaction so cached sessions on every node stop accepting the old site.
// The authoritative status change already committed inside the transaction.
func RevokeTenantSessions(tenantID int64, reason string) error {
	if tenantID <= 0 || !common.RedisEnabled {
		return nil
	}
	now := time.Now().Unix()
	var sessions []UserSession
	if err := DB.Table("user_sessions").
		Joins("JOIN users ON users.id = user_sessions.user_id").
		Where("users.tenant_id = ? AND user_sessions.expires_at > ? AND user_sessions.status IN ?", tenantID, now, []string{UserSessionStatusActive, UserSessionStatusRevoked}).
		Find(&sessions).Error; err != nil {
		return err
	}
	for i := range sessions {
		if err := writeUserSessionDenyFence(&sessions[i], UserSessionStatusRevoked, now, reason); err != nil {
			return err
		}
	}
	return nil
}

// ChangeDomain wraps ChangeDomainTx and publishes session revocations for a
// retired site domain.
func ChangeDomain(tenantID, newDomainID int64) error {
	var retiredSite bool
	err := DB.Transaction(func(tx *gorm.DB) error {
		var txErr error
		retiredSite, txErr = changeDomainTx(tx, tenantID, newDomainID)
		return txErr
	})
	if err != nil {
		return err
	}
	if retiredSite {
		return RevokeTenantSessions(tenantID, "site_domain_changed")
	}
	return nil
}

// TransferDomain wraps TransferDomainTx and publishes session revocations when
// the target's previous site domain is retired.
func TransferDomain(fromTenantID, toTenantID int64, domainID int64, operatorID int, reason, verificationRef string) error {
	var retireSite bool
	err := DB.Transaction(func(tx *gorm.DB) error {
		var tenant Tenant
		if err := lockForUpdate(tx).First(&tenant, toTenantID).Error; err != nil {
			return err
		}
		var domain TenantDomain
		if err := lockForUpdate(tx).First(&domain, domainID).Error; err != nil {
			return err
		}
		oldPointer := DomainByIdentityDomainPointer(&tenant, domain.Purpose)
		retireSite = domain.Purpose == TenantDomainPurposeSite && oldPointer != nil
		return TransferDomainTx(tx, fromTenantID, toTenantID, domainID, operatorID, reason, verificationRef)
	})
	if err != nil {
		return err
	}
	if retireSite {
		return RevokeTenantSessions(toTenantID, "site_domain_changed")
	}
	return nil
}

// RetireExpiredGraceDomains transitions grace domains whose deadline has passed
// to retired using a CAS on version, so concurrent cleanups are idempotent.
func RetireExpiredGraceDomains(now int64) (int64, error) {
	if now <= 0 {
		now = time.Now().Unix()
	}
	var domains []TenantDomain
	if err := DB.Where("status = ? AND grace_until IS NOT NULL AND grace_until <= ?", TenantDomainStatusGrace, now).Find(&domains).Error; err != nil {
		return 0, err
	}
	var total int64
	for _, domain := range domains {
		result := DB.Model(&TenantDomain{}).
			Where("id = ? AND version = ? AND status = ?", domain.Id, domain.Version, TenantDomainStatusGrace).
			Updates(map[string]any{
				"status":     TenantDomainStatusRetired,
				"retired_at": now,
				"version":    domain.Version + 1,
				"updated_at": now,
			})
		if result.Error != nil {
			return total, result.Error
		}
		total += result.RowsAffected
	}
	return total, nil
}

// PlatformUsesDomainRouting reports whether the platform tenant has bindings.
// Both pointers empty means requests skip host resolution and enter platform.
func PlatformUsesDomainRouting() (bool, error) {
	var tenants []Tenant
	if err := DB.Where("type = ?", TenantTypePlatform).Find(&tenants).Error; err != nil {
		return false, err
	}
	if len(tenants) == 0 {
		return false, errors.New("platform tenant not found")
	}
	tenant := tenants[0]
	return tenant.ActiveDomainId != nil || tenant.ActiveApiDomainId != nil, nil
}

// ResolvePlatformTenantForRouting returns the enabled platform tenant and
// whether domain routing is configured.
func ResolvePlatformTenantForRouting() (*Tenant, bool, error) {
	var tenants []Tenant
	if err := DB.Where("type = ?", TenantTypePlatform).Find(&tenants).Error; err != nil {
		return nil, false, err
	}
	if len(tenants) != 1 || tenants[0].Status != TenantStatusEnabled {
		return nil, false, errors.New("exactly one enabled platform tenant is required")
	}
	tenant := &tenants[0]
	return tenant, tenant.ActiveDomainId != nil || tenant.ActiveApiDomainId != nil, nil
}

// SyncTenantRoutingCache is a hook kept for multi-node invalidation; the
// current resolver reads the database directly so there is nothing to flush.
func SyncTenantRoutingCache() {
	if common.RedisEnabled {
		BumpSyncTopic("tenant_domains")
	}
}
