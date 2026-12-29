package authz

import (
	"slices"

	"github.com/casbin/casbin/v2"
)

// Can reports whether the subject may perform the permission within tenantID.
// A superuser role short-circuits to allow. Otherwise a tenant-scoped per-user
// override wins, then the union of the subject's tenant role baselines applies.
func Can(tenantID int64, userID int, systemRole int, permission Permission) bool {
	scope := TenantPolicyScope(tenantID)
	roles := resolveSubjectRoles(tenantID, userID, systemRole)
	if len(roles) == 0 {
		return false
	}
	if slices.ContainsFunc(roles, isSuperuserRole) {
		return true
	}
	if !isKnownPermission(permission) {
		return false
	}

	e := currentEnforcer()
	if e == nil {
		return false
	}
	userSubject := UserSubject(userID)
	if tenantID > 0 {
		userSubject = TenantUserSubject(tenantID, userID)
	}
	if effect, ok := explicitSubjectEffect(e, scope, userSubject, permission); ok {
		return effect == EffectAllow
	}
	for _, role := range roles {
		if role == BuiltInRoleOwner {
			if effect, ok := explicitSubjectEffect(e, scope, TenantRoleSubject(tenantID, role), permission); ok {
				if effect == EffectDeny {
					return false
				}
				if effect == EffectAllow {
					return true
				}
			}
			if ownerBaselineAllows(permission) {
				return true
			}
			continue
		}
		if effect, ok := explicitSubjectEffect(e, scope, TenantRoleSubject(tenantID, role), permission); ok {
			if effect == EffectDeny {
				return false
			}
			if effect == EffectAllow {
				return true
			}
		}
		if roleBaselineAllows(e, scope, RoleSubject(role), permission) {
			return true
		}
	}
	return false
}

// Capabilities returns the full resource/action matrix the subject is allowed
// inside tenantID.
func Capabilities(tenantID int64, userID int, systemRole int) PermissionsMap {
	result := make(PermissionsMap, len(registry))
	for _, resource := range registry {
		actions := make(map[string]bool, len(resource.Actions))
		for _, action := range resource.Actions {
			actions[action.Action] = Can(tenantID, userID, systemRole, Permission{
				Resource: resource.Resource,
				Action:   action.Action,
			})
		}
		result[resource.Resource] = actions
	}
	return result
}

func roleBaselineAllows(e *casbin.SyncedEnforcer, scope string, subject string, permission Permission) bool {
	effect, ok := explicitSubjectEffect(e, scope, subject, permission)
	return ok && effect == EffectAllow
}

// ownerBaselineAllows grants a tenant owner the management baseline defined
// by the registry (the same actions an admin receives).
func ownerBaselineAllows(permission Permission) bool {
	for _, allowed := range PermissionsForRole(BuiltInRoleAdmin) {
		if allowed.Resource == permission.Resource && allowed.Action == permission.Action {
			return true
		}
	}
	return false
}

func explicitSubjectEffect(e *casbin.SyncedEnforcer, scope, subject string, permission Permission) (string, bool) {
	policies, err := e.GetFilteredPolicy(0, scope, subject, permission.Resource, permission.Action)
	if err != nil {
		return "", false
	}
	hasAllow := false
	for _, policy := range policies {
		switch policyEffect(policy) {
		case EffectDeny:
			return EffectDeny, true
		case EffectAllow:
			hasAllow = true
		}
	}
	if hasAllow {
		return EffectAllow, true
	}
	return "", false
}

func policyEffect(policy []string) string {
	// policy layout: [tenant, subject, resource, action, effect]
	if len(policy) < 5 || policy[4] == "" {
		return EffectAllow
	}
	return policy[4]
}
