package controller

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

type tenantModelCatalogItem struct {
	ModelName    string                     `json:"model_name"`
	Model        string                     `json:"model"`
	Description  string                     `json:"description,omitempty"`
	Icon         string                     `json:"icon,omitempty"`
	Tags         string                     `json:"tags,omitempty"`
	GlobalStatus int                        `json:"global_status"`
	Status       string                     `json:"status"`
	RootLocked   bool                       `json:"root_locked"`
	StatusReason string                     `json:"status_reason"`
	SortOrder    int                        `json:"sort_order"`
	DisplayText  string                     `json:"display_text"`
	SourcePolicy string                     `json:"source_policy"`
	Version      int64                      `json:"version"`
	Sources      []model.TenantModelSource  `json:"sources"`
	Access       *model.ModelAccessDecision `json:"access"`
}

func buildTenantModelCatalog(tenantID int64) ([]tenantModelCatalogItem, error) {
	models, err := model.GetAllModels(0, 10000)
	if err != nil {
		return nil, err
	}
	rows, err := model.ListTenantModels(tenantID)
	if err != nil {
		return nil, err
	}
	sources, err := model.ListTenantModelSources(tenantID, "")
	if err != nil {
		return nil, err
	}
	rowByModel := make(map[string]model.TenantModel, len(rows))
	for _, row := range rows {
		rowByModel[row.ModelName] = row
	}
	sourcesByModel := make(map[string][]model.TenantModelSource)
	for _, source := range sources {
		sourcesByModel[source.ModelName] = append(sourcesByModel[source.ModelName], source)
	}
	tenant, err := model.GetTenantById(tenantID)
	if err != nil {
		return nil, err
	}
	items := make([]tenantModelCatalogItem, 0, len(models)+len(rows))
	seen := make(map[string]struct{}, len(models))
	appendItem := func(name string, meta *model.Model) {
		item := tenantModelCatalogItem{ModelName: name, Model: name, Sources: []model.TenantModelSource{}}
		if meta != nil {
			item.Description = meta.Description
			item.Icon = meta.Icon
			item.Tags = meta.Tags
			item.GlobalStatus = meta.Status
		}
		if row, ok := rowByModel[name]; ok {
			item.Status = row.Status
			item.RootLocked = row.RootLocked
			item.StatusReason = row.StatusReason
			item.SortOrder = row.SortOrder
			item.DisplayText = row.DisplayText
			item.SourcePolicy = row.SourcePolicy
			item.Version = row.Version
		} else if tenant.Type == model.TenantTypeDistributor {
			item.Status = model.TenantModelStatusDelisted
		} else {
			item.Status = model.TenantModelStatusListed
		}
		if srcs, ok := sourcesByModel[name]; ok {
			item.Sources = srcs
		}
		if decision, derr := model.ResolveModelAccess(tenantID, name); derr == nil {
			item.Access = decision
		}
		items = append(items, item)
	}
	for _, meta := range models {
		if meta == nil {
			continue
		}
		seen[meta.ModelName] = struct{}{}
		appendItem(meta.ModelName, meta)
	}
	for _, row := range rows {
		if _, ok := seen[row.ModelName]; ok {
			continue
		}
		// Keep rows whose public model was removed visible to management so
		// root can clean up or restore them.
		appendItem(row.ModelName, nil)
	}
	return items, nil
}

func GetTenantModelCatalog(c *gin.Context) {
	tenantID := tenantEntryID(c)
	items, err := buildTenantModelCatalog(tenantID)
	if err != nil {
		writeTenantOwnerError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"items": items, "total": len(items)})
}

type tenantModelUpdateRequest struct {
	Status       string `json:"status"`
	StatusReason string `json:"status_reason"`
	SortOrder    int    `json:"sort_order"`
	DisplayText  string `json:"display_text"`
	SourcePolicy string `json:"source_policy"`
	Version      *int64 `json:"version"`
	RootLocked   *bool  `json:"root_locked"`
}

func handleTenantModelUpdate(c *gin.Context, tenantID int64, rootOperator bool) {
	modelName := strings.TrimSpace(c.Param("modelName"))
	if modelName == "" {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("model name is required"))
		return
	}
	var req tenantModelUpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiError(c, err)
		return
	}
	input := model.TenantModelInput{
		Status:       req.Status,
		StatusReason: req.StatusReason,
		SortOrder:    req.SortOrder,
		DisplayText:  req.DisplayText,
		SourcePolicy: req.SourcePolicy,
		Version:      req.Version,
	}
	if rootOperator {
		input.RootLocked = req.RootLocked
	}
	updated, err := model.UpsertTenantModel(tenantID, modelName, input, rootOperator)
	if err != nil {
		writeTenantModelAdminError(c, err)
		return
	}
	recordManageAudit(c, "tenant.model_update", map[string]any{
		"tenant_id":   tenantID,
		"model_name":  modelName,
		"status":      updated.Status,
		"root_locked": updated.RootLocked,
	})
	common.ApiSuccess(c, gin.H{"item": updated})
}

func UpdateTenantModel(c *gin.Context) {
	tenantID := tenantEntryID(c)
	tenant, err := model.GetTenantById(tenantID)
	if err != nil {
		writeTenantOwnerError(c, err)
		return
	}
	rootOperator := tenant.Type == model.TenantTypePlatform && c.GetInt("role") >= common.RoleRootUser
	handleTenantModelUpdate(c, tenantID, rootOperator)
}

type tenantModelSourceRequest struct {
	Status               string `json:"status"`
	PlatformAutoDispatch bool   `json:"platform_auto_dispatch"`
	AcceptConfirmRef     string `json:"accept_confirm_ref"`
	ConfirmBy            int    `json:"confirm_by"`
}

func handleTenantModelSourceUpsert(c *gin.Context, tenantID int64) {
	modelName := strings.TrimSpace(c.Param("modelName"))
	providerID, err := strconv.ParseInt(c.Param("providerTenantId"), 10, 64)
	if err != nil || providerID <= 0 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("invalid provider tenant id"))
		return
	}
	var req tenantModelSourceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiError(c, err)
		return
	}
	source, err := model.UpsertTenantModelSource(tenantID, modelName, providerID, model.TenantModelSourceInput{
		Status:               req.Status,
		PlatformAutoDispatch: req.PlatformAutoDispatch,
		AcceptConfirmRef:     req.AcceptConfirmRef,
		ConfirmBy:            req.ConfirmBy,
	})
	if err != nil {
		writeTenantModelAdminError(c, err)
		return
	}
	recordManageAudit(c, "tenant.model_source_update", map[string]any{
		"tenant_id":          tenantID,
		"model_name":         modelName,
		"provider_tenant_id": providerID,
		"status":             source.Status,
	})
	common.ApiSuccess(c, gin.H{"source": source})
}

func handleTenantModelSourceDelete(c *gin.Context, tenantID int64) {
	modelName := strings.TrimSpace(c.Param("modelName"))
	providerID, err := strconv.ParseInt(c.Param("providerTenantId"), 10, 64)
	if err != nil || providerID <= 0 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("invalid provider tenant id"))
		return
	}
	if err := model.DeleteTenantModelSource(tenantID, modelName, providerID); err != nil {
		writeTenantModelAdminError(c, err)
		return
	}
	recordManageAudit(c, "tenant.model_source_delete", map[string]any{
		"tenant_id":          tenantID,
		"model_name":         modelName,
		"provider_tenant_id": providerID,
	})
	common.ApiSuccess(c, gin.H{"deleted": true})
}

func UpsertTenantModelSource(c *gin.Context) {
	handleTenantModelSourceUpsert(c, tenantEntryID(c))
}

func DeleteTenantModelSource(c *gin.Context) {
	handleTenantModelSourceDelete(c, tenantEntryID(c))
}

// Root admin endpoints work on an explicit tenant id.

func AdminGetTenantModels(c *gin.Context) {
	tenantID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || tenantID <= 0 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("invalid tenant id"))
		return
	}
	if _, err := model.GetTenantById(tenantID); err != nil {
		writeTenantAdminError(c, err)
		return
	}
	items, err := buildTenantModelCatalog(tenantID)
	if err != nil {
		writeTenantAdminError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"items": items, "total": len(items)})
}

func AdminUpdateTenantModel(c *gin.Context) {
	tenantID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || tenantID <= 0 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("invalid tenant id"))
		return
	}
	handleTenantModelUpdate(c, tenantID, true)
}

func AdminUpsertTenantModelSource(c *gin.Context) {
	tenantID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || tenantID <= 0 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("invalid tenant id"))
		return
	}
	handleTenantModelSourceUpsert(c, tenantID)
}

func AdminDeleteTenantModelSource(c *gin.Context) {
	tenantID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || tenantID <= 0 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("invalid tenant id"))
		return
	}
	handleTenantModelSourceDelete(c, tenantID)
}

func writeTenantModelAdminError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, model.ErrTenantModelRootLocked), errors.Is(err, model.ErrTenantModelRuleNotCovered):
		common.ApiErrorStatus(c, http.StatusForbidden, tenantErrorMessage(err))
	case errors.Is(err, model.ErrTenantModelVersionConflict):
		common.ApiErrorStatus(c, http.StatusConflict, tenantErrorMessage(err))
	case errors.Is(err, model.ErrTenantModelInvalid), errors.Is(err, model.ErrTenantModelSourceInvalid):
		common.ApiErrorStatus(c, http.StatusBadRequest, tenantErrorMessage(err))
	case errors.Is(err, model.ErrTenantModelNotFound):
		common.ApiErrorStatus(c, http.StatusNotFound, tenantErrorMessage(err))
	default:
		writeTenantAdminError(c, err)
	}
}

// GetUserModelCenters lists the active compute centers a user on the platform
// main site may explicitly pin for a model. Distributor and compute-center
// paths always receive an empty list (X-Compute-Center is platform-only).
func GetUserModelCenters(c *gin.Context) {
	entryTenant := middleware.EntryTenantID(c)
	if entryTenant <= 0 {
		common.ApiSuccess(c, gin.H{"items": []gin.H{}})
		return
	}
	tenant, err := model.GetTenantById(entryTenant)
	if err != nil || tenant.Type != model.TenantTypePlatform {
		common.ApiSuccess(c, gin.H{"items": []gin.H{}})
		return
	}
	modelName := strings.TrimSpace(c.Query("model"))
	if modelName == "" {
		common.ApiSuccess(c, gin.H{"items": []gin.H{}})
		return
	}
	sources, err := model.ListTenantModelSources(entryTenant, modelName)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	items := make([]gin.H, 0, len(sources))
	for _, source := range sources {
		if source.Status != model.TenantModelSourceActive || source.ProviderTenantId == entryTenant {
			continue
		}
		ok, _, checkErr := model.CheckRequestedProviderAccess(entryTenant, modelName, source.ProviderTenantId)
		if checkErr != nil || !ok {
			continue
		}
		provider, getErr := model.GetTenantById(source.ProviderTenantId)
		if getErr != nil || provider.DeletedAt.Valid || provider.Status != model.TenantStatusEnabled {
			continue
		}
		items = append(items, gin.H{
			"id":   provider.Id,
			"code": provider.Code,
			"name": provider.Name,
		})
	}
	common.ApiSuccess(c, gin.H{"items": items})
}
