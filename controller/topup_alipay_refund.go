package controller

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
	"github.com/go-pay/gopay"
	alipayv3 "github.com/go-pay/gopay/alipay/v3"
	"github.com/shopspring/decimal"
)

const (
	alipayRefundDecisionSuccess = "success"
	alipayRefundDecisionFailed  = "failed"
	alipayRefundDecisionUnknown = "unknown"

	alipayRefundTimeout = 10 * time.Second
)

// alipayRefundRequestNotifies 跟踪后台发送的退款申请管理员通知，便于测试等待发送完成。
var alipayRefundRequestNotifies sync.WaitGroup

// alipayRefundNotifyTimeout 限制单个管理员退款申请通知的发送总时长。
var alipayRefundNotifyTimeout = 10 * time.Second

type AlipayRefundApplyRequest struct {
	TradeNo string `json:"trade_no"`
}

type AlipayRefundApproveRequest struct {
	TradeNo string `json:"trade_no"`
	Force   bool   `json:"force"`
}

type AlipayRefundRejectRequest struct {
	TradeNo string `json:"trade_no"`
	Reason  string `json:"reason"`
}

type alipayRefundDecision struct {
	result  string
	code    string
	message string
}

type alipayRefundProcessResult struct {
	Status      string
	RefundQuota int
}

func ApplyAlipayTopUpRefund(c *gin.Context) {
	var req AlipayRefundApplyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	req.TradeNo = strings.TrimSpace(req.TradeNo)
	if req.TradeNo == "" {
		common.ApiErrorT(c, "Top-up order does not exist")
		return
	}

	topUp, refundQuota, err := model.ApplyTopUpRefund(c.GetInt("id"), req.TradeNo)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	tradeNo := topUp.TradeNo
	userId := topUp.UserId
	money := topUp.Money
	provider := topUp.PaymentProvider
	if provider == model.PaymentProviderWechat {
		wechatRefundNotifies.Go(func() {
			notifyWechatRefundRequested(tradeNo, userId, money, refundQuota)
		})
	} else {
		alipayRefundRequestNotifies.Go(func() {
			notifyAlipayRefundRequested(tradeNo, userId, money, refundQuota)
		})
	}
	common.ApiSuccessT(c, "Refund request submitted", gin.H{
		"trade_no":      topUp.TradeNo,
		"refund_status": topUp.RefundStatus,
		"refund_quota":  refundQuota,
	})
}

func notifyAlipayRefundRequested(tradeNo string, userId int, money float64, refundQuota int) {
	user, err := model.GetUserById(userId, false)
	if err != nil {
		common.SysLog(common.LogText("failed to load alipay refund requester user_id=%d trade_no=%s: %s", userId, tradeNo, err.Error()))
		return
	}
	params := map[string]any{
		"TradeNo":  tradeNo,
		"Username": user.Username,
		"UserId":   userId,
		"Amount":   fmt.Sprintf("%.2f", money),
		"Quota":    logger.FormatQuota(refundQuota),
	}
	sentCount := service.NotifyAdminsWithTimeout(dto.NotifyTypeTopupRefund, alipayRefundNotifyTimeout, func(lang string) (string, string) {
		return i18n.Translate(lang, i18n.MsgTopupRefundRequestSubject),
			i18n.Translate(lang, i18n.MsgTopupRefundRequestContent, params)
	})
	common.SysLog(common.LogText("alipay refund request notifications sent: %d trade_no=%s", sentCount, tradeNo))
}

func GetAlipayTopUpRefundRequests(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	keyword := c.Query("keyword")
	status := c.Query("status")
	rows, total, err := model.GetTopUpRefundRequests(keyword, status, pageInfo)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(rows)
	common.ApiSuccess(c, pageInfo)
}

func GetAlipayTopUpRefundPendingCount(c *gin.Context) {
	count, err := model.GetTopUpRefundPendingCount()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, count)
}

func RejectAlipayTopUpRefund(c *gin.Context) {
	var req AlipayRefundRejectRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	req.TradeNo = strings.TrimSpace(req.TradeNo)
	if req.TradeNo == "" {
		common.ApiErrorT(c, "Top-up order does not exist")
		return
	}

	LockOrder(req.TradeNo)
	defer UnlockOrder(req.TradeNo)

	topUp, err := model.RejectTopUpRefund(req.TradeNo, req.Reason)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	refundQuota, _ := model.CalculateTopUpRefundQuota(topUp)
	recordManageAudit(c, "user.topup_refund_reject", map[string]any{
		"trade_no":       topUp.TradeNo,
		"target_user_id": topUp.UserId,
		"amount":         fmt.Sprintf("%.2f", topUp.Money),
		"quota":          refundQuota,
		"reason":         topUp.RefundRejectReason,
	})
	common.ApiSuccessT(c, "Refund request rejected", gin.H{
		"trade_no":      topUp.TradeNo,
		"refund_status": topUp.RefundStatus,
	})
}

func ApproveAlipayTopUpRefund(c *gin.Context) {
	var req AlipayRefundApproveRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	req.TradeNo = strings.TrimSpace(req.TradeNo)
	if req.TradeNo == "" {
		common.ApiErrorT(c, "Top-up order does not exist")
		return
	}

	LockOrder(req.TradeNo)
	defer UnlockOrder(req.TradeNo)

	topUp := model.GetTopUpByTradeNo(req.TradeNo)
	if topUp == nil || (topUp.PaymentProvider != model.PaymentProviderAlipay && topUp.PaymentProvider != model.PaymentProviderWechat) {
		common.ApiErrorT(c, "Refund request not found")
		return
	}

	switch topUp.RefundStatus {
	case model.RefundStatusRefunded:
		common.ApiSuccessT(c, "Order has already been refunded", gin.H{
			"trade_no":         topUp.TradeNo,
			"refund_status":    topUp.RefundStatus,
			"already_refunded": true,
		})
		return
	case model.RefundStatusRefunding:
		if topUp.PaymentProvider == model.PaymentProviderWechat {
			outcome, err := processWechatTopUpRefund(c.Request.Context(), topUp, c.ClientIP(), wechatClientProvider())
			if err != nil {
				common.ApiError(c, err)
				return
			}
			respondWechatRefundOutcome(c, topUp.TradeNo, outcome)
			return
		}
		outcome, err := processAlipayTopUpRefund(c.Request.Context(), topUp, c.ClientIP(), alipayClientProvider())
		if err != nil {
			common.ApiError(c, err)
			return
		}
		respondAlipayRefundOutcome(c, topUp.TradeNo, outcome)
		return
	case model.RefundStatusPending:
	default:
		common.ApiError(c, model.ErrTopUpRefundNotPending)
		return
	}

	if topUp.PaymentProvider == model.PaymentProviderWechat {
		client := wechatClientProvider()
		if client == nil {
			common.ApiErrorT(c, "WeChat Pay client is not configured")
			return
		}
		start, err := model.StartTopUpRefund(req.TradeNo, req.Force)
		if err != nil {
			if errors.Is(err, model.ErrTopUpRefundAlreadyRefunded) {
				common.ApiSuccessT(c, "Order has already been refunded", gin.H{
					"trade_no":         req.TradeNo,
					"refund_status":    model.RefundStatusRefunded,
					"already_refunded": true,
				})
				return
			}
			if errors.Is(err, model.ErrTopUpRefundRefunding) {
				latest := model.GetTopUpByTradeNo(req.TradeNo)
				if latest != nil && latest.RefundStatus == model.RefundStatusRefunding {
					outcome, processErr := processWechatTopUpRefund(c.Request.Context(), latest, c.ClientIP(), client)
					if processErr != nil {
						common.ApiError(c, processErr)
						return
					}
					respondWechatRefundOutcome(c, latest.TradeNo, outcome)
					return
				}
			}
			common.ApiError(c, err)
			return
		}
		outcome, err := processWechatTopUpRefund(c.Request.Context(), start.TopUp, c.ClientIP(), client)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		if outcome.Status == model.RefundStatusRefunded || outcome.Status == model.RefundStatusRefunding {
			action := "user.topup_refund_approve"
			if req.Force {
				action = "user.topup_refund_force_approve"
			}
			recordManageAudit(c, action, map[string]any{
				"trade_no":       start.TopUp.TradeNo,
				"target_user_id": start.TopUp.UserId,
				"amount":         fmt.Sprintf("%.2f", start.TopUp.Money),
				"quota":          start.RefundQuota,
				"force":          req.Force,
				"provider":       model.PaymentProviderWechat,
			})
		}
		respondWechatRefundOutcome(c, start.TopUp.TradeNo, outcome)
		return
	}

	client := alipayClientProvider()
	if client == nil {
		common.ApiError(c, common.NewMessage("Alipay client is not configured"))
		return
	}

	start, err := model.StartTopUpRefund(req.TradeNo, req.Force)
	if err != nil {
		if errors.Is(err, model.ErrTopUpRefundAlreadyRefunded) {
			common.ApiSuccessT(c, "Order has already been refunded", gin.H{
				"trade_no":         req.TradeNo,
				"refund_status":    model.RefundStatusRefunded,
				"already_refunded": true,
			})
			return
		}
		if errors.Is(err, model.ErrTopUpRefundRefunding) {
			latest := model.GetTopUpByTradeNo(req.TradeNo)
			if latest != nil && latest.RefundStatus == model.RefundStatusRefunding {
				outcome, processErr := processAlipayTopUpRefund(c.Request.Context(), latest, c.ClientIP(), client)
				if processErr != nil {
					common.ApiError(c, processErr)
					return
				}
				respondAlipayRefundOutcome(c, latest.TradeNo, outcome)
				return
			}
		}
		common.ApiError(c, err)
		return
	}

	outcome, err := processAlipayTopUpRefund(c.Request.Context(), start.TopUp, c.ClientIP(), client)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if outcome.Status == model.RefundStatusRefunded || outcome.Status == model.RefundStatusRefunding {
		action := "user.topup_refund_approve"
		if req.Force {
			action = "user.topup_refund_force_approve"
		}
		recordManageAudit(c, action, map[string]any{
			"trade_no":       start.TopUp.TradeNo,
			"target_user_id": start.TopUp.UserId,
			"amount":         fmt.Sprintf("%.2f", start.TopUp.Money),
			"quota":          start.RefundQuota,
			"force":          req.Force,
		})
	}
	respondAlipayRefundOutcome(c, start.TopUp.TradeNo, outcome)
}

func respondAlipayRefundOutcome(c *gin.Context, tradeNo string, outcome *alipayRefundProcessResult) {
	data := gin.H{
		"trade_no":      tradeNo,
		"refund_status": outcome.Status,
		"refund_quota":  outcome.RefundQuota,
	}
	if outcome.Status == model.RefundStatusRefunded {
		common.ApiSuccessT(c, "Refund completed", data)
		return
	}
	common.ApiSuccessT(c, "Refund is processing. Please retry later.", data)
}

func processAlipayTopUpRefund(ctx context.Context, topUp *model.TopUp, callerIp string, client *alipayv3.ClientV3) (*alipayRefundProcessResult, error) {
	refundQuota, err := model.CalculateTopUpRefundQuota(topUp)
	if err != nil {
		return nil, err
	}
	if client == nil {
		return nil, common.NewMessage("Alipay client is not configured")
	}

	decision := requestAlipayRefund(ctx, client, topUp)
	switch decision.result {
	case alipayRefundDecisionSuccess:
		updatedTopUp, changed, err := model.MarkAlipayTopUpRefunded(topUp.TradeNo)
		if err != nil {
			return nil, err
		}
		if changed {
			model.RecordTopupLog(updatedTopUp.UserId, common.NewMessage(
				"Alipay refund succeeded, quota deducted: {{quota}}, refund amount: {{amount}}",
				map[string]any{
					"quota":  logger.FormatQuota(refundQuota),
					"amount": fmt.Sprintf("%.2f", updatedTopUp.Money),
				},
			), callerIp, updatedTopUp.PaymentMethod, model.PaymentProviderAlipay)
		}
		return &alipayRefundProcessResult{Status: model.RefundStatusRefunded, RefundQuota: refundQuota}, nil
	case alipayRefundDecisionFailed:
		_, restoredQuota, restoreErr := model.RestoreAlipayTopUpRefund(topUp.TradeNo)
		if restoreErr != nil {
			logger.LogError(ctx, common.LogText("Alipay refund failed and quota restore failed trade_no=%s code=%q message=%q error=%q", topUp.TradeNo, decision.code, decision.message, restoreErr.Error()))
			return nil, common.NewMessage("Alipay refund failed and user quota could not be restored; please check manually")
		}
		logger.LogWarn(ctx, common.LogText("Alipay refund failed, order returned to pending trade_no=%s code=%q message=%q restored_quota=%d", topUp.TradeNo, decision.code, decision.message, restoredQuota))
		reason := strings.TrimSpace(decision.code)
		if message := strings.TrimSpace(decision.message); message != "" {
			if reason != "" {
				reason += ": " + message
			} else {
				reason = message
			}
		}
		if reason == "" {
			reason = "unknown error"
		}
		return nil, common.NewMessage(
			"Alipay refund failed: {{reason}}; user quota has been restored",
			map[string]any{"reason": reason},
		)
	default:
		logger.LogWarn(ctx, common.LogText("Alipay refund result is pending confirmation trade_no=%s code=%q message=%q", topUp.TradeNo, decision.code, decision.message))
		return &alipayRefundProcessResult{Status: model.RefundStatusRefunding, RefundQuota: refundQuota}, nil
	}
}

func requestAlipayRefund(ctx context.Context, client *alipayv3.ClientV3, topUp *model.TopUp) alipayRefundDecision {
	refundAmount := decimal.NewFromFloat(topUp.Money).Round(2)
	if !refundAmount.IsPositive() {
		return alipayRefundDecision{result: alipayRefundDecisionFailed, message: "invalid refund amount"}
	}
	bm := gopay.BodyMap{}
	bm.Set("out_trade_no", topUp.TradeNo)
	bm.Set("refund_amount", refundAmount.StringFixed(2))
	bm.Set("out_request_no", topUp.TradeNo)

	refundCtx, cancel := context.WithTimeout(ctx, alipayRefundTimeout)
	defer cancel()
	rsp, err := client.TradeRefund(refundCtx, bm)
	if err != nil {
		logger.LogWarn(ctx, common.LogText("Alipay refund request failed trade_no=%s error=%q", topUp.TradeNo, err.Error()))
		return alipayRefundDecision{result: alipayRefundDecisionUnknown, message: err.Error()}
	}
	if rsp == nil {
		logger.LogWarn(ctx, common.LogText("Alipay refund request returned empty response trade_no=%s", topUp.TradeNo))
		return alipayRefundDecision{result: alipayRefundDecisionUnknown}
	}
	if rsp.StatusCode == http.StatusOK {
		if strings.EqualFold(strings.TrimSpace(rsp.FundChange), "Y") {
			logger.LogInfo(ctx, common.LogText("Alipay refund succeeded trade_no=%s refund_fee=%s", topUp.TradeNo, rsp.RefundFee))
			return alipayRefundDecision{result: alipayRefundDecisionSuccess}
		}
		logger.LogWarn(ctx, common.LogText("Alipay refund returned ambiguous fund_change trade_no=%s fund_change=%q", topUp.TradeNo, rsp.FundChange))
		return queryAlipayRefund(ctx, client, topUp, refundAmount)
	}

	code := strings.TrimSpace(rsp.ErrResponse.Code)
	message := strings.TrimSpace(rsp.ErrResponse.Message)
	logger.LogWarn(ctx, common.LogText("Alipay refund request rejected trade_no=%s status=%d code=%q message=%q", topUp.TradeNo, rsp.StatusCode, code, message))
	if code == "" || strings.EqualFold(code, "ACQ.SYSTEM_ERROR") || rsp.StatusCode >= http.StatusInternalServerError || rsp.StatusCode == http.StatusTooManyRequests {
		return queryAlipayRefund(ctx, client, topUp, refundAmount)
	}
	return alipayRefundDecision{result: alipayRefundDecisionFailed, code: code, message: message}
}

func queryAlipayRefund(ctx context.Context, client *alipayv3.ClientV3, topUp *model.TopUp, expectedAmount decimal.Decimal) alipayRefundDecision {
	bm := gopay.BodyMap{}
	bm.Set("out_trade_no", topUp.TradeNo)
	bm.Set("out_request_no", topUp.TradeNo)

	queryCtx, cancel := context.WithTimeout(ctx, alipayRefundTimeout)
	defer cancel()
	rsp, err := client.TradeFastPayRefundQuery(queryCtx, bm)
	if err != nil {
		logger.LogWarn(ctx, common.LogText("Alipay refund query failed trade_no=%s error=%q", topUp.TradeNo, err.Error()))
		return alipayRefundDecision{result: alipayRefundDecisionUnknown, message: err.Error()}
	}
	if rsp == nil {
		logger.LogWarn(ctx, common.LogText("Alipay refund query returned empty response trade_no=%s", topUp.TradeNo))
		return alipayRefundDecision{result: alipayRefundDecisionUnknown}
	}
	if rsp.StatusCode != http.StatusOK {
		code := strings.TrimSpace(rsp.ErrResponse.Code)
		message := strings.TrimSpace(rsp.ErrResponse.Message)
		logger.LogWarn(ctx, common.LogText("Alipay refund query rejected trade_no=%s status=%d code=%q message=%q", topUp.TradeNo, rsp.StatusCode, code, message))
		return alipayRefundDecision{result: alipayRefundDecisionUnknown, code: code, message: message}
	}

	refundStatus := strings.TrimSpace(rsp.RefundStatus)
	if strings.EqualFold(refundStatus, "REFUND_SUCCESS") {
		if rawAmount := strings.TrimSpace(rsp.RefundAmount); rawAmount != "" {
			amount, parseErr := decimal.NewFromString(rawAmount)
			if parseErr != nil || !amount.Equal(expectedAmount) {
				logger.LogError(ctx, common.LogText("Alipay refund query amount mismatch trade_no=%s refund_amount=%q expected_amount=%s", topUp.TradeNo, rawAmount, expectedAmount.StringFixed(2)))
				return alipayRefundDecision{result: alipayRefundDecisionUnknown}
			}
		}
		return alipayRefundDecision{result: alipayRefundDecisionSuccess}
	}
	if strings.EqualFold(refundStatus, "REFUND_FAIL") || strings.EqualFold(refundStatus, "REFUND_CLOSED") {
		return alipayRefundDecision{result: alipayRefundDecisionFailed, code: refundStatus, message: rsp.ErrResponse.Message}
	}
	return alipayRefundDecision{result: alipayRefundDecisionUnknown, message: refundStatus}
}
