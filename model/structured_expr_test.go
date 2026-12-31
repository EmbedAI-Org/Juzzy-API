package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStructuredTokenExprParseAndBuild(t *testing.T) {
	// 1. Simple tiered expression like Coria3.6: tier("default", p * 2 + c * 8 + cr * 1)
	parsed, ok := ParseStructuredTokenExpr(`tier("default", p * 2 + c * 8 + cr * 1)`)
	require.True(t, ok)
	assert.Equal(t, "default", parsed.TierName)
	assert.Equal(t, map[string]string{"p": "2", "c": "8", "cr": "1"}, parsed.Items)

	rebuilt, err := BuildStructuredTokenExpr(parsed, map[string]string{
		"p":  "2.500000",
		"c":  "8",
		"cr": "0.5",
	})
	require.NoError(t, err)
	assert.Equal(t, `tier("default", p * 2.5 + c * 8 + cr * 0.5)`, rebuilt)

	// 2. Complex conditional / multi-tier expression MUST NOT be parsed as editable.
	for _, complexExpr := range []string{
		`p <= 200000 ? tier("standard", p * 1.5 + c * 7.5) : tier("long", p * 3 + c * 11.25)`,
		`param("service_tier") == "fast" ? tier("fast", p * 4 + c * 20) : tier("normal", p * 2 + c * 10)`,
		`tier("fixed", fixed(0.05))`,
		`tier("default", p * 2 - c * 1)`,
	} {
		_, ok := ParseStructuredTokenExpr(complexExpr)
		assert.False(t, ok, "complex expression must remain read-only: %s", complexExpr)
	}

	// 3. ClassifyPricingKind distinguishes token_expr, token_ratio, per_call, unpriced.
	kind, editable, items := ClassifyPricingKind(PricingValues{}, "tiered_expr", `tier("default", p * 2 + c * 8 + cr * 1)`)
	assert.Equal(t, PricingKindTokenExpr, kind)
	assert.True(t, editable)
	assert.Equal(t, map[string]string{"p": "2", "c": "8", "cr": "1"}, items)

	kind, editable, items = ClassifyPricingKind(PricingValues{}, "tiered_expr", `p <= 1000 ? tier("a", p * 1 + c * 2) : tier("b", p * 3 + c * 4)`)
	assert.Equal(t, PricingKindTokenExpr, kind)
	assert.False(t, editable)
	assert.Nil(t, items)

	kind, editable, _ = ClassifyPricingKind(PricingValues{"ModelRatio": 1.0}, "", "")
	assert.Equal(t, PricingKindTokenRatio, kind)
	assert.True(t, editable)

	kind, editable, _ = ClassifyPricingKind(PricingValues{"ModelPrice": 0.1}, "", "")
	assert.Equal(t, PricingKindPerCall, kind)
	assert.False(t, editable)

	// Multi-branch fixed(...) expression MUST stay token_expr (editable=false), not per_call.
	kind, editable, items = ClassifyPricingKind(PricingValues{}, "tiered_expr", `param("quality") == "hd" ? tier("hd", fixed(0.8)) : tier("std", fixed(0.4))`)
	assert.Equal(t, PricingKindTokenExpr, kind)
	assert.False(t, editable)
	assert.Nil(t, items)
}
