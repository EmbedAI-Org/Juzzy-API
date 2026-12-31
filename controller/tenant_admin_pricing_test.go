package controller

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupTenantPricingControllerTest(t *testing.T) (*tenantAdminFixture, *gin.Engine) {
	t.Helper()
	f := setupTenantAdminTest(t)
	require.NoError(t, f.db.AutoMigrate(
		&model.TenantModel{}, &model.TenantModelSource{}, &model.TenantModelPricing{},
		&model.ModelTokenPricePolicy{}, &model.SystemTask{},
	))
	gin.SetMode(gin.TestMode)
	router := gin.New()
	admin := router.Group("/api/admin/tenants")
	admin.GET("/:id/pricing", AdminGetTenantPricing)
	admin.PUT("/:id/pricing", AdminUpdateTenantPricing)
	return f, router
}

func seedPricingBounds(t *testing.T, modelName string) {
	t.Helper()
	items := []string{
		model.PriceItemPrompt, model.PriceItemCompletion, model.PriceItemCacheRead, model.PriceItemCacheCreate,
		model.PriceItemCacheCreate1h, model.PriceItemCacheCreate12h, model.PriceItemImage,
		model.PriceItemAudioInput, model.PriceItemAudioOutput,
	}
	inputs := make([]model.ModelTokenPricePolicyInput, 0, len(items))
	for _, item := range items {
		inputs = append(inputs, model.ModelTokenPricePolicyInput{
			PriceItem: item,
			MinPrice:  "0",
			MaxPrice:  "100",
			Status:    model.ModelTokenPricePolicyActive,
		})
	}
	_, err := model.ReplaceModelTokenPricePolicies(modelName, inputs)
	require.NoError(t, err)
}

func TestAdminTenantPricingReadAndUpdate(t *testing.T) {
	f, router := setupTenantPricingControllerTest(t)
	tenant := f.newSubdomainTenant(t, "pricing-admin", "pricing-admin")
	const modelName = "admin-priced-model"
	require.NoError(t, f.db.Create(&model.Option{Key: "ModelRatio", Value: fmt.Sprintf(`{"%s":1}`, modelName)}).Error)
	require.NoError(t, f.db.Create(&model.Option{Key: "ModelPrice", Value: `{}`}).Error)
	seedPricingBounds(t, modelName)

	updateBody := fmt.Sprintf(`{"model_name":%q,"price_config":{"ModelRatio":0.5}}`, modelName)
	putResp := httptest.NewRecorder()
	putReq := httptest.NewRequest(http.MethodPut, fmt.Sprintf("/api/admin/tenants/%d/pricing", tenant.Id), bytes.NewBufferString(updateBody))
	putReq.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(putResp, putReq)
	require.Equal(t, http.StatusOK, putResp.Code, putResp.Body.String())
	assert.Contains(t, putResp.Body.String(), `"version":1`)

	row, err := model.GetTenantModelPricing(tenant.Id, modelName)
	require.NoError(t, err)
	assert.Equal(t, int64(1), row.Version)
	assert.JSONEq(t, `{"ModelRatio":0.5}`, row.PriceConfig)

	outOfBoundsBody := fmt.Sprintf(`{"model_name":%q,"price_config":{"ModelRatio":100}}`, modelName)
	badResp := httptest.NewRecorder()
	badReq := httptest.NewRequest(http.MethodPut, fmt.Sprintf("/api/admin/tenants/%d/pricing", tenant.Id), bytes.NewBufferString(outOfBoundsBody))
	badReq.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(badResp, badReq)
	require.Equal(t, http.StatusBadRequest, badResp.Code, badResp.Body.String())

	getResp := httptest.NewRecorder()
	getReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/admin/tenants/%d/pricing", tenant.Id), nil)
	router.ServeHTTP(getResp, getReq)
	require.Equal(t, http.StatusOK, getResp.Code, getResp.Body.String())
	assert.Contains(t, getResp.Body.String(), modelName)
	assert.Contains(t, getResp.Body.String(), `"bounds"`)

	var stored model.TenantModelPricing
	require.NoError(t, f.db.Where("tenant_id = ? AND model_name = ?", tenant.Id, modelName).First(&stored).Error)
	assert.Equal(t, int64(1), stored.Version)
	assert.NotEmpty(t, stored.ConstraintVersion)
}

func TestPricingPageResolvesTenantPricingAndVersion(t *testing.T) {
	f, _ := setupTenantPricingControllerTest(t)
	tenant := f.newSubdomainTenant(t, "pricing-page", "pricing-page")
	require.NoError(t, f.db.Create(&model.Option{Key: "ModelRatio", Value: `{"page-model":1}`}).Error)
	require.NoError(t, f.db.Create(&model.Option{Key: "ModelPrice", Value: `{}`}).Error)
	seedModelTokenPriceBounds(t, "page-model")

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/pricing", nil)
	middleware.SetTenantContext(c, middleware.TenantContext{TenantID: tenant.Id})

	items := applyTenantPricing(c, []model.Pricing{{
		ModelName:        "page-model",
		ModelRatio:       9,
		ProviderVariants: []model.PricingProviderVariant{{ProviderTenantId: 99, ProviderName: "hidden"}},
	}})
	require.Len(t, items, 1)
	assert.InDelta(t, 1.0, items[0].ModelRatio, 1e-9)
	assert.Empty(t, items[0].ProviderVariants)
	assert.NotEmpty(t, items[0].PricingVersion)

	groupRatio := map[string]float64{"default": 1}
	v1 := computePricingVersion(items, groupRatio)
	v2 := computePricingVersion([]model.Pricing{{ModelName: "page-model", ModelRatio: 2}}, groupRatio)
	assert.Len(t, v1, 64)
	assert.NotEqual(t, v1, v2)
}

func TestPricingPageTenantViewsAndVersion(t *testing.T) {
	f, _ := setupTenantPricingControllerTest(t)
	const modelName = "pricing-view-model"
	require.NoError(t, f.db.Create(&model.Option{Key: "ModelRatio", Value: fmt.Sprintf(`{%q:1}`, modelName)}).Error)
	require.NoError(t, f.db.Create(&model.Option{Key: "ModelPrice", Value: `{}`}).Error)
	seedPricingBounds(t, modelName)

	centerOne := &model.Tenant{Code: "view-center-1", Type: model.TenantTypeComputeCenter, Name: "Center One", Status: model.TenantStatusEnabled}
	require.NoError(t, f.db.Create(centerOne).Error)
	centerTwo := &model.Tenant{Code: "view-center-2", Type: model.TenantTypeComputeCenter, Name: "Center Two", Status: model.TenantStatusEnabled}
	require.NoError(t, f.db.Create(centerTwo).Error)
	distributor := f.newSubdomainTenant(t, "view-dist", "view-dist")

	// Platform may route either authorized center for the model.
	require.NoError(t, f.db.Create(&model.TenantModelSource{
		TenantId: f.platform.Id, ModelName: modelName, ProviderTenantId: centerOne.Id, Status: model.TenantModelSourceActive,
	}).Error)
	require.NoError(t, f.db.Create(&model.TenantModelSource{
		TenantId: f.platform.Id, ModelName: modelName, ProviderTenantId: centerTwo.Id, Status: model.TenantModelSourceActive,
	}).Error)
	for _, center := range []*model.Tenant{centerOne, centerTwo} {
		beneficiary := model.TenantSettlementBeneficiary{
			Type: "partner", Code: fmt.Sprintf("view-ben-%d", center.Id), Status: "active",
		}
		require.NoError(t, f.db.Create(&beneficiary).Error)
		centerID := center.Id
		modelRef := modelName
		scope := model.TenantSettlementScope{
			TenantId: f.platform.Id, ProviderTenantId: &centerID, ModelName: &modelRef,
			RuleType: "specific", Specificity: 1, Status: "active",
			ScopeKey: fmt.Sprintf("view-scope-%d", center.Id),
		}
		require.NoError(t, f.db.Create(&scope).Error)
		rule := model.TenantSettlementRule{ScopeId: scope.Id, ValidFrom: 0, Version: 1, Status: "active"}
		require.NoError(t, f.db.Create(&rule).Error)
		require.NoError(t, f.db.Create(&model.TenantSettlementRuleItem{
			RuleId: rule.Id, BeneficiaryId: beneficiary.Id, RatioBps: 10000,
		}).Error)
	}
	_, err := model.UpsertTenantModelPricing(centerOne.Id, modelName, `{"ModelRatio":2}`, "", "")
	require.NoError(t, err)
	_, err = model.UpsertTenantModelPricing(centerTwo.Id, modelName, `{"ModelRatio":3}`, "", "")
	require.NoError(t, err)
	_, err = model.UpsertTenantModelPricing(distributor.Id, modelName, `{"ModelRatio":0.8}`, "", "")
	require.NoError(t, err)

	apply := func(tenantID int64) []model.Pricing {
		service.InvalidateTenantPricingCache()
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/pricing", nil)
		middleware.SetTenantContext(c, middleware.TenantContext{TenantID: tenantID})
		return applyTenantPricing(c, []model.Pricing{{
			ModelName:             modelName,
			ModelRatio:            99,
			ProviderVariants:      []model.PricingProviderVariant{{ProviderTenantId: 7, ProviderName: "hidden"}},
			BillingPluginVariants: []model.PricingPluginVariant{{PluginKey: "p", BillingExpr: "u(\"seconds\")"}},
			BillingUsageSchema:    nil,
		}})
	}

	platformItems := apply(f.platform.Id)
	require.Len(t, platformItems, 1)
	assert.InDelta(t, 1.0, platformItems[0].ModelRatio, 1e-9)
	assert.NotEmpty(t, platformItems[0].PricingVersion)
	require.Len(t, platformItems[0].ProviderVariants, 2)
	variants := map[string]float64{}
	for _, variant := range platformItems[0].ProviderVariants {
		variants[variant.ProviderName] = variant.ModelRatio
	}
	assert.InDelta(t, 2.0, variants["Center One"], 1e-9)
	assert.InDelta(t, 3.0, variants["Center Two"], 1e-9)

	distributorItems := apply(distributor.Id)
	require.Len(t, distributorItems, 1)
	assert.InDelta(t, 0.8, distributorItems[0].ModelRatio, 1e-9)
	assert.Empty(t, distributorItems[0].ProviderVariants)
	assert.Empty(t, distributorItems[0].BillingPluginVariants)

	centerItems := apply(centerOne.Id)
	require.Len(t, centerItems, 1)
	assert.InDelta(t, 2.0, centerItems[0].ModelRatio, 1e-9)
	assert.Empty(t, centerItems[0].ProviderVariants)

	// pricing_version must react to both resolved prices and group ratios.
	groupOne := map[string]float64{"default": 1}
	groupTwo := map[string]float64{"default": 2}
	v1 := computePricingVersion(platformItems, groupOne)
	v2 := computePricingVersion(platformItems, groupTwo)
	assert.Len(t, v1, 64)
	assert.NotEqual(t, v1, v2)
}

func TestPublicPricingRequiresActiveBoundsForTokenPrices(t *testing.T) {
	f, _ := setupTenantPricingControllerTest(t)
	const tokenModel = "pricing-unbounded-token"
	const fixedModel = "pricing-fixed-free-bound"
	require.NoError(t, f.db.Create(&model.Option{Key: "ModelRatio", Value: fmt.Sprintf(`{%q:1}`, tokenModel)}).Error)
	require.NoError(t, f.db.Create(&model.Option{Key: "ModelPrice", Value: fmt.Sprintf(`{%q:3}`, fixedModel)}).Error)

	apply := func() []model.Pricing {
		service.InvalidateTenantPricingCache()
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/pricing", nil)
		middleware.SetTenantContext(c, middleware.TenantContext{TenantID: f.platform.Id})
		return applyTenantPricing(c, []model.Pricing{{ModelName: tokenModel}, {ModelName: fixedModel}})
	}

	items := apply()
	require.Len(t, items, 1)
	assert.Equal(t, fixedModel, items[0].ModelName, "per-call pricing stays visible without Token bounds")
	assert.NotEqual(t, tokenModel, items[0].ModelName, "unbounded Token pricing must not be published")

	seedPricingBounds(t, tokenModel)
	items = apply()
	require.Len(t, items, 2)
}
