package service

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/reasoning"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	hostreasoning "github.com/QuantumNous/new-api/setting/reasoning"
	hosttypes "github.com/QuantumNous/new-api/types"
)

const tenantPricingCacheSchemaVersion = 1

// TenantPriceRequest identifies one tenant price resolution. RequestedProviderTenantID
// is only honoured on the platform main site, where an explicit compute center
// selects that center's variant price and an empty value uses the platform
// default price for auto dispatch.
type TenantPriceRequest struct {
	TenantID                  int64
	ModelName                 string
	UserGroup                 string
	UsingGroup                string
	PluginKey                 string
	MappedModel               string
	RequestedProviderTenantID int64
	EvaluatedAt               time.Time
	// ResolveModelName applies the billing name ladder (suffix, thinking
	// variants, base fallback) before resolving prices.
	ResolveModelName bool
}

// ResolvedTenantPrice is the single price resolution shared by the price page,
// pre-consume, task submission, settlement and compatibility checks.
type ResolvedTenantPrice struct {
	TenantID         int64
	RequestedModel   string
	BillingModelName string
	Values           model.PricingValues

	UsePrice             bool
	ModelPrice           float64
	ModelRatio           float64
	ModelRatioFound      bool
	CompletionRatio      float64
	CacheRatio           float64
	CreateCacheRatio     float64
	ImageRatio           float64
	AudioRatio           float64
	AudioCompletionRatio float64

	BillingMode        string
	BillingExpr        string
	BillingExprFound   bool
	BillingExprVersion int
	UsageSchema        map[string]jsplugin.UsageFieldSchema

	GroupRatioInfo hosttypes.GroupRatioInfo

	PreConsumeMultiplier      float64
	EnableFreeModelPreConsume bool

	PricingVersion          string
	TokenPricePolicyVersion string
	QuotaPerUnit            int64
	PricingEvaluatedAt      int64

	Policies          []model.ModelTokenPricePolicy
	HasPolicies       bool
	ConstraintVersion string
}

type tenantPricingCacheEntry struct {
	revision int64
	price    *ResolvedTenantPrice
}

var tenantPricingCache sync.Map

// ResolveTenantPrice resolves the complete selling price and pricing metadata
// for a tenant, model and request context.
func ResolveTenantPrice(ctx context.Context, req TenantPriceRequest) (*ResolvedTenantPrice, error) {
	requested := strings.TrimSpace(req.ModelName)
	if requested == "" {
		return nil, errors.New("model name is required")
	}
	if req.EvaluatedAt.IsZero() {
		req.EvaluatedAt = time.Now()
	}
	billingModel := requested
	if req.ResolveModelName {
		resolved, err := ResolveBillingModelName(ctx, req.TenantID, requested)
		if err != nil {
			return nil, err
		}
		billingModel = resolved
	}
	pricingTenantID := req.TenantID
	if req.RequestedProviderTenantID > 0 && req.RequestedProviderTenantID != req.TenantID {
		allowed, reason, err := model.CheckRequestedProviderAccess(req.TenantID, billingModel, req.RequestedProviderTenantID)
		if err != nil {
			return nil, err
		}
		if !allowed {
			return nil, fmt.Errorf("requested compute center is not allowed: %s", reason)
		}
		pricingTenantID = req.RequestedProviderTenantID
	}
	revision := currentTenantPricingRevision()
	cacheKey := buildTenantPricingCacheKey(req, billingModel, revision)
	if cached, ok := loadTenantPricingCache(cacheKey); ok {
		return cached, nil
	}
	values, tenantVersion, fromDB, err := loadEffectivePricingValues(pricingTenantID, billingModel)
	if err != nil {
		return nil, err
	}
	res := &ResolvedTenantPrice{
		TenantID:           req.TenantID,
		RequestedModel:     requested,
		BillingModelName:   billingModel,
		QuotaPerUnit:       common.QuotaPerUnit,
		PricingEvaluatedAt: req.EvaluatedAt.Unix(),
	}
	res.applyValues(values)
	res.PricingVersion = pricingVersionOf(values, tenantVersion, fromDB)
	res.GroupRatioInfo = ResolveGroupRatioInfo(req.UserGroup, req.UsingGroup)
	multiplier, err := operation_setting.InputPreConsumeMultiplier()
	if err != nil {
		return nil, err
	}
	res.PreConsumeMultiplier = multiplier
	res.EnableFreeModelPreConsume = operation_setting.GetQuotaSetting().EnableFreeModelPreConsume
	res.UsageSchema = ResolveTenantUsageSchema(req.PluginKey, billingModel, req.MappedModel)
	if err := res.attachPolicies(); err != nil {
		return nil, err
	}
	if revision > 0 {
		storeTenantPricingCache(cacheKey, revision, res)
	}
	return res, nil
}

// ValidateTaskPricingBounds validates a task usage expression against the
// model's active Token price policies for the request's group ratio.
func ValidateTaskPricingBounds(modelName string, resolved *ResolvedTenantPrice, exprStr string, schema map[string]jsplugin.UsageFieldSchema) error {
	if resolved == nil || model.DB == nil || !model.DB.Migrator().HasTable(&model.ModelTokenPricePolicy{}) {
		return nil
	}
	ranges, ok := billingexpr.AnalyzeTokenPriceRanges(exprStr, schema)
	if !ok {
		return fmt.Errorf("%w: model %s task price branches cannot be statically proven bounded", model.ErrModelPricePolicyInvalid, modelName)
	}
	if len(ranges) == 0 {
		return nil
	}
	ratio := resolved.GroupRatioInfo.GroupRatio
	if math.IsNaN(ratio) || math.IsInf(ratio, 0) || ratio < 0 {
		return fmt.Errorf("%w: model %s has an invalid group ratio", model.ErrModelPricePolicyInvalid, modelName)
	}
	scaled := make(map[string]billingexpr.TokenPriceRange, len(ranges))
	for item, priceRange := range ranges {
		scaled[item] = billingexpr.TokenPriceRange{Min: priceRange.Min * ratio, Max: priceRange.Max * ratio}
	}
	rows := resolved.Policies
	if !resolved.HasPolicies {
		var loadErr error
		rows, loadErr = model.ListModelTokenPricePolicies(resolved.BillingModelName)
		if loadErr != nil {
			return loadErr
		}
	}
	_, err := model.ValidateTokenPriceRangesWithRows(modelName, scaled, rows, true)
	return err
}

func (r *ResolvedTenantPrice) attachPolicies() error {
	if model.DB == nil {
		return nil
	}
	rows, err := model.ListModelTokenPricePolicies(r.BillingModelName)
	if err != nil {
		if isMissingSchemaError(err) {
			return nil
		}
		return err
	}
	r.Policies = rows
	r.HasPolicies = len(rows) > 0
	r.TokenPricePolicyVersion = model.ModelTokenPricePolicyVersionFromRows(r.BillingModelName, rows)
	r.ConstraintVersion = r.TokenPricePolicyVersion
	return nil
}

func (r *ResolvedTenantPrice) applyValues(values model.PricingValues) {
	r.Values = values
	if value, ok := pricingFloat(values["ModelPrice"]); ok {
		r.UsePrice = true
		r.ModelPrice = value
	}
	if value, ok := pricingFloat(values["ModelRatio"]); ok {
		r.ModelRatio = value
		r.ModelRatioFound = true
	}
	r.CompletionRatio, _ = pricingFloat(values["CompletionRatio"])
	if v, ok := pricingFloat(values["CacheRatio"]); ok {
		r.CacheRatio = v
	} else {
		r.CacheRatio = ratio_setting.DefaultCacheRatio
	}
	if v, ok := pricingFloat(values["CreateCacheRatio"]); ok {
		r.CreateCacheRatio = v
	} else {
		r.CreateCacheRatio = ratio_setting.DefaultCreateCacheRatio
	}
	if v, ok := pricingFloat(values["ImageRatio"]); ok {
		r.ImageRatio = v
	} else {
		r.ImageRatio = ratio_setting.DefaultImageRatio
	}
	if v, ok := pricingFloat(values["AudioRatio"]); ok {
		r.AudioRatio = v
	} else {
		r.AudioRatio = 1
	}
	if v, ok := pricingFloat(values["AudioCompletionRatio"]); ok {
		r.AudioCompletionRatio = v
	} else {
		r.AudioCompletionRatio = 1
	}
	mode, _ := values["billing_setting.billing_mode"].(string)
	expr, _ := values["billing_setting.billing_expr"].(string)
	if mode == billing_setting.BillingModeTieredExpr || strings.TrimSpace(expr) != "" {
		r.BillingMode = billing_setting.BillingModeTieredExpr
		r.BillingExpr = expr
		r.BillingExprFound = strings.TrimSpace(expr) != ""
		r.BillingExprVersion = billingexpr.ExprVersion(expr)
	} else {
		r.BillingMode = billing_setting.BillingModeRatio
	}
}

// HasModelBillingConfig reports whether the resolved price configures a price,
// ratio or billing expression for the model.
func (r *ResolvedTenantPrice) HasModelBillingConfig() bool {
	if r.UsePrice || r.ModelRatioFound {
		return true
	}
	return r.BillingMode == billing_setting.BillingModeTieredExpr && r.BillingExprFound
}

// HasPriceOrRatioEntry reports whether the model has an explicit configured
// price, ratio or tiered mode entry after wildcard normalization.
func (r *ResolvedTenantPrice) HasPriceOrRatioEntry() bool {
	if r.UsePrice || r.ModelRatioFound {
		return true
	}
	return r.BillingMode == billing_setting.BillingModeTieredExpr
}

// ResolveBillingModelName applies the shared billing name ladder.
func ResolveBillingModelName(ctx context.Context, tenantID int64, origin string) (string, error) {
	var candidates []string
	if !reasoning.ParseModelModifiers(origin).HasModifiers() {
		candidates = append(candidates, origin)
	}
	candidates = append(candidates, hostreasoning.CanonicalBillingModelNames(origin)...)
	base := hostreasoning.BaseModelName(origin)
	if deepSeekBase, _, _, ok := reasoning.ParseDeepSeekV4ThinkingSuffix(base); ok && !model_setting.ShouldPreserveThinkingSuffix(base) {
		candidates = append(candidates, deepSeekBase)
	}
	candidates = append(candidates, base)
	seen := make(map[string]struct{}, len(candidates))
	for _, name := range candidates {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		values, _, _, err := loadEffectivePricingValues(tenantID, name)
		if err != nil {
			return "", err
		}
		probe := &ResolvedTenantPrice{TenantID: tenantID, BillingModelName: name}
		probe.applyValues(values)
		if probe.HasPriceOrRatioEntry() {
			return name, nil
		}
	}
	return base, nil
}

// HasModelBillingConfig resolves a model's billing configuration for a tenant.
func HasModelBillingConfigForTenant(tenantID int64, modelName string) (bool, error) {
	resolved, err := ResolveTenantPrice(context.Background(), TenantPriceRequest{TenantID: tenantID, ModelName: modelName})
	if err != nil {
		return false, err
	}
	return resolved.HasModelBillingConfig(), nil
}

// HasPriceOrRatioEntryForTenant reports whether a model has a configured price,
// ratio or tiered mode entry for the tenant.
func HasPriceOrRatioEntryForTenant(tenantID int64, modelName string) (bool, error) {
	resolved, err := ResolveTenantPrice(context.Background(), TenantPriceRequest{TenantID: tenantID, ModelName: modelName})
	if err != nil {
		return false, err
	}
	return resolved.HasPriceOrRatioEntry(), nil
}

// ResolveGroupRatioInfo resolves the group ratio for a user group and the
// actual using group.
func ResolveGroupRatioInfo(userGroup, usingGroup string) hosttypes.GroupRatioInfo {
	info := hosttypes.GroupRatioInfo{GroupRatio: 1.0, GroupSpecialRatio: -1}
	if ratio, ok := ratio_setting.GetGroupGroupRatio(userGroup, usingGroup); ok {
		info.GroupSpecialRatio = ratio
		info.GroupRatio = ratio
		info.HasSpecialRatio = true
		return info
	}
	info.GroupRatio = ratio_setting.GetGroupRatio(usingGroup)
	return info
}

// ResolveTaskPricingExpression mirrors billing_setting.ResolveTaskBillingExpr
// through the unified tenant resolver (plugin override, model expr, mapped
// model fallback).
func ResolveTaskPricingExpression(tenantID int64, pluginKey, modelName, mappedModel string) (string, bool, bool, error) {
	primary, err := ResolveTenantPrice(context.Background(), TenantPriceRequest{TenantID: tenantID, ModelName: modelName, PluginKey: pluginKey, MappedModel: mappedModel})
	if err != nil {
		return "", false, false, err
	}
	var secondary *ResolvedTenantPrice
	if mappedModel != "" && mappedModel != modelName {
		secondary, err = ResolveTenantPrice(context.Background(), TenantPriceRequest{TenantID: tenantID, ModelName: mappedModel, PluginKey: pluginKey})
		if err != nil {
			return "", false, false, err
		}
	}
	if pluginKey != "" {
		if expr, ok := primary.PluginBillingExpr(pluginKey); ok {
			return expr, true, true, nil
		}
		if secondary != nil {
			if expr, ok := secondary.PluginBillingExpr(pluginKey); ok {
				return expr, true, true, nil
			}
		}
	}
	if primary.BillingMode == billing_setting.BillingModeTieredExpr && primary.BillingExprFound {
		return primary.BillingExpr, false, true, nil
	}
	if secondary != nil && secondary.BillingMode == billing_setting.BillingModeTieredExpr && secondary.BillingExprFound {
		return secondary.BillingExpr, false, true, nil
	}
	return "", false, false, nil
}

// PluginBillingExpr returns the configured plugin override for this model.
func (r *ResolvedTenantPrice) PluginBillingExpr(pluginKey string) (string, bool) {
	if variants, ok := r.Values[billing_setting.PluginBillingExprOption].(map[string]any); ok {
		if expression, exists := variants[pluginKey].(string); exists && strings.TrimSpace(expression) != "" {
			return expression, true
		}
	}
	return "", false
}

// ResolveTenantUsageSchema returns the usage schema of the executing plugin
// when the model is a task model.
func ResolveTenantUsageSchema(pluginKey, modelName, mappedModel string) map[string]jsplugin.UsageFieldSchema {
	generation := jsplugin.DefaultRegistry.Generation()
	if pluginKey != "" {
		if plugin, ok := generation.Get(pluginKey); ok {
			if schema, _ := plugin.Meta.UsageForModel(modelName); len(schema) > 0 {
				return schema
			}
			if mappedModel != "" && mappedModel != modelName {
				if schema, _ := plugin.Meta.UsageForModels(mappedModel, modelName); len(schema) > 0 {
					return schema
				}
			}
		}
	}
	if plugin, ok := generation.GetByModel(modelName); ok {
		if schema, _ := plugin.Meta.UsageForModel(modelName); len(schema) > 0 {
			return schema
		}
	}
	if target, ok := model.ResolveTaskModelAlias(generation, modelName); ok {
		if plugin, ok := generation.Get(target.PluginKey); ok {
			if schema, _ := plugin.Meta.UsageForModel(target.Declared); len(schema) > 0 {
				return schema
			}
		}
	}
	return nil
}

// TaskExprCompatibleOnModel checks that expression references only usage
// fields declared by the schema.
func TaskExprCompatibleOnModel(expression string, schema map[string]jsplugin.UsageFieldSchema) bool {
	return billing_setting.TaskExprCompatible(expression, schema)
}

// TaskPriceExprOnModel reports whether an expression can price a task.
func TaskPriceExprOnModel(expression string, overridden, relaysModel bool) bool {
	return billing_setting.TaskPriceExpr(expression, overridden, relaysModel)
}

func loadEffectivePricingValues(tenantID int64, modelName string) (model.PricingValues, int64, bool, error) {
	if model.DB != nil {
		base, hasRows, err := model.ReadPlatformModelPricing(modelName)
		if err != nil && !isMissingSchemaError(err) {
			return nil, 0, false, err
		}
		if err == nil && hasRows {
			values := base
			var tenantVersion int64
			if tenantID > 0 {
				row, rowErr := model.GetTenantModelPricing(tenantID, modelName)
				if rowErr == nil {
					override, parseErr := model.ParseTenantPriceConfig(row.PriceConfig)
					if parseErr != nil {
						return nil, 0, false, parseErr
					}
					values = applyTenantPricingOverride(values, override)
					tenantVersion = row.Version
				} else if !errors.Is(rowErr, model.ErrTenantModelPricingNotFound) && !isMissingSchemaError(rowErr) {
					return nil, 0, false, rowErr
				}
			}
			return values, tenantVersion, true, nil
		}
	}
	return inMemoryPricingValues(modelName), 0, false, nil
}

func applyTenantPricingOverride(base model.PricingValues, override model.PricingValues) model.PricingValues {
	merged := make(model.PricingValues, len(base)+len(override))
	for key, value := range base {
		merged[key] = value
	}
	for key, value := range override {
		if value == nil {
			delete(merged, key)
			continue
		}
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

func inMemoryPricingValues(modelName string) model.PricingValues {
	values := model.PricingValues{}
	if price, ok := ratio_setting.GetModelPrice(modelName, false); ok {
		values["ModelPrice"] = price
	}
	if ratio, found, _ := ratio_setting.GetModelRatio(modelName); found {
		if _, configured := ratio_setting.GetModelRatioCopy()[ratio_setting.FormatMatchingModelName(modelName)]; configured {
			values["ModelRatio"] = ratio
		} else if operation_setting.SelfUseModeEnabled {
			values["ModelRatio"] = ratio
		}
	}
	values["CompletionRatio"] = ratio_setting.GetCompletionRatio(modelName)
	if ratio, ok := ratio_setting.GetCacheRatio(modelName); ok {
		values["CacheRatio"] = ratio
	}
	if ratio, ok := ratio_setting.GetCreateCacheRatio(modelName); ok {
		values["CreateCacheRatio"] = ratio
	}
	if ratio, ok := ratio_setting.GetImageRatio(modelName); ok {
		values["ImageRatio"] = ratio
	}
	if _, configured := ratio_setting.GetAudioRatioCopy()[modelName]; configured {
		values["AudioRatio"] = ratio_setting.GetAudioRatio(modelName)
	}
	if _, configured := ratio_setting.GetAudioCompletionRatioCopy()[modelName]; configured {
		values["AudioCompletionRatio"] = ratio_setting.GetAudioCompletionRatio(modelName)
	}
	mode := billing_setting.GetBillingMode(modelName)
	if mode == billing_setting.BillingModeTieredExpr {
		values["billing_setting.billing_mode"] = mode
		if expr, ok := billing_setting.GetBillingExpr(modelName); ok {
			values["billing_setting.billing_expr"] = expr
		}
	}
	variants := make(map[string]any)
	for key, expression := range billing_setting.GetPluginBillingExprCopy() {
		plugin, exprModel, ok := billing_setting.SplitPluginBillingExprKey(key)
		if ok && exprModel == modelName {
			variants[plugin] = expression
		}
	}
	if len(variants) > 0 {
		values[billing_setting.PluginBillingExprOption] = variants
	}
	return values
}

func pricingFloat(value any) (float64, bool) {
	switch v := value.(type) {
	case float64:
		return v, true
	case float32:
		return float64(v), true
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case jsonNumber:
		f, err := v.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}

type jsonNumber interface{ Float64() (float64, error) }

func pricingVersionOf(values model.PricingValues, tenantVersion int64, fromDB bool) string {
	base := model.ModelPricingVersion(values)
	if fromDB {
		return fmt.Sprintf("%s:%d", base, tenantVersion)
	}
	return fmt.Sprintf("%s:inline", base)
}

func currentTenantPricingRevision() int64 {
	if model.DB == nil {
		return 0
	}
	revision, err := model.SyncTopicTenantPricingRevision()
	if err != nil {
		return 0
	}
	return revision
}

func buildTenantPricingCacheKey(req TenantPriceRequest, billingModel string, revision int64) string {
	return fmt.Sprintf("%d|%s|%s|%s|%s|%s|%d|%d|%d",
		req.TenantID, billingModel, req.UserGroup, req.UsingGroup, req.PluginKey, req.MappedModel,
		req.RequestedProviderTenantID, revision, tenantPricingCacheSchemaVersion)
}

func loadTenantPricingCache(key string) (*ResolvedTenantPrice, bool) {
	value, ok := tenantPricingCache.Load(key)
	if !ok {
		return nil, false
	}
	entry, ok := value.(tenantPricingCacheEntry)
	if !ok || entry.price == nil {
		return nil, false
	}
	return entry.price, true
}

func storeTenantPricingCache(key string, revision int64, price *ResolvedTenantPrice) {
	tenantPricingCache.Store(key, tenantPricingCacheEntry{revision: revision, price: price})
}

// InvalidateTenantPricingCache drops all cached resolutions. Writes that bump
// SyncTopicTenantPricing also change the revision key; this helper is for
// explicit invalidation after local configuration reloads.
func InvalidateTenantPricingCache() {
	tenantPricingCache.Range(func(key, _ any) bool {
		tenantPricingCache.Delete(key)
		return true
	})
}

func isMissingSchemaError(err error) bool {
	if err == nil {
		return false
	}
	text := strings.ToLower(err.Error())
	for _, needle := range []string{"no such table", "does not exist", "has no column", "unknown column", "no such column"} {
		if strings.Contains(text, needle) {
			return true
		}
	}
	return false
}

// EnsureFinitePrice rejects non-finite or negative resolved prices.
func EnsureFinitePrice(value float64) error {
	if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
		return fmt.Errorf("price must be a finite non-negative number")
	}
	return nil
}

// PluginBillingExprConfigured reports whether pluginKey has a configured
// plugin-specific billing expression for modelName.
func PluginBillingExprConfigured(ctx context.Context, tenantID int64, pluginKey, modelName string) (bool, error) {
	if pluginKey == "" || strings.TrimSpace(modelName) == "" {
		return false, nil
	}
	resolved, err := ResolveTenantPrice(ctx, TenantPriceRequest{TenantID: tenantID, ModelName: modelName})
	if err != nil {
		return false, err
	}
	_, ok := resolved.PluginBillingExpr(pluginKey)
	return ok, nil
}

// TenantBillingModeForModel returns the resolved billing mode for a model.
func TenantBillingModeForModel(ctx context.Context, tenantID int64, modelName string) (string, error) {
	resolved, err := ResolveTenantPrice(ctx, TenantPriceRequest{TenantID: tenantID, ModelName: modelName})
	if err != nil {
		return "", err
	}
	return resolved.BillingMode, nil
}

// ValidateResolvedPriceBounds enforces the model's token price policy against
// every reachable price branch. Token-priced models without active policy rows
// are rejected; per-call pricing has no Token unit price and remains exempt.
func ValidateResolvedPriceBounds(resolved *ResolvedTenantPrice) (string, error) {
	if resolved == nil || model.DB == nil || !model.DB.Migrator().HasTable(&model.ModelTokenPricePolicy{}) {
		return "", nil
	}
	ranges, ok := model.TokenPriceRangesForPricingValues(resolved.BillingModelName, resolved.Values, resolved.UsageSchema)
	if !ok {
		return "", fmt.Errorf("%w: model %s price branches cannot be statically proven bounded", model.ErrModelPricePolicyInvalid, resolved.BillingModelName)
	}
	if len(ranges) == 0 {
		return "", nil
	}
	rows := resolved.Policies
	if !resolved.HasPolicies {
		var err error
		rows, err = model.ListModelTokenPricePolicies(resolved.BillingModelName)
		if err != nil {
			return "", err
		}
	}
	return model.ValidateTokenPriceRangesWithRows(resolved.BillingModelName, ranges, rows, true)
}

// IsDefaultModelRatio reports whether ratio is the built-in default ratio for
// the model (not a tenant/platform customization).
func IsDefaultModelRatio(modelName string, ratio float64) bool {
	defaultRatio, exists := ratio_setting.GetDefaultModelRatioMap()[modelName]
	if !exists {
		return false
	}
	return defaultRatio == ratio
}
