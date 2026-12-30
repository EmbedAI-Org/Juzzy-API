package controller

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func writeWalletFundingError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, model.ErrCompensationDisabled),
		errors.Is(err, model.ErrCompensationLimitInvalid),
		errors.Is(err, model.ErrCompensationSingleLimitExceeded),
		errors.Is(err, model.ErrCompensationMonthlyLimitExceeded),
		errors.Is(err, model.ErrCompensationReasonRequired),
		errors.Is(err, model.ErrCompensationIdempotencyRequired),
		errors.Is(err, model.ErrCompensationInvalidQuota),
		errors.Is(err, model.ErrCompensationTargetInvalid),
		errors.Is(err, model.ErrWalletFundingSourceRequired),
		errors.Is(err, model.ErrInvalidTopUpQuota),
		errors.Is(err, model.ErrTopUpQuotaLimitExceeded),
		errors.Is(err, model.ErrWalletQuotaLimitExceeded):
		common.ApiErrorStatus(c, http.StatusBadRequest, err)
	case errors.Is(err, model.ErrCompensationTenantMismatch),
		errors.Is(err, model.ErrWalletTenantMismatch):
		common.ApiErrorStatus(c, http.StatusForbidden, err)
	case errors.Is(err, model.ErrTenantNotFound),
		errors.Is(err, model.ErrWalletHoldNotFound),
		errors.Is(err, model.ErrWalletLotNotFound),
		errors.Is(err, gorm.ErrRecordNotFound):
		common.ApiErrorStatus(c, http.StatusNotFound, err)
	case errors.Is(err, model.ErrCompensationIdempotencyConflict),
		errors.Is(err, model.ErrWalletFrozen),
		errors.Is(err, model.ErrWalletProjectionMismatch),
		errors.Is(err, model.ErrWalletHoldStillMismatch):
		common.ApiErrorStatus(c, http.StatusConflict, err)
	default:
		common.ApiError(c, err)
	}
}

func GetUserWalletSummary(c *gin.Context) {
	userID := c.GetInt("id")
	tenantID := currentTenantID(c)
	summary, err := model.GetWalletSummary(tenantID, userID)
	if err != nil {
		writeWalletFundingError(c, err)
		return
	}
	common.ApiSuccess(c, summary)
}

func GetUserWalletLedger(c *gin.Context) {
	userID := c.GetInt("id")
	tenantID := currentTenantID(c)
	page, _ := strconv.Atoi(c.DefaultQuery("p", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 100 {
		pageSize = 20
	}
	items, total, err := model.ListWalletFundingActions(tenantID, userID, page, pageSize)
	if err != nil {
		writeWalletFundingError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"items":     items,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

func AdminGetCompensationLimits(c *gin.Context) {
	status, err := model.GetCompensationLimitsStatus()
	if err != nil {
		writeWalletFundingError(c, err)
		return
	}
	common.ApiSuccess(c, status)
}

func AdminUpdateCompensationLimits(c *gin.Context) {
	var req struct {
		SingleLimitMinor  int64 `json:"single_limit_minor"`
		MonthlyLimitMinor int64 `json:"monthly_limit_minor"`
	}
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("invalid request payload"))
		return
	}
	cfg, err := model.UpdateCompensationLimitConfig(req.SingleLimitMinor, req.MonthlyLimitMinor, c.GetInt("id"))
	if err != nil {
		writeWalletFundingError(c, err)
		return
	}
	recordManageAudit(c, "wallet.compensation_limits_update", map[string]any{
		"single_limit_minor":  cfg.SingleLimitMinor,
		"monthly_limit_minor": cfg.MonthlyLimitMinor,
		"config_version":      cfg.Version,
	})
	status, err := model.GetCompensationLimitsStatus()
	if err != nil {
		writeWalletFundingError(c, err)
		return
	}
	common.ApiSuccess(c, status)
}

func AdminListManualCompensations(c *gin.Context) {
	tenantID, _ := strconv.ParseInt(strings.TrimSpace(c.Query("tenant_id")), 10, 64)
	userID, _ := strconv.Atoi(strings.TrimSpace(c.Query("user_id")))
	month := strings.TrimSpace(c.Query("month"))
	page, _ := strconv.Atoi(c.DefaultQuery("p", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 100 {
		pageSize = 20
	}
	items, total, err := model.ListManualCompensations(tenantID, userID, month, page, pageSize)
	if err != nil {
		writeWalletFundingError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"items":     items,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

func AdminIssueManualCompensation(c *gin.Context) {
	var req struct {
		TenantId       int64  `json:"tenant_id"`
		UserId         int    `json:"user_id"`
		Quota          int64  `json:"quota"`
		Reason         string `json:"reason"`
		IdempotencyKey string `json:"idempotency_key"`
	}
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("invalid request payload"))
		return
	}
	comp, lot, replay, err := service.IssueManualCompensation(model.ManualCompensationRequest{
		TenantId:       req.TenantId,
		UserId:         req.UserId,
		Quota:          req.Quota,
		Reason:         req.Reason,
		IdempotencyKey: req.IdempotencyKey,
		OperatorUserId: c.GetInt("id"),
		AuditRef:       c.GetString(common.RequestIdKey),
	})
	if err != nil {
		writeWalletFundingError(c, err)
		return
	}
	if !replay {
		recordManageAudit(c, "wallet.manual_compensation_issue", map[string]any{
			"compensation_id":      comp.Id,
			"tenant_id":            comp.TenantId,
			"user_id":              comp.UserId,
			"quota":                comp.Quota,
			"reason":               comp.Reason,
			"idempotency_key":      comp.IdempotencyKey,
			"usage_month":          comp.UsageMonth,
			"limit_config_version": comp.LimitConfigVersion,
			"funding_lot_id":       comp.FundingLotId,
		})
	}
	common.ApiSuccess(c, gin.H{
		"compensation":      comp,
		"lot":               lot,
		"idempotent_replay": replay,
	})
}

func AdminListWalletHolds(c *gin.Context) {
	status := strings.TrimSpace(c.Query("status"))
	tenantID, _ := strconv.ParseInt(strings.TrimSpace(c.Query("tenant_id")), 10, 64)
	userID, _ := strconv.Atoi(strings.TrimSpace(c.Query("user_id")))
	page, _ := strconv.Atoi(c.DefaultQuery("p", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 100 {
		pageSize = 20
	}
	items, total, pendingReplayCount, err := model.ListWalletFundingHolds(status, tenantID, userID, page, pageSize)
	if err != nil {
		writeWalletFundingError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"items":                items,
		"total":                total,
		"page":                 page,
		"page_size":            pageSize,
		"pending_replay_count": pendingReplayCount,
	})
}

func AdminReconcileWalletProjection(c *gin.Context) {
	var req struct {
		TenantId int64 `json:"tenant_id"`
		UserId   int   `json:"user_id"`
	}
	_ = common.DecodeJson(c.Request.Body, &req)
	findings, err := service.ReconcileWalletProjection(req.TenantId, req.UserId)
	if err != nil {
		writeWalletFundingError(c, err)
		return
	}
	frozenCount := 0
	for _, f := range findings {
		if f.NewlyFrozen {
			frozenCount++
		}
	}
	recordManageAudit(c, "wallet.reconcile", map[string]any{
		"tenant_id":    req.TenantId,
		"user_id":      req.UserId,
		"finding_cnt":  len(findings),
		"frozen_count": frozenCount,
	})
	common.ApiSuccess(c, gin.H{
		"items":        findings,
		"total":        len(findings),
		"frozen_count": frozenCount,
	})
}

func AdminResolveWalletHold(c *gin.Context) {
	holdID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || holdID <= 0 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("invalid hold id"))
		return
	}
	var req struct {
		Reason         string `json:"reason"`
		AdjustmentNote string `json:"adjustment_note"`
	}
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("invalid request payload"))
		return
	}
	hold, replayedCount, err := service.ResolveWalletFundingHold(holdID, c.GetInt("id"), req.Reason, req.AdjustmentNote)
	if err != nil {
		writeWalletFundingError(c, err)
		return
	}
	recordManageAudit(c, "wallet.hold_resolve", map[string]any{
		"hold_id":        hold.Id,
		"tenant_id":      hold.TenantId,
		"user_id":        hold.UserId,
		"reason":         req.Reason,
		"replayed_count": replayedCount,
	})
	common.ApiSuccess(c, gin.H{
		"hold":           hold,
		"replayed_count": replayedCount,
	})
}
