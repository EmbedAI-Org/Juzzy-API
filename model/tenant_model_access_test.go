package model

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type phase05Fixture struct {
	db         *gorm.DB
	platformID int64
	center     *Tenant
	center2    *Tenant
	dist       *Tenant
}

func setupPhase05ModelTest(t *testing.T) *phase05Fixture {
	t.Helper()
	f := setupPlatformInitTest(t)
	require.NoError(t, f.db.AutoMigrate(
		&Model{}, &TenantModel{}, &TenantModelSource{}, &TenantModelPricing{},
		&Channel{}, &ChannelInFlight{}, &Ability{}, &Task{}, &Log{}, &QuotaData{}, &PerfMetric{},
	))
	require.NoError(t, InitPlatformData())
	platformID := GetPlatformTenantId()
	require.Greater(t, platformID, int64(0))
	center := newPhase05Tenant(t, "center1", TenantTypeComputeCenter)
	center2 := newPhase05Tenant(t, "center2", TenantTypeComputeCenter)
	dist := newPhase05Tenant(t, "dist1", TenantTypeDistributor)
	return &phase05Fixture{db: f.db, platformID: platformID, center: center, center2: center2, dist: dist}
}

func newPhase05Tenant(t *testing.T, code, tenantType string) *Tenant {
	t.Helper()
	tenant, _, err := CreateTenant(CreateTenantInput{Code: code, Type: tenantType, Name: code})
	require.NoError(t, err)
	addPhase05Rule(t, tenant.Id, &tenant.Id, nil)
	require.NoError(t, DB.Model(&Tenant{}).Where("id = ?", tenant.Id).Update("status", TenantStatusEnabled).Error)
	return tenant
}

// addPhase05Rule inserts an active settlement scope/rule/beneficiary covering
// providerTenantID (nil means the tenant itself for non-platform tenants).
func addPhase05Rule(t *testing.T, tenantID int64, providerTenantID *int64, modelName *string) int64 {
	t.Helper()
	beneficiary := TenantSettlementBeneficiary{
		Type: "partner", Code: fmt.Sprintf("ben-%d-%d", tenantID, time.Now().UnixNano()), Status: "active",
	}
	require.NoError(t, DB.Create(&beneficiary).Error)
	suffix := "all"
	if modelName != nil {
		suffix = *modelName
	}
	scopeKey := fmt.Sprintf("test:%d:%s:%d", tenantID, suffix, time.Now().UnixNano())
	scope := TenantSettlementScope{
		TenantId: tenantID, ProviderTenantId: providerTenantID, ModelName: modelName,
		RuleType: "specific", Specificity: 1, Status: "active", ScopeKey: scopeKey,
	}
	require.NoError(t, DB.Create(&scope).Error)
	rule := TenantSettlementRule{ScopeId: scope.Id, ValidFrom: 0, Version: 1, Status: "active"}
	require.NoError(t, DB.Create(&rule).Error)
	item := TenantSettlementRuleItem{RuleId: rule.Id, BeneficiaryId: beneficiary.Id, RatioBps: 10000}
	require.NoError(t, DB.Create(&item).Error)
	return rule.Id
}

func addPhase05PublicModel(t *testing.T, name string, status int) {
	t.Helper()
	require.NoError(t, DB.Create(&Model{ModelName: name, Status: status}).Error)
}

func addPhase05Channel(t *testing.T, providerTenantID int64, name, modelName string, status int) *Channel {
	t.Helper()
	ch := &Channel{
		Name: name, Type: constant.ChannelTypeOpenAI, Status: status,
		Models: modelName, Group: "default", ProviderTenantId: providerTenantID,
	}
	require.NoError(t, ch.Insert())
	return ch
}

func TestModelAccessMatrix(t *testing.T) {
	f := setupPhase05ModelTest(t)
	addPhase05PublicModel(t, "gpt-test", 1)
	addPhase05Channel(t, f.center.Id, "center-ch", "gpt-test", common.ChannelStatusEnabled)

	// Compute center defaults to listed without an explicit row when a channel exists.
	decision, err := ResolveModelAccess(f.center.Id, "gpt-test")
	require.NoError(t, err)
	assert.True(t, decision.Allowed)
	assert.True(t, decision.Displayable)
	assert.Equal(t, TenantModelStatusListed, decision.Status)

	// Hidden: callable but not discoverable.
	_, err = UpsertTenantModel(f.center.Id, "gpt-test", TenantModelInput{Status: TenantModelStatusHidden}, false)
	require.NoError(t, err)
	decision, err = ResolveModelAccess(f.center.Id, "gpt-test")
	require.NoError(t, err)
	assert.True(t, decision.Allowed)
	assert.False(t, decision.Displayable)
	assert.Equal(t, TenantModelStatusHidden, decision.Status)

	// Delisted: blocks new calls.
	_, err = UpsertTenantModel(f.center.Id, "gpt-test", TenantModelInput{Status: TenantModelStatusDelisted}, false)
	require.NoError(t, err)
	decision, err = ResolveModelAccess(f.center.Id, "gpt-test")
	require.NoError(t, err)
	assert.False(t, decision.Allowed)
	assert.Equal(t, ModelAccessReasonModelNotAvailable, decision.Reason)

	// Re-list for the distributor tests.
	_, err = UpsertTenantModel(f.center.Id, "gpt-test", TenantModelInput{Status: TenantModelStatusListed}, false)
	require.NoError(t, err)

	// Distributor sees nothing until it has an authorized source and a listed row.
	decision, err = ResolveModelAccess(f.dist.Id, "gpt-test")
	require.NoError(t, err)
	assert.False(t, decision.Allowed)
	assert.Equal(t, ModelAccessReasonNoSource, decision.Reason)

	// Without a named settlement scope an external center source is rejected.
	_, err = UpsertTenantModelSource(f.dist.Id, "gpt-test", f.center.Id, TenantModelSourceInput{Status: TenantModelSourceActive})
	assert.ErrorIs(t, err, ErrTenantModelRuleNotCovered)

	modelName := "gpt-test"
	addPhase05Rule(t, f.dist.Id, &f.center.Id, &modelName)
	_, err = UpsertTenantModelSource(f.dist.Id, "gpt-test", f.center.Id, TenantModelSourceInput{Status: TenantModelSourceActive})
	require.NoError(t, err)
	// Nothing listed yet: still hidden from a distributor until explicitly listed.
	_, err = UpsertTenantModel(f.dist.Id, "gpt-test", TenantModelInput{Status: TenantModelStatusListed}, false)
	require.NoError(t, err)
	decision, err = ResolveModelAccess(f.dist.Id, "gpt-test")
	require.NoError(t, err)
	assert.True(t, decision.Allowed)
	assert.True(t, decision.Displayable)
	assert.Equal(t, []int64{f.center.Id}, decision.ProviderTenantIds)

	// Removing the authorized source delists the model.
	require.NoError(t, DeleteTenantModelSource(f.dist.Id, "gpt-test", f.center.Id))
	decision, err = ResolveModelAccess(f.dist.Id, "gpt-test")
	require.NoError(t, err)
	assert.False(t, decision.Allowed)
	assert.Equal(t, ModelAccessReasonNoSource, decision.Reason)

	// Public model disabled denies even a listed center row.
	require.NoError(t, DB.Model(&Model{}).Where("model_name = ?", "gpt-test").Update("status", 0).Error)
	decision, err = ResolveModelAccess(f.center.Id, "gpt-test")
	require.NoError(t, err)
	assert.False(t, decision.Allowed)
	assert.Equal(t, ModelAccessReasonPublicDisabled, decision.Reason)
}

func TestUpsertTenantModelRuleAndLockGates(t *testing.T) {
	f := setupPhase05ModelTest(t)
	addPhase05PublicModel(t, "gpt-rule", 1)
	// No settlement rule on this fresh distributor scope beyond its default
	// provider=itself scope; adding a listed model for an external center is
	// blocked for an exporter with no rule.
	lonely, _, err := CreateTenant(CreateTenantInput{Code: "norule", Type: TenantTypeDistributor, Name: "norule"})
	require.NoError(t, err)
	_, err = UpsertTenantModel(lonely.Id, "gpt-rule", TenantModelInput{Status: TenantModelStatusListed}, false)
	assert.ErrorIs(t, err, ErrTenantModelRuleNotCovered)

	// Rule-gated distributor with a center source can list, then root lock
	// blocks tenant changes and version conflicts are rejected.
	modelName := "gpt-rule"
	addPhase05Rule(t, f.dist.Id, &f.center.Id, &modelName)
	_, err = UpsertTenantModelSource(f.dist.Id, "gpt-rule", f.center.Id, TenantModelSourceInput{Status: TenantModelSourceActive})
	require.NoError(t, err)
	row, err := UpsertTenantModel(f.dist.Id, "gpt-rule", TenantModelInput{Status: TenantModelStatusHidden}, false)
	require.NoError(t, err)
	assert.EqualValues(t, 1, row.Version)

	row, err = UpsertTenantModel(f.dist.Id, "gpt-rule", TenantModelInput{Status: TenantModelStatusHidden, Version: int64PtrPhase05(1)}, false)
	require.NoError(t, err)
	assert.EqualValues(t, 2, row.Version)

	_, err = UpsertTenantModel(f.dist.Id, "gpt-rule", TenantModelInput{Status: TenantModelStatusListed, Version: int64PtrPhase05(1)}, false)
	assert.ErrorIs(t, err, ErrTenantModelVersionConflict)

	locked := true
	row, err = UpsertTenantModel(f.dist.Id, "gpt-rule", TenantModelInput{Status: TenantModelStatusHidden, RootLocked: &locked}, true)
	require.NoError(t, err)
	assert.True(t, row.RootLocked)
	_, err = UpsertTenantModel(f.dist.Id, "gpt-rule", TenantModelInput{Status: TenantModelStatusDelisted}, false)
	assert.ErrorIs(t, err, ErrTenantModelRootLocked)
}

func int64PtrPhase05(v int64) *int64 { return &v }

func TestRequestedProviderAccessPlatformOnly(t *testing.T) {
	f := setupPhase05ModelTest(t)
	addPhase05PublicModel(t, "gpt-center", 1)
	addPhase05Channel(t, f.center.Id, "center-ch", "gpt-center", common.ChannelStatusEnabled)

	modelName := "gpt-center"
	// Authorized platform source without auto-dispatch is still manually selectable.
	addPhase05Rule(t, f.platformID, &f.center.Id, &modelName)
	_, err := UpsertTenantModelSource(f.platformID, "gpt-center", f.center.Id, TenantModelSourceInput{Status: TenantModelSourceActive, PlatformAutoDispatch: false})
	require.NoError(t, err)

	ok, _, err := CheckRequestedProviderAccess(f.platformID, "gpt-center", f.center.Id)
	require.NoError(t, err)
	assert.True(t, ok)

	// An unauthorized center is rejected.
	ok, _, err = CheckRequestedProviderAccess(f.platformID, "gpt-center", f.center2.Id)
	require.NoError(t, err)
	assert.False(t, ok)

	// Non-platform tenants may not specify a provider.
	ok, _, err = CheckRequestedProviderAccess(f.dist.Id, "gpt-center", f.center.Id)
	require.NoError(t, err)
	assert.False(t, ok)
	ok, _, err = CheckRequestedProviderAccess(f.center.Id, "gpt-center", f.center.Id)
	require.NoError(t, err)
	assert.False(t, ok)
}

func TestProviderFilterDatabasePathFailsClosed(t *testing.T) {
	f := setupPhase05ModelTest(t)
	addPhase05PublicModel(t, "gpt-provider", 1)
	allowedCh := addPhase05Channel(t, f.center.Id, "allowed", "gpt-provider", common.ChannelStatusEnabled)
	deniedCh := addPhase05Channel(t, f.center2.Id, "denied", "gpt-provider", common.ChannelStatusEnabled)

	oldCache := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = false
	t.Cleanup(func() { common.MemoryCacheEnabled = oldCache })

	filters := []dto.ChannelFilter{{Kind: dto.FilterProvider, AllowedProviderTenantIds: []int64{f.center.Id}}}
	for i := 0; i < 5; i++ {
		ch, err := GetRandomSatisfiedChannel("default", "gpt-provider", 0, filters)
		require.NoError(t, err)
		require.NotNil(t, ch)
		assert.Equal(t, allowedCh.Id, ch.Id)
		assert.NotEqual(t, deniedCh.Id, ch.Id)
	}

	// An empty allowlist rejects every channel.
	emptyFilters := []dto.ChannelFilter{{Kind: dto.FilterProvider, AllowedProviderTenantIds: []int64{}}}
	ch, err := GetRandomSatisfiedChannel("default", "gpt-provider", 0, emptyFilters)
	require.NoError(t, err)
	assert.Nil(t, ch)
}

func TestConcurrentChannelInsertSingleEnabled(t *testing.T) {
	f := setupPhase05ModelTest(t)
	oldCache := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = false
	t.Cleanup(func() { common.MemoryCacheEnabled = oldCache })

	var wg sync.WaitGroup
	results := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			ch := &Channel{
				Name: fmt.Sprintf("center-race-%d", idx), Type: constant.ChannelTypeOpenAI,
				Status: common.ChannelStatusEnabled, Models: "gpt-race", Group: "default",
				ProviderTenantId: f.center.Id,
			}
			results[idx] = ch.Insert()
		}(i)
	}
	wg.Wait()
	successes := 0
	for _, err := range results {
		if err == nil {
			successes++
		} else {
			assert.ErrorIs(t, err, ErrChannelSingleEnabled)
		}
	}
	assert.Equal(t, 1, successes)
	var count int64
	require.NoError(t, DB.Model(&Channel{}).Where("provider_tenant_id = ? AND status = ?", f.center.Id, common.ChannelStatusEnabled).Count(&count).Error)
	assert.EqualValues(t, 1, count)
}

func TestProviderFilterMemoryPathMatchesDatabase(t *testing.T) {
	f := setupPhase05ModelTest(t)
	addPhase05PublicModel(t, "gpt-mem", 1)
	allowedCh := addPhase05Channel(t, f.center.Id, "allowed", "gpt-mem", common.ChannelStatusEnabled)
	deniedCh := addPhase05Channel(t, f.center2.Id, "denied", "gpt-mem", common.ChannelStatusEnabled)

	oldCache := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = true
	InitChannelCache()
	t.Cleanup(func() {
		common.MemoryCacheEnabled = oldCache
		InitChannelCache()
	})

	filters := []dto.ChannelFilter{{Kind: dto.FilterProvider, AllowedProviderTenantIds: []int64{f.center.Id}}}
	for i := 0; i < 5; i++ {
		ch, err := GetRandomSatisfiedChannel("default", "gpt-mem", 0, filters)
		require.NoError(t, err)
		require.NotNil(t, ch)
		assert.Equal(t, allowedCh.Id, ch.Id)
		assert.NotEqual(t, deniedCh.Id, ch.Id)
	}

	emptyFilters := []dto.ChannelFilter{{Kind: dto.FilterProvider, AllowedProviderTenantIds: []int64{}}}
	ch, err := GetRandomSatisfiedChannel("default", "gpt-mem", 0, emptyFilters)
	require.NoError(t, err)
	assert.Nil(t, ch)

	// A candidate missing from the in-memory channel map fails closed when a
	// provider constraint is enforced.
	channelSyncLock.Lock()
	if cached := channelsIDM[allowedCh.Id]; cached != nil {
		delete(channelsIDM, allowedCh.Id)
	}
	channelSyncLock.Unlock()
	ch, err = GetRandomSatisfiedChannel("default", "gpt-mem", 0, filters)
	require.NoError(t, err)
	assert.Nil(t, ch)
}
