package authz

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
)

// tenantMemberRole resolves a user's role inside one tenant. Tests may replace
// it to avoid a database.
var tenantMemberRole = func(tenantID int64, userID int) string {
	return lookupTenantMemberRole(model.DB, tenantID, userID)
}

func lookupTenantMemberRole(db *gorm.DB, tenantID int64, userID int) string {
	if tenantID <= 0 || userID <= 0 || db == nil {
		return ""
	}
	var member model.TenantMember
	if err := db.Where("tenant_id = ? AND user_id = ?", tenantID, userID).First(&member).Error; err != nil {
		return ""
	}
	return member.Role
}

// resolveSubjectRoles returns the role keys assigned to a subject for a
// tenant. The system role supplies the global root/admin baselines while
// tenant_members supplies the tenant-scoped member role.
var resolveSubjectRoles = func(tenantID int64, userID int, systemRole int) []string {
	roles := make([]string, 0, 2)
	switch {
	case systemRole >= common.RoleRootUser:
		roles = append(roles, BuiltInRoleRoot)
	case systemRole >= common.RoleAdminUser:
		roles = append(roles, BuiltInRoleAdmin)
	}
	if tenantID > 0 && userID > 0 {
		if memberRole := tenantMemberRole(tenantID, userID); memberRole != "" {
			roles = append(roles, memberRole)
		}
	}
	return roles
}

// managedRoleKey is the role whose baseline per-user overrides are expressed
// relative to.
const managedRoleKey = BuiltInRoleAdmin
