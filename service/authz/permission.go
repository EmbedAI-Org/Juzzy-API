package authz

import (
	"strconv"

	"github.com/QuantumNous/new-api/model"
)

// Permission identifies a single action on a resource.
type Permission struct {
	Resource string
	Action   string
}

// PermissionsMap is a resource -> action -> allowed lookup.
type PermissionsMap map[string]map[string]bool

const (
	EffectAllow = "allow"
	EffectDeny  = "deny"

	// BuiltInRoleOwner is the tenant owner role stored in tenant_members.
	BuiltInRoleOwner = "owner"
)

// PlatformTenantScope is the tenant scope used for built-in role baseline
// policies when no platform tenant id has been loaded yet.
const PlatformTenantScope = "platform"

// UserSubject is the casbin subject string for a single user (legacy form).
func UserSubject(userID int) string {
	return "user:" + strconv.Itoa(userID)
}

// RoleSubject is the casbin subject string for a role.
func RoleSubject(roleKey string) string {
	return "role:" + roleKey
}

// TenantRoleSubject is the tenant-scoped casbin subject for a member role.
func TenantRoleSubject(tenantID int64, roleKey string) string {
	return "tenant:" + strconv.FormatInt(tenantID, 10) + ":role:" + roleKey
}

// TenantUserSubject is the tenant-scoped casbin subject for a user override.
func TenantUserSubject(tenantID int64, userID int) string {
	return "tenant:" + strconv.FormatInt(tenantID, 10) + ":user:" + strconv.Itoa(userID)
}

// TenantPolicyScope returns the tenant column value used in Casbin policies.
// A missing tenant defaults to the platform tenant for single-tenant callers.
func TenantPolicyScope(tenantID int64) string {
	if tenantID <= 0 {
		tenantID = model.GetPlatformTenantId()
	}
	if tenantID <= 0 {
		return PlatformTenantScope
	}
	return strconv.FormatInt(tenantID, 10)
}
