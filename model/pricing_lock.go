package model

import (
	"sort"
	"strings"

	"gorm.io/gorm"
)

// lockModelPricingMutationRowsTx serializes token price boundary and saved
// model price mutations for the given models. Every writer locks the same rows
// in a fixed order: platform pricing options, token price policies, then
// tenant model pricing rows. Callers must run inside a transaction.
// lockAllPricingMutationRowsTx serializes global pricing-input mutations
// (group ratios, plugin registry state) with every pricing, policy, tenant
// price and source mutation. It locks the shared pricing option rows first and
// then every token price policy and tenant model pricing row in the same fixed
// order as lockModelPricingMutationRowsTx.
func lockAllPricingMutationRowsTx(tx *gorm.DB) error {
	if tx == nil {
		return nil
	}
	if tx.Migrator().HasTable(&Option{}) {
		keyCol := optionKeyColWithDB(tx)
		var options []Option
		if err := lockForUpdate(tx).
			Where(keyCol+" IN ?", modelPricingOptionKeys).
			Order(keyCol + " ASC").
			Find(&options).Error; err != nil {
			return err
		}
	}
	if tx.Migrator().HasTable(&ModelTokenPricePolicy{}) {
		var policies []ModelTokenPricePolicy
		if err := lockForUpdate(tx).
			Order("model_name ASC, id ASC").
			Find(&policies).Error; err != nil {
			return err
		}
	}
	if tx.Migrator().HasTable(&TenantModelPricing{}) {
		var rows []TenantModelPricing
		if err := lockForUpdate(tx).
			Order("model_name ASC, id ASC").
			Find(&rows).Error; err != nil {
			return err
		}
	}
	return nil
}

func lockModelPricingMutationRowsTx(tx *gorm.DB, modelNames ...string) error {
	if tx == nil {
		return nil
	}
	seen := make(map[string]struct{}, len(modelNames))
	names := make([]string, 0, len(modelNames))
	for _, name := range modelNames {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		names = append(names, name)
	}
	if len(names) == 0 {
		return nil
	}
	sort.Strings(names)
	if tx.Migrator().HasTable(&Option{}) {
		keyCol := optionKeyColWithDB(tx)
		var options []Option
		if err := lockForUpdate(tx).
			Where(keyCol+" IN ?", modelPricingOptionKeys).
			Order(keyCol + " ASC").
			Find(&options).Error; err != nil {
			return err
		}
	}
	if tx.Migrator().HasTable(&ModelTokenPricePolicy{}) {
		var policies []ModelTokenPricePolicy
		if err := lockForUpdate(tx).
			Where("model_name IN ?", names).
			Order("model_name ASC, id ASC").
			Find(&policies).Error; err != nil {
			return err
		}
	}
	if tx.Migrator().HasTable(&TenantModelPricing{}) {
		var rows []TenantModelPricing
		if err := lockForUpdate(tx).
			Where("model_name IN ?", names).
			Order("model_name ASC, id ASC").
			Find(&rows).Error; err != nil {
			return err
		}
	}
	return nil
}
