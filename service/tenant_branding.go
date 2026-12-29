package service

import (
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

// TenantBrandName returns the tenant's user-visible brand. It falls back to the
// deployment-wide name only when no tenant brand is configured.
func TenantBrandName(tenantID int64) string {
	if tenantID > 0 && model.DB != nil {
		if tenant, err := model.GetTenantById(tenantID); err == nil {
			if name := strings.TrimSpace(tenant.PlatformName); name != "" {
				return name
			}
		}
	}
	return common.SystemName
}

// TenantPublicOrigin returns the verified active site origin for tenantID. In
// the domain-less local platform mode it uses the configured service address,
// matching the single-site fallback documented for phase 01/02.
func TenantPublicOrigin(tenantID int64) string {
	if tenantID > 0 && model.DB != nil {
		if tenant, err := model.GetTenantById(tenantID); err == nil {
			if tenant.ActiveDomainId != nil {
				if domain, err := model.GetTenantDomainById(*tenant.ActiveDomainId); err == nil && domain.PublicOrigin != "" {
					return strings.TrimRight(domain.PublicOrigin, "/")
				}
			}
			base := strings.TrimRight(system_setting.ServerAddress, "/")
			if tenant.Type == model.TenantTypePlatform && tenant.ActiveDomainId == nil && tenant.ActiveApiDomainId == nil {
				return base
			}
			// Path mode (phase 3 default): tenant links live under /<code>.
			if tenant.Code != "" {
				return base + "/" + tenant.Code
			}
			return ""
		}
	}
	return strings.TrimRight(system_setting.ServerAddress, "/")
}

// TenantBrandNameForUser resolves the brand from the user's owning tenant.
func TenantBrandNameForUser(userID int) string {
	if userID > 0 && model.DB != nil {
		if user, err := model.GetUserById(userID, false); err == nil {
			return TenantBrandName(user.TenantId)
		}
	}
	return common.SystemName
}

// TenantPublicOriginForUser resolves the site origin from the user's tenant.
func TenantPublicOriginForUser(userID int) string {
	if userID > 0 && model.DB != nil {
		if user, err := model.GetUserById(userID, false); err == nil {
			return TenantPublicOrigin(user.TenantId)
		}
	}
	return TenantPublicOrigin(0)
}
