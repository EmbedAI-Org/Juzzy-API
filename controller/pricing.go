package controller

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
)

func filterPricingByUsableGroups(pricing []model.Pricing, usableGroup map[string]string) []model.Pricing {
	if len(pricing) == 0 {
		return pricing
	}
	if len(usableGroup) == 0 {
		return []model.Pricing{}
	}

	filtered := make([]model.Pricing, 0, len(pricing))
	for _, item := range pricing {
		// The pricing cache is shared by all viewers.
		groups := make([]string, 0, len(item.EnableGroup))
		for _, group := range item.EnableGroup {
			if _, ok := usableGroup[group]; ok || group == "all" {
				groups = append(groups, group)
			}
		}
		if len(groups) > 0 {
			item.EnableGroup = groups
			filtered = append(filtered, item)
		}
	}
	return filtered
}

func applyResolvedPluginVariants(item *model.Pricing, resolved *service.ResolvedTenantPrice) {
	if resolved == nil {
		return
	}
	for i := range item.BillingPluginVariants {
		variant := &item.BillingPluginVariants[i]
		if expr, ok := resolved.PluginBillingExpr(variant.PluginKey); ok {
			variant.BillingExpr = expr
		}
	}
}

func applyResolvedPricingFields(item *model.Pricing, resolved *service.ResolvedTenantPrice) {
	if resolved == nil {
		return
	}
	item.PricingVersion = resolved.PricingVersion
	item.ModelPrice = resolved.ModelPrice
	item.ModelRatio = resolved.ModelRatio
	item.CompletionRatio = resolved.CompletionRatio
	if resolved.UsePrice {
		item.QuotaType = 1
	} else {
		item.QuotaType = 0
	}
	if resolved.CacheRatio > 0 {
		ratio := resolved.CacheRatio
		item.CacheRatio = &ratio
	}
	if resolved.CreateCacheRatio > 0 {
		ratio := resolved.CreateCacheRatio
		item.CreateCacheRatio = &ratio
	}
	if resolved.ImageRatio > 0 {
		ratio := resolved.ImageRatio
		item.ImageRatio = &ratio
	}
	if resolved.AudioRatio > 0 {
		ratio := resolved.AudioRatio
		item.AudioRatio = &ratio
	}
	if resolved.AudioCompletionRatio > 0 {
		ratio := resolved.AudioCompletionRatio
		item.AudioCompletionRatio = &ratio
	}
	item.BillingMode = resolved.BillingMode
	item.BillingExpr = resolved.BillingExpr
}

func resolvedPricingWithinBounds(resolved *service.ResolvedTenantPrice) bool {
	if resolved == nil {
		return false
	}
	_, err := service.ValidateResolvedPriceBounds(resolved)
	return err == nil
}

func applyTenantPricing(c *gin.Context, pricing []model.Pricing) []model.Pricing {
	tenantID := middleware.EntryTenantID(c)
	if tenantID <= 0 {
		return pricing
	}
	tenant, err := model.GetTenantById(tenantID)
	if err != nil || tenant == nil {
		return pricing
	}
	userGroup := common.GetContextKeyString(c, constant.ContextKeyUserGroup)
	ctx := c.Request.Context()
	switch tenant.Type {
	case model.TenantTypeDistributor:
		out := make([]model.Pricing, 0, len(pricing))
		for i := range pricing {
			resolved, resolveErr := service.ResolveTenantPrice(ctx, service.TenantPriceRequest{
				TenantID: tenantID, ModelName: pricing[i].ModelName, UserGroup: userGroup, UsingGroup: userGroup,
			})
			if resolveErr != nil || !resolvedPricingWithinBounds(resolved) {
				continue
			}
			item := pricing[i]
			applyResolvedPricingFields(&item, resolved)
			item.ProviderVariants = nil
			item.BillingPluginVariants = nil
			out = append(out, item)
		}
		return out
	case model.TenantTypePlatform:
		out := make([]model.Pricing, 0, len(pricing))
		for i := range pricing {
			item := pricing[i]
			resolved, resolveErr := service.ResolveTenantPrice(ctx, service.TenantPriceRequest{
				TenantID: tenantID, ModelName: item.ModelName, UserGroup: userGroup, UsingGroup: userGroup,
			})
			if resolveErr != nil || !resolvedPricingWithinBounds(resolved) {
				continue
			}
			applyResolvedPricingFields(&item, resolved)
			applyResolvedPluginVariants(&item, resolved)
			providerIDs, providerErr := model.AuthorizedProviderTenantIdsForModel(tenantID, item.ModelName)
			if providerErr != nil {
				return pricing
			}
			item.ProviderVariants = nil
			variants := make([]model.PricingProviderVariant, 0, len(providerIDs))
			for _, providerID := range providerIDs {
				if providerID == tenantID {
					continue
				}
				variantResolved, variantErr := service.ResolveTenantPrice(ctx, service.TenantPriceRequest{
					TenantID: tenantID, ModelName: item.ModelName, UserGroup: userGroup, UsingGroup: userGroup,
					RequestedProviderTenantID: providerID,
				})
				if variantErr != nil || !resolvedPricingWithinBounds(variantResolved) {
					continue
				}
				variant := model.PricingProviderVariant{
					ProviderTenantId: providerID,
					ModelPrice:       variantResolved.ModelPrice,
					ModelRatio:       variantResolved.ModelRatio,
					CompletionRatio:  variantResolved.CompletionRatio,
					BillingMode:      variantResolved.BillingMode,
					BillingExpr:      variantResolved.BillingExpr,
				}
				if provider, providerErr := model.GetTenantById(providerID); providerErr == nil {
					variant.ProviderName = provider.Name
				}
				variants = append(variants, variant)
			}
			if len(variants) > 0 {
				item.ProviderVariants = variants
			}
			out = append(out, item)
		}
		return out
	case model.TenantTypeComputeCenter:
		out := make([]model.Pricing, 0, len(pricing))
		for i := range pricing {
			resolved, resolveErr := service.ResolveTenantPrice(ctx, service.TenantPriceRequest{
				TenantID: tenantID, ModelName: pricing[i].ModelName, UserGroup: userGroup, UsingGroup: userGroup,
			})
			if resolveErr != nil || !resolvedPricingWithinBounds(resolved) {
				continue
			}
			item := pricing[i]
			applyResolvedPricingFields(&item, resolved)
			applyResolvedPluginVariants(&item, resolved)
			item.ProviderVariants = nil
			out = append(out, item)
		}
		return out
	default:
		return pricing
	}
}

func computePricingVersion(pricing []model.Pricing, groupRatio map[string]float64) string {
	payload, err := common.Marshal(map[string]any{
		"pricing":     pricing,
		"group_ratio": groupRatio,
	})
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

func GetPricing(c *gin.Context) {
	userGroup := common.GetContextKeyString(c, constant.ContextKeyUserGroup)
	usableGroup := service.GetUserUsableGroups(userGroup)
	pricing := filterPricingByUsableGroups(model.GetPricing(), usableGroup)
	if set, ok, setErr := tenantDiscoverableModelSet(c, lo.Keys(usableGroup)); setErr != nil {
		common.ApiError(c, setErr)
		return
	} else if ok {
		filtered := make([]model.Pricing, 0, len(pricing))
		for _, item := range pricing {
			if _, allowed := set[item.ModelName]; allowed {
				filtered = append(filtered, item)
			}
		}
		pricing = filtered
	}
	pricing = applyTenantPricing(c, pricing)
	groupRatio := ratio_setting.GetGroupRatioCopy()
	for group := range groupRatio {
		if _, ok := usableGroup[group]; !ok {
			delete(groupRatio, group)
			continue
		}
		if userGroup != "" {
			if ratio, ok := ratio_setting.GetGroupGroupRatio(userGroup, group); ok {
				groupRatio[group] = ratio
			}
		}
	}

	c.JSON(200, gin.H{
		"success":            true,
		"data":               pricing,
		"vendors":            model.GetVendors(),
		"group_ratio":        groupRatio,
		"usable_group":       usableGroup,
		"supported_endpoint": model.GetSupportedEndpointMap(),
		"auto_groups":        service.GetUserAutoGroup(userGroup),
		"model_order":        service.BuildModelSquareOrder(pricing),
		"pricing_version":    computePricingVersion(pricing, groupRatio),
	})
}

type modelSquareUsage struct {
	ModelName  string `json:"model_name"`
	Icon       string `json:"icon,omitempty"`
	VendorName string `json:"vendor_name,omitempty"`
	VendorIcon string `json:"vendor_icon,omitempty"`
	Requests   int64  `json:"requests"`
	Tokens     int64  `json:"tokens"`
}

// GetModelSquareUsage lists every model of the model square, whichever group
// can see it, with its usage for the order preview.
func GetModelSquareUsage(c *gin.Context) {
	days := c.DefaultQuery("days", "7")
	if err := operation_setting.ValidateModelSquareOption("model_square_setting.sort_days", days); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, err)
		return
	}
	dayCount, _ := strconv.Atoi(days)
	totals, err := service.GetModelUsageTotals(dayCount)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	usage := make(map[string]model.ModelUsageTotal, len(totals))
	for _, total := range totals {
		usage[total.ModelName] = total
	}
	pricing := model.GetPricing()
	vendors := make(map[int]model.PricingVendor)
	for _, vendor := range model.GetVendors() {
		vendors[vendor.ID] = vendor
	}
	rows := make([]modelSquareUsage, 0, len(pricing))
	for _, item := range pricing {
		vendor := vendors[item.VendorID]
		total := usage[item.ModelName]
		rows = append(rows, modelSquareUsage{
			ModelName:  item.ModelName,
			Icon:       item.Icon,
			VendorName: vendor.Name,
			VendorIcon: vendor.Icon,
			Requests:   total.Requests,
			Tokens:     total.Tokens,
		})
	}
	common.ApiSuccess(c, rows)
}

func ResetModelRatio(c *gin.Context) {
	defaultStr := ratio_setting.DefaultModelRatio2JSONString()
	err := model.UpdateOption("ModelRatio", defaultStr)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	err = ratio_setting.UpdateModelRatioByJSONString(defaultStr)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccessT(c, "Model ratios reset", nil)
}
