package controller

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func writeRevenueReportError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, model.ErrRevenueReportInvalid):
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("invalid revenue report filter"))
	case errors.Is(err, model.ErrRevenueReportOverflow):
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("revenue report exceeds export row limit"))
	case errors.Is(err, model.ErrRevenueReportUnavailable):
		common.ApiErrorStatus(c, http.StatusServiceUnavailable, common.NewMessage("revenue report is unavailable"))
	default:
		common.ApiError(c, err)
	}
}

func parseRevenueReportFilter(c *gin.Context, defaultView string) (model.RevenueReportFilter, error) {
	filter := model.RevenueReportFilter{
		View:        strings.TrimSpace(c.DefaultQuery("view", defaultView)),
		UsagePeriod: strings.TrimSpace(c.Query("usage_period")),
		ModelName:   strings.TrimSpace(c.Query("model_name")),
		EventType:   strings.TrimSpace(c.Query("event_type")),
		EntryType:   strings.TrimSpace(c.Query("entry_type")),
		OperationId: strings.TrimSpace(c.Query("operation_id")),
	}
	for _, item := range []struct {
		key string
		dst *int64
	}{
		{"customer_tenant_id", &filter.CustomerTenantId},
		{"provider_tenant_id", &filter.ProviderTenantId},
		{"beneficiary_id", &filter.BeneficiaryId},
		{"start_timestamp", &filter.StartTimestamp},
		{"end_timestamp", &filter.EndTimestamp},
		{"created_from", &filter.CreatedFrom},
		{"created_to", &filter.CreatedTo},
	} {
		raw := strings.TrimSpace(c.Query(item.key))
		if raw == "" {
			continue
		}
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value < 0 {
			return filter, model.ErrRevenueReportInvalid
		}
		*item.dst = value
	}
	if filter.CreatedFrom > 0 && filter.CreatedTo > 0 && filter.CreatedFrom > filter.CreatedTo {
		return filter, model.ErrRevenueReportInvalid
	}
	if filter.StartTimestamp > 0 && filter.EndTimestamp > 0 && filter.StartTimestamp > filter.EndTimestamp {
		return filter, model.ErrRevenueReportInvalid
	}
	pageRaw := strings.TrimSpace(c.Query("p"))
	if pageRaw == "" {
		pageRaw = strings.TrimSpace(c.Query("page"))
	}
	if pageRaw != "" {
		value, err := strconv.Atoi(pageRaw)
		if err != nil || value <= 0 {
			return filter, model.ErrRevenueReportInvalid
		}
		filter.Page = value
	}
	pageSizeRaw := strings.TrimSpace(c.Query("page_size"))
	if pageSizeRaw != "" {
		value, err := strconv.Atoi(pageSizeRaw)
		if err != nil || value <= 0 {
			return filter, model.ErrRevenueReportInvalid
		}
		filter.PageSize = value
	}
	return filter, nil
}

func tenantRevenueReportScope(c *gin.Context) (model.RevenueReportScope, bool) {
	scope, err := service.ResolveTenantRevenueReportScope(tenantEntryID(c))
	if err != nil {
		writeTenantOwnerError(c, err)
		return model.RevenueReportScope{}, false
	}
	return scope, true
}

func writeRevenueReportCSV(c *gin.Context, scope model.RevenueReportScope, filter model.RevenueReportFilter, view string) {
	data, err := service.ExportRevenueReportCSV(scope, filter, view)
	if err != nil {
		writeRevenueReportError(c, err)
		return
	}
	filename := service.RevenueReportExportFilename(time.Now(), "revenue-report")
	c.Header("Content-Disposition", `attachment; filename="`+filename+`"`)
	c.Header("Cache-Control", "no-store")
	c.Data(http.StatusOK, "text/csv; charset=utf-8", data)
}

func GetTenantRevenueReport(c *gin.Context) {
	scope, ok := tenantRevenueReportScope(c)
	if !ok {
		return
	}
	filter, err := parseRevenueReportFilter(c, model.RevenueReportViewEvents)
	if err != nil {
		writeRevenueReportError(c, err)
		return
	}
	result, err := model.QueryRevenueReport(scope, filter)
	if err != nil {
		writeRevenueReportError(c, err)
		return
	}
	common.ApiSuccess(c, result)
}

func ExportTenantRevenueReport(c *gin.Context) {
	scope, ok := tenantRevenueReportScope(c)
	if !ok {
		return
	}
	filter, err := parseRevenueReportFilter(c, "all")
	if err != nil {
		writeRevenueReportError(c, err)
		return
	}
	writeRevenueReportCSV(c, scope, filter, filter.View)
}

func AdminGetRevenueReport(c *gin.Context) {
	scope := service.RootRevenueReportScope()
	filter, err := parseRevenueReportFilter(c, model.RevenueReportViewEvents)
	if err != nil {
		writeRevenueReportError(c, err)
		return
	}
	result, err := model.QueryRevenueReport(scope, filter)
	if err != nil {
		writeRevenueReportError(c, err)
		return
	}
	common.ApiSuccess(c, result)
}

func AdminExportRevenueReport(c *gin.Context) {
	scope := service.RootRevenueReportScope()
	filter, err := parseRevenueReportFilter(c, "all")
	if err != nil {
		writeRevenueReportError(c, err)
		return
	}
	writeRevenueReportCSV(c, scope, filter, filter.View)
}
