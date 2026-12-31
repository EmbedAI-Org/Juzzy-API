package controller

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupUsedataClientSourceTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	prevDB := model.DB
	prevLogDB := model.LOG_DB
	prevMainType := common.MainDatabaseType()
	prevLogType := common.LogDatabaseType()

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)

	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	common.SetLogDatabaseType(common.DatabaseTypeSQLite)
	model.DB = db
	model.LOG_DB = db

	require.NoError(t, db.AutoMigrate(&model.QuotaData{}, &model.Log{}))

	t.Cleanup(func() {
		model.DB = prevDB
		model.LOG_DB = prevLogDB
		common.SetMainDatabaseType(prevMainType)
		common.SetLogDatabaseType(prevLogType)
		_ = sqlDB.Close()
	})
	return db
}

func TestDashboardQuotaDatesClientSourceFilter(t *testing.T) {
	db := setupUsedataClientSourceTestDB(t)
	gin.SetMode(gin.TestMode)

	const (
		hour1 int64 = 1767139200 // 2025-12-31 00:00:00 UTC
		hour2 int64 = hour1 + 3600
	)

	// Seed quota_data (used when client_source is empty).
	require.NoError(t, db.Create(&model.QuotaData{
		CustomerTenantId: 1,
		ProviderTenantId: 1,
		UserID:           10,
		Username:         "alice",
		ModelName:        "gpt-4o",
		CreatedAt:        hour1,
		Count:            5,
		Quota:            5000,
		TokenUsed:        500,
	}).Error)

	// Seed logs: two playground logs in hour1 for tenant 1 / user 10, one in hour2,
	// one non-playground log, one non-consume log, and one playground log in tenant 2.
	logs := []model.Log{
		{
			CustomerTenantId: 1, ProviderTenantId: 1, UserId: 10, Username: "alice",
			ModelName: "gpt-4o", CreatedAt: hour1 + 120, Type: model.LogTypeConsume,
			Quota: 1000, PromptTokens: 30, CompletionTokens: 70, ClientSource: "playground",
		},
		{
			CustomerTenantId: 1, ProviderTenantId: 1, UserId: 10, Username: "alice",
			ModelName: "gpt-4o", CreatedAt: hour1 + 3500, Type: model.LogTypeConsume,
			Quota: 2000, PromptTokens: 40, CompletionTokens: 60, ClientSource: "playground",
		},
		{
			CustomerTenantId: 1, ProviderTenantId: 1, UserId: 10, Username: "alice",
			ModelName: "gpt-4o", CreatedAt: hour2 + 60, Type: model.LogTypeConsume,
			Quota: 500, PromptTokens: 10, CompletionTokens: 15, ClientSource: "playground",
		},
		{
			CustomerTenantId: 1, ProviderTenantId: 1, UserId: 10, Username: "alice",
			ModelName: "gpt-4o", CreatedAt: hour1 + 200, Type: model.LogTypeConsume,
			Quota: 9999, PromptTokens: 100, CompletionTokens: 100, ClientSource: "api",
		},
		{
			CustomerTenantId: 1, ProviderTenantId: 1, UserId: 10, Username: "alice",
			ModelName: "gpt-4o", CreatedAt: hour1 + 300, Type: model.LogTypeError,
			Quota: 8888, PromptTokens: 10, CompletionTokens: 10, ClientSource: "playground",
		},
		{
			CustomerTenantId: 2, ProviderTenantId: 2, UserId: 20, Username: "bob",
			ModelName: "gpt-4o", CreatedAt: hour1 + 400, Type: model.LogTypeConsume,
			Quota: 7777, PromptTokens: 50, CompletionTokens: 50, ClientSource: "playground",
		},
	}
	for i := range logs {
		require.NoError(t, db.Create(&logs[i]).Error)
	}

	// 1. Empty client_source uses quota_data path.
	{
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/data/?start_timestamp=%d&end_timestamp=%d", hour1, hour2+3600), nil)
		middleware.SetTenantContext(c, middleware.TenantContext{TenantID: 1, TenantType: model.TenantTypePlatform})
		GetAllQuotaDates(c)
		require.Equal(t, http.StatusOK, w.Code)
		var resp struct {
			Success bool              `json:"success"`
			Data    []model.QuotaData `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		require.True(t, resp.Success)
		require.Len(t, resp.Data, 1)
		assert.Equal(t, 5, resp.Data[0].Count)
		assert.EqualValues(t, 5000, resp.Data[0].Quota)
	}

	// 2. GET /api/data/?client_source=playground aggregates logs by UTC hour bucket and isolates tenant 1.
	{
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/data/?start_timestamp=%d&end_timestamp=%d&client_source=playground", hour1, hour2+3600), nil)
		middleware.SetTenantContext(c, middleware.TenantContext{TenantID: 1, TenantType: model.TenantTypePlatform})
		GetAllQuotaDates(c)
		require.Equal(t, http.StatusOK, w.Code)
		var resp struct {
			Success bool              `json:"success"`
			Data    []model.QuotaData `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		require.True(t, resp.Success)
		require.Len(t, resp.Data, 2)
		assert.EqualValues(t, hour1, resp.Data[0].CreatedAt)
		assert.Equal(t, 2, resp.Data[0].Count)
		assert.EqualValues(t, 3000, resp.Data[0].Quota)
		assert.Equal(t, 200, resp.Data[0].TokenUsed)
		assert.EqualValues(t, 1, resp.Data[0].CustomerTenantId)

		assert.EqualValues(t, hour2, resp.Data[1].CreatedAt)
		assert.Equal(t, 1, resp.Data[1].Count)
		assert.EqualValues(t, 500, resp.Data[1].Quota)
		assert.Equal(t, 25, resp.Data[1].TokenUsed)
	}

	// 3. GET /api/data/self?client_source=playground scopes to user + tenant.
	{
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/data/self?start_timestamp=%d&end_timestamp=%d&client_source=playground", hour1, hour2+3600), nil)
		c.Set("id", 10)
		middleware.SetTenantContext(c, middleware.TenantContext{TenantID: 1, TenantType: model.TenantTypePlatform})
		GetUserQuotaDates(c)
		require.Equal(t, http.StatusOK, w.Code)
		var resp struct {
			Success bool              `json:"success"`
			Data    []model.QuotaData `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		require.True(t, resp.Success)
		require.Len(t, resp.Data, 2)
		assert.Equal(t, 2, resp.Data[0].Count)
		assert.EqualValues(t, 3000, resp.Data[0].Quota)
		assert.Equal(t, 10, resp.Data[0].UserID)
	}
}
