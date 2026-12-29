package controller

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/console_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
)

func TestStatus(c *gin.Context) {
	err := model.PingDB()
	if err != nil {
		writeAccountStatusError(c, http.StatusServiceUnavailable, "Database connection failed")
		return
	}
	// 获取HTTP统计信息
	httpStats := middleware.GetStats()
	c.JSON(http.StatusOK, gin.H{
		"success":    true,
		"message":    "Server is running",
		"http_stats": httpStats,
	})
	return
}

func GetStatus(c *gin.Context) {
	setupState, err := model.ReadSetupState()
	if err != nil {
		common.ApiError(c, err)
		return
	}

	cs := console_setting.GetConsoleSetting()
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()

	legalSetting := system_setting.GetLegalSettings()
	tenantID := tenantEntryID(c)
	tenantType := model.TenantTypePlatform
	if tenantID > 0 {
		if tenant, err := model.GetTenantById(tenantID); err == nil && tenant.Type != "" {
			tenantType = tenant.Type
		}
	} else {
		tenantID = model.ResolvePlatformTenantId()
	}

	tenantCode := ""
	if ctx, ok := middleware.GetTenantContext(c); ok && ctx.PathMode {
		tenantCode = ctx.TenantCode
	}
	data := gin.H{
		"tenant_id":                   tenantID,
		"tenant_type":                 tenantType,
		"tenant_code":                 tenantCode,
		"version":                     common.Version,
		"start_time":                  common.StartTime,
		"email_verification":          common.EmailVerificationEnabled,
		"github_oauth":                false,
		"github_client_id":            "",
		"discord_oauth":               false,
		"discord_client_id":           "",
		"linuxdo_oauth":               false,
		"linuxdo_client_id":           "",
		"linuxdo_minimum_trust_level": 0,
		"telegram_oauth":              false,
		"telegram_oauth_configured":   false,
		"telegram_bot_name":           "",
		"theme":                       "default",
		"system_name":                 tenantBrandName(c),
		"logo":                        tenantBrandLogo(c),
		"footer_html":                 tenantSettingString(c, "brand.footer_html", common.Footer),
		"wechat_qrcode":               "",
		"wechat_login":                false,
		"server_address":              tenantPublicOrigin(c),
		"api_origin":                  tenantApiOriginResponse(c),
		"turnstile_check":             common.TurnstileCheckEnabled,
		"turnstile_site_key":          common.TurnstileSiteKey,
		"docs_link":                   tenantSettingString(c, "brand.docs_link", operation_setting.GetGeneralSetting().DocsLink),
		"quota_per_unit":              common.QuotaPerUnit,
		// 兼容旧前端：保留 display_in_currency，同时提供新的 quota_display_type
		"display_in_currency":           operation_setting.IsCurrencyDisplay(),
		"quota_display_type":            operation_setting.GetQuotaDisplayType(),
		"custom_currency_symbol":        operation_setting.GetGeneralSetting().CustomCurrencySymbol,
		"custom_currency_exchange_rate": operation_setting.GetGeneralSetting().CustomCurrencyExchangeRate,
		"enable_batch_update":           common.BatchUpdateEnabled,
		"enable_drawing":                tenantSettingBool(c, "feature.drawing_enabled", common.DrawingEnabled),
		"enable_task":                   common.TaskEnabled,
		"enable_data_export":            tenantSettingBool(c, "feature.data_export_enabled", common.DataExportEnabled),
		"data_export_default_time":      common.DataExportDefaultTime,
		"default_collapse_sidebar":      common.DefaultCollapseSidebar,
		"mj_notify_enabled":             setting.MjNotifyEnabled,
		"demo_site_enabled":             operation_setting.DemoSiteEnabled,
		"self_use_mode_enabled":         operation_setting.SelfUseModeEnabled,
		"register_enabled":              tenantSettingBool(c, "login.register_enabled", common.RegisterEnabled),
		"password_login_enabled":        tenantSettingBool(c, "login.password_login_enabled", common.PasswordLoginEnabled),
		"password_register_enabled":     tenantSettingBool(c, "login.password_register_enabled", common.PasswordRegisterEnabled),
		"default_use_auto_group":        setting.DefaultUseAutoGroup,

		"password_login_encryption_enabled": common.PasswordLoginEncryptionEnabled,

		"usd_exchange_rate": operation_setting.USDExchangeRate,
		"price":             operation_setting.Price,
		"stripe_unit_price": setting.StripeUnitPrice,

		// 面板启用开关
		"announcements_enabled": tenantSettingBool(c, "console.announcements_enabled", cs.AnnouncementsEnabled),
		"faq_enabled":           tenantSettingBool(c, "console.faq_enabled", cs.FAQEnabled),

		// 模块管理配置
		"HeaderNavModules":    tenantSettingString(c, "navigation.header_nav_modules", common.OptionMap["HeaderNavModules"]),
		"SidebarModulesAdmin": tenantSettingString(c, "navigation.sidebar_modules_admin", common.OptionMap["SidebarModulesAdmin"]),

		"oidc_enabled":                false,
		"oidc_client_id":              "",
		"oidc_authorization_endpoint": "",
		"oidc_display_name":           "",
		"passkey_login":               false,
		"passkey_display_name":        "",
		"passkey_rp_id":               "",
		"passkey_rp_ids":              []string{},
		"passkey_allow_insecure":      false,
		"passkey_user_verification":   "",
		"passkey_attachment":          "",
		"setup":                       setupState.Status,
		"user_agreement_enabled":      strings.TrimSpace(tenantSettingString(c, "brand.user_agreement", legalSetting.UserAgreement)) != "",
		"privacy_policy_enabled":      strings.TrimSpace(tenantSettingString(c, "brand.privacy_policy", legalSetting.PrivacyPolicy)) != "",
		"log_export_enabled":          operation_setting.GetLogSetting().UserExportEnabled,
		"log_max_range_days":          operation_setting.GetLogSetting().MaxRangeDays,
		"quota_remind_enabled":        common.QuotaRemindEnabled,
		"quota_remind_threshold":      common.QuotaRemindThreshold,
	}

	// 根据启用状态注入可选内容
	if data["announcements_enabled"].(bool) {
		data["announcements"] = tenantSettingJSONList(c, "console.announcements", console_setting.GetAnnouncements())
	}
	if data["faq_enabled"].(bool) {
		data["faq"] = tenantSettingJSONList(c, "console.faq", console_setting.GetFAQ())
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    data,
	})
	return
}

func GetNotice(c *gin.Context) {
	common.OptionMapRWMutex.RLock()
	notice := common.OptionMap["Notice"]
	common.OptionMapRWMutex.RUnlock()
	serveRevalidatedJSON(c, notice)
}

func GetAbout(c *gin.Context) {
	common.OptionMapRWMutex.RLock()
	about := common.OptionMap["About"]
	common.OptionMapRWMutex.RUnlock()
	serveRevalidatedJSON(c, tenantSettingString(c, "brand.about", about))
}

func GetUserAgreement(c *gin.Context) {
	serveRevalidatedJSON(c, tenantSettingString(c, "brand.user_agreement", system_setting.GetLegalSettings().UserAgreement))
}

func GetPrivacyPolicy(c *gin.Context) {
	serveRevalidatedJSON(c, tenantSettingString(c, "brand.privacy_policy", system_setting.GetLegalSettings().PrivacyPolicy))
}

func GetMidjourney(c *gin.Context) {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    common.OptionMap["Midjourney"],
	})
	return
}

func GetHomePageContent(c *gin.Context) {
	common.OptionMapRWMutex.RLock()
	homePageContent := common.OptionMap["HomePageContent"]
	common.OptionMapRWMutex.RUnlock()
	serveRevalidatedJSON(c, tenantSettingString(c, "brand.home_page_content", homePageContent))
}

func SendEmailVerification(c *gin.Context) {
	email, err := service.ValidateAccountEmail(c.Query("email"))
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}

	tenantID := currentTenantID(c)
	if model.IsEmailAlreadyTakenInTenant(tenantID, email) {
		common.ApiErrorT(c, "Email address is already in use")
		return
	}
	code := common.GenerateVerificationCode(6)
	common.RegisterVerificationCodeWithKey(verificationKeyForTenant(tenantID, email), code, common.EmailVerificationPurpose)
	// The address may not belong to an account yet, so the mail follows the
	// request language.
	systemName := map[string]any{"SystemName": tenantBrandName(c)}
	subject := i18n.T(c, i18n.MsgEmailVerificationSubject, systemName)
	content := fmt.Sprintf("<p>%s</p>"+
		"<p>%s</p>"+
		"<p>%s</p>",
		i18n.T(c, i18n.MsgEmailVerificationGreeting, systemName),
		i18n.T(c, i18n.MsgEmailVerificationCode, map[string]any{"Code": code}),
		i18n.T(c, i18n.MsgEmailVerificationValidity, map[string]any{"Minutes": common.VerificationValidMinutes}))
	err = common.SendEmailWithBrand(tenantBrandName(c), subject, email, content)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
	return
}

func tenantPublicOrigin(c *gin.Context) string {
	if ctx, ok := middleware.GetTenantContext(c); ok {
		if origin, ok := middleware.TenantPublicOriginForRequest(c); ok && origin != "" {
			base := strings.TrimRight(origin, "/")
			if ctx.PathMode && ctx.TenantCode != "" {
				return base + "/" + ctx.TenantCode
			}
			return base
		}
		if !ctx.LocalPlatform && !ctx.PathMode {
			return ""
		}
	}
	return strings.TrimRight(system_setting.ServerAddress, "/")
}
func currentTenantID(c *gin.Context) int64 {
	if tenantID := middleware.EntryTenantID(c); tenantID > 0 {
		return tenantID
	}
	return model.ResolvePlatformTenantId()
}

func tenantBrandName(c *gin.Context) string {
	tenantID := tenantEntryID(c)
	if tenantID > 0 {
		if value := strings.TrimSpace(model.TenantBrandValue(tenantID, "brand.platform_name", "")); value != "" {
			return value
		}
	}
	if ctx, ok := middleware.GetTenantContext(c); ok && strings.TrimSpace(ctx.PlatformName) != "" {
		return strings.TrimSpace(ctx.PlatformName)
	}
	if tenantID > 0 {
		if tenant, err := model.GetTenantById(tenantID); err == nil && strings.TrimSpace(tenant.PlatformName) != "" {
			return strings.TrimSpace(tenant.PlatformName)
		}
	}
	return common.SystemName
}

func tenantBrandLogo(c *gin.Context) string {
	return strings.TrimSpace(model.TenantBrandValue(tenantEntryID(c), "brand.logo_url", common.Logo))
}

func tenantSettingString(c *gin.Context, key, fallback string) string {
	tenantID := tenantEntryID(c)
	if tenantID > 0 {
		if raw, ok, err := model.GetTenantSetting(tenantID, key); err == nil && ok {
			if value, ok := decodeTenantSettingString(raw); ok {
				return value
			}
		}
	}
	return fallback
}

func decodeTenantSettingString(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "null" {
		return "", false
	}
	var value string
	if err := json.Unmarshal([]byte(trimmed), &value); err == nil {
		return value, true
	}
	if json.Valid([]byte(trimmed)) {
		return trimmed, true
	}
	return "", false
}

func tenantSettingBool(c *gin.Context, key string, fallback bool) bool {
	tenantID := tenantEntryID(c)
	if tenantID > 0 {
		if raw, ok, err := model.GetTenantSetting(tenantID, key); err == nil && ok {
			var value bool
			if err := json.Unmarshal([]byte(raw), &value); err == nil {
				return value
			}
		}
	}
	return fallback
}

func tenantSettingJSONList(c *gin.Context, key string, fallback []map[string]any) []map[string]any {
	tenantID := tenantEntryID(c)
	if tenantID > 0 {
		if raw, ok, err := model.GetTenantSetting(tenantID, key); err == nil && ok {
			if value, ok := decodeTenantSettingJSONList(raw); ok {
				return value
			}
		}
	}
	return fallback
}

func decodeTenantSettingJSONList(raw string) ([]map[string]any, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "null" {
		return nil, false
	}
	parseList := func(value string) ([]map[string]any, bool) {
		value = strings.TrimSpace(value)
		if value == "" {
			return []map[string]any{}, true
		}
		var list []map[string]any
		if err := json.Unmarshal([]byte(value), &list); err != nil {
			return nil, false
		}
		if list == nil {
			list = []map[string]any{}
		}
		return list, true
	}
	if list, ok := parseList(trimmed); ok {
		return list, true
	}
	var encoded string
	if err := json.Unmarshal([]byte(trimmed), &encoded); err == nil {
		return parseList(encoded)
	}
	return nil, false
}

func tenantApiOriginResponse(c *gin.Context) string {
	if ctx, ok := middleware.GetTenantContext(c); ok {
		if ctx.PathMode {
			if origin, ok := middleware.TenantPublicOriginForRequest(c); ok && origin != "" {
				base := strings.TrimRight(origin, "/")
				if ctx.TenantCode != "" {
					return base + "/" + ctx.TenantCode
				}
				return base
			}
		}
		if ctx.ApiOrigin != "" {
			return strings.TrimRight(ctx.ApiOrigin, "/")
		}
		if !ctx.LocalPlatform {
			return ""
		}
	}
	return strings.TrimRight(system_setting.ServerAddress, "/")
}

func verificationKeyForTenant(tenantID int64, email string) string {
	email = model.NormalizeEmail(email)
	return fmt.Sprintf("t%d:%s", tenantID, email)
}

func SendPasswordResetEmail(c *gin.Context) {
	email := model.NormalizeEmail(c.Query("email"))
	if err := common.Validate.Var(email, "required,email"); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	tenantID := currentTenantID(c)
	user, err := model.GetUniqueUserByEmailInTenant(tenantID, email)
	if err == nil && user.Status == common.UserStatusEnabled {
		storedEmail := model.NormalizeEmail(user.Email)
		minutes := common.VerificationValidMinutes
		if storedEmail != "" && storedEmail == email && minutes > 0 {
			token, flow, flowErr := model.CreateAuthFlow(model.AuthFlowCreate{
				Purpose:   model.AuthFlowPurposePasswordReset,
				UserId:    user.Id,
				Payload:   storedEmail,
				ExpiresAt: time.Now().Add(time.Duration(minutes) * time.Minute),
			})
			if flowErr != nil {
				logger.LogWarn(c.Request.Context(), common.LogText("failed to create password reset flow for %s: %s", storedEmail, flowErr.Error()))
				c.JSON(http.StatusOK, gin.H{"success": true, "message": ""})
				return
			}
			base := tenantPublicOrigin(c)
			link := fmt.Sprintf("%s/user/reset?email=%s&token=%s", base, url.QueryEscape(storedEmail), url.QueryEscape(token))
			lang := user.GetSetting().Language
			if lang == "" {
				lang = i18n.StatedLang(c)
			}
			systemName := map[string]any{"SystemName": tenantBrandName(c)}
			linkParams := map[string]any{"Link": link}
			subject := i18n.Translate(lang, i18n.MsgEmailPasswordResetSubject, systemName)
			content := fmt.Sprintf("<p>%s</p>"+
				"<p>%s</p>"+
				"<p>%s </p>"+
				"<p>%s</p>",
				i18n.Translate(lang, i18n.MsgEmailPasswordResetGreeting, systemName),
				i18n.Translate(lang, i18n.MsgEmailPasswordResetLink, linkParams),
				i18n.Translate(lang, i18n.MsgEmailPasswordResetLinkFallback, linkParams),
				i18n.Translate(lang, i18n.MsgEmailPasswordResetValidity, map[string]any{"Minutes": minutes}))
			if sendErr := common.SendEmailWithBrand(tenantBrandName(c), subject, strings.TrimSpace(user.Email), content); sendErr != nil {
				if _, consumeErr := model.ConsumeAuthFlow(token, model.AuthFlowMatch{Purpose: model.AuthFlowPurposePasswordReset, UserId: flow.UserId}); consumeErr != nil && !errors.Is(consumeErr, model.ErrAuthFlowConsumed) {
					logger.LogWarn(c.Request.Context(), common.LogText("failed to revoke undelivered password reset flow: %s", consumeErr.Error()))
				}
				logger.LogError(c.Request.Context(), common.LogText("failed to send password reset email to %s: %s", storedEmail, sendErr.Error()))
			}
		}
	} else if err != nil && !errors.Is(err, model.ErrEmailNotFound) {
		logger.LogWarn(c.Request.Context(), common.LogText("skip password reset email for %s: %s", email, err.Error()))
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
}

type PasswordResetRequest struct {
	Email    string `json:"email"`
	Token    string `json:"token"`
	Password string `json:"password"`
}

func ResetPassword(c *gin.Context) {
	var req PasswordResetRequest
	err := common.DecodeJson(c.Request.Body, &req)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	req.Email = model.NormalizeEmail(req.Email)
	if req.Email == "" || req.Token == "" || req.Password == "" {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	tenantID := currentTenantID(c)
	err = model.ResetUserPasswordWithAuthFlow(tenantID, req.Email, req.Token, req.Password)
	if err != nil {
		switch {
		case errors.Is(err, common.ErrAccountPasswordLength):
			common.ApiError(c, err)
		case errors.Is(err, model.ErrEmailNotFound), errors.Is(err, model.ErrEmailAmbiguous),
			errors.Is(err, model.ErrUserNotActive), errors.Is(err, model.ErrInvalidCredentials),
			errors.Is(err, model.ErrAuthFlowInvalid), errors.Is(err, model.ErrAuthFlowExpired),
			errors.Is(err, model.ErrAuthFlowConsumed):
			common.ApiErrorT(c, "Password reset link is invalid or has expired")
		default:
			common.ApiError(c, err)
		}
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
}
