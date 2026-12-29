package setting

// TenantSettingScope classifies who may own and change a tenant-level setting.
type TenantSettingScope string

const (
	// TenantSettingGlobalUnique keys stay root-global only and are never copied
	// into tenant_settings (OAuth, payments, SMTP, workers, plugin secrets).
	TenantSettingGlobalUnique TenantSettingScope = "global_unique"
	// TenantSettingTenantOverride keys may be overridden per tenant.
	TenantSettingTenantOverride TenantSettingScope = "tenant_override"
	// TenantSettingRootManaged keys expose only a boolean switch to tenants;
	// the root-owned secret value is never copied.
	TenantSettingRootManaged TenantSettingScope = "root_managed"
)

// TenantSettingDefinition describes one whitelist entry. Category groups
// related keys for the tenant console UI.
type TenantSettingDefinition struct {
	Key        string             `json:"key"`
	Category   string             `json:"category"`
	Scope      TenantSettingScope `json:"scope"`
	ValueType  string             `json:"value_type"` // string | bool | json
	RootOption string             `json:"root_option,omitempty"`
}

var tenantSettingDefinitions = []TenantSettingDefinition{
	// Tenant-overridable brand settings.
	{Key: "brand.platform_name", Category: "brand", Scope: TenantSettingTenantOverride, ValueType: "string"},
	{Key: "brand.logo_url", Category: "brand", Scope: TenantSettingTenantOverride, ValueType: "string"},
	{Key: "brand.footer_html", Category: "brand", Scope: TenantSettingTenantOverride, ValueType: "string", RootOption: "Footer"},
	{Key: "brand.about", Category: "brand", Scope: TenantSettingTenantOverride, ValueType: "string", RootOption: "About"},
	{Key: "brand.home_page_content", Category: "brand", Scope: TenantSettingTenantOverride, ValueType: "string", RootOption: "HomePageContent"},
	{Key: "brand.docs_link", Category: "brand", Scope: TenantSettingTenantOverride, ValueType: "string"},
	{Key: "brand.user_agreement", Category: "brand", Scope: TenantSettingTenantOverride, ValueType: "string"},
	{Key: "brand.privacy_policy", Category: "brand", Scope: TenantSettingTenantOverride, ValueType: "string"},
	// Login and registration switches.
	{Key: "login.password_login_enabled", Category: "login", Scope: TenantSettingTenantOverride, ValueType: "bool", RootOption: "PasswordLoginEnabled"},
	{Key: "login.register_enabled", Category: "login", Scope: TenantSettingTenantOverride, ValueType: "bool", RootOption: "RegisterEnabled"},
	{Key: "login.password_register_enabled", Category: "login", Scope: TenantSettingTenantOverride, ValueType: "bool", RootOption: "PasswordRegisterEnabled"},
	{Key: "email.email_verification_enabled", Category: "email", Scope: TenantSettingTenantOverride, ValueType: "bool", RootOption: "EmailVerificationEnabled"},
	// Console content.
	{Key: "console.announcements", Category: "console", Scope: TenantSettingTenantOverride, ValueType: "json"},
	{Key: "console.announcements_enabled", Category: "console", Scope: TenantSettingTenantOverride, ValueType: "bool"},
	{Key: "console.faq", Category: "console", Scope: TenantSettingTenantOverride, ValueType: "json"},
	{Key: "console.faq_enabled", Category: "console", Scope: TenantSettingTenantOverride, ValueType: "bool"},
	// Navigation and sidebar visibility.
	{Key: "navigation.header_nav_modules", Category: "navigation", Scope: TenantSettingTenantOverride, ValueType: "json", RootOption: "HeaderNavModules"},
	{Key: "navigation.sidebar_modules_admin", Category: "navigation", Scope: TenantSettingTenantOverride, ValueType: "json", RootOption: "SidebarModulesAdmin"},
	// Feature switches.
	{Key: "feature.data_export_enabled", Category: "feature", Scope: TenantSettingTenantOverride, ValueType: "bool", RootOption: "DataExportEnabled"},
	{Key: "feature.drawing_enabled", Category: "feature", Scope: TenantSettingTenantOverride, ValueType: "bool", RootOption: "DrawingEnabled"},
	// Root-managed global secrets: tenants only read the boolean switch.
	{Key: "security.turnstile_enabled", Category: "root_managed", Scope: TenantSettingRootManaged, ValueType: "bool", RootOption: "TurnstileCheckEnabled"},
	{Key: "deployment.io_net_api_key_configured", Category: "root_managed", Scope: TenantSettingRootManaged, ValueType: "bool"},
	// Global unique classes: explicitly rejected for tenant storage.
	{Key: "oauth.github_client_id", Category: "global_unique", Scope: TenantSettingGlobalUnique, ValueType: "string", RootOption: "GitHubClientId"},
	{Key: "oauth.github_client_secret", Category: "global_unique", Scope: TenantSettingGlobalUnique, ValueType: "string", RootOption: "GitHubClientSecret"},
	{Key: "payment.epay_key", Category: "global_unique", Scope: TenantSettingGlobalUnique, ValueType: "string", RootOption: "EpayKey"},
	{Key: "payment.stripe_secret", Category: "global_unique", Scope: TenantSettingGlobalUnique, ValueType: "string", RootOption: "StripeApiSecret"},
	{Key: "email.smtp_token", Category: "global_unique", Scope: TenantSettingGlobalUnique, ValueType: "string", RootOption: "SMTPToken"},
	{Key: "worker.valid_key", Category: "global_unique", Scope: TenantSettingGlobalUnique, ValueType: "string", RootOption: "WorkerValidKey"},
	{Key: "plugin.secret", Category: "global_unique", Scope: TenantSettingGlobalUnique, ValueType: "string"},
	{Key: "security.turnstile_secret", Category: "global_unique", Scope: TenantSettingGlobalUnique, ValueType: "string", RootOption: "TurnstileSecretKey"},
}

var tenantSettingDefinitionMap = func() map[string]TenantSettingDefinition {
	result := make(map[string]TenantSettingDefinition, len(tenantSettingDefinitions))
	for _, definition := range tenantSettingDefinitions {
		result[definition.Key] = definition
	}
	return result
}()

// TenantSettingWhitelist returns a copy of every whitelist entry.
func TenantSettingWhitelist() []TenantSettingDefinition {
	return append([]TenantSettingDefinition(nil), tenantSettingDefinitions...)
}

// LookupTenantSetting returns the whitelist definition for key.
func LookupTenantSetting(key string) (TenantSettingDefinition, bool) {
	definition, ok := tenantSettingDefinitionMap[key]
	return definition, ok
}
