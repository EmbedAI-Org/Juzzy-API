package controller

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

// ownerTenantScope returns the resolved entry tenant when the authenticated
// caller is the owner member of that tenant. The tenant id comes only from the
// request's entry resolver and is confirmed against tenant membership; query
// parameters can never widen the scope. Administrators and root keep their
// existing self/global behavior.
func ownerTenantScope(c *gin.Context) (int64, bool) {
	if c.GetInt("role") >= common.RoleAdminUser {
		return 0, false
	}
	tenantID := middleware.EntryTenantID(c)
	if tenantID <= 0 {
		return 0, false
	}
	userID := c.GetInt("id")
	if userID <= 0 || !model.IsTenantOwner(tenantID, userID) {
		return 0, false
	}
	return tenantID, true
}
