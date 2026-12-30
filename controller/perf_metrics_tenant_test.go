package controller

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupPerfMetricsTenantTest(t *testing.T) *tenantAdminFixture {
	t.Helper()
	t.Setenv("DATABASE_COMPATIBILITY_MODE", "true")
	t.Setenv("SQL_DSN", "")
	oldDB, oldLogDB := model.DB, model.LOG_DB
	oldPath, oldMaster, oldRedis := common.SQLitePath, common.IsMasterNode, common.RedisEnabled
	oldType, oldLogType := common.MainDatabaseType(), common.LogDatabaseType()
	common.SQLitePath, common.IsMasterNode, common.RedisEnabled = filepath.Join(t.TempDir(), "perf.db"), true, false
	t.Cleanup(func() {
		model.DB, model.LOG_DB = oldDB, oldLogDB
		common.SQLitePath, common.IsMasterNode, common.RedisEnabled = oldPath, oldMaster, oldRedis
		common.SetDatabaseTypes(oldType, oldLogType)
	})
	require.NoError(t, model.InitDB())
	sqlDB, err := model.DB.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, model.InitPlatformData())
	platform, err := model.GetTenantById(model.GetPlatformTenantId())
	require.NoError(t, err)
	f := &tenantAdminFixture{db: model.DB, platform: platform}
	for _, name := range []string{"visible-model", "secret-model"} {
		require.NoError(t, f.db.Create(&model.Model{ModelName: name, Status: 1}).Error)
	}
	for _, name := range []string{"visible-model", "secret-model"} {
		ch := &model.Channel{
			Name: name + "-ch", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled,
			Models: name, Group: "default", ProviderTenantId: f.platform.Id,
		}
		require.NoError(t, ch.Insert())
	}
	_, err = model.UpsertTenantModel(f.platform.Id, "secret-model", model.TenantModelInput{Status: model.TenantModelStatusHidden}, true)
	require.NoError(t, err)
	hour := time.Now().Unix()
	hour -= hour % 3600
	for _, name := range []string{"visible-model", "secret-model"} {
		require.NoError(t, model.UpsertPerfMetric(&model.PerfMetric{
			CustomerTenantId: f.platform.Id, ProviderTenantId: f.platform.Id,
			ModelName: name, Group: "default", BucketTs: hour,
			RequestCount: 10, SuccessCount: 9, TotalLatencyMs: 1000,
		}))
	}
	require.NoError(t, model.UpsertPerfMetric(&model.PerfMetric{
		CustomerTenantId: f.platform.Id + 999, ProviderTenantId: f.platform.Id,
		ModelName: "visible-model", Group: "default", BucketTs: hour,
		RequestCount: 1000, SuccessCount: 1000, TotalLatencyMs: 1000,
	}))
	return f
}

func perfMetricsContext(tenantID int64, target string) (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, target, nil)
	middleware.SetTenantContext(c, middleware.TenantContext{TenantID: tenantID})
	common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
	return c, recorder
}

func TestPerfMetricsSummaryRestrictedToTenantCatalog(t *testing.T) {
	f := setupPerfMetricsTenantTest(t)
	c, recorder := perfMetricsContext(f.platform.Id, "/api/perf-metrics/summary?hours=24&recent_model=visible-model&recent_model=secret-model")
	GetPerfMetricsSummary(c)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())

	var body struct {
		Success bool                         `json:"success"`
		Data    perfmetrics.SummaryAllResult `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
	require.True(t, body.Success)
	require.Len(t, body.Data.Models, 1)
	assert.Equal(t, "visible-model", body.Data.Models[0].ModelName)
	assert.Contains(t, body.Data.RecentSuccessSeries, "visible-model")
	assert.NotContains(t, body.Data.RecentSuccessSeries, "secret-model")
}

func TestPerfMetricsDetailRestrictedToTenantCatalog(t *testing.T) {
	f := setupPerfMetricsTenantTest(t)
	c, recorder := perfMetricsContext(f.platform.Id, "/api/perf-metrics?model=visible-model&hours=24")
	GetPerfMetrics(c)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())

	c, recorder = perfMetricsContext(f.platform.Id, "/api/perf-metrics?model=secret-model&hours=24")
	GetPerfMetrics(c)
	assert.Equal(t, http.StatusNotFound, recorder.Code)

	c, recorder = perfMetricsContext(f.platform.Id, "/api/perf-metrics?model=unknown-model&hours=24")
	GetPerfMetrics(c)
	assert.Equal(t, http.StatusNotFound, recorder.Code)
}
