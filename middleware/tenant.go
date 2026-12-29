package middleware

import (
	"context"
	"encoding/json"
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
	// PathMode is set when the entry tenant was resolved from the first URL
	// path segment (phase 3 default). PathPrefix is "/<tenant code>" after
	// stripping, TenantCode is the tenant code.
	PathMode   bool
	TenantCode string
	PathPrefix string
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

// isDisabledPathTenantActivationPath allows only the anonymous owner
// invitation flow while a tenant is still disabled. Every other tenant path
// remains rejected instead of falling back to the platform.
func isDisabledPathTenantActivationPath(method, path string) bool {
	for _, prefix := range []string{"/api/tenant/invitation", "/api/tenant-invitation", "/api/owner-invitation", "/api/tenant/owner-invitation"} {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return method == http.MethodGet && (path == "/owner-invitation" || path == "/owner-invitation/")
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

// splitTenantPath splits the first URL path segment from the remainder.
// rest always starts with "/" (or is "/").
func splitTenantPath(path string) (segment, rest string) {
	trimmed := strings.TrimPrefix(path, "/")
	if trimmed == "" {
		return "", "/"
	}
	if index := strings.IndexByte(trimmed, '/'); index >= 0 {
		return trimmed[:index], trimmed[index:]
	}
	return trimmed, "/"
}

// resolvePathTenant maps the first path segment to an existing tenant code.
// matched is false when the segment is not a tenant code (platform path).
func resolvePathTenant(path string) (tenant *model.Tenant, rest string, matched bool, err error) {
	segment, rest := splitTenantPath(path)
	// Tenant codes are lowercase and paths are case-sensitive (cookies are
	// scoped to /<code>), so only an exact lowercase code matches.
	if segment == "" || segment != strings.ToLower(segment) || model.IsReservedTenantCode(segment) {
		return nil, path, false, nil
	}
	found, lookupErr := model.GetTenantByCode(segment)
	if lookupErr != nil {
		if errors.Is(lookupErr, model.ErrTenantNotFound) {
			return nil, path, false, nil
		}
		return nil, path, false, lookupErr
	}
	// The platform tenant lives at the root, never under /<code>.
	if found.Type == model.TenantTypePlatform {
		return nil, path, false, nil
	}
	if found.Status != model.TenantStatusEnabled {
		return found, rest, true, ErrTenantInactive
	}
	return found, rest, true, nil
}

func applyPathTenant(c *gin.Context, tenant *model.Tenant, rest, host string) {
	if rest == "" {
		rest = "/"
	}
	c.Request.URL.Path = rest
	c.Request.URL.RawPath = ""
	if c.Request.URL.RawQuery != "" {
		c.Request.RequestURI = rest + "?" + c.Request.URL.RawQuery
	} else {
		c.Request.RequestURI = rest
	}
	ctx := TenantContext{
		TenantID:     tenant.Id,
		TenantType:   tenant.Type,
		PlatformName: tenant.PlatformName,
		Host:         host,
		Purpose:      purposeForPath(rest),
		PathMode:     true,
		TenantCode:   tenant.Code,
		PathPrefix:   "/" + tenant.Code,
	}
	SetTenantContext(c, ctx)
	c.Next()
}

// TenantResolver resolves the entry tenant before any route handler runs.
// Path mode is the default: when the first URL path segment equals an existing
// tenant code, that tenant is entered and the segment is stripped. Otherwise
// the legacy Host/domain resolution applies (and platform otherwise).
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
		if pathTenant := pathTenantFromRequest(c.Request); pathTenant != nil {
			if pathTenant.Status != model.TenantStatusEnabled && !isDisabledPathTenantActivationPath(c.Request.Method, c.Request.URL.Path) {
				writeTenantRejection(c, ErrTenantInactive)
				return
			}
			SetTenantContext(c, TenantContext{
				TenantID:     pathTenant.Id,
				TenantType:   pathTenant.Type,
				PlatformName: pathTenant.PlatformName,
				Host:         host,
				Purpose:      purposeForPath(c.Request.URL.Path),
				PathMode:     true,
				TenantCode:   pathTenant.Code,
				PathPrefix:   "/" + pathTenant.Code,
			})
			c.Next()
			return
		}
		usesDomains, err := model.PlatformUsesDomainRouting()
		if err != nil {
			writeTenantRejection(c, err)
			return
		}
		if !usesDomains {
			if tenant, rest, matched, pathErr := resolvePathTenant(c.Request.URL.Path); matched {
				if pathErr != nil {
					if !(errors.Is(pathErr, ErrTenantInactive) && isDisabledPathTenantActivationPath(c.Request.Method, rest)) {
						writeTenantRejection(c, pathErr)
						return
					}
				}
				applyPathTenant(c, tenant, rest, host)
				return
			}
			tenant, err := resolveLocalPlatformTenant()
			if err != nil {
				writeTenantRejection(c, err)
				return
			}
			SetTenantContext(c, TenantContext{
				TenantID:      tenant.Id,
				TenantType:    tenant.Type,
				PlatformName:  tenant.PlatformName,
				Host:          host,
				LocalPlatform: true,
				Purpose:       purposeForPath(c.Request.URL.Path),
			})
			c.Next()
			return
		}

		tenant, domain, err := ResolveTenantByHost(host)
		if err != nil {
			writeTenantRejection(c, err)
			return
		}
		// On the platform host a path prefix may still select a tenant.
		if domain == nil || tenant.Type == model.TenantTypePlatform {
			if pathTenant, rest, matched, pathErr := resolvePathTenant(c.Request.URL.Path); matched {
				if pathErr != nil {
					if !(errors.Is(pathErr, ErrTenantInactive) && isDisabledPathTenantActivationPath(c.Request.Method, rest)) {
						writeTenantRejection(c, pathErr)
						return
					}
				}
				applyPathTenant(c, pathTenant, rest, host)
				return
			}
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

type pathTenantContextKey struct{}

func withPathTenant(r *http.Request, tenant *model.Tenant) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), pathTenantContextKey{}, tenant))
}

func pathTenantFromRequest(r *http.Request) *model.Tenant {
	if r == nil {
		return nil
	}
	tenant, _ := r.Context().Value(pathTenantContextKey{}).(*model.Tenant)
	return tenant
}

// WrapTenantPathHandler resolves the path-mode tenant before Gin matches any
// route. Gin selects routes from Request.URL.Path before middleware runs, so
// the prefix must be stripped by an outer HTTP handler; TenantResolver then
// picks up the pre-resolved tenant from the request context.
func WrapTenantPathHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if model.DB == nil || isHealthPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		// On a tenant's own domain, Host resolution stays authoritative so a
		// path prefix cannot bypass Host validation or switch tenants. Path
		// prefixes apply on the platform host and when no domain is bound.
		if usesDomains, domErr := model.PlatformUsesDomainRouting(); domErr == nil && usesDomains {
			hostTenant, hostDomain, hostErr := ResolveTenantByHost(r.Host)
			if hostErr != nil {
				next.ServeHTTP(w, r)
				return
			}
			if hostDomain != nil && hostTenant != nil && hostTenant.Type != model.TenantTypePlatform {
				next.ServeHTTP(w, r)
				return
			}
		}
		tenant, rest, matched, err := resolvePathTenant(r.URL.Path)
		if !matched {
			next.ServeHTTP(w, r)
			return
		}
		if rest == "" {
			rest = "/"
		}
		if err != nil {
			if !(errors.Is(err, ErrTenantInactive) && tenant != nil && isDisabledPathTenantActivationPath(r.Method, rest)) {
				writePlainTenantRejection(w, err)
				return
			}
		}
		r2 := withPathTenant(r.Clone(r.Context()), tenant)
		r2.URL.Path = rest
		r2.URL.RawPath = ""
		if r2.URL.RawQuery != "" {
			r2.RequestURI = rest + "?" + r2.URL.RawQuery
		} else {
			r2.RequestURI = rest
		}
		next.ServeHTTP(w, r2)
	})
}

func tenantRejectionPayload(err error) (int, string, string) {
	status := http.StatusForbidden
	code := "TENANT_DOMAIN_FORBIDDEN"
	message := "request host is not allowed for this service"
	if errors.Is(err, ErrUnknownHost) {
		status = http.StatusNotFound
		code = "TENANT_HOST_UNKNOWN"
		message = "unknown host"
	} else if errors.Is(err, ErrTenantInactive) {
		code = "TENANT_INACTIVE"
		message = "tenant is not active"
	}
	return status, code, message
}

func writePlainTenantRejection(w http.ResponseWriter, err error) {
	status, code, message := tenantRejectionPayload(err)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"success": false,
		"code":    code,
		"message": message,
	})
}

func resolveLocalPlatformTenant() (*model.Tenant, error) {
	tenant, _, err := model.ResolvePlatformTenantForRouting()
	if err != nil {
		return nil, err
	}
	return tenant, nil
}

func writeTenantRejection(c *gin.Context, err error) {
	status, code, message := tenantRejectionPayload(err)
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
