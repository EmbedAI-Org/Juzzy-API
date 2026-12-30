package authz

const (
	ResourceTenantBrand      = "tenant_brand"
	ResourceTenantSettings   = "tenant_settings"
	ResourceTenantModel      = "tenant_model"
	ResourceTenantPricing    = "tenant_pricing"
	ResourceTenantUser       = "tenant_user"
	ResourceTenantRedemption = "tenant_redemption"
	ResourceTenantReport     = "tenant_report"
)

var (
	TenantBrandRead       = Permission{Resource: ResourceTenantBrand, Action: ActionRead}
	TenantBrandWrite      = Permission{Resource: ResourceTenantBrand, Action: ActionWrite}
	TenantSettingsRead    = Permission{Resource: ResourceTenantSettings, Action: ActionRead}
	TenantSettingsWrite   = Permission{Resource: ResourceTenantSettings, Action: ActionWrite}
	TenantModelRead       = Permission{Resource: ResourceTenantModel, Action: ActionRead}
	TenantModelWrite      = Permission{Resource: ResourceTenantModel, Action: ActionWrite}
	TenantPricingRead     = Permission{Resource: ResourceTenantPricing, Action: ActionRead}
	TenantPricingWrite    = Permission{Resource: ResourceTenantPricing, Action: ActionWrite}
	TenantUserRead        = Permission{Resource: ResourceTenantUser, Action: ActionRead}
	TenantRedemptionRead  = Permission{Resource: ResourceTenantRedemption, Action: ActionRead}
	TenantRedemptionWrite = Permission{Resource: ResourceTenantRedemption, Action: ActionWrite}
	TenantReportRead      = Permission{Resource: ResourceTenantReport, Action: ActionRead}
)

func init() {
	RegisterResource(ResourceDefinition{
		Resource: ResourceTenantBrand,
		LabelKey: "Tenant brand",
		Actions: []ActionDefinition{
			{Action: ActionRead, LabelKey: "View tenant brand", DescriptionKey: "View the tenant's name, logo, footer, announcements and navigation.", DefaultRoles: []string{BuiltInRoleAdmin}},
			{Action: ActionWrite, LabelKey: "Edit tenant brand", DescriptionKey: "Update the tenant's name, logo, footer, announcements and navigation.", DefaultRoles: []string{BuiltInRoleAdmin}},
		},
	})
	RegisterResource(ResourceDefinition{
		Resource: ResourceTenantSettings,
		LabelKey: "Tenant settings",
		Actions: []ActionDefinition{
			{Action: ActionRead, LabelKey: "View tenant settings", DescriptionKey: "View whitelisted tenant-level settings.", DefaultRoles: []string{BuiltInRoleAdmin}},
			{Action: ActionWrite, LabelKey: "Edit tenant settings", DescriptionKey: "Update whitelisted tenant-level settings.", DefaultRoles: []string{BuiltInRoleAdmin}},
		},
	})
	RegisterResource(ResourceDefinition{
		Resource: ResourceTenantModel,
		LabelKey: "Tenant models",
		Actions: []ActionDefinition{
			{Action: ActionRead, LabelKey: "View tenant models", DescriptionKey: "View models available to the tenant.", DefaultRoles: []string{BuiltInRoleAdmin}},
			{Action: ActionWrite, LabelKey: "Manage tenant models", DescriptionKey: "List, hide or delist models and authorize supplying compute centers.", DefaultRoles: []string{BuiltInRoleAdmin}},
		},
	})
	RegisterResource(ResourceDefinition{
		Resource: ResourceTenantPricing,
		LabelKey: "Tenant pricing",
		Actions: []ActionDefinition{
			{Action: ActionRead, LabelKey: "View tenant pricing", DescriptionKey: "View prices offered by the tenant.", DefaultRoles: []string{BuiltInRoleAdmin}},
			{Action: ActionWrite, LabelKey: "Edit tenant pricing", DescriptionKey: "Configure prices offered by the tenant.", DefaultRoles: []string{BuiltInRoleAdmin}},
		},
	})
	RegisterResource(ResourceDefinition{
		Resource: ResourceTenantUser,
		LabelKey: "Tenant users",
		Actions: []ActionDefinition{
			{Action: ActionRead, LabelKey: "View tenant users", DescriptionKey: "View users, balances and records in the tenant.", DefaultRoles: []string{BuiltInRoleAdmin}},
		},
	})
	RegisterResource(ResourceDefinition{
		Resource: ResourceTenantRedemption,
		LabelKey: "Tenant redemptions",
		Actions: []ActionDefinition{
			{Action: ActionRead, LabelKey: "View tenant redemptions", DescriptionKey: "View redemption codes and redemption records in the tenant.", DefaultRoles: []string{BuiltInRoleAdmin}},
			{Action: ActionWrite, LabelKey: "Manage tenant redemptions", DescriptionKey: "Create prepaid redemption orders and invalidate unused codes in the tenant.", DefaultRoles: []string{BuiltInRoleAdmin}},
		},
	})
	RegisterResource(ResourceDefinition{
		Resource: ResourceTenantReport,
		LabelKey: "Tenant reports",
		Actions: []ActionDefinition{
			{Action: ActionRead, LabelKey: "View tenant reports", DescriptionKey: "View distribution and settlement reports for the tenant.", DefaultRoles: []string{BuiltInRoleAdmin}},
		},
	})
}
