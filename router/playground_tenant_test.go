package router

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func seedRouterSettlementRule(t *testing.T, tenantID, providerTenantID int64) {
	t.Helper()
	beneficiary := model.TenantSettlementBeneficiary{
		Type:   model.TenantSettlementBeneficiaryPlatform,
		Code:   fmt.Sprintf("router-ben-%d-%d", tenantID, providerTenantID),
		Status: model.TenantSettlementBeneficiaryActive,
	}
	require.NoError(t, model.DB.Create(&beneficiary).Error)
	provider := providerTenantID
	scope := model.TenantSettlementScope{
		TenantId:         tenantID,
		ProviderTenantId: &provider,
		RuleType:         "provider",
		Specificity:      2,
		Status:           model.TenantSettlementScopeStatusActive,
		ScopeKey:         fmt.Sprintf("router:%d:%d", tenantID, providerTenantID),
	}
	require.NoError(t, model.DB.Create(&scope).Error)
	rule := model.TenantSettlementRule{
		ScopeId:   scope.Id,
		ValidFrom: 0,
		Version:   1,
		Status:    model.TenantSettlementRuleStatusActive,
	}
	require.NoError(t, model.DB.Create(&rule).Error)
	require.NoError(t, model.DB.Create(&model.TenantSettlementRuleItem{
		RuleId:        rule.Id,
		BeneficiaryId: beneficiary.Id,
		RatioBps:      10000,
	}).Error)
}

func postTenantRelay(t *testing.T, gateway, path, authorization, body string) (int, string) {
	t.Helper()
	request, err := http.NewRequest(http.MethodPost, gateway+path, strings.NewReader(body))
	require.NoError(t, err)
	request.Header.Set("Authorization", "Bearer "+authorization)
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	require.NoError(t, err)
	defer response.Body.Close()
	payload, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	return response.StatusCode, string(payload)
}

func TestPlaygroundAndV1UseDistributorTenantForWalletBilling(t *testing.T) {
	harness := newRelayHarness(t)
	platformTenantID := model.ResolvePlatformTenantId()
	require.Positive(t, platformTenantID)

	center := &model.Tenant{Code: "dist-center", Type: model.TenantTypeComputeCenter, Name: "Distribution center", Status: model.TenantStatusEnabled}
	require.NoError(t, model.DB.Create(center).Error)
	distributor := &model.Tenant{Code: "dist1", Type: model.TenantTypeDistributor, Name: "Distributor", Status: model.TenantStatusEnabled}
	require.NoError(t, model.DB.Create(distributor).Error)

	user := &model.User{
		TenantId:    distributor.Id,
		Username:    "dist-playground-user",
		Password:    "hashed-password-1234",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		Quota:       0,
		AuthVersion: 1,
		AffCode:     "dist-playground-aff",
	}
	require.NoError(t, model.DB.Create(user).Error)
	const walletQuota int64 = 100_000_000
	_, err := service.CreditWalletWithLot(model.CreditWalletLotRequest{
		TenantId:          distributor.Id,
		UserId:            user.Id,
		SourceType:        model.WalletLotSourceCustomerPaid,
		SourceKey:         "router:playground:distributor",
		RefType:           "test",
		RefId:             1,
		NetCollectedMinor: walletQuota / 5000,
		IssuedQuota:       walletQuota,
		RepayDebt:         true,
	})
	require.NoError(t, err)

	token := &model.Token{
		UserId:      user.Id,
		Key:         "distplaygroundkey",
		Status:      common.TokenStatusEnabled,
		ExpiredTime: -1,
		RemainQuota: walletQuota,
		Group:       "default",
	}
	require.NoError(t, model.DB.Create(token).Error)

	now := time.Now().Unix()
	session := &model.UserSession{
		SID:             "dist-playground-session",
		UserID:          user.Id,
		TenantId:        distributor.Id,
		Version:         1,
		UserAuthVersion: user.AuthVersion,
		Status:          model.UserSessionStatusActive,
		RefreshHash:     strings.Repeat("a", 64),
		LoginMethod:     "password",
		LastActiveAt:    now,
		ExpiresAt:       now + 3600,
	}
	require.NoError(t, model.CreateUserSession(session))
	jwt, _, err := service.IssueAccessToken(service.AuthIdentity{
		UserID:          user.Id,
		SessionID:       session.SID,
		UserAuthVersion: user.AuthVersion,
		SessionVersion:  session.Version,
	})
	require.NoError(t, err)

	var globalModel model.Model
	require.NoError(t, model.DB.Where("model_name = ?", relayTestModel).FirstOrCreate(&globalModel, model.Model{ModelName: relayTestModel, Status: 1}).Error)
	if globalModel.Status != 1 {
		require.NoError(t, model.DB.Model(&globalModel).Update("status", 1).Error)
	}
	require.NoError(t, model.DB.Create(&model.TenantModel{
		TenantId:  distributor.Id,
		ModelName: relayTestModel,
		Status:    model.TenantModelStatusListed,
		Version:   1,
	}).Error)
	require.NoError(t, model.DB.Create(&model.TenantModelSource{
		TenantId:         distributor.Id,
		ModelName:        relayTestModel,
		ProviderTenantId: center.Id,
		Status:           model.TenantModelSourceActive,
	}).Error)
	seedRouterSettlementRule(t, distributor.Id, center.Id)

	channel := harness.newChannel(constant.ChannelTypeOpenAI, "sk-distributor-upstream")
	channel.ProviderTenantId = center.Id
	harness.install(t, channel)

	engine := gin.New()
	engine.Use(middleware.TenantResolver())
	SetRelayRouter(engine)
	pathHandler := middleware.WrapTenantPathHandler(engine)
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		harness.active.Add(1)
		defer harness.active.Add(-1)
		pathHandler.ServeHTTP(w, r)
	}))
	defer gateway.Close()

	// Distributor owner uses the playground through the tenant path. The
	// billing operation and consume log must belong to the distributor, never
	// to the platform tenant.
	status, body := postTenantRelay(t, gateway.URL, "/dist1/pg/chat/completions", jwt,
		`{"model":"`+relayTestModel+`","group":"default","messages":[{"role":"user","content":"hello"}],"max_tokens":32}`)
	require.Equal(t, http.StatusOK, status, body)
	assert.Contains(t, body, `"content":"hi"`)
	harness.waitIdle(t)

	var playgroundOp model.BillingOperation
	require.NoError(t, model.DB.Where("user_id = ? AND client_source = ?", user.Id, "playground").Order("id DESC").First(&playgroundOp).Error)
	assert.Equal(t, distributor.Id, playgroundOp.CustomerTenantId)
	var playgroundLog model.Log
	require.NoError(t, model.LOG_DB.Where("user_id = ? AND type = ? AND token_id = ?", user.Id, model.LogTypeConsume, 0).Order("id DESC").First(&playgroundLog).Error)
	assert.Equal(t, distributor.Id, playgroundLog.CustomerTenantId)
	assert.Equal(t, "default", playgroundLog.Group)
	assert.Equal(t, "playground", playgroundLog.ClientSource)

	// The API key path must carry the same tenant and group through billing.
	status, body = postTenantRelay(t, gateway.URL, "/dist1/v1/chat/completions", "sk-"+token.Key, relayTestBody)
	require.Equal(t, http.StatusOK, status, body)
	harness.waitIdle(t)

	var apiOp model.BillingOperation
	require.NoError(t, model.DB.Where("user_id = ? AND token_id = ?", user.Id, token.Id).Order("id DESC").First(&apiOp).Error)
	assert.Equal(t, distributor.Id, apiOp.CustomerTenantId)
	var apiLog model.Log
	require.NoError(t, model.LOG_DB.Where("user_id = ? AND token_id = ? AND type = ?", user.Id, token.Id, model.LogTypeConsume).Order("id DESC").First(&apiLog).Error)
	assert.Equal(t, distributor.Id, apiLog.CustomerTenantId)
	assert.Equal(t, "default", apiLog.Group)

	var platformOperations int64
	require.NoError(t, model.DB.Model(&model.BillingOperation{}).
		Where("user_id = ? AND customer_tenant_id = ?", user.Id, platformTenantID).
		Count(&platformOperations).Error)
	assert.Zero(t, platformOperations, "distributor playground/API billing must not fall back to the platform tenant")

	// The token group remains authoritative for model lookup: a group without a
	// channel gets model_not_found instead of silently using the default group.
	vipToken := &model.Token{
		UserId:      user.Id,
		Key:         "distvipgroupkey",
		Status:      common.TokenStatusEnabled,
		ExpiredTime: -1,
		RemainQuota: walletQuota,
		Group:       "vip",
	}
	require.NoError(t, model.DB.Create(vipToken).Error)
	status, body = postTenantRelay(t, gateway.URL, "/dist1/v1/chat/completions", "sk-"+vipToken.Key, relayTestBody)
	assert.Equal(t, http.StatusNotFound, status, body)
	assert.Contains(t, body, `"code":"model_not_found"`)
}
