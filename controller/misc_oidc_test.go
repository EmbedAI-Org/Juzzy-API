package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetStatusDisablesOIDCDiscovery(t *testing.T) {
	setupStatusControllerTestDB(t)
	settings := system_setting.GetOIDCSettings()
	original := *settings
	originalOptionMap := common.OptionMap
	t.Cleanup(func() {
		*settings = original
		common.OptionMap = originalOptionMap
	})
	common.OptionMap = map[string]string{}
	settings.Enabled = true
	settings.ClientId = "legacy-client"
	settings.AuthorizationEndpoint = "https://idp.example/authorize"
	settings.DisplayName = "  Acme SSO  "

	response := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(response)
	context.Request = httptest.NewRequest(http.MethodGet, "/api/status", nil)

	GetStatus(context)

	var payload struct {
		Success bool           `json:"success"`
		Data    map[string]any `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &payload))
	require.True(t, payload.Success)
	assert.Equal(t, false, payload.Data["oidc_enabled"])
	assert.Equal(t, "", payload.Data["oidc_client_id"])
	assert.Equal(t, "", payload.Data["oidc_authorization_endpoint"])
	assert.Equal(t, "", payload.Data["oidc_display_name"])
	assert.NotContains(t, response.Body.String(), "Acme SSO")
	assert.NotContains(t, response.Body.String(), "idp.example")
}
