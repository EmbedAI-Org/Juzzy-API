package controller

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

func writeSettlementRuleAdminError(c *gin.Context, err error) {
	var coverageErr *model.SettlementRuleCoverageError
	switch {
	case errors.As(err, &coverageErr):
		c.JSON(http.StatusConflict, gin.H{
			"success":         false,
			"message":         coverageErr.Error(),
			"affected_models": coverageErr.AffectedModels,
		})
	case errors.Is(err, model.ErrSettlementRuleScopeNotFound), errors.Is(err, model.ErrTenantNotFound):
		common.ApiErrorStatus(c, http.StatusNotFound, tenantErrorMessage(err))
	case errors.Is(err, model.ErrSettlementRuleInvalid),
		errors.Is(err, model.ErrSettlementRuleProviderInvalid),
		errors.Is(err, model.ErrSettlementRuleContinuity),
		errors.Is(err, model.ErrSettlementRuleScopeIdentityLocked):
		common.ApiErrorStatus(c, http.StatusBadRequest, tenantErrorMessage(err))
	default:
		writeTenantAdminError(c, err)
	}
}

func AdminListTenantSettlementRules(c *gin.Context) {
	id, ok := parseTenantIDParam(c)
	if !ok {
		return
	}
	resp, err := model.ListTenantSettlementRules(id)
	if err != nil {
		writeSettlementRuleAdminError(c, err)
		return
	}
	common.ApiSuccess(c, resp)
}

func AdminGetSettlementRuleOptions(c *gin.Context) {
	id, ok := parseTenantIDParam(c)
	if !ok {
		return
	}
	options, err := model.GetSettlementRuleOptions(id)
	if err != nil {
		writeSettlementRuleAdminError(c, err)
		return
	}
	common.ApiSuccess(c, options)
}

func AdminPublishExclusiveSettlementRule(c *gin.Context) {
	id, ok := parseTenantIDParam(c)
	if !ok {
		return
	}
	var input model.PublishExclusiveSettlementRuleInput
	if err := c.ShouldBindJSON(&input); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("invalid parameters"))
		return
	}
	view, err := model.PublishExclusiveSettlementRule(id, input)
	if err != nil {
		writeSettlementRuleAdminError(c, err)
		return
	}
	recordManageAudit(c, "tenant.exclusive_settlement_rule_publish", map[string]any{
		"tenant_id":          id,
		"scope_id":           view.Scope.Id,
		"provider_tenant_id": input.ProviderTenantID,
		"model_name":         input.ModelName,
	})
	common.ApiSuccess(c, view)
}

func AdminDisableExclusiveSettlementRule(c *gin.Context) {
	id, ok := parseTenantIDParam(c)
	if !ok {
		return
	}
	scopeID, err := strconv.ParseInt(c.Param("scopeId"), 10, 64)
	if err != nil || scopeID <= 0 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("invalid scope id"))
		return
	}
	view, err := model.DisableExclusiveSettlementRule(id, scopeID)
	if err != nil {
		writeSettlementRuleAdminError(c, err)
		return
	}
	recordManageAudit(c, "tenant.exclusive_settlement_rule_disable", map[string]any{
		"tenant_id": id,
		"scope_id":  scopeID,
	})
	common.ApiSuccess(c, view)
}
