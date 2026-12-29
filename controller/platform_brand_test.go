package controller

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type tenantBrandTestPayload struct {
	Whitelist []struct {
		Key      string `json:"key"`
		Category string `json:"category"`
	} `json:"whitelist"`
	Values    map[string]json.RawMessage `json:"values"`
	Overrides map[string]json.RawMessage `json:"overrides"`
}

func platformBrandTestContext(t *testing.T, method, path, body string, tenantID int64, role int) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(method, path, strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "id", Value: fmt.Sprintf("%d", tenantID)}}
	c.Set("id", 1)
	c.Set("role", role)
	middleware.SetTenantContext(c, middleware.TenantContext{
		TenantID: tenantID, TenantType: model.TenantTypePlatform,
		Purpose: model.TenantDomainPurposeSite, PlatformName: "Platform",
	})
	return c, recorder
}

func decodeTenantBrandPayload(t *testing.T, body []byte) tenantBrandTestPayload {
	t.Helper()
	var payload tenantBrandTestPayload
	require.NoError(t, json.Unmarshal(extractDataField(t, body), &payload))
	return payload
}

func assertBrandValue(t *testing.T, values map[string]json.RawMessage, key, want string) {
	t.Helper()
	raw, ok := values[key]
	require.True(t, ok, key)
	var got string
	require.NoError(t, json.Unmarshal(raw, &got), key)
	assert.Equal(t, want, got, key)
}

func publicTenantContent(t *testing.T, handler gin.HandlerFunc, tenantID int64) string {
	t.Helper()
	c, recorder := tenantOwnerTestContext(t, tenantID, http.MethodGet, "/api/content", "")
	handler(c)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	var wrapper struct {
		Data string `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &wrapper))
	return wrapper.Data
}

func TestPlatformBrandEndpointsUseLegacyFallbackAndExplicitClears(t *testing.T) {
	originalSystemName := common.SystemName
	common.SystemName = "Legacy Global Brand"
	t.Cleanup(func() { common.SystemName = originalSystemName })

	f := setupTenantAdminTest(t)

	common.OptionMapRWMutex.Lock()
	originalOptionMap := common.OptionMap
	if common.OptionMap == nil {
		common.OptionMap = map[string]string{}
	}
	common.OptionMap["About"] = "<p>legacy about</p>"
	common.OptionMap["HomePageContent"] = "<p>legacy home</p>"
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		common.OptionMap = originalOptionMap
		common.OptionMapRWMutex.Unlock()
	})

	originalFooter, originalLogo := common.Footer, common.Logo
	common.Footer = "<p>legacy footer</p>"
	common.Logo = "https://legacy.example/logo.png"
	t.Cleanup(func() { common.Footer, common.Logo = originalFooter, originalLogo })

	general := operation_setting.GetGeneralSetting()
	originalDocsLink := general.DocsLink
	general.DocsLink = "https://legacy.example/docs"
	t.Cleanup(func() { general.DocsLink = originalDocsLink })

	legal := system_setting.GetLegalSettings()
	originalAgreement, originalPrivacy := legal.UserAgreement, legal.PrivacyPolicy
	legal.UserAgreement = "<p>legacy terms</p>"
	legal.PrivacyPolicy = "<p>legacy privacy</p>"
	t.Cleanup(func() {
		legal.UserAgreement, legal.PrivacyPolicy = originalAgreement, originalPrivacy
	})

	// Before any platform override exists the tenant page exposes the old global settings.
	cGet, recGet := platformBrandTestContext(t, http.MethodGet, "/api/admin/tenants/1/brand", "", f.platform.Id, common.RoleRootUser)
	GetPlatformTenantBrand(cGet)
	require.Equal(t, http.StatusOK, recGet.Code, recGet.Body.String())
	initial := decodeTenantBrandPayload(t, recGet.Body.Bytes())
	require.Len(t, initial.Whitelist, 8)
	for _, definition := range initial.Whitelist {
		assert.Equal(t, "brand", definition.Category)
	}
	assert.Empty(t, initial.Overrides)
	assertBrandValue(t, initial.Values, "brand.platform_name", "Legacy Global Brand")
	assertBrandValue(t, initial.Values, "brand.logo_url", "https://legacy.example/logo.png")
	assertBrandValue(t, initial.Values, "brand.footer_html", "<p>legacy footer</p>")
	assertBrandValue(t, initial.Values, "brand.about", "<p>legacy about</p>")
	assertBrandValue(t, initial.Values, "brand.home_page_content", "<p>legacy home</p>")
	assertBrandValue(t, initial.Values, "brand.docs_link", "https://legacy.example/docs")
	assertBrandValue(t, initial.Values, "brand.user_agreement", "<p>legacy terms</p>")
	assertBrandValue(t, initial.Values, "brand.privacy_policy", "<p>legacy privacy</p>")

	// Brand endpoints are platform-only.
	otherTenant, _, err := model.CreateTenant(model.CreateTenantInput{Code: "brandother", Type: model.TenantTypeDistributor, Name: "Other"})
	require.NoError(t, err)
	cOther, recOther := platformBrandTestContext(t, http.MethodGet, "/api/admin/tenants/1/brand", "", otherTenant.Id, common.RoleRootUser)
	GetPlatformTenantBrand(cOther)
	assert.Equal(t, http.StatusForbidden, recOther.Code)
	assert.Contains(t, recOther.Body.String(), "platform brand settings are only available for the platform tenant")
	cOtherPut, recOtherPut := platformBrandTestContext(t, http.MethodPut, "/api/admin/tenants/1/brand", `{"brand.platform_name":"Other"}`, otherTenant.Id, common.RoleRootUser)
	UpdatePlatformTenantBrand(cOtherPut)
	assert.Equal(t, http.StatusForbidden, recOtherPut.Code)

	// Only Root may modify the platform brand, both through admin and tenant routes.
	cNonRoot, recNonRoot := platformBrandTestContext(t, http.MethodPut, "/api/admin/tenants/1/brand", `{"brand.platform_name":"Hacked"}`, f.platform.Id, common.RoleAdminUser)
	UpdatePlatformTenantBrand(cNonRoot)
	assert.Equal(t, http.StatusForbidden, recNonRoot.Code)
	assert.Contains(t, recNonRoot.Body.String(), "only root can modify the platform brand")

	cTenantNonRoot, recTenantNonRoot := tenantOwnerTestContext(t, f.platform.Id, http.MethodPut, "/api/tenant/brand", `{"brand.platform_name":"Hacked"}`)
	cTenantNonRoot.Set("role", common.RoleAdminUser)
	UpdateTenantBrand(cTenantNonRoot)
	assert.Equal(t, http.StatusForbidden, recTenantNonRoot.Code)
	assert.Contains(t, recTenantNonRoot.Body.String(), "only root can modify the platform brand")
	cTenantSettingsNonRoot, recTenantSettingsNonRoot := tenantOwnerTestContext(t, f.platform.Id, http.MethodPut, "/api/tenant/settings", `{"values":{"brand.platform_name":"Hacked"}}`)
	cTenantSettingsNonRoot.Set("role", common.RoleAdminUser)
	UpdateTenantSettings(cTenantSettingsNonRoot)
	assert.Equal(t, http.StatusForbidden, recTenantSettingsNonRoot.Code)

	// Root saves every brand field, including rich HTML and external URLs.
	homeHTML := `<section><iframe src="https://video.example/embed"></iframe><script>window.x=1</script></section>`
	updateBody, err := json.Marshal(map[string]string{
		"brand.platform_name":     "  Platform Brand  ",
		"brand.logo_url":          "  https://platform.example/logo.png  ",
		"brand.docs_link":         "  https://docs.platform.example  ",
		"brand.footer_html":       `<footer><style>.x{color:red}</style><p>Platform footer</p></footer>`,
		"brand.about":             "https://platform.example/about",
		"brand.home_page_content": homeHTML,
		"brand.user_agreement":    "<p>Platform terms</p>",
		"brand.privacy_policy":    "https://platform.example/privacy",
	})
	require.NoError(t, err)
	cUpdate, recUpdate := platformBrandTestContext(t, http.MethodPut, "/api/admin/tenants/1/brand", string(updateBody), f.platform.Id, common.RoleRootUser)
	UpdatePlatformTenantBrand(cUpdate)
	require.Equal(t, http.StatusOK, recUpdate.Code, recUpdate.Body.String())
	updated := decodeTenantBrandPayload(t, recUpdate.Body.Bytes())
	assertBrandValue(t, updated.Values, "brand.platform_name", "Platform Brand")
	assertBrandValue(t, updated.Values, "brand.logo_url", "https://platform.example/logo.png")
	assertBrandValue(t, updated.Values, "brand.docs_link", "https://docs.platform.example")
	assertBrandValue(t, updated.Values, "brand.home_page_content", homeHTML)
	assert.Len(t, updated.Overrides, 8)

	var platformRow model.Tenant
	require.NoError(t, f.db.First(&platformRow, f.platform.Id).Error)
	assert.Equal(t, "Platform Brand", platformRow.PlatformName)
	assert.Equal(t, "https://platform.example/logo.png", platformRow.LogoUrl)
	assert.Equal(t, "Platform Brand", service.TenantBrandName(f.platform.Id))

	status := getTenantStatus(t, f.platform.Id, "platform.example.test")
	assert.Equal(t, "Platform Brand", status["system_name"])
	assert.Equal(t, "https://platform.example/logo.png", status["logo"])
	assert.Equal(t, `<footer><style>.x{color:red}</style><p>Platform footer</p></footer>`, status["footer_html"])
	assert.Equal(t, "https://docs.platform.example", status["docs_link"])
	assert.Equal(t, true, status["user_agreement_enabled"])
	assert.Equal(t, true, status["privacy_policy_enabled"])
	assert.Equal(t, "https://platform.example/about", publicTenantContent(t, GetAbout, f.platform.Id))
	assert.Equal(t, homeHTML, publicTenantContent(t, GetHomePageContent, f.platform.Id))
	assert.Equal(t, "<p>Platform terms</p>", publicTenantContent(t, GetUserAgreement, f.platform.Id))
	assert.Equal(t, "https://platform.example/privacy", publicTenantContent(t, GetPrivacyPolicy, f.platform.Id))

	var auditCount int64
	require.NoError(t, f.db.Model(&model.AuditLog{}).Where("action = ?", "tenant.brand_update").Count(&auditCount).Error)
	assert.Greater(t, auditCount, int64(0))

	// Clearing an item stores an explicit empty override and never revives the old global value.
	clearBody, err := json.Marshal(map[string]string{
		"brand.platform_name":     "Platform Brand",
		"brand.logo_url":          "",
		"brand.docs_link":         "",
		"brand.footer_html":       "",
		"brand.about":             "",
		"brand.home_page_content": "",
		"brand.user_agreement":    "",
		"brand.privacy_policy":    "",
	})
	require.NoError(t, err)
	cClear, recClear := platformBrandTestContext(t, http.MethodPut, "/api/admin/tenants/1/brand", string(clearBody), f.platform.Id, common.RoleRootUser)
	UpdatePlatformTenantBrand(cClear)
	require.Equal(t, http.StatusOK, recClear.Code, recClear.Body.String())
	cleared := decodeTenantBrandPayload(t, recClear.Body.Bytes())
	for _, key := range []string{"brand.logo_url", "brand.docs_link", "brand.footer_html", "brand.about", "brand.home_page_content", "brand.user_agreement", "brand.privacy_policy"} {
		assertBrandValue(t, cleared.Values, key, "")
	}

	status = getTenantStatus(t, f.platform.Id, "platform.example.test")
	assert.Equal(t, "Platform Brand", status["system_name"])
	assert.Equal(t, "", status["logo"])
	assert.Equal(t, "", status["footer_html"])
	assert.Equal(t, "", status["docs_link"])
	assert.Equal(t, false, status["user_agreement_enabled"])
	assert.Equal(t, false, status["privacy_policy_enabled"])
	assert.Equal(t, "", publicTenantContent(t, GetAbout, f.platform.Id))
	assert.Equal(t, "", publicTenantContent(t, GetHomePageContent, f.platform.Id))
	assert.Equal(t, "", publicTenantContent(t, GetUserAgreement, f.platform.Id))
	assert.Equal(t, "", publicTenantContent(t, GetPrivacyPolicy, f.platform.Id))

	// A blank platform name is rejected with a 400 and keyed error, and non-brand keys are refused.
	cBlank, recBlank := platformBrandTestContext(t, http.MethodPut, "/api/admin/tenants/1/brand", `{"brand.platform_name":"   "}`, f.platform.Id, common.RoleRootUser)
	UpdatePlatformTenantBrand(cBlank)
	assert.Equal(t, http.StatusBadRequest, recBlank.Code)
	assert.Contains(t, recBlank.Body.String(), `"message_key":"platform name is required"`)
	var settingsCount int64
	require.NoError(t, f.db.Model(&model.TenantSetting{}).Where("tenant_id = ? AND key = ?", f.platform.Id, "brand.platform_name").Count(&settingsCount).Error)
	assert.Equal(t, int64(1), settingsCount)
	storedName, _, err := model.GetTenantSetting(f.platform.Id, "brand.platform_name")
	require.NoError(t, err)
	assert.JSONEq(t, `"Platform Brand"`, storedName)

	cBadKey, recBadKey := platformBrandTestContext(t, http.MethodPut, "/api/admin/tenants/1/brand", `{"console.announcements":[]}`, f.platform.Id, common.RoleRootUser)
	UpdatePlatformTenantBrand(cBadKey)
	assert.Equal(t, http.StatusBadRequest, recBadKey.Code)
}
