package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type tenantOwnerDataFixture struct {
	db       *gorm.DB
	platform *model.Tenant
	tenantA  *model.Tenant
	tenantB  *model.Tenant
	ownerA   *model.User
	memberA  *model.User
	ownerB   *model.User
	root     *model.User
	now      int64
}

func setupTenantOwnerDataTest(t *testing.T) *tenantOwnerDataFixture {
	t.Helper()
	t.Setenv("DATABASE_COMPATIBILITY_MODE", "true")
	t.Setenv("SQL_DSN", "")
	oldDB, oldLogDB := model.DB, model.LOG_DB
	oldPath, oldMaster, oldRedis := common.SQLitePath, common.IsMasterNode, common.RedisEnabled
	oldType, oldLogType := common.MainDatabaseType(), common.LogDatabaseType()
	common.SQLitePath, common.IsMasterNode, common.RedisEnabled = filepath.Join(t.TempDir(), "tenant-owner-data.db"), true, false
	t.Cleanup(func() {
		model.DB, model.LOG_DB = oldDB, oldLogDB
		common.SQLitePath, common.IsMasterNode, common.RedisEnabled = oldPath, oldMaster, oldRedis
		common.SetDatabaseTypes(oldType, oldLogType)
	})
	require.NoError(t, model.InitDB())
	model.LOG_DB = model.DB
	require.NoError(t, model.LOG_DB.AutoMigrate(&model.Log{}))
	sqlDB, err := model.DB.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, model.InitPlatformData())

	originalUsableGroups := setting.UserUsableGroups2JSONString()
	originalRatios := ratio_setting.GroupRatio2JSONString()
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default","vip":"VIP"}`))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":1,"partner":1}`))
	t.Cleanup(func() {
		_ = setting.UpdateUserUsableGroupsByJSONString(originalUsableGroups)
		_ = ratio_setting.UpdateGroupRatioByJSONString(originalRatios)
	})

	platform, err := model.GetTenantById(model.GetPlatformTenantId())
	require.NoError(t, err)
	createTenant := func(code string) *model.Tenant {
		tenant, _, err := model.CreateTenant(model.CreateTenantInput{
			Code: code, Type: model.TenantTypeComputeCenter, Name: code,
		})
		require.NoError(t, err)
		require.NoError(t, model.DB.Model(&model.Tenant{}).Where("id = ?", tenant.Id).Update("status", model.TenantStatusEnabled).Error)
		tenant.Status = model.TenantStatusEnabled
		return tenant
	}
	tenantA := createTenant("alpha")
	tenantB := createTenant("beta")

	createOwner := func(tenant *model.Tenant, username string) *model.User {
		result, err := model.CreateTenantOwnerAccount(tenant.Id, username, "Str0ngPass!2026", 1)
		require.NoError(t, err)
		var user model.User
		require.NoError(t, model.DB.First(&user, result.UserId).Error)
		return &user
	}
	ownerA := createOwner(tenantA, "owner-a")
	ownerB := createOwner(tenantB, "owner-b")
	memberA := &model.User{
		TenantId: tenantA.Id, Username: "member-a", DisplayName: "member-a",
		Email: "member-a@example.test", AffCode: "member-a-aff", Password: "hash",
		Role: common.RoleCommonUser, Status: common.UserStatusEnabled, AuthVersion: 1,
	}
	require.NoError(t, model.DB.Create(memberA).Error)
	require.NoError(t, model.DB.Create(&model.TenantMember{TenantId: tenantA.Id, UserId: memberA.Id, Role: "member"}).Error)
	root := &model.User{
		TenantId: platform.Id, Username: "root-owner-data", DisplayName: "root-owner-data",
		Email: "root-owner-data@example.test", AffCode: "root-owner-data-aff", Password: "hash",
		Role: common.RoleRootUser, Status: common.UserStatusEnabled, AuthVersion: 1,
	}
	require.NoError(t, model.DB.Create(root).Error)

	return &tenantOwnerDataFixture{
		db: model.DB, platform: platform, tenantA: tenantA, tenantB: tenantB,
		ownerA: ownerA, memberA: memberA, ownerB: ownerB, root: root,
		now: time.Now().Unix(),
	}
}

func tenantOwnerContext(tenantID int64, userID, role int, target string) (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, target, nil)
	middleware.SetTenantContext(c, middleware.TenantContext{
		TenantID: tenantID, TenantType: model.TenantTypeComputeCenter,
		Purpose: model.TenantDomainPurposeSite,
	})
	c.Set("id", userID)
	c.Set("role", role)
	common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
	return c, recorder
}

func decodeTenantLogList(t *testing.T, recorder *httptest.ResponseRecorder) (int64, []map[string]any) {
	t.Helper()
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	var body struct {
		Success bool `json:"success"`
		Data    struct {
			Total int64            `json:"total"`
			Items []map[string]any `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &body))
	require.True(t, body.Success, recorder.Body.String())
	return body.Data.Total, body.Data.Items
}

func decodeTenantLogStat(t *testing.T, recorder *httptest.ResponseRecorder) (quota int64, rpm, tpm int) {
	t.Helper()
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	var body struct {
		Success bool `json:"success"`
		Data    struct {
			Quota int64 `json:"quota"`
			Rpm   int   `json:"rpm"`
			Tpm   int   `json:"tpm"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &body))
	require.True(t, body.Success, recorder.Body.String())
	return body.Data.Quota, body.Data.Rpm, body.Data.Tpm
}

func decodeTenantLogExport(t *testing.T, recorder *httptest.ResponseRecorder) ([]map[string]any, int) {
	t.Helper()
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	lines := make([]map[string]any, 0)
	for line := range strings.SplitSeq(strings.TrimSpace(recorder.Body.String()), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var value map[string]any
		require.NoError(t, common.UnmarshalJsonStr(line, &value))
		lines = append(lines, value)
	}
	require.NotEmpty(t, lines)
	last := lines[len(lines)-1]
	require.Equal(t, true, last["success"], recorder.Body.String())
	data, ok := last["data"].(map[string]any)
	require.True(t, ok)
	count := int(data["count"].(float64))
	return lines[:len(lines)-1], count
}

func sumQuotaData(data []model.QuotaData) (count int, quota int64, tokens int) {
	for _, item := range data {
		count += item.Count
		quota += item.Quota
		tokens += item.TokenUsed
	}
	return count, quota, tokens
}

func requestIDsOf(items []map[string]any) []string {
	ids := make([]string, 0, len(items))
	for _, item := range items {
		if id, ok := item["request_id"].(string); ok {
			ids = append(ids, id)
		}
	}
	return ids
}

func TestTenantOwnerLogsScope(t *testing.T) {
	f := setupTenantOwnerDataTest(t)
	now := f.now
	logs := []model.Log{
		{CustomerTenantId: f.tenantA.Id, ProviderTenantId: f.tenantA.Id, UserId: f.ownerA.Id, Username: f.ownerA.Username, Type: model.LogTypeConsume, ModelName: "model-a", CreatedAt: now - 20, Quota: 100, PromptTokens: 10, CompletionTokens: 20, RequestId: "a-owner"},
		{CustomerTenantId: f.tenantA.Id, ProviderTenantId: f.tenantA.Id, UserId: f.memberA.Id, Username: f.memberA.Username, Type: model.LogTypeConsume, ModelName: "model-a", CreatedAt: now - 15, Quota: 200, PromptTokens: 30, CompletionTokens: 40, RequestId: "a-member"},
		{CustomerTenantId: f.tenantB.Id, ProviderTenantId: f.tenantB.Id, UserId: f.ownerB.Id, Username: f.ownerB.Username, Type: model.LogTypeConsume, ModelName: "model-a", CreatedAt: now - 10, Quota: 900, PromptTokens: 50, CompletionTokens: 60, RequestId: "b-owner"},
		{CustomerTenantId: f.platform.Id, ProviderTenantId: f.platform.Id, UserId: f.root.Id, Username: f.root.Username, Type: model.LogTypeConsume, ModelName: "model-a", CreatedAt: now - 5, Quota: 50, PromptTokens: 5, CompletionTokens: 5, RequestId: "root-own"},
	}
	for i := range logs {
		require.NoError(t, f.db.Create(&logs[i]).Error)
	}
	timeQuery := fmt.Sprintf("start_timestamp=%d&end_timestamp=%d", now-3600, now+3600)

	t.Run("owner lists every user in own tenant only", func(t *testing.T) {
		c, recorder := tenantOwnerContext(f.tenantA.Id, f.ownerA.Id, common.RoleCommonUser, "/api/log/self?p=1&page_size=20&"+timeQuery)
		GetUserLogs(c)
		total, items := decodeTenantLogList(t, recorder)
		assert.EqualValues(t, 2, total)
		assert.ElementsMatch(t, []string{"a-owner", "a-member"}, requestIDsOf(items))
	})

	t.Run("owner tenant query injection is ignored", func(t *testing.T) {
		c, recorder := tenantOwnerContext(f.tenantA.Id, f.ownerA.Id, common.RoleCommonUser,
			fmt.Sprintf("/api/log/self?p=1&page_size=20&tenant_id=%d&customer_tenant_id=%d&%s", f.tenantB.Id, f.tenantB.Id, timeQuery))
		GetUserLogs(c)
		total, items := decodeTenantLogList(t, recorder)
		assert.EqualValues(t, 2, total)
		assert.NotContains(t, requestIDsOf(items), "b-owner")
	})

	t.Run("member lists own logs only", func(t *testing.T) {
		c, recorder := tenantOwnerContext(f.tenantA.Id, f.memberA.Id, common.RoleCommonUser, "/api/log/self?p=1&page_size=20&"+timeQuery)
		GetUserLogs(c)
		total, items := decodeTenantLogList(t, recorder)
		assert.EqualValues(t, 1, total)
		assert.Equal(t, []string{"a-member"}, requestIDsOf(items))
	})

	t.Run("owner B sees only tenant B", func(t *testing.T) {
		c, recorder := tenantOwnerContext(f.tenantB.Id, f.ownerB.Id, common.RoleCommonUser, "/api/log/self?p=1&page_size=20&"+timeQuery)
		GetUserLogs(c)
		total, items := decodeTenantLogList(t, recorder)
		assert.EqualValues(t, 1, total)
		assert.Equal(t, []string{"b-owner"}, requestIDsOf(items))
	})

	t.Run("root self behavior and admin all-logs behavior are unchanged", func(t *testing.T) {
		c, recorder := tenantOwnerContext(f.platform.Id, f.root.Id, common.RoleRootUser, "/api/log/self?p=1&page_size=20&"+timeQuery)
		GetUserLogs(c)
		total, items := decodeTenantLogList(t, recorder)
		assert.EqualValues(t, 1, total)
		assert.Equal(t, []string{"root-own"}, requestIDsOf(items))

		c, recorder = tenantOwnerContext(f.platform.Id, f.root.Id, common.RoleRootUser, "/api/log/?p=1&page_size=20&"+timeQuery)
		GetAllLogs(c)
		total, items = decodeTenantLogList(t, recorder)
		assert.EqualValues(t, 4, total)
		assert.Len(t, items, 4)
	})

	t.Run("self stat aggregates tenant for owner and only self for member", func(t *testing.T) {
		c, recorder := tenantOwnerContext(f.tenantA.Id, f.ownerA.Id, common.RoleCommonUser, "/api/log/self/stat?"+timeQuery)
		GetLogsSelfStat(c)
		quota, rpm, tpm := decodeTenantLogStat(t, recorder)
		assert.EqualValues(t, 300, quota)
		assert.Equal(t, 2, rpm)
		assert.Equal(t, 100, tpm)

		c, recorder = tenantOwnerContext(f.tenantA.Id, f.ownerA.Id, common.RoleCommonUser,
			fmt.Sprintf("/api/log/self/stat?tenant_id=%d&customer_tenant_id=%d&%s", f.tenantB.Id, f.tenantB.Id, timeQuery))
		GetLogsSelfStat(c)
		quota, _, _ = decodeTenantLogStat(t, recorder)
		assert.EqualValues(t, 300, quota)

		c, recorder = tenantOwnerContext(f.tenantA.Id, f.memberA.Id, common.RoleCommonUser, "/api/log/self/stat?"+timeQuery)
		GetLogsSelfStat(c)
		quota, rpm, tpm = decodeTenantLogStat(t, recorder)
		assert.EqualValues(t, 200, quota)
		assert.Equal(t, 1, rpm)
		assert.Equal(t, 70, tpm)

		c, recorder = tenantOwnerContext(f.tenantB.Id, f.ownerB.Id, common.RoleCommonUser, "/api/log/self/stat?"+timeQuery)
		GetLogsSelfStat(c)
		quota, rpm, tpm = decodeTenantLogStat(t, recorder)
		assert.EqualValues(t, 900, quota)
		assert.Equal(t, 1, rpm)
		assert.Equal(t, 110, tpm)

		c, recorder = tenantOwnerContext(f.platform.Id, f.root.Id, common.RoleRootUser, "/api/log/self/stat?"+timeQuery)
		GetLogsSelfStat(c)
		quota, rpm, tpm = decodeTenantLogStat(t, recorder)
		assert.EqualValues(t, 50, quota)
		assert.Equal(t, 1, rpm)
		assert.Equal(t, 10, tpm)
	})

	t.Run("self export follows the same tenant and member scopes", func(t *testing.T) {
		c, recorder := tenantOwnerContext(f.tenantA.Id, f.ownerA.Id, common.RoleCommonUser, "/api/log/self/export?"+timeQuery)
		ExportUserLogs(c)
		items, count := decodeTenantLogExport(t, recorder)
		assert.Equal(t, 2, count)
		assert.ElementsMatch(t, []string{"a-owner", "a-member"}, requestIDsOf(items))
		assert.NotContains(t, requestIDsOf(items), "b-owner")

		c, recorder = tenantOwnerContext(f.tenantA.Id, f.memberA.Id, common.RoleCommonUser, "/api/log/self/export?"+timeQuery)
		ExportUserLogs(c)
		items, count = decodeTenantLogExport(t, recorder)
		assert.Equal(t, 1, count)
		assert.Equal(t, []string{"a-member"}, requestIDsOf(items))

		c, recorder = tenantOwnerContext(f.tenantB.Id, f.ownerB.Id, common.RoleCommonUser, "/api/log/self/export?"+timeQuery)
		ExportUserLogs(c)
		items, count = decodeTenantLogExport(t, recorder)
		assert.Equal(t, 1, count)
		assert.Equal(t, []string{"b-owner"}, requestIDsOf(items))
	})
}

func TestTenantOwnerDashboardScope(t *testing.T) {
	f := setupTenantOwnerDataTest(t)
	now := f.now
	hour := now - now%3600

	require.NoError(t, f.db.Create(&model.Token{Id: 101, UserId: f.ownerA.Id, TenantId: f.tenantA.Id, Key: "sk-owner-a", Name: "owner-a-token", Status: 1}).Error)
	require.NoError(t, f.db.Create(&model.Token{Id: 102, UserId: f.memberA.Id, TenantId: f.tenantA.Id, Key: "sk-member-a", Name: "member-a-token", Status: 1}).Error)
	require.NoError(t, f.db.Create(&model.Token{Id: 103, UserId: f.ownerB.Id, TenantId: f.tenantB.Id, Key: "sk-owner-b", Name: "owner-b-token", Status: 1}).Error)

	quotaRows := []model.QuotaData{
		{CustomerTenantId: f.tenantA.Id, ProviderTenantId: f.tenantA.Id, UserID: f.ownerA.Id, Username: f.ownerA.Username, ModelName: "model-a", CreatedAt: hour, UseGroup: "default", TokenID: 101, ChannelID: 1, Count: 2, Quota: 1000, TokenUsed: 100},
		{CustomerTenantId: f.tenantA.Id, ProviderTenantId: f.tenantA.Id, UserID: f.memberA.Id, Username: f.memberA.Username, ModelName: "model-a", CreatedAt: hour, UseGroup: "partner", TokenID: 102, ChannelID: 1, Count: 3, Quota: 2000, TokenUsed: 200},
		{CustomerTenantId: f.tenantB.Id, ProviderTenantId: f.tenantB.Id, UserID: f.ownerB.Id, Username: f.ownerB.Username, ModelName: "model-a", CreatedAt: hour, UseGroup: "default", TokenID: 103, ChannelID: 2, Count: 4, Quota: 9000, TokenUsed: 400},
		{CustomerTenantId: f.platform.Id, ProviderTenantId: f.platform.Id, UserID: f.root.Id, Username: f.root.Username, ModelName: "model-a", CreatedAt: hour, UseGroup: "default", Count: 1, Quota: 50, TokenUsed: 5},
	}
	for i := range quotaRows {
		require.NoError(t, f.db.Create(&quotaRows[i]).Error)
	}
	playgroundLogs := []model.Log{
		{CustomerTenantId: f.tenantA.Id, ProviderTenantId: f.tenantA.Id, UserId: f.ownerA.Id, Username: f.ownerA.Username, Type: model.LogTypeConsume, ModelName: "model-a", CreatedAt: now - 30, Quota: 100, PromptTokens: 10, CompletionTokens: 20, ClientSource: "playground", RequestId: "pg-a-owner"},
		{CustomerTenantId: f.tenantA.Id, ProviderTenantId: f.tenantA.Id, UserId: f.memberA.Id, Username: f.memberA.Username, Type: model.LogTypeConsume, ModelName: "model-a", CreatedAt: now - 25, Quota: 200, PromptTokens: 30, CompletionTokens: 40, ClientSource: "playground", RequestId: "pg-a-member"},
		{CustomerTenantId: f.tenantB.Id, ProviderTenantId: f.tenantB.Id, UserId: f.ownerB.Id, Username: f.ownerB.Username, Type: model.LogTypeConsume, ModelName: "model-a", CreatedAt: now - 20, Quota: 900, PromptTokens: 50, CompletionTokens: 60, ClientSource: "playground", RequestId: "pg-b-owner"},
	}
	for i := range playgroundLogs {
		require.NoError(t, f.db.Create(&playgroundLogs[i]).Error)
	}

	for _, modelName := range []string{"model-a", "secret-model"} {
		require.NoError(t, f.db.Create(&model.Model{ModelName: modelName, Status: 1}).Error)
	}
	createDiscoverableChannel := func(tenant *model.Tenant, name string) *model.Channel {
		ch := &model.Channel{
			Name: name, Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled,
			Models: "model-a,secret-model", Group: "default,vip,partner", ProviderTenantId: tenant.Id,
		}
		require.NoError(t, ch.Insert())
		require.NoError(t, ch.AddAbilities(f.db))
		return ch
	}
	createDiscoverableChannel(f.tenantA, "alpha-channel")
	createDiscoverableChannel(f.tenantB, "beta-channel")
	addSettlementScope := func(tenant *model.Tenant) {
		beneficiaryTenantID := tenant.Id
		beneficiary := model.TenantSettlementBeneficiary{
			TenantId: &beneficiaryTenantID,
			Type:     model.TenantSettlementBeneficiaryPlatform,
			Code:     fmt.Sprintf("owner-data-ben-%d", tenant.Id),
			Status:   model.TenantSettlementBeneficiaryActive,
		}
		require.NoError(t, f.db.Create(&beneficiary).Error)
		scope := model.TenantSettlementScope{
			TenantId: tenant.Id, RuleType: model.TenantSettlementScopeDefault, Specificity: 0,
			Status: model.TenantSettlementScopeStatusActive, ScopeKey: fmt.Sprintf("owner-data-%d", tenant.Id),
		}
		require.NoError(t, f.db.Create(&scope).Error)
		rule := model.TenantSettlementRule{
			ScopeId: scope.Id, ValidFrom: now - 86400, Version: 1, Status: model.TenantSettlementRuleStatusActive,
		}
		require.NoError(t, f.db.Create(&rule).Error)
		require.NoError(t, f.db.Create(&model.TenantSettlementRuleItem{
			RuleId: rule.Id, BeneficiaryId: beneficiary.Id, RatioBps: 10000,
		}).Error)
	}
	addSettlementScope(f.tenantA)
	addSettlementScope(f.tenantB)
	require.NoError(t, f.db.Create(&model.TenantModel{
		TenantId: f.tenantA.Id, ModelName: "secret-model", Status: model.TenantModelStatusHidden, Version: 1,
	}).Error)

	perfRows := []model.PerfMetric{
		{CustomerTenantId: f.tenantA.Id, ProviderTenantId: f.tenantA.Id, ModelName: "model-a", Group: "default", BucketTs: hour, RequestCount: 10, SuccessCount: 9, TotalLatencyMs: 1000, OutputTokens: 100, GenerationMs: 1000},
		{CustomerTenantId: f.tenantA.Id, ProviderTenantId: f.tenantA.Id, ModelName: "model-a", Group: "partner", BucketTs: hour, RequestCount: 10, SuccessCount: 10, TotalLatencyMs: 2000, OutputTokens: 200, GenerationMs: 2000},
		{CustomerTenantId: f.tenantA.Id, ProviderTenantId: f.tenantA.Id, ModelName: "secret-model", Group: "partner", BucketTs: hour, RequestCount: 7, SuccessCount: 7, TotalLatencyMs: 700},
		{CustomerTenantId: f.tenantB.Id, ProviderTenantId: f.tenantB.Id, ModelName: "model-a", Group: "default", BucketTs: hour, RequestCount: 100, SuccessCount: 100, TotalLatencyMs: 5000},
	}
	for i := range perfRows {
		require.NoError(t, model.UpsertPerfMetric(&perfRows[i]))
	}

	timeQuery := fmt.Sprintf("start_timestamp=%d&end_timestamp=%d", now-3600, now+3600)

	t.Run("dashboard quota data aggregates tenant for owner", func(t *testing.T) {
		c, recorder := tenantOwnerContext(f.tenantA.Id, f.ownerA.Id, common.RoleCommonUser, "/api/data/self?"+timeQuery)
		GetUserQuotaDates(c)
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		var body struct {
			Success bool              `json:"success"`
			Data    []model.QuotaData `json:"data"`
		}
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &body))
		require.True(t, body.Success)
		count, quota, tokens := sumQuotaData(body.Data)
		assert.Equal(t, 5, count)
		assert.EqualValues(t, 3000, quota)
		assert.Equal(t, 300, tokens)

		c, recorder = tenantOwnerContext(f.tenantA.Id, f.ownerA.Id, common.RoleCommonUser,
			fmt.Sprintf("/api/data/self?tenant_id=%d&customer_tenant_id=%d&%s", f.tenantB.Id, f.tenantB.Id, timeQuery))
		GetUserQuotaDates(c)
		var injected struct {
			Success bool              `json:"success"`
			Data    []model.QuotaData `json:"data"`
		}
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &injected))
		_, quota, _ = sumQuotaData(injected.Data)
		assert.EqualValues(t, 3000, quota, "query tenant parameters must not widen the scope")

		c, recorder = tenantOwnerContext(f.tenantA.Id, f.memberA.Id, common.RoleCommonUser, "/api/data/self?"+timeQuery)
		GetUserQuotaDates(c)
		var memberBody struct {
			Success bool              `json:"success"`
			Data    []model.QuotaData `json:"data"`
		}
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &memberBody))
		count, quota, tokens = sumQuotaData(memberBody.Data)
		assert.Equal(t, 3, count)
		assert.EqualValues(t, 2000, quota)
		assert.Equal(t, 200, tokens)

		c, recorder = tenantOwnerContext(f.tenantB.Id, f.ownerB.Id, common.RoleCommonUser, "/api/data/self?"+timeQuery)
		GetUserQuotaDates(c)
		var ownerBBody struct {
			Success bool              `json:"success"`
			Data    []model.QuotaData `json:"data"`
		}
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &ownerBBody))
		count, quota, tokens = sumQuotaData(ownerBBody.Data)
		assert.Equal(t, 4, count)
		assert.EqualValues(t, 9000, quota)
		assert.Equal(t, 400, tokens)

		c, recorder = tenantOwnerContext(f.platform.Id, f.root.Id, common.RoleRootUser, "/api/data/self?"+timeQuery)
		GetUserQuotaDates(c)
		var rootBody struct {
			Success bool              `json:"success"`
			Data    []model.QuotaData `json:"data"`
		}
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &rootBody))
		count, quota, tokens = sumQuotaData(rootBody.Data)
		assert.Equal(t, 1, count)
		assert.EqualValues(t, 50, quota)
		assert.Equal(t, 5, tokens)
	})

	t.Run("dashboard client_source path follows the same scopes", func(t *testing.T) {
		c, recorder := tenantOwnerContext(f.tenantA.Id, f.ownerA.Id, common.RoleCommonUser, "/api/data/self?client_source=playground&"+timeQuery)
		GetUserQuotaDates(c)
		var ownerBody struct {
			Success bool              `json:"success"`
			Data    []model.QuotaData `json:"data"`
		}
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &ownerBody))
		count, quota, _ := sumQuotaData(ownerBody.Data)
		assert.Equal(t, 2, count)
		assert.EqualValues(t, 300, quota)

		c, recorder = tenantOwnerContext(f.tenantA.Id, f.memberA.Id, common.RoleCommonUser, "/api/data/self?client_source=playground&"+timeQuery)
		GetUserQuotaDates(c)
		var memberBody struct {
			Success bool              `json:"success"`
			Data    []model.QuotaData `json:"data"`
		}
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &memberBody))
		count, quota, _ = sumQuotaData(memberBody.Data)
		assert.Equal(t, 1, count)
		assert.EqualValues(t, 200, quota)

		c, recorder = tenantOwnerContext(f.tenantB.Id, f.ownerB.Id, common.RoleCommonUser, "/api/data/self?client_source=playground&"+timeQuery)
		GetUserQuotaDates(c)
		var ownerBBody struct {
			Success bool              `json:"success"`
			Data    []model.QuotaData `json:"data"`
		}
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &ownerBBody))
		count, quota, _ = sumQuotaData(ownerBBody.Data)
		assert.Equal(t, 1, count)
		assert.EqualValues(t, 900, quota)
	})

	t.Run("dashboard flow quota aggregates tenant for owner", func(t *testing.T) {
		c, recorder := tenantOwnerContext(f.tenantA.Id, f.ownerA.Id, common.RoleCommonUser, "/api/data/flow/self?"+timeQuery)
		GetUserFlowQuotaDates(c)
		payload := decodeFlowQuotaResponse(t, recorder)
		require.Len(t, payload.Data, 2)
		var quota int64
		tokenNames := make([]string, 0, len(payload.Data))
		for _, row := range payload.Data {
			quota += row.Quota
			tokenNames = append(tokenNames, row.TokenName)
		}
		assert.EqualValues(t, 3000, quota)
		assert.ElementsMatch(t, []string{"owner-a-token", "member-a-token"}, tokenNames)

		c, recorder = tenantOwnerContext(f.tenantA.Id, f.ownerA.Id, common.RoleCommonUser,
			fmt.Sprintf("/api/data/flow/self?tenant_id=%d&%s", f.tenantB.Id, timeQuery))
		GetUserFlowQuotaDates(c)
		injected := decodeFlowQuotaResponse(t, recorder)
		quota = 0
		for _, row := range injected.Data {
			quota += row.Quota
		}
		assert.EqualValues(t, 3000, quota)

		c, recorder = tenantOwnerContext(f.tenantA.Id, f.memberA.Id, common.RoleCommonUser, "/api/data/flow/self?"+timeQuery)
		GetUserFlowQuotaDates(c)
		memberPayload := decodeFlowQuotaResponse(t, recorder)
		require.Len(t, memberPayload.Data, 1)
		assert.EqualValues(t, 2000, memberPayload.Data[0].Quota)
		assert.Equal(t, "member-a-token", memberPayload.Data[0].TokenName)

		c, recorder = tenantOwnerContext(f.tenantB.Id, f.ownerB.Id, common.RoleCommonUser, "/api/data/flow/self?"+timeQuery)
		GetUserFlowQuotaDates(c)
		ownerBPayload := decodeFlowQuotaResponse(t, recorder)
		require.Len(t, ownerBPayload.Data, 1)
		assert.EqualValues(t, 9000, ownerBPayload.Data[0].Quota)
		assert.Equal(t, "owner-b-token", ownerBPayload.Data[0].TokenName)

		c, recorder = tenantOwnerContext(f.platform.Id, f.root.Id, common.RoleRootUser, "/api/data/flow/self?"+timeQuery)
		GetUserFlowQuotaDates(c)
		rootPayload := decodeFlowQuotaResponse(t, recorder)
		require.Len(t, rootPayload.Data, 1)
		assert.EqualValues(t, 50, rootPayload.Data[0].Quota)
	})

	t.Run("performance dashboard aggregates all tenant groups but keeps model fence", func(t *testing.T) {
		decodePerfSummary := func(recorder *httptest.ResponseRecorder) perfmetrics.SummaryAllResult {
			t.Helper()
			require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
			var body struct {
				Success bool                         `json:"success"`
				Data    perfmetrics.SummaryAllResult `json:"data"`
			}
			require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &body))
			require.True(t, body.Success)
			return body.Data
		}

		c, recorder := tenantOwnerContext(f.tenantA.Id, f.ownerA.Id, common.RoleCommonUser, "/api/perf-metrics/summary?hours=24")
		GetPerfMetricsSummary(c)
		data := decodePerfSummary(recorder)
		require.Len(t, data.Models, 1)
		assert.Equal(t, "model-a", data.Models[0].ModelName)
		assert.InDelta(t, 95.0, data.Models[0].SuccessRate, 0.001)
		assert.EqualValues(t, 150, data.Models[0].AvgLatencyMs)
		assert.NotContains(t, data.RecentSuccessSeries, "secret-model")

		c, recorder = tenantOwnerContext(f.tenantA.Id, f.memberA.Id, common.RoleCommonUser, "/api/perf-metrics/summary?hours=24")
		GetPerfMetricsSummary(c)
		memberData := decodePerfSummary(recorder)
		require.Len(t, memberData.Models, 1)
		assert.InDelta(t, 90.0, memberData.Models[0].SuccessRate, 0.001)
		assert.EqualValues(t, 100, memberData.Models[0].AvgLatencyMs)

		c, recorder = tenantOwnerContext(f.tenantB.Id, f.ownerB.Id, common.RoleCommonUser, "/api/perf-metrics/summary?hours=24")
		GetPerfMetricsSummary(c)
		ownerBData := decodePerfSummary(recorder)
		require.Len(t, ownerBData.Models, 1)
		assert.Equal(t, "model-a", ownerBData.Models[0].ModelName)
		assert.InDelta(t, 100.0, ownerBData.Models[0].SuccessRate, 0.001)
		assert.EqualValues(t, 50, ownerBData.Models[0].AvgLatencyMs)

		decodePerfDetail := func(recorder *httptest.ResponseRecorder) perfmetrics.QueryResult {
			t.Helper()
			require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
			var body struct {
				Success bool                    `json:"success"`
				Data    perfmetrics.QueryResult `json:"data"`
			}
			require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &body))
			require.True(t, body.Success)
			return body.Data
		}

		c, recorder = tenantOwnerContext(f.tenantA.Id, f.ownerA.Id, common.RoleCommonUser, "/api/perf-metrics?model=model-a&hours=24")
		GetPerfMetrics(c)
		detail := decodePerfDetail(recorder)
		groups := make([]string, 0, len(detail.Groups))
		for _, group := range detail.Groups {
			groups = append(groups, group.Group)
		}
		assert.ElementsMatch(t, []string{"default", "partner"}, groups)
		require.NotNil(t, detail.Summary)
		assert.InDelta(t, 95.0, detail.Summary.SuccessRate, 0.001)
		assert.EqualValues(t, 150, detail.Summary.AvgLatencyMs)

		c, recorder = tenantOwnerContext(f.tenantA.Id, f.memberA.Id, common.RoleCommonUser, "/api/perf-metrics?model=model-a&hours=24")
		GetPerfMetrics(c)
		memberDetail := decodePerfDetail(recorder)
		require.Len(t, memberDetail.Groups, 1)
		assert.Equal(t, "default", memberDetail.Groups[0].Group)

		c, recorder = tenantOwnerContext(f.tenantA.Id, f.ownerA.Id, common.RoleCommonUser, "/api/perf-metrics?model=secret-model&hours=24")
		GetPerfMetrics(c)
		assert.Equal(t, http.StatusNotFound, recorder.Code)

		c, recorder = tenantOwnerContext(f.tenantA.Id, f.ownerA.Id, common.RoleCommonUser, "/api/perf-metrics?model=unknown-model&hours=24")
		GetPerfMetrics(c)
		assert.Equal(t, http.StatusNotFound, recorder.Code)

		c, recorder = tenantOwnerContext(f.tenantB.Id, f.ownerB.Id, common.RoleCommonUser, "/api/perf-metrics?model=model-a&hours=24")
		GetPerfMetrics(c)
		ownerBDetail := decodePerfDetail(recorder)
		require.Len(t, ownerBDetail.Groups, 1)
		assert.Equal(t, "default", ownerBDetail.Groups[0].Group)
		require.NotNil(t, ownerBDetail.Summary)
		assert.InDelta(t, 100.0, ownerBDetail.Summary.SuccessRate, 0.001)
		assert.EqualValues(t, 50, ownerBDetail.Summary.AvgLatencyMs)
	})
}
