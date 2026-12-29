package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func runOriginGuard(t *testing.T, tenant *TenantContext, preAuth bool, method, target, origin, referer, csrf string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	if tenant != nil {
		tc := *tenant
		router.Use(func(c *gin.Context) {
			SetTenantContext(c, tc)
			c.Next()
		})
	}
	guard := SessionCookieOriginGuard()
	if preAuth {
		guard = PreAuthOriginGuard()
	}
	router.Handle(method, "/api/user/auth/refresh", guard, func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})
	request := httptest.NewRequest(method, target, nil)
	if origin != "" {
		request.Header.Set("Origin", origin)
	}
	if referer != "" {
		request.Header.Set("Referer", referer)
	}
	if csrf != "" {
		request.Header.Set(model.CSRFTokenHeader, csrf)
	}
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

func TestSessionCookieOriginGuardUsesTenantPublicOrigin(t *testing.T) {
	tenant := &TenantContext{
		TenantID:     7,
		TenantType:   model.TenantTypeDistributor,
		PublicOrigin: "https://panel.example.com",
		Purpose:      model.TenantDomainPurposeSite,
	}

	tests := []struct {
		name     string
		origin   string
		referer  string
		csrf     string
		expected int
	}{
		{name: "same origin", origin: "https://panel.example.com", expected: http.StatusNoContent},
		{name: "referer fallback", referer: "https://panel.example.com/profile", expected: http.StatusNoContent},
		{name: "missing both without csrf token", expected: http.StatusForbidden},
		{name: "missing both with csrf token falls back to handler check", csrf: "token", expected: http.StatusNoContent},
		{name: "null origin", origin: "null", expected: http.StatusForbidden},
		{name: "cross tenant origin", origin: "https://other.example.com", expected: http.StatusForbidden},
		{name: "suffix attack", origin: "https://panel.example.com.evil.test", expected: http.StatusForbidden},
		{name: "scheme mismatch", origin: "http://panel.example.com", expected: http.StatusForbidden},
		{name: "path in origin", origin: "https://panel.example.com/profile", expected: http.StatusForbidden},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response := runOriginGuard(t, tenant, false, http.MethodPost, "https://panel.example.com/api/user/auth/refresh",
				test.origin, test.referer, test.csrf)
			assert.Equal(t, test.expected, response.Code)
			assert.Empty(t, response.Header().Get("Access-Control-Allow-Origin"))
		})
	}
}

func TestPreAuthOriginGuardRejectsMissingOriginWithoutFallback(t *testing.T) {
	tenant := &TenantContext{TenantID: 7, PublicOrigin: "https://panel.example.com", Purpose: model.TenantDomainPurposeSite}

	assert.Equal(t, http.StatusNoContent, runOriginGuard(t, tenant, true, http.MethodPost,
		"https://panel.example.com/api/user/auth/refresh", "https://panel.example.com", "", "").Code)
	assert.Equal(t, http.StatusForbidden, runOriginGuard(t, tenant, true, http.MethodPost,
		"https://panel.example.com/api/user/auth/refresh", "", "", "").Code)
	assert.Equal(t, http.StatusForbidden, runOriginGuard(t, tenant, true, http.MethodPost,
		"https://panel.example.com/api/user/auth/refresh", "", "", "token").Code,
		"pre-auth endpoints have no session synchronizer token")
	assert.Equal(t, http.StatusForbidden, runOriginGuard(t, tenant, true, http.MethodPost,
		"https://panel.example.com/api/user/auth/refresh", "https://evil.example.com", "", "").Code)
}

func TestSessionCookieOriginGuardLocalPlatformUsesSelfOrigin(t *testing.T) {
	local := &TenantContext{TenantID: 1, LocalPlatform: true, PublicOrigin: ""}

	response := runOriginGuard(t, local, false, http.MethodPost, "http://localhost:3000/api/user/auth/refresh",
		"http://localhost:3000", "", "")
	assert.Equal(t, http.StatusNoContent, response.Code)

	response = runOriginGuard(t, local, false, http.MethodPost, "http://localhost:3000/api/user/auth/refresh",
		"http://localhost:3001", "", "")
	assert.Equal(t, http.StatusForbidden, response.Code)

	response = runOriginGuard(t, local, false, http.MethodPost, "http://localhost:3000/api/user/auth/refresh",
		"", "", "")
	assert.Equal(t, http.StatusForbidden, response.Code)
}

func TestSessionCookieOriginGuardIgnoresForwardedProto(t *testing.T) {
	local := &TenantContext{TenantID: 1, LocalPlatform: true}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		SetTenantContext(c, *local)
		c.Next()
	})
	router.POST("/api/user/auth/refresh", SessionCookieOriginGuard(), func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})
	request := httptest.NewRequest(http.MethodPost, "http://panel.example.com/api/user/auth/refresh", nil)
	request.Host = "panel.example.com"
	request.Header.Set("Origin", "https://panel.example.com")
	request.Header.Set("X-Forwarded-Proto", "https")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	assert.Equal(t, http.StatusForbidden, response.Code)
}
