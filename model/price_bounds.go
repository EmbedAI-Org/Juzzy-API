package model

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

// ConfiguredGroupRatioRange returns the smallest and largest group ratio any
// request can currently be priced with. Unconfigured deployments price at 1.
func ConfiguredGroupRatioRange() (float64, float64) {
	minRatio, maxRatio := math.Inf(1), math.Inf(-1)
	add := func(ratio float64) {
		if math.IsNaN(ratio) || math.IsInf(ratio, 0) || ratio < 0 {
			return
		}
		if ratio < minRatio {
			minRatio = ratio
		}
		if ratio > maxRatio {
			maxRatio = ratio
		}
	}
	for _, ratio := range ratio_setting.GetGroupRatioCopy() {
		add(ratio)
	}
	if setting := ratio_setting.GetGroupRatioSetting(); setting != nil && setting.GroupGroupRatio != nil {
		for _, ratios := range setting.GroupGroupRatio.ReadAll() {
			for _, ratio := range ratios {
				add(ratio)
			}
		}
	}
	if math.IsInf(minRatio, 1) || math.IsInf(maxRatio, -1) {
		return 1, 1
	}
	return minRatio, maxRatio
}

func pricingValuesFloat(values PricingValues, key string, fallback float64) float64 {
	switch value := values[key].(type) {
	case float64:
		return value
	case float32:
		return float64(value)
	case int:
		return float64(value)
	case int64:
		return float64(value)
	case json.Number:
		if f, err := value.Float64(); err == nil {
			return f
		}
	}
	return fallback
}

// TokenPriceRangesForPricingValues derives the minimum and maximum CNY per
// million tokens price for every priced token item reachable under the given
// pricing values and usage schema.
func TokenPriceRangesForPricingValues(modelName string, values PricingValues, usageSchema map[string]jsplugin.UsageFieldSchema) (map[string]billingexpr.TokenPriceRange, bool) {
	mode, _ := values["billing_setting.billing_mode"].(string)
	_, hasPrice := values["ModelPrice"]
	if mode == billing_setting.BillingModeTieredExpr {
		expr, _ := values["billing_setting.billing_expr"].(string)
		if strings.TrimSpace(expr) == "" {
			expr, _ = billing_setting.GetBuiltinBillingExpr(modelName)
		}
		if strings.TrimSpace(expr) == "" {
			return nil, false
		}
		// Fixed per-request/per-image expressions have no Token unit price and
		// are exempt from Token price bounds, like ModelPrice.
		if billingexpr.UsesFixedPricing(expr) {
			return map[string]billingexpr.TokenPriceRange{}, true
		}
		ranges, ok := billingexpr.AnalyzeTokenPriceRanges(expr, usageSchema)
		if !ok {
			return nil, false
		}
		minGroup, maxGroup := ConfiguredGroupRatioRange()
		return scaleTokenPriceRanges(ranges, minGroup, maxGroup), true
	}
	if hasPrice {
		// Per-call pricing is not a Token unit price, but must be a finite non-negative CNY amount.
		price := pricingValuesFloat(values, "ModelPrice", -1)
		if price < 0 || math.IsNaN(price) || math.IsInf(price, 0) {
			return nil, false
		}
		return map[string]billingexpr.TokenPriceRange{}, true
	}
	if _, hasRatio := values["ModelRatio"]; !hasRatio {
		// Unpriced models have no reachable Token price branch.
		return map[string]billingexpr.TokenPriceRange{}, true
	}
	ratio := pricingValuesFloat(values, "ModelRatio", -1)
	if ratio < 0 || math.IsNaN(ratio) || math.IsInf(ratio, 0) {
		return nil, false
	}
	base := ratio * 1_000_000 / float64(common.QuotaPerUnit)
	completion := pricingValuesFloat(values, "CompletionRatio", 1)
	raw := map[string]float64{
		"p": base,
		"c": base * completion,
	}
	if _, ok := values["CacheRatio"]; ok {
		raw["cr"] = base * pricingValuesFloat(values, "CacheRatio", 1)
	}
	if _, ok := values["CreateCacheRatio"]; ok {
		createCache := pricingValuesFloat(values, "CreateCacheRatio", 1)
		raw["cc"] = base * createCache
		raw["cc1h"] = base * createCache * hosttypes.ClaudeCacheCreation1hMultiplier
		raw["cc12h"] = base * createCache * hosttypes.OpenAICacheCreation12hMultiplier
	}
	if _, ok := values["ImageRatio"]; ok {
		raw["img"] = base * pricingValuesFloat(values, "ImageRatio", 1)
	}
	if _, ok := values["AudioRatio"]; ok {
		audio := pricingValuesFloat(values, "AudioRatio", 1)
		raw["ai"] = base * audio
		if _, hasAudioComp := values["AudioCompletionRatio"]; hasAudioComp {
			raw["ao"] = base * audio * pricingValuesFloat(values, "AudioCompletionRatio", 1)
		}
	} else if _, ok := values["AudioCompletionRatio"]; ok {
		raw["ao"] = base * pricingValuesFloat(values, "AudioCompletionRatio", 1)
	}
	minGroup, maxGroup := ConfiguredGroupRatioRange()
	ranges := make(map[string]billingexpr.TokenPriceRange, len(raw))
	for item, price := range raw {
		if math.IsNaN(price) || math.IsInf(price, 0) || price < 0 {
			return nil, false
		}
		ranges[item] = billingexpr.TokenPriceRange{Min: price * minGroup, Max: price * maxGroup}
	}
	return ranges, true
}

func scaleTokenPriceRanges(ranges map[string]billingexpr.TokenPriceRange, minFactor, maxFactor float64) map[string]billingexpr.TokenPriceRange {
	scaled := make(map[string]billingexpr.TokenPriceRange, len(ranges))
	for item, r := range ranges {
		scaled[item] = billingexpr.TokenPriceRange{Min: r.Min * minFactor, Max: r.Max * maxFactor}
	}
	return scaled
}

func priceDecimalEqual(a, b string) bool {
	minA, errA := decimal.NewFromString(a)
	minB, errB := decimal.NewFromString(b)
	if errA != nil || errB != nil {
		return false
	}
	return minA.Equal(minB)
}

func modelUsageSchemaForPricing(modelName string) map[string]jsplugin.UsageFieldSchema {
	generation := jsplugin.DefaultRegistry.Generation()
	if plugin, ok := generation.GetByModel(modelName); ok {
		if schema, _ := plugin.Meta.UsageForModel(modelName); len(schema) > 0 {
			return schema
		}
	}
	if target, ok := ResolveTaskModelAlias(generation, modelName); ok {
		if plugin, ok := generation.Get(target.PluginKey); ok {
			if schema, _ := plugin.Meta.UsageForModel(target.Declared); len(schema) > 0 {
				return schema
			}
		}
	}
	return nil
}

// ValidateTokenPriceRanges checks every reachable item against the active
// policies of the model. requirePolicies additionally rejects items that have
// no active policy row. It returns the model constraint fingerprint.
func ValidateTokenPriceRanges(modelName string, ranges map[string]billingexpr.TokenPriceRange, requirePolicies bool) (string, error) {
	rows, err := ListModelTokenPricePolicies(modelName)
	if err != nil {
		return "", err
	}
	return validateTokenPriceRangesWithRows(modelName, ranges, rows, requirePolicies)
}

// ValidateTokenPriceRangesWithRows checks already-loaded active policy rows.
// Callers that resolved a tenant price snapshot should use its policies so the
// route-time recheck validates exactly the snapshot that was resolved.
func ValidateTokenPriceRangesWithRows(modelName string, ranges map[string]billingexpr.TokenPriceRange, rows []ModelTokenPricePolicy, requirePolicies bool) (string, error) {
	return validateTokenPriceRangesWithRows(modelName, ranges, rows, requirePolicies)
}

func validateTokenPriceRangesWithRows(modelName string, ranges map[string]billingexpr.TokenPriceRange, rows []ModelTokenPricePolicy, requirePolicies bool) (string, error) {
	active := make(map[string]ModelTokenPricePolicy)
	for _, row := range rows {
		if row.Status == ModelTokenPricePolicyActive {
			active[row.PriceItem] = row
		}
	}
	items := make([]string, 0, len(ranges))
	for item := range ranges {
		items = append(items, item)
	}
	sort.Strings(items)
	for _, item := range items {
		r := ranges[item]
		policy, exists := active[item]
		if !exists {
			if requirePolicies {
				return "", PriceBoundViolation{
					ModelName: modelName, PriceItem: item,
					ActualMin: formatPriceRangeValue(r.Min), ActualMax: formatPriceRangeValue(r.Max),
					Reason: "missing price bound",
				}
			}
			continue
		}
		allowedMin, err := decimal.NewFromString(policy.MinPrice)
		if err != nil {
			return "", err
		}
		allowedMax, err := decimal.NewFromString(policy.MaxPrice)
		if err != nil {
			return "", err
		}
		actualMin := decimal.NewFromFloat(r.Min)
		actualMax := decimal.NewFromFloat(r.Max)
		eps, _ := decimal.NewFromString("0.0000000001")
		if actualMin.LessThan(allowedMin.Sub(eps)) || actualMax.GreaterThan(allowedMax.Add(eps)) {
			reason := "computed selling price is out of bounds"
			if actualMax.GreaterThan(allowedMax.Add(eps)) {
				reason = "computed selling price exceeds max_price"
			} else if actualMin.LessThan(allowedMin.Sub(eps)) {
				reason = "computed selling price is below min_price"
			}
			return "", PriceBoundViolation{
				ModelName: modelName, PriceItem: item,
				ActualMin: formatPriceRangeValue(r.Min), ActualMax: formatPriceRangeValue(r.Max),
				AllowedMin: policy.MinPrice, AllowedMax: policy.MaxPrice,
				Reason: reason,
			}
		}
		if r.Max <= 0 && !priceDecimalEqual(policy.MinPrice, "0") {
			return "", PriceBoundViolation{
				ModelName: modelName, PriceItem: item,
				ActualMin: formatPriceRangeValue(r.Min), ActualMax: formatPriceRangeValue(r.Max),
				AllowedMin: policy.MinPrice, AllowedMax: policy.MaxPrice,
				Reason: "free price is not allowed when min_price is positive",
			}
		}
	}
	return ModelTokenPricePolicyVersionFromRows(modelName, rows), nil
}

func formatPriceRangeValue(value float64) string {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return fmt.Sprint(value)
	}
	return decimal.NewFromFloat(value).StringFixed(6)
}

// ValidatePricingValuesAgainstTokenPolicies validates a complete pricing
// configuration snapshot for a model. When requirePolicies is false, only items
// that already have an active policy row are checked.
func ValidatePricingValuesAgainstTokenPolicies(modelName string, values PricingValues, usageSchema map[string]jsplugin.UsageFieldSchema, requirePolicies bool) (string, error) {
	return validatePricingValuesAgainstTokenPoliciesWithDB(DB, modelName, values, usageSchema, requirePolicies)
}

func validatePricingValuesAgainstTokenPoliciesTx(tx *gorm.DB, modelName string, values PricingValues, usageSchema map[string]jsplugin.UsageFieldSchema, requirePolicies bool) (string, error) {
	if tx == nil {
		tx = DB
	}
	return validatePricingValuesAgainstTokenPoliciesWithDB(tx, modelName, values, usageSchema, requirePolicies)
}

func validatePricingValuesAgainstTokenPoliciesWithDB(db *gorm.DB, modelName string, values PricingValues, usageSchema map[string]jsplugin.UsageFieldSchema, requirePolicies bool) (string, error) {
	ranges, ok := TokenPriceRangesForPricingValues(modelName, values, usageSchema)
	if !ok {
		if requirePolicies && !pricingValuesHaveUnknownUsageSchema(values, usageSchema) {
			return "", fmt.Errorf("%w: model %s price branches cannot be statically proven bounded", ErrModelPricePolicyInvalid, modelName)
		}
		rows, err := listModelTokenPricePoliciesTx(db, modelName)
		if err != nil {
			return "", err
		}
		return ModelTokenPricePolicyVersionFromRows(modelName, rows), nil
	}
	if !requirePolicies && len(ranges) > 0 {
		rows, err := listModelTokenPricePoliciesTx(db, modelName)
		if err != nil {
			return "", err
		}
		if len(rows) == 0 {
			return ModelTokenPricePolicyVersionFromRows(modelName, rows), nil
		}
	}
	rows, err := listModelTokenPricePoliciesTx(db, modelName)
	if err != nil {
		return "", err
	}
	return validateTokenPriceRangesWithRows(modelName, ranges, rows, requirePolicies)
}

// pricingValuesHaveUnknownUsageSchema reports whether a tiered expression
// references usage fields whose schema is unavailable, such as a stored
// override whose plugin is no longer loaded. Such an expression is inert and
// cannot be proven to price tokens at save time; route-time validation still
// rejects it once a request attempts to use the model.
func pricingValuesHaveUnknownUsageSchema(values PricingValues, usageSchema map[string]jsplugin.UsageFieldSchema) bool {
	mode, _ := values["billing_setting.billing_mode"].(string)
	if mode != billing_setting.BillingModeTieredExpr {
		return false
	}
	expr, _ := values["billing_setting.billing_expr"].(string)
	if strings.TrimSpace(expr) == "" {
		return false
	}
	for key := range billingexpr.UsedUsageKeys(expr) {
		if _, exists := usageSchema[key]; !exists {
			return true
		}
	}
	return false
}

// ValidateModelTokenPricePoliciesAgainstSavedPrices checks every saved price
// configuration of modelName (and its tenants) against the current policies.
// It is called after a policy row is added or tightened so an out-of-bounds
// saved price is rejected in the same transaction. Only items that have an
// active policy are constrained here, so policies can be configured
// incrementally while no existing saved price is out of bounds.
func ValidateModelTokenPricePoliciesAgainstSavedPrices(tx *gorm.DB, modelName string) error {
	return validateModelTokenPricePoliciesAgainstSavedPrices(tx, modelName, false)
}

// validateModelTokenPricePoliciesAgainstSavedPrices checks saved prices against
// the current policies. When requireComplete is true (used after deleting a
// boundary row), every reachable price item of a configured model must still
// have an active policy.
func validateModelTokenPricePoliciesAgainstSavedPrices(tx *gorm.DB, modelName string, requireComplete bool) error {
	valuesByTenant := make(map[int64]PricingValues)
	base, _, err := ReadPlatformModelPricingTx(tx, modelName)
	if err != nil {
		return err
	}
	if base == nil {
		base = PricingValues{}
	}
	valuesByTenant[0] = base
	var rows []TenantModelPricing
	if err := lockForUpdate(tx).Where("model_name = ?", modelName).Find(&rows).Error; err != nil {
		return err
	}
	for _, row := range rows {
		override, err := ParseTenantPriceConfig(row.PriceConfig)
		if err != nil {
			return err
		}
		valuesByTenant[row.TenantId] = applyPricingOverrideForBounds(base, override)
	}
	tenants := make([]int64, 0, len(valuesByTenant))
	for tenantID := range valuesByTenant {
		tenants = append(tenants, tenantID)
	}
	sort.Slice(tenants, func(i, j int) bool { return tenants[i] < tenants[j] })
	for _, tenantID := range tenants {
		values := valuesByTenant[tenantID]
		if requireComplete && !pricingValuesHaveSavedPrice(values) {
			continue
		}
		if _, err := validatePricingValuesAgainstTokenPoliciesTx(tx, modelName, values, modelUsageSchemaForPricing(modelName), requireComplete); err != nil {
			return err
		}
	}
	return nil
}

func pricingValuesHaveSavedPrice(values PricingValues) bool {
	if _, ok := values["ModelPrice"]; ok {
		return true
	}
	if _, ok := values["ModelRatio"]; ok {
		return true
	}
	mode, _ := values["billing_setting.billing_mode"].(string)
	return mode == billing_setting.BillingModeTieredExpr
}

func applyPricingOverrideForBounds(base PricingValues, override PricingValues) PricingValues {
	merged := make(PricingValues, len(base)+len(override))
	for key, value := range base {
		merged[key] = value
	}
	for key, value := range override {
		merged[key] = value
	}
	if _, ok := override["ModelPrice"]; ok {
		delete(merged, "ModelRatio")
		delete(merged, "billing_setting.billing_mode")
		delete(merged, "billing_setting.billing_expr")
	}
	if _, ok := override["ModelRatio"]; ok {
		delete(merged, "ModelPrice")
		delete(merged, "billing_setting.billing_mode")
		delete(merged, "billing_setting.billing_expr")
	}
	if _, ok := override["billing_setting.billing_expr"]; ok {
		delete(merged, "ModelPrice")
		delete(merged, "ModelRatio")
		merged["billing_setting.billing_mode"] = billing_setting.BillingModeTieredExpr
	}
	return merged
}

// ValidatePricingValuesAgainstTokenPoliciesTx is the transaction-aware variant
// used by pricing writes. Every reachable Token price item must have an active
// boundary; per-call pricing (ModelPrice) has no Token unit price and is exempt.
func ValidatePricingValuesAgainstTokenPoliciesTx(tx *gorm.DB, modelName string, values PricingValues, usageSchema map[string]jsplugin.UsageFieldSchema) (string, error) {
	if tx == nil {
		tx = DB
	}
	if tx == nil {
		return "", nil
	}
	if !tx.Migrator().HasTable(&ModelTokenPricePolicy{}) {
		return ModelTokenPricePolicyVersionFromRows(modelName, nil), nil
	}
	rows, err := listModelTokenPricePoliciesTx(tx, modelName)
	if err != nil {
		return "", err
	}
	ranges, ok := TokenPriceRangesForPricingValues(modelName, values, usageSchema)
	if !ok {
		if pricingValuesHaveUnknownUsageSchema(values, usageSchema) {
			// A stored expression whose plugin is no longer loaded is inert;
			// route-time validation still rejects it when a request resolves it.
			return ModelTokenPricePolicyVersionFromRows(modelName, rows), nil
		}
		return "", fmt.Errorf("%w: model %s price branches cannot be statically proven bounded", ErrModelPricePolicyInvalid, modelName)
	}
	if len(ranges) == 0 {
		return ModelTokenPricePolicyVersionFromRows(modelName, rows), nil
	}
	return validateTokenPriceRangesWithRows(modelName, ranges, rows, true)
}

func listModelTokenPricePoliciesTx(tx *gorm.DB, modelName string) ([]ModelTokenPricePolicy, error) {
	var rows []ModelTokenPricePolicy
	query := lockForUpdate(tx).Model(&ModelTokenPricePolicy{})
	if strings.TrimSpace(modelName) != "" {
		query = query.Where("model_name = ?", strings.TrimSpace(modelName))
	}
	err := query.Order("model_name ASC, price_item ASC").Find(&rows).Error
	return rows, err
}

// ValidateAllSavedPricingAgainstTokenPoliciesTx revalidates the platform
// default and every tenant pricing row against active policies for every model
// that has policy rows. Global group-ratio changes scale every reachable price
// branch, so they must re-run this check.
func ValidateAllSavedPricingAgainstTokenPoliciesTx(tx *gorm.DB) error {
	if tx == nil {
		tx = DB
	}
	if tx == nil || !tx.Migrator().HasTable(&ModelTokenPricePolicy{}) {
		return nil
	}
	var modelNames []string
	if err := tx.Model(&ModelTokenPricePolicy{}).Distinct("model_name").Pluck("model_name", &modelNames).Error; err != nil {
		return err
	}
	sort.Strings(modelNames)
	for _, name := range modelNames {
		if err := validateModelTokenPricePoliciesAgainstSavedPrices(tx, name, false); err != nil {
			return err
		}
	}
	return nil
}
