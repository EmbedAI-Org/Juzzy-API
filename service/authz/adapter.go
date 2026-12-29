package authz

import (
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	casbinmodel "github.com/casbin/casbin/v2/model"
	"github.com/casbin/casbin/v2/persist"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Policy columns: V0=tenant, V1=subject, V2=resource, V3=action, V4=effect,
// V5=unsupported legacy scope marker ("all" is tolerated).
type gormAdapter struct {
	db *gorm.DB
}

func newGormAdapter(db *gorm.DB) *gormAdapter {
	return &gormAdapter{db: db}
}

func (a *gormAdapter) LoadPolicy(m casbinmodel.Model) error {
	var rules []model.CasbinRule
	if err := a.db.Order("id asc").Find(&rules).Error; err != nil {
		return err
	}
	for _, rule := range rules {
		if rule.Ptype != "p" {
			// This model has no role-inheritance or other policy sections.
			continue
		}
		scope, subject, resource, action, effect, legacyScope := rule.V0, rule.V1, rule.V2, rule.V3, rule.V4, rule.V5
		if strings.HasPrefix(rule.V0, "role:") || strings.HasPrefix(rule.V0, "user:") {
			// Slave nodes may load legacy rows before the master migrates them.
			// Interpret them in memory using the pre-tenant column layout.
			scope = TenantPolicyScope(model.GetPlatformTenantId())
			subject, resource, action = rule.V0, rule.V1, rule.V2
			effect = rule.V3
			legacyScope = ""
			if rule.V4 != "" && rule.V4 != "all" {
				legacyScope = rule.V4
			}
			if rule.V5 != "" {
				legacyScope = rule.V5
			}
		}
		if scope == "" || subject == "" || resource == "" || action == "" {
			return fmt.Errorf("authorization policy %d is missing a tenant, subject, resource or action", rule.Id)
		}
		if effect == "" {
			effect = EffectAllow
		}
		if effect != EffectAllow && effect != EffectDeny {
			return fmt.Errorf("authorization policy %d has an invalid effect", rule.Id)
		}
		if legacyScope != "" && legacyScope != "all" {
			// The current model cannot enforce legacy own/other scopes. Keep
			// the stored rule for review and deny this permission in memory.
			effect = EffectDeny
			common.SysLog(common.LogText("authorization policy %d has an unsupported legacy scope; loaded as deny; review the stored policy before granting access", rule.Id))
		}
		if err := persist.LoadPolicyArray([]string{rule.Ptype, scope, subject, resource, action, effect}, m); err != nil {
			return err
		}
	}
	return nil
}

func (a *gormAdapter) SavePolicy(m casbinmodel.Model) error {
	return a.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("1 = 1").Delete(&model.CasbinRule{}).Error; err != nil {
			return err
		}
		rules := make([]model.CasbinRule, 0)
		for ptype, ast := range m["p"] {
			for _, policy := range ast.Policy {
				rules = append(rules, newRule(ptype, policy))
			}
		}
		for ptype, ast := range m["g"] {
			for _, policy := range ast.Policy {
				rules = append(rules, newRule(ptype, policy))
			}
		}
		if len(rules) == 0 {
			return nil
		}
		return tx.Create(&rules).Error
	})
}

func (a *gormAdapter) AddPolicy(_ string, ptype string, rule []string) error {
	if ptype == "p" && len(rule) < 5 {
		return fmt.Errorf("authorization policy requires tenant, subject, resource, action and effect")
	}
	casbinRule := newRule(ptype, rule)
	var count int64
	if err := a.ruleQuery(a.db.Model(&model.CasbinRule{}), ptype, rule).Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	return a.db.Clauses(clause.OnConflict{DoNothing: true}).Create(&casbinRule).Error
}

func (a *gormAdapter) RemovePolicy(_ string, ptype string, rule []string) error {
	return a.ruleQuery(a.db, ptype, rule).Delete(&model.CasbinRule{}).Error
}

func (a *gormAdapter) RemoveFilteredPolicy(_ string, ptype string, fieldIndex int, fieldValues ...string) error {
	query := a.db.Where("ptype = ?", ptype)
	for i, value := range fieldValues {
		if value == "" {
			continue
		}
		query = query.Where("v"+string(rune('0'+fieldIndex+i))+" = ?", value)
	}
	return query.Delete(&model.CasbinRule{}).Error
}

func (a *gormAdapter) ruleQuery(query *gorm.DB, ptype string, rule []string) *gorm.DB {
	query = query.Where("ptype = ?", ptype)
	for idx := range 6 {
		value := ""
		if idx < len(rule) {
			value = rule[idx]
		}
		query = query.Where("v"+string(rune('0'+idx))+" = ?", value)
	}
	return query
}

func newRule(ptype string, policy []string) model.CasbinRule {
	rule := model.CasbinRule{Ptype: ptype}
	values := []*string{&rule.V0, &rule.V1, &rule.V2, &rule.V3, &rule.V4, &rule.V5}
	for idx, value := range policy {
		if idx >= len(values) {
			break
		}
		*values[idx] = value
	}
	return rule
}

// migrateLegacyCasbinRules converts pre-tenant policies (V0=subject,
// V1=resource, V2=action, V3=effect, V4/V5=legacy scope) into the tenant-first
// layout. It is idempotent and only runs for p rows whose V0 is still a
// subject identifier.
func migrateLegacyCasbinRules(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var rows []model.CasbinRule
		if err := tx.Where("ptype = ? AND (v0 LIKE ? OR v0 LIKE ?)", "p", "role:%", "user:%").Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		scope := TenantPolicyScope(model.GetPlatformTenantId())
		migrated := make([]model.CasbinRule, 0, len(rows))
		ids := make([]uint, 0, len(rows))
		for _, row := range rows {
			effect := row.V3
			if effect == "" {
				effect = EffectAllow
			}
			legacyScope := ""
			if row.V4 != "" && row.V4 != "all" {
				legacyScope = row.V4
			}
			if row.V5 != "" {
				legacyScope = row.V5
			}
			rule := model.CasbinRule{
				Ptype: "p",
				V0:    scope,
				V1:    row.V0,
				V2:    row.V1,
				V3:    row.V2,
				V4:    effect,
				V5:    strings.TrimSpace(legacyScope),
			}
			migrated = append(migrated, rule)
			ids = append(ids, row.Id)
		}
		if err := tx.Where("id IN ?", ids).Delete(&model.CasbinRule{}).Error; err != nil {
			return err
		}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&migrated).Error; err != nil {
			return err
		}
		return nil
	})
}
