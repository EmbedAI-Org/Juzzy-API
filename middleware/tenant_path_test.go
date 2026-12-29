package middleware

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupPathModeFixture(t *testing.T) *resolverFixture {
	t.Helper()
	f := setupResolverFixture(t)
	require.NoError(t, f.db.Model(f.platform).Updates(map[string]any{
		"active_domain_id":     nil,
		"active_api_domain_id": nil,
	}).Error)
	return f
}

func pathModeEngine() *gin.Engine {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(TenantResolver())
	handler := func(c *gin.Context) {
		ctx, _ := GetTenantContext(c)
		c.JSON(http.StatusOK, gin.H{
			"tenant_id":  ctx.TenantID,
			"tenant":     ctx.TenantType,
			"code":       ctx.TenantCode,
			"path_mode":  ctx.PathMode,
			"purpose":    ctx.Purpose,
			"local":      ctx.LocalPlatform,
			"path":       c.Request.URL.Path,
			"raw_path":   c.Request.RequestURI,
			"request_id": c.GetHeader("X-Tenant"),
		})
	}
	engine.GET("/", handler)
	engine.Any("/api/status", handler)
	engine.Any("/api/setup", handler)
	engine.Any("/setup", handler)
	engine.Any("/fast", handler)
	engine.GET("/owner-invitation", handler)
	engine.Any("/api/tenant/invitation/*path", handler)
	engine.Any("/v1/*path", handler)
	engine.GET("/health", func(c *gin.Context) { c.Status(http.StatusOK) })
	engine.NoRoute(handler)
	return engine
}

func serveWrappedMethod(t *testing.T, engine *gin.Engine, method, host, path string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, "http://"+host+path, nil)
	request.Host = host
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	response := httptest.NewRecorder()
	WrapTenantPathHandler(engine).ServeHTTP(response, request)
	return response
}

func serveWrapped(t *testing.T, engine *gin.Engine, host, path string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	return serveWrappedMethod(t, engine, http.MethodGet, host, path, headers)
}

func TestPathModeRouterResolvesTenantAndStripsPrefix(t *testing.T) {
	f := setupPathModeFixture(t)
	engine := pathModeEngine()

	cases := []struct {
		path     string
		tenantID int64
		code     string
		pathMode bool
		purpose  string
		rest     string
	}{
		{"/acme/api/status", f.tenant.Id, "acme", true, model.TenantDomainPurposeSite, "/api/status"},
		{"/acme/v1/chat/completions", f.tenant.Id, "acme", true, model.TenantDomainPurposeAPI, "/v1/chat/completions"},
		{"/acme", f.tenant.Id, "acme", true, model.TenantDomainPurposeSite, "/"},
		{"/acme/", f.tenant.Id, "acme", true, model.TenantDomainPurposeSite, "/"},
		{"/", f.platform.Id, "", false, model.TenantDomainPurposeSite, "/"},
		{"/api/status", f.platform.Id, "", false, model.TenantDomainPurposeSite, "/api/status"},
		{"/setup", f.platform.Id, "", false, model.TenantDomainPurposeSite, "/setup"},
		{"/fast", f.platform.Id, "", false, model.TenantDomainPurposeSite, "/fast"},
		{"/ACME/api/status", f.platform.Id, "", false, model.TenantDomainPurposeSite, "/ACME/api/status"},
	}
	for _, tc := range cases {
		response := serveWrapped(t, engine, "localhost:3000", tc.path, nil)
		require.Equal(t, http.StatusOK, response.Code, tc.path)
		var body map[string]any
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body), tc.path)
		assert.EqualValues(t, tc.tenantID, body["tenant_id"], tc.path)
		assert.Equal(t, tc.code, body["code"], tc.path)
		assert.Equal(t, tc.pathMode, body["path_mode"], tc.path)
		assert.Equal(t, tc.purpose, body["purpose"], tc.path)
		assert.Equal(t, tc.rest, body["path"], tc.path)
	}
}

func TestPathModeIgnoresClientTenantHeader(t *testing.T) {
	f := setupPathModeFixture(t)
	engine := pathModeEngine()

	response := serveWrapped(t, engine, "localhost:3000", "/api/status", map[string]string{"X-Tenant": "acme"})
	require.Equal(t, http.StatusOK, response.Code)
	var body map[string]any
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	assert.EqualValues(t, f.platform.Id, body["tenant_id"])
	assert.Equal(t, false, body["path_mode"])
}

func TestPathModeRejectsDisabledTenantWithoutFallback(t *testing.T) {
	f := setupPathModeFixture(t)
	require.NoError(t, f.db.Model(f.tenant).Update("status", model.TenantStatusDisabled).Error)
	engine := pathModeEngine()

	for _, path := range []string{"/acme", "/acme/api/status", "/acme/v1/chat/completions"} {
		response := serveWrapped(t, engine, "localhost:3000", path, nil)
		assert.Equal(t, http.StatusForbidden, response.Code, path)
		var body map[string]any
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body), path)
		assert.Equal(t, "TENANT_INACTIVE", body["code"], path)
	}

	// The anonymous owner invitation flow remains reachable while disabled;
	// every other tenant route stays rejected rather than falling back.
	response := serveWrapped(t, engine, "localhost:3000", "/acme/owner-invitation?token=abc", nil)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var body map[string]any
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	assert.EqualValues(t, f.tenant.Id, body["tenant_id"])
	assert.Equal(t, "acme", body["code"])
	assert.Equal(t, true, body["path_mode"])
	assert.Equal(t, "/owner-invitation", body["path"])

	response = serveWrappedMethod(t, engine, http.MethodPost, "localhost:3000", "/acme/api/tenant/invitation/verify", nil)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	assert.EqualValues(t, f.tenant.Id, body["tenant_id"])
	assert.Equal(t, "/api/tenant/invitation/verify", body["path"])

	response = serveWrapped(t, engine, "localhost:3000", "/acme/api/tenant/settings", nil)
	assert.Equal(t, http.StatusForbidden, response.Code)
}

func TestPathModeWorksOnPlatformDomainButNotTenantDomain(t *testing.T) {
	f := setupResolverFixture(t)
	engine := pathModeEngine()

	// A platform domain still accepts a path-selected tenant.
	response := serveWrapped(t, engine, "platform.example.com", "/acme/api/status", nil)
	require.Equal(t, http.StatusOK, response.Code)
	var body map[string]any
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	assert.EqualValues(t, f.tenant.Id, body["tenant_id"])
	assert.Equal(t, "acme", body["code"])
	assert.Equal(t, true, body["path_mode"])

	// On a tenant's own domain the host stays authoritative and a path prefix
	// cannot switch tenants.
	response = serveWrapped(t, engine, "acme.example.com", "/acme/api/status", nil)
	require.Equal(t, http.StatusOK, response.Code)
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	assert.EqualValues(t, f.tenant.Id, body["tenant_id"])
	assert.Equal(t, "", body["code"])
	assert.Equal(t, false, body["path_mode"])
	assert.Equal(t, "/acme/api/status", body["path"])
}
