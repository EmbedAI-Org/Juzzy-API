package controller

import (
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/console_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
)

func writeTenantOwnerError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, model.ErrTenantSettingUnknown), errors.Is(err, model.ErrTenantSettingInvalidValue),
		errors.Is(err, model.ErrTenantSettingInvalid), errors.Is(err, model.ErrTenantSettingsPayloadInvalid),
		errors.Is(err, model.ErrTenantSettingUnsafeContent), errors.Is(err, model.ErrTenantSettingPlatformNameRequired):
		common.ApiErrorStatus(c, http.StatusBadRequest, tenantErrorMessage(err))
	case errors.Is(err, model.ErrTenantSettingReadOnly), errors.Is(err, model.ErrTenantSettingGlobalOnly),
		errors.Is(err, model.ErrTenantChannelTypeNotAllowed), errors.Is(err, model.ErrTenantPricingReadOnly):
		common.ApiErrorStatus(c, http.StatusForbidden, tenantErrorMessage(err))
	case errors.Is(err, model.ErrTenantChannelNotImplemented):
		common.ApiErrorStatus(c, http.StatusNotImplemented, tenantErrorMessage(err))
	case errors.Is(err, model.ErrChannelSingleEnabled), errors.Is(err, model.ErrChannelInFlight),
		errors.Is(err, model.ErrChannelHardDeleteDisabled):
		common.ApiErrorStatus(c, http.StatusConflict, tenantErrorMessage(err))
	case errors.Is(err, model.ErrChannelProviderInvalid), errors.Is(err, model.ErrTenantModelInvalid),
		errors.Is(err, model.ErrTenantModelSourceInvalid), errors.Is(err, model.ErrModelPricePolicyInvalid):
		common.ApiErrorStatus(c, http.StatusBadRequest, tenantErrorMessage(err))
	case errors.Is(err, model.ErrModelPricePolicyOutOfBounds):
		common.ApiErrorStatus(c, http.StatusBadRequest, tenantErrorMessage(err))
	case errors.Is(err, model.ErrTenantUnifiedSalePriceRequired):
		common.ApiErrorStatus(c, http.StatusConflict, tenantErrorMessage(err))
	case errors.Is(err, model.ErrModelPricePolicyNotFound):
		common.ApiErrorStatus(c, http.StatusNotFound, tenantErrorMessage(err))
	case errors.Is(err, model.ErrTenantModelRootLocked), errors.Is(err, model.ErrTenantModelRuleNotCovered):
		common.ApiErrorStatus(c, http.StatusForbidden, tenantErrorMessage(err))
	case errors.Is(err, model.ErrTenantModelVersionConflict):
		common.ApiErrorStatus(c, http.StatusConflict, tenantErrorMessage(err))
	case errors.Is(err, model.ErrTenantModelNotFound):
		common.ApiErrorStatus(c, http.StatusNotFound, tenantErrorMessage(err))
	default:
		writeTenantAdminError(c, err)
	}
}

func tenantEntryID(c *gin.Context) int64 {
	if tenantID := middleware.EntryTenantID(c); tenantID > 0 {
		return tenantID
	}
	return currentTenantID(c)
}

func jsonStringValue(value string) string {
	encoded, err := common.Marshal(value)
	if err != nil {
		return `""`
	}
	return string(encoded)
}

func jsonBoolValue(value bool) string {
	if value {
		return "true"
	}
	return "false"
}

func jsonValueOrFallback(value, fallback string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed != "" {
		var probe any
		if common.Unmarshal([]byte(trimmed), &probe) == nil {
			return trimmed
		}
	}
	return fallback
}

func defaultTenantSettingValue(tenantID int64, key string) (string, bool) {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	legal := system_setting.GetLegalSettings()
	cs := console_setting.GetConsoleSetting()
	switch key {
	case "brand.platform_name":
		return jsonStringValue(model.TenantBrandValue(tenantID, key, common.SystemName)), true
	case "brand.logo_url":
		return jsonStringValue(model.TenantBrandValue(tenantID, key, common.Logo)), true
	case "brand.footer_html":
		return jsonStringValue(common.Footer), true
	case "brand.about":
		return jsonStringValue(common.OptionMap["About"]), true
	case "brand.home_page_content":
		return jsonStringValue(common.OptionMap["HomePageContent"]), true
	case "brand.docs_link":
		return jsonStringValue(operation_setting.GetGeneralSetting().DocsLink), true
	case "brand.user_agreement":
		return jsonStringValue(legal.UserAgreement), true
	case "brand.privacy_policy":
		return jsonStringValue(legal.PrivacyPolicy), true
	case "login.password_login_enabled":
		return jsonBoolValue(common.PasswordLoginEnabled), true
	case "login.register_enabled":
		return jsonBoolValue(common.RegisterEnabled), true
	case "login.password_register_enabled":
		return jsonBoolValue(common.PasswordRegisterEnabled), true
	case "email.email_verification_enabled":
		return jsonBoolValue(common.EmailVerificationEnabled), true
	case "console.announcements":
		return jsonValueOrFallback(cs.Announcements, "[]"), true
	case "console.announcements_enabled":
		return jsonBoolValue(cs.AnnouncementsEnabled), true
	case "console.faq":
		return jsonValueOrFallback(cs.FAQ, "[]"), true
	case "console.faq_enabled":
		return jsonBoolValue(cs.FAQEnabled), true
	case "navigation.header_nav_modules":
		return jsonValueOrFallback(common.OptionMap["HeaderNavModules"], "{}"), true
	case "navigation.sidebar_modules_admin":
		return jsonValueOrFallback(common.OptionMap["SidebarModulesAdmin"], "{}"), true
	case "feature.data_export_enabled":
		return jsonBoolValue(common.DataExportEnabled), true
	case "feature.drawing_enabled":
		return jsonBoolValue(common.DrawingEnabled), true
	case "security.turnstile_enabled":
		return jsonBoolValue(common.TurnstileCheckEnabled), true
	case "deployment.io_net_api_key_configured":
		return jsonBoolValue(strings.TrimSpace(common.OptionMap["model_deployment.ionet.api_key"]) != ""), true
	default:
		return "", false
	}
}

func effectiveTenantSettings(tenantID int64) (map[string]json.RawMessage, map[string]json.RawMessage, error) {
	overrides, err := model.ListTenantSettings(tenantID)
	if err != nil {
		return nil, nil, err
	}
	stored := make(map[string]json.RawMessage, len(overrides))
	for _, row := range overrides {
		stored[row.Key] = json.RawMessage(row.ValueJson)
	}
	effective := make(map[string]json.RawMessage, len(setting.TenantSettingWhitelist()))
	for _, definition := range setting.TenantSettingWhitelist() {
		if definition.Scope == setting.TenantSettingGlobalUnique {
			continue
		}
		if raw, ok := stored[definition.Key]; ok {
			effective[definition.Key] = raw
			continue
		}
		if fallback, ok := defaultTenantSettingValue(tenantID, definition.Key); ok {
			effective[definition.Key] = json.RawMessage(fallback)
		}
	}
	return effective, stored, nil
}

func writeTenantSettingValues(c *gin.Context, tenantID int64, values map[string]json.RawMessage, categories map[string]bool) {
	if len(values) == 0 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage(model.ErrTenantSettingsPayloadInvalid.Error()))
		return
	}
	prepared := make(map[string]string, len(values))
	for key, raw := range values {
		definition, known := setting.LookupTenantSetting(key)
		if !known {
			writeTenantOwnerError(c, model.ErrTenantSettingUnknown)
			return
		}
		switch definition.Scope {
		case setting.TenantSettingGlobalUnique:
			writeTenantOwnerError(c, model.ErrTenantSettingGlobalOnly)
			return
		case setting.TenantSettingRootManaged:
			writeTenantOwnerError(c, model.ErrTenantSettingReadOnly)
			return
		}
		if categories != nil && !categories[definition.Category] {
			writeTenantOwnerError(c, model.ErrTenantSettingUnknown)
			return
		}
		prepared[key] = string(raw)
	}
	if err := model.SetTenantSettings(tenantID, prepared); err != nil {
		writeTenantOwnerError(c, err)
		return
	}
}

func requirePlatformBrandRoot(c *gin.Context, tenantID int64) bool {
	tenant, err := model.GetTenantById(tenantID)
	if err != nil {
		writeTenantOwnerError(c, err)
		return false
	}
	if tenant.Type == model.TenantTypePlatform && c.GetInt("role") < common.RoleRootUser {
		writeTenantOwnerError(c, model.ErrTenantBrandRootOnly)
		return false
	}
	return true
}

func brandSettingDefinitions() []setting.TenantSettingDefinition {
	definitions := make([]setting.TenantSettingDefinition, 0, 8)
	for _, definition := range setting.TenantSettingWhitelist() {
		if definition.Category == "brand" {
			definitions = append(definitions, definition)
		}
	}
	return definitions
}

func brandSettingPayload(tenantID int64) (map[string]json.RawMessage, map[string]json.RawMessage, error) {
	effective, stored, err := effectiveTenantSettings(tenantID)
	if err != nil {
		return nil, nil, err
	}
	values := make(map[string]json.RawMessage, 8)
	overrides := make(map[string]json.RawMessage, 8)
	for _, definition := range brandSettingDefinitions() {
		if raw, ok := effective[definition.Key]; ok {
			values[definition.Key] = raw
		}
		if raw, ok := stored[definition.Key]; ok {
			overrides[definition.Key] = raw
		}
	}
	return values, overrides, nil
}

func GetPlatformTenantBrand(c *gin.Context) {
	tenantID, ok := parseTenantIDParam(c)
	if !ok {
		return
	}
	tenant, err := model.GetTenantById(tenantID)
	if err != nil {
		writeTenantAdminError(c, err)
		return
	}
	if tenant.Type != model.TenantTypePlatform {
		writeTenantAdminError(c, model.ErrTenantBrandPlatformOnly)
		return
	}
	values, overrides, err := brandSettingPayload(tenantID)
	if err != nil {
		writeTenantOwnerError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"whitelist": brandSettingDefinitions(),
		"values":    values,
		"overrides": overrides,
	})
}

func UpdatePlatformTenantBrand(c *gin.Context) {
	tenantID, ok := parseTenantIDParam(c)
	if !ok {
		return
	}
	tenant, err := model.GetTenantById(tenantID)
	if err != nil {
		writeTenantAdminError(c, err)
		return
	}
	if tenant.Type != model.TenantTypePlatform {
		writeTenantAdminError(c, model.ErrTenantBrandPlatformOnly)
		return
	}
	if c.GetInt("role") < common.RoleRootUser {
		writeTenantAdminError(c, model.ErrTenantBrandRootOnly)
		return
	}
	var payload map[string]json.RawMessage
	if err := common.DecodeJson(c.Request.Body, &payload); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage(model.ErrTenantSettingsPayloadInvalid.Error()))
		return
	}
	if raw, ok := payload["values"]; ok && len(payload) == 1 {
		var nested map[string]json.RawMessage
		if err := common.Unmarshal(raw, &nested); err != nil {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage(model.ErrTenantSettingsPayloadInvalid.Error()))
			return
		}
		payload = nested
	}
	brandCategories := map[string]bool{"brand": true}
	writeTenantSettingValues(c, tenantID, payload, brandCategories)
	if c.Writer.Written() {
		return
	}
	if err := syncTenantBrandColumns(c, tenantID, payload); err != nil {
		writeTenantOwnerError(c, err)
		return
	}
	keys := make([]string, 0, len(payload))
	for key := range payload {
		keys = append(keys, key)
	}
	recordManageAudit(c, "tenant.brand_update", map[string]any{
		"tenant_id": tenantID,
		"keys":      keys,
	})
	values, overrides, err := brandSettingPayload(tenantID)
	if err != nil {
		writeTenantOwnerError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"whitelist": brandSettingDefinitions(),
		"values":    values,
		"overrides": overrides,
	})
}

func GetTenantBrand(c *gin.Context) {
	tenantID := tenantEntryID(c)
	effective, stored, err := effectiveTenantSettings(tenantID)
	if err != nil {
		writeTenantOwnerError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"values":    effective,
		"overrides": stored,
	})
}

func UpdateTenantBrand(c *gin.Context) {
	tenantID := tenantEntryID(c)
	if !requirePlatformBrandRoot(c, tenantID) {
		return
	}
	var payload map[string]json.RawMessage
	if err := common.DecodeJson(c.Request.Body, &payload); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage(model.ErrTenantSettingsPayloadInvalid.Error()))
		return
	}
	brandCategories := map[string]bool{"brand": true, "console": true, "navigation": true, "login": true, "email": true, "feature": true}
	writeTenantSettingValues(c, tenantID, payload, brandCategories)
	if c.Writer.Written() {
		return
	}
	if err := syncTenantBrandColumns(c, tenantID, payload); err != nil {
		writeTenantOwnerError(c, err)
		return
	}
	effective, stored, err := effectiveTenantSettings(tenantID)
	if err != nil {
		writeTenantOwnerError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"values": effective, "overrides": stored})
}

func syncTenantBrandColumns(c *gin.Context, tenantID int64, payload map[string]json.RawMessage) error {
	updates := map[string]any{}
	if raw, ok := payload["brand.platform_name"]; ok {
		var name string
		if err := common.Unmarshal(raw, &name); err == nil {
			updates["platform_name"] = strings.TrimSpace(name)
		}
	}
	if raw, ok := payload["brand.logo_url"]; ok {
		var logo string
		if err := common.Unmarshal(raw, &logo); err == nil {
			updates["logo_url"] = strings.TrimSpace(logo)
		}
	}
	if len(updates) == 0 {
		return nil
	}
	return model.UpdateTenantBrandColumns(tenantID, updates)
}

func GetTenantSettings(c *gin.Context) {
	tenantID := tenantEntryID(c)
	effective, stored, err := effectiveTenantSettings(tenantID)
	if err != nil {
		writeTenantOwnerError(c, err)
		return
	}
	whitelist := make([]setting.TenantSettingDefinition, 0, len(setting.TenantSettingWhitelist()))
	for _, definition := range setting.TenantSettingWhitelist() {
		if definition.Scope == setting.TenantSettingGlobalUnique {
			continue
		}
		whitelist = append(whitelist, definition)
	}
	common.ApiSuccess(c, gin.H{
		"whitelist": whitelist,
		"values":    effective,
		"overrides": stored,
	})
}

func UpdateTenantSettings(c *gin.Context) {
	tenantID := tenantEntryID(c)
	if !requirePlatformBrandRoot(c, tenantID) {
		return
	}
	var payload struct {
		Values map[string]json.RawMessage `json:"values"`
	}
	if err := common.DecodeJson(c.Request.Body, &payload); err != nil || len(payload.Values) == 0 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage(model.ErrTenantSettingsPayloadInvalid.Error()))
		return
	}
	writeTenantSettingValues(c, tenantID, payload.Values, nil)
	if c.Writer.Written() {
		return
	}
	if err := syncTenantBrandColumns(c, tenantID, payload.Values); err != nil {
		writeTenantOwnerError(c, err)
		return
	}
	effective, stored, err := effectiveTenantSettings(tenantID)
	if err != nil {
		writeTenantOwnerError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"values": effective, "overrides": stored})
}

func GetTenantModels(c *gin.Context) {
	GetTenantModelCatalog(c)
}

func tenantPricingModelNames(tenant *model.Tenant, tenantID int64) ([]string, error) {
	names := make(map[string]struct{})
	if tenant.Type == model.TenantTypePlatform {
		for _, item := range model.GetPricing() {
			names[item.ModelName] = struct{}{}
		}
	} else {
		rows, err := model.ListTenantModels(tenantID)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			names[row.ModelName] = struct{}{}
		}
	}
	pricingRows, err := model.ListTenantModelPricing(tenantID)
	if err != nil {
		return nil, err
	}
	for _, row := range pricingRows {
		names[row.ModelName] = struct{}{}
	}
	result := make([]string, 0, len(names))
	for name := range names {
		result = append(result, name)
	}
	sort.Strings(result)
	return result, nil
}

func tenantPricingItems(c *gin.Context, tenant *model.Tenant, tenantID int64) ([]gin.H, error) {
	names, err := tenantPricingModelNames(tenant, tenantID)
	if err != nil {
		return nil, err
	}
	items := make([]gin.H, 0, len(names))
	for _, name := range names {
		resolved, resolveErr := service.ResolveTenantPrice(c.Request.Context(), service.TenantPriceRequest{
			TenantID: tenantID, ModelName: name, ResolveModelName: true,
		})
		if resolveErr != nil {
			continue
		}
		policies, policyErr := model.ListModelTokenPricePolicies(name)
		if policyErr != nil {
			return nil, policyErr
		}
		pricingKind, exprEditable, exprItems := model.ClassifyPricingKind(resolved.Values, resolved.BillingMode, resolved.BillingExpr)
		item := gin.H{
			"model_name":                 name,
			"billing_model_name":         resolved.BillingModelName,
			"effective":                  resolved.Values,
			"billing_mode":               resolved.BillingMode,
			"billing_expr":               resolved.BillingExpr,
			"pricing_kind":               pricingKind,
			"expr_editable":              exprEditable,
			"expr_items":                 exprItems,
			"pricing_version":            resolved.PricingVersion,
			"token_price_policy_version": resolved.TokenPricePolicyVersion,
			"quota_per_unit":             resolved.QuotaPerUnit,
			"bounds":                     policies,
			"policies":                   policies,
		}
		if row, rowErr := model.GetTenantModelPricing(tenantID, name); rowErr == nil {
			item["version"] = row.Version
			item["price_config"] = row.PriceConfig
			item["price_snapshot"] = row.PriceSnapshot
			item["constraint_version"] = row.ConstraintVersion
		}
		items = append(items, item)
	}
	return items, nil
}

func GetTenantPricing(c *gin.Context) {
	tenantID := tenantEntryID(c)
	tenant, err := model.GetTenantById(tenantID)
	if err != nil {
		writeTenantOwnerError(c, err)
		return
	}
	items, err := tenantPricingItems(c, tenant, tenantID)
	if err != nil {
		writeTenantOwnerError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"items": items, "quota_per_unit": common.QuotaPerUnit})
}

type tenantPricingEntryPayload struct {
	TenantID          int64             `json:"tenant_id,omitempty"`
	ModelName         string            `json:"model_name,omitempty"`
	PriceConfig       json.RawMessage   `json:"price_config,omitempty"`
	TokenPrices       map[string]string `json:"token_prices,omitempty"`
	ConstraintVersion string            `json:"constraint_version,omitempty"`
}

func tenantPricingRawConfig(raw json.RawMessage) (string, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return "", nil
	}
	if strings.HasPrefix(trimmed, "\"") {
		var encoded string
		if err := common.Unmarshal(raw, &encoded); err != nil {
			return "", err
		}
		return encoded, nil
	}
	var object map[string]any
	if err := common.Unmarshal(raw, &object); err != nil {
		return "", err
	}
	encoded, err := common.Marshal(object)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

func upsertTenantPricingEntry(c *gin.Context, targetTenant *model.Tenant, targetTenantID int64, entry tenantPricingEntryPayload, enforceCatalog bool) (gin.H, error) {
	modelName := strings.TrimSpace(entry.ModelName)
	if modelName == "" {
		return nil, model.ErrTenantModelInvalid
	}
	if enforceCatalog && targetTenant.Type != model.TenantTypePlatform {
		if _, rowErr := model.GetTenantModel(targetTenantID, modelName); rowErr != nil {
			return nil, model.ErrTenantModelNotFound
		}
	}
	var configStr string
	var configErr error
	if len(entry.TokenPrices) > 0 {
		resolved, resolveErr := service.ResolveTenantPrice(c.Request.Context(), service.TenantPriceRequest{
			TenantID: targetTenantID, ModelName: modelName, ResolveModelName: true,
		})
		if resolveErr != nil {
			return nil, resolveErr
		}
		parsed, ok := model.ParseStructuredTokenExpr(resolved.BillingExpr)
		if !ok {
			return nil, model.ErrModelPricePolicyInvalid
		}
		newExpr, buildErr := model.BuildStructuredTokenExpr(parsed, entry.TokenPrices)
		if buildErr != nil {
			return nil, buildErr
		}
		encoded, marshalErr := common.Marshal(map[string]any{
			"billing_setting.billing_mode": "tiered_expr",
			"billing_setting.billing_expr": newExpr,
		})
		if marshalErr != nil {
			return nil, model.ErrModelPricePolicyInvalid
		}
		configStr = string(encoded)
	} else {
		configStr, configErr = tenantPricingRawConfig(entry.PriceConfig)
		if configErr != nil {
			return nil, model.ErrModelPricePolicyInvalid
		}
	}
	if _, configErr = model.ParseTenantPriceConfig(configStr); configErr != nil {
		return nil, model.ErrModelPricePolicyInvalid
	}
	row, upsertErr := model.UpsertTenantModelPricing(targetTenantID, modelName, configStr, "", entry.ConstraintVersion)
	if upsertErr != nil {
		return nil, upsertErr
	}
	return gin.H{
		"tenant_id":          row.TenantId,
		"model_name":         row.ModelName,
		"version":            row.Version,
		"price_config":       row.PriceConfig,
		"price_snapshot":     row.PriceSnapshot,
		"constraint_version": row.ConstraintVersion,
	}, nil
}

func UpdateTenantPricing(c *gin.Context) {
	entryTenantID := tenantEntryID(c)
	var payload struct {
		tenantPricingEntryPayload
		Items []tenantPricingEntryPayload `json:"items"`
	}
	if err := common.DecodeJson(c.Request.Body, &payload); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage(model.ErrTenantSettingsPayloadInvalid.Error()))
		return
	}
	entries := payload.Items
	if len(entries) == 0 {
		entries = []tenantPricingEntryPayload{payload.tenantPricingEntryPayload}
	}
	actorIsRoot := c.GetInt("role") >= common.RoleRootUser
	entryTenant, err := model.GetTenantById(entryTenantID)
	if err != nil {
		writeTenantOwnerError(c, err)
		return
	}
	if entryTenant.Type == model.TenantTypePlatform && !actorIsRoot {
		writeTenantOwnerError(c, model.ErrTenantBrandRootOnly)
		return
	}
	updated := make([]gin.H, 0, len(entries))
	for _, entry := range entries {
		targetTenantID := entryTenantID
		if entry.TenantID > 0 && entry.TenantID != entryTenantID {
			if !actorIsRoot || entryTenant.Type != model.TenantTypePlatform {
				writeTenantOwnerError(c, model.ErrTenantPricingReadOnly)
				return
			}
			targetTenantID = entry.TenantID
		}
		targetTenant, tenantErr := model.GetTenantById(targetTenantID)
		if tenantErr != nil {
			writeTenantOwnerError(c, tenantErr)
			return
		}
		item, entryErr := upsertTenantPricingEntry(c, targetTenant, targetTenantID, entry, !actorIsRoot)
		if entryErr != nil {
			writeTenantOwnerError(c, entryErr)
			return
		}
		updated = append(updated, item)
	}
	service.InvalidateTenantPricingCache()
	common.ApiSuccess(c, gin.H{"items": updated})
}

func AdminGetTenantPricing(c *gin.Context) {
	tenantID, ok := parseTenantIDParam(c)
	if !ok {
		return
	}
	tenant, err := model.GetTenantById(tenantID)
	if err != nil {
		writeTenantAdminError(c, err)
		return
	}
	items, err := tenantPricingItems(c, tenant, tenantID)
	if err != nil {
		writeTenantOwnerError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"items": items, "quota_per_unit": common.QuotaPerUnit})
}

func AdminUpdateTenantPricing(c *gin.Context) {
	tenantID, ok := parseTenantIDParam(c)
	if !ok {
		return
	}
	tenant, err := model.GetTenantById(tenantID)
	if err != nil {
		writeTenantAdminError(c, err)
		return
	}
	var payload struct {
		tenantPricingEntryPayload
		Items []tenantPricingEntryPayload `json:"items"`
	}
	if err := common.DecodeJson(c.Request.Body, &payload); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage(model.ErrTenantSettingsPayloadInvalid.Error()))
		return
	}
	entries := payload.Items
	if len(entries) == 0 {
		entries = []tenantPricingEntryPayload{payload.tenantPricingEntryPayload}
	}
	updated := make([]gin.H, 0, len(entries))
	for _, entry := range entries {
		item, entryErr := upsertTenantPricingEntry(c, tenant, tenantID, entry, false)
		if entryErr != nil {
			writeTenantOwnerError(c, entryErr)
			return
		}
		updated = append(updated, item)
	}
	service.InvalidateTenantPricingCache()
	common.ApiSuccess(c, gin.H{"items": updated})
}

func GetTenantUsers(c *gin.Context) {
	tenantID := tenantEntryID(c)
	page := common.PageInfo{}
	page.Page, _ = strconv.Atoi(c.DefaultQuery("p", "1"))
	page.PageSize, _ = strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if page.Page <= 0 {
		page.Page = 1
	}
	if page.PageSize <= 0 || page.PageSize > 100 {
		page.PageSize = 20
	}
	users, total, err := model.GetAllUsersInTenant(tenantID, &page)
	if err != nil {
		writeTenantOwnerError(c, err)
		return
	}
	items := make([]gin.H, 0, len(users))
	for _, user := range users {
		items = append(items, gin.H{
			"id":           user.Id,
			"username":     user.Username,
			"display_name": user.DisplayName,
			"email":        user.Email,
			"role":         user.Role,
			"status":       user.Status,
			"quota":        user.Quota,
			"used_quota":   user.UsedQuota,
			"group":        user.Group,
			"created_at":   user.CreatedAt,
		})
	}
	common.ApiSuccess(c, gin.H{"items": items, "total": total, "page": page.Page, "page_size": page.PageSize})
}

func GetTenantReports(c *gin.Context) {
	tenantID := tenantEntryID(c)
	userCount, quotaSum, usedQuotaSum, err := model.TenantUsageSummary(tenantID)
	if err != nil {
		writeTenantOwnerError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"tenant_id":      tenantID,
		"user_count":     userCount,
		"quota_sum":      quotaSum,
		"used_quota_sum": usedQuotaSum,
	})
}

func requireComputeCenterTenant(c *gin.Context) (int64, bool) {
	tenantID := tenantEntryID(c)
	tenant, err := model.GetTenantById(tenantID)
	if err != nil {
		writeTenantOwnerError(c, err)
		return 0, false
	}
	if tenant.Type != model.TenantTypeComputeCenter {
		writeTenantOwnerError(c, model.ErrTenantChannelTypeNotAllowed)
		return 0, false
	}
	return tenantID, true
}
