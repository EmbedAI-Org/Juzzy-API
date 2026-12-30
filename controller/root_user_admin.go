package controller

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

func RootListUsers(c *gin.Context) {
	filter := model.RootUserListFilter{
		Keyword: c.Query("keyword"),
		Tenant:  c.Query("tenant"),
	}
	if raw := strings.TrimSpace(c.Query("tenant_id")); raw != "" {
		if id, err := strconv.ParseInt(raw, 10, 64); err == nil && id > 0 {
			filter.TenantID = id
		}
	}
	if raw := strings.TrimSpace(c.Query("status")); raw != "" {
		if status, err := strconv.Atoi(raw); err == nil {
			filter.Status = &status
		}
	}
	filter.Page, _ = strconv.Atoi(c.DefaultQuery("p", "1"))
	filter.PageSize, _ = strconv.Atoi(c.DefaultQuery("page_size", "20"))
	items, total, err := model.ListRootUsers(filter)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"items":     items,
		"total":     total,
		"page":      filter.Page,
		"page_size": filter.PageSize,
	})
}

func RootSetUserStatus(c *gin.Context) {
	userID, err := strconv.Atoi(c.Param("id"))
	if err != nil || userID <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var req struct {
		Status int `json:"status"`
	}
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	user, err := model.RootSetUserStatus(c.GetInt("id"), userID, req.Status)
	if err != nil {
		writeRootUserError(c, err)
		return
	}
	recordManageAuditFor(c, user.Id, "root_user.status_update", map[string]any{
		"status":   user.Status,
		"username": user.Username,
		"tenant":   user.TenantId,
	})
	common.ApiSuccess(c, gin.H{"id": user.Id, "status": user.Status})
}

func RootResetUserPassword(c *gin.Context) {
	userID, err := strconv.Atoi(c.Param("id"))
	if err != nil || userID <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	user, revokedPATs, err := model.RootResetUserPassword(c.GetInt("id"), userID, req.Password)
	if err != nil {
		writeRootUserError(c, err)
		return
	}
	recordManageAuditFor(c, user.Id, "root_user.reset_password", map[string]any{
		"username":              user.Username,
		"revoked_access_tokens": revokedPATs,
		"tenant":                user.TenantId,
	})
	common.ApiSuccess(c, gin.H{"id": user.Id, "revoked_access_tokens": revokedPATs})
}

func writeRootUserError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, model.ErrRootUserNotFound):
		common.ApiErrorStatus(c, http.StatusNotFound, err)
	case errors.Is(err, model.ErrCannotDisableRootUser),
		errors.Is(err, model.ErrLastTenantOwner),
		errors.Is(err, common.ErrAccountPasswordLength),
		errors.Is(err, common.ErrAccountPasswordSame),
		errors.Is(err, common.ErrPasswordLegacyLimit):
		common.ApiErrorStatus(c, http.StatusBadRequest, err)
	default:
		common.ApiError(c, err)
	}
}
