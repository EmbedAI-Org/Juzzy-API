package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTenantModelPricingFourModeMatrix(t *testing.T) {
	setupBatchPolicyTestDB(t)

	// 1. Token ratio mode (only p & c bounds configured).
	_, err := ReplaceModelTokenPricePolicies("ratio-model", []ModelTokenPricePolicyInput{
		{PriceItem: PriceItemPrompt, MinPrice: "1", MaxPrice: "10", Status: ModelTokenPricePolicyActive},
		{PriceItem: PriceItemCompletion, MinPrice: "2", MaxPrice: "20", Status: ModelTokenPricePolicyActive},
	})
	require.NoError(t, err)
	row, err := UpsertTenantModelPricing(2, "ratio-model", `{"ModelRatio":1,"CompletionRatio":2}`, "", "")
	require.NoError(t, err)
	assert.NotEmpty(t, row.ConstraintVersion)

	// 2. Simple linear expression mode (p, c, cr).
	_, err = ReplaceModelTokenPricePolicies("simple-expr-model", []ModelTokenPricePolicyInput{
		{PriceItem: PriceItemPrompt, MinPrice: "1", MaxPrice: "10", Status: ModelTokenPricePolicyActive},
		{PriceItem: PriceItemCompletion, MinPrice: "2", MaxPrice: "20", Status: ModelTokenPricePolicyActive},
		{PriceItem: PriceItemCacheRead, MinPrice: "0.1", MaxPrice: "5", Status: ModelTokenPricePolicyActive},
	})
	require.NoError(t, err)
	_, err = UpsertTenantModelPricing(2, "simple-expr-model", `{"billing_setting.billing_mode":"tiered_expr","billing_setting.billing_expr":"tier(\"default\", p * 2 + c * 8 + cr * 1)"}`, "", "")
	require.NoError(t, err)

	// 3. Complex multi-tier expression mode: all branches validated against bounds.
	_, err = ReplaceModelTokenPricePolicies("complex-expr-model", []ModelTokenPricePolicyInput{
		{PriceItem: PriceItemPrompt, MinPrice: "1", MaxPrice: "5", Status: ModelTokenPricePolicyActive},
		{PriceItem: PriceItemCompletion, MinPrice: "2", MaxPrice: "10", Status: ModelTokenPricePolicyActive},
	})
	require.NoError(t, err)

	// Long branch completion price 11.25 exceeds max 10 -> MUST be rejected.
	_, err = UpsertTenantModelPricing(2, "complex-expr-model", `{"billing_setting.billing_mode":"tiered_expr","billing_setting.billing_expr":"p <= 200000 ? tier(\"standard\", p * 1.5 + c * 7.5) : tier(\"long\", p * 3 + c * 11.25)"}`, "", "")
	require.ErrorIs(t, err, ErrModelPricePolicyOutOfBounds)

	// All branches within bounds -> succeeds and preserves full expression.
	validComplex := `{"billing_setting.billing_mode":"tiered_expr","billing_setting.billing_expr":"p <= 200000 ? tier(\"standard\", p * 1.5 + c * 7.5) : tier(\"long\", p * 3 + c * 9.5)"}`
	complexRow, err := UpsertTenantModelPricing(2, "complex-expr-model", validComplex, "", "")
	require.NoError(t, err)
	assert.Contains(t, complexRow.PriceSnapshot, `tier(\"long\"`)

	// Invalid expression syntax -> rejected.
	_, err = UpsertTenantModelPricing(2, "complex-expr-model", `{"billing_setting.billing_mode":"tiered_expr","billing_setting.billing_expr":"p <= ??? bad syntax"}`, "", "")
	require.Error(t, err)

	// 4. Per-call CNY pricing (ModelPrice): exempt from token bounds, rejects negative price.
	perCallRow, err := UpsertTenantModelPricing(2, "per-call-model", `{"ModelPrice":0.05}`, "", "")
	require.NoError(t, err)
	assert.Contains(t, perCallRow.PriceSnapshot, `"ModelPrice":0.05`)

	_, err = UpsertTenantModelPricing(2, "per-call-model", `{"ModelPrice":-1}`, "", "")
	require.Error(t, err)
}
