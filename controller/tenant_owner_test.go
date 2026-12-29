package controller

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func tenantOwnerTestContext(t *testing.T, tenantID int64, method, path, body string) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(method, path, strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	middleware.SetTenantContext(c, middleware.TenantContext{
		TenantID: tenantID, TenantType: model.TenantTypeDistributor,
		Purpose: model.TenantDomainPurposeSite, PlatformName: "tenant",
	})
	return c, recorder
}

func tenantOwnerAuthRouter() *gin.Engine {
	router := gin.New()
	router.Use(middleware.RequestId(), middleware.AccessTokenAudit())
	api := router.Group("/api")
	api.Use(func(c *gin.Context) {
		tenantID, _ := parseTestTenantHeader(c)
		middleware.SetTenantContext(c, middleware.TenantContext{
			TenantID: tenantID, TenantType: model.TenantTypeDistributor,
			Purpose: model.TenantDomainPurposeSite,
		})
		c.Next()
	})
	tenant := api.Group("/tenant")
	tenant.Use(middleware.TenantOwnerAuth(), middleware.TenantPermission(authz.TenantBrandRead))
	tenant.GET("/brand", GetTenantBrand)
	platform := api.Group("/admin")
	platform.Use(middleware.PlatformAdminAuth())
	platform.GET("/ping", func(c *gin.Context) { common.ApiSuccess(c, gin.H{"pong": true}) })
	return router
}

func parseTestTenantHeader(c *gin.Context) (int64, bool) {
	raw := c.GetHeader("X-Test-Tenant")
	var id int64
	if raw == "" {
		return 0, false
	}
	_, err := fmt.Sscanf(raw, "%d", &id)
	return id, err == nil
}

func tenantOwnerRequest(router http.Handler, token string, tenantID int64, path string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, path, nil)
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("X-Test-Tenant", fmt.Sprintf("%d", tenantID))
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func TestTenantOwnerAuthScopeAndPermissionRevocation(t *testing.T) {
	f := setupTenantAdminTest(t)
	previousSecret := common.SessionSecret
	common.SessionSecret = "tenant-owner-scope-test-secret"
	t.Cleanup(func() { common.SessionSecret = previousSecret })
	require.NoError(t, f.db.AutoMigrate(&model.CasbinRule{}, &model.AuthzRole{}))
	require.NoError(t, authz.Init(f.db))
	tenantA := f.newSubdomainTenant(t, "alpha", "alpha")
	tenantB := f.newSubdomainTenant(t, "beta", "beta")
	ownerA := f.createActiveOwner(t, tenantA, "owner-a@example.test")
	ownerB := f.createActiveOwner(t, tenantB, "owner-b@example.test")
	profileA, err := model.GetSelfUserById(ownerA.Id)
	require.NoError(t, err)
	assert.Equal(t, tenantA.Id, profileA.TenantId)
	assert.Equal(t, true, buildSelfUserData(profileA)["is_management_account"])
	profileB, err := model.GetSelfUserById(ownerB.Id)
	require.NoError(t, err)
	assert.Equal(t, tenantB.Id, profileB.TenantId)
	assert.Equal(t, true, buildSelfUserData(profileB)["is_management_account"])
	memberA := model.User{TenantId: tenantA.Id, Username: "member-a", Email: "member-a@example.test", AffCode: "member-a-aff", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, AuthVersion: 1}
	require.NoError(t, f.db.Create(&memberA).Error)
	require.NoError(t, f.db.Create(&model.TenantMember{TenantId: tenantA.Id, UserId: memberA.Id, Role: "member"}).Error)

	tokenOwnerA := issueTenantOwnerTestSession(t, ownerA.Id, "owner-a")
	tokenOwnerB := issueTenantOwnerTestSession(t, ownerB.Id, "owner-b")
	tokenMemberA := issueTenantOwnerTestSession(t, memberA.Id, "member-a")

	router := tenantOwnerAuthRouter()

	assert.Equal(t, http.StatusOK, tenantOwnerRequest(router, tokenOwnerA, tenantA.Id, "/api/tenant/brand").Code)
	assert.Equal(t, http.StatusForbidden, tenantOwnerRequest(router, tokenMemberA, tenantA.Id, "/api/tenant/brand").Code)
	resp := tenantOwnerRequest(router, tokenOwnerB, tenantA.Id, "/api/tenant/brand")
	assert.Equal(t, http.StatusForbidden, resp.Code)
	assert.Contains(t, resp.Body.String(), "AUTH_TENANT_MISMATCH")

	// Revoking the tenant-scoped permission denies the owner immediately.
	require.NoError(t, authz.SetUserPermissions(tenantA.Id, ownerA.Id, authz.PermissionsMap{
		authz.ResourceTenantBrand: {authz.ActionRead: false},
	}))
	assert.Equal(t, http.StatusForbidden, tenantOwnerRequest(router, tokenOwnerA, tenantA.Id, "/api/tenant/brand").Code)

	// Platform admin routes reject tenant owners and non-platform admins.
	platformAdmin := model.User{TenantId: f.platform.Id, Username: "platform-admin", Email: "platform-admin@example.test", AffCode: "platform-admin-aff", Role: common.RoleAdminUser, Status: common.UserStatusEnabled, AuthVersion: 1}
	require.NoError(t, f.db.Create(&platformAdmin).Error)
	tokenPlatformAdmin := issueTenantOwnerTestSession(t, platformAdmin.Id, "platform-admin")
	assert.Equal(t, http.StatusOK, tenantOwnerRequest(router, tokenPlatformAdmin, 0, "/api/admin/ping").Code)
	assert.Equal(t, http.StatusForbidden, tenantOwnerRequest(router, tokenOwnerA, tenantA.Id, "/api/admin/ping").Code)
}

func TestTenantBrandAndSettingsIsolation(t *testing.T) {
	f := setupTenantAdminTest(t)
	tenantA, _, err := model.CreateTenant(model.CreateTenantInput{
		Code: "branda", Type: model.TenantTypeDistributor, Name: "Brand A",
		PlatformName: "Alpha Root Brand", LogoUrl: "https://alpha.example/root-logo.png",
		Prefix: "branda", RootDomain: "example.test",
	})
	require.NoError(t, err)
	tenantB, _, err := model.CreateTenant(model.CreateTenantInput{
		Code: "brandb", Type: model.TenantTypeDistributor, Name: "Brand B",
		PlatformName: "Beta Root Brand", LogoUrl: "https://beta.example/root-logo.png",
		Prefix: "brandb", RootDomain: "example.test",
	})
	require.NoError(t, err)
	ownerA := f.createActiveOwner(t, tenantA, "owner-brand-a@example.test")
	ownerB := f.createActiveOwner(t, tenantB, "owner-brand-b@example.test")

	// Root-created tenant brand columns are the fallback when no override exists.
	cBDefault, recBDefault := tenantOwnerTestContext(t, tenantB.Id, http.MethodGet, "/api/tenant/brand", "")
	cBDefault.Set("id", ownerB.Id)
	GetTenantBrand(cBDefault)
	require.Equal(t, http.StatusOK, recBDefault.Code, recBDefault.Body.String())
	var defaultPayload struct {
		Values map[string]json.RawMessage `json:"values"`
	}
	require.NoError(t, json.Unmarshal(extractDataField(t, recBDefault.Body.Bytes()), &defaultPayload))
	var defaultName, defaultLogo string
	require.NoError(t, json.Unmarshal(defaultPayload.Values["brand.platform_name"], &defaultName))
	require.NoError(t, json.Unmarshal(defaultPayload.Values["brand.logo_url"], &defaultLogo))
	assert.Equal(t, "Beta Root Brand", defaultName)
	assert.Equal(t, "https://beta.example/root-logo.png", defaultLogo)
	statusBDefault := getTenantStatus(t, tenantB.Id, "brandb.example.test")
	assert.Equal(t, "Beta Root Brand", statusBDefault["system_name"])
	assert.Equal(t, "https://beta.example/root-logo.png", statusBDefault["logo"])

	c, rec := tenantOwnerTestContext(t, tenantA.Id, http.MethodPut, "/api/tenant/brand",
		`{"brand.platform_name":"Alpha Mall","brand.logo_url":"https://alpha.example/logo.png","console.announcements_enabled":false}`)
	c.Set("id", ownerA.Id)
	c.Set("role", common.RoleCommonUser)
	UpdateTenantBrand(c)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	// Tenant B is untouched and still resolves the deployment default.
	cB, recB := tenantOwnerTestContext(t, tenantB.Id, http.MethodGet, "/api/tenant/brand", "")
	cB.Set("id", ownerB.Id)
	GetTenantBrand(cB)
	require.Equal(t, http.StatusOK, recB.Code, recB.Body.String())
	var payload struct {
		Values map[string]json.RawMessage `json:"values"`
	}
	require.NoError(t, json.Unmarshal(extractDataField(t, recB.Body.Bytes()), &payload))
	var brandName string
	require.NoError(t, json.Unmarshal(payload.Values["brand.platform_name"], &brandName))
	assert.NotEqual(t, "Alpha Mall", brandName)

	// GetStatus exposes each tenant's own brand name and logo.
	statusA := getTenantStatus(t, tenantA.Id, "alpha.example.test")
	statusB := getTenantStatus(t, tenantB.Id, "beta.example.test")
	assert.Equal(t, "Alpha Mall", statusA["system_name"])
	assert.Equal(t, "https://alpha.example/logo.png", statusA["logo"])
	assert.Equal(t, false, statusA["announcements_enabled"])
	assert.NotEqual(t, "Alpha Mall", statusB["system_name"])
	assert.Equal(t, "Beta Root Brand", statusB["system_name"])
	assert.Equal(t, "https://beta.example/root-logo.png", statusB["logo"])

	// Global-only and root-managed keys are rejected; invalid value types too.
	cReject, recReject := tenantOwnerTestContext(t, tenantA.Id, http.MethodPut, "/api/tenant/brand",
		`{"oauth.github_client_secret":"leak"}`)
	UpdateTenantBrand(cReject)
	assert.Equal(t, http.StatusForbidden, recReject.Code)
	cReject2, recReject2 := tenantOwnerTestContext(t, tenantA.Id, http.MethodGet, "/api/tenant/settings", "")
	GetTenantSettings(cReject2)
	require.Equal(t, http.StatusOK, recReject2.Code)
	assert.NotContains(t, recReject2.Body.String(), "oauth.github_client_secret")
	assert.NotContains(t, recReject2.Body.String(), "payment.epay_key")

	cBadType, recBadType := tenantOwnerTestContext(t, tenantA.Id, http.MethodPut, "/api/tenant/brand",
		`{"brand.platform_name":123}`)
	UpdateTenantBrand(cBadType)
	assert.Equal(t, http.StatusBadRequest, recBadType.Code)

	cRootManaged, recRootManaged := tenantOwnerTestContext(t, tenantA.Id, http.MethodGet, "/api/tenant/settings", "")
	GetTenantSettings(cRootManaged)
	require.Equal(t, http.StatusOK, recRootManaged.Code)
	assert.Contains(t, recRootManaged.Body.String(), "security.turnstile_enabled")
}

func TestTenantNavigationOverridesReachStatus(t *testing.T) {
	f := setupTenantAdminTest(t)
	tenant, _, err := model.CreateTenant(model.CreateTenantInput{
		Code: "navtenant", Type: model.TenantTypeDistributor, Name: "Nav Tenant",
		Prefix: "navtenant", RootDomain: "example.test",
	})
	require.NoError(t, err)
	owner := f.createActiveOwner(t, tenant, "owner-nav@example.test")

	// Fresh tenant defaults are valid JSON objects/arrays, not JSON-encoded strings.
	cDefault, recDefault := tenantOwnerTestContext(t, tenant.Id, http.MethodGet, "/api/tenant/settings", "")
	cDefault.Set("id", owner.Id)
	GetTenantSettings(cDefault)
	require.Equal(t, http.StatusOK, recDefault.Code, recDefault.Body.String())
	var defaultPayload struct {
		Values map[string]json.RawMessage `json:"values"`
	}
	require.NoError(t, json.Unmarshal(extractDataField(t, recDefault.Body.Bytes()), &defaultPayload))
	require.NotEmpty(t, defaultPayload.Values["navigation.header_nav_modules"])
	assert.Equal(t, byte('{'), defaultPayload.Values["navigation.header_nav_modules"][0])
	require.NotEmpty(t, defaultPayload.Values["navigation.sidebar_modules_admin"])
	assert.Equal(t, byte('{'), defaultPayload.Values["navigation.sidebar_modules_admin"][0])
	require.NotEmpty(t, defaultPayload.Values["console.announcements"])
	assert.Equal(t, byte('['), defaultPayload.Values["console.announcements"][0])
	require.NotEmpty(t, defaultPayload.Values["console.faq"])
	assert.Equal(t, byte('['), defaultPayload.Values["console.faq"][0])

	// Save the same object/array payload the tenant console editor sends.
	payload := `{"values":{` +
		`"navigation.header_nav_modules":{"home":true,"pricing":{"enabled":false,"requireAuth":true}},` +
		`"navigation.sidebar_modules_admin":{"admin":{"enabled":true,"models":false},"console":{"enabled":false,"log":true}},` +
		`"console.announcements":[{"content":"Tenant notice","publishDate":"2026-01-01T00:00:00Z","type":"default"}],` +
		`"console.faq":[{"question":"Q?","answer":"A!"}]}}`
	cSave, recSave := tenantOwnerTestContext(t, tenant.Id, http.MethodPut, "/api/tenant/settings", payload)
	cSave.Set("id", owner.Id)
	UpdateTenantSettings(cSave)
	require.Equal(t, http.StatusOK, recSave.Code, recSave.Body.String())

	// Stored overrides keep the raw object/array format.
	rawHeader, ok, err := model.GetTenantSetting(tenant.Id, "navigation.header_nav_modules")
	require.NoError(t, err)
	require.True(t, ok)
	assert.JSONEq(t, `{"home":true,"pricing":{"enabled":false,"requireAuth":true}}`, rawHeader)
	rawSidebar, ok, err := model.GetTenantSetting(tenant.Id, "navigation.sidebar_modules_admin")
	require.NoError(t, err)
	require.True(t, ok)
	assert.JSONEq(t, `{"admin":{"enabled":true,"models":false},"console":{"enabled":false,"log":true}}`, rawSidebar)

	// Status exposes navigation as JSON text so the web menus can parse it.
	status := getTenantStatus(t, tenant.Id, "navtenant.example.test")
	headerText, ok := status["HeaderNavModules"].(string)
	require.True(t, ok, "HeaderNavModules should be a JSON string, got %T", status["HeaderNavModules"])
	var header map[string]any
	require.NoError(t, json.Unmarshal([]byte(headerText), &header))
	assert.Equal(t, true, header["home"])
	pricing, ok := header["pricing"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, false, pricing["enabled"])
	assert.Equal(t, true, pricing["requireAuth"])
	sidebarText, ok := status["SidebarModulesAdmin"].(string)
	require.True(t, ok, "SidebarModulesAdmin should be a JSON string, got %T", status["SidebarModulesAdmin"])
	var sidebar map[string]map[string]any
	require.NoError(t, json.Unmarshal([]byte(sidebarText), &sidebar))
	assert.Equal(t, false, sidebar["admin"]["models"])
	assert.Equal(t, false, sidebar["console"]["enabled"])
	announcements, ok := status["announcements"].([]any)
	require.True(t, ok)
	require.Len(t, announcements, 1)
	assert.Equal(t, "Tenant notice", announcements[0].(map[string]any)["content"])
	faq, ok := status["faq"].([]any)
	require.True(t, ok)
	require.Len(t, faq, 1)
	assert.Equal(t, "Q?", faq[0].(map[string]any)["question"])

	// Legacy JSON-encoded string writes normalize to the same storage format.
	require.NoError(t, model.SetTenantSetting(tenant.Id, "navigation.header_nav_modules", `"{\"home\":false,\"pricing\":{\"enabled\":true,\"requireAuth\":false}}"`))
	rawHeader, ok, err = model.GetTenantSetting(tenant.Id, "navigation.header_nav_modules")
	require.NoError(t, err)
	require.True(t, ok)
	assert.JSONEq(t, `{"home":false,"pricing":{"enabled":true,"requireAuth":false}}`, rawHeader)
	status = getTenantStatus(t, tenant.Id, "navtenant.example.test")
	headerText, ok = status["HeaderNavModules"].(string)
	require.True(t, ok)
	require.NoError(t, json.Unmarshal([]byte(headerText), &header))
	assert.Equal(t, false, header["home"])
}

func extractDataField(t *testing.T, body []byte) []byte {
	t.Helper()
	var wrapper struct {
		Data json.RawMessage `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &wrapper))
	return wrapper.Data
}

func getTenantStatus(t *testing.T, tenantID int64, host string) map[string]any {
	t.Helper()
	c, recorder := tenantOwnerTestContext(t, tenantID, http.MethodGet, "/api/status", "")
	c.Request.Host = host
	GetStatus(c)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	var wrapper struct {
		Data map[string]any `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &wrapper))
	return wrapper.Data
}

func issueTenantOwnerTestSession(t *testing.T, userID int, sid string) string {
	t.Helper()
	var user model.User
	require.NoError(t, model.DB.First(&user, userID).Error)
	now := time.Now().Unix()
	require.NoError(t, model.CreateUserSession(&model.UserSession{
		SID: sid, UserID: userID, Version: 1, UserAuthVersion: user.AuthVersion,
		Status: model.UserSessionStatusActive, RefreshHash: "refresh-" + sid,
		LoginMethod: "password", LastActiveAt: now, ExpiresAt: now + 3600,
	}))
	identity := service.AuthIdentity{UserID: userID, SessionID: sid, UserAuthVersion: user.AuthVersion, SessionVersion: 1}
	jwt, _, err := service.IssueAccessToken(identity)
	require.NoError(t, err)
	return jwt
}

func TestGetStatusPathModeReturnsTenantCodeAndAddresses(t *testing.T) {
	f := setupTenantAdminTest(t)
	tenant, _, err := model.CreateTenant(model.CreateTenantInput{
		Code: "pathtenant", Type: model.TenantTypeDistributor, Name: "Path Tenant",
	})
	require.NoError(t, err)

	c, recorder := tenantOwnerTestContext(t, tenant.Id, http.MethodGet, "/api/status", "")
	c.Request.Host = "panel.test:3000"
	middleware.SetTenantContext(c, middleware.TenantContext{
		TenantID: tenant.Id, TenantType: tenant.Type, PlatformName: "Path Tenant",
		PathMode: true, TenantCode: tenant.Code, PathPrefix: "/" + tenant.Code,
		Purpose: model.TenantDomainPurposeSite, Host: "panel.test:3000",
	})
	GetStatus(c)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	var wrapper struct {
		Data map[string]any `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &wrapper))
	assert.Equal(t, "pathtenant", wrapper.Data["tenant_code"])
	assert.Equal(t, "http://panel.test:3000/pathtenant", wrapper.Data["server_address"])
	assert.Equal(t, "http://panel.test:3000/pathtenant", wrapper.Data["api_origin"])
	_ = f
}

func TestCreateOwnerInvitationUsesRequestOriginInPathMode(t *testing.T) {
	setupTenantAdminTest(t)
	tenant, _, err := model.CreateTenant(model.CreateTenantInput{
		Code: "invitepath", Type: model.TenantTypeDistributor, Name: "Invite Path",
	})
	require.NoError(t, err)

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "http://panel.test:3000/api/admin/tenants/1/owner-invitations", strings.NewReader(`{"email":"owner@invitepath.test"}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Request.Host = "panel.test:3000"
	c.Params = gin.Params{{Key: "id", Value: fmt.Sprintf("%d", tenant.Id)}}
	c.Set("id", 1)
	CreateTenantOwnerInvitation(c)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())

	var wrapper struct {
		Data model.OwnerInvitationResult `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &wrapper))
	assert.Empty(t, wrapper.Data.SiteHost)
	assert.Equal(t, "http://panel.test:3000/invitepath", wrapper.Data.SiteOrigin)
	assert.Equal(t, "/owner-invitation?token="+wrapper.Data.Token, wrapper.Data.ActivationPath)
}
