package billingexpr_test

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFrozenExpressionEvaluationContext(t *testing.T) {
	expr := `hour("Asia/Shanghai") == 10 && header("X-Tier") == "gold" && param("stream") == true ? p * 1 : p * 2`
	headers, params := billingexpr.RequestReferences(expr)
	assert.Equal(t, []string{"x-tier"}, headers)
	assert.Equal(t, []string{"stream"}, params)

	shanghai, err := time.LoadLocation("Asia/Shanghai")
	require.NoError(t, err)
	evaluatedAt := time.Date(2026, 1, 2, 10, 30, 0, 0, shanghai)

	input := billingexpr.RequestInput{
		Headers: map[string]string{
			"X-Tier":        "gold",
			"Authorization": "Bearer secret-token",
		},
		Body:        []byte(`{"stream":true,"prompt":"private prompt","image":"data:image/png;base64,xxx"}`),
		Usage:       map[string]any{"p": 1_000_000.0},
		EvaluatedAt: &evaluatedAt,
	}
	frozen := billingexpr.SnapshotRequestInput(input, headers, params)
	assert.Equal(t, map[string]string{"x-tier": "gold"}, frozen.Headers)
	assert.Equal(t, map[string]any{"stream": true}, frozen.Params)
	assert.NotContains(t, frozen.Headers, "Authorization")
	assert.NotContains(t, frozen.Params, "prompt")
	assert.NotContains(t, frozen.Params, "image")

	// Restoring with only the latest usage keeps the frozen time and whitelisted
	// branches even when evaluated hours later.
	snap := &billingexpr.BillingSnapshot{
		BillingMode:        "tiered_expr",
		ModelName:          "m-frozen",
		ExprString:         expr,
		ExprHash:           billingexpr.ExprHashString(expr),
		GroupRatio:         1,
		QuotaPerUnit:       500000,
		PricingEvaluatedAt: evaluatedAt.Unix(),
		RequestContext:     &frozen,
	}
	restored := billingexpr.RestoreRequestInput(*snap.RequestContext, map[string]any{"p": 1_000_000.0})
	result, err := billingexpr.ComputeTieredQuotaWithRequest(snap, billingexpr.TokenParams{P: 1_000_000}, restored)
	require.NoError(t, err)
	assert.EqualValues(t, 500000, result.ActualQuotaAfterGroup)

	// The same snapshot evaluated on another day still uses the frozen time.
	later := &billingexpr.BillingSnapshot{
		BillingMode:        "tiered_expr",
		ModelName:          "m-frozen",
		ExprString:         `day("Asia/Shanghai") == 2 ? p * 1 : p * 3`,
		ExprHash:           billingexpr.ExprHashString(`day("Asia/Shanghai") == 2 ? p * 1 : p * 3`),
		GroupRatio:         1,
		QuotaPerUnit:       500000,
		PricingEvaluatedAt: evaluatedAt.Unix(),
	}
	dayResult, err := billingexpr.ComputeTieredQuotaWithRequest(later, billingexpr.TokenParams{P: 1_000_000}, billingexpr.RequestInput{})
	require.NoError(t, err)
	assert.EqualValues(t, 500000, dayResult.ActualQuotaAfterGroup)
}

func TestSnapshotRequestInputFiltersSensitiveHeaders(t *testing.T) {
	expr := `header("X-Tier") == "gold" && header("Authorization") == "x" && header("X-API-Key") == "k" && header("Cookie") == "c" ? p * 1 : p * 2`
	headers, _ := billingexpr.RequestReferences(expr)
	assert.Equal(t, []string{"x-tier"}, headers)

	input := billingexpr.RequestInput{
		Headers: map[string]string{
			"X-Tier":              "gold",
			"AUTHORIZATION":       "Bearer secret-token",
			"Proxy-Authorization": "Basic proxy-secret",
			"Cookie":              "session=secret",
			"Set-Cookie":          "session=secret",
			"X-API-Key":           "api-key-secret",
			"X-Auth-Token":        "auth-token-secret",
		},
	}

	frozen := billingexpr.SnapshotRequestInput(input, headers, nil)
	assert.Equal(t, map[string]string{"x-tier": "gold"}, frozen.Headers)

	// Direct callers cannot bypass the sensitive-header denylist either.
	direct := billingexpr.SnapshotRequestInput(input, []string{
		"x-tier", "Authorization", "PROXY-AUTHORIZATION", "cookie", "set-cookie",
		"X-API-Key", "x-auth-token",
	}, nil)
	assert.Equal(t, map[string]string{"x-tier": "gold"}, direct.Headers)
	for _, key := range []string{
		"authorization", "proxy-authorization", "cookie", "set-cookie", "x-api-key", "x-auth-token",
	} {
		assert.NotContains(t, direct.Headers, key)
	}
}
