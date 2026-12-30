package model

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDistributorUnifiedPriceRevalidatesOnTenantPriceChange(t *testing.T) {
	f := setupPhase05ModelTest(t)
	require.NoError(t, f.db.AutoMigrate(&ModelTokenPricePolicy{}))
	modelName := "shared-continuous"
	addPhase05PublicModel(t, modelName, 1)
	require.NoError(t, f.db.Create(&Option{Key: "ModelRatio", Value: fmt.Sprintf(`{%q:1}`, modelName)}).Error)
	require.NoError(t, f.db.Create(&Option{Key: "ModelPrice", Value: `{}`}).Error)
	seedRevalidationPolicies(t, modelName, "1000")

	for _, center := range []*Tenant{f.center, f.center2} {
		require.NoError(t, f.db.Create(&TenantModelSource{
			TenantId: f.dist.Id, ModelName: modelName, ProviderTenantId: center.Id, Status: TenantModelSourceActive,
		}).Error)
		addPhase05Rule(t, f.dist.Id, &center.Id, &modelName)
	}
	_, err := UpsertTenantModel(f.dist.Id, modelName, TenantModelInput{Status: TenantModelStatusListed}, true)
	require.NoError(t, err)

	// A center override that breaks the shared price must be rejected in the
	// same transaction while the distributor model is published.
	_, err = UpsertTenantModelPricing(f.center.Id, modelName, `{"ModelRatio":2}`, "", "")
	require.ErrorIs(t, err, ErrTenantUnifiedSalePriceRequired)
	var centerRow TenantModelPricing
	require.Error(t, f.db.Where("tenant_id = ? AND model_name = ?", f.center.Id, modelName).First(&centerRow).Error)

	// A distributor-level unified price unlocks independent center prices.
	_, err = UpsertTenantModelPricing(f.dist.Id, modelName, `{"ModelRatio":1}`, "", "")
	require.NoError(t, err)
	_, err = UpsertTenantModelPricing(f.center.Id, modelName, `{"ModelRatio":2}`, "", "")
	require.NoError(t, err)
}

func TestDistributorUnifiedPriceRejectsDifferentRatioComponents(t *testing.T) {
	for _, ratioKey := range []string{
		"CompletionRatio", "CacheRatio", "CreateCacheRatio",
		"ImageRatio", "AudioRatio", "AudioCompletionRatio",
	} {
		t.Run(ratioKey, func(t *testing.T) {
			f := setupPhase05ModelTest(t)
			require.NoError(t, f.db.AutoMigrate(&ModelTokenPricePolicy{}))
			modelName := "shared-continuous-ratio"
			addPhase05PublicModel(t, modelName, 1)
			require.NoError(t, f.db.Create(&Option{Key: "ModelRatio", Value: fmt.Sprintf(`{%q:1}`, modelName)}).Error)
			require.NoError(t, f.db.Create(&Option{Key: "ModelPrice", Value: `{}`}).Error)
			seedRevalidationPolicies(t, modelName, "1000")

			for _, center := range []*Tenant{f.center, f.center2} {
				require.NoError(t, f.db.Create(&TenantModelSource{
					TenantId: f.dist.Id, ModelName: modelName, ProviderTenantId: center.Id, Status: TenantModelSourceActive,
				}).Error)
				addPhase05Rule(t, f.dist.Id, &center.Id, &modelName)
			}
			_, err := UpsertTenantModel(f.dist.Id, modelName, TenantModelInput{Status: TenantModelStatusListed}, true)
			require.NoError(t, err)

			override := fmt.Sprintf(`{"ModelRatio":1,%q:2}`, ratioKey)
			_, err = UpsertTenantModelPricing(f.center.Id, modelName, override, "", "")
			require.ErrorIs(t, err, ErrTenantUnifiedSalePriceRequired)

			var centerRow TenantModelPricing
			require.Error(t, f.db.Where("tenant_id = ? AND model_name = ?", f.center.Id, modelName).First(&centerRow).Error)
		})
	}
}
