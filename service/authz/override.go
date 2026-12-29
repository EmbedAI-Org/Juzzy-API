package authz

import (
	"fmt"
	"sort"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/casbin/casbin/v2"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type overridePolicy struct {
	Resource string
	Action   string
	Effect   string
}

func overrideSubject(tenantID int64, userID int) string {
	if tenantID > 0 {
		return TenantUserSubject(tenantID, userID)
	}
	return UserSubject(userID)
}

func SetUserPermissions(tenantID int64, userID int, permissions PermissionsMap) error {
	e := currentEnforcer()
	if e == nil {
		return fmt.Errorf("authz enforcer is not initialized")
	}
	scope := TenantPolicyScope(tenantID)
	subject := overrideSubject(tenantID, userID)
	for resource, actions := range permissions {
		if !isKnownResource(resource) {
			continue
		}
		if _, err := e.RemoveFilteredPolicy(0, scope, subject, resource); err != nil {
			return err
		}
		for _, policy := range userOverridePolicies(e, nil, tenantID, userID, resource, actions) {
			if _, err := e.AddPolicy(scope, subject, policy.Resource, policy.Action, policy.Effect); err != nil {
				return err
			}
		}
	}
	return nil
}

func SetUserPermissionsInTx(tx *gorm.DB, tenantID int64, userID int, permissions PermissionsMap) error {
	e := currentEnforcer()
	if e == nil {
		return fmt.Errorf("authz enforcer is not initialized")
	}
	scope := TenantPolicyScope(tenantID)
	subject := overrideSubject(tenantID, userID)
	for resource, actions := range permissions {
		if !isKnownResource(resource) {
			continue
		}
		if err := tx.Where("ptype = ? AND v0 = ? AND v1 = ? AND v2 = ?", "p", scope, subject, resource).Delete(&model.CasbinRule{}).Error; err != nil {
			return err
		}
		policies := userOverridePolicies(e, tx, tenantID, userID, resource, actions)
		if len(policies) == 0 {
			continue
		}
		rules := make([]model.CasbinRule, 0, len(policies))
		for _, policy := range policies {
			rules = append(rules, newRule("p", []string{scope, subject, policy.Resource, policy.Action, policy.Effect}))
		}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&rules).Error; err != nil {
			return err
		}
	}
	return nil
}

func ClearUserPermissions(tenantID int64, userID int) error {
	e := currentEnforcer()
	if e == nil {
		return fmt.Errorf("authz enforcer is not initialized")
	}
	scope := TenantPolicyScope(tenantID)
	subject := overrideSubject(tenantID, userID)
	for _, resource := range registry {
		if _, err := e.RemoveFilteredPolicy(0, scope, subject, resource.Resource); err != nil {
			return err
		}
	}
	return nil
}

func ClearUserPermissionsInTx(tx *gorm.DB, tenantID int64, userID int) error {
	scope := TenantPolicyScope(tenantID)
	subject := overrideSubject(tenantID, userID)
	for _, resource := range registry {
		if err := tx.Where("ptype = ? AND v0 = ? AND v1 = ? AND v2 = ?", "p", scope, subject, resource.Resource).Delete(&model.CasbinRule{}).Error; err != nil {
			return err
		}
	}
	return nil
}

func ClearUserAuthorization(tenantID int64, userID int) error {
	return ClearUserPermissions(tenantID, userID)
}

func ClearUserAuthorizationInTx(tx *gorm.DB, tenantID int64, userID int) error {
	return ClearUserPermissionsInTx(tx, tenantID, userID)
}

// ExplicitUserPermissions returns the effective permission matrix for the
// managed role plus any per-user overrides in the tenant.
func ExplicitUserPermissions(tenantID int64, userID int) PermissionsMap {
	return Capabilities(tenantID, userID, common.RoleAdminUser)
}

// ExplicitUserOverrides returns only the per-user override entries.
func ExplicitUserOverrides(tenantID int64, userID int) PermissionsMap {
	e := currentEnforcer()
	if e == nil {
		return PermissionsMap{}
	}
	scope := TenantPolicyScope(tenantID)
	subject := overrideSubject(tenantID, userID)
	result := PermissionsMap{}
	for _, resource := range registry {
		policies, err := e.GetFilteredPolicy(0, scope, subject, resource.Resource)
		if err != nil {
			return PermissionsMap{}
		}
		actions := make(map[string]bool, len(policies))
		for _, policy := range policies {
			if len(policy) >= 5 && isKnownPermission(Permission{Resource: policy[2], Action: policy[3]}) {
				effect := policyEffect(policy)
				if effect == EffectAllow || effect == EffectDeny {
					actions[policy[3]] = effect == EffectAllow
				}
			}
		}
		if len(actions) > 0 {
			result[resource.Resource] = actions
		}
	}
	return result
}

// userRoleBaselineAllows reports whether the user's role baseline (system
// managed role plus tenant member role) grants the permission without any
// per-user override. Overrides are stored only when they change that baseline.
func userRoleBaselineAllows(e *casbin.SyncedEnforcer, tx *gorm.DB, tenantID int64, userID int, permission Permission) bool {
	scope := TenantPolicyScope(tenantID)
	baseline := roleBaselineAllows(e, scope, RoleSubject(managedRoleKey), permission)
	if tenantID <= 0 || userID <= 0 {
		return baseline
	}
	db := tx
	if db == nil {
		db = model.DB
	}
	memberRole := lookupTenantMemberRole(db, tenantID, userID)
	switch memberRole {
	case "":
		return baseline
	case BuiltInRoleOwner:
		if effect, ok := explicitSubjectEffect(e, scope, TenantRoleSubject(tenantID, memberRole), permission); ok {
			return effect == EffectAllow
		}
		return baseline || ownerBaselineAllows(permission)
	default:
		if effect, ok := explicitSubjectEffect(e, scope, TenantRoleSubject(tenantID, memberRole), permission); ok {
			return effect == EffectAllow
		}
		return baseline
	}
}

// userOverridePolicies returns the override entries that differ from the
// user's effective role baseline; entries matching the baseline are omitted.
func userOverridePolicies(e *casbin.SyncedEnforcer, tx *gorm.DB, tenantID int64, userID int, resource string, actions map[string]bool) []overridePolicy {
	overrides := make([]overridePolicy, 0, len(actions))
	for _, action := range catalogActions(resource) {
		desired, ok := actions[action.Action]
		if !ok {
			continue
		}
		permission := Permission{Resource: resource, Action: action.Action}
		if desired == userRoleBaselineAllows(e, tx, tenantID, userID, permission) {
			continue
		}
		effect := EffectDeny
		if desired {
			effect = EffectAllow
		}
		overrides = append(overrides, overridePolicy{
			Resource: resource,
			Action:   action.Action,
			Effect:   effect,
		})
	}
	sort.Slice(overrides, func(i, j int) bool {
		return overrides[i].Action < overrides[j].Action
	})
	return overrides
}
