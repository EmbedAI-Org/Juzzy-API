package model

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/setting/billing_setting"
)

const (
	PricingKindTokenRatio = "token_ratio"
	PricingKindTokenExpr  = "token_expr"
	PricingKindPerCall    = "per_call"
	PricingKindUnpriced   = "unpriced"
)

var (
	structuredTierPattern = regexp.MustCompile(`^tier\(\s*"([^"]+)"\s*,\s*(.+)\s*\)$`)
	structuredTermIdent   = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
)

type StructuredTokenExpr struct {
	TierName string
	Items    map[string]string
	Order    []string
}

func isStandardTokenPriceItem(item string) bool {
	return slices.Contains(StandardTokenPriceItems, item)
}

func trimDecimalTrailingZeros(norm string) string {
	if !strings.Contains(norm, ".") {
		return norm
	}
	trimmed := strings.TrimRight(norm, "0")
	trimmed = strings.TrimRight(trimmed, ".")
	if trimmed == "" {
		return "0"
	}
	return trimmed
}

// ParseStructuredTokenExpr parses a lossless single-tier linear token pricing
// expression such as `tier("default", p * 2 + c * 8 + cr * 1)` or `p * 2 + c * 8`.
// Any conditional, multi-tier, fixed, modal-function, or non-linear expression
// returns (nil, false) so callers never silently rewrite complex pricing rules.
func ParseStructuredTokenExpr(expr string) (*StructuredTokenExpr, bool) {
	trimmed := strings.TrimSpace(expr)
	if trimmed == "" {
		return nil, false
	}
	// Reject conditionals, comparisons, function calls inside body, subtraction/division.
	if strings.ContainsAny(trimmed, "?:<>!=/-") {
		return nil, false
	}

	tierName := ""
	body := trimmed
	if strings.HasPrefix(trimmed, "tier(") {
		matches := structuredTierPattern.FindStringSubmatch(trimmed)
		if len(matches) != 3 {
			return nil, false
		}
		tierName = matches[1]
		body = strings.TrimSpace(matches[2])
		// Reject nested parens or commas in body.
		if strings.ContainsAny(body, "(),") {
			return nil, false
		}
	} else if strings.ContainsAny(body, "(),") {
		return nil, false
	}

	if body == "" {
		return nil, false
	}
	parts := strings.Split(body, "+")
	items := make(map[string]string, len(parts))
	order := make([]string, 0, len(parts))
	for _, part := range parts {
		term := strings.TrimSpace(part)
		if term == "" {
			return nil, false
		}
		factors := strings.Split(term, "*")
		if len(factors) != 2 {
			return nil, false
		}
		left := strings.TrimSpace(factors[0])
		right := strings.TrimSpace(factors[1])
		var ident, numRaw string
		if structuredTermIdent.MatchString(left) {
			ident, numRaw = left, right
		} else if structuredTermIdent.MatchString(right) {
			ident, numRaw = right, left
		} else {
			return nil, false
		}
		if !isStandardTokenPriceItem(ident) {
			return nil, false
		}
		if _, dup := items[ident]; dup {
			return nil, false
		}
		norm, err := NormalizePriceDecimal(numRaw)
		if err != nil {
			return nil, false
		}
		items[ident] = trimDecimalTrailingZeros(norm)
		order = append(order, ident)
	}
	if len(items) == 0 {
		return nil, false
	}
	return &StructuredTokenExpr{
		TierName: tierName,
		Items:    items,
		Order:    order,
	}, true
}

// BuildStructuredTokenExpr validates structured per-item CNY/1M token prices
// and builds a canonical linear expression preserving the original tier name.
func BuildStructuredTokenExpr(base *StructuredTokenExpr, updates map[string]string) (string, error) {
	if base == nil || len(updates) == 0 {
		return "", fmt.Errorf("%w: structured token prices are required", ErrModelPricePolicyInvalid)
	}
	normalized := make(map[string]string, len(updates))
	for rawItem, rawPrice := range updates {
		item := strings.TrimSpace(rawItem)
		if !isStandardTokenPriceItem(item) {
			return "", fmt.Errorf("%w: unsupported token price item %s", ErrModelPricePolicyInvalid, item)
		}
		priceText := strings.TrimSpace(rawPrice)
		if priceText == "" {
			continue
		}
		norm, err := NormalizePriceDecimal(priceText)
		if err != nil {
			return "", err
		}
		normalized[item] = trimDecimalTrailingZeros(norm)
	}
	if _, ok := normalized[PriceItemPrompt]; !ok {
		return "", fmt.Errorf("%w: prompt price (p) is required", ErrModelPricePolicyInvalid)
	}
	if _, ok := normalized[PriceItemCompletion]; !ok {
		return "", fmt.Errorf("%w: completion price (c) is required", ErrModelPricePolicyInvalid)
	}

	terms := make([]string, 0, len(normalized))
	for _, item := range StandardTokenPriceItems {
		if price, ok := normalized[item]; ok {
			terms = append(terms, fmt.Sprintf("%s * %s", item, price))
		}
	}
	body := strings.Join(terms, " + ")
	if base.TierName != "" {
		return fmt.Sprintf(`tier("%s", %s)`, base.TierName, body), nil
	}
	return body, nil
}

// ClassifyPricingKind classifies a model's effective pricing for UI display and
// reports whether a tiered_expr model can be losslessly edited structurally.
func ClassifyPricingKind(values PricingValues, billingMode, billingExpr string) (string, bool, map[string]string) {
	if billingMode == billing_setting.BillingModeTieredExpr || strings.TrimSpace(billingExpr) != "" {
		expr := strings.TrimSpace(billingExpr)
		if expr == "" {
			expr, _ = values["billing_setting.billing_expr"].(string)
		}
		if billingexpr.UsesFixedPricing(expr) {
			return PricingKindPerCall, false, nil
		}
		if parsed, ok := ParseStructuredTokenExpr(expr); ok {
			return PricingKindTokenExpr, true, parsed.Items
		}
		return PricingKindTokenExpr, false, nil
	}
	if _, hasPrice := values["ModelPrice"]; hasPrice {
		return PricingKindPerCall, false, nil
	}
	if _, hasRatio := values["ModelRatio"]; hasRatio {
		return PricingKindTokenRatio, true, nil
	}
	return PricingKindUnpriced, false, nil
}
