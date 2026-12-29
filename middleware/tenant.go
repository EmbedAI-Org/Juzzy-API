package middleware

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

const tenantContextKey = "tenant_context"

var (
	ErrUnknownHost       = errors.New("unknown tenant host")
	ErrTenantInactive    = errors.New("tenant is not active")
	ErrTenantDomainState = errors.New("tenant domain state does not allow this request")
)

// TenantContext records how a request entered the system. It is the single
// source of truth for the entry tenant; client-supplied tenant headers are
// ignored.
type TenantContext struct {
	TenantID      int64
	TenantType    string
	PlatformName  string
	PublicOrigin  string
	ApiOrigin     string
	Purpose       string
	GraceUntil    *int64
	LocalPlatform bool
	PendingSite   bool
	Host          string
	DomainID      int64
	DomainStatus  string
}

func GetTenantContext(c *gin.Context) (TenantContext, bool) {
	if c == nil {
		return TenantContext{}, false
	}
	value, ok := c.Get(tenantContextKey)
	if !ok {
		return TenantContext{}, false
	}
	ctx, ok := value.(TenantContext)
	return ctx, ok
}

func SetTenantContext(c *gin.Context, ctx TenantContext) {
	if c != nil {
		c.Set(tenantContextKey, ctx)
	}
}

// EntryTenantID returns the resolved request tenant, or 0 when the request has
// no tenant context (for example unit tests that do not mount the resolver).
func EntryTenantID(c *gin.Context) int64 {
	if ctx, ok := GetTenantContext(c); ok {
		return ctx.TenantID
	}
	return 0
}

// IsRelayPath reports whether path belongs to the stateless model API surface
// served on a tenant's API domain or API grace window.
func IsRelayPath(path string) bool {
	for _, prefix := range []string{"/v1/", "/v1beta/", "/pg/", "/dashboard/billing/", "/mj/"} {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	switch path {
	case "/v1", "/v1beta", "/pg", "/mj", "/v1/models":
		return true
	}
	// /:mode/mj legacy Midjourney routes (for example /fast/mj/submit/imagine).
	// /api/mj is the dashboard's Midjourney management API, not a relay route.
	if path == "/api" || strings.HasPrefix(path, "/api/") {
		return false
	}
	segments := strings.Split(strings.TrimPrefix(path, "/"), "/")
	if len(segments) >= 2 && segments[0] != "" && segments[1] == "mj" {
		return true
	}
	return false
}

func purposeForPath(path string) string {
	if IsRelayPath(path) {
		return model.TenantDomainPurposeAPI
	}
	return model.TenantDomainPurposeSite
}

func isPendingActivationPath(method, path string) bool {
	if method == http.MethodGet && path == "/api/status" {
		return true
	}
	for _, prefix := range []string{"/api/tenant/invitation", "/api/tenant-invitation", "/api/owner-invitation", "/api/tenant/owner-invitation"} {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	if path == "/api" || strings.HasPrefix(path, "/api/") {
		return false
	}
	// A pending verified site host still serves the SPA shell and static
	// assets so the invitation activation page can load in a browser; relay
	// surface remains rejected.
	if IsRelayPath(path) {
		return false
	}
	return true
}

func isHealthPath(path string) bool {
	switch path {
	case "/health", "/healthz", "/api/health", "/ready", "/readyz":
		return true
	}
	return false
}

// ResolveTenantByHost maps a normalized host to its tenant and domain row.
// When the platform tenant has no domain bindings the resolver enters local
// platform mode and returns the platform tenant with a nil domain.
func ResolveTenantByHost(host string) (*model.Tenant, *model.TenantDomain, error) {
	normalized := model.NormalizeTenantHost(host)
	if normalized == "" {
		return nil, nil, ErrUnknownHost
	}
	usesDomains, err := model.PlatformUsesDomainRouting()
	if err != nil {
		return nil, nil, err
	}
	if !usesDomains {
		tenant, _, err := model.ResolvePlatformTenantForRouting()
		if err != nil {
			return nil, nil, err
		}
		return tenant, nil, nil
	}
	domain, err := model.LookupTenantDomainByHost(normalized)
	if err != nil {
		return nil, nil, ErrUnknownHost
	}
	if domain.TenantId == nil || *domain.TenantId <= 0 {
		return nil, nil, ErrUnknownHost
	}
	tenant, err := model.GetTenantById(*domain.TenantId)
	if err != nil {
		return nil, nil, ErrUnknownHost
	}
	now := time.Now().Unix()
	if domain.Status == model.TenantDomainStatusPending {
		if domain.Purpose != model.TenantDomainPurposeSite || domain.DomainVerifiedAt == nil || *domain.DomainVerifiedAt <= 0 {
			return nil, nil, ErrTenantDomainState
		}
		return tenant, domain, nil
	}
	if err := model.ValidateTenantDomainForRouting(tenant, domain, now); err != nil {
		switch {
		case errors.Is(err, model.ErrTenantDisabled):
			return nil, nil, ErrTenantInactive
		default:
			return nil, nil, ErrTenantDomainState
		}
	}
	return tenant, domain, nil
}

func tenantSiteOrigin(tenant *model.Tenant, domain *model.TenantDomain) string {
	if domain != nil && domain.Purpose == model.TenantDomainPurposeSite && domain.PublicOrigin != "" {
		return domain.PublicOrigin
	}
	if tenant != nil && tenant.ActiveDomainId != nil {
		if activeSite, err := model.GetTenantDomainById(*tenant.ActiveDomainId); err == nil && activeSite.PublicOrigin != "" {
			return activeSite.PublicOrigin
		}
	}
	if domain != nil {
		return domain.PublicOrigin
	}
	return ""
}

func tenantApiOrigin(tenant *model.Tenant, domain *model.TenantDomain) string {
	if tenant != nil && tenant.ActiveApiDomainId != nil {
		if activeAPI, err := model.GetTenantDomainById(*tenant.ActiveApiDomainId); err == nil && activeAPI.PublicOrigin != "" {
			return activeAPI.PublicOrigin
		}
	}
	if domain != nil && domain.Purpose == model.TenantDomainPurposeAPI {
		return domain.PublicOrigin
	}
	return ""
}

// TenantResolver resolves the entry tenant from the request Host before any
// route handler runs. Domain routing only applies once the platform tenant has
// bound domains; until then any host enters the platform locally.
func TenantResolver() gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, ok := GetTenantContext(c); ok {
			c.Next()
			return
		}
		if model.DB == nil || isHealthPath(c.Request.URL.Path) {
			c.Next()
			return
		}
		host := model.NormalizeTenantHost(c.Request.Host)
		tenant, domain, err := ResolveTenantByHost(host)
		if err != nil {
			writeTenantRejection(c, err)
			return
		}
		ctx := TenantContext{
			TenantID:     tenant.Id,
			TenantType:   tenant.Type,
			PlatformName: tenant.PlatformName,
			Host:         host,
		}
		if domain == nil {
			ctx.LocalPlatform = true
			ctx.Purpose = purposeForPath(c.Request.URL.Path)
			SetTenantContext(c, ctx)
			c.Next()
			return
		}
		ctx.DomainID = domain.Id
		ctx.DomainStatus = domain.Status
		ctx.Purpose = domain.Purpose
		ctx.GraceUntil = domain.GraceUntil
		ctx.PublicOrigin = tenantSiteOrigin(tenant, domain)
		ctx.ApiOrigin = tenantApiOrigin(tenant, domain)

		if domain.Status == model.TenantDomainStatusPending {
			if !isPendingActivationPath(c.Request.Method, c.Request.URL.Path) {
				writeTenantRejection(c, ErrTenantDomainState)
				return
			}
			ctx.PendingSite = true
			SetTenantContext(c, ctx)
			c.Next()
			return
		}
		requestPurpose := purposeForPath(c.Request.URL.Path)
		if domain.Status == model.TenantDomainStatusGrace {
			if requestPurpose != model.TenantDomainPurposeAPI {
				writeTenantRejection(c, ErrTenantDomainState)
				return
			}
		} else if domain.Purpose != requestPurpose {
			writeTenantRejection(c, ErrTenantDomainState)
			return
		}
		SetTenantContext(c, ctx)
		c.Next()
	}
}

func writeTenantRejection(c *gin.Context, err error) {
	status := http.StatusForbidden
	code := "TENANT_DOMAIN_FORBIDDEN"
	message := "request host is not allowed for this service"
	if errors.Is(err, ErrUnknownHost) {
		status = http.StatusNotFound
		code = "TENANT_HOST_UNKNOWN"
		message = "unknown host"
	}
	c.AbortWithStatusJSON(status, gin.H{
		"success": false,
		"code":    code,
		"message": message,
	})
}

// FeatureDisabled rejects routes for features retired in stage 02 (third-party
// login and passkey) even when legacy configuration or stored credentials
// remain in the database.
func FeatureDisabled(feature string) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
			"success": false,
			"code":    "FEATURE_DISABLED",
			"message": feature + " is disabled",
		})
	}
}
