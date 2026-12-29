package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupCORSRouter(t *testing.T) *gin.Engine {
	t.Helper()
	f := setupResolverFixture(t)
	_ = f
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(TenantResolver())
	router.Use(CORS())
	router.GET("/api/status", func(c *gin.Context) { c.Status(http.StatusOK) })
	router.Any("/v1/*path", func(c *gin.Context) { c.Status(http.StatusOK) })
	return router
}

func corsRequest(router http.Handler, method, host, path, origin string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, "http://"+host+path, nil)
	request.Host = host
	if origin != "" {
		request.Header.Set("Origin", origin)
	}
	for _, cookie := range cookies {
		request.AddCookie(cookie)
	}
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

func TestCORSConsoleSameOriginGetsCredentials(t *testing.T) {
	router := setupCORSRouter(t)
	response := corsRequest(router, http.MethodGet, "acme.example.com", "/api/status", "https://acme.example.com")
	require.Equal(t, http.StatusOK, response.Code)
	assert.Equal(t, "https://acme.example.com", response.Header().Get("Access-Control-Allow-Origin"))
	assert.Equal(t, "true", response.Header().Get("Access-Control-Allow-Credentials"))
	assert.Contains(t, response.Header().Get("Vary"), "Origin")
	assert.Contains(t, response.Header().Get("Vary"), "Host")
}

func TestCORSConsolePreflightUsesExplicitHeaders(t *testing.T) {
	router := setupCORSRouter(t)
	response := corsRequest(router, http.MethodOptions, "acme.example.com", "/api/status", "https://acme.example.com")
	require.Equal(t, http.StatusNoContent, response.Code)
	assert.Equal(t, "https://acme.example.com", response.Header().Get("Access-Control-Allow-Origin"))
	assert.NotEqual(t, "*", response.Header().Get("Access-Control-Allow-Headers"))
	assert.Contains(t, response.Header().Get("Access-Control-Allow-Headers"), "Authorization")
	assert.Contains(t, response.Header().Get("Access-Control-Allow-Methods"), "POST")
}

func TestCORSRejectsCrossOriginConsole(t *testing.T) {
	router := setupCORSRouter(t)
	for _, origin := range []string{"https://evil.example.com", "https://acme.example.com.evil.test", "null", "http://acme.example.com"} {
		response := corsRequest(router, http.MethodGet, "acme.example.com", "/api/status", origin)
		assert.Equal(t, http.StatusForbidden, response.Code, origin)
		assert.Empty(t, response.Header().Get("Access-Control-Allow-Origin"))
		assert.Empty(t, response.Header().Get("Access-Control-Allow-Credentials"))
	}
}

func TestCORSRelayAllowsExternalHTTPSWithoutCredentials(t *testing.T) {
	router := setupCORSRouter(t)
	response := corsRequest(router, http.MethodPost, "api.acme.example.com", "/v1/chat/completions", "https://thirdparty.example")
	require.Equal(t, http.StatusOK, response.Code)
	assert.Equal(t, "https://thirdparty.example", response.Header().Get("Access-Control-Allow-Origin"))
	assert.Empty(t, response.Header().Get("Access-Control-Allow-Credentials"))

	preflight := corsRequest(router, http.MethodOptions, "api.acme.example.com", "/v1/chat/completions", "https://thirdparty.example")
	require.Equal(t, http.StatusNoContent, preflight.Code)
	assert.Equal(t, "https://thirdparty.example", preflight.Header().Get("Access-Control-Allow-Origin"))
	assert.Empty(t, preflight.Header().Get("Access-Control-Allow-Credentials"))

	httpOrigin := corsRequest(router, http.MethodPost, "api.acme.example.com", "/v1/chat/completions", "http://thirdparty.example")
	assert.Equal(t, http.StatusForbidden, httpOrigin.Code)
}

func TestCORSAllowsMissingOrigin(t *testing.T) {
	router := setupCORSRouter(t)
	response := corsRequest(router, http.MethodPost, "api.acme.example.com", "/v1/chat/completions", "")
	require.Equal(t, http.StatusOK, response.Code)
	assert.Empty(t, response.Header().Get("Access-Control-Allow-Origin"))
}

func TestWebSocketOriginPolicy(t *testing.T) {
	setupResolverFixture(t)
	request := httptest.NewRequest(http.MethodGet, "http://api.acme.example.com/v1/realtime", nil)
	request.Host = "api.acme.example.com"
	assert.True(t, IsAllowedWebSocketOrigin(request), "non-browser clients without Origin remain allowed")

	request.Header.Set("Origin", "https://acme.example.com")
	assert.True(t, IsAllowedWebSocketOrigin(request))

	request.Header.Set("Origin", "https://evil.example.com")
	assert.False(t, IsAllowedWebSocketOrigin(request))

	request.Header.Set("Origin", "null")
	assert.False(t, IsAllowedWebSocketOrigin(request))

	noOrigin := httptest.NewRequest(http.MethodGet, "http://api.acme.example.com/v1/realtime", nil)
	noOrigin.Host = "api.acme.example.com"
	noOrigin.AddCookie(&http.Cookie{Name: "session", Value: "abc"})
	assert.False(t, IsAllowedWebSocketOrigin(noOrigin), "cookie-backed connections must present a valid Origin")
}

func TestTenantPublicOriginLocalPlatformUsesRequestOrigin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		SetTenantContext(c, TenantContext{TenantID: 1, LocalPlatform: true})
		c.Next()
	})
	var got string
	router.GET("/api/status", func(c *gin.Context) {
		origin, ok := TenantPublicOriginForRequest(c)
		if ok {
			got = origin
		}
		c.Status(http.StatusOK)
	})
	request := httptest.NewRequest(http.MethodGet, "http://localhost:3000/api/status", nil)
	request.Host = "localhost:3000"
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	assert.Equal(t, "http://localhost:3000", got)
}

func TestTenantPublicOriginMissingForUnknownContext(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "http://localhost:3000/api/status", nil)
	SetTenantContext(c, TenantContext{TenantID: 9, PublicOrigin: ""})
	_, ok := TenantPublicOriginForRequest(c)
	assert.False(t, ok)
	_ = model.TenantDomainPurposeSite
}
