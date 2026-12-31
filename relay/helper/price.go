package helper

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	hosttypes "github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
)

func modelPriceNotConfiguredError(c *gin.Context, modelName string, userId int) error {
	key := i18n.MsgRelayModelPriceNotConfigured
	if model.IsAdmin(userId) {
		key = i18n.MsgRelayModelPriceNotConfiguredAdmin
	}
	return errors.New(i18n.T(c, key, map[string]any{"Model": modelName}))
}

func relayPricingTenantID(info *relaycommon.RelayInfo) int64 {
	if info == nil {
		return 0
	}
	if info.CustomerTenantId > 0 {
		return info.CustomerTenantId
	}
	return model.ResolvePlatformTenantId()
}

// HandleGroupRatio checks for "auto_group" in the context and updates the group ratio and relayInfo.UsingGroup if present
func HandleGroupRatio(ctx *gin.Context, relayInfo *relaycommon.RelayInfo) hosttypes.GroupRatioInfo {
	if autoGroup, exists := ctx.Get("auto_group"); exists {
		logger.LogDebug(ctx, "final group: %s", autoGroup)
		relayInfo.UsingGroup = autoGroup.(string)
	}
	return service.ResolveGroupRatioInfo(relayInfo.UserGroup, relayInfo.UsingGroup)
}

func resolveRelayTenantPrice(c *gin.Context, info *relaycommon.RelayInfo, modelName string, resolveModelName bool) (*service.ResolvedTenantPrice, error) {
	req := service.TenantPriceRequest{
		TenantID:                  relayPricingTenantID(info),
		ModelName:                 modelName,
		UserGroup:                 info.UserGroup,
		UsingGroup:                info.UsingGroup,
		RequestedProviderTenantID: info.RequestedProviderTenantId,
		ResolveModelName:          resolveModelName,
		EvaluatedAt:               info.StartTime,
	}
	return service.ResolveTenantPrice(requestContext(c), req)
}

func requestContext(c *gin.Context) context.Context {
	if c != nil && c.Request != nil {
		return c.Request.Context()
	}
	return context.Background()
}

func priceDataMetadata(resolved *service.ResolvedTenantPrice) hosttypes.PriceData {
	return hosttypes.PriceData{
		BillingMode:             resolved.BillingMode,
		BillingExpr:             resolved.BillingExpr,
		PricingVersion:          resolved.PricingVersion,
		TokenPricePolicyVersion: resolved.TokenPricePolicyVersion,
		QuotaPerUnit:            resolved.QuotaPerUnit,
		PricingEvaluatedAt:      resolved.PricingEvaluatedAt,
	}
}

func validateResolvedTokenPrice(c *gin.Context, info *relaycommon.RelayInfo, resolved *service.ResolvedTenantPrice) error {
	if _, err := service.ValidateResolvedPriceBounds(resolved); err != nil {
		return err
	}
	_ = c
	_ = info
	return nil
}

func ModelPriceHelper(c *gin.Context, info *relaycommon.RelayInfo, promptTokens int, meta *types.TokenCountMeta) (hosttypes.PriceData, error) {
	// The auto group may be selected before pricing; resolve it so the
	// resolved group matches what the request will be billed at.
	if autoGroup, exists := c.Get("auto_group"); exists {
		info.UsingGroup = autoGroup.(string)
	}
	resolved, err := resolveRelayTenantPrice(c, info, info.GetOriginModelName(), true)
	if err != nil {
		return hosttypes.PriceData{}, err
	}
	billingModelName := resolved.BillingModelName
	if billingModelName != "" && billingModelName != info.OriginModelName {
		info.BillingModelName = billingModelName
	}

	groupRatioInfo := service.ResolveGroupRatioInfo(info.UserGroup, info.UsingGroup)

	if resolved.BillingMode == "tiered_expr" {
		return modelPriceHelperTiered(c, info, resolved, promptTokens, meta.MaxTokens, groupRatioInfo)
	}

	if err := validateResolvedTokenPrice(c, info, resolved); err != nil {
		return hosttypes.PriceData{}, err
	}

	var preConsumedQuota int64
	var modelRatio float64
	var completionRatio float64
	var cacheRatio float64
	var imageRatio float64
	var cacheCreationRatio float64
	var cacheCreationRatio5m float64
	var cacheCreationRatio1h float64
	var cacheCreationRatio12h float64
	var audioRatio float64
	var audioCompletionRatio float64
	var freeModel bool
	preConsumeMultiplier := float64(1)
	modelPrice := resolved.ModelPrice
	usePrice := resolved.UsePrice
	if !usePrice {
		preConsumeMultiplier = resolved.PreConsumeMultiplier
		preConsumedTokens := float64(promptTokens) * preConsumeMultiplier
		modelRatio = resolved.ModelRatio
		if !resolved.ModelRatioFound {
			acceptUnsetRatio := false
			if info.UserSetting.AcceptUnsetRatioModel {
				acceptUnsetRatio = true
			}
			if !acceptUnsetRatio {
				return hosttypes.PriceData{}, modelPriceNotConfiguredError(c, billingModelName, info.UserId)
			}
		}
		completionRatio = resolved.CompletionRatio
		cacheRatio = resolved.CacheRatio
		cacheCreationRatio = resolved.CreateCacheRatio
		cacheCreationRatio5m = cacheCreationRatio
		// 固定1h和5min缓存写入价格的比例
		cacheCreationRatio1h = cacheCreationRatio * hosttypes.ClaudeCacheCreation1hMultiplier
		cacheCreationRatio12h = cacheCreationRatio * hosttypes.OpenAICacheCreation12hMultiplier
		cc5m, cc1h, cc12h, ttlErr := service.DetectRequestCacheWriteTTLs(info.Request)
		if ttlErr != nil {
			return hosttypes.PriceData{}, ttlErr
		}
		if cc5m || cc1h || cc12h {
			if err := service.ValidateLegacyCacheWriteBounds(
				billingModelName,
				modelRatio,
				groupRatioInfo.GroupRatio,
				cc5m,
				cc1h,
				cc12h,
				cacheCreationRatio5m,
				cacheCreationRatio1h,
				cacheCreationRatio12h,
			); err != nil {
				return hosttypes.PriceData{}, err
			}
		}
		imageRatio = resolved.ImageRatio
		audioRatio = resolved.AudioRatio
		audioCompletionRatio = resolved.AudioCompletionRatio
		ratio := modelRatio * groupRatioInfo.GroupRatio
		quota, err := common.QuotaFromFloatStrict(preConsumedTokens * ratio)
		if err != nil {
			return hosttypes.PriceData{}, err
		}
		preConsumedQuota = quota
		if _, image := info.Request.(*dto.ImageRequest); image {
			info.ImageQuotaBeforeGroup = preConsumedTokens * modelRatio
		}
	} else {
		if meta.ImagePriceRatio != 0 {
			modelPrice = modelPrice * meta.ImagePriceRatio
		}
		if _, image := info.Request.(*dto.ImageRequest); image {
			info.ImageQuotaBeforeGroup = modelPrice * float64(common.QuotaPerUnit)
		}
	}

	// check if free model pre-consume is disabled
	if !resolved.EnableFreeModelPreConsume {
		// if model price or ratio is 0, do not pre-consume quota
		if groupRatioInfo.GroupRatio == 0 {
			preConsumedQuota = 0
			freeModel = true
		} else if usePrice {
			if modelPrice == 0 {
				preConsumedQuota = 0
				freeModel = true
			}
		} else {
			if modelRatio == 0 {
				preConsumedQuota = 0
				freeModel = true
			}
		}
	}

	priceData := priceDataMetadata(resolved)
	priceData.FreeModel = freeModel
	priceData.ModelPrice = modelPrice
	priceData.ModelRatio = modelRatio
	priceData.CompletionRatio = completionRatio
	priceData.GroupRatioInfo = groupRatioInfo
	priceData.UsePrice = usePrice
	priceData.CacheRatio = cacheRatio
	priceData.ImageRatio = imageRatio
	priceData.AudioRatio = audioRatio
	priceData.AudioCompletionRatio = audioCompletionRatio
	priceData.CacheCreationRatio = cacheCreationRatio
	priceData.CacheCreation5mRatio = cacheCreationRatio5m
	priceData.CacheCreation1hRatio = cacheCreationRatio1h
	priceData.CacheCreation12hRatio = cacheCreationRatio12h
	priceData.QuotaToPreConsume = preConsumedQuota
	if usePrice {
		for name, ratio := range meta.BillingRatios {
			priceData.AddOtherRatio(name, ratio)
		}
	}
	if request, image := info.Request.(*dto.ImageRequest); image {
		count, err := request.ImageCount(false)
		if err != nil {
			return hosttypes.PriceData{}, err
		}
		if usePrice {
			priceData.AddOtherRatio("n", float64(count))
		}
		if !usePrice {
			quota, err := common.QuotaFromFloatStrict(priceData.ApplyOtherRatiosToFloat(info.ImageQuotaBeforeGroup * groupRatioInfo.GroupRatio))
			if err != nil {
				return hosttypes.PriceData{}, err
			}
			priceData.QuotaToPreConsume = quota
		}
	}
	if usePrice {
		quotaToPreConsume := priceData.ApplyOtherRatiosToFloat(modelPrice * float64(common.QuotaPerUnit) * groupRatioInfo.GroupRatio)
		quota, err := common.QuotaFromFloatStrict(quotaToPreConsume)
		if err != nil {
			return hosttypes.PriceData{}, err
		}
		priceData.QuotaToPreConsume = quota
	}

	applyRequestBillingBounds(info, meta, priceData, promptTokens, modelRatio, completionRatio, preConsumeMultiplier, groupRatioInfo.GroupRatio)

	if common.DebugEnabled {
		logger.LogDebug(c, "model_price_helper result: %s", priceData.ToSetting())
	}
	info.PriceData = priceData
	return priceData, nil
}

// applyRequestBillingBounds freezes the request's output limit and the
// maximum charge derived from the resolved CNY price. Unknown bounds stay nil
// so the billing operation falls back to last-order admission.
func applyRequestBillingBounds(info *relaycommon.RelayInfo, meta *types.TokenCountMeta, priceData hosttypes.PriceData, promptTokens int, modelRatio, completionRatio, preConsumeMultiplier, groupRatio float64) {
	if info == nil {
		return
	}
	if priceData.FreeModel {
		zero := int64(0)
		info.BillingMaxChargeQuota = &zero
		return
	}
	if priceData.UsePrice {
		maxCharge := priceData.QuotaToPreConsume
		info.BillingMaxChargeQuota = &maxCharge
		if meta != nil && meta.MaxTokens > 0 {
			limit := int64(meta.MaxTokens)
			info.BillingOutputLimit = &limit
		}
		return
	}
	if meta == nil || meta.MaxTokens <= 0 {
		return
	}
	maxTokens := int64(meta.MaxTokens)
	info.BillingOutputLimit = &maxTokens
	if promptTokens <= 0 || modelRatio <= 0 || groupRatio <= 0 {
		return
	}
	multiplier := preConsumeMultiplier
	if multiplier < 1 {
		multiplier = 1
	}
	ratio := modelRatio * groupRatio
	inputQuota, inputErr := common.QuotaFromFloatStrict(float64(promptTokens) * multiplier * ratio)
	outputQuota, outputErr := common.QuotaFromFloatStrict(float64(meta.MaxTokens) * completionRatio * ratio)
	if inputErr != nil || outputErr != nil {
		return
	}
	maxCharge := inputQuota + outputQuota
	if maxCharge < priceData.QuotaToPreConsume {
		maxCharge = priceData.QuotaToPreConsume
	}
	info.BillingMaxChargeQuota = &maxCharge
}

// ModelPriceHelperPerCall 按次/按量计费的 PriceHelper (MJ、Task)
func ModelPriceHelperPerCall(c *gin.Context, info *relaycommon.RelayInfo) (hosttypes.PriceData, error) {
	info.UsingGroup = resolveUsingGroup(c, info)
	resolved, err := resolveRelayTenantPrice(c, info, info.OriginModelName, false)
	if err != nil {
		return hosttypes.PriceData{}, err
	}
	groupRatioInfo := service.ResolveGroupRatioInfo(info.UserGroup, info.UsingGroup)

	modelPrice := resolved.ModelPrice
	usePrice := resolved.UsePrice
	var modelRatio float64

	if !usePrice {
		modelRatio = resolved.ModelRatio
		if !resolved.ModelRatioFound {
			acceptUnsetRatio := false
			if info.UserSetting.AcceptUnsetRatioModel {
				acceptUnsetRatio = true
			}
			if !acceptUnsetRatio {
				return hosttypes.PriceData{}, modelPriceNotConfiguredError(c, info.OriginModelName, info.UserId)
			}
		}
	}

	var quota int64
	freeModel := false

	if usePrice {
		quota, err = common.QuotaFromFloatStrict(modelPrice * float64(common.QuotaPerUnit) * groupRatioInfo.GroupRatio)
		if err != nil {
			return hosttypes.PriceData{}, err
		}
		if !resolved.EnableFreeModelPreConsume {
			if groupRatioInfo.GroupRatio == 0 || modelPrice == 0 {
				quota = 0
				freeModel = true
			}
		}
	} else {
		// 按量计费：以模型倍率的一半作为预扣额度
		quota, err = common.QuotaFromFloatStrict(modelRatio / 2 * float64(common.QuotaPerUnit) * groupRatioInfo.GroupRatio)
		if err != nil {
			return hosttypes.PriceData{}, err
		}
		modelPrice = -1
		if !resolved.EnableFreeModelPreConsume {
			if groupRatioInfo.GroupRatio == 0 || modelRatio == 0 {
				quota = 0
				freeModel = true
			}
		}
	}

	priceData := priceDataMetadata(resolved)
	priceData.FreeModel = freeModel
	priceData.ModelPrice = modelPrice
	priceData.ModelRatio = modelRatio
	priceData.UsePrice = usePrice
	priceData.Quota = quota
	priceData.GroupRatioInfo = groupRatioInfo
	if usePrice || freeModel {
		maxCharge := quota
		info.BillingMaxChargeQuota = &maxCharge
	}
	return priceData, nil
}

func resolveUsingGroup(c *gin.Context, info *relaycommon.RelayInfo) string {
	if autoGroup, exists := c.Get("auto_group"); exists {
		if group, ok := autoGroup.(string); ok && group != "" {
			return group
		}
	}
	return info.UsingGroup
}

func HasModelBillingConfig(modelName string) bool {
	resolved, err := service.ResolveTenantPrice(context.Background(), service.TenantPriceRequest{ModelName: modelName})
	if err != nil {
		return false
	}
	return resolved.HasModelBillingConfig()
}

// HasPriceOrRatioEntry reports whether name has a configured price, ratio, or
// tiered billing-mode entry after a single wildcard normalization. Self-use
// fallback does not count as a configured ratio.
func HasPriceOrRatioEntry(name string) bool {
	resolved, err := service.ResolveTenantPrice(context.Background(), service.TenantPriceRequest{ModelName: name})
	if err != nil {
		return false
	}
	if _, ok := resolved.Values["ModelPrice"]; ok {
		return true
	}
	if _, ok := resolved.Values["ModelRatio"]; ok {
		return true
	}
	return resolved.BillingMode == "tiered_expr"
}

func modelPriceHelperTiered(c *gin.Context, info *relaycommon.RelayInfo, resolved *service.ResolvedTenantPrice, promptTokens int, maxTokens int, groupRatioInfo hosttypes.GroupRatioInfo) (hosttypes.PriceData, error) {
	billingModelName := resolved.BillingModelName
	exprStr := resolved.BillingExpr
	if strings.TrimSpace(exprStr) == "" {
		return hosttypes.PriceData{}, fmt.Errorf("model %s is configured as tiered_expr but has no billing expression", billingModelName)
	}
	exprHash := billingexpr.ExprHashString(exprStr)
	usedVars := billingexpr.UsedVarsByHash(exprStr, exprHash)
	if usedVars["u"] {
		return hosttypes.PriceData{}, errors.New(i18n.T(c, i18n.MsgRelayTaskUsagePriceUnsupported, map[string]any{"Model": billingModelName}))
	}
	fixedPricing := billingexpr.UsesFixedPricingByHash(exprStr, exprHash)
	value, _ := c.Get(jsplugin.ContextKeyRelayEndpoint)
	if endpoint, ok := value.(jsplugin.PinnedEndpoint); ok && !fixedPricing {
		tenantID := relayPricingTenantID(info)
		for _, candidate := range endpoint.Candidates {
			pluginKey := candidate.Plugin.Meta.Key
			if configured, err := service.PluginBillingExprConfigured(requestContext(c), tenantID, pluginKey, endpoint.Model); err == nil && configured {
				continue
			}
			if configured, err := service.PluginBillingExprConfigured(requestContext(c), tenantID, pluginKey, endpoint.MappedModel); endpoint.MappedModel != "" && err == nil && configured {
				continue
			}
			taskBillingModel := endpoint.Model
			mode, err := service.TenantBillingModeForModel(requestContext(c), tenantID, taskBillingModel)
			if err != nil {
				return hosttypes.PriceData{}, err
			}
			if mode != "tiered_expr" {
				taskBillingModel = endpoint.MappedModel
			}
			// Task expressions return CNY; ordinary expressions return CNY per
			// million tokens. Even a constant without u() cannot safely serve both contracts.
			if taskBillingModel == billingModelName {
				return hosttypes.PriceData{}, errors.New(i18n.T(c, i18n.MsgRelaySharedTaskPriceNeedsOverride, map[string]any{"Model": billingModelName, "Plugin": pluginKey}))
			}
		}
	}
	if info.RelayFormat == types.RelayFormatOpenAIRealtime && fixedPricing {
		return hosttypes.PriceData{}, fmt.Errorf("fixed pricing is not supported for Realtime requests")
	}

	preConsumeMultiplier := resolved.PreConsumeMultiplier

	requestInput, err := ResolveIncomingBillingExprRequestInput(c, info, usedVars["param"])
	if err != nil {
		return hosttypes.PriceData{}, err
	}
	if usedVars["image_count"] {
		requestInput, err = ResolveImageBillingRequestInput(c, info, requestInput)
		if err != nil {
			return hosttypes.PriceData{}, err
		}
	}
	if requestInput.EvaluatedAt == nil && resolved.PricingEvaluatedAt > 0 {
		evaluatedAt := time.Unix(resolved.PricingEvaluatedAt, 0)
		requestInput.EvaluatedAt = &evaluatedAt
	}
	headers, params := billingexpr.RequestReferences(exprStr)
	frozenContext := billingexpr.SnapshotRequestInput(requestInput, headers, params)

	rawCost, trace, err := billingexpr.RunExprByHashWithRequest(exprStr, exprHash, billingexpr.TokenParams{
		P:   float64(promptTokens),
		C:   0,
		Len: float64(promptTokens),
	}, billingexpr.RestoreRequestInput(frozenContext, requestInput.Usage))
	if err != nil {
		return hosttypes.PriceData{}, fmt.Errorf("model %s tiered expr run failed: %w", billingModelName, err)
	}

	// Expression coefficients are CNY per 1M tokens; convert to quota.
	quotaBeforeGroup := rawCost / 1_000_000 * float64(common.QuotaPerUnit)
	// Scale the reservation, preserving the expression's context-length tier
	// and leaving actual settlement and fixed request prices unchanged.
	if trace.BillingUnit != billingexpr.BillingUnitRequest {
		quotaBeforeGroup *= preConsumeMultiplier
	}
	preConsumedQuota, err := billingexpr.QuotaRoundStrict(quotaBeforeGroup * groupRatioInfo.GroupRatio)
	if err != nil {
		return hosttypes.PriceData{}, err
	}

	if err := validateResolvedTokenPrice(c, info, resolved); err != nil {
		return hosttypes.PriceData{}, err
	}

	freeModel := false
	if !resolved.EnableFreeModelPreConsume {
		if groupRatioInfo.GroupRatio == 0 {
			preConsumedQuota = 0
			freeModel = true
		}
	}
	if freeModel {
		zero := int64(0)
		info.BillingMaxChargeQuota = &zero
	} else if fixedPricing {
		// Pure request pricing does not depend on output tokens, so the
		// estimate is also the exact maximum charge.
		maxQuota := preConsumedQuota
		info.BillingMaxChargeQuota = &maxQuota
		if maxTokens > 0 {
			limit := int64(maxTokens)
			info.BillingOutputLimit = &limit
		}
	} else if maxTokens > 0 {
		limit := int64(maxTokens)
		info.BillingOutputLimit = &limit
		// Without an input-token estimate the max charge cannot be bounded;
		// leave it nil so admission falls back to last-order instead of
		// capping real usage at an estimate that only covers output tokens.
		if promptTokens > 0 && trace.BillingUnit != billingexpr.BillingUnitRequest {
			maxRaw, _, maxErr := billingexpr.RunExprByHashWithRequest(exprStr, exprHash, billingexpr.TokenParams{
				P:   float64(promptTokens),
				C:   float64(maxTokens),
				Len: float64(promptTokens + maxTokens),
			}, billingexpr.RestoreRequestInput(frozenContext, requestInput.Usage))
			if maxErr == nil {
				maxQuotaBeforeGroup := maxRaw / 1_000_000 * float64(common.QuotaPerUnit)
				if maxQuota, qerr := billingexpr.QuotaRoundStrict(maxQuotaBeforeGroup * groupRatioInfo.GroupRatio); qerr == nil {
					if maxQuota < preConsumedQuota {
						maxQuota = preConsumedQuota
					}
					info.BillingMaxChargeQuota = &maxQuota
				}
			}
		}
	}

	snapshot := &billingexpr.BillingSnapshot{
		EstimatedImageCount:       trace.ImageCount,
		BillingMode:               "tiered_expr",
		ModelName:                 billingModelName,
		ExprString:                exprStr,
		ExprHash:                  exprHash,
		GroupRatio:                groupRatioInfo.GroupRatio,
		EstimatedPromptTokens:     promptTokens,
		EstimatedCompletionTokens: 0,
		PreConsumeMultiplier:      preConsumeMultiplier,
		EstimatedQuotaBeforeGroup: quotaBeforeGroup,
		EstimatedQuotaAfterGroup:  preConsumedQuota,
		EstimatedTier:             trace.MatchedTier,
		EstimatedBillingUnit:      trace.BillingUnit,
		EstimatedFixedPrice:       trace.FixedPrice,
		QuotaPerUnit:              common.QuotaPerUnit,
		ExprVersion:               billingexpr.ExprVersion(exprStr),
		PricingVersion:            resolved.PricingVersion,
		PricingEvaluatedAt:        resolved.PricingEvaluatedAt,
		RequestContext:            &frozenContext,
		TokenPricePolicyVersion:   resolved.TokenPricePolicyVersion,
	}
	info.TieredBillingSnapshot = snapshot
	info.BillingRequestInput = &requestInput

	priceData := priceDataMetadata(resolved)
	priceData.FreeModel = freeModel
	priceData.GroupRatioInfo = groupRatioInfo
	priceData.QuotaToPreConsume = preConsumedQuota

	logger.LogDebug(c, "model_price_helper_tiered result: model=%s preConsume=%d quotaBeforeGroup=%.2f groupRatio=%.2f tier=%s", billingModelName, preConsumedQuota, quotaBeforeGroup, groupRatioInfo.GroupRatio, trace.MatchedTier)

	info.PriceData = priceData
	return priceData, nil
}
