package model

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type accountIsolationFixture struct {
	db       *gorm.DB
	platform *Tenant
	tenantA  *Tenant
	tenantB  *Tenant
}

func setupAccountIsolation(t *testing.T) *accountIsolationFixture {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "accounts.db")+"?_pragma=busy_timeout(5000)"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&Tenant{}, &User{}, &UserSession{}, &UserAccessToken{}, &TwoFA{}, &TwoFABackupCode{},
		&PasskeyCredential{}, &AuthFlow{}, &Token{}, &ExternalIdentityClaim{}, &UserOAuthBinding{},
		&AccountDeletionRequest{}, &AccountDeletionWriteoff{}, &TopUp{},
	))
	oldDB, oldLog := DB, LOG_DB
	oldRedis := common.RedisEnabled
	oldTenant := GetPlatformTenantId()
	DB, LOG_DB = db, db
	common.RedisEnabled = false
	platformTenantId.Store(0)
	t.Cleanup(func() {
		DB, LOG_DB = oldDB, oldLog
		common.RedisEnabled = oldRedis
		platformTenantId.Store(oldTenant)
	})
	platform := &Tenant{Code: "platform", Type: TenantTypePlatform, Name: "Platform", Status: TenantStatusEnabled}
	require.NoError(t, db.Create(platform).Error)
	platformTenantId.Store(platform.Id)
	tenantA := &Tenant{Code: "tenant-a", Type: TenantTypeDistributor, Name: "Tenant A", Status: TenantStatusEnabled}
	require.NoError(t, db.Create(tenantA).Error)
	tenantB := &Tenant{Code: "tenant-b", Type: TenantTypeDistributor, Name: "Tenant B", Status: TenantStatusEnabled}
	require.NoError(t, db.Create(tenantB).Error)
	return &accountIsolationFixture{db: db, platform: platform, tenantA: tenantA, tenantB: tenantB}
}

func TestEmailAndUsernameIsolationAcrossTenants(t *testing.T) {
	f := setupAccountIsolation(t)
	hash, err := common.HashAccountPassword("Password123!")
	require.NoError(t, err)

	userA := &User{Username: "alice", Email: "Alice@Example.com", Password: hash, AffCode: "a1", Status: common.UserStatusEnabled, AuthVersion: 1, TenantId: f.tenantA.Id}
	require.NoError(t, f.db.Create(userA).Error)
	// The same email and username may register independently in another tenant.
	userB := &User{Username: "alice", Email: "Alice@Example.com", Password: hash, AffCode: "b1", Status: common.UserStatusEnabled, AuthVersion: 1, TenantId: f.tenantB.Id}
	require.NoError(t, f.db.Create(userB).Error)

	// Within one tenant the identity collides (including soft-deleted accounts).
	exists, err := CheckUserExistOrDeletedInTenant(f.tenantA.Id, "alice", "alice@example.com")
	require.NoError(t, err)
	assert.True(t, exists)
	exists, err = CheckUserExistOrDeletedInTenant(f.tenantA.Id, "bob", "alice@example.com")
	require.NoError(t, err)
	assert.True(t, exists)
	exists, err = CheckUserExistOrDeletedInTenant(f.tenantB.Id, "bob", "bob@example.com")
	require.NoError(t, err)
	assert.False(t, exists)

	foundA, err := GetUniqueUserByEmailInTenant(f.tenantA.Id, "ALICE@example.com")
	require.NoError(t, err)
	assert.Equal(t, userA.Id, foundA.Id)
	foundB, err := GetUniqueUserByEmailInTenant(f.tenantB.Id, "ALICE@example.com")
	require.NoError(t, err)
	assert.Equal(t, userB.Id, foundB.Id)

	// A disabled account still occupies its identity until restored.
	require.NoError(t, f.db.Model(userA).Update("status", common.UserStatusDisabled).Error)
	available, err := IsEmailAvailableInTenant(f.tenantA.Id, "alice@example.com", 0)
	require.NoError(t, err)
	assert.False(t, available)
	require.NoError(t, f.db.Model(userA).Update("status", common.UserStatusEnabled).Error)
	available, err = IsEmailAvailableInTenant(f.tenantA.Id, "alice@example.com", 0)
	require.NoError(t, err)
	assert.False(t, available, "the restored account still owns its email")
}

func TestFinishInsertInitializesSidebarWithinCreatedTenant(t *testing.T) {
	f := setupAccountIsolation(t)
	oldNew, oldInvitee, oldInviter := common.QuotaForNewUser, common.QuotaForInvitee, common.QuotaForInviter
	common.QuotaForNewUser, common.QuotaForInvitee, common.QuotaForInviter = 0, 0, 0
	t.Cleanup(func() {
		common.QuotaForNewUser, common.QuotaForInvitee, common.QuotaForInviter = oldNew, oldInvitee, oldInviter
	})

	platformRoot := &User{Username: "root", Email: "root-platform@example.com", AffCode: "plat", Setting: `{"sidebar_modules":"platform-marker"}`, Status: common.UserStatusEnabled, AuthVersion: 1, TenantId: f.platform.Id}
	require.NoError(t, f.db.Create(platformRoot).Error)

	tenantRoot := &User{Username: "root", Email: "root@tenant-b.example.com", Password: "Password123!", Status: common.UserStatusEnabled, AuthVersion: 1, TenantId: f.tenantB.Id}
	require.NoError(t, tenantRoot.Insert(0))

	var storedPlatform User
	require.NoError(t, f.db.First(&storedPlatform, platformRoot.Id).Error)
	assert.Equal(t, "platform-marker", storedPlatform.GetSetting().SidebarModules, "a same-name user in another tenant must not be modified")

	var storedTenantRoot User
	require.NoError(t, f.db.First(&storedTenantRoot, tenantRoot.Id).Error)
	tenantSidebar := storedTenantRoot.GetSetting().SidebarModules
	require.NotEmpty(t, tenantSidebar)
	assert.NotEqual(t, "platform-marker", tenantSidebar)
	assert.Contains(t, tenantSidebar, "chat")

	tenantAUser := &User{Username: "solo", Email: "solo@tenant-a.example.com", Password: "Password123!", Status: common.UserStatusEnabled, AuthVersion: 1, TenantId: f.tenantA.Id}
	require.NoError(t, tenantAUser.Insert(0))

	var storedTenantAUser User
	require.NoError(t, f.db.First(&storedTenantAUser, tenantAUser.Id).Error)
	assert.NotEmpty(t, storedTenantAUser.GetSetting().SidebarModules)
}

func TestCleanAccountDeletionAnonymizesAndReleasesIdentity(t *testing.T) {
	f := setupAccountIsolation(t)
	hash, err := common.HashAccountPassword("Password123!")
	require.NoError(t, err)
	user := &User{Username: "deleteme", Email: "deleteme@example.com", Password: hash, AffCode: "del1", Status: common.UserStatusEnabled, AuthVersion: 1, TenantId: f.tenantA.Id}
	require.NoError(t, f.db.Create(user).Error)
	now := time.Now().Unix()
	require.NoError(t, f.db.Create(&UserSession{SID: "delete-sid", UserID: user.Id, TenantId: f.tenantA.Id, Version: 1, UserAuthVersion: 1, Status: UserSessionStatusActive, RefreshHash: "r", LastActiveAt: now, ExpiresAt: now + 3600}).Error)
	require.NoError(t, f.db.Create(&Token{UserId: user.Id, Key: "api-key-delete", Name: "k", Status: common.TokenStatusEnabled, ExpiredTime: -1}).Error)
	require.NoError(t, f.db.Create(&UserAccessToken{UserId: user.Id, TenantId: f.tenantA.Id, Name: "pat", TokenHash: "hash-del", TokenHint: "hint", Scopes: `["profile:read"]`}).Error)

	caller := AccountDeletionCaller{
		TenantID:                f.tenantA.Id,
		UserID:                  user.Id,
		OperatorID:              user.Id,
		RecentlyReauthenticated: true,
		AuthProofRef:            "security_proof:1",
		AuthProofExpiresAt:      now + 600,
	}
	request, err := RequestAccountDeletion(caller)
	require.NoError(t, err)
	require.Equal(t, AccountDeletionStatusPending, request.Status)

	var finalized *AccountDeletionRequest
	err = f.db.Transaction(func(tx *gorm.DB) error {
		var txErr error
		finalized, txErr = FinalizeAccountDeletionTx(tx, request.Id, caller)
		return txErr
	})
	require.NoError(t, err)
	require.Equal(t, AccountDeletionStatusAnonymized, finalized.Status)
	require.NotNil(t, finalized.AnonymizedUsername)
	assert.Len(t, *finalized.AnonymizedUsername, 20)

	var stored User
	require.NoError(t, f.db.Unscoped().First(&stored, user.Id).Error)
	assert.True(t, stored.DeletedAt.Valid)
	assert.Equal(t, *finalized.AnonymizedUsername, stored.Username)
	assert.Equal(t, *finalized.AnonymizedUsername+"@deleted.invalid", stored.Email)
	assert.Empty(t, stored.Password)
	assert.Equal(t, int64(2), stored.AuthVersion)

	var sessions, tokens, pats, twofas, flows int64
	require.NoError(t, f.db.Model(&UserSession{}).Where("user_id = ? AND status = ?", user.Id, UserSessionStatusActive).Count(&sessions).Error)
	require.NoError(t, f.db.Model(&Token{}).Where("user_id = ?", user.Id).Count(&tokens).Error)
	require.NoError(t, f.db.Model(&UserAccessToken{}).Where("user_id = ?", user.Id).Count(&pats).Error)
	require.NoError(t, f.db.Model(&TwoFA{}).Where("user_id = ?", user.Id).Count(&twofas).Error)
	require.NoError(t, f.db.Model(&AuthFlow{}).Where("user_id = ?", user.Id).Count(&flows).Error)
	assert.Zero(t, sessions)
	assert.Zero(t, tokens)
	assert.Zero(t, pats)
	assert.Zero(t, twofas)
	assert.Zero(t, flows)

	// The original identity is free again and a new registration gets a new ID.
	exists, err := CheckUserExistOrDeletedInTenant(f.tenantA.Id, "deleteme", "deleteme@example.com")
	require.NoError(t, err)
	assert.False(t, exists)
	replacement := &User{Username: "deleteme", Email: "deleteme@example.com", Password: hash, AffCode: "del2", Status: common.UserStatusEnabled, AuthVersion: 1, TenantId: f.tenantA.Id}
	require.NoError(t, f.db.Create(replacement).Error)
	assert.NotEqual(t, user.Id, replacement.Id)

	// Placeholder identities are reserved on every creation path.
	assert.True(t, IsReservedDeletionUsername(*finalized.AnonymizedUsername))
	assert.True(t, IsReservedDeletionEmail("x@deleted.invalid"))
	require.Error(t, ValidateUserIdentityAllowed(*finalized.AnonymizedUsername, ""))
	require.Error(t, ValidateUserIdentityAllowed("someone", "x@deleted.invalid"))
}

func TestAccountWithBillingHistoryStopsInClearing(t *testing.T) {
	f := setupAccountIsolation(t)
	user := &User{Username: "funded", Email: "funded@example.com", Quota: 100, AffCode: "fund1", Status: common.UserStatusEnabled, AuthVersion: 1, TenantId: f.tenantA.Id}
	require.NoError(t, f.db.Create(user).Error)
	now := time.Now().Unix()
	caller := AccountDeletionCaller{
		TenantID: f.tenantA.Id, UserID: user.Id, OperatorID: user.Id, RecentlyReauthenticated: true,
		AuthProofRef: "security_proof:2", AuthProofExpiresAt: now + 600,
	}
	request, err := RequestAccountDeletion(caller)
	require.NoError(t, err)
	var finalized *AccountDeletionRequest
	err = f.db.Transaction(func(tx *gorm.DB) error {
		var txErr error
		finalized, txErr = FinalizeAccountDeletionTx(tx, request.Id, caller)
		return txErr
	})
	require.ErrorIs(t, err, ErrAccountDeletionHasFunds)
	require.Equal(t, AccountDeletionStatusClearing, finalized.Status)

	var stored User
	require.NoError(t, f.db.First(&stored, user.Id).Error)
	assert.Equal(t, "funded", stored.Username)
	assert.False(t, stored.DeletedAt.Valid)

	// An expired proof cannot finalize.
	require.NoError(t, f.db.Model(&AccountDeletionRequest{}).Where("id = ?", request.Id).Update("auth_proof_expires_at", now-1).Error)
	expired := AccountDeletionCaller{
		TenantID: f.tenantA.Id, UserID: user.Id, OperatorID: user.Id, RecentlyReauthenticated: true,
		AuthProofRef: "security_proof:3", AuthProofExpiresAt: now - 1,
	}
	require.ErrorIs(t, expiredAuthProofCheck(t, request.Id, expired), ErrAccountDeletionProofStale)
}

func expiredAuthProofCheck(t *testing.T, requestID int64, caller AccountDeletionCaller) error {
	t.Helper()
	var err error
	_ = DB.Transaction(func(tx *gorm.DB) error {
		_, err = FinalizeAccountDeletionTx(tx, requestID, caller)
		return nil
	})
	return err
}
