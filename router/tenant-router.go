package router

import (
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/gin-gonic/gin"
)

// registerTenantAdminRoutes mounts the Root-only tenant lifecycle API.
func registerTenantAdminRoutes(apiRouter *gin.RouterGroup) {
	admin := apiRouter.Group("/admin/tenants")
	admin.Use(middleware.RootAuth())
	{
		admin.GET("", controller.ListTenants)
		admin.POST("", controller.CreateTenant)
		admin.GET("/:id", controller.GetTenant)
		admin.PUT("/:id", controller.UpdateTenant)
		admin.GET("/:id/brand", controller.GetPlatformTenantBrand)
		admin.PUT("/:id/brand", controller.UpdatePlatformTenantBrand)
		admin.POST("/:id/disable", controller.DisableTenant)
		admin.POST("/:id/enable", controller.EnableTenant)
		admin.POST("/:id/soft-delete", controller.SoftDeleteTenant)
		admin.POST("/:id/domains", controller.BindTenantDomain)
		admin.POST("/:id/domains/:domainId/verify/begin", controller.BeginTenantDomainVerification)
		admin.POST("/:id/domains/:domainId/verify/confirm", controller.ConfirmTenantDomainVerification)
		admin.POST("/:id/domains/release", controller.ReleaseTenantDomain)
		admin.POST("/:id/domains/transfer", controller.TransferTenantDomain)
		admin.POST("/:id/owners", controller.CreateTenantOwner)
		admin.POST("/:id/settlement-rule", controller.UpsertTenantDefaultSettlementRule)
		admin.GET("/:id/settlement-rules", controller.AdminListTenantSettlementRules)
		admin.GET("/:id/settlement-rules/options", controller.AdminGetSettlementRuleOptions)
		admin.PUT("/:id/settlement-rules/default", controller.UpsertTenantDefaultSettlementRule)
		admin.POST("/:id/settlement-rules/exclusive", controller.AdminPublishExclusiveSettlementRule)
		admin.POST("/:id/settlement-rules/exclusive/:scopeId/disable", controller.AdminDisableExclusiveSettlementRule)
		admin.DELETE("/:id/members/:userId", controller.RemoveTenantOwner)
		admin.GET("/:id/models", controller.AdminGetTenantModels)
		admin.PUT("/:id/models/:modelName", controller.AdminUpdateTenantModel)
		admin.POST("/:id/models/:modelName/sources/:providerTenantId", controller.AdminUpsertTenantModelSource)
		admin.DELETE("/:id/models/:modelName/sources/:providerTenantId", controller.AdminDeleteTenantModelSource)
		admin.GET("/:id/pricing", controller.AdminGetTenantPricing)
		admin.PUT("/:id/pricing", controller.AdminUpdateTenantPricing)
	}
}
