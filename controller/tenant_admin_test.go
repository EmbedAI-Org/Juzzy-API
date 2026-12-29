package controller

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type tenantAdminFixture struct {
	db       *gorm.DB
	platform *model.Tenant
}

func setupTenantAdminTest(t *testing.T) *tenantAdminFixture {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "tenant-admin.db") + "?_pragma=busy_timeout(5000)&_txlock=immediate"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(
		&model.Tenant{}, &model.TenantDomain{}, &model.TenantMember{}, &model.TenantOwnerInvitation{},
		&model.TenantSetting{}, &model.TenantSettlementScope{}, &model.TenantSettlementRule{},
		&model.TenantSettlementBeneficiary{}, &model.TenantSettlementRuleItem{}, &model.User{},
		&model.UserSession{}, &model.UserAccessToken{}, &model.Token{}, &model.AuthFlow{},
		&model.Setup{}, &model.Option{}, &model.DomainTransfer{},
		&model.TopUp{}, &model.SubscriptionOrder{}, &model.AuditLog{},
	))
	oldDB, oldLog := model.DB, model.LOG_DB
	oldMain, oldLogType := common.MainDatabaseType(), common.LogDatabaseType()
	oldRedis := common.RedisEnabled
	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	common.RedisEnabled = false
	t.Cleanup(func() {
		model.DB, model.LOG_DB = oldDB, oldLog
		common.SetDatabaseTypes(oldMain, oldLogType)
		common.RedisEnabled = oldRedis
		_ = sqlDB.Close()
	})
	require.NoError(t, model.InitPlatformData())
	platform, err := model.GetTenantById(model.GetPlatformTenantId())
	require.NoError(t, err)
	return &tenantAdminFixture{db: db, platform: platform}
}

func (f *tenantAdminFixture) newSubdomainTenant(t *testing.T, code, prefix string) *model.Tenant {
	t.Helper()
	tenant, _, err := model.CreateTenant(model.CreateTenantInput{
		Code: code, Type: model.TenantTypeDistributor, Name: code,
		Prefix: prefix, RootDomain: "example.test",
	})
	require.NoError(t, err)
	return tenant
}

func (f *tenantAdminFixture) createActiveOwner(t *testing.T, tenant *model.Tenant, email string) *model.User {
	t.Helper()
	result, err := model.CreateOwnerInvitation(tenant.Id, email, 1)
	require.NoError(t, err)
	user, err := model.ActivateOwnerInvitation(tenant.Id, result.Token, "Str0ngPass!2026", result.SiteHost)
	require.NoError(t, err)
	return user
}

func (f *tenantAdminFixture) addDefaultRule(t *testing.T, tenant *model.Tenant, ratios ...int) {
	t.Helper()
	items := make([]model.SettlementRuleItemInput, 0, len(ratios))
	for i, ratio := range ratios {
		items = append(items, model.SettlementRuleItemInput{
			Type: model.TenantTypePlatform, Code: "platform", TenantID: &f.platform.Id, RatioBps: ratio,
		})
		_ = i
	}
	// Duplicate codes are invalid; use unique codes per item.
	if len(ratios) > 1 {
		items = items[:0]
		for i, ratio := range ratios {
			code := "beneficiary-" + string(rune('a'+i))
			items = append(items, model.SettlementRuleItemInput{
				Type: model.TenantTypeDistributor, Code: code, RatioBps: ratio,
			})
		}
	}
	_, err := model.UpsertDefaultSettlementRule(tenant.Id, model.UpsertSettlementRuleInput{Items: items})
	require.NoError(t, err)
}

func TestCreateTenantRejectsPlatformAndInvalidInput(t *testing.T) {
	_ = setupTenantAdminTest(t)
	_, _, err := model.CreateTenant(model.CreateTenantInput{Code: "bad", Type: model.TenantTypePlatform, Name: "bad"})
	assert.ErrorIs(t, err, model.ErrTenantTypeInvalid)
	_, _, err = model.CreateTenant(model.CreateTenantInput{Code: "bad", Type: "unknown", Name: "bad"})
	assert.ErrorIs(t, err, model.ErrTenantTypeInvalid)
	_, _, err = model.CreateTenant(model.CreateTenantInput{Code: "BAD CODE", Type: model.TenantTypeDistributor, Name: "bad"})
	assert.ErrorIs(t, err, model.ErrTenantCodeInvalid)
	_, _, err = model.CreateTenant(model.CreateTenantInput{Code: "acme", Type: model.TenantTypeDistributor, Name: "acme", Prefix: "acme-api", RootDomain: "example.test"})
	assert.ErrorIs(t, err, model.ErrTenantDomainInvalid)
	_, _, err = model.CreateTenant(model.CreateTenantInput{Code: "api", Type: model.TenantTypeDistributor, Name: "Reserved"})
	assert.ErrorIs(t, err, model.ErrTenantCodeReserved)
	emptyTenant, domains, err := model.CreateTenant(model.CreateTenantInput{Code: "empty", Type: model.TenantTypeDistributor, Name: "Empty"})
	require.NoError(t, err)
	assert.Equal(t, "empty", emptyTenant.Code)
	assert.Empty(t, domains)

	tenant, domains, err := model.CreateTenant(model.CreateTenantInput{
		Code: "acme", Type: model.TenantTypeDistributor, Name: "Acme", Prefix: "acme", RootDomain: "example.test",
	})
	require.NoError(t, err)
	require.Len(t, domains, 2)
	assert.Equal(t, model.TenantStatusDisabled, tenant.Status)
	for _, domain := range domains {
		assert.Equal(t, "pending", domain.Status)
		require.NotNil(t, domain.DomainVerifiedAt)
	}
	assert.Equal(t, "acme.example.test", domains[0].Host)
	assert.Equal(t, "acme-api.example.test", domains[1].Host)
	_, _, err = model.CreateTenant(model.CreateTenantInput{Code: "acme", Type: model.TenantTypeDistributor, Name: "Acme 2", Prefix: "acme", RootDomain: "example.test"})
	assert.ErrorIs(t, err, model.ErrTenantCodeExists)
	_, derivedDomains, err := model.CreateTenant(model.CreateTenantInput{
		Code: "derived", Type: model.TenantTypeDistributor, Name: "Derived", Prefix: "derived",
	})
	require.NoError(t, err)
	require.Len(t, derivedDomains, 2)
	assert.Equal(t, "derived.example.test", derivedDomains[0].Host)
	assert.Equal(t, "derived-api.example.test", derivedDomains[1].Host)
}

func TestEnableTenantGateAndLifecycle(t *testing.T) {
	f := setupTenantAdminTest(t)
	tenant, domains, err := model.CreateTenant(model.CreateTenantInput{
		Code: "gate", Type: model.TenantTypeDistributor, Name: "Gate",
		SiteHost: "gate.example.test", ApiHost: "gate-api.example.test",
	})
	require.NoError(t, err)
	require.Len(t, domains, 2)
	for _, domain := range domains {
		assert.Equal(t, "pending", domain.Status)
		assert.Nil(t, domain.DomainVerifiedAt)
	}

	// Path mode: domain bindings are optional, so enable reaches the owner gate.
	_, err = model.EnableTenant(tenant.Id)
	assert.ErrorIs(t, err, model.ErrTenantOwnerRequired)

	// Verify both domains through the challenge flow: still pending until enable.
	for _, domain := range domains {
		challenge, err := model.GenerateDomainVerificationChallenge(tenant.Id, domain.Id)
		require.NoError(t, err)
		_, err = model.ConfirmDomainVerification(tenant.Id, domain.Id, "wrong-token")
		assert.ErrorIs(t, err, model.ErrTenantDomainChallengeInvalid)
		confirmed, err := model.ConfirmDomainVerification(tenant.Id, domain.Id, challenge.Token)
		require.NoError(t, err)
		assert.Equal(t, model.TenantDomainStatusPending, confirmed.Status)
		require.NotNil(t, confirmed.DomainVerifiedAt)
	}

	// Verified domains but no owner.
	_, err = model.EnableTenant(tenant.Id)
	assert.ErrorIs(t, err, model.ErrTenantOwnerRequired)

	f.createActiveOwner(t, tenant, "owner@gate.test")
	_, err = model.EnableTenant(tenant.Id)
	assert.ErrorIs(t, err, model.ErrTenantDefaultRuleRequired)

	_, err = model.UpsertDefaultSettlementRule(tenant.Id, model.UpsertSettlementRuleInput{Items: []model.SettlementRuleItemInput{
		{Type: model.TenantTypePlatform, Code: "platform-a", RatioBps: 9000},
	}})
	assert.ErrorIs(t, err, model.ErrSettlementRuleInvalid)

	f.addDefaultRule(t, tenant, 6000, 4000)
	enabled, err := model.EnableTenant(tenant.Id)
	require.NoError(t, err)
	assert.Equal(t, model.TenantStatusEnabled, enabled.Status)
	require.NotNil(t, enabled.ActiveDomainId)
	require.NotNil(t, enabled.ActiveApiDomainId)
	for _, id := range []int64{*enabled.ActiveDomainId, *enabled.ActiveApiDomainId} {
		domain, err := model.GetTenantDomainById(id)
		require.NoError(t, err)
		assert.Equal(t, model.TenantDomainStatusActive, domain.Status)
		require.NotNil(t, domain.FirstEnabledAt)
	}

	// UpdateTenant cannot flip status, code or type.
	newStatus := model.TenantStatusDisabled
	_, err = model.UpdateTenant(tenant.Id, model.UpdateTenantInput{Status: &newStatus})
	assert.ErrorIs(t, err, model.ErrTenantStatusImmutable)
	_, err = model.UpdateTenant(tenant.Id, model.UpdateTenantInput{Code: "other"})
	assert.ErrorIs(t, err, model.ErrTenantCodeImmutable)
	_, err = model.UpdateTenant(tenant.Id, model.UpdateTenantInput{Type: model.TenantTypeComputeCenter})
	assert.ErrorIs(t, err, model.ErrTenantTypeImmutable)
	name := "Gate Renamed"
	updated, err := model.UpdateTenant(tenant.Id, model.UpdateTenantInput{Name: &name})
	require.NoError(t, err)
	assert.Equal(t, "Gate Renamed", updated.Name)

	_, err = model.DisableTenant(tenant.Id)
	require.NoError(t, err)
	disabled, err := model.GetTenantById(tenant.Id)
	require.NoError(t, err)
	assert.Equal(t, model.TenantStatusDisabled, disabled.Status)
	reenabled, err := model.EnableTenant(tenant.Id)
	require.NoError(t, err)
	assert.Equal(t, model.TenantStatusEnabled, reenabled.Status)
}

func TestDefaultSettlementRuleContinuity(t *testing.T) {
	f := setupTenantAdminTest(t)
	tenant := f.newSubdomainTenant(t, "rules", "rules")
	f.createActiveOwner(t, tenant, "owner@rules.test")
	f.addDefaultRule(t, tenant, 10000)
	_, err := model.EnableTenant(tenant.Id)
	require.NoError(t, err)

	// An enabled tenant cannot save a last rule that expires without a successor.
	validTo := time.Now().Unix() + 120
	_, err = model.UpsertDefaultSettlementRule(tenant.Id, model.UpsertSettlementRuleInput{
		ValidTo: &validTo,
		Items: []model.SettlementRuleItemInput{
			{Type: model.TenantTypePlatform, Code: "platform", TenantID: &f.platform.Id, RatioBps: 10000},
		},
	})
	assert.ErrorIs(t, err, model.ErrSettlementRuleContinuity)
	current, err := model.GetDefaultSettlementRule(tenant.Id)
	require.NoError(t, err)
	assert.Nil(t, current.Rule.ValidTo)

	// Open-ended successors remain allowed.
	nextStart := time.Now().Unix() + 5
	_, err = model.UpsertDefaultSettlementRule(tenant.Id, model.UpsertSettlementRuleInput{
		ValidFrom: nextStart,
		Items: []model.SettlementRuleItemInput{
			{Type: model.TenantTypePlatform, Code: "platform-next", TenantID: &f.platform.Id, RatioBps: 10000},
		},
	})
	require.NoError(t, err)

	// A future successor cannot leave a gap after the current rule ends.
	gapTenant := f.newSubdomainTenant(t, "gaprule", "gaprule")
	f.createActiveOwner(t, gapTenant, "owner@gaprule.test")
	gapEnd := time.Now().Unix() + 60
	_, err = model.UpsertDefaultSettlementRule(gapTenant.Id, model.UpsertSettlementRuleInput{
		ValidFrom: time.Now().Unix(),
		ValidTo:   &gapEnd,
		Items: []model.SettlementRuleItemInput{
			{Type: model.TenantTypePlatform, Code: "platform-gap", TenantID: &f.platform.Id, RatioBps: 10000},
		},
	})
	require.NoError(t, err)
	_, err = model.UpsertDefaultSettlementRule(gapTenant.Id, model.UpsertSettlementRuleInput{
		ValidFrom: gapEnd + 5,
		Items: []model.SettlementRuleItemInput{
			{Type: model.TenantTypePlatform, Code: "platform-gap-next", TenantID: &f.platform.Id, RatioBps: 10000},
		},
	})
	assert.ErrorIs(t, err, model.ErrSettlementRuleContinuity)
	// Enabling is rejected while the only rule would eventually lapse.
	_, err = model.EnableTenant(gapTenant.Id)
	assert.ErrorIs(t, err, model.ErrTenantDefaultRuleRequired)
}

func TestOwnerInvitationLifecycle(t *testing.T) {
	f := setupTenantAdminTest(t)
	tenant := f.newSubdomainTenant(t, "invite", "invite")

	result, err := model.CreateOwnerInvitation(tenant.Id, "Owner@Invite.Test", 1)
	require.NoError(t, err)
	require.NotEmpty(t, result.Token)
	assert.NotEqual(t, result.Token, result.Invitation.TokenHash)
	assert.Equal(t, "owner@invite.test", result.Invitation.NormalizedEmail)
	assert.Equal(t, model.TenantOwnerInvitationStatusPending, result.Invitation.Status)
	assert.Equal(t, common.UserStatusDisabled, result.User.Status)

	// Wrong host is rejected.
	_, _, err = model.VerifyOwnerInvitation(tenant.Id, result.Token, "other.example.test")
	assert.ErrorIs(t, err, model.ErrOwnerInvitationHostMismatch)
	_, err = model.ActivateOwnerInvitation(tenant.Id, result.Token, "Str0ngPass!2026", "other.example.test")
	assert.ErrorIs(t, err, model.ErrOwnerInvitationHostMismatch)

	// Reissue invalidates the previous token.
	reissued, err := model.ReissueOwnerInvitation(tenant.Id, 1)
	require.NoError(t, err)
	require.NotEqual(t, result.Token, reissued.Token)
	_, _, err = model.VerifyOwnerInvitation(tenant.Id, result.Token, result.SiteHost)
	assert.ErrorIs(t, err, model.ErrOwnerInvitationNotPending)
	_, _, err = model.VerifyOwnerInvitation(tenant.Id, reissued.Token, result.SiteHost)
	require.NoError(t, err)

	// Expired invitations are rejected.
	require.NoError(t, f.db.Model(&model.TenantOwnerInvitation{}).Where("id = ?", reissued.Invitation.Id).Update("expires_at", time.Now().Unix()-1).Error)
	_, _, err = model.VerifyOwnerInvitation(tenant.Id, reissued.Token, result.SiteHost)
	assert.ErrorIs(t, err, model.ErrOwnerInvitationExpired)

	// Fresh invitation can be revoked.
	third, err := model.ReissueOwnerInvitation(tenant.Id, 1)
	require.NoError(t, err)
	affected, err := model.RevokeOwnerInvitation(tenant.Id)
	require.NoError(t, err)
	assert.EqualValues(t, 1, affected)
	_, _, err = model.VerifyOwnerInvitation(tenant.Id, third.Token, result.SiteHost)
	assert.ErrorIs(t, err, model.ErrOwnerInvitationNotPending)

	// Activate exactly once.
	fourth, err := model.ReissueOwnerInvitation(tenant.Id, 1)
	require.NoError(t, err)
	activated, err := model.ActivateOwnerInvitation(tenant.Id, fourth.Token, "Str0ngPass!2026", result.SiteHost)
	require.NoError(t, err)
	assert.Equal(t, common.UserStatusEnabled, activated.Status)
	_, err = model.ActivateOwnerInvitation(tenant.Id, fourth.Token, "Str0ngPass!2026", result.SiteHost)
	assert.ErrorIs(t, err, model.ErrOwnerInvitationNotPending)
	_, _, err = model.VerifyOwnerInvitation(tenant.Id, fourth.Token, result.SiteHost)
	assert.ErrorIs(t, err, model.ErrOwnerInvitationNotPending)
}

func TestInvitationConcurrentActivate(t *testing.T) {
	f := setupTenantAdminTest(t)
	tenant := f.newSubdomainTenant(t, "concurrent", "concurrent")
	result, err := model.CreateOwnerInvitation(tenant.Id, "race@concurrent.test", 1)
	require.NoError(t, err)

	var wg sync.WaitGroup
	var mu sync.Mutex
	successes := 0
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := model.ActivateOwnerInvitation(tenant.Id, result.Token, "Str0ngPass!2026", result.SiteHost); err == nil {
				mu.Lock()
				successes++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	assert.Equal(t, 1, successes)
	var accepted int64
	require.NoError(t, f.db.Model(&model.TenantOwnerInvitation{}).Where("tenant_id = ? AND status = ?", tenant.Id, model.TenantOwnerInvitationStatusAccepted).Count(&accepted).Error)
	assert.EqualValues(t, 1, accepted)
}

func TestDomainVerificationFlowAndRelease(t *testing.T) {
	f := setupTenantAdminTest(t)
	tenant, _, err := model.CreateTenant(model.CreateTenantInput{
		Code: "domainflow", Type: model.TenantTypeComputeCenter, Name: "Domain Flow",
		SiteHost: "seed-site.domainflow.test", ApiHost: "seed-api.domainflow.test",
	})
	require.NoError(t, err)
	domain, err := model.BindTenantDomain(tenant.Id, model.TenantDomainPurposeSite, "site.domainflow.test", "")
	require.NoError(t, err)
	assert.Equal(t, model.TenantDomainStatusPending, domain.Status)
	assert.Nil(t, domain.DomainVerifiedAt)
	_, err = model.BindTenantDomain(tenant.Id, model.TenantDomainPurposeSite, "site.domainflow.test", "")
	assert.ErrorIs(t, err, model.ErrTenantDomainDuplicate)

	// Expired challenge must be regenerated before confirming.
	expired, err := model.GenerateDomainVerificationChallenge(tenant.Id, domain.Id)
	require.NoError(t, err)
	require.NoError(t, f.db.Model(&model.TenantDomain{}).Where("id = ?", domain.Id).Update("verification_expires_at", time.Now().Unix()-5).Error)
	_, err = model.ConfirmDomainVerification(tenant.Id, domain.Id, expired.Token)
	assert.ErrorIs(t, err, model.ErrTenantDomainChallengeExpired)

	challenge, err := model.GenerateDomainVerificationChallenge(tenant.Id, domain.Id)
	require.NoError(t, err)
	assert.NotEqual(t, expired.Token, challenge.Token)
	confirmed, err := model.ConfirmDomainVerification(tenant.Id, domain.Id, challenge.Token)
	require.NoError(t, err)
	assert.Equal(t, model.TenantDomainStatusPending, confirmed.Status)
	require.NotNil(t, confirmed.DomainVerifiedAt)

	// Unused pending domains (verified or not) can be released.
	extraVerified, err := model.BindTenantDomain(tenant.Id, model.TenantDomainPurposeSite, "extra.domainflow.test", "")
	require.NoError(t, err)
	extraChallenge, err := model.GenerateDomainVerificationChallenge(tenant.Id, extraVerified.Id)
	require.NoError(t, err)
	_, err = model.ConfirmDomainVerification(tenant.Id, extraVerified.Id, extraChallenge.Token)
	require.NoError(t, err)
	releasedVerified, err := model.ReleaseUnusedDomain(tenant.Id, extraVerified.Id)
	require.NoError(t, err)
	assert.Equal(t, model.TenantDomainStatusReleased, releasedVerified.Status)

	unverified, err := model.BindTenantDomain(tenant.Id, model.TenantDomainPurposeAPI, "api.domainflow.test", "")
	require.NoError(t, err)
	released, err := model.ReleaseUnusedDomain(tenant.Id, unverified.Id)
	require.NoError(t, err)
	assert.Equal(t, model.TenantDomainStatusReleased, released.Status)

	// A pending verified domain becomes active only on enable.
	apiDomain, err := model.BindTenantDomain(tenant.Id, model.TenantDomainPurposeAPI, "api2.domainflow.test", "")
	require.NoError(t, err)
	apiChallenge, err := model.GenerateDomainVerificationChallenge(tenant.Id, apiDomain.Id)
	require.NoError(t, err)
	_, err = model.ConfirmDomainVerification(tenant.Id, apiDomain.Id, apiChallenge.Token)
	require.NoError(t, err)
	f.createActiveOwner(t, tenant, "owner@domainflow.test")
	f.addDefaultRule(t, tenant, 10000)
	enabled, err := model.EnableTenant(tenant.Id)
	require.NoError(t, err)
	require.NotNil(t, enabled.ActiveDomainId)
	require.NotNil(t, enabled.ActiveApiDomainId)
	activeSite, err := model.GetTenantDomainById(*enabled.ActiveDomainId)
	require.NoError(t, err)
	assert.Equal(t, model.TenantDomainStatusActive, activeSite.Status)
}

func TestAssignOtherTenantUserRejectedAndOwnerConstraints(t *testing.T) {
	f := setupTenantAdminTest(t)
	first := f.newSubdomainTenant(t, "first", "first")
	second := f.newSubdomainTenant(t, "second", "second")
	owner := f.createActiveOwner(t, first, "owner@first.test")
	f.createActiveOwner(t, second, "owner@second.test")

	err := model.AssignTenantOwner(second.Id, owner.Id, 1)
	assert.ErrorIs(t, err, model.ErrTenantUserNotAvailable)

	extra := model.User{TenantId: first.Id, Username: "extra", DisplayName: "extra", Email: "extra@first.test", NormalizedEmail: strPtr("extra@first.test"), Password: "hash", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, AuthVersion: 1, AffCode: "extra-aff"}
	require.NoError(t, f.db.Create(&extra).Error)
	require.NoError(t, model.AssignTenantOwner(first.Id, extra.Id, 1))
	err = model.AssignTenantOwner(first.Id, extra.Id, 1)
	assert.ErrorIs(t, err, model.ErrOwnerAlreadyAssigned)

	f.addDefaultRule(t, first, 10000)
	_, err = model.EnableTenant(first.Id)
	require.NoError(t, err)
	// Last owner cannot be removed while enabled.
	err = model.RemoveTenantOwner(first.Id, extra.Id, 1)
	require.NoError(t, err)
	err = model.RemoveTenantOwner(first.Id, owner.Id, 1)
	assert.ErrorIs(t, err, model.ErrLastOwnerRemoval)

	_, err = model.DisableTenant(first.Id)
	require.NoError(t, err)
	err = model.RemoveTenantOwner(first.Id, owner.Id, 1)
	assert.NoError(t, err)
}

func TestPlatformProtected(t *testing.T) {
	f := setupTenantAdminTest(t)
	_, err := model.DisableTenant(f.platform.Id)
	assert.ErrorIs(t, err, model.ErrPlatformTenantProtected)
	err = model.SoftDeleteTenant(f.platform.Id, 1)
	assert.ErrorIs(t, err, model.ErrPlatformTenantProtected)
	_, err = model.UpdateTenant(f.platform.Id, model.UpdateTenantInput{Code: "platform2"})
	assert.ErrorIs(t, err, model.ErrTenantCodeImmutable)
	_, err = model.UpdateTenant(f.platform.Id, model.UpdateTenantInput{Type: model.TenantTypeDistributor})
	assert.ErrorIs(t, err, model.ErrTenantTypeImmutable)
	newStatus := model.TenantStatusDisabled
	_, err = model.UpdateTenant(f.platform.Id, model.UpdateTenantInput{Status: &newStatus})
	assert.ErrorIs(t, err, model.ErrTenantStatusImmutable)
	// A second platform cannot be created through the public create API.
	_, _, err = model.CreateTenant(model.CreateTenantInput{Code: "platform2", Type: model.TenantTypePlatform, Name: "Platform 2"})
	assert.ErrorIs(t, err, model.ErrTenantTypeInvalid)
}

func TestSoftDeleteGating(t *testing.T) {
	f := setupTenantAdminTest(t)
	tenant := f.newSubdomainTenant(t, "softdel", "softdel")
	owner := f.createActiveOwner(t, tenant, "owner@softdel.test")
	f.addDefaultRule(t, tenant, 10000)
	_, err := model.EnableTenant(tenant.Id)
	require.NoError(t, err)

	// Enabled tenant cannot be soft deleted.
	err = model.SoftDeleteTenant(tenant.Id, 1)
	assert.ErrorIs(t, err, model.ErrTenantNotDisabled)

	// Non-owner active user blocks soft delete (even when only disabled).
	member := model.User{TenantId: tenant.Id, Username: "member", DisplayName: "member", Email: "member@softdel.test", NormalizedEmail: strPtr("member@softdel.test"), Password: "hash", Role: common.RoleCommonUser, Status: common.UserStatusDisabled, AuthVersion: 1, AffCode: "member-aff"}
	require.NoError(t, f.db.Create(&member).Error)
	_, err = model.DisableTenant(tenant.Id)
	require.NoError(t, err)
	err = model.SoftDeleteTenant(tenant.Id, 1)
	assert.ErrorIs(t, err, model.ErrTenantHasActiveUsers)
	require.NoError(t, f.db.Model(&model.User{}).Where("id = ?", member.Id).Update("deleted_at", time.Now()).Error)

	// Owner with balance blocks soft delete.
	require.NoError(t, f.db.Model(&model.User{}).Where("id = ?", owner.Id).Update("quota", int64(123)).Error)
	err = model.SoftDeleteTenant(tenant.Id, 1)
	assert.ErrorIs(t, err, model.ErrTenantHasBalance)
	require.NoError(t, f.db.Model(&model.User{}).Where("id = ?", owner.Id).Update("quota", int64(0)).Error)

	// Seed credentials to verify revocation.
	now := time.Now().Unix()
	// Unsettled pending payment orders block soft delete.
	require.NoError(t, f.db.Create(&model.TopUp{
		UserId: owner.Id, TradeNo: "softdel-topup", Amount: 1, Money: 1,
		Status: common.TopUpStatusPending, CreateTime: now,
	}).Error)
	err = model.SoftDeleteTenant(tenant.Id, 1)
	assert.ErrorIs(t, err, model.ErrTenantHasUnsettledAccounting)
	domains, err := model.ListTenantDomains(tenant.Id)
	require.NoError(t, err)
	for _, domain := range domains {
		assert.NotEqual(t, model.TenantDomainStatusRetired, domain.Status)
	}
	require.NoError(t, f.db.Model(&model.TopUp{}).Where("trade_no = ?", "softdel-topup").Update("status", common.TopUpStatusFailed).Error)

	require.NoError(t, f.db.Create(&model.UserSession{SID: "softdel-sid", UserID: owner.Id, TenantId: tenant.Id, Version: 1, UserAuthVersion: 1, Status: model.UserSessionStatusActive, RefreshHash: "hash", ExpiresAt: now + 3600}).Error)
	require.NoError(t, f.db.Create(&model.Token{UserId: owner.Id, TenantId: tenant.Id, Key: "softdel-key", Name: "k", Status: common.TokenStatusEnabled, CreatedTime: now, AccessedTime: now}).Error)
	require.NoError(t, f.db.Create(&model.TenantOwnerInvitation{TenantId: tenant.Id, UserId: owner.Id, NormalizedEmail: "owner@softdel.test", TokenHash: "pending-hash", ExpiresAt: now + 100, Status: model.TenantOwnerInvitationStatusPending, CreatedRootId: 1, Version: 1}).Error)

	require.NoError(t, model.SoftDeleteTenant(tenant.Id, 1))
	_, err = model.GetTenantById(tenant.Id)
	assert.Error(t, err)

	domains, err = model.ListTenantDomains(tenant.Id)
	require.NoError(t, err)
	require.NotEmpty(t, domains)
	for _, domain := range domains {
		assert.NotEqual(t, model.TenantDomainStatusActive, domain.Status)
		assert.NotEqual(t, model.TenantDomainStatusPending, domain.Status)
		assert.NotEqual(t, model.TenantDomainStatusGrace, domain.Status)
	}
	var tenantRow model.Tenant
	require.NoError(t, f.db.Unscoped().First(&tenantRow, tenant.Id).Error)
	assert.Nil(t, tenantRow.ActiveDomainId)
	assert.Nil(t, tenantRow.ActiveApiDomainId)
	assert.True(t, tenantRow.DeletedAt.Valid)
	var session model.UserSession
	require.NoError(t, f.db.First(&session, "sid = ?", "softdel-sid").Error)
	assert.Equal(t, model.UserSessionStatusRevoked, session.Status)
	var tokenCount int64
	require.NoError(t, f.db.Model(&model.Token{}).Where("user_id = ?", owner.Id).Count(&tokenCount).Error)
	assert.Zero(t, tokenCount)
	var invitation model.TenantOwnerInvitation
	require.NoError(t, f.db.First(&invitation, "token_hash = ?", "pending-hash").Error)
	assert.Equal(t, model.TenantOwnerInvitationStatusRevoked, invitation.Status)
}

func strPtr(s string) *string { return &s }

func TestCreateTenantOwnerHandlerCreatesOwnerAndAuditsWithoutPassword(t *testing.T) {
	f := setupTenantAdminTest(t)
	tenant := f.newSubdomainTenant(t, "handler", "handler")

	gin.SetMode(gin.TestMode)
	body := `{"username":"direct-owner","password":"Str0ngPass!2026"}`
	request := httptest.NewRequest(http.MethodPost, "/api/admin/tenants/"+strconv.FormatInt(tenant.Id, 10)+"/owners", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = request
	c.Params = gin.Params{{Key: "id", Value: strconv.FormatInt(tenant.Id, 10)}}
	c.Set("id", 1)
	c.Set("role", common.RoleRootUser)

	CreateTenantOwner(c)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	responseBody := recorder.Body.String()
	assert.Contains(t, responseBody, `"username":"direct-owner"`)
	assert.Contains(t, responseBody, `"role":"owner"`)
	assert.NotContains(t, responseBody, "Str0ngPass!2026")
	assert.NotContains(t, responseBody, "password")
	assert.NotContains(t, responseBody, "$argon2")

	var audit model.AuditLog
	require.NoError(t, f.db.Where("action = ?", "tenant.owner_create").First(&audit).Error)
	assert.True(t, audit.Success)
	assert.Contains(t, audit.Content, "direct-owner")
	assert.NotContains(t, audit.Content, "Str0ngPass!2026")
	require.NotNil(t, audit.Other.Op)
	assert.Equal(t, "tenant.owner_create", audit.Other.Op.Action)
	encodedOther, err := common.Marshal(audit.Other)
	require.NoError(t, err)
	assert.NotContains(t, string(encodedOther), "Str0ngPass!2026")

	// Duplicate usernames and weak passwords map to conflict/bad-request.
	post := func(payload string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/admin/tenants/"+strconv.FormatInt(tenant.Id, 10)+"/owners", strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(rec)
		ctx.Request = req
		ctx.Params = gin.Params{{Key: "id", Value: strconv.FormatInt(tenant.Id, 10)}}
		ctx.Set("id", 1)
		ctx.Set("role", common.RoleRootUser)
		CreateTenantOwner(ctx)
		return rec
	}
	duplicate := post(`{"username":"direct-owner","password":"Str0ngPass!2026"}`)
	assert.Equal(t, http.StatusConflict, duplicate.Code, duplicate.Body.String())
	assert.Contains(t, duplicate.Body.String(), "username is already in use in this tenant")
	weak := post(`{"username":"other-owner","password":"short"}`)
	assert.Equal(t, http.StatusBadRequest, weak.Code, weak.Body.String())
	assert.Contains(t, weak.Body.String(), "Password must contain between 8 and 128 characters.")
}
