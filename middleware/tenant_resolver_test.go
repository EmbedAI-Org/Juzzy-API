package middleware

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type resolverFixture struct {
	db       *gorm.DB
	platform *model.Tenant
	tenant   *model.Tenant
	site     *model.TenantDomain
	api      *model.TenantDomain
}

func setupResolverFixture(t *testing.T) *resolverFixture {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "resolver.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Tenant{}, &model.TenantDomain{}, &model.TenantMember{}))
	oldDB, oldLog := model.DB, model.LOG_DB
	oldMain, oldLogType := model.DB, model.LOG_DB
	_ = oldMain
	_ = oldLogType
	model.DB, model.LOG_DB = db, db
	t.Cleanup(func() {
		model.DB, model.LOG_DB = oldDB, oldLog
	})
	now := time.Now().Unix()
	platform := &model.Tenant{Code: "platform", Type: model.TenantTypePlatform, Name: "Platform", PlatformName: "Platform Brand", Status: model.TenantStatusEnabled}
	require.NoError(t, db.Create(platform).Error)
	tenant := &model.Tenant{Code: "acme", Type: model.TenantTypeDistributor, Name: "Acme", PlatformName: "Acme Brand", Status: model.TenantStatusEnabled}
	require.NoError(t, db.Create(tenant).Error)
	platformSite := &model.TenantDomain{TenantId: &platform.Id, Host: "platform.example.com", PublicOrigin: "https://platform.example.com", Purpose: model.TenantDomainPurposeSite, Status: model.TenantDomainStatusActive, DomainVerifiedAt: &now, Version: 1}
	require.NoError(t, db.Create(platformSite).Error)
	platformAPI := &model.TenantDomain{TenantId: &platform.Id, Host: "api.platform.example.com", PublicOrigin: "https://api.platform.example.com", Purpose: model.TenantDomainPurposeAPI, Status: model.TenantDomainStatusActive, DomainVerifiedAt: &now, Version: 1}
	require.NoError(t, db.Create(platformAPI).Error)
	site := &model.TenantDomain{TenantId: &tenant.Id, Host: "acme.example.com", PublicOrigin: "https://acme.example.com", Purpose: model.TenantDomainPurposeSite, Status: model.TenantDomainStatusActive, DomainVerifiedAt: &now, Version: 1}
	require.NoError(t, db.Create(site).Error)
	api := &model.TenantDomain{TenantId: &tenant.Id, Host: "api.acme.example.com", PublicOrigin: "https://api.acme.example.com", Purpose: model.TenantDomainPurposeAPI, Status: model.TenantDomainStatusActive, DomainVerifiedAt: &now, Version: 1}
	require.NoError(t, db.Create(api).Error)
	require.NoError(t, db.Model(platform).Updates(map[string]any{"active_domain_id": platformSite.Id, "active_api_domain_id": platformAPI.Id}).Error)
	require.NoError(t, db.Model(tenant).Updates(map[string]any{"active_domain_id": site.Id, "active_api_domain_id": api.Id}).Error)
	return &resolverFixture{db: db, platform: platform, tenant: tenant, site: site, api: api}
}

func (f *resolverFixture) router(t *testing.T) (*gin.Engine, *TenantContext) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	var captured TenantContext
	var capturedOK bool
	router := gin.New()
	router.Use(TenantResolver())
	handler := func(c *gin.Context) {
		captured, capturedOK = GetTenantContext(c)
		c.Status(http.StatusOK)
	}
	router.GET("/api/status", handler)
	router.GET("/api/setup", handler)
	router.POST("/api/user/login", handler)
	router.Any("/v1/*path", handler)
	router.GET("/health", handler)
	router.GET("/", handler)
	router.GET("/owner-invitation", handler)
	router.GET("/assets/*path", handler)
	_ = &capturedOK
	return router, &captured
}

func serveResolver(t *testing.T, router *gin.Engine, method, host, path string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, "http://"+host+path, nil)
	request.Host = host
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

func TestResolverByPurpose(t *testing.T) {
	f := setupResolverFixture(t)
	router, ctx := f.router(t)

	assert.Equal(t, http.StatusOK, serveResolver(t, router, http.MethodGet, "acme.example.com", "/api/status", nil).Code)
	assert.Equal(t, f.tenant.Id, ctx.TenantID)
	assert.Equal(t, model.TenantDomainPurposeSite, ctx.Purpose)
	assert.Equal(t, "https://acme.example.com", ctx.PublicOrigin)

	assert.Equal(t, http.StatusOK, serveResolver(t, router, http.MethodPost, "api.acme.example.com", "/v1/chat/completions", nil).Code)
	assert.Equal(t, ctx.TenantID, f.tenant.Id)
	assert.Equal(t, model.TenantDomainPurposeAPI, ctx.Purpose)

	// Site and API hosts may not serve each other's routes.
	assert.Equal(t, http.StatusForbidden, serveResolver(t, router, http.MethodGet, "acme.example.com", "/v1/models", nil).Code)
	assert.Equal(t, http.StatusForbidden, serveResolver(t, router, http.MethodGet, "api.acme.example.com", "/api/status", nil).Code)
}

func TestResolverRejectsTenantHeader(t *testing.T) {
	f := setupResolverFixture(t)
	router, ctx := f.router(t)
	response := serveResolver(t, router, http.MethodGet, "acme.example.com", "/api/status", map[string]string{"X-Tenant": "999", "X-Tenant-Id": "999"})
	assert.Equal(t, http.StatusOK, response.Code)
	assert.Equal(t, f.tenant.Id, ctx.TenantID)

	response = serveResolver(t, router, http.MethodGet, "unknown.example.com", "/api/status", map[string]string{"X-Tenant": "acme"})
	assert.Equal(t, http.StatusNotFound, response.Code)
}

func TestResolverPendingSiteLimitsRoutes(t *testing.T) {
	f := setupResolverFixture(t)
	now := time.Now().Unix()
	pending := &model.TenantDomain{TenantId: &f.tenant.Id, Host: "pending.example.com", PublicOrigin: "https://pending.example.com", Purpose: model.TenantDomainPurposeSite, Status: model.TenantDomainStatusPending, DomainVerifiedAt: &now, Version: 1}
	require.NoError(t, f.db.Create(pending).Error)
	router, ctx := f.router(t)

	assert.Equal(t, http.StatusOK, serveResolver(t, router, http.MethodGet, "pending.example.com", "/api/status", nil).Code)
	assert.True(t, ctx.PendingSite)
	assert.Equal(t, http.StatusForbidden, serveResolver(t, router, http.MethodGet, "pending.example.com", "/api/setup", nil).Code)
	assert.Equal(t, http.StatusForbidden, serveResolver(t, router, http.MethodPost, "pending.example.com", "/api/user/login", nil).Code)
	assert.Equal(t, http.StatusForbidden, serveResolver(t, router, http.MethodGet, "pending.example.com", "/v1/models", nil).Code)
	assert.Equal(t, http.StatusOK, serveResolver(t, router, http.MethodGet, "pending.example.com", "/", nil).Code)
	assert.Equal(t, http.StatusOK, serveResolver(t, router, http.MethodGet, "pending.example.com", "/owner-invitation", nil).Code)
	assert.Equal(t, http.StatusOK, serveResolver(t, router, http.MethodGet, "pending.example.com", "/assets/app.js", nil).Code)
	assert.Equal(t, http.StatusForbidden, serveResolver(t, router, http.MethodGet, "pending.example.com", "/v1/chat/completions", nil).Code)

	unverified := &model.TenantDomain{TenantId: &f.tenant.Id, Host: "unverified.example.com", PublicOrigin: "https://unverified.example.com", Purpose: model.TenantDomainPurposeSite, Status: model.TenantDomainStatusPending, Version: 1}
	require.NoError(t, f.db.Create(unverified).Error)
	assert.Equal(t, http.StatusForbidden, serveResolver(t, router, http.MethodGet, "unverified.example.com", "/api/status", nil).Code)

	pendingAPI := &model.TenantDomain{TenantId: &f.tenant.Id, Host: "pending-api.example.com", PublicOrigin: "https://pending-api.example.com", Purpose: model.TenantDomainPurposeAPI, Status: model.TenantDomainStatusPending, DomainVerifiedAt: &now, Version: 1}
	require.NoError(t, f.db.Create(pendingAPI).Error)
	assert.Equal(t, http.StatusForbidden, serveResolver(t, router, http.MethodGet, "pending-api.example.com", "/api/status", nil).Code)
}

func TestResolverDomainStates(t *testing.T) {
	f := setupResolverFixture(t)
	now := time.Now().Unix()
	future := now + 3600
	past := now - 1

	grace := &model.TenantDomain{TenantId: &f.tenant.Id, Host: "grace.example.com", PublicOrigin: "https://grace.example.com", Purpose: model.TenantDomainPurposeAPI, Status: model.TenantDomainStatusGrace, GraceUntil: &future, DomainVerifiedAt: &now, Version: 1}
	require.NoError(t, f.db.Create(grace).Error)
	expired := &model.TenantDomain{TenantId: &f.tenant.Id, Host: "expired.example.com", PublicOrigin: "https://expired.example.com", Purpose: model.TenantDomainPurposeAPI, Status: model.TenantDomainStatusGrace, GraceUntil: &past, DomainVerifiedAt: &now, Version: 1}
	require.NoError(t, f.db.Create(expired).Error)
	graceSite := &model.TenantDomain{TenantId: &f.tenant.Id, Host: "grace-site.example.com", PublicOrigin: "https://grace-site.example.com", Purpose: model.TenantDomainPurposeSite, Status: model.TenantDomainStatusGrace, GraceUntil: &future, DomainVerifiedAt: &now, Version: 1}
	require.NoError(t, f.db.Create(graceSite).Error)
	retired := &model.TenantDomain{TenantId: &f.tenant.Id, Host: "retired.example.com", PublicOrigin: "https://retired.example.com", Purpose: model.TenantDomainPurposeSite, Status: model.TenantDomainStatusRetired, DomainVerifiedAt: &now, Version: 1}
	require.NoError(t, f.db.Create(retired).Error)
	released := &model.TenantDomain{TenantId: &f.tenant.Id, Host: "released.example.com", PublicOrigin: "https://released.example.com", Purpose: model.TenantDomainPurposeSite, Status: model.TenantDomainStatusReleased, DomainVerifiedAt: &now, Version: 1}
	require.NoError(t, f.db.Create(released).Error)

	router, ctx := f.router(t)
	assert.Equal(t, http.StatusOK, serveResolver(t, router, http.MethodGet, "grace.example.com", "/v1/models", nil).Code)
	assert.Equal(t, f.tenant.Id, ctx.TenantID)
	assert.Equal(t, http.StatusForbidden, serveResolver(t, router, http.MethodGet, "grace.example.com", "/api/status", nil).Code)
	assert.Equal(t, http.StatusForbidden, serveResolver(t, router, http.MethodGet, "expired.example.com", "/v1/models", nil).Code)
	assert.Equal(t, http.StatusForbidden, serveResolver(t, router, http.MethodGet, "grace-site.example.com", "/api/status", nil).Code)
	assert.Equal(t, http.StatusForbidden, serveResolver(t, router, http.MethodGet, "retired.example.com", "/api/status", nil).Code)
	assert.Equal(t, http.StatusForbidden, serveResolver(t, router, http.MethodGet, "released.example.com", "/api/status", nil).Code)

	// Disabling the tenant immediately rejects grace hosts too.
	require.NoError(t, f.db.Model(f.tenant).Update("status", model.TenantStatusDisabled).Error)
	assert.Equal(t, http.StatusForbidden, serveResolver(t, router, http.MethodGet, "grace.example.com", "/v1/models", nil).Code)
	assert.Equal(t, http.StatusForbidden, serveResolver(t, router, http.MethodGet, "acme.example.com", "/api/status", nil).Code)
}

func TestResolverRejectsInconsistentPointer(t *testing.T) {
	f := setupResolverFixture(t)
	// Active site domain that is not the tenant's active_domain_id.
	other := &model.TenantDomain{TenantId: &f.tenant.Id, Host: "orphan.example.com", PublicOrigin: "https://orphan.example.com", Purpose: model.TenantDomainPurposeSite, Status: model.TenantDomainStatusActive, DomainVerifiedAt: ptrNow(), Version: 1}
	require.NoError(t, f.db.Create(other).Error)
	router, _ := f.router(t)
	assert.Equal(t, http.StatusForbidden, serveResolver(t, router, http.MethodGet, "orphan.example.com", "/api/status", nil).Code)

	// Clearing the pointer leaves the active row unbound and must reject.
	require.NoError(t, f.db.Model(f.tenant).Update("active_domain_id", nil).Error)
	assert.Equal(t, http.StatusForbidden, serveResolver(t, router, http.MethodGet, "acme.example.com", "/api/status", nil).Code)
}

func TestResolverLocalPlatformMode(t *testing.T) {
	f := setupResolverFixture(t)
	require.NoError(t, f.db.Model(f.platform).Updates(map[string]any{"active_domain_id": nil, "active_api_domain_id": nil}).Error)
	router, ctx := f.router(t)

	// With no platform domains, any host enters the platform tenant locally.
	assert.Equal(t, http.StatusOK, serveResolver(t, router, http.MethodGet, "localhost:3000", "/api/status", nil).Code)
	assert.Equal(t, f.platform.Id, ctx.TenantID)
	assert.True(t, ctx.LocalPlatform)
	assert.Equal(t, "Platform Brand", ctx.PlatformName)
	assert.Equal(t, http.StatusOK, serveResolver(t, router, http.MethodGet, "anything.invalid", "/v1/models", nil).Code)
}

func TestResolverHealthBypass(t *testing.T) {
	f := setupResolverFixture(t)
	router, ctx := f.router(t)
	assert.Equal(t, http.StatusOK, serveResolver(t, router, http.MethodGet, "unknown.example.com", "/health", nil).Code)
	assert.Equal(t, int64(0), ctx.TenantID)
}

func TestIsRelayPathLegacyMidjourneyMode(t *testing.T) {
	cases := map[string]bool{
		"/mj":                     true,
		"/mj/submit/imagine":      true,
		"/fast/mj":                true,
		"/fast/mj/submit/imagine": true,
		"/relax/mj/task/1/fetch":  true,
		"/v1/chat/completions":    true,
		"/api/mj":                 false,
		"/api/mj/":                false,
		"/api/mj/self":            false,
		"/api/status":             false,
		"/":                       false,
	}
	for path, want := range cases {
		assert.Equal(t, want, IsRelayPath(path), path)
	}
}

func TestResolverModeMjRelayRouting(t *testing.T) {
	setupResolverFixture(t)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(TenantResolver())
	handler := func(c *gin.Context) { c.Status(http.StatusOK) }
	router.POST("/mj/submit/imagine", handler)
	router.POST("/:mode/mj/submit/imagine", handler)
	router.GET("/api/mj/self", handler)

	assert.Equal(t, http.StatusOK, serveResolver(t, router, http.MethodPost, "api.acme.example.com", "/fast/mj/submit/imagine", nil).Code)
	assert.Equal(t, http.StatusOK, serveResolver(t, router, http.MethodPost, "api.acme.example.com", "/mj/submit/imagine", nil).Code)
	assert.Equal(t, http.StatusForbidden, serveResolver(t, router, http.MethodPost, "acme.example.com", "/fast/mj/submit/imagine", nil).Code)
	assert.Equal(t, http.StatusForbidden, serveResolver(t, router, http.MethodPost, "acme.example.com", "/mj/submit/imagine", nil).Code)
	assert.Equal(t, http.StatusOK, serveResolver(t, router, http.MethodGet, "acme.example.com", "/api/mj/self", nil).Code)
	assert.Equal(t, http.StatusForbidden, serveResolver(t, router, http.MethodGet, "api.acme.example.com", "/api/mj/self", nil).Code)
}

func ptrNow() *int64 {
	now := time.Now().Unix()
	return &now
}
