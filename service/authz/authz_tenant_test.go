package authz

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type tenantAuthzFixture struct {
	db        *gorm.DB
	platform  model.Tenant
	tenantA   model.Tenant
	tenantB   model.Tenant
	ownerA    model.User
	commonA   model.User
	platformU model.User
}

func newTenantAuthzFixture(t *testing.T) *tenantAuthzFixture {
	t.Helper()
	wasMaster := common.IsMasterNode
	common.IsMasterNode = true
	t.Cleanup(func() {
		common.IsMasterNode = wasMaster
	})
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	previousDB := model.DB
	model.DB = db
	t.Cleanup(func() { model.DB = previousDB })
	require.NoError(t, db.AutoMigrate(
		&model.CasbinRule{},
		&model.AuthzRole{},
		&model.Tenant{},
		&model.User{},
		&model.TenantMember{},
	))
	f := &tenantAuthzFixture{db: db}
	f.platform = model.Tenant{Code: "platform", Type: model.TenantTypePlatform, Name: "Platform", Status: model.TenantStatusEnabled}
	require.NoError(t, db.Create(&f.platform).Error)
	f.tenantA = model.Tenant{Code: "tenant-a", Type: model.TenantTypeDistributor, Name: "Tenant A", Status: model.TenantStatusEnabled}
	require.NoError(t, db.Create(&f.tenantA).Error)
	f.tenantB = model.Tenant{Code: "tenant-b", Type: model.TenantTypeDistributor, Name: "Tenant B", Status: model.TenantStatusEnabled}
	require.NoError(t, db.Create(&f.tenantB).Error)

	createUser := func(username string, tenantID int64, role int) model.User {
		user := model.User{
			TenantId: tenantID,
			Username: username,
			Email:    username + "@example.com",
			Password: "placeholder-hash",
			Role:     role,
			Status:   common.UserStatusEnabled,
			Group:    "default",
			AffCode:  username,
		}
		require.NoError(t, db.Create(&user).Error)
		return user
	}
	f.ownerA = createUser("owner-a", f.tenantA.Id, common.RoleCommonUser)
	f.commonA = createUser("common-a", f.tenantA.Id, common.RoleCommonUser)
	f.platformU = createUser("platform-admin", f.platform.Id, common.RoleAdminUser)
	require.NoError(t, db.Create(&model.TenantMember{TenantId: f.tenantA.Id, UserId: f.ownerA.Id, Role: "owner"}).Error)
	require.NoError(t, Init(db))
	require.NoError(t, ReloadPolicy())
	return f
}

func TestTenantScopeEnforcement(t *testing.T) {
	f := newTenantAuthzFixture(t)

	// Tenant owners get the tenant management baseline inside their own tenant
	// only, while root keeps global superuser semantics.
	assert.True(t, Can(f.tenantA.Id, f.ownerA.Id, common.RoleCommonUser, ChannelRead))
	assert.False(t, Can(f.tenantB.Id, f.ownerA.Id, common.RoleCommonUser, ChannelRead))
	assert.False(t, Can(f.tenantA.Id, f.commonA.Id, common.RoleCommonUser, ChannelRead))
	assert.True(t, Can(f.tenantB.Id, f.ownerA.Id, common.RoleRootUser, ChannelSensitiveWrite))

	// A user-level override scoped to tenant A never applies in tenant B.
	require.NoError(t, SetUserPermissions(f.tenantA.Id, f.ownerA.Id, PermissionsMap{
		ResourceChannel: {ActionSensitiveWrite: true},
	}))
	assert.True(t, Can(f.tenantA.Id, f.ownerA.Id, common.RoleCommonUser, ChannelSensitiveWrite))
	assert.False(t, Can(f.tenantB.Id, f.ownerA.Id, common.RoleCommonUser, ChannelSensitiveWrite))
	assert.False(t, Can(f.tenantB.Id, f.commonA.Id, common.RoleCommonUser, ChannelSensitiveWrite))

	// Deny overrides role allow inside the same tenant.
	require.NoError(t, SetUserPermissions(f.tenantA.Id, f.ownerA.Id, PermissionsMap{
		ResourceChannel: {ActionRead: false, ActionSensitiveWrite: true},
	}))
	assert.False(t, Can(f.tenantA.Id, f.ownerA.Id, common.RoleCommonUser, ChannelRead))
	assert.True(t, Can(f.tenantA.Id, f.ownerA.Id, common.RoleCommonUser, ChannelSensitiveWrite))

	// A policy scoped to tenant B must not grant anything when the
	// authorization check runs inside tenant A.
	e := currentEnforcer()
	require.NotNil(t, e)
	_, err := e.AddPolicy(TenantPolicyScope(f.tenantB.Id), TenantRoleSubject(f.tenantB.Id, "admin"), ResourceChannel, ActionSecretView, EffectAllow)
	require.NoError(t, err)
	assert.False(t, Can(f.tenantA.Id, f.platformU.Id, common.RoleAdminUser, ChannelSecretView))
	assert.True(t, Can(f.tenantB.Id, f.platformU.Id, common.RoleAdminUser, ChannelSecretView))
	assert.False(t, Can(f.tenantB.Id, f.ownerA.Id, common.RoleCommonUser, ChannelSecretView))
	require.NoError(t, ReloadPolicy())
	assert.False(t, Can(f.tenantA.Id, f.platformU.Id, common.RoleAdminUser, ChannelSecretView))
	assert.True(t, Can(f.tenantB.Id, f.platformU.Id, common.RoleAdminUser, ChannelSecretView))
}

func TestRevokeInvalidates(t *testing.T) {
	f := newTenantAuthzFixture(t)

	// Grant and then remove an explicit tenant-scoped permission.
	require.NoError(t, SetUserPermissions(f.tenantA.Id, f.ownerA.Id, PermissionsMap{
		ResourceChannel: {ActionSensitiveWrite: true},
	}))
	require.True(t, Can(f.tenantA.Id, f.ownerA.Id, common.RoleCommonUser, ChannelSensitiveWrite))
	require.NoError(t, ClearUserPermissions(f.tenantA.Id, f.ownerA.Id))
	assert.False(t, Can(f.tenantA.Id, f.ownerA.Id, common.RoleCommonUser, ChannelSensitiveWrite))

	// Removing the tenant owner membership revokes the owner baseline on the
	// next authorization check without waiting for a restart.
	require.True(t, Can(f.tenantA.Id, f.ownerA.Id, common.RoleCommonUser, ChannelRead))
	require.NoError(t, f.db.Where("tenant_id = ? AND user_id = ?", f.tenantA.Id, f.ownerA.Id).Delete(&model.TenantMember{}).Error)
	assert.False(t, Can(f.tenantA.Id, f.ownerA.Id, common.RoleCommonUser, ChannelRead))
}

func TestPersistentTenantPolicyReload(t *testing.T) {
	f := newTenantAuthzFixture(t)
	scopeA := TenantPolicyScope(f.tenantA.Id)
	ownerSubject := TenantRoleSubject(f.tenantA.Id, "owner")

	// Path 1: single AddPolicy persists tenant, subject, resource, action, effect.
	e := currentEnforcer()
	require.NotNil(t, e)
	_, err := e.AddPolicy(scopeA, ownerSubject, ResourceChannel, ActionSecretView, EffectAllow)
	require.NoError(t, err)
	require.NoError(t, ReloadPolicy())
	assert.True(t, Can(f.tenantA.Id, f.ownerA.Id, common.RoleCommonUser, ChannelSecretView))
	assert.False(t, Can(f.tenantB.Id, f.ownerA.Id, common.RoleCommonUser, ChannelSecretView))

	// User deny override survives a transaction write followed by reload.
	require.NoError(t, f.db.Transaction(func(tx *gorm.DB) error {
		return SetUserPermissionsInTx(tx, f.tenantA.Id, f.ownerA.Id, PermissionsMap{
			ResourceChannel: {ActionSecretView: false},
		})
	}))
	require.NoError(t, ReloadPolicy())
	assert.False(t, Can(f.tenantA.Id, f.ownerA.Id, common.RoleCommonUser, ChannelSecretView),
		"user deny must override the tenant role allow")

	// Path 2: SavePolicy rewrites the whole policy table from the in-memory
	// model; both tenants and overrides must survive a fresh enforcer load.
	require.NoError(t, e.SavePolicy())
	require.NoError(t, Init(f.db))
	require.NoError(t, ReloadPolicy())
	assert.False(t, Can(f.tenantA.Id, f.ownerA.Id, common.RoleCommonUser, ChannelSecretView))
	assert.True(t, Can(f.tenantA.Id, f.ownerA.Id, common.RoleCommonUser, ChannelRead))
	assert.False(t, Can(f.tenantB.Id, f.ownerA.Id, common.RoleCommonUser, ChannelRead))

	var stored model.CasbinRule
	require.NoError(t, f.db.Where("ptype = ? AND v0 = ? AND v1 = ? AND v2 = ? AND v3 = ?",
		"p", scopeA, ownerSubject, ResourceChannel, ActionSecretView).First(&stored).Error)
	assert.Equal(t, EffectAllow, stored.V4)
	var deny model.CasbinRule
	require.NoError(t, f.db.Where("ptype = ? AND v0 = ? AND v1 = ? AND v2 = ? AND v3 = ?",
		"p", scopeA, TenantUserSubject(f.tenantA.Id, f.ownerA.Id), ResourceChannel, ActionSecretView).First(&deny).Error)
	assert.Equal(t, EffectDeny, deny.V4)
}
