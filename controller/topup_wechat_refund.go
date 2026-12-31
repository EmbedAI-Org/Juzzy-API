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
	"github.com/QuantumNous/new-api/setting"

	"github.com/gin-gonic/gin"
	"github.com/go-pay/gopay"
	wechatv3 "github.com/go-pay/gopay/wechat/v3"
)

const (
	wechatRefundDecisionSuccess  = "success"
	wechatRefundDecisionFailed   = "failed"
	wechatRefundDecisionUnknown  = "unknown"
	wechatRefundDecisionAbnormal = "abnormal"

	wechatRefundStatusSuccess    = "SUCCESS"
	wechatRefundStatusClosed     = "CLOSED"
	wechatRefundStatusProcessing = "PROCESSING"
	wechatRefundStatusAbnormal   = "ABNORMAL"

	wechatRefundTimeout = 10 * time.Second

	wechatRefundAbnormalReason = "ABNORMAL: WeChat refund is abnormal, please handle it in the WeChat Pay merchant platform"
	wechatRefundClosedReason   = "CLOSED: WeChat refund was closed"
)

type wechatRefundDecision struct {
	result  string
	code    string
	message string
	reason  string
}

type wechatRefundProcessResult struct {
	Status      string
	RefundQuota int
}

// wechatRefundNotifies 跟踪后台发送的微信退款管理员通知，便于测试等待发送完成。
var wechatRefundNotifies sync.WaitGroup

// wechatRefundNotifyTimeout 限制单个管理员微信退款通知的发送总时长。
var wechatRefundNotifyTimeout = 10 * time.Second

func truncateWechatRefundReason(reason string) string {
	reason = strings.TrimSpace(reason)
	runes := []rune(reason)
	if len(runes) > 255 {
		return string(runes[:255])
	}
	return reason
}

func notifyWechatRefundRequested(tradeNo string, userId int, money float64, refundQuota int) {
	user, err := model.GetUserById(userId, false)
	if err != nil {
		common.SysLog(common.LogText("failed to load wechat refund requester user_id=%d trade_no=%s: %s", userId, tradeNo, err.Error()))
		return
	}
	params := map[string]any{
		"TradeNo":  tradeNo,
		"Username": user.Username,
		"UserId":   userId,
		"Amount":   fmt.Sprintf("%.2f", money),
		"Quota":    logger.FormatQuota(refundQuota),
	}
	sentCount := service.NotifyAdminsWithTimeout(dto.NotifyTypeTopupRefund, wechatRefundNotifyTimeout, func(lang string) (string, string) {
		return i18n.Translate(lang, i18n.MsgWechatRefundRequestSubject),
			i18n.Translate(lang, i18n.MsgWechatRefundRequestContent, params)
	})
	common.SysLog(common.LogText("wechat refund request notifications sent: %d trade_no=%s", sentCount, tradeNo))
}

func notifyWechatRefundAbnormal(tradeNo string, userId int, money float64, refundNo string, reason string) {
	params := map[string]any{
		"TradeNo":  tradeNo,
		"UserId":   userId,
		"Amount":   fmt.Sprintf("%.2f", money),
		"RefundNo": refundNo,
		"Reason":   reason,
	}
	sentCount := service.NotifyAdminsWithTimeout(dto.NotifyTypeTopupRefund, wechatRefundNotifyTimeout, func(lang string) (string, string) {
		return i18n.Translate(lang, i18n.MsgWechatRefundAbnormalSubject),
			i18n.Translate(lang, i18n.MsgWechatRefundAbnormalContent, params)
	})
	common.SysLog(common.LogText("wechat refund abnormal notifications sent: %d trade_no=%s", sentCount, tradeNo))
}

func notifyWechatRefundFailed(tradeNo string, userId int, money float64, refundNo string, reason string) {
	params := map[string]any{
		"TradeNo":  tradeNo,
		"UserId":   userId,
		"Amount":   fmt.Sprintf("%.2f", money),
		"RefundNo": refundNo,
		"Reason":   reason,
	}
	sentCount := service.NotifyAdminsWithTimeout(dto.NotifyTypeTopupRefund, wechatRefundNotifyTimeout, func(lang string) (string, string) {
		return i18n.Translate(lang, i18n.MsgWechatRefundFailedSubject),
			i18n.Translate(lang, i18n.MsgWechatRefundFailedContent, params)
	})
	common.SysLog(common.LogText("wechat refund failed notifications sent: %d trade_no=%s", sentCount, tradeNo))
}

func recordWechatRefundAudit(action string, topUp *model.TopUp, refundReason string, restoredQuota int) {
	params := map[string]any{
		"trade_no":       topUp.TradeNo,
		"target_user_id": topUp.UserId,
		"amount":         fmt.Sprintf("%.2f", topUp.Money),
		"refund_no":      topUp.RefundNo,
		"reason":         refundReason,
	}
	if restoredQuota > 0 {
		params["restored_quota"] = restoredQuota
	}
	model.RecordOperationAuditLog(
		0,
		common.RoleRootUser,
		fmt.Sprintf("wechat refund event %s trade_no=%s", action, topUp.TradeNo),
		"",
		action,
		params,
		nil,
		nil,
	)
}

func isTransientWechatRefundError(httpStatus int, code string) bool {
	if httpStatus >= http.StatusInternalServerError || httpStatus == http.StatusTooManyRequests {
		return true
	}
	switch strings.ToUpper(strings.TrimSpace(code)) {
	case "", "SYSTEM_ERROR", "FREQUENCY_LIMITED", "SERVICE_UNAVAILABLE":
		return true
	default:
		return false
	}
}

func validateWechatRefundResponseIdentity(topUp *model.TopUp, outRefundNo, outTradeNo, transactionId string, amountTotal, amountRefund int, currency string) error {
	if outRefundNo != "" && outRefundNo != topUp.RefundNo {
		return errors.New("out_refund_no mismatch")
	}
	if outTradeNo != "" && outTradeNo != topUp.TradeNo {
		return errors.New("out_trade_no mismatch")
	}
	if transactionId != "" && topUp.ProviderTradeNo != "" && transactionId != topUp.ProviderTradeNo {
		return errors.New("transaction_id mismatch")
	}
	if topUp.PayMoneyFen <= 0 || int64(amountTotal) != topUp.PayMoneyFen || int64(amountRefund) != topUp.PayMoneyFen {
		return errors.New("amount mismatch")
	}
	if currency != wechatCurrencyCNY {
		return errors.New("currency mismatch")
	}
	return nil
}

// requestWechatRefund 调用微信退款申请接口。返回值只区分明确拒绝/异常/结果不明，
// 200 受理不代表退款成功，调用方仍需主动查询确认。
func requestWechatRefund(ctx context.Context, client *wechatv3.ClientV3, topUp *model.TopUp) wechatRefundDecision {
	if topUp.RefundNo == "" {
		return wechatRefundDecision{result: wechatRefundDecisionFailed, reason: "missing refund number"}
	}
	if topUp.PayMoneyFen <= 0 {
		return wechatRefundDecision{result: wechatRefundDecisionFailed, reason: "invalid payment amount"}
	}
	bm := gopay.BodyMap{}
	bm.Set("out_trade_no", topUp.TradeNo)
	bm.Set("out_refund_no", topUp.RefundNo)
	if _, refundNotifyURL := wechatNotifyURLs(); setting.ValidateWechatNotifyURL(refundNotifyURL) == nil {
		bm.Set("notify_url", refundNotifyURL)
	}
	bm.Set("amount", gopay.BodyMap{
		"refund":   topUp.PayMoneyFen,
		"total":    topUp.PayMoneyFen,
		"currency": wechatCurrencyCNY,
	})

	traceCtx, meta := withWechatRequestMeta(ctx)
	callCtx, cancel := context.WithTimeout(traceCtx, wechatRefundTimeout)
	defer cancel()
	rsp, err := client.V3Refund(callCtx, bm)
	requestID := meta.getRequestID()
	if err != nil {
		logger.LogWarn(ctx, common.LogText("WeChat refund request failed trade_no=%s refund_no=%s%s error=%q", topUp.TradeNo, topUp.RefundNo, wechatRequestLogSuffix(requestID), sanitizeWechatLogValue(err.Error())))
		return wechatRefundDecision{result: wechatRefundDecisionUnknown}
	}
	if rsp == nil {
		logger.LogWarn(ctx, common.LogText("WeChat refund request returned empty response trade_no=%s refund_no=%s%s", topUp.TradeNo, topUp.RefundNo, wechatRequestLogSuffix(requestID)))
		return wechatRefundDecision{result: wechatRefundDecisionUnknown}
	}
	if rsp.Code != wechatv3.Success {
		code := strings.TrimSpace(rsp.ErrResponse.Code)
		message := strings.TrimSpace(rsp.ErrResponse.Message)
		errorText := wechatErrorText(code, message)
		logger.LogWarn(ctx, common.LogText("WeChat refund request rejected trade_no=%s refund_no=%s%s status=%d error=%q", topUp.TradeNo, topUp.RefundNo, wechatRequestLogSuffix(requestID), rsp.Code, errorText))
		if isTransientWechatRefundError(rsp.Code, code) {
			return wechatRefundDecision{result: wechatRefundDecisionUnknown, code: code, message: message}
		}
		if errorText == "" {
			errorText = "request rejected"
		}
		return wechatRefundDecision{result: wechatRefundDecisionFailed, code: code, message: message, reason: errorText}
	}
	if response := rsp.Response; response != nil {
		total, refund, currency := 0, 0, ""
		if response.Amount != nil {
			total, refund, currency = response.Amount.Total, response.Amount.Refund, response.Amount.Currency
		}
		if err := validateWechatRefundResponseIdentity(topUp, response.OutRefundNo, response.OutTradeNo, response.TransactionId, total, refund, currency); err != nil {
			logger.LogError(ctx, common.LogText("WeChat refund response mismatch trade_no=%s refund_no=%s%s reason=%s", topUp.TradeNo, topUp.RefundNo, wechatRequestLogSuffix(requestID), err.Error()))
			return wechatRefundDecision{result: wechatRefundDecisionUnknown, reason: err.Error()}
		}
		switch strings.ToUpper(strings.TrimSpace(response.Status)) {
		case wechatRefundStatusClosed:
			logger.LogWarn(ctx, common.LogText("WeChat refund accepted but closed trade_no=%s refund_no=%s%s", topUp.TradeNo, topUp.RefundNo, wechatRequestLogSuffix(requestID)))
			return wechatRefundDecision{result: wechatRefundDecisionFailed, reason: wechatRefundClosedReason}
		case wechatRefundStatusAbnormal:
			logger.LogWarn(ctx, common.LogText("WeChat refund accepted but abnormal trade_no=%s refund_no=%s%s", topUp.TradeNo, topUp.RefundNo, wechatRequestLogSuffix(requestID)))
			return wechatRefundDecision{result: wechatRefundDecisionAbnormal, reason: wechatRefundAbnormalReason}
		}
	}
	logger.LogInfo(ctx, common.LogText("WeChat refund accepted trade_no=%s refund_no=%s%s", topUp.TradeNo, topUp.RefundNo, wechatRequestLogSuffix(requestID)))
	return wechatRefundDecision{result: wechatRefundDecisionUnknown, message: "accepted"}
}

// queryWechatRefund 主动查询微信退款单状态并核对退款单号/金额/币种。
func queryWechatRefund(ctx context.Context, client *wechatv3.ClientV3, topUp *model.TopUp) wechatRefundDecision {
	if topUp.RefundNo == "" {
		return wechatRefundDecision{result: wechatRefundDecisionUnknown}
	}
	traceCtx, meta := withWechatRequestMeta(ctx)
	queryCtx, cancel := context.WithTimeout(traceCtx, wechatRefundTimeout)
	defer cancel()
	rsp, err := client.V3RefundQuery(queryCtx, topUp.RefundNo, nil)
	requestID := meta.getRequestID()
	if err != nil {
		logger.LogWarn(ctx, common.LogText("WeChat refund query failed trade_no=%s refund_no=%s%s error=%q", topUp.TradeNo, topUp.RefundNo, wechatRequestLogSuffix(requestID), sanitizeWechatLogValue(err.Error())))
		return wechatRefundDecision{result: wechatRefundDecisionUnknown}
	}
	if rsp == nil {
		logger.LogWarn(ctx, common.LogText("WeChat refund query returned empty response trade_no=%s refund_no=%s%s", topUp.TradeNo, topUp.RefundNo, wechatRequestLogSuffix(requestID)))
		return wechatRefundDecision{result: wechatRefundDecisionUnknown}
	}
	if rsp.Code != wechatv3.Success {
		code := strings.TrimSpace(rsp.ErrResponse.Code)
		message := strings.TrimSpace(rsp.ErrResponse.Message)
		logger.LogWarn(ctx, common.LogText("WeChat refund query rejected trade_no=%s refund_no=%s%s status=%d error=%q", topUp.TradeNo, topUp.RefundNo, wechatRequestLogSuffix(requestID), rsp.Code, wechatErrorText(code, message)))
		return wechatRefundDecision{result: wechatRefundDecisionUnknown, code: code, message: message}
	}
	response := rsp.Response
	if response == nil {
		return wechatRefundDecision{result: wechatRefundDecisionUnknown}
	}
	if response.OutRefundNo != topUp.RefundNo {
		logger.LogError(ctx, common.LogText("WeChat refund query out_refund_no mismatch trade_no=%s refund_no=%s%s", topUp.TradeNo, topUp.RefundNo, wechatRequestLogSuffix(requestID)))
		return wechatRefundDecision{result: wechatRefundDecisionUnknown}
	}
	total, refund, currency := 0, 0, ""
	if response.Amount != nil {
		total, refund, currency = response.Amount.Total, response.Amount.Refund, response.Amount.Currency
	}
	if err := validateWechatRefundResponseIdentity(topUp, response.OutRefundNo, response.OutTradeNo, response.TransactionId, total, refund, currency); err != nil {
		logger.LogError(ctx, common.LogText("WeChat refund query response mismatch trade_no=%s refund_no=%s%s reason=%s", topUp.TradeNo, topUp.RefundNo, wechatRequestLogSuffix(requestID), err.Error()))
		return wechatRefundDecision{result: wechatRefundDecisionUnknown, reason: err.Error()}
	}
	status := strings.ToUpper(strings.TrimSpace(response.Status))
	switch status {
	case wechatRefundStatusSuccess:
		logger.LogInfo(ctx, common.LogText("WeChat refund query confirmed success trade_no=%s refund_no=%s%s", topUp.TradeNo, topUp.RefundNo, wechatRequestLogSuffix(requestID)))
		return wechatRefundDecision{result: wechatRefundDecisionSuccess}
	case wechatRefundStatusClosed:
		logger.LogWarn(ctx, common.LogText("WeChat refund query confirmed closed trade_no=%s refund_no=%s%s", topUp.TradeNo, topUp.RefundNo, wechatRequestLogSuffix(requestID)))
		return wechatRefundDecision{result: wechatRefundDecisionFailed, reason: wechatRefundClosedReason}
	case wechatRefundStatusAbnormal:
		logger.LogWarn(ctx, common.LogText("WeChat refund query confirmed abnormal trade_no=%s refund_no=%s%s", topUp.TradeNo, topUp.RefundNo, wechatRequestLogSuffix(requestID)))
		return wechatRefundDecision{result: wechatRefundDecisionAbnormal, reason: wechatRefundAbnormalReason}
	case wechatRefundStatusProcessing:
		return wechatRefundDecision{result: wechatRefundDecisionUnknown, message: status}
	default:
		logger.LogWarn(ctx, common.LogText("WeChat refund query unknown status trade_no=%s refund_no=%s%s status=%s", topUp.TradeNo, topUp.RefundNo, wechatRequestLogSuffix(requestID), sanitizeWechatLogValue(status)))
		return wechatRefundDecision{result: wechatRefundDecisionUnknown, message: status}
	}
}

func markWechatRefundAbnormalAndNotify(ctx context.Context, topUp *model.TopUp, reason string) error {
	reason = truncateWechatRefundReason(reason)
	updated, changed, err := model.RecordWechatTopUpRefundAbnormal(topUp.TradeNo, topUp.RefundNo, reason)
	if err != nil {
		logger.LogError(ctx, common.LogText("WeChat refund abnormal update failed trade_no=%s refund_no=%s error=%q", topUp.TradeNo, topUp.RefundNo, sanitizeWechatLogValue(err.Error())))
		return err
	}
	if changed {
		recordWechatRefundAudit("user.topup_refund_abnormal", updated, reason, 0)
		tradeNo, userId, money, refundNo := updated.TradeNo, updated.UserId, updated.Money, updated.RefundNo
		wechatRefundNotifies.Go(func() {
			notifyWechatRefundAbnormal(tradeNo, userId, money, refundNo, reason)
		})
		logger.LogWarn(ctx, common.LogText("WeChat refund abnormal recorded trade_no=%s refund_no=%s reason=%q", updated.TradeNo, updated.RefundNo, reason))
	} else {
		logger.LogInfo(ctx, common.LogText("WeChat refund abnormal duplicate ignored trade_no=%s refund_no=%s", topUp.TradeNo, topUp.RefundNo))
	}
	return nil
}

func finishWechatRefundFailure(ctx context.Context, topUp *model.TopUp, reason string, callerIp string) (*wechatRefundProcessResult, error) {
	refundQuota, quotaErr := model.CalculateTopUpRefundQuota(topUp)
	if quotaErr != nil {
		refundQuota = 0
	}
	reason = truncateWechatRefundReason(reason)
	if reason == "" {
		reason = "unknown error"
	}
	updated, restoredQuota, changed, err := model.FailWechatTopUpRefund(topUp.TradeNo, topUp.RefundNo, reason)
	if err != nil {
		logger.LogError(ctx, common.LogText("WeChat refund failed and quota restore failed trade_no=%s refund_no=%s reason=%q error=%q", topUp.TradeNo, topUp.RefundNo, sanitizeWechatLogValue(reason), sanitizeWechatLogValue(err.Error())))
		return nil, common.NewMessage("WeChat refund failed and user quota could not be restored; please check manually")
	}
	if changed {
		recordWechatRefundAudit("user.topup_refund_failed", updated, reason, restoredQuota)
		tradeNo, userId, money, refundNo := updated.TradeNo, updated.UserId, updated.Money, updated.RefundNo
		wechatRefundNotifies.Go(func() {
			notifyWechatRefundFailed(tradeNo, userId, money, refundNo, reason)
		})
		model.RecordTopupLog(updated.UserId, common.NewMessage(
			"WeChat refund failed: {{reason}}; user quota has been restored",
			map[string]any{"reason": reason},
		), callerIp, updated.PaymentMethod, model.PaymentProviderWechat)
		logger.LogWarn(ctx, common.LogText("WeChat refund failed, order rejected and quota restored trade_no=%s refund_no=%s reason=%q restored_quota=%d", updated.TradeNo, updated.RefundNo, reason, restoredQuota))
	} else {
		logger.LogInfo(ctx, common.LogText("WeChat refund failure duplicate ignored trade_no=%s refund_no=%s", topUp.TradeNo, topUp.RefundNo))
	}
	return &wechatRefundProcessResult{Status: model.RefundStatusRejected, RefundQuota: refundQuota}, common.NewMessage(
		"WeChat refund failed: {{reason}}; user quota has been restored",
		map[string]any{"reason": reason},
	)
}

func confirmWechatRefundSuccess(ctx context.Context, topUp *model.TopUp, callerIp string) (*wechatRefundProcessResult, error) {
	refundQuota, err := model.CalculateTopUpRefundQuota(topUp)
	if err != nil {
		return nil, err
	}
	updated, changed, err := model.MarkTopUpRefundedWithRefundNo(topUp.TradeNo, topUp.RefundNo)
	if err != nil {
		logger.LogError(ctx, common.LogText("WeChat refund success state update failed trade_no=%s refund_no=%s error=%q", topUp.TradeNo, topUp.RefundNo, sanitizeWechatLogValue(err.Error())))
		return nil, err
	}
	if changed {
		model.RecordTopupLog(updated.UserId, common.NewMessage(
			"WeChat refund succeeded, quota deducted: {{quota}}, refund amount: {{amount}}",
			map[string]any{
				"quota":  logger.FormatQuota(refundQuota),
				"amount": fmt.Sprintf("%.2f", updated.Money),
			},
		), callerIp, updated.PaymentMethod, model.PaymentProviderWechat)
		logger.LogInfo(ctx, common.LogText("WeChat refund succeeded trade_no=%s refund_no=%s quota=%d", updated.TradeNo, updated.RefundNo, refundQuota))
	} else {
		logger.LogInfo(ctx, common.LogText("WeChat refund success duplicate ignored trade_no=%s refund_no=%s", topUp.TradeNo, topUp.RefundNo))
	}
	return &wechatRefundProcessResult{Status: model.RefundStatusRefunded, RefundQuota: refundQuota}, nil
}

// processWechatTopUpRefund 发起（或使用同一退款单号重试）微信退款并主动查询确认。
func processWechatTopUpRefund(ctx context.Context, topUp *model.TopUp, callerIp string, client *wechatv3.ClientV3) (*wechatRefundProcessResult, error) {
	if client == nil {
		return nil, common.NewMessage("WeChat Pay client is not configured")
	}
	if _, err := model.CalculateTopUpRefundQuota(topUp); err != nil {
		return nil, err
	}
	decision := requestWechatRefund(ctx, client, topUp)
	switch decision.result {
	case wechatRefundDecisionFailed:
		return finishWechatRefundFailure(ctx, topUp, decision.reason, callerIp)
	case wechatRefundDecisionAbnormal:
		if err := markWechatRefundAbnormalAndNotify(ctx, topUp, decision.reason); err != nil {
			return nil, common.NewMessage("WeChat refund status could not be updated; please retry later")
		}
		return &wechatRefundProcessResult{Status: model.RefundStatusRefunding, RefundQuota: mustTopUpRefundQuota(topUp)}, nil
	}

	queryDecision := queryWechatRefund(ctx, client, topUp)
	switch queryDecision.result {
	case wechatRefundDecisionSuccess:
		return confirmWechatRefundSuccess(ctx, topUp, callerIp)
	case wechatRefundDecisionFailed:
		return finishWechatRefundFailure(ctx, topUp, queryDecision.reason, callerIp)
	case wechatRefundDecisionAbnormal:
		if err := markWechatRefundAbnormalAndNotify(ctx, topUp, queryDecision.reason); err != nil {
			return nil, common.NewMessage("WeChat refund status could not be updated; please retry later")
		}
		return &wechatRefundProcessResult{Status: model.RefundStatusRefunding, RefundQuota: mustTopUpRefundQuota(topUp)}, nil
	default:
		logger.LogWarn(ctx, common.LogText("WeChat refund result is pending confirmation trade_no=%s refund_no=%s", topUp.TradeNo, topUp.RefundNo))
		return &wechatRefundProcessResult{Status: model.RefundStatusRefunding, RefundQuota: mustTopUpRefundQuota(topUp)}, nil
	}
}

func respondWechatRefundOutcome(c *gin.Context, tradeNo string, outcome *wechatRefundProcessResult) {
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

func mustTopUpRefundQuota(topUp *model.TopUp) int {
	quota, err := model.CalculateTopUpRefundQuota(topUp)
	if err != nil {
		return 0
	}
	return quota
}

// WechatRefundNotify 处理微信退款结果回调：验签 → 解密 → 核对订单/退款单号/金额 →
// 幂等更新 SUCCESS/ABNORMAL/CLOSED 状态并记录失败原因、审计与管理员通知。
func WechatRefundNotify(c *gin.Context) {
	ctx := c.Request.Context()
	envelope, status, reason := verifyWechatNotifyEnvelope(c)
	if envelope == nil {
		respondWechatNotifyFailure(c, status, reason)
		return
	}
	expectedStatus := map[string]string{
		"REFUND.SUCCESS":  wechatRefundStatusSuccess,
		"REFUND.ABNORMAL": wechatRefundStatusAbnormal,
		"REFUND.CLOSED":   wechatRefundStatusClosed,
	}[envelope.EventType]
	if expectedStatus == "" {
		logger.LogWarn(ctx, common.LogText("WeChat refund notify rejected reason=unexpected_event_type path=%q event_type=%s", c.Request.RequestURI, sanitizeWechatLogValue(envelope.EventType)))
		respondWechatNotifyFailure(c, http.StatusBadRequest, "unsupported event")
		return
	}
	var resource wechatRefundNotifyResource
	if err := decryptWechatNotifyResource(envelope.Resource, &resource); err != nil {
		logger.LogWarn(ctx, common.LogText("WeChat refund notify rejected reason=decrypt_failed path=%q client_ip=%s", c.Request.RequestURI, c.ClientIP()))
		respondWechatNotifyFailure(c, http.StatusBadRequest, "decrypt failed")
		return
	}
	tradeNo := strings.TrimSpace(resource.OutTradeNo)
	refundNo := strings.TrimSpace(resource.OutRefundNo)
	refundStatus := strings.ToUpper(strings.TrimSpace(resource.RefundStatus))
	if resource.Mchid != strings.TrimSpace(setting.WechatPayMchID) {
		logger.LogWarn(ctx, common.LogText("WeChat refund notify rejected reason=merchant_mismatch trade_no=%s", tradeNo))
		respondWechatNotifyFailure(c, http.StatusBadRequest, "merchant mismatch")
		return
	}
	if tradeNo == "" || refundNo == "" || refundStatus == "" {
		logger.LogWarn(ctx, common.LogText("WeChat refund notify rejected reason=invalid_resource trade_no=%s refund_no=%s", tradeNo, refundNo))
		respondWechatNotifyFailure(c, http.StatusBadRequest, "invalid refund notification")
		return
	}
	if refundStatus != expectedStatus {
		logger.LogWarn(ctx, common.LogText("WeChat refund notify rejected reason=status_mismatch trade_no=%s refund_no=%s event_type=%s refund_status=%s", tradeNo, refundNo, sanitizeWechatLogValue(envelope.EventType), sanitizeWechatLogValue(refundStatus)))
		respondWechatNotifyFailure(c, http.StatusBadRequest, "status mismatch")
		return
	}
	topUp := model.GetTopUpByTradeNo(tradeNo)
	if topUp == nil || topUp.PaymentProvider != model.PaymentProviderWechat {
		logger.LogWarn(ctx, common.LogText("WeChat refund notify rejected reason=order_not_found trade_no=%s refund_no=%s", tradeNo, refundNo))
		respondWechatNotifyFailure(c, http.StatusBadRequest, "order not found")
		return
	}
	if topUp.RefundNo == "" || topUp.RefundNo != refundNo {
		logger.LogWarn(ctx, common.LogText("WeChat refund notify rejected reason=refund_no_mismatch trade_no=%s refund_no=%s", tradeNo, refundNo))
		respondWechatNotifyFailure(c, http.StatusBadRequest, "refund number mismatch")
		return
	}
	if resource.TransactionId != "" && topUp.ProviderTradeNo != "" && topUp.ProviderTradeNo != resource.TransactionId {
		logger.LogWarn(ctx, common.LogText("WeChat refund notify rejected reason=transaction_mismatch trade_no=%s refund_no=%s", tradeNo, refundNo))
		respondWechatNotifyFailure(c, http.StatusBadRequest, "transaction mismatch")
		return
	}
	if resource.Amount == nil || topUp.PayMoneyFen <= 0 ||
		resource.Amount.Total != topUp.PayMoneyFen || resource.Amount.Refund != topUp.PayMoneyFen {
		logger.LogError(ctx, common.LogText("WeChat refund notify rejected reason=amount_mismatch trade_no=%s refund_no=%s", tradeNo, refundNo))
		respondWechatNotifyFailure(c, http.StatusBadRequest, "amount mismatch")
		return
	}
	if resource.Amount.Currency != "" && resource.Amount.Currency != wechatCurrencyCNY {
		logger.LogError(ctx, common.LogText("WeChat refund notify rejected reason=currency_mismatch trade_no=%s refund_no=%s", tradeNo, refundNo))
		respondWechatNotifyFailure(c, http.StatusBadRequest, "currency mismatch")
		return
	}

	switch refundStatus {
	case wechatRefundStatusSuccess:
		if _, err := confirmWechatRefundSuccess(ctx, topUp, c.ClientIP()); err != nil {
			logger.LogError(ctx, common.LogText("WeChat refund notify success update failed trade_no=%s refund_no=%s error=%q", tradeNo, refundNo, sanitizeWechatLogValue(err.Error())))
			if errors.Is(err, model.ErrTopUpRefundNoMismatch) || errors.Is(err, model.ErrTopUpRefundNotProcessing) {
				respondWechatNotifyFailure(c, http.StatusBadRequest, "refund state cannot be updated")
				return
			}
			respondWechatNotifyFailure(c, http.StatusInternalServerError, "state update failed")
			return
		}
	case wechatRefundStatusAbnormal:
		if err := markWechatRefundAbnormalAndNotify(ctx, topUp, wechatRefundAbnormalReason); err != nil {
			if errors.Is(err, model.ErrTopUpRefundNoMismatch) {
				respondWechatNotifyFailure(c, http.StatusBadRequest, "refund number mismatch")
				return
			}
			respondWechatNotifyFailure(c, http.StatusInternalServerError, "state update failed")
			return
		}
	case wechatRefundStatusClosed:
		_, _, changed, err := model.FailWechatTopUpRefund(tradeNo, refundNo, wechatRefundClosedReason)
		if err != nil {
			logger.LogError(ctx, common.LogText("WeChat refund closed state update failed trade_no=%s refund_no=%s error=%q", tradeNo, refundNo, sanitizeWechatLogValue(err.Error())))
			if errors.Is(err, model.ErrTopUpRefundNoMismatch) {
				respondWechatNotifyFailure(c, http.StatusBadRequest, "refund number mismatch")
				return
			}
			respondWechatNotifyFailure(c, http.StatusInternalServerError, "state update failed")
			return
		}
		if changed {
			restoredQuota := mustTopUpRefundQuota(topUp)
			recordWechatRefundAudit("user.topup_refund_failed", topUp, wechatRefundClosedReason, restoredQuota)
			tradeNoCopy, userId, money, refundNoCopy := topUp.TradeNo, topUp.UserId, topUp.Money, topUp.RefundNo
			wechatRefundNotifies.Go(func() {
				notifyWechatRefundFailed(tradeNoCopy, userId, money, refundNoCopy, wechatRefundClosedReason)
			})
			model.RecordTopupLog(topUp.UserId, common.NewMessage(
				"WeChat refund failed: {{reason}}; user quota has been restored",
				map[string]any{"reason": wechatRefundClosedReason},
			), c.ClientIP(), topUp.PaymentMethod, model.PaymentProviderWechat)
			logger.LogWarn(ctx, common.LogText("WeChat refund closed via notify trade_no=%s refund_no=%s restored_quota=%d", tradeNo, refundNo, restoredQuota))
		} else {
			logger.LogInfo(ctx, common.LogText("WeChat refund closed duplicate ignored trade_no=%s refund_no=%s", tradeNo, refundNo))
		}
	}
	c.Status(http.StatusOK)
}
