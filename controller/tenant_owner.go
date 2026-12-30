package controller

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/Calcium-Ion/go-epay/epay"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/console_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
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
	case errors.Is(err, model.ErrTenantChannelNotImplemented), errors.Is(err, model.ErrTenantPrepaidOrderNotAvailable):
		common.ApiErrorStatus(c, http.StatusNotImplemented, tenantErrorMessage(err))
	case errors.Is(err, model.ErrChannelSingleEnabled), errors.Is(err, model.ErrChannelInFlight),
		errors.Is(err, model.ErrChannelHardDeleteDisabled):
		common.ApiErrorStatus(c, http.StatusConflict, tenantErrorMessage(err))
	case errors.Is(err, model.ErrChannelProviderInvalid), errors.Is(err, model.ErrTenantModelInvalid),
		errors.Is(err, model.ErrTenantModelSourceInvalid):
		common.ApiErrorStatus(c, http.StatusBadRequest, tenantErrorMessage(err))
	case errors.Is(err, model.ErrTenantModelRootLocked), errors.Is(err, model.ErrTenantModelRuleNotCovered):
		common.ApiErrorStatus(c, http.StatusForbidden, tenantErrorMessage(err))
	case errors.Is(err, model.ErrTenantModelVersionConflict):
		common.ApiErrorStatus(c, http.StatusConflict, tenantErrorMessage(err))
	case errors.Is(err, model.ErrTenantModelNotFound):
		common.ApiErrorStatus(c, http.StatusNotFound, tenantErrorMessage(err))
	case errors.Is(err, model.ErrTenantRedemptionNotFound):
		common.ApiErrorStatus(c, http.StatusNotFound, tenantErrorMessage(err))
	case errors.Is(err, model.ErrTenantRedemptionNotInvalidatable),
		errors.Is(err, model.ErrPrepaidOrderNotPaid), errors.Is(err, model.ErrPrepaidOrderStatusInvalid),
		errors.Is(err, model.ErrPrepaidOrderNotRefundable):
		common.ApiErrorStatus(c, http.StatusConflict, tenantErrorMessage(err))
	case errors.Is(err, model.ErrPrepaidOrderNotFound):
		common.ApiErrorStatus(c, http.StatusNotFound, tenantErrorMessage(err))
	case errors.Is(err, model.ErrPrepaidOrderInvalid):
		common.ApiErrorStatus(c, http.StatusBadRequest, tenantErrorMessage(err))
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
	encoded, err := json.Marshal(value)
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
	if trimmed != "" && json.Valid([]byte(trimmed)) {
		return trimmed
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
		if err := json.Unmarshal(raw, &nested); err != nil {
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
		if err := json.Unmarshal(raw, &name); err == nil {
			updates["platform_name"] = strings.TrimSpace(name)
		}
	}
	if raw, ok := payload["brand.logo_url"]; ok {
		var logo string
		if err := json.Unmarshal(raw, &logo); err == nil {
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

func GetTenantPricing(c *gin.Context) {
	common.ApiSuccess(c, gin.H{"items": model.GetPricing()})
}

func UpdateTenantPricing(c *gin.Context) {
	writeTenantOwnerError(c, model.ErrTenantPricingReadOnly)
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

func GetTenantRedemptions(c *gin.Context) {
	tenantID := tenantEntryID(c)
	page, _ := strconv.Atoi(c.DefaultQuery("p", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 20
	}
	items, total, err := model.ListTenantRedemptions(tenantID, (page-1)*pageSize, pageSize)
	if err != nil {
		writeTenantOwnerError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"items": items, "total": total, "page": page, "page_size": pageSize})
}

func CreateTenantPrepaidOrder(c *gin.Context) {
	tenantID := tenantEntryID(c)
	tenant, err := model.GetTenantById(tenantID)
	if err != nil {
		writeTenantOwnerError(c, err)
		return
	}
	if tenant.Type == model.TenantTypePlatform {
		writeTenantOwnerError(c, model.ErrPrepaidOrderInvalid)
		return
	}
	var req struct {
		Name            string `json:"name"`
		Count           int    `json:"count"`
		UnitAmountMinor int64  `json:"unit_amount_minor"`
		ExpiredTime     int64  `json:"expired_time"`
		PaymentMethod   string `json:"payment_method"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, model.ErrPrepaidOrderInvalid)
		return
	}
	if !operation_setting.ContainsPayMethod(req.PaymentMethod) {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Payment method does not exist"))
		return
	}
	order, err := model.CreatePrepaidOrder(model.PrepaidOrderRequest{
		TenantId:        tenantID,
		OwnerUserId:     c.GetInt("id"),
		Name:            req.Name,
		Count:           req.Count,
		UnitAmountMinor: req.UnitAmountMinor,
		ExpiredTime:     req.ExpiredTime,
		PaymentMethod:   req.PaymentMethod,
		PaymentProvider: model.PaymentProviderEpay,
	})
	if err != nil {
		writeTenantOwnerError(c, err)
		return
	}
	payload := gin.H{"order": order}
	client := GetEpayClient()
	if client != nil {
		callBackAddress := service.GetCallbackAddress()
		notifyUrl, _ := url.Parse(callBackAddress + "/api/user/epay/notify/prepaid")
		returnUrl, _ := url.Parse(paymentReturnPathForContext(c, "/redemptions"))
		payMoney := decimal.NewFromInt(order.UnitAmountMinor * int64(order.Count)).Div(decimal.NewFromInt(100))
		uri, params, payErr := client.Purchase(&epay.PurchaseArgs{
			Type:           req.PaymentMethod,
			ServiceTradeNo: order.TradeNo,
			Name:           fmt.Sprintf("MP%d", order.Id),
			Money:          payMoney.StringFixed(2),
			Device:         epay.PC,
			NotifyUrl:      notifyUrl,
			ReturnUrl:      returnUrl,
		})
		if payErr != nil {
			writeTenantOwnerError(c, payErr)
			return
		}
		payload["pay_url"] = uri
		payload["pay_params"] = params
	}
	common.ApiSuccess(c, payload)
}

func GetTenantPrepaidOrders(c *gin.Context) {
	tenantID := tenantEntryID(c)
	page, _ := strconv.Atoi(c.DefaultQuery("p", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 20
	}
	items, total, err := model.ListMerchantPrepaidOrders(tenantID, (page-1)*pageSize, pageSize)
	if err != nil {
		writeTenantOwnerError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"items": items, "total": total, "page": page, "page_size": pageSize})
}

func RefundTenantPrepaidOrder(c *gin.Context) {
	tenantID := tenantEntryID(c)
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		writeTenantOwnerError(c, model.ErrPrepaidOrderNotFound)
		return
	}
	order, refundedMinor, err := model.RefundPrepaidOrder(tenantID, id, "")
	if err != nil {
		writeTenantOwnerError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"order": order, "refunded_minor": refundedMinor})
}

func InvalidateTenantRedemption(c *gin.Context) {
	tenantID := tenantEntryID(c)
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage(model.ErrTenantRedemptionNotFound.Error()))
		return
	}
	if err := model.InvalidateTenantRedemption(tenantID, id); err != nil {
		writeTenantOwnerError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"id": id})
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
