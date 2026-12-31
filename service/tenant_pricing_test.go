package service

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupTenantPricingTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	prevDB := model.DB
	prevRedis := common.RedisEnabled
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared&_busy_timeout=5000", t.Name())), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	model.DB = db
	common.RedisEnabled = false
	require.NoError(t, db.AutoMigrate(
		&model.Option{}, &model.Model{}, &model.Tenant{}, &model.TenantModel{},
		&model.TenantModelSource{}, &model.TenantModelPricing{}, &model.ModelTokenPricePolicy{},
		&model.SystemTask{}, &model.TenantSettlementScope{}, &model.TenantSettlementRule{},
		&model.TenantSettlementBeneficiary{}, &model.TenantSettlementRuleItem{},
	))
	InvalidateTenantPricingCache()
	t.Cleanup(func() {
		model.DB = prevDB
		common.RedisEnabled = prevRedis
		InvalidateTenantPricingCache()
		_ = sqlDB.Close()
	})
	return db
}

func insertPricingOption(t *testing.T, db *gorm.DB, key string, values map[string]any) {
	t.Helper()
	raw, err := json.Marshal(values)
	require.NoError(t, err)
	require.NoError(t, db.Save(&model.Option{Key: key, Value: string(raw)}).Error)
}

func TestUnifiedResolverOutput(t *testing.T) {
	db := setupTenantPricingTestDB(t)
	insertPricingOption(t, db, "ModelRatio", map[string]any{"m-cny": 0.5})
	insertPricingOption(t, db, "CompletionRatio", map[string]any{"m-cny": 2.5})
	insertPricingOption(t, db, "ModelPrice", map[string]any{})

	platform := &model.Tenant{Code: "platform", Type: model.TenantTypePlatform, Name: "Platform", Status: model.TenantStatusEnabled}
	require.NoError(t, db.Create(platform).Error)
	center := &model.Tenant{Code: "center-resolve", Type: model.TenantTypeComputeCenter, Name: "Center", Status: model.TenantStatusEnabled}
	require.NoError(t, db.Create(center).Error)

	_, err := model.ReplaceModelTokenPricePolicies("m-cny", []model.ModelTokenPricePolicyInput{
		{PriceItem: model.PriceItemPrompt, MinPrice: "0", MaxPrice: "10", Status: model.ModelTokenPricePolicyActive},
		{PriceItem: model.PriceItemCompletion, MinPrice: "0", MaxPrice: "100", Status: model.ModelTokenPricePolicyActive},
	})
	require.NoError(t, err)
	expectedPolicyVersion, err := model.ModelTokenPricePolicyVersion("m-cny")
	require.NoError(t, err)

	evaluatedAt := time.Unix(1700000000, 0)
	resolved, err := ResolveTenantPrice(context.Background(), TenantPriceRequest{
		TenantID: platform.Id, ModelName: "m-cny", UserGroup: "default", UsingGroup: "default",
		EvaluatedAt: evaluatedAt,
	})
	require.NoError(t, err)
	assert.Equal(t, platform.Id, resolved.TenantID)
	assert.Equal(t, "m-cny", resolved.BillingModelName)
	assert.InDelta(t, 0.5, resolved.ModelRatio, 1e-9)
	assert.InDelta(t, 2.5, resolved.CompletionRatio, 1e-9)
	assert.Greater(t, resolved.CacheRatio, 0.0, "unconfigured optional ratios must not fall to 0")
	assert.Greater(t, resolved.CreateCacheRatio, 0.0)
	assert.Greater(t, resolved.ImageRatio, 0.0)
	assert.Greater(t, resolved.AudioRatio, 0.0)
	assert.Greater(t, resolved.AudioCompletionRatio, 0.0)
	assert.Equal(t, int64(500000), resolved.QuotaPerUnit)
	assert.Equal(t, evaluatedAt.Unix(), resolved.PricingEvaluatedAt)
	assert.Equal(t, commonQuotaPerUnitForTest, resolved.QuotaPerUnit)
	assert.Equal(t, expectedPolicyVersion, resolved.TokenPricePolicyVersion)
	assert.True(t, resolved.HasPolicies)
	assert.NotEmpty(t, resolved.PricingVersion)
	assert.False(t, resolved.UsePrice)

	// Tenant override: fixed per-call CNY price replaces inherited ratio.
	_, err = model.UpsertTenantModelPricing(center.Id, "m-cny", `{"ModelPrice":2.5,"CompletionRatio":3}`, "", "")
	require.NoError(t, err)
	centerResolved, err := ResolveTenantPrice(context.Background(), TenantPriceRequest{
		TenantID: center.Id, ModelName: "m-cny", UserGroup: "default", UsingGroup: "default",
		EvaluatedAt: evaluatedAt,
	})
	require.NoError(t, err)
	assert.True(t, centerResolved.UsePrice)
	assert.InDelta(t, 2.5, centerResolved.ModelPrice, 1e-9)
	assert.Equal(t, 0.0, centerResolved.ModelRatio)
	assert.InDelta(t, 3.0, centerResolved.CompletionRatio, 1e-9)
	assert.NotEqual(t, resolved.PricingVersion, centerResolved.PricingVersion)
	assert.Equal(t, expectedPolicyVersion, centerResolved.TokenPricePolicyVersion)
}

func TestResolvedTokenPriceBoundsRequireActivePolicies(t *testing.T) {
	db := setupTenantPricingTestDB(t)
	insertPricingOption(t, db, "ModelRatio", map[string]any{"m-unbounded": 0.5})
	insertPricingOption(t, db, "ModelPrice", map[string]any{"m-fixed": 2.5})
	platform := &model.Tenant{Code: "platform", Type: model.TenantTypePlatform, Name: "Platform", Status: model.TenantStatusEnabled}
	require.NoError(t, db.Create(platform).Error)

	resolved, err := ResolveTenantPrice(context.Background(), TenantPriceRequest{
		TenantID: platform.Id, ModelName: "m-unbounded", UserGroup: "default", UsingGroup: "default",
	})
	require.NoError(t, err)
	_, err = ValidateResolvedPriceBounds(resolved)
	assert.ErrorIs(t, err, model.ErrModelPricePolicyOutOfBounds, "token pricing without active bounds must be rejected")
	assert.ErrorIs(t, ValidateTaskPricingBounds("m-unbounded", resolved, `p * 2`, nil), model.ErrModelPricePolicyOutOfBounds)

	_, err = model.ReplaceModelTokenPricePolicies("m-unbounded", []model.ModelTokenPricePolicyInput{
		{PriceItem: model.PriceItemPrompt, MinPrice: "0", MaxPrice: "100", Status: model.ModelTokenPricePolicyActive},
		{PriceItem: model.PriceItemCompletion, MinPrice: "0", MaxPrice: "100", Status: model.ModelTokenPricePolicyActive},
	})
	require.NoError(t, err)
	_, err = ValidateResolvedPriceBounds(resolved)
	require.NoError(t, err)
	require.NoError(t, ValidateTaskPricingBounds("m-unbounded", resolved, `p * 2`, nil))

	fixed, err := ResolveTenantPrice(context.Background(), TenantPriceRequest{
		TenantID: platform.Id, ModelName: "m-fixed", UserGroup: "default", UsingGroup: "default",
	})
	require.NoError(t, err)
	assert.True(t, fixed.UsePrice)
	_, err = ValidateResolvedPriceBounds(fixed)
	require.NoError(t, err, "per-call pricing has no Token unit price")
}

const commonQuotaPerUnitForTest = int64(500000)

func TestDistributorUnifiedPrice(t *testing.T) {
	db := setupTenantPricingTestDB(t)
	insertPricingOption(t, db, "ModelRatio", map[string]any{})
	insertPricingOption(t, db, "ModelPrice", map[string]any{})

	saved := map[string]string{}
	require.NoError(t, config.GlobalConfig.SaveToDB(func(key, value string) error {
		saved[key] = value
		return nil
	}))
	t.Cleanup(func() { _ = config.GlobalConfig.LoadFromDB(saved) })
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.plugin_billing_expr": `{"price-p1::shared-m":"u(\"seconds\") * 1","price-p2::shared-m":"u(\"seconds\") * 2"}`,
	}))

	for _, plugin := range []struct{ key, expr string }{
		{"price-p1", `u("seconds") * 1`},
		{"price-p2", `u("seconds") * 2`},
	} {
		source := fmt.Sprintf(`export const meta = {apiVersion: 1, key: %q, name: "P", version: "1.0.0", author: {name: "Test"}, models: ["shared-m"], fetchMode: "per_task", usageSchema: {seconds: {type: "number", unit: "second"}}};
export function buildSubmitRequest() { return {}; }
export function parseSubmitResponse() { return {}; }
export function buildQueryRequest() { return {}; }
export function parseTaskResult() { return {}; }`, plugin.key)
		_, err := jsplugin.DefaultRegistry.Register(source, jsplugin.Options{})
		require.NoError(t, err)
		t.Cleanup(func() { _ = jsplugin.DefaultRegistry.Unregister(plugin.key) })
	}

	platform := &model.Tenant{Code: "platform", Type: model.TenantTypePlatform, Name: "Platform", Status: model.TenantStatusEnabled}
	require.NoError(t, db.Create(platform).Error)
	center1 := &model.Tenant{Code: "c1", Type: model.TenantTypeComputeCenter, Name: "C1", Status: model.TenantStatusEnabled}
	require.NoError(t, db.Create(center1).Error)
	center2 := &model.Tenant{Code: "c2", Type: model.TenantTypeComputeCenter, Name: "C2", Status: model.TenantStatusEnabled}
	require.NoError(t, db.Create(center2).Error)
	dist := &model.Tenant{Code: "dist-price", Type: model.TenantTypeDistributor, Name: "Dist", Status: model.TenantStatusEnabled}
	require.NoError(t, db.Create(dist).Error)

	require.NoError(t, db.Create(&model.Model{ModelName: "shared-m", Status: 1}).Error)

	// Two authorized provider centers and settlement coverage for the distributor.
	for _, provider := range []*model.Tenant{center1, center2} {
		require.NoError(t, db.Create(&model.TenantModelSource{
			TenantId: dist.Id, ModelName: "shared-m", ProviderTenantId: provider.Id, Status: "active",
		}).Error)
		scope := model.TenantSettlementScope{
			TenantId: dist.Id, ModelName: strPtr("shared-m"), ProviderTenantId: &provider.Id,
			RuleType: "specific", Specificity: 1, Status: "active",
			ScopeKey: fmt.Sprintf("dist-price:%d", provider.Id),
		}
		require.NoError(t, db.Create(&scope).Error)
		rule := model.TenantSettlementRule{ScopeId: scope.Id, ValidFrom: 0, Version: 1, Status: "active"}
		require.NoError(t, db.Create(&rule).Error)
		beneficiary := model.TenantSettlementBeneficiary{Type: "platform", Code: fmt.Sprintf("ben-%d", provider.Id), Status: "active"}
		require.NoError(t, db.Create(&beneficiary).Error)
		require.NoError(t, db.Create(&model.TenantSettlementRuleItem{RuleId: rule.Id, BeneficiaryId: beneficiary.Id, RatioBps: 10000}).Error)
	}

	listed := model.TenantModelStatusListed
	_, err := model.UpsertTenantModel(dist.Id, "shared-m", model.TenantModelInput{Status: listed}, false)
	require.ErrorIs(t, err, model.ErrTenantUnifiedSalePriceRequired)

	// Configuring a tenant unified price allows listing the shared model.
	_, err = model.UpsertTenantModelPricing(dist.Id, "shared-m", `{"ModelPrice":1.5}`, "", "")
	require.NoError(t, err)
	row, err := model.UpsertTenantModel(dist.Id, "shared-m", model.TenantModelInput{Status: listed}, false)
	require.NoError(t, err)
	require.NotNil(t, row)
	assert.Equal(t, listed, row.Status)
}

func strPtr(value string) *string { return &value }

func TestTenantPricingRevisionFallback(t *testing.T) {
	db := setupTenantPricingTestDB(t)
	insertPricingOption(t, db, "ModelRatio", map[string]any{"m-rev": 0.5})
	insertPricingOption(t, db, "ModelPrice", map[string]any{})
	platform := &model.Tenant{Code: "platform", Type: model.TenantTypePlatform, Name: "Platform", Status: model.TenantStatusEnabled}
	require.NoError(t, db.Create(platform).Error)

	ctx := context.Background()
	req := TenantPriceRequest{TenantID: platform.Id, ModelName: "m-rev"}
	first, err := ResolveTenantPrice(ctx, req)
	require.NoError(t, err)
	assert.InDelta(t, 0.5, first.ModelRatio, 1e-9)

	// A lagging node's cached resolution is bound to the sync revision. A price
	// write commits with a revision bump, so the next resolution bypasses the
	// stale cache and reads the new database value.
	insertPricingOption(t, db, "ModelRatio", map[string]any{"m-rev": 0.75})
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		return model.SyncTenantPricing(tx)
	}))
	rev, err := model.SyncTopicTenantPricingRevision()
	require.NoError(t, err)
	assert.Greater(t, rev, int64(0))

	second, err := ResolveTenantPrice(ctx, req)
	require.NoError(t, err)
	assert.InDelta(t, 0.75, second.ModelRatio, 1e-9)
	assert.NotEqual(t, first.PricingVersion, second.PricingVersion)
}
