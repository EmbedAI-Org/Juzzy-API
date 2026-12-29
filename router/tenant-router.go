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
		admin.POST("/:id/owner-invitation", controller.CreateTenantOwnerInvitation)
		admin.POST("/:id/owner-invitation/revoke", controller.RevokeTenantOwnerInvitation)
		admin.POST("/:id/owner-invitation/reissue", controller.ReissueTenantOwnerInvitation)
		admin.POST("/:id/settlement-rule", controller.UpsertTenantDefaultSettlementRule)
		admin.POST("/:id/members", controller.AssignTenantOwner)
		admin.DELETE("/:id/members/:userId", controller.RemoveTenantOwner)
	}
}
