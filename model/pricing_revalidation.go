package model

import (
	"sort"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// RevalidateAllPricingInputsTx re-runs every saved price configuration against
// the active Token price policies and re-checks the distributor cross-source
// unified sale price for every published distributor model. It is used when a
// global pricing input (group ratios, plugin registry/usage schema or channel
// routing) changes outside a single model-pricing mutation.
func RevalidateAllPricingInputsTx(tx *gorm.DB) error {
	if tx == nil {
		tx = DB
	}
	if tx == nil {
		return nil
	}
	if err := ValidateAllSavedPricingAgainstTokenPoliciesTx(tx); err != nil {
		return err
	}
	return RevalidateDistributorUnifiedSalePriceTx(tx)
}

func normalizePricingRevalidationModels(modelNames []string) []string {
	seen := make(map[string]struct{}, len(modelNames))
	names := make([]string, 0, len(modelNames))
	for _, raw := range modelNames {
		name := strings.TrimSpace(raw)
		if name == "" {
			continue
		}
		if _, exists := seen[name]; exists {
			continue
		}
		seen[name] = struct{}{}
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// RevalidatePricingForModelsTx revalidates the saved price configurations of
// the given models against active Token price policies and re-checks the
// distributor unified sale price for those models. Callers run it inside the
// same transaction as a channel model-mapping or models list change so a
// conflicting change is rejected before commit.
func RevalidatePricingForModelsTx(tx *gorm.DB, modelNames []string) error {
	names := normalizePricingRevalidationModels(modelNames)
	if len(names) == 0 {
		return nil
	}
	if tx == nil {
		tx = DB
	}
	if tx == nil {
		return nil
	}
	if err := lockModelPricingMutationRowsTx(tx, names...); err != nil {
		return err
	}
	if tx.Migrator().HasTable(&ModelTokenPricePolicy{}) {
		var constrained []string
		if err := tx.Model(&ModelTokenPricePolicy{}).
			Where("model_name IN ?", names).
			Distinct("model_name").
			Pluck("model_name", &constrained).Error; err != nil {
			return err
		}
		sort.Strings(constrained)
		for _, name := range constrained {
			if err := validateModelTokenPricePoliciesAgainstSavedPrices(tx, name, false); err != nil {
				return err
			}
		}
	}
	return RevalidateDistributorUnifiedSalePriceTx(tx, names...)
}

// ChannelPricingRelevantModels returns the model names whose pricing may be
// affected by a channel's served models and model mapping (`from` and `to`).
func ChannelPricingRelevantModels(models string, modelMapping *string) []string {
	names := make([]string, 0, 8)
	for _, part := range strings.Split(models, ",") {
		if name := strings.TrimSpace(part); name != "" {
			names = append(names, name)
		}
	}
	if modelMapping != nil && strings.TrimSpace(*modelMapping) != "" {
		var mapping map[string]string
		if err := common.UnmarshalJsonStr(*modelMapping, &mapping); err == nil {
			for from, to := range mapping {
				if name := strings.TrimSpace(from); name != "" {
					names = append(names, name)
				}
				if name := strings.TrimSpace(to); name != "" {
					names = append(names, name)
				}
			}
		}
	}
	return normalizePricingRevalidationModels(names)
}
