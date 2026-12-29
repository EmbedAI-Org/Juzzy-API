package router

import (
	"net/http"

	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
)

// registerTenantOwnerRoutes mounts the tenant console API. Only accounts that
// are tenant members with role "owner" in the entry tenant reach the dashboard
// handlers; pending-site invitation verification stays anonymous.
func registerTenantOwnerRoutes(apiRouter *gin.RouterGroup) {
	invitation := apiRouter.Group("/tenant/invitation")
	invitation.Use(middleware.PreAuthOriginGuard(), middleware.CriticalRateLimit(), middleware.DisableCache())
	{
		invitation.POST("/verify", controller.VerifyTenantOwnerInvitation)
		invitation.POST("/activate", controller.ActivateTenantOwnerInvitation)
	}

	tenant := apiRouter.Group("/tenant")
	tenant.Use(middleware.DisableCache(), middleware.TenantOwnerAuth())
	{
		handlePermissionRoute(tenant, http.MethodGet, "/brand", authz.TenantBrandRead, controller.GetTenantBrand)
		handlePermissionRoute(tenant, http.MethodPut, "/brand", authz.TenantBrandWrite, controller.UpdateTenantBrand)
		handlePermissionRoute(tenant, http.MethodGet, "/settings", authz.TenantSettingsRead, controller.GetTenantSettings)
		handlePermissionRoute(tenant, http.MethodPut, "/settings", authz.TenantSettingsWrite, controller.UpdateTenantSettings)
		handlePermissionRoute(tenant, http.MethodGet, "/models", authz.TenantModelRead, controller.GetTenantModels)
		handlePermissionRoute(tenant, http.MethodGet, "/pricing", authz.TenantPricingRead, controller.GetTenantPricing)
		handlePermissionRoute(tenant, http.MethodPut, "/pricing", authz.TenantPricingWrite, controller.UpdateTenantPricing)
		handlePermissionRoute(tenant, http.MethodGet, "/users", authz.TenantUserRead, controller.GetTenantUsers)
		handlePermissionRoute(tenant, http.MethodGet, "/redemptions", authz.TenantRedemptionRead, controller.GetTenantRedemptions)
		handlePermissionRoute(tenant, http.MethodPost, "/redemptions/prepaid-order", authz.TenantRedemptionWrite, controller.CreateTenantPrepaidOrder)
		handlePermissionRoute(tenant, http.MethodPost, "/redemptions/:id/invalidate", authz.TenantRedemptionWrite, controller.InvalidateTenantRedemption)
		handlePermissionRoute(tenant, http.MethodGet, "/reports", authz.TenantReportRead, controller.GetTenantReports)
		handlePermissionRoute(tenant, http.MethodGet, "/channels", authz.ChannelRead, controller.GetTenantChannels)
		handlePermissionRoute(tenant, http.MethodPost, "/channels", authz.ChannelWrite, controller.CreateTenantChannel)
	}
}
