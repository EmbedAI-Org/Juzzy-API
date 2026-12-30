package router

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type adminScopeFixture struct {
	db       *gorm.DB
	platform *model.Tenant
	tenantA  *model.Tenant
	admin    model.User
	owner    model.User
	root     model.User
}

func setupAdminScopeFixture(t *testing.T) *adminScopeFixture {
	t.Helper()
	require.NoError(t, i18n.Init())
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousMain, previousLog := common.MainDatabaseType(), common.LogDatabaseType()
	previousRedis, previousSecret := common.RedisEnabled, common.SessionSecret
	previousMaster := common.IsMasterNode
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "scope.db")+"?_pragma=busy_timeout(5000)&_txlock=immediate"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(
		&model.Tenant{}, &model.User{}, &model.UserSession{}, &model.CasbinRule{}, &model.AuthzRole{},
		&model.Option{}, &model.Setup{}, &model.Token{}, &model.Channel{}, &model.Redemption{},
		&model.Log{}, &model.AuditLog{}, &model.UserAccessToken{}, &model.TenantMember{},
		&model.TenantDomain{}, &model.TenantSetting{}, &model.TenantOwnerInvitation{},
		&model.TenantSettlementScope{}, &model.TenantSettlementRule{}, &model.TenantSettlementBeneficiary{},
		&model.TenantSettlementRuleItem{}, &model.Model{}, &model.Vendor{}, &model.Ability{}, &model.SystemTask{},
	))
	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	common.RedisEnabled = false
	common.SessionSecret = "admin-scope-test-secret"
	common.IsMasterNode = true
	model.InitOptionMap()
	require.NoError(t, authz.Init(db))
	t.Cleanup(func() {
		common.IsMasterNode = previousMaster
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousMain, previousLog)
		common.RedisEnabled, common.SessionSecret = previousRedis, previousSecret
		_ = sqlDB.Close()
	})

	f := &adminScopeFixture{db: db}
	f.platform = &model.Tenant{Code: "platform", Type: model.TenantTypePlatform, Name: "Platform", Status: model.TenantStatusEnabled}
	require.NoError(t, db.Create(f.platform).Error)
	f.tenantA = &model.Tenant{Code: "tenant-a", Type: model.TenantTypeDistributor, Name: "Tenant A", Status: model.TenantStatusEnabled}
	require.NoError(t, db.Create(f.tenantA).Error)

	makeUser := func(username string, tenantID int64, role int) model.User {
		user := model.User{
			TenantId: tenantID, Username: username, Email: username + "@example.test",
			Password: "placeholder-hash", Role: role, Status: common.UserStatusEnabled,
			Group: "default", AffCode: username + "-aff", AuthVersion: 1,
		}
		require.NoError(t, db.Create(&user).Error)
		require.NoError(t, model.PublishUserAuthCache(user.Id))
		return user
	}
	f.admin = makeUser("platform-admin", f.platform.Id, common.RoleAdminUser)
	f.root = makeUser("platform-root", f.platform.Id, common.RoleRootUser)
	f.owner = makeUser("tenant-owner", f.tenantA.Id, common.RoleCommonUser)
	require.NoError(t, db.Create(&model.TenantMember{TenantId: f.tenantA.Id, UserId: f.owner.Id, Role: "owner"}).Error)
	return f
}

func (f *adminScopeFixture) sessionToken(t *testing.T, user model.User, sid string) string {
	t.Helper()
	now := time.Now().Unix()
	require.NoError(t, model.CreateUserSession(&model.UserSession{
		SID: sid, UserID: user.Id, Version: 1, UserAuthVersion: user.AuthVersion,
		Status: model.UserSessionStatusActive, RefreshHash: "refresh-" + sid,
		LoginMethod: "password", LastActiveAt: now, ExpiresAt: now + 3600,
	}))
	identity := service.AuthIdentity{UserID: user.Id, SessionID: sid, UserAuthVersion: user.AuthVersion, SessionVersion: 1}
	jwt, _, err := service.IssueAccessToken(identity)
	require.NoError(t, err)
	return jwt
}

func newAdminScopeRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(middleware.RequestId(), middleware.AccessTokenAudit())
	SetApiRouter(engine)
	return engine
}

func adminScopeRequest(router http.Handler, method, path, token, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func TestOldAdminPlatformOnly(t *testing.T) {
	f := setupAdminScopeFixture(t)
	router := newAdminScopeRouter()
	adminToken := f.sessionToken(t, f.admin, "admin-session")
	rootToken := f.sessionToken(t, f.root, "root-session")

	// Platform-owned records stay available to platform admins.
	assert.Equal(t, http.StatusOK, adminScopeRequest(router, http.MethodGet, "/api/user/", adminToken, "").Code)
	assert.Equal(t, http.StatusOK, adminScopeRequest(router, http.MethodGet, "/api/channel/", adminToken, "").Code)
	assert.Equal(t, http.StatusOK, adminScopeRequest(router, http.MethodGet, "/api/redemption/", adminToken, "").Code)

	// Global shared metadata and root-only operations reject platform admins.
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/vendors/"},
		{http.MethodGet, "/api/models/"},
		{http.MethodGet, "/api/option/"},
		{http.MethodGet, "/api/admin/tenants"},
		{http.MethodPost, "/api/admin/tenants/1/owners"},
		{http.MethodDelete, "/api/channel/1"},
		{http.MethodDelete, "/api/channel/disabled"},
		{http.MethodPost, "/api/channel/batch"},
		{http.MethodPost, "/api/user/topup/complete"},
		{http.MethodPost, "/api/redemption/"},
	} {
		recorder := adminScopeRequest(router, tc.method, tc.path, adminToken, `{}`)
		assert.Equal(t, http.StatusForbidden, recorder.Code, "%s %s", tc.method, tc.path)
	}

	// Root keeps the global operations.
	assert.Equal(t, http.StatusOK, adminScopeRequest(router, http.MethodGet, "/api/admin/tenants", rootToken, "").Code)
	assert.Equal(t, http.StatusOK, adminScopeRequest(router, http.MethodGet, "/api/vendors/", rootToken, "").Code)
	rootModels := adminScopeRequest(router, http.MethodGet, "/api/models/", rootToken, "")
	assert.Equal(t, http.StatusOK, rootModels.Code, rootModels.Body.String())
	deleteResp := adminScopeRequest(router, http.MethodDelete, "/api/channel/9999", rootToken, "")
	assert.NotEqual(t, http.StatusForbidden, deleteResp.Code)
	assert.NotEqual(t, http.StatusUnauthorized, deleteResp.Code)
}

func TestTenantOwnerCannotUseAdminRoute(t *testing.T) {
	f := setupAdminScopeFixture(t)
	router := newAdminScopeRouter()
	ownerToken := f.sessionToken(t, f.owner, "owner-session")

	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/user/"},
		{http.MethodPost, "/api/user/"},
		{http.MethodPost, "/api/user/manage"},
		{http.MethodGet, "/api/channel/"},
		{http.MethodDelete, "/api/channel/1"},
		{http.MethodGet, "/api/redemption/"},
		{http.MethodGet, "/api/log/"},
		{http.MethodGet, "/api/data/"},
		{http.MethodGet, "/api/vendors/"},
		{http.MethodGet, "/api/models/"},
		{http.MethodGet, "/api/option/"},
		{http.MethodGet, "/api/admin/tenants"},
		{http.MethodPost, "/api/admin/tenants/1/owners"},
		{http.MethodGet, "/api/admin/users"},
		{http.MethodPost, "/api/admin/users/1/status"},
		{http.MethodPost, "/api/admin/users/1/reset-password"},
		{http.MethodGet, "/api/admin/wallet/compensation-limits"},
		{http.MethodPost, "/api/admin/wallet/compensations"},
		{http.MethodGet, "/api/audit"},
		{http.MethodGet, "/api/status/test"},
	} {
		recorder := adminScopeRequest(router, tc.method, tc.path, ownerToken, `{}`)
		assert.Equal(t, http.StatusForbidden, recorder.Code, "%s %s", tc.method, tc.path)
	}
}

func TestRootCrossTenantUserAdminRoutes(t *testing.T) {
	f := setupAdminScopeFixture(t)
	router := newAdminScopeRouter()
	rootToken := f.sessionToken(t, f.root, "root-users-session")
	ownerToken := f.sessionToken(t, f.owner, "owner-users-session")

	// Non-root callers cannot read or operate cross-tenant users.
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/admin/users"},
		{http.MethodPost, "/api/admin/users/1/status"},
		{http.MethodPost, "/api/admin/users/1/reset-password"},
	} {
		for _, token := range []string{ownerToken, f.sessionToken(t, f.admin, "admin-users-session-"+tc.method+tc.path)} {
			recorder := adminScopeRequest(router, tc.method, tc.path, token, `{}`)
			assert.Equal(t, http.StatusForbidden, recorder.Code, "%s %s", tc.method, tc.path)
		}
	}

	recorder := adminScopeRequest(router, http.MethodGet, "/api/admin/users", rootToken, "")
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Contains(t, recorder.Body.String(), "tenant-owner")
	assert.Contains(t, recorder.Body.String(), "platform-admin")

	// A password reset by root is recorded without the new password.
	reset := adminScopeRequest(router, http.MethodPost, "/api/admin/users/"+strconv.Itoa(f.owner.Id)+"/reset-password", rootToken, `{"password":"N3wStr0ngPass!2026"}`)
	require.Equal(t, http.StatusOK, reset.Code, reset.Body.String())
	assert.NotContains(t, reset.Body.String(), "N3wStr0ngPass!2026")
	var audits []model.AuditLog
	require.NoError(t, f.db.Where("action = ?", "root_user.reset_password").Find(&audits).Error)
	require.NotEmpty(t, audits)
	for _, entry := range audits {
		assert.NotContains(t, entry.Content, "N3wStr0ngPass!2026")
	}
}
