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

type domainTestFixture struct {
	db       *gorm.DB
	platform *Tenant
	source   *Tenant
	target   *Tenant
}

func setupDomainTest(t *testing.T) *domainTestFixture {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "domains.db")+"?_pragma=busy_timeout(5000)"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(
		&Tenant{}, &TenantDomain{}, &TenantMember{}, &User{}, &UserSession{}, &DomainTransfer{},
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
	source := &Tenant{Code: "source", Type: TenantTypeDistributor, Name: "Source", Status: TenantStatusEnabled}
	require.NoError(t, db.Create(source).Error)
	target := &Tenant{Code: "target", Type: TenantTypeDistributor, Name: "Target", Status: TenantStatusEnabled}
	require.NoError(t, db.Create(target).Error)
	return &domainTestFixture{db: db, platform: platform, source: source, target: target}
}

func (f *domainTestFixture) createDomain(t *testing.T, tenant *Tenant, host, purpose, status string) *TenantDomain {
	t.Helper()
	now := time.Now().Unix()
	verified := now
	domain := &TenantDomain{
		TenantId:         &tenant.Id,
		Host:             host,
		PublicOrigin:     "https://" + host,
		Purpose:          purpose,
		Status:           status,
		DomainVerifiedAt: &verified,
		Version:          1,
		CreatedAt:        now,
		UpdatedAt:        now,
	}
	require.NoError(t, f.db.Create(domain).Error)
	return domain
}

func (f *domainTestFixture) activate(t *testing.T, tenant *Tenant, domain *TenantDomain) {
	t.Helper()
	require.NoError(t, f.db.Model(domain).Updates(map[string]any{"status": TenantDomainStatusActive}).Error)
	column := "active_domain_id"
	if domain.Purpose == TenantDomainPurposeAPI {
		column = "active_api_domain_id"
	}
	require.NoError(t, f.db.Model(&Tenant{}).Where("id = ?", tenant.Id).Update(column, domain.Id).Error)
}

func (f *domainTestFixture) reloadTenant(t *testing.T, id int64) *Tenant {
	t.Helper()
	var tenant Tenant
	require.NoError(t, f.db.First(&tenant, id).Error)
	return &tenant
}

func TestChangeDomainSiteRetiresImmediatelyAndRevokesSessions(t *testing.T) {
	f := setupDomainTest(t)
	oldSite := f.createDomain(t, f.source, "old.example.com", TenantDomainPurposeSite, TenantDomainStatusActive)
	f.activate(t, f.source, oldSite)
	newSite := f.createDomain(t, f.source, "new.example.com", TenantDomainPurposeSite, TenantDomainStatusPending)
	user := &User{Username: "u1", TenantId: f.source.Id, Status: common.UserStatusEnabled, AuthVersion: 1}
	require.NoError(t, f.db.Create(user).Error)
	now := time.Now().Unix()
	require.NoError(t, f.db.Create(&UserSession{SID: "sid-1", UserID: user.Id, TenantId: f.source.Id, Version: 1, UserAuthVersion: 1, Status: UserSessionStatusActive, RefreshHash: "r", ExpiresAt: now + 3600}).Error)

	require.NoError(t, ChangeDomain(f.source.Id, newSite.Id))

	var retired, active TenantDomain
	require.NoError(t, f.db.First(&retired, oldSite.Id).Error)
	require.NoError(t, f.db.First(&active, newSite.Id).Error)
	assert.Equal(t, TenantDomainStatusRetired, retired.Status)
	assert.Equal(t, TenantDomainStatusActive, active.Status)
	assert.NotNil(t, retired.RetiredAt)
	tenant := f.reloadTenant(t, f.source.Id)
	require.NotNil(t, tenant.ActiveDomainId)
	assert.Equal(t, newSite.Id, *tenant.ActiveDomainId)
	var session UserSession
	require.NoError(t, f.db.First(&session, "sid = ?", "sid-1").Error)
	assert.Equal(t, UserSessionStatusRevoked, session.Status)

	// Replaying the same change is a no-op and does not fail.
	require.NoError(t, ChangeDomain(f.source.Id, newSite.Id))
}

func TestChangeDomainAPIGraceIsFixedAndNotExtended(t *testing.T) {
	f := setupDomainTest(t)
	oldAPI := f.createDomain(t, f.source, "api1.example.com", TenantDomainPurposeAPI, TenantDomainStatusActive)
	f.activate(t, f.source, oldAPI)
	api2 := f.createDomain(t, f.source, "api2.example.com", TenantDomainPurposeAPI, TenantDomainStatusPending)
	start := time.Now().Unix()
	require.NoError(t, ChangeDomain(f.source.Id, api2.Id))
	var first TenantDomain
	require.NoError(t, f.db.First(&first, oldAPI.Id).Error)
	require.Equal(t, TenantDomainStatusGrace, first.Status)
	require.NotNil(t, first.GraceUntil)
	firstDeadline := *first.GraceUntil
	assert.GreaterOrEqual(t, firstDeadline, start+TenantDomainGraceDurationSeconds)
	assert.LessOrEqual(t, firstDeadline, time.Now().Unix()+TenantDomainGraceDurationSeconds)

	api3 := f.createDomain(t, f.source, "api3.example.com", TenantDomainPurposeAPI, TenantDomainStatusPending)
	require.NoError(t, ChangeDomain(f.source.Id, api3.Id))
	var second TenantDomain
	require.NoError(t, f.db.First(&second, oldAPI.Id).Error)
	assert.Equal(t, TenantDomainStatusGrace, second.Status)
	require.NotNil(t, second.GraceUntil)
	assert.Equal(t, firstDeadline, *second.GraceUntil, "a follow-up change must not extend the original grace deadline")

	var retiredOld TenantDomain
	require.NoError(t, f.db.First(&retiredOld, api2.Id).Error)
	assert.Equal(t, TenantDomainStatusGrace, retiredOld.Status)
}

func TestConcurrentChangeDomainSerializes(t *testing.T) {
	f := setupDomainTest(t)
	oldSite := f.createDomain(t, f.source, "old.example.com", TenantDomainPurposeSite, TenantDomainStatusActive)
	f.activate(t, f.source, oldSite)
	d1 := f.createDomain(t, f.source, "one.example.com", TenantDomainPurposeSite, TenantDomainStatusPending)
	d2 := f.createDomain(t, f.source, "two.example.com", TenantDomainPurposeSite, TenantDomainStatusPending)

	targets := []int64{d1.Id, d2.Id}
	errs := make(chan error, 2)
	for _, id := range targets {
		go func(domainID int64) {
			errs <- ChangeDomain(f.source.Id, domainID)
		}(id)
	}
	for range 2 {
		require.NoError(t, <-errs)
	}
	tenant := f.reloadTenant(t, f.source.Id)
	require.NotNil(t, tenant.ActiveDomainId)
	var domains []TenantDomain
	require.NoError(t, f.db.Where("tenant_id = ?", f.source.Id).Order("id").Find(&domains).Error)
	activeCount := 0
	for _, domain := range domains {
		if domain.Status == TenantDomainStatusActive {
			activeCount++
			assert.Equal(t, *tenant.ActiveDomainId, domain.Id)
		}
	}
	assert.Equal(t, 1, activeCount)
}

func TestTransferDomainAtomic(t *testing.T) {
	f := setupDomainTest(t)
	oldSourceSite := f.createDomain(t, f.source, "current.example.com", TenantDomainPurposeSite, TenantDomainStatusActive)
	f.activate(t, f.source, oldSourceSite)
	retired := f.createDomain(t, f.source, "moved.example.com", TenantDomainPurposeSite, TenantDomainStatusRetired)

	oldTargetSite := f.createDomain(t, f.target, "target-old.example.com", TenantDomainPurposeSite, TenantDomainStatusActive)
	f.activate(t, f.target, oldTargetSite)

	require.NoError(t, TransferDomain(f.source.Id, f.target.Id, retired.Id, int(f.platform.Id), "move", "verify-1"))

	var moved TenantDomain
	require.NoError(t, f.db.First(&moved, retired.Id).Error)
	require.NotNil(t, moved.TenantId)
	assert.Equal(t, f.target.Id, *moved.TenantId)
	assert.Equal(t, TenantDomainStatusActive, moved.Status)
	assert.Equal(t, retired.Id, moved.Id, "transfer reuses the same row")

	source := f.reloadTenant(t, f.source.Id)
	require.NotNil(t, source.ActiveDomainId)
	assert.Equal(t, oldSourceSite.Id, *source.ActiveDomainId, "source pointer is untouched")

	target := f.reloadTenant(t, f.target.Id)
	require.NotNil(t, target.ActiveDomainId)
	assert.Equal(t, retired.Id, *target.ActiveDomainId)
	var retiredTarget TenantDomain
	require.NoError(t, f.db.First(&retiredTarget, oldTargetSite.Id).Error)
	assert.Equal(t, TenantDomainStatusRetired, retiredTarget.Status)

	var audit DomainTransfer
	require.NoError(t, f.db.Where("tenant_domain_id = ?", retired.Id).First(&audit).Error)
	assert.Equal(t, f.source.Id, audit.FromTenantId)
	assert.Equal(t, f.target.Id, audit.ToTenantId)
	assert.Equal(t, "https://moved.example.com", audit.OriginalPublicOrigin)
	assert.Equal(t, "verify-1", audit.VerificationRef)

	// Replaying the same transfer fails because the row is active now.
	require.ErrorIs(t, TransferDomain(f.source.Id, f.target.Id, retired.Id, int(f.platform.Id), "move", "verify-1"), ErrDomainOwnershipMismatch)
}

func TestTransferDomainRejectsActiveGraceAndPlatform(t *testing.T) {
	f := setupDomainTest(t)
	active := f.createDomain(t, f.source, "active.example.com", TenantDomainPurposeSite, TenantDomainStatusActive)
	grace := f.createDomain(t, f.source, "grace.example.com", TenantDomainPurposeAPI, TenantDomainStatusGrace)
	pending := f.createDomain(t, f.source, "pending.example.com", TenantDomainPurposeSite, TenantDomainStatusPending)

	require.ErrorIs(t, TransferDomain(f.source.Id, f.target.Id, active.Id, int(f.platform.Id), "move", "v"), ErrDomainNotTransferable)
	require.ErrorIs(t, TransferDomain(f.source.Id, f.target.Id, grace.Id, int(f.platform.Id), "move", "v"), ErrDomainNotTransferable)
	require.ErrorIs(t, TransferDomain(f.source.Id, f.target.Id, pending.Id, int(f.platform.Id), "move", "v"), ErrDomainNotTransferable)

	// Platform may never be a transfer source or target.
	platformSite := f.createDomain(t, f.platform, "platform.example.com", TenantDomainPurposeSite, TenantDomainStatusActive)
	f.activate(t, f.platform, platformSite)
	retired := f.createDomain(t, f.source, "retired.example.com", TenantDomainPurposeSite, TenantDomainStatusRetired)
	require.ErrorIs(t, TransferDomain(f.platform.Id, f.target.Id, platformSite.Id, 1, "move", "v"), ErrPlatformDomainImmutable)
	platformRetired := f.createDomain(t, f.platform, "platform-retired.example.com", TenantDomainPurposeSite, TenantDomainStatusRetired)
	require.ErrorIs(t, TransferDomain(f.platform.Id, f.target.Id, platformRetired.Id, 1, "move", "v"), ErrPlatformDomainImmutable)
	require.ErrorIs(t, TransferDomain(f.source.Id, f.platform.Id, retired.Id, 1, "move", "v"), ErrPlatformDomainImmutable)
}

func TestRetireExpiredGraceDomains(t *testing.T) {
	f := setupDomainTest(t)
	now := time.Now().Unix()
	expired := now - 1
	apiDomain := f.createDomain(t, f.source, "expired.example.com", TenantDomainPurposeAPI, TenantDomainStatusGrace)
	require.NoError(t, f.db.Model(apiDomain).Update("grace_until", expired).Error)
	future := now + 3600
	live := f.createDomain(t, f.source, "live.example.com", TenantDomainPurposeAPI, TenantDomainStatusGrace)
	require.NoError(t, f.db.Model(live).Update("grace_until", future).Error)

	count, err := RetireExpiredGraceDomains(now)
	require.NoError(t, err)
	assert.EqualValues(t, 1, count)
	var expiredRow, liveRow TenantDomain
	require.NoError(t, f.db.First(&expiredRow, apiDomain.Id).Error)
	require.NoError(t, f.db.First(&liveRow, live.Id).Error)
	assert.Equal(t, TenantDomainStatusRetired, expiredRow.Status)
	assert.Equal(t, TenantDomainStatusGrace, liveRow.Status)
}
