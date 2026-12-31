package controller

import (
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
)

func usablePerfMetricGroups(c *gin.Context) []string {
	userGroup := common.GetContextKeyString(c, constant.ContextKeyUserGroup)
	usableGroups := service.GetUserUsableGroups(userGroup)
	// A non-nil empty list restricts the metrics query to zero groups.
	groups := make([]string, 0, len(usableGroups))
	for group := range usableGroups {
		if group == "auto" || ratio_setting.ContainsGroupRatio(group) {
			groups = append(groups, group)
		}
	}
	return groups
}

func GetPerfMetricsSummary(c *gin.Context) {
	getPerfMetricsSummary(c, perfMetricGroups(c))
}

// perfMetricGroups scopes performance metrics to the groups a caller may see.
// Tenant owners aggregate every group configured for the entry tenant instead
// of only the owner's own user group; model discoverability still fences the
// returned models in tenantDiscoverableModelSet.
func perfMetricGroups(c *gin.Context) []string {
	if _, owner := ownerTenantScope(c); owner {
		return append(lo.Keys(ratio_setting.GetGroupRatioCopy()), "auto")
	}
	return usablePerfMetricGroups(c)
}

func GetDashboardPerfMetricsSummary(c *gin.Context) {
	getPerfMetricsSummary(c, append(lo.Keys(ratio_setting.GetGroupRatioCopy()), "auto"))
}

func perfMetricsTenantID(c *gin.Context) int64 {
	// 0 means the request had no tenant resolver context (legacy unit tests);
	// production requests always carry the resolved tenant id.
	return middleware.EntryTenantID(c)
}

func getPerfMetricsSummary(c *gin.Context, groups []string) {
	hours := 24
	if rawHours := c.Query("hours"); rawHours != "" {
		if parsed, err := strconv.Atoi(rawHours); err == nil {
			hours = parsed
		}
	}

	recentModels := c.QueryArray("recent_model")
	if len(recentModels) > perfmetrics.MaxRecentModels {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	set, ok, setErr := tenantDiscoverableModelSet(c, groups)
	if setErr != nil {
		common.ApiError(c, setErr)
		return
	}
	if ok {
		result, err := perfmetrics.QuerySummaryAllForTenantModels(perfMetricsTenantID(c), hours, groups, set, recentModels...)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": true, "data": result})
		return
	}
	result, err := perfmetrics.QuerySummaryAllForTenant(perfMetricsTenantID(c), hours, groups, recentModels...)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    result,
	})
}

func GetPerfMetrics(c *gin.Context) {
	modelName := c.Query("model")
	if modelName == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "model is required",
		})
		return
	}

	hours := 24
	if rawHours := c.Query("hours"); rawHours != "" {
		if parsed, err := strconv.Atoi(rawHours); err == nil {
			hours = parsed
		}
	}

	groups := perfMetricGroups(c)
	if set, ok, setErr := tenantDiscoverableModelSet(c, groups); setErr != nil {
		common.ApiError(c, setErr)
		return
	} else if ok {
		if _, allowed := set[modelName]; !allowed {
			common.ApiErrorStatus(c, http.StatusNotFound, common.NewMessage("model not available"))
			return
		}
	}
	result, err := perfmetrics.Query(perfmetrics.QueryParams{
		CustomerTenantID: perfMetricsTenantID(c),
		Model:            modelName,
		Group:            c.Query("group"),
		Hours:            hours,
		AllowedGroups:    groups,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    result,
	})
}
