package controller

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupTenantModelAdminTest(t *testing.T) *tenantAdminFixture {
	t.Helper()
	f := setupTenantAdminTest(t)
	require.NoError(t, f.db.AutoMigrate(
		&model.Model{}, &model.TenantModel{}, &model.TenantModelSource{}, &model.TenantModelPricing{},
		&model.Channel{}, &model.Ability{}, &model.SystemTask{}, &model.Log{},
	))
	return f
}

func newTenantModelAdminContext(tenantID int64, method, target, body string, params gin.Params) (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(method, target, bytes.NewBufferString(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = params
	middleware.SetTenantContext(c, middleware.TenantContext{TenantID: tenantID})
	return c, recorder
}

func addTenantModelAdminRule(t *testing.T, tenantID, providerID int64, modelName string) {
	t.Helper()
	beneficiary := model.TenantSettlementBeneficiary{
		Type: "partner", Code: fmt.Sprintf("ben-%d-%d", tenantID, time.Now().UnixNano()), Status: "active",
	}
	require.NoError(t, model.DB.Create(&beneficiary).Error)
	scope := model.TenantSettlementScope{
		TenantId: tenantID, ProviderTenantId: &providerID, ModelName: &modelName,
		RuleType: "specific", Specificity: 1, Status: "active",
		ScopeKey: fmt.Sprintf("ctrl:%d:%d:%d", tenantID, providerID, time.Now().UnixNano()),
	}
	require.NoError(t, model.DB.Create(&scope).Error)
	rule := model.TenantSettlementRule{ScopeId: scope.Id, ValidFrom: 0, Version: 1, Status: "active"}
	require.NoError(t, model.DB.Create(&rule).Error)
	item := model.TenantSettlementRuleItem{RuleId: rule.Id, BeneficiaryId: beneficiary.Id, RatioBps: 10000}
	require.NoError(t, model.DB.Create(&item).Error)
}

func TestGetUserModelCentersFiltersAuthorizedCenters(t *testing.T) {
	f := setupTenantModelAdminTest(t)
	center1, _, err := model.CreateTenant(model.CreateTenantInput{Code: "center1", Type: model.TenantTypeComputeCenter, Name: "Center 1"})
	require.NoError(t, err)
	center2, _, err := model.CreateTenant(model.CreateTenantInput{Code: "center2", Type: model.TenantTypeComputeCenter, Name: "Center 2"})
	require.NoError(t, err)
	require.NoError(t, f.db.Model(&model.Tenant{}).Where("id IN ?", []int64{center1.Id, center2.Id}).Update("status", model.TenantStatusEnabled).Error)
	dist, _, err := model.CreateTenant(model.CreateTenantInput{Code: "dist1", Type: model.TenantTypeDistributor, Name: "Dist"})
	require.NoError(t, err)

	require.NoError(t, f.db.Create(&model.Model{ModelName: "gpt-centers", Status: 1}).Error)
	for _, center := range []*model.Tenant{center1, center2} {
		ch := &model.Channel{
			Name: center.Code + "-ch", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled,
			Models: "gpt-centers", Group: "default", ProviderTenantId: center.Id,
		}
		require.NoError(t, ch.Insert())
		addTenantModelAdminRule(t, f.platform.Id, center.Id, "gpt-centers")
	}
	_, err = model.UpsertTenantModelSource(f.platform.Id, "gpt-centers", center1.Id, model.TenantModelSourceInput{Status: model.TenantModelSourceActive})
	require.NoError(t, err)
	_, err = model.UpsertTenantModelSource(f.platform.Id, "gpt-centers", center2.Id, model.TenantModelSourceInput{Status: model.TenantModelSourceActive})
	require.NoError(t, err)

	// Platform sees only the authorized active center for the model.
	c, recorder := newTenantModelAdminContext(f.platform.Id, http.MethodGet, "/api/user/model-centers?model=gpt-centers", "", nil)
	GetUserModelCenters(c)
	require.Equal(t, http.StatusOK, recorder.Code)
	var resp struct {
		Success bool `json:"success"`
		Data    struct {
			Items []struct {
				ID   int64  `json:"id"`
				Code string `json:"code"`
			} `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &resp))
	require.True(t, resp.Success)
	require.Len(t, resp.Data.Items, 2)

	// Disabling an authorized center removes it from the selectable list.
	require.NoError(t, f.db.Model(&model.Tenant{}).Where("id = ?", center2.Id).Update("status", model.TenantStatusDisabled).Error)
	c, recorder = newTenantModelAdminContext(f.platform.Id, http.MethodGet, "/api/user/model-centers?model=gpt-centers", "", nil)
	GetUserModelCenters(c)
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &resp))
	require.Len(t, resp.Data.Items, 1)
	assert.Equal(t, "center1", resp.Data.Items[0].Code)

	// Distributor and compute-center paths never receive center options.
	for _, tenantID := range []int64{dist.Id, center1.Id} {
		c, recorder = newTenantModelAdminContext(tenantID, http.MethodGet, "/api/user/model-centers?model=gpt-centers", "", nil)
		GetUserModelCenters(c)
		require.Equal(t, http.StatusOK, recorder.Code)
		resp.Data.Items = nil
		require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &resp))
		assert.Empty(t, resp.Data.Items)
	}
}

func TestAdminTenantModelCatalogUpdateRespectsRootLock(t *testing.T) {
	f := setupTenantModelAdminTest(t)
	dist, _, err := model.CreateTenant(model.CreateTenantInput{Code: "dist1", Type: model.TenantTypeDistributor, Name: "Dist"})
	require.NoError(t, err)
	require.NoError(t, f.db.Create(&model.Model{ModelName: "gpt-lock", Status: 1}).Error)
	center, _, err := model.CreateTenant(model.CreateTenantInput{Code: "center1", Type: model.TenantTypeComputeCenter, Name: "Center"})
	require.NoError(t, err)
	require.NoError(t, f.db.Model(&model.Tenant{}).Where("id = ?", center.Id).Update("status", model.TenantStatusEnabled).Error)
	ch := &model.Channel{Name: "c", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Models: "gpt-lock", Group: "default", ProviderTenantId: center.Id}
	require.NoError(t, ch.Insert())
	addTenantModelAdminRule(t, dist.Id, center.Id, "gpt-lock")
	_, err = model.UpsertTenantModelSource(dist.Id, "gpt-lock", center.Id, model.TenantModelSourceInput{Status: model.TenantModelSourceActive})
	require.NoError(t, err)

	// Root locks the distributor model.
	c, recorder := newTenantModelAdminContext(0, http.MethodPut, "/api/admin/tenants/"+fmt.Sprint(dist.Id)+"/models/gpt-lock",
		`{"status":"listed","root_locked":true}`, gin.Params{{Key: "id", Value: fmt.Sprint(dist.Id)}, {Key: "modelName", Value: "gpt-lock"}})
	AdminUpdateTenantModel(c)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())

	// Owner update must be rejected while root-locked.
	c, recorder = newTenantModelAdminContext(dist.Id, http.MethodPut, "/api/tenant/models/gpt-lock",
		`{"status":"delisted"}`, gin.Params{{Key: "modelName", Value: "gpt-lock"}})
	UpdateTenantModel(c)
	assert.Equal(t, http.StatusForbidden, recorder.Code)

	// Owner cannot clear root_locked through the owner route.
	c, recorder = newTenantModelAdminContext(dist.Id, http.MethodPut, "/api/tenant/models/gpt-lock",
		`{"status":"listed","root_locked":false}`, gin.Params{{Key: "modelName", Value: "gpt-lock"}})
	UpdateTenantModel(c)
	assert.Equal(t, http.StatusForbidden, recorder.Code)

	// Admin catalog view exposes the source and root lock.
	c, recorder = newTenantModelAdminContext(0, http.MethodGet, "/api/admin/tenants/"+fmt.Sprint(dist.Id)+"/models",
		"", gin.Params{{Key: "id", Value: fmt.Sprint(dist.Id)}})
	AdminGetTenantModels(c)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Contains(t, recorder.Body.String(), `"root_locked":true`)
	assert.Contains(t, recorder.Body.String(), `"provider_tenant_id"`)
}

func TestCreateTenantChannelSingleEnabledConflict(t *testing.T) {
	f := setupTenantModelAdminTest(t)
	center, _, err := model.CreateTenant(model.CreateTenantInput{Code: "center1", Type: model.TenantTypeComputeCenter, Name: "Center"})
	require.NoError(t, err)
	require.NoError(t, f.db.Model(&model.Tenant{}).Where("id = ?", center.Id).Update("status", model.TenantStatusEnabled).Error)

	makeBody := func(name string, status int) string {
		b, _ := json.Marshal(map[string]any{
			"name": name, "type": constant.ChannelTypeOpenAI, "status": status,
			"key": "sk-" + name, "models": "gpt-ch", "group": "default",
		})
		return string(b)
	}
	c, recorder := newTenantModelAdminContext(center.Id, http.MethodPost, "/api/tenant/channels", makeBody("ch1", common.ChannelStatusEnabled), nil)
	CreateTenantChannel(c)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())

	c, recorder = newTenantModelAdminContext(center.Id, http.MethodPost, "/api/tenant/channels", makeBody("ch2", common.ChannelStatusEnabled), nil)
	CreateTenantChannel(c)
	assert.Equal(t, http.StatusConflict, recorder.Code, recorder.Body.String())

	c, recorder = newTenantModelAdminContext(center.Id, http.MethodPost, "/api/tenant/channels", makeBody("ch2", common.ChannelStatusManuallyDisabled), nil)
	CreateTenantChannel(c)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
}
