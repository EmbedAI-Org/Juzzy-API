package middleware

import (
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

var corsAllowedHeaders = []string{
	"Authorization",
	"Content-Type",
	"Accept",
	"Origin",
	"X-Requested-With",
	"X-Auth-Session",
	"X-CSRF-Token",
	"X-Security-Proof",
	"X-API-Key",
	"api-key",
	"x-api-key",
	"anthropic-version",
	"anthropic-beta",
	"x-goog-api-key",
	"x-stainless-os",
	"x-stainless-lang",
	"x-stainless-package-version",
	"x-stainless-arch",
	"x-stainless-runtime",
	"x-stainless-runtime-version",
	"x-stainless-retry-count",
	"x-stainless-timeout",
	"OpenAI-Beta",
	"new-api-user",
}

// requestOrigin returns the normalized Origin header when exactly one valid
// origin was sent. present is true whenever an Origin header exists (even if
// malformed), so callers never treat an invalid origin as "no origin".
func requestOrigin(r *http.Request) (origin string, present bool, valid bool) {
	values := r.Header.Values("Origin")
	if len(values) == 0 {
		return "", false, false
	}
	if len(values) > 1 || strings.Contains(values[0], ",") {
		return "", true, false
	}
	normalized, err := common.NormalizeOrigin(values[0])
	if err != nil {
		return "", true, false
	}
	return normalized, true, true
}

func requestSelfOrigin(r *http.Request) (string, bool) {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	origin, err := common.NormalizeOrigin(scheme + "://" + r.Host)
	if err != nil {
		return "", false
	}
	return origin, true
}

// TenantPublicOriginForRequest returns the origin the current tenant serves
// its console from. In local platform mode (no domains bound) the request's
// own origin is the only allowed origin.
func TenantPublicOriginForRequest(c *gin.Context) (string, bool) {
	if ctx, ok := GetTenantContext(c); ok {
		if ctx.PathMode {
			return requestSelfOrigin(c.Request)
		}
		if ctx.PublicOrigin != "" {
			if normalized, err := common.NormalizeOrigin(ctx.PublicOrigin); err == nil {
				return normalized, true
			}
			return "", false
		}
		if ctx.LocalPlatform {
			return requestSelfOrigin(c.Request)
		}
		return "", false
	}
	if model.DB == nil {
		return requestSelfOrigin(c.Request)
	}
	tenant, domain, err := ResolveTenantByHost(c.Request.Host)
	if err != nil {
		return "", false
	}
	if domain == nil {
		return requestSelfOrigin(c.Request)
	}
	if origin := tenantSiteOrigin(tenant, domain); origin != "" {
		if normalized, err := common.NormalizeOrigin(origin); err == nil {
			return normalized, true
		}
	}
	return "", false
}

// IsAllowedWebSocketOrigin implements the websocket Origin policy: browsers
// must match the tenant public origin exactly, while clients without an Origin
// header (non-browser API key clients) proceed to API key authentication.
func IsAllowedWebSocketOrigin(r *http.Request) bool {
	origin, present, valid := requestOrigin(r)
	if !present {
		// Non-browser API key clients do not send Origin. Browser requests
		// that carry cookies must present a validated Origin.
		return len(r.Cookies()) == 0
	}
	if !valid {
		return false
	}
	tenant, domain, err := ResolveTenantByHost(r.Host)
	if err != nil {
		return false
	}
	var allowed string
	if domain == nil {
		allowed, _ = requestSelfOrigin(r)
	} else {
		allowed = tenantSiteOrigin(tenant, domain)
	}
	if allowed == "" {
		return false
	}
	normalized, err := common.NormalizeOrigin(allowed)
	if err != nil {
		return false
	}
	return subtleEqual(origin, normalized)
}

func setCORSHeaders(c *gin.Context, origin string, credentials bool) {
	c.Header("Access-Control-Allow-Origin", origin)
	if credentials {
		c.Header("Access-Control-Allow-Credentials", "true")
	}
	c.Header("Vary", "Origin, Host")
}

func writeCORSRejection(c *gin.Context) {
	c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
		"success": false,
		"code":    "CORS_ORIGIN_FORBIDDEN",
		"message": "request origin is not allowed",
	})
}

// CORS replaces the permissive AllowAllOrigins/AllowHeaders="*" middleware.
// Requests without an Origin header pass through untouched. Browser requests
// with an Origin must match the tenant public origin for console/management
// routes; the stateless model API also accepts explicit HTTPS origins without
// credentials (Authorization headers only).
func CORS() gin.HandlerFunc {
	return func(c *gin.Context) {
		origin, present, valid := requestOrigin(c.Request)
		if !present {
			c.Next()
			return
		}
		relay := IsRelayPath(c.Request.URL.Path)
		if valid {
			if allowed, ok := TenantPublicOriginForRequest(c); ok && subtleEqual(origin, allowed) {
				setCORSHeaders(c, origin, true)
				if c.Request.Method == http.MethodOptions {
					c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
					c.Header("Access-Control-Allow-Headers", strings.Join(corsAllowedHeaders, ", "))
					c.Header("Access-Control-Max-Age", "600")
					c.AbortWithStatus(http.StatusNoContent)
					return
				}
				c.Next()
				return
			}
			if relay && strings.HasPrefix(origin, "https://") {
				setCORSHeaders(c, origin, false)
				if c.Request.Method == http.MethodOptions {
					c.Header("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
					c.Header("Access-Control-Allow-Headers", strings.Join(corsAllowedHeaders, ", "))
					c.Header("Access-Control-Max-Age", "600")
					c.AbortWithStatus(http.StatusNoContent)
					return
				}
				c.Next()
				return
			}
		}
		writeCORSRejection(c)
	}
}

func subtleEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	var diff byte
	for i := 0; i < len(a); i++ {
		diff |= a[i] ^ b[i]
	}
	return diff == 0
}

func Version() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("X-New-Api-Version", common.Version)
		c.Next()
	}
}
