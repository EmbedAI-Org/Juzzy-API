package controller

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRootListUsersFiltersAcrossTenants(t *testing.T) {
	f := setupTenantAdminTest(t)
	tenant, _, err := model.CreateTenant(model.CreateTenantInput{
		Code: "acme", Type: model.TenantTypeDistributor, Name: "Acme",
	})
	require.NoError(t, err)
	ownerResult, err := model.CreateTenantOwnerAccount(tenant.Id, "acmeowner", "Str0ngPass!2026", 1)
	require.NoError(t, err)
	member := model.User{
		TenantId: tenant.Id, Username: "acmemember", Email: "member@example.test",
		Password: "x", Role: common.RoleCommonUser, Status: common.UserStatusEnabled,
		Group: "default", AuthVersion: 1, AffCode: "aff-member",
	}
	require.NoError(t, f.db.Create(&member).Error)
	platformRoot := model.User{
		TenantId: f.platform.Id, Username: "platformroot", Email: "root@example.test",
		Password: "x", Role: common.RoleRootUser, Status: common.UserStatusEnabled,
		Group: "default", AuthVersion: 1, AffCode: "aff-root",
	}
	require.NoError(t, f.db.Create(&platformRoot).Error)

	items, total, err := model.ListRootUsers(model.RootUserListFilter{})
	require.NoError(t, err)
	assert.Equal(t, int64(3), total)
	require.Len(t, items, 3)
	byID := map[int]model.RootUserListItem{}
	for _, item := range items {
		byID[item.Id] = item
	}
	ownerItem := byID[ownerResult.UserId]
	assert.Equal(t, "acme", ownerItem.TenantCode)
	assert.Equal(t, "owner", ownerItem.TenantIdentity)
	assert.Equal(t, "member", byID[member.Id].TenantIdentity)
	assert.True(t, byID[platformRoot.Id].IsRoot)

	items, total, err = model.ListRootUsers(model.RootUserListFilter{Tenant: "acme"})
	require.NoError(t, err)
	assert.Equal(t, int64(2), total)
	assert.Len(t, items, 2)

	items, total, err = model.ListRootUsers(model.RootUserListFilter{Keyword: "member"})
	require.NoError(t, err)
	assert.Equal(t, int64(1), total)
	require.Len(t, items, 1)
	assert.Equal(t, "acmemember", items[0].Username)

	disabled := common.UserStatusDisabled
	items, total, err = model.ListRootUsers(model.RootUserListFilter{Status: &disabled})
	require.NoError(t, err)
	assert.Equal(t, int64(0), total)
	assert.Empty(t, items)
}

func TestRootSetUserStatusGuardsAndRevokesSessions(t *testing.T) {
	f := setupTenantAdminTest(t)
	tenant, _, err := model.CreateTenant(model.CreateTenantInput{
		Code: "acme", Type: model.TenantTypeDistributor, Name: "Acme",
	})
	require.NoError(t, err)
	// An owner is required to enable a tenant.
	_, err = model.UpsertDefaultSettlementRule(tenant.Id, model.UpsertSettlementRuleInput{
		Items: []model.SettlementRuleItemInput{{Type: model.TenantTypePlatform, Code: "platform", TenantID: &f.platform.Id, RatioBps: 10000}},
	})
	require.NoError(t, err)
	ownerResult, err := model.CreateTenantOwnerAccount(tenant.Id, "acmeowner", "Str0ngPass!2026", 1)
	require.NoError(t, err)
	require.NoError(t, f.db.Model(&model.Tenant{}).Where("id = ?", tenant.Id).Update("status", model.TenantStatusEnabled).Error)

	_, err = model.RootSetUserStatus(1, ownerResult.UserId, common.UserStatusDisabled)
	assert.ErrorIs(t, err, model.ErrLastTenantOwner)

	root := model.User{
		TenantId: f.platform.Id, Username: "platformroot", Email: "root@example.test",
		Password: "x", Role: common.RoleRootUser, Status: common.UserStatusEnabled,
		Group: "default", AuthVersion: 1, AffCode: "aff-root-1",
	}
	require.NoError(t, f.db.Create(&root).Error)
	_, err = model.RootSetUserStatus(root.Id, root.Id, common.UserStatusDisabled)
	assert.ErrorIs(t, err, model.ErrCannotDisableRootUser)

	// Add a second owner, then disabling one is allowed and revokes sessions.
	second, err := model.CreateTenantOwnerAccount(tenant.Id, "acmeowner2", "Str0ngPass!2026", 1)
	require.NoError(t, err)
	require.NoError(t, model.CreateUserSession(&model.UserSession{
		SID: "sid-disable", UserID: ownerResult.UserId, Version: 1, UserAuthVersion: 1,
		Status: model.UserSessionStatusActive, RefreshHash: "refresh-disable",
		LoginMethod: "password", LastActiveAt: 1, ExpiresAt: 9999999999,
	}))
	updated, err := model.RootSetUserStatus(root.Id, ownerResult.UserId, common.UserStatusDisabled)
	require.NoError(t, err)
	assert.Equal(t, common.UserStatusDisabled, updated.Status)
	assert.Greater(t, updated.AuthVersion, int64(1))
	var session model.UserSession
	require.NoError(t, f.db.Where("sid = ?", "sid-disable").First(&session).Error)
	assert.Equal(t, model.UserSessionStatusRevoked, session.Status)

	// Enabling restores the account.
	updated, err = model.RootSetUserStatus(root.Id, second.UserId, common.UserStatusEnabled)
	require.NoError(t, err)
	assert.Equal(t, common.UserStatusEnabled, updated.Status)
}

func TestRootResetUserPasswordRevokesCredentialsAndAuditsWithoutPassword(t *testing.T) {
	f := setupTenantAdminTest(t)
	tenant, _, err := model.CreateTenant(model.CreateTenantInput{
		Code: "acme", Type: model.TenantTypeDistributor, Name: "Acme",
	})
	require.NoError(t, err)
	ownerResult, err := model.CreateTenantOwnerAccount(tenant.Id, "acmeowner", "Str0ngPass!2026", 1)
	require.NoError(t, err)

	oldHash, err := common.HashAccountPassword("Str0ngPass!2026")
	require.NoError(t, err)
	require.NoError(t, f.db.Model(&model.User{}).Where("id = ?", ownerResult.UserId).Update("password", oldHash).Error)

	pat := model.UserAccessToken{UserId: ownerResult.UserId, TenantId: tenant.Id, Name: "pat", TokenHash: "hash-pat-1", TokenHint: "nap_", Scopes: "profile:read", CreatedAt: 1}
	require.NoError(t, f.db.Create(&pat).Error)
	token := model.Token{TenantId: tenant.Id, UserId: ownerResult.UserId, Key: "sk-model-key", Status: 1, Name: "key"}
	require.NoError(t, f.db.Create(&token).Error)
	require.NoError(t, model.CreateUserSession(&model.UserSession{
		SID: "sid-reset", UserID: ownerResult.UserId, Version: 1, UserAuthVersion: 1,
		Status: model.UserSessionStatusActive, RefreshHash: "refresh-reset",
		LoginMethod: "password", LastActiveAt: 1, ExpiresAt: 9999999999,
	}))

	root := model.User{
		TenantId: f.platform.Id, Username: "platformroot", Email: "root@example.test",
		Password: "x", Role: common.RoleRootUser, Status: common.UserStatusEnabled,
		Group: "default", AuthVersion: 1, AffCode: "aff-root-1",
	}
	require.NoError(t, f.db.Create(&root).Error)

	_, _, err = model.RootResetUserPassword(root.Id, ownerResult.UserId, "short")
	assert.Error(t, err)

	newPassword := "N3wStr0ngPass!2026"
	body, _ := json.Marshal(map[string]string{"password": newPassword})
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/admin/users/"+strconvItoa(ownerResult.UserId)+"/reset-password", strings.NewReader(string(body)))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "id", Value: strconvItoa(ownerResult.UserId)}}
	c.Set("id", root.Id)
	c.Set("role", common.RoleRootUser)
	RootResetUserPassword(c)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	var updated model.User
	require.NoError(t, f.db.First(&updated, ownerResult.UserId).Error)
	assert.True(t, common.ValidatePasswordAndHash(newPassword, updated.Password))
	assert.False(t, common.ValidatePasswordAndHash("Str0ngPass!2026", updated.Password))
	assert.Greater(t, updated.AuthVersion, int64(1))

	var patCount int64
	require.NoError(t, f.db.Model(&model.UserAccessToken{}).Where("user_id = ?", ownerResult.UserId).Count(&patCount).Error)
	assert.Zero(t, patCount)
	var tokenCount int64
	require.NoError(t, f.db.Model(&model.Token{}).Where("user_id = ?", ownerResult.UserId).Count(&tokenCount).Error)
	assert.Equal(t, int64(1), tokenCount, "model API keys must survive a password reset")

	var session model.UserSession
	require.NoError(t, f.db.Where("sid = ?", "sid-reset").First(&session).Error)
	assert.Equal(t, model.UserSessionStatusRevoked, session.Status)

	var audits []model.AuditLog
	require.NoError(t, f.db.Where("action = ?", "root_user.reset_password").Find(&audits).Error)
	require.NotEmpty(t, audits)
	for _, entry := range audits {
		assert.NotContains(t, entry.Content, newPassword)
		rawOther, marshalErr := json.Marshal(entry.Other)
		require.NoError(t, marshalErr)
		assert.NotContains(t, string(rawOther), newPassword)
	}
}

func strconvItoa(v int) string {
	return strconv.FormatInt(int64(v), 10)
}
