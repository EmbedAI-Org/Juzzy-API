package model

import (
	"fmt"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupPricePolicyTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	prevDB := DB
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&ModelTokenPricePolicy{}, &SystemTask{}, &Option{}, &TenantModelPricing{}))
	DB = db
	t.Cleanup(func() { DB = prevDB })
	return db
}

func TestPriceBoundValidation(t *testing.T) {
	setupPricePolicyTestDB(t)

	cases := []struct {
		name    string
		min     string
		max     string
		wantErr bool
	}{
		{"normalized", "0.1", "0.100", false},
		{"equal bounds allowed", "1.5", "1.5", false},
		{"free when min zero", "0", "0", false},
		{"negative rejected", "-0.1", "1", true},
		{"non finite rejected", "NaN", "1", true},
		{"min greater than max", "2", "1", true},
		{"more than six decimals", "0.0000001", "1", true},
		{"empty rejected", "", "1", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			minPrice, maxPrice, err := ValidatePriceBound("m1", PriceItemPrompt, tc.min, tc.max)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Len(t, minPrice, len("0.000000"))
			assert.Len(t, maxPrice, len("0.000000"))
		})
	}

	_, err := ReplaceModelTokenPricePolicies("m1", []ModelTokenPricePolicyInput{
		{PriceItem: PriceItemPrompt, MinPrice: "10", MaxPrice: "20", Status: ModelTokenPricePolicyActive},
		{PriceItem: PriceItemCompletion, MinPrice: "0", MaxPrice: "100", Status: ModelTokenPricePolicyActive},
	})
	require.NoError(t, err)

	// Equal to bounds and inside bounds pass.
	version, err := ValidateModelPriceBounds("m1", map[string]PriceItemBounds{
		PriceItemPrompt:     {Min: "10", Max: "10"},
		PriceItemCompletion: {Min: "0", Max: "100"},
	})
	require.NoError(t, err)
	assert.NotEmpty(t, version)

	// Out of bounds on either side fails.
	_, err = ValidateModelPriceBounds("m1", map[string]PriceItemBounds{
		PriceItemPrompt:     {Min: "9.999999", Max: "10"},
		PriceItemCompletion: {Min: "0", Max: "100"},
	})
	require.ErrorIs(t, err, ErrModelPricePolicyOutOfBounds)
	_, err = ValidateModelPriceBounds("m1", map[string]PriceItemBounds{
		PriceItemPrompt:     {Min: "10", Max: "10"},
		PriceItemCompletion: {Min: "0", Max: "100.000001"},
	})
	require.ErrorIs(t, err, ErrModelPricePolicyOutOfBounds)

	// Missing bound for a reachable item fails.
	_, err = ValidateModelPriceBounds("m1", map[string]PriceItemBounds{
		PriceItemPrompt:    {Min: "10", Max: "10"},
		PriceItemCacheRead: {Min: "0", Max: "1"},
	})
	require.ErrorIs(t, err, ErrModelPricePolicyOutOfBounds)

	// Free price only permitted when min == 0. First adjust prompt policy min > 0.
	_, err = ValidateModelPriceBounds("m1", map[string]PriceItemBounds{
		PriceItemPrompt:     {Min: "0", Max: "0"},
		PriceItemCompletion: {Min: "0", Max: "100"},
	})
	require.ErrorIs(t, err, ErrModelPricePolicyOutOfBounds)
}

func TestPolicyFingerprintDeterministic(t *testing.T) {
	rows := []ModelTokenPricePolicy{
		{ModelName: "m1", PriceItem: "c", MinPrice: "0.1", MaxPrice: "0.10", Status: "active", RowVersion: 1},
		{ModelName: "m1", PriceItem: "p", MinPrice: "0.100", MaxPrice: "1.0", Status: "active", RowVersion: 2},
	}
	first := ModelTokenPricePolicyVersionFromRows("m1", rows)
	reordered := []ModelTokenPricePolicy{rows[1], rows[0]}
	second := ModelTokenPricePolicyVersionFromRows("m1", reordered)
	assert.Equal(t, first, second)

	sameNormalized := []ModelTokenPricePolicy{
		{ModelName: "m1", PriceItem: "c", MinPrice: "0.100000", MaxPrice: "0.100000", Status: "active", RowVersion: 1},
		{ModelName: "m1", PriceItem: "p", MinPrice: "0.100000", MaxPrice: "1.000000", Status: "active", RowVersion: 2},
	}
	assert.Equal(t, first, ModelTokenPricePolicyVersionFromRows("m1", sameNormalized))

	changedRowVersion := append([]ModelTokenPricePolicy(nil), rows...)
	changedRowVersion[0].RowVersion = 2
	assert.NotEqual(t, first, ModelTokenPricePolicyVersionFromRows("m1", changedRowVersion))

	changedBounds := append([]ModelTokenPricePolicy(nil), rows...)
	changedBounds[0].MaxPrice = "0.2"
	assert.NotEqual(t, first, ModelTokenPricePolicyVersionFromRows("m1", changedBounds))

	otherModel := ModelTokenPricePolicyVersionFromRows("m2", rows)
	assert.NotEqual(t, first, otherModel)
}
