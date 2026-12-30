package router

import (
	"net/http"

	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
)

// registerTenantRevenueReportRoutes mounts the tenant-scoped transaction
// ledger report endpoints. Callers only ever see their own authorized scope;
// the scope is resolved from the tenant console session, never from query
// parameters.
func registerTenantRevenueReportRoutes(tenant *gin.RouterGroup) {
	handlePermissionRoute(tenant, http.MethodGet, "/reports/ledger", authz.TenantReportRead, controller.GetTenantRevenueReport)
	handlePermissionRoute(tenant, http.MethodGet, "/reports/export", authz.TenantReportRead, controller.ExportTenantRevenueReport)
}

// registerRevenueAdminRoutes mounts the Root-only all-tenant transaction
// ledger report endpoints.
func registerRevenueAdminRoutes(apiRouter *gin.RouterGroup) {
	admin := apiRouter.Group("/admin/revenue")
	admin.Use(middleware.DisableCache(), middleware.RootAuth())
	{
		admin.GET("/reports", controller.AdminGetRevenueReport)
		admin.GET("/reports/export", controller.AdminExportRevenueReport)
	}
}
