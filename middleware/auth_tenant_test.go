package middleware

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type tenantAuthFixture struct {
	userA   *model.User
	userB   *model.User
	jwtA    string
	jwtB    string
	patA    string
	patB    string
	keyA    string
	keyB    string
	tenantA *model.Tenant
	tenantB *model.Tenant
}

func setupTenantAuthFixture(t *testing.T) *tenantAuthFixture {
	t.Helper()
	require.NoError(t, i18n.Init())
	setupDashboardAuthMiddlewareTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.TenantMember{}, &model.Token{}, &model.AuthFlow{}))
	t.Setenv("LOG_SQL_DSN", "")
	require.NoError(t, model.InitLogDB())

	tenantA := &model.Tenant{Code: "auth-a", Type: model.TenantTypeDistributor, Name: "A", Status: model.TenantStatusEnabled}
	require.NoError(t, model.DB.Create(tenantA).Error)
	tenantB := &model.Tenant{Code: "auth-b", Type: model.TenantTypeDistributor, Name: "B", Status: model.TenantStatusEnabled}
	require.NoError(t, model.DB.Create(tenantB).Error)

	createUser := func(username string, tenant *model.Tenant, role int) (*model.User, string, string, string) {
		user := &model.User{Username: username, Password: "placeholder", Role: role, Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1, AffCode: username + "-aff", TenantId: tenant.Id}
		require.NoError(t, model.DB.Create(user).Error)
		now := time.Now().Unix()
		session := &model.UserSession{SID: username + "-sid", UserID: user.Id, TenantId: tenant.Id, Version: 1, UserAuthVersion: user.AuthVersion, Status: model.UserSessionStatusActive, RefreshHash: "r-" + username, LoginMethod: "password", LastActiveAt: now, ExpiresAt: now + 3600}
		require.NoError(t, model.CreateUserSession(session))
		jwt, _, err := service.IssueAccessToken(service.AuthIdentity{UserID: user.Id, SessionID: session.SID, UserAuthVersion: user.AuthVersion, SessionVersion: session.Version})
		require.NoError(t, err)
		patRaw, pat := createMiddlewareScopedToken(t, user.Id, 0, "profile:read")
		_ = pat
		key := strings.ReplaceAll(username, "-", "") + "apikey"
		require.NoError(t, model.DB.Create(&model.Token{UserId: user.Id, Key: key, Name: username + " key", Status: common.TokenStatusEnabled, ExpiredTime: -1, UnlimitedQuota: true}).Error)
		return user, jwt, patRaw, key
	}
	userA, jwtA, patA, keyA := createUser("tenant-a-user", tenantA, common.RoleAdminUser)
	userB, jwtB, patB, keyB := createUser("tenant-b-user", tenantB, common.RoleAdminUser)
	return &tenantAuthFixture{userA: userA, userB: userB, jwtA: jwtA, jwtB: jwtB, patA: patA, patB: patB, keyA: keyA, keyB: keyB, tenantA: tenantA, tenantB: tenantB}
}

func tenantRouter(entry int64) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		SetTenantContext(c, TenantContext{TenantID: entry, Purpose: model.TenantDomainPurposeSite})
		c.Next()
	})
	router.GET("/api/user/self", UserAuth(), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"id": c.GetInt("id"), "use_access_token": c.GetBool("use_access_token")})
	})
	router.GET("/optional", TryUserAuth(), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"id": c.GetInt("id")})
	})
	router.GET("/v1/chat/completions", TokenAuth(), writeRelayTenantContext)
	router.POST("/pg/chat/completions", UserAuth(), writeRelayTenantContext)
	router.GET("/token-or-user", TokenOrUserAuth(), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"id": c.GetInt("id")})
	})
	return router
}

func writeRelayTenantContext(c *gin.Context) {
	info, err := relaycommon.GenRelayInfo(c, types.RelayFormatOpenAI, nil, nil)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"id":                 c.GetInt("id"),
		"entry_tenant_id":    EntryTenantID(c),
		"customer_tenant_id": info.CustomerTenantId,
		"using_group":        info.UsingGroup,
	})
}

func bearerCall(router *gin.Engine, path, token string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, path, nil)
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Accept-Language", "en")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

func bearerPostCall(router *gin.Engine, path, token, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept-Language", "en")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

func TestTokenCrossTenantRejected(t *testing.T) {
	f := setupTenantAuthFixture(t)
	routerA := tenantRouter(f.tenantA.Id)
	routerB := tenantRouter(f.tenantB.Id)

	// Sessions: same tenant accepted, other tenant rejected.
	require.Equal(t, http.StatusOK, bearerCall(routerA, "/api/user/self", f.jwtA).Code)
	crossSession := bearerCall(routerA, "/api/user/self", f.jwtB)
	require.Equal(t, http.StatusForbidden, crossSession.Code, crossSession.Body.String())
	assert.Contains(t, crossSession.Body.String(), "AUTH_TENANT_MISMATCH")
	require.Equal(t, http.StatusOK, bearerCall(routerB, "/api/user/self", f.jwtB).Code)

	// PAT: same tenant accepted, other tenant rejected.
	patResp := bearerCall(routerA, "/api/user/self", f.patA)
	require.Equal(t, http.StatusOK, patResp.Code, patResp.Body.String())
	crossPAT := bearerCall(routerA, "/api/user/self", f.patB)
	require.Equal(t, http.StatusForbidden, crossPAT.Code, crossPAT.Body.String())
	assert.Contains(t, crossPAT.Body.String(), "AUTH_TENANT_MISMATCH")

	// Optional auth stays anonymous on cross-tenant PAT.
	optional := bearerCall(routerA, "/optional", f.patB)
	require.Equal(t, http.StatusOK, optional.Code)
	assert.NotContains(t, optional.Body.String(), `"id":`+strconv.Itoa(f.userB.Id)+"}")
	assert.Contains(t, optional.Body.String(), `"id":0`)

	// Model API keys: same tenant accepted, other tenant rejected.
	require.Equal(t, http.StatusOK, bearerCall(routerA, "/v1/chat/completions", "sk-"+f.keyA).Code)
	crossKey := bearerCall(routerA, "/v1/chat/completions", "sk-"+f.keyB)
	assert.Equal(t, http.StatusUnauthorized, crossKey.Code, crossKey.Body.String())
}

func TestCommonUserPATRejectedByDashboardAuth(t *testing.T) {
	f := setupTenantAuthFixture(t)
	require.NoError(t, model.DB.Model(f.userA).Update("role", common.RoleCommonUser).Error)
	require.NoError(t, model.PublishUserAuthCache(f.userA.Id))
	routerA := tenantRouter(f.tenantA.Id)
	response := bearerCall(routerA, "/api/user/self", f.patA)
	require.Equal(t, http.StatusForbidden, response.Code, response.Body.String())
	assert.Contains(t, response.Body.String(), "ACCESS_TOKEN_MANAGEMENT_ONLY")
}

func TestSessionPATTenantConsistency(t *testing.T) {
	f := setupTenantAuthFixture(t)
	routerA := tenantRouter(f.tenantA.Id)
	routerB := tenantRouter(f.tenantB.Id)

	// A session whose recorded tenant differs from its user's tenant is rejected.
	mismatchedSession := &model.UserSession{
		SID: "mismatched-a-session", UserID: f.userA.Id, TenantId: f.tenantB.Id,
		Version: 1, UserAuthVersion: f.userA.AuthVersion, Status: model.UserSessionStatusActive,
		RefreshHash: "r-mismatched-a", LoginMethod: "password",
		LastActiveAt: time.Now().Unix(), ExpiresAt: time.Now().Unix() + 3600,
	}
	require.NoError(t, model.CreateUserSession(mismatchedSession))
	mismatchedJWT, _, err := service.IssueAccessToken(service.AuthIdentity{
		UserID: f.userA.Id, SessionID: mismatchedSession.SID,
		UserAuthVersion: f.userA.AuthVersion, SessionVersion: mismatchedSession.Version,
	})
	require.NoError(t, err)
	response := bearerCall(routerA, "/api/user/self", mismatchedJWT)
	require.Contains(t, []int{http.StatusUnauthorized, http.StatusForbidden}, response.Code, response.Body.String())
	assert.Contains(t, response.Body.String(), "AUTH_SESSION_REVOKED")

	// A PAT row whose tenant disagrees with the user's tenant is rejected.
	require.NoError(t, model.DB.Model(&model.UserAccessToken{}).
		Where("user_id = ?", f.userA.Id).Update("tenant_id", f.tenantB.Id).Error)
	response = bearerCall(routerA, "/api/user/self", f.patA)
	require.Equal(t, http.StatusForbidden, response.Code, response.Body.String())
	assert.Contains(t, response.Body.String(), "AUTH_TENANT_MISMATCH")
	response = bearerCall(routerB, "/api/user/self", f.patA)
	require.Equal(t, http.StatusForbidden, response.Code, response.Body.String())

	// PATs never authenticate the model relay API.
	response = bearerCall(routerA, "/v1/chat/completions", f.patA)
	assert.Equal(t, http.StatusUnauthorized, response.Code, response.Body.String())

	// A valid session and PAT in the matching tenant still work.
	require.Equal(t, http.StatusOK, bearerCall(routerA, "/api/user/self", f.jwtA).Code)
	response = bearerCall(routerA, "/api/user/self", f.patB)
	assert.Equal(t, http.StatusForbidden, response.Code)
}

func TestTryUserAuthTenant(t *testing.T) {
	f := setupTenantAuthFixture(t)
	routerA := tenantRouter(f.tenantA.Id)

	// Optional auth treats cross-tenant sessions and PATs as anonymous.
	for _, raw := range []string{f.jwtB, f.patB} {
		response := bearerCall(routerA, "/optional", raw)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		assert.Contains(t, response.Body.String(), `"id":0`)
	}

	// TokenOrUserAuth is strict and rejects cross-tenant sessions.
	response := bearerCall(routerA, "/token-or-user", f.jwtB)
	require.Equal(t, http.StatusForbidden, response.Code, response.Body.String())
	assert.Contains(t, response.Body.String(), "AUTH_TENANT_MISMATCH")
	require.Equal(t, http.StatusOK, bearerCall(routerA, "/token-or-user", f.jwtA).Code)

	// PATs are dashboard management credentials, never relay API keys.
	response = bearerCall(routerA, "/v1/chat/completions", f.patA)
	assert.Equal(t, http.StatusUnauthorized, response.Code, response.Body.String())
}

func TestRelayAuthCarriesEntryTenantAndGroup(t *testing.T) {
	f := setupTenantAuthFixture(t)
	routerA := tenantRouter(f.tenantA.Id)

	// /pg uses dashboard session authentication and builds RelayInfo after the
	// user context is written.
	pg := bearerPostCall(routerA, "/pg/chat/completions", f.jwtA, `{"model":"gpt-test"}`)
	require.Equal(t, http.StatusOK, pg.Code, pg.Body.String())
	var pgBody map[string]any
	require.NoError(t, common.Unmarshal(pg.Body.Bytes(), &pgBody))
	assert.EqualValues(t, f.userA.Id, pgBody["id"])
	assert.EqualValues(t, f.tenantA.Id, pgBody["entry_tenant_id"])
	assert.EqualValues(t, f.tenantA.Id, pgBody["customer_tenant_id"])
	assert.Equal(t, "default", pgBody["using_group"])

	// /pg rejects a session from another tenant before any relay work starts.
	crossPG := bearerPostCall(routerA, "/pg/chat/completions", f.jwtB, `{"model":"gpt-test"}`)
	require.Equal(t, http.StatusForbidden, crossPG.Code, crossPG.Body.String())
	assert.Contains(t, crossPG.Body.String(), "AUTH_TENANT_MISMATCH")

	// /v1 uses token authentication and carries the same tenant and group.
	v1 := bearerCall(routerA, "/v1/chat/completions", "sk-"+f.keyA)
	require.Equal(t, http.StatusOK, v1.Code, v1.Body.String())
	var v1Body map[string]any
	require.NoError(t, common.Unmarshal(v1.Body.Bytes(), &v1Body))
	assert.EqualValues(t, f.userA.Id, v1Body["id"])
	assert.EqualValues(t, f.tenantA.Id, v1Body["entry_tenant_id"])
	assert.EqualValues(t, f.tenantA.Id, v1Body["customer_tenant_id"])
	assert.Equal(t, "default", v1Body["using_group"])
}
