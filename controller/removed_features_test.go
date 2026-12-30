package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetStatusOmitsRemovedFeatureFields(t *testing.T) {
	setupStatusControllerTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Tenant{}, &model.TenantSetting{}))

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/status", nil)

	GetStatus(ctx)

	require.Equal(t, http.StatusOK, recorder.Code)
	var payload struct {
		Success bool           `json:"success"`
		Data    map[string]any `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
	require.True(t, payload.Success)
	for _, field := range []string{
		"chats",
		"api_info",
		"api_info_enabled",
		"uptime_kuma_enabled",
		"checkin_enabled",
	} {
		assert.NotContains(t, payload.Data, field)
	}
	assert.Contains(t, payload.Data, "api_origin")
}

func TestRetiredOptionsCannotBeConfigured(t *testing.T) {
	retired := []string{
		"Chats",
		"QuotaForNewUser",
		"QuotaForInviter",
		"QuotaForInvitee",
		"USDExchangeRate",
		"general_setting.custom_currency_symbol",
		"general_setting.custom_currency_exchange_rate",
		"console_setting.api_info",
		"console_setting.api_info_enabled",
		"console_setting.uptime_kuma_groups",
		"console_setting.uptime_kuma_enabled",
		"checkin_setting.enabled",
		"checkin_setting.min_quota",
		"checkin_setting.max_quota",
	}
	for _, key := range retired {
		t.Run(key, func(t *testing.T) {
			err := model.UpdateOption(key, "{}")
			require.Error(t, err)
			assert.Contains(t, err.Error(), "removed")
		})
	}
}

func TestGetTopUpInfoReportsRedemptionDisabled(t *testing.T) {
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/user/topup/info", nil)

	GetTopUpInfo(ctx)

	require.Equal(t, http.StatusOK, recorder.Code)
	var payload struct {
		Success bool           `json:"success"`
		Data    map[string]any `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
	require.True(t, payload.Success)
	assert.Equal(t, false, payload.Data["enable_redemption"])
}

func TestQuotaDisplayTypeRejectsRetiredCurrencies(t *testing.T) {
	for _, value := range []string{"USD", "CUSTOM"} {
		err := model.UpdateOption("general_setting.quota_display_type", value)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "CNY or TOKENS")
	}
}
