package middleware

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type tenantPolicyFixture struct {
	db       *gorm.DB
	platform *model.Tenant
	center   *model.Tenant
	center2  *model.Tenant
	dist     *model.Tenant
}

func setupTenantPolicyTest(t *testing.T) *tenantPolicyFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)
	require.NoError(t, i18n.Init())
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousMain, previousLog := common.MainDatabaseType(), common.LogDatabaseType()
	previousRedis := common.RedisEnabled
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "policy.db")+"?_pragma=busy_timeout(5000)&_txlock=immediate"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(
		&model.Tenant{}, &model.Model{}, &model.TenantModel{}, &model.TenantModelSource{}, &model.TenantModelPricing{},
		&model.TenantSettlementScope{}, &model.TenantSettlementRule{}, &model.TenantSettlementBeneficiary{},
		&model.TenantSettlementRuleItem{}, &model.Channel{}, &model.Ability{}, &model.SystemTask{},
		&model.Log{}, &model.User{}, &model.Option{}, &model.Setup{}, &model.QuotaData{}, &model.PerfMetric{}, &model.Task{},
	))
	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	common.RedisEnabled = false
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousMain, previousLog)
		common.RedisEnabled = previousRedis
		_ = sqlDB.Close()
	})

	f := &tenantPolicyFixture{db: db}
	mkTenant := func(code, tenantType string) *model.Tenant {
		tenant := &model.Tenant{Code: code, Type: tenantType, Name: code, Status: model.TenantStatusEnabled}
		require.NoError(t, db.Create(tenant).Error)
		return tenant
	}
	f.platform = mkTenant("platform", model.TenantTypePlatform)
	f.center = mkTenant("center1", model.TenantTypeComputeCenter)
	f.center2 = mkTenant("center2", model.TenantTypeComputeCenter)
	f.dist = mkTenant("dist1", model.TenantTypeDistributor)
	return f
}

func addTenantPolicyRule(t *testing.T, tenantID int64, providerTenantID int64, modelName string) {
	t.Helper()
	beneficiary := model.TenantSettlementBeneficiary{
		Type: "partner", Code: fmt.Sprintf("ben-%d-%d", tenantID, time.Now().UnixNano()), Status: "active",
	}
	require.NoError(t, model.DB.Create(&beneficiary).Error)
	scope := model.TenantSettlementScope{
		TenantId: tenantID, ProviderTenantId: &providerTenantID, ModelName: &modelName,
		RuleType: "specific", Specificity: 1, Status: "active",
		ScopeKey: fmt.Sprintf("policy:%d:%d:%d", tenantID, providerTenantID, time.Now().UnixNano()),
	}
	require.NoError(t, model.DB.Create(&scope).Error)
	rule := model.TenantSettlementRule{ScopeId: scope.Id, ValidFrom: 0, Version: 1, Status: "active"}
	require.NoError(t, model.DB.Create(&rule).Error)
	item := model.TenantSettlementRuleItem{RuleId: rule.Id, BeneficiaryId: beneficiary.Id, RatioBps: 10000}
	require.NoError(t, model.DB.Create(&item).Error)
}

func newTenantPolicyContext(tenantID int64, header string) (*gin.Context, *httptest.ResponseRecorder) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	if tenantID > 0 {
		SetTenantContext(c, TenantContext{TenantID: tenantID})
	}
	if header != "" {
		c.Request.Header.Set("X-Compute-Center", header)
	}
	return c, recorder
}

func TestApplyTenantModelPolicyProviderRouting(t *testing.T) {
	f := setupTenantPolicyTest(t)
	require.NoError(t, model.DB.Create(&model.Model{ModelName: "gpt-policy", Status: 1}).Error)
	ch := &model.Channel{
		Name: "center-ch", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled,
		Models: "gpt-policy", Group: "default", ProviderTenantId: f.center.Id,
	}
	require.NoError(t, ch.Insert())

	// Authorized platform source without auto-dispatch is selectable manually.
	addTenantPolicyRule(t, f.platform.Id, f.center.Id, "gpt-policy")
	_, err := model.UpsertTenantModelSource(f.platform.Id, "gpt-policy", f.center.Id, model.TenantModelSourceInput{Status: model.TenantModelSourceActive})
	require.NoError(t, err)
	// Compute center needs its own rule to serve.
	addTenantPolicyRule(t, f.center.Id, f.center.Id, "gpt-policy")
	// Distributor sources the model from the center so its own access passes.
	addTenantPolicyRule(t, f.dist.Id, f.center.Id, "gpt-policy")
	_, err = model.UpsertTenantModelSource(f.dist.Id, "gpt-policy", f.center.Id, model.TenantModelSourceInput{Status: model.TenantModelSourceActive})
	require.NoError(t, err)
	_, err = model.UpsertTenantModel(f.dist.Id, "gpt-policy", model.TenantModelInput{Status: model.TenantModelStatusListed}, false)
	require.NoError(t, err)

	// Platform with X-Compute-Center pins the requested center.
	c, _ := newTenantPolicyContext(f.platform.Id, "center1")
	applyTenantModelPolicy(c, "gpt-policy")
	require.False(t, c.IsAborted())
	filters := service.GetChannelConstraints(c).Filters
	require.Len(t, filters, 1)
	assert.Equal(t, []int64{f.center.Id}, filters[0].AllowedProviderTenantIds)
	assert.Equal(t, f.center.Id, c.GetInt64("requested_provider_tenant_id"))

	// Unauthorized center is rejected with 403.
	c, recorder := newTenantPolicyContext(f.platform.Id, "center2")
	applyTenantModelPolicy(c, "gpt-policy")
	require.True(t, c.IsAborted())
	assert.Equal(t, http.StatusForbidden, recorder.Code)

	// Non-platform paths reject the header with 400.
	c, recorder = newTenantPolicyContext(f.dist.Id, "center1")
	applyTenantModelPolicy(c, "gpt-policy")
	require.True(t, c.IsAborted())
	assert.Equal(t, http.StatusBadRequest, recorder.Code)

	// Unknown center code is rejected with 400.
	c, recorder = newTenantPolicyContext(f.platform.Id, "missing-center")
	applyTenantModelPolicy(c, "gpt-policy")
	require.True(t, c.IsAborted())
	assert.Equal(t, http.StatusBadRequest, recorder.Code)

	// Compute center requests are pinned to their own tenant.
	c, _ = newTenantPolicyContext(f.center.Id, "")
	applyTenantModelPolicy(c, "gpt-policy")
	require.False(t, c.IsAborted())
	filters = service.GetChannelConstraints(c).Filters
	require.Len(t, filters, 1)
	assert.Equal(t, []int64{f.center.Id}, filters[0].AllowedProviderTenantIds)

	// A tenant without any authorized provider sees model_not_available (404).
	c, recorder = newTenantPolicyContext(f.center2.Id, "")
	applyTenantModelPolicy(c, "gpt-policy")
	require.True(t, c.IsAborted())
	assert.Equal(t, http.StatusNotFound, recorder.Code)
}

func TestEnforceTenantModelPolicyRefreshesOnRetry(t *testing.T) {
	f := setupTenantPolicyTest(t)
	require.NoError(t, model.DB.Create(&model.Model{ModelName: "gpt-retry", Status: 1}).Error)
	for _, center := range []*model.Tenant{f.center, f.center2} {
		ch := &model.Channel{
			Name: "ch-" + center.Code, Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled,
			Models: "gpt-retry", Group: "default", ProviderTenantId: center.Id,
		}
		require.NoError(t, ch.Insert())
		addTenantPolicyRule(t, f.platform.Id, center.Id, "gpt-retry")
		_, err := model.UpsertTenantModelSource(f.platform.Id, "gpt-retry", center.Id, model.TenantModelSourceInput{Status: model.TenantModelSourceActive, PlatformAutoDispatch: true, AcceptConfirmRef: "test", ConfirmBy: 1})
		require.NoError(t, err)
	}

	c, _ := newTenantPolicyContext(f.platform.Id, "")
	require.Nil(t, EnforceTenantModelPolicy(c, "gpt-retry"))
	filters := service.GetChannelConstraints(c).Filters
	require.Len(t, filters, 1)
	assert.ElementsMatch(t, []int64{f.center.Id, f.center2.Id}, filters[0].AllowedProviderTenantIds)

	// Revoke one provider after the first attempt; the retry must replace the
	// stale filter instead of keeping the revoked provider selected.
	_, err := model.UpsertTenantModelSource(f.platform.Id, "gpt-retry", f.center.Id, model.TenantModelSourceInput{Status: model.TenantModelSourceDisabled})
	require.NoError(t, err)
	require.Nil(t, EnforceTenantModelPolicy(c, "gpt-retry"))
	filters = service.GetChannelConstraints(c).Filters
	require.Len(t, filters, 1)
	assert.Equal(t, []int64{f.center2.Id}, filters[0].AllowedProviderTenantIds)

	// Delisting the model rejects the retry with 404 and skips retry.
	_, err = model.UpsertTenantModel(f.platform.Id, "gpt-retry", model.TenantModelInput{Status: model.TenantModelStatusDelisted}, true)
	require.NoError(t, err)
	policyErr := EnforceTenantModelPolicy(c, "gpt-retry")
	require.NotNil(t, policyErr)
	assert.Equal(t, http.StatusNotFound, policyErr.StatusCode)
	assert.True(t, policyErr.GetErrorCode() == "model_not_available")
}
