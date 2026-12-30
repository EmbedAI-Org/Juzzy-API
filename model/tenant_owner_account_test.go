package model

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupTenantOwnerAccountTest(t *testing.T) *platformInitFixture {
	t.Helper()
	f := setupPlatformInitTest(t)
	require.NoError(t, InitPlatformData())
	return f
}

func newOwnerAccountTenant(t *testing.T, code string) *Tenant {
	t.Helper()
	tenant, _, err := CreateTenant(CreateTenantInput{
		Code: code, Type: TenantTypeDistributor, Name: code,
		Prefix: code, RootDomain: "example.test",
	})
	require.NoError(t, err)
	return tenant
}

func TestCreateTenantOwnerAccountCreatesEnabledOwner(t *testing.T) {
	f := setupTenantOwnerAccountTest(t)
	tenant := newOwnerAccountTenant(t, "acme")

	result, err := CreateTenantOwnerAccount(tenant.Id, "  owner1  ", "Str0ngPass!2026", 1)
	require.NoError(t, err)
	assert.EqualValues(t, tenant.Id, result.TenantId)
	assert.Equal(t, "owner1", result.Username)
	assert.Empty(t, result.Email)
	assert.Equal(t, common.UserStatusEnabled, result.Status)
	assert.Equal(t, "owner", result.Role)

	var user User
	require.NoError(t, f.db.First(&user, result.UserId).Error)
	assert.EqualValues(t, tenant.Id, user.TenantId)
	assert.Equal(t, "owner1", user.Username)
	assert.Empty(t, user.Email)
	assert.Nil(t, user.NormalizedEmail)
	assert.Equal(t, common.RoleCommonUser, user.Role)
	assert.Equal(t, common.UserStatusEnabled, user.Status)
	assert.EqualValues(t, 0, user.Quota)
	assert.NotEqual(t, "Str0ngPass!2026", user.Password)
	assert.True(t, common.ValidatePasswordAndHash("Str0ngPass!2026", user.Password))
	assert.Contains(t, user.Setting, "sidebar_modules")

	var member TenantMember
	require.NoError(t, f.db.Where("tenant_id = ? AND user_id = ?", tenant.Id, user.Id).First(&member).Error)
	assert.Equal(t, "owner", member.Role)

	platformID := GetPlatformTenantId()
	_, err = UpsertDefaultSettlementRule(tenant.Id, UpsertSettlementRuleInput{
		Items: []SettlementRuleItemInput{{
			Type: TenantTypePlatform, Code: "platform", TenantID: &platformID, RatioBps: 10000,
		}},
	})
	require.NoError(t, err)
	enabled, err := EnableTenant(tenant.Id)
	require.NoError(t, err)
	assert.Equal(t, TenantStatusEnabled, enabled.Status)
}

func TestCreateTenantOwnerAccountValidationAndConflicts(t *testing.T) {
	f := setupTenantOwnerAccountTest(t)
	tenant := newOwnerAccountTenant(t, "alpha")
	other := newOwnerAccountTenant(t, "beta")

	for _, username := range []string{"", "   ", "has@sign", "has space", "tab\tname", strings.Repeat("a", 21), "d_0123456789abcdef01"} {
		_, err := CreateTenantOwnerAccount(tenant.Id, username, "Str0ngPass!2026", 1)
		assert.ErrorIs(t, err, ErrOwnerUsernameInvalid, "username %q", username)
	}
	_, err := CreateTenantOwnerAccount(tenant.Id, "owner1", "short", 1)
	assert.ErrorIs(t, err, common.ErrAccountPasswordLength)
	_, err = CreateTenantOwnerAccount(tenant.Id, "owner1", strings.Repeat("x", 129), 1)
	assert.ErrorIs(t, err, common.ErrAccountPasswordLength)
	_, err = CreateTenantOwnerAccount(GetPlatformTenantId(), "owner1", "Str0ngPass!2026", 1)
	assert.ErrorIs(t, err, ErrPlatformTenantProtected)
	_, err = CreateTenantOwnerAccount(999999, "owner1", "Str0ngPass!2026", 1)
	assert.ErrorIs(t, err, ErrTenantNotFound)

	first, err := CreateTenantOwnerAccount(tenant.Id, "owner1", "Str0ngPass!2026", 1)
	require.NoError(t, err)

	_, err = CreateTenantOwnerAccount(tenant.Id, "owner1", "Str0ngPass!2026", 1)
	assert.ErrorIs(t, err, ErrOwnerUsernameInUse)

	// Soft-deleted users still occupy the tenant username constraint.
	require.NoError(t, f.db.Delete(&User{}, first.UserId).Error)
	_, err = CreateTenantOwnerAccount(tenant.Id, "owner1", "Str0ngPass!2026", 1)
	assert.ErrorIs(t, err, ErrOwnerUsernameInUse)

	// The same username is allowed in another tenant.
	second, err := CreateTenantOwnerAccount(other.Id, "owner1", "Str0ngPass!2026", 1)
	require.NoError(t, err)
	assert.NotEqual(t, first.UserId, second.UserId)
}

func TestCreateTenantOwnerAccountConcurrentSameUsername(t *testing.T) {
	f := setupTenantOwnerAccountTest(t)
	tenant := newOwnerAccountTenant(t, "race")

	const workers = 4
	var wg sync.WaitGroup
	var mu sync.Mutex
	successes := 0
	conflicts := 0
	otherErrors := []error{}
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := CreateTenantOwnerAccount(tenant.Id, "raced-owner", "Str0ngPass!2026", 1)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				successes++
			case errors.Is(err, ErrOwnerUsernameInUse):
				conflicts++
			default:
				otherErrors = append(otherErrors, err)
			}
		}()
	}
	wg.Wait()
	assert.Empty(t, otherErrors)
	assert.Equal(t, 1, successes)
	assert.Equal(t, workers-1, conflicts)

	var count int64
	require.NoError(t, f.db.Unscoped().Model(&User{}).Where("tenant_id = ? AND username = ?", tenant.Id, "raced-owner").Count(&count).Error)
	assert.EqualValues(t, 1, count)
}

func TestTenantOwnerUsernameLoginRules(t *testing.T) {
	f := setupTenantOwnerAccountTest(t)
	alpha := newOwnerAccountTenant(t, "alpha")
	beta := newOwnerAccountTenant(t, "beta")

	alphaOwner, err := CreateTenantOwnerAccount(alpha.Id, "shared-owner", "AlphaPass!2026", 1)
	require.NoError(t, err)
	betaOwner, err := CreateTenantOwnerAccount(beta.Id, "shared-owner", "BetaPass!2026", 1)
	require.NoError(t, err)

	// Username login works for an email-less Owner inside its own tenant only.
	login := User{TenantId: alpha.Id, Username: "shared-owner", Password: "AlphaPass!2026"}
	require.NoError(t, login.ValidateAndFill())
	assert.Equal(t, alphaOwner.UserId, login.Id)
	assert.EqualValues(t, alpha.Id, login.TenantId)

	loginBeta := User{TenantId: beta.Id, Username: "shared-owner", Password: "BetaPass!2026"}
	require.NoError(t, loginBeta.ValidateAndFill())
	assert.Equal(t, betaOwner.UserId, loginBeta.Id)

	crossTenant := User{TenantId: beta.Id, Username: "shared-owner", Password: "AlphaPass!2026"}
	assert.ErrorIs(t, crossTenant.ValidateAndFill(), ErrInvalidCredentials)

	platformLogin := User{TenantId: GetPlatformTenantId(), Username: "shared-owner", Password: "AlphaPass!2026"}
	assert.ErrorIs(t, platformLogin.ValidateAndFill(), ErrInvalidCredentials)

	// A normal non-owner user without an email must still use email login.
	hash, err := common.HashAccountPassword("MemberPass!2026")
	require.NoError(t, err)
	member := User{
		TenantId: alpha.Id, Username: "member", DisplayName: "member",
		Password: hash, Role: common.RoleCommonUser, Status: common.UserStatusEnabled,
		AuthVersion: 1, AffCode: "member-aff",
	}
	require.NoError(t, f.db.Create(&member).Error)
	memberLogin := User{TenantId: alpha.Id, Username: "member", Password: "MemberPass!2026"}
	assert.ErrorIs(t, memberLogin.ValidateAndFill(), ErrInvalidCredentials)

	// Binding an email disables username login and enables email login.
	require.NoError(t, f.db.Model(&User{}).Where("id = ?", alphaOwner.UserId).Update("email", "Owner@Alpha.Test").Error)
	afterBind := User{TenantId: alpha.Id, Username: "shared-owner", Password: "AlphaPass!2026"}
	assert.ErrorIs(t, afterBind.ValidateAndFill(), ErrInvalidCredentials)
	emailLogin := User{TenantId: alpha.Id, Username: "owner@alpha.test", Password: "AlphaPass!2026"}
	require.NoError(t, emailLogin.ValidateAndFill())
	assert.Equal(t, alphaOwner.UserId, emailLogin.Id)
	crossEmail := User{TenantId: beta.Id, Username: "owner@alpha.test", Password: "AlphaPass!2026"}
	assert.ErrorIs(t, crossEmail.ValidateAndFill(), ErrInvalidCredentials)
}

func TestRemoveTenantOwnerDisablesEmailLessAccount(t *testing.T) {
	f := setupTenantOwnerAccountTest(t)
	tenant := newOwnerAccountTenant(t, "acme")

	emailLess, err := CreateTenantOwnerAccount(tenant.Id, "owner1", "Str0ngPass!2026", 1)
	require.NoError(t, err)
	withEmail, err := CreateTenantOwnerAccount(tenant.Id, "owner2", "Str0ngPass!2026", 1)
	require.NoError(t, err)
	require.NoError(t, f.db.Model(&User{}).Where("id = ?", withEmail.UserId).Updates(map[string]any{
		"email":            "owner2@acme.test",
		"normalized_email": "owner2@acme.test",
	}).Error)
	require.NoError(t, f.db.Create(&UserSession{
		SID: "owner-removed-sid", UserID: emailLess.UserId, TenantId: tenant.Id,
		Version: 1, UserAuthVersion: 1, Status: UserSessionStatusActive,
		RefreshHash: "hash", ExpiresAt: 9999999999,
	}).Error)

	platformID := GetPlatformTenantId()
	_, err = UpsertDefaultSettlementRule(tenant.Id, UpsertSettlementRuleInput{
		Items: []SettlementRuleItemInput{{
			Type: TenantTypePlatform, Code: "platform", TenantID: &platformID, RatioBps: 10000,
		}},
	})
	require.NoError(t, err)
	_, err = EnableTenant(tenant.Id)
	require.NoError(t, err)

	require.NoError(t, RemoveTenantOwner(tenant.Id, emailLess.UserId, 1))
	var disabled User
	require.NoError(t, f.db.First(&disabled, emailLess.UserId).Error)
	assert.Equal(t, common.UserStatusDisabled, disabled.Status)
	assert.Greater(t, disabled.AuthVersion, int64(1))
	var session UserSession
	require.NoError(t, f.db.First(&session, "sid = ?", "owner-removed-sid").Error)
	assert.Equal(t, UserSessionStatusRevoked, session.Status)

	_, err = DisableTenant(tenant.Id)
	require.NoError(t, err)
	require.NoError(t, RemoveTenantOwner(tenant.Id, withEmail.UserId, 1))
	var kept User
	require.NoError(t, f.db.First(&kept, withEmail.UserId).Error)
	assert.Equal(t, common.UserStatusEnabled, kept.Status)
}
