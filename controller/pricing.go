package controller

import (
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
	switch tenant.Type {
	case model.TenantTypeDistributor:
		out := make([]model.Pricing, len(pricing))
		copy(out, pricing)
		for i := range out {
			resolved, resolveErr := service.ResolveTenantPrice(c.Request.Context(), service.TenantPriceRequest{
				TenantID: tenantID, ModelName: out[i].ModelName, UserGroup: userGroup,
			})
			if resolveErr != nil {
				continue
			}
			out[i].ProviderVariants = nil
			out[i].BillingPluginVariants = nil
			out[i].PricingVersion = resolved.PricingVersion
			out[i].ModelPrice = resolved.ModelPrice
			out[i].ModelRatio = resolved.ModelRatio
			out[i].CompletionRatio = resolved.CompletionRatio
			if resolved.UsePrice {
				out[i].QuotaType = 1
			}
			if resolved.CacheRatio > 0 {
				ratio := resolved.CacheRatio
				out[i].CacheRatio = &ratio
			}
			if resolved.CreateCacheRatio > 0 {
				ratio := resolved.CreateCacheRatio
				out[i].CreateCacheRatio = &ratio
			}
			if resolved.ImageRatio > 0 {
				ratio := resolved.ImageRatio
				out[i].ImageRatio = &ratio
			}
			if resolved.AudioRatio > 0 {
				ratio := resolved.AudioRatio
				out[i].AudioRatio = &ratio
			}
			if resolved.AudioCompletionRatio > 0 {
				ratio := resolved.AudioCompletionRatio
				out[i].AudioCompletionRatio = &ratio
			}
			out[i].BillingMode = resolved.BillingMode
			out[i].BillingExpr = resolved.BillingExpr
		}
		return out
	case model.TenantTypePlatform:
		out := make([]model.Pricing, len(pricing))
		copy(out, pricing)
		for i := range out {
			decision, decisionErr := model.ResolveModelAccess(tenantID, out[i].ModelName)
			if decisionErr != nil || decision == nil || len(decision.ProviderTenantIds) == 0 {
				continue
			}
			variants := make([]model.PricingProviderVariant, 0, len(decision.ProviderTenantIds))
			for _, providerID := range decision.ProviderTenantIds {
				row, rowErr := model.GetTenantModelPricing(providerID, out[i].ModelName)
				if rowErr != nil {
					continue
				}
				config, configErr := model.ParseTenantPriceConfig(row.PriceConfig)
				if configErr != nil || len(config) == 0 {
					continue
				}
				variant := model.PricingProviderVariant{
					ProviderTenantId: providerID,
					ModelPrice:       out[i].ModelPrice,
					ModelRatio:       out[i].ModelRatio,
					CompletionRatio:  out[i].CompletionRatio,
					BillingMode:      out[i].BillingMode,
					BillingExpr:      out[i].BillingExpr,
				}
				if value, ok := config["ModelPrice"].(float64); ok {
					variant.ModelPrice = value
					variant.ModelRatio = 0
				}
				if value, ok := config["ModelRatio"].(float64); ok {
					variant.ModelRatio = value
					variant.ModelPrice = 0
				}
				if value, ok := config["CompletionRatio"].(float64); ok {
					variant.CompletionRatio = value
				}
				if value, ok := config["billing_setting.billing_mode"].(string); ok {
					variant.BillingMode = value
				}
				if value, ok := config["billing_setting.billing_expr"].(string); ok {
					variant.BillingExpr = value
				}
				if provider, providerErr := model.GetTenantById(providerID); providerErr == nil {
					variant.ProviderName = provider.Name
				}
				variants = append(variants, variant)
			}
			if len(variants) > 0 {
				out[i].ProviderVariants = variants
			}
		}
		return out
	default:
		return pricing
	}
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
		"pricing_version":    "a42d372ccf0b5dd13ecf71203521f9d2",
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
