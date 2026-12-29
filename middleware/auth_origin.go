package middleware

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

// SessionCookieOriginGuard enforces the CSRF/origin boundary on cookie-backed
// state-changing endpoints. Browsers must send an Origin (or Referer) matching
// the current tenant's public origin. When neither header is present (e.g. a
// non-browser client), a session synchronizer token in X-CSRF-Token is
// required and verified by the handler against the session record.
func SessionCookieOriginGuard() gin.HandlerFunc {
	return browserOriginGuard(true)
}

// PreAuthOriginGuard protects unauthenticated endpoints that establish or
// change sessions. These have no session token yet, so Origin/Referer must
// match the tenant public origin; missing headers are rejected.
func PreAuthOriginGuard() gin.HandlerFunc {
	return browserOriginGuard(false)
}

func browserOriginGuard(allowCSRFFallback bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		allowed, ok := TenantPublicOriginForRequest(c)
		if !ok {
			abortOriginForbidden(c)
			return
		}
		origin, ok := requestBrowserOrigin(c.Request)
		if ok {
			if !subtleEqual(origin, allowed) {
				abortOriginForbidden(c)
				return
			}
			c.Next()
			return
		}
		if hasOriginOrReferer(c.Request) {
			// Present but malformed, duplicated or containing a path.
			abortOriginForbidden(c)
			return
		}
		if allowCSRFFallback && strings.TrimSpace(c.GetHeader(model.CSRFTokenHeader)) != "" {
			c.Next()
			return
		}
		abortOriginForbidden(c)
	}
}

func abortOriginForbidden(c *gin.Context) {
	c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
		"success": false,
		"code":    "AUTH_ORIGIN_FORBIDDEN",
		"message": "request origin is not allowed",
	})
}

func hasOriginOrReferer(request *http.Request) bool {
	return len(request.Header.Values("Origin")) > 0 || len(request.Header.Values("Referer")) > 0
}

// requestBrowserOrigin extracts a normalized origin from Origin, falling back
// to the origin component of Referer.
func requestBrowserOrigin(request *http.Request) (string, bool) {
	originValues := request.Header.Values("Origin")
	if len(originValues) > 1 {
		return "", false
	}
	if len(originValues) == 1 {
		if strings.Contains(originValues[0], ",") {
			return "", false
		}
		origin, err := common.NormalizeOrigin(originValues[0])
		return origin, err == nil
	}
	refererValues := request.Header.Values("Referer")
	if len(refererValues) != 1 {
		return "", false
	}
	referer, err := url.Parse(strings.TrimSpace(refererValues[0]))
	if err != nil || referer.Scheme == "" || referer.Host == "" || referer.User != nil {
		return "", false
	}
	origin, err := common.NormalizeOrigin(referer.Scheme + "://" + referer.Host)
	return origin, err == nil
}
