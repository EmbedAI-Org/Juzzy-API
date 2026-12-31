package controller

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/gin-gonic/gin"
	"github.com/go-pay/gopay"
	"github.com/go-pay/gopay/alipay"
	alipayv3 "github.com/go-pay/gopay/alipay/v3"
	"github.com/shopspring/decimal"
	"github.com/thanhpk/randstr"
)

const (
	alipayTradeStatusSuccess      = "TRADE_SUCCESS"
	alipayTradeStatusFinished     = "TRADE_FINISHED"
	alipayTradeStatusClosed       = "TRADE_CLOSED"
	alipayTradeStatusWaitBuyerPay = "WAIT_BUYER_PAY"
	alipayTradeNotExistCode       = "ACQ.TRADE_NOT_EXIST"

	alipayStatusQueryMinInterval = 2 * time.Second
	alipayQueryTimeout           = 10 * time.Second
	// 订单支付有效期 15 分钟；Alipay 要求 time_expire 使用北京时间。
	alipayPayValidDuration = 15 * time.Minute
	// 本地查单节流记录超过该时长未更新后清理，避免大量放弃支付的订单导致 map 持续增长。
	alipayQueryTimeRetention = time.Hour
)

var (
	// alipayClientProvider 便于测试注入替身客户端。
	alipayClientProvider = GetAlipayClient
	// alipayStatusQueryTimes 记录每笔订单最近一次主动查单时间，避免前端轮询放大到支付宝。
	alipayStatusQueryTimes     sync.Map
	alipayQueryTimeCleanupNano atomic.Int64
	alipayTimeZone             = time.FixedZone("CST", 8*3600)
)

func getAlipayMinTopup() int64 {
	minTopup := setting.AlipayMinTopUp
	if minTopup < 1 {
		minTopup = 1
	}
	if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeTokens {
		dMinTopup := decimal.NewFromInt(int64(minTopup))
		quota, err := common.WalletQuotaFromDecimalStrict(
			dMinTopup.Mul(decimal.NewFromFloat(common.QuotaPerUnit)),
		)
		if err != nil {
			return common.MaxWalletQuota
		}
		minTopup = quota
	}
	return int64(minTopup)
}

func recordAlipayQueryTime(tradeNo string, now time.Time) {
	alipayStatusQueryTimes.Store(tradeNo, now)
	lastCleanup := alipayQueryTimeCleanupNano.Load()
	if now.UnixNano()-lastCleanup <= int64(alipayQueryTimeRetention) {
		return
	}
	if !alipayQueryTimeCleanupNano.CompareAndSwap(lastCleanup, now.UnixNano()) {
		return
	}
	cutoff := now.Add(-alipayQueryTimeRetention)
	alipayStatusQueryTimes.Range(func(key, value any) bool {
		if t, ok := value.(time.Time); ok && t.Before(cutoff) {
			alipayStatusQueryTimes.Delete(key)
		}
		return true
	})
}

type alipayClientConfigKey struct {
	appID      string
	privateKey string
	appCert    string
	rootCert   string
	publicCert string
	sandbox    bool
}

type alipayClientCacheState struct {
	mu          sync.Mutex
	initialized bool
	key         alipayClientConfigKey
	client      *alipayv3.ClientV3
}

var alipayClientCache alipayClientCacheState

// GetAlipayClient 按当前配置构建支付宝 V3 客户端（公钥证书模式），配置未变化时复用。
func GetAlipayClient() *alipayv3.ClientV3 {
	appID := strings.TrimSpace(setting.AlipayAppID)
	privateKey := strings.TrimSpace(setting.AlipayPrivateKey)
	appCert := setting.AlipayAppCert
	rootCert := setting.AlipayRootCert
	publicCert := setting.AlipayPublicCert
	if appID == "" || privateKey == "" || strings.TrimSpace(appCert) == "" ||
		strings.TrimSpace(rootCert) == "" || strings.TrimSpace(publicCert) == "" {
		alipayClientCache.mu.Lock()
		alipayClientCache.initialized = false
		alipayClientCache.key = alipayClientConfigKey{}
		alipayClientCache.client = nil
		alipayClientCache.mu.Unlock()
		return nil
	}

	key := alipayClientConfigKey{
		appID:      appID,
		privateKey: privateKey,
		appCert:    appCert,
		rootCert:   rootCert,
		publicCert: publicCert,
		sandbox:    setting.AlipaySandbox,
	}
	alipayClientCache.mu.Lock()
	defer alipayClientCache.mu.Unlock()
	if alipayClientCache.initialized && alipayClientCache.key == key {
		return alipayClientCache.client
	}

	var client *alipayv3.ClientV3
	built, err := alipayv3.NewClientV3(appID, privateKey, !key.sandbox)
	if err != nil {
		common.SysError(common.LogText("failed to create Alipay client: %s", err.Error()))
	} else if err := built.SetCert([]byte(appCert), []byte(rootCert), []byte(publicCert)); err != nil {
		common.SysError(common.LogText("failed to load Alipay certificates: %s", err.Error()))
	} else {
		client = built
	}
	alipayClientCache.key = key
	alipayClientCache.client = client
	alipayClientCache.initialized = true
	return client
}

type AlipayPayRequest struct {
	Amount int64 `json:"amount"`
}

func needsAlipayManualCompleteVerification(topUp *model.TopUp) bool {
	return topUp != nil &&
		topUp.PaymentProvider == model.PaymentProviderAlipay &&
		(topUp.Status == common.TopUpStatusPending || topUp.Status == common.TopUpStatusExpired)
}

// verifyAlipayOrderPaidForManualComplete confirms with Alipay that an order
// was really paid (TRADE_SUCCESS/TRADE_FINISHED and matching amount) before an
// administrator manually completes it.
func verifyAlipayOrderPaidForManualComplete(ctx context.Context, topUp *model.TopUp) error {
	client := alipayClientProvider()
	if client == nil {
		return common.NewMessage("Alipay client is not configured")
	}
	bm := gopay.BodyMap{}
	bm.Set("out_trade_no", topUp.TradeNo)
	queryCtx, cancel := context.WithTimeout(ctx, alipayQueryTimeout)
	defer cancel()
	rsp, err := client.TradeQuery(queryCtx, bm)
	if err != nil {
		logger.LogWarn(ctx, common.LogText("Alipay manual complete query failed trade_no=%s error=%q", topUp.TradeNo, err.Error()))
		return common.NewMessage("Alipay order query failed; cannot complete the order")
	}
	if rsp == nil || rsp.StatusCode != http.StatusOK {
		code, message := "", ""
		if rsp != nil {
			code = rsp.ErrResponse.Code
			message = rsp.ErrResponse.Message
		}
		logger.LogWarn(ctx, common.LogText("Alipay manual complete query rejected trade_no=%s code=%q message=%q", topUp.TradeNo, code, message))
		return common.NewMessage("Alipay order is not paid; cannot complete the order")
	}
	if rsp.TradeStatus != alipayTradeStatusSuccess && rsp.TradeStatus != alipayTradeStatusFinished {
		logger.LogWarn(ctx, common.LogText("Alipay manual complete order not paid trade_no=%s trade_status=%s", topUp.TradeNo, rsp.TradeStatus))
		return common.NewMessage("Alipay order is not paid; cannot complete the order")
	}
	paid, parseErr := decimal.NewFromString(strings.TrimSpace(rsp.TotalAmount))
	if parseErr != nil || !paid.Equal(decimal.NewFromFloat(topUp.Money).Round(2)) {
		logger.LogError(ctx, common.LogText("Alipay manual complete amount mismatch trade_no=%s paid_amount=%q expected_money=%.2f", topUp.TradeNo, rsp.TotalAmount, topUp.Money))
		return common.NewMessage("Alipay paid amount does not match the order amount")
	}
	return nil
}

func normalizeAlipayPayAmount(payMoney float64) (decimal.Decimal, error) {
	// 与前端确认弹窗使用的 /api/user/amount 保持完全一致的两位小数取整方式，
	// 避免确认金额与实际收款金额在边界（半分）上出现差异。
	formatted := strconv.FormatFloat(payMoney, 'f', 2, 64)
	amount, err := decimal.NewFromString(formatted)
	if err != nil || !amount.IsPositive() || amount.LessThan(decimal.NewFromFloat(0.01)) {
		return decimal.Zero, errors.New("payment amount is too low")
	}
	return amount, nil
}

func getAlipayNotifyURL() string {
	return setting.ResolveAlipayNotifyURL(setting.AlipayNotifyURL, service.GetCallbackAddress())
}

func expirePendingAlipayTopUp(tradeNo string) {
	if err := model.UpdatePendingTopUpStatus(tradeNo, model.PaymentProviderAlipay, common.TopUpStatusExpired); err != nil {
		logger.LogWarn(context.Background(), common.LogText("Alipay failed to expire pending top-up trade_no=%s error=%q", tradeNo, err.Error()))
	}
}

// RequestAlipayPay 创建支付宝电脑网站支付订单（沙箱/正式由 AlipaySandbox 决定），
// 返回本地签名生成的收银台 pay_url 与本地订单号，供前端跳转支付宝收银台。
func RequestAlipayPay(c *gin.Context) {
	ctx := c.Request.Context()
	var req AlipayPayRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		paymentError(c, common.NewMessage("Invalid parameters"))
		return
	}
	if !isAlipayTopUpEnabled() {
		paymentError(c, common.NewMessage("Payment information has not been configured by administrator"))
		return
	}
	if req.Amount < getAlipayMinTopup() {
		paymentError(c, common.NewMessage("Top-up amount cannot be less than {{min}}", map[string]any{"min": getAlipayMinTopup()}))
		return
	}
	id := c.GetInt("id")
	if rejectInvalidTopUpQuota(c, id, req.Amount) {
		return
	}

	group, err := model.GetUserGroup(id, true)
	if err != nil {
		paymentError(c, common.NewMessage("Failed to get the user group"))
		return
	}
	payMoney := getPayMoney(req.Amount, group)
	payAmount, err := normalizeAlipayPayAmount(payMoney)
	if err != nil {
		paymentError(c, common.NewMessage("Payment amount is too low"))
		return
	}

	client := alipayClientProvider()
	if client == nil {
		paymentError(c, common.NewMessage("Payment information has not been configured by administrator"))
		return
	}

	tradeNo := fmt.Sprintf("USR%dALI%d%s", id, time.Now().UnixMilli(), randstr.String(4))
	topUpAmount := req.Amount
	if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeTokens {
		topUpAmount = decimal.NewFromInt(req.Amount).
			Div(decimal.NewFromFloat(common.QuotaPerUnit)).
			IntPart()
	}
	topUp := &model.TopUp{
		UserId:          id,
		Amount:          topUpAmount,
		Money:           payAmount.InexactFloat64(),
		TradeNo:         tradeNo,
		PaymentMethod:   model.PaymentMethodAlipay,
		PaymentProvider: model.PaymentProviderAlipay,
		CreateTime:      time.Now().Unix(),
		Status:          common.TopUpStatusPending,
	}
	if err := topUp.Insert(); err != nil {
		logger.LogError(ctx, common.LogText("Alipay failed to create top-up order user_id=%d trade_no=%s amount=%d error=%q", id, tradeNo, req.Amount, err.Error()))
		paymentError(c, common.NewMessage("Failed to create order"))
		return
	}

	bm := gopay.BodyMap{}
	bm.Set("out_trade_no", tradeNo)
	bm.Set("total_amount", payAmount.StringFixed(2))
	bm.Set("subject", fmt.Sprintf("TUC%d", req.Amount))
	if notifyURL := getAlipayNotifyURL(); notifyURL != "" {
		bm.Set("notify_url", notifyURL)
	}
	bm.Set("time_expire", time.Now().In(alipayTimeZone).Add(alipayPayValidDuration).Format("2006-01-02 15:04:05"))
	// 使用 iframe 前置模式，商户页面中只展示二维码。
	bm.Set("qr_pay_mode", "4")
	bm.Set("qrcode_width", 280)

	payURL, err := client.TradePagePay(ctx, bm)
	if err != nil {
		logger.LogError(ctx, common.LogText("Alipay page pay failed user_id=%d trade_no=%s amount=%d error=%q", id, tradeNo, req.Amount, err.Error()))
		expirePendingAlipayTopUp(tradeNo)
		paymentError(c, common.NewMessage("Failed to start payment"))
		return
	}
	payURL = strings.TrimSpace(payURL)
	if payURL == "" {
		logger.LogError(ctx, common.LogText("Alipay page pay returned empty URL user_id=%d trade_no=%s amount=%d", id, tradeNo, req.Amount))
		expirePendingAlipayTopUp(tradeNo)
		paymentError(c, common.NewMessage("Failed to start payment"))
		return
	}
	// 支付宝 page pay URL 可能超过旧 varchar(512) 长度，pay_url 已改为 TEXT 保存。
	updateResult := model.DB.Model(&model.TopUp{}).
		Where("id = ? AND status = ?", topUp.Id, common.TopUpStatusPending).
		Update("pay_url", payURL)
	if updateResult.Error != nil || updateResult.RowsAffected != 1 {
		logger.LogError(ctx, common.LogText("Alipay failed to store pay_url trade_no=%s error=%q rows=%d", tradeNo, fmt.Sprintf("%v", updateResult.Error), updateResult.RowsAffected))
		expirePendingAlipayTopUp(tradeNo)
		paymentError(c, common.NewMessage("Failed to start payment"))
		return
	}
	topUp.PayURL = payURL

	logger.LogInfo(ctx, common.LogText("Alipay top-up order created user_id=%d trade_no=%s amount=%d money=%s", id, tradeNo, req.Amount, payAmount.StringFixed(2)))
	c.JSON(http.StatusOK, gin.H{
		"message": "success",
		"data": gin.H{
			"trade_no":  tradeNo,
			"pay_url":   payURL,
			"pay_money": payAmount.StringFixed(2),
		},
	})
}

// GetAlipayStatus 供前端轮询订单状态；pending 时按节流频率主动向支付宝查单并尝试入账。
func GetAlipayStatus(c *gin.Context) {
	ctx := c.Request.Context()
	userId := c.GetInt("id")
	tradeNo := strings.TrimSpace(c.Query("trade_no"))
	if tradeNo == "" {
		paymentError(c, common.NewMessage("Invalid parameters"))
		return
	}
	topUp := model.GetTopUpByTradeNo(tradeNo)
	if topUp == nil || topUp.UserId != userId || topUp.PaymentProvider != model.PaymentProviderAlipay {
		paymentError(c, common.NewMessage("Top-up order not found"))
		return
	}
	status := topUp.Status
	canQuery := status == common.TopUpStatusPending ||
		(status == common.TopUpStatusExpired && model.IsAlipayLateSettlementAllowed(topUp))
	if canQuery {
		status = queryAlipayOrderAndSettle(ctx, topUp, c.ClientIP())
	} else {
		alipayStatusQueryTimes.Delete(tradeNo)
	}
	common.ApiSuccess(c, gin.H{
		"trade_no": tradeNo,
		"status":   status,
	})
}

func isAlipayOrderExpired(topUp *model.TopUp) bool {
	if topUp == nil || topUp.CreateTime <= 0 {
		return false
	}
	return time.Now().After(time.Unix(topUp.CreateTime, 0).Add(alipayPayValidDuration))
}

func markAlipayOrderExpired(ctx context.Context, topUp *model.TopUp, reason string) bool {
	if err := model.UpdatePendingTopUpStatus(topUp.TradeNo, model.PaymentProviderAlipay, common.TopUpStatusExpired); err != nil {
		logger.LogWarn(ctx, common.LogText("Alipay failed to expire order trade_no=%s reason=%s error=%q", topUp.TradeNo, reason, err.Error()))
		return false
	}
	alipayStatusQueryTimes.Delete(topUp.TradeNo)
	logger.LogInfo(ctx, common.LogText("Alipay pending order expired trade_no=%s reason=%s", topUp.TradeNo, reason))
	return true
}

func closeExpiredAlipayOrder(ctx context.Context, client *alipayv3.ClientV3, topUp *model.TopUp) bool {
	bm := gopay.BodyMap{}
	bm.Set("out_trade_no", topUp.TradeNo)
	closeCtx, cancel := context.WithTimeout(ctx, alipayQueryTimeout)
	defer cancel()
	rsp, err := client.TradeClose(closeCtx, bm)
	if err != nil {
		logger.LogWarn(ctx, common.LogText("Alipay trade close failed trade_no=%s error=%q", topUp.TradeNo, err.Error()))
		return false
	}
	if rsp == nil {
		return false
	}
	if rsp.StatusCode != http.StatusOK {
		if strings.EqualFold(rsp.ErrResponse.Code, alipayTradeNotExistCode) {
			return markAlipayOrderExpired(ctx, topUp, "close_trade_not_exist")
		}
		logger.LogWarn(ctx, common.LogText("Alipay trade close rejected trade_no=%s status_code=%d code=%q message=%q", topUp.TradeNo, rsp.StatusCode, rsp.ErrResponse.Code, rsp.ErrResponse.Message))
		return false
	}
	return markAlipayOrderExpired(ctx, topUp, "close")
}

func currentAlipayOrderStatus(topUp *model.TopUp) string {
	if topUp == nil {
		return common.TopUpStatusPending
	}
	switch topUp.Status {
	case common.TopUpStatusSuccess, common.TopUpStatusExpired, common.TopUpStatusFailed, common.TopUpStatusClosed:
		return topUp.Status
	default:
		return common.TopUpStatusPending
	}
}

// closeAlipayPendingTopUp 调用支付宝关单；订单已支付时按现有结算逻辑入账并返回 paid=true，
// 渠道明确已关闭/订单不存在返回 closed=true，网络或结果不明确返回可重试错误。
func closeAlipayPendingTopUp(ctx context.Context, client *alipayv3.ClientV3, topUp *model.TopUp, callerIp string) (closed bool, paid bool, err error) {
	bm := gopay.BodyMap{}
	bm.Set("out_trade_no", topUp.TradeNo)
	closeCtx, cancel := context.WithTimeout(ctx, alipayQueryTimeout)
	defer cancel()
	rsp, err := client.TradeClose(closeCtx, bm)
	if err != nil {
		logger.LogWarn(ctx, common.LogText("Alipay user close trade failed trade_no=%s error=%q", topUp.TradeNo, err.Error()))
		return false, false, errTopUpCloseRetry
	}
	if rsp == nil {
		return false, false, errTopUpCloseRetry
	}
	if rsp.StatusCode == http.StatusOK {
		return true, false, nil
	}
	code := strings.TrimSpace(rsp.ErrResponse.Code)
	if strings.EqualFold(code, alipayTradeNotExistCode) {
		return true, false, nil
	}
	logger.LogWarn(ctx, common.LogText("Alipay user close trade rejected trade_no=%s status_code=%d code=%q message=%q", topUp.TradeNo, rsp.StatusCode, code, rsp.ErrResponse.Message))

	queryBM := gopay.BodyMap{}
	queryBM.Set("out_trade_no", topUp.TradeNo)
	queryCtx, queryCancel := context.WithTimeout(ctx, alipayQueryTimeout)
	defer queryCancel()
	queryRsp, queryErr := client.TradeQuery(queryCtx, queryBM)
	if queryErr != nil || queryRsp == nil {
		if queryErr != nil {
			logger.LogWarn(ctx, common.LogText("Alipay close fallback query failed trade_no=%s error=%q", topUp.TradeNo, queryErr.Error()))
		}
		return false, false, errTopUpCloseRetry
	}
	if queryRsp.StatusCode != http.StatusOK {
		queryCode := strings.TrimSpace(queryRsp.ErrResponse.Code)
		if strings.EqualFold(queryCode, alipayTradeNotExistCode) {
			return true, false, nil
		}
		logger.LogWarn(ctx, common.LogText("Alipay close fallback query rejected trade_no=%s status_code=%d code=%q message=%q", topUp.TradeNo, queryRsp.StatusCode, queryCode, queryRsp.ErrResponse.Message))
		return false, false, errTopUpCloseRetry
	}
	switch queryRsp.TradeStatus {
	case alipayTradeStatusSuccess, alipayTradeStatusFinished:
		alreadyDone, late, settleErr := model.RechargeAlipay(topUp.TradeNo, queryRsp.TotalAmount, callerIp)
		if settleErr != nil {
			if errors.Is(settleErr, model.ErrTopUpStatusInvalid) {
				fresh := model.GetTopUpByTradeNo(topUp.TradeNo)
				if fresh != nil && fresh.Status == common.TopUpStatusSuccess {
					return false, true, nil
				}
				if fresh != nil && fresh.Status == common.TopUpStatusClosed {
					return true, false, nil
				}
			}
			logger.LogError(ctx, common.LogText("Alipay close fallback settlement failed trade_no=%s error=%q", topUp.TradeNo, settleErr.Error()))
			return false, false, errTopUpCloseRetry
		}
		alipayStatusQueryTimes.Delete(topUp.TradeNo)
		if alreadyDone {
			logger.LogInfo(ctx, common.LogText("Alipay close fallback duplicate settlement ignored trade_no=%s", topUp.TradeNo))
		} else if late {
			logger.LogWarn(ctx, common.LogText("Alipay close fallback LATE top-up succeeded trade_no=%s", topUp.TradeNo))
		} else {
			logger.LogInfo(ctx, common.LogText("Alipay close fallback top-up succeeded trade_no=%s", topUp.TradeNo))
		}
		return false, true, nil
	case alipayTradeStatusClosed:
		return true, false, nil
	case alipayTradeStatusWaitBuyerPay:
		return false, false, errTopUpCloseRetry
	default:
		return false, false, errTopUpCloseRetry
	}
}

func queryAlipayOrderAndSettle(ctx context.Context, topUp *model.TopUp, callerIp string) string {
	now := time.Now()
	if last, ok := alipayStatusQueryTimes.Load(topUp.TradeNo); ok {
		if lastTime, ok := last.(time.Time); ok && now.Sub(lastTime) < alipayStatusQueryMinInterval {
			return currentAlipayOrderStatus(topUp)
		}
	}
	recordAlipayQueryTime(topUp.TradeNo, now)

	client := alipayClientProvider()
	if client == nil {
		return currentAlipayOrderStatus(topUp)
	}
	status, _ := settleAlipayOrderByQuery(ctx, client, topUp, callerIp)
	return status
}

// settleAlipayOrderByQuery queries Alipay and settles or expires the order. The
// second result reports whether the outcome is final for the reconciliation
// re-check: transient query or database failures return false so a later pass
// retries the order.
func settleAlipayOrderByQuery(ctx context.Context, client *alipayv3.ClientV3, topUp *model.TopUp, callerIp string) (string, bool) {
	if topUp != nil && (topUp.Status == common.TopUpStatusSuccess || topUp.Status == common.TopUpStatusClosed || topUp.Status == common.TopUpStatusFailed) {
		return currentAlipayOrderStatus(topUp), true
	}
	bm := gopay.BodyMap{}
	bm.Set("out_trade_no", topUp.TradeNo)
	queryCtx, cancel := context.WithTimeout(ctx, alipayQueryTimeout)
	defer cancel()
	rsp, err := client.TradeQuery(queryCtx, bm)
	if err != nil {
		logger.LogWarn(ctx, common.LogText("Alipay trade query failed trade_no=%s error=%q", topUp.TradeNo, err.Error()))
		return currentAlipayOrderStatus(topUp), false
	}
	if rsp == nil {
		return currentAlipayOrderStatus(topUp), false
	}
	if rsp.StatusCode != http.StatusOK {
		if strings.EqualFold(rsp.ErrResponse.Code, alipayTradeNotExistCode) {
			if topUp.Status == common.TopUpStatusExpired {
				return common.TopUpStatusExpired, true
			}
			if isAlipayOrderExpired(topUp) && markAlipayOrderExpired(ctx, topUp, "query_trade_not_exist") {
				return common.TopUpStatusExpired, true
			}
			return common.TopUpStatusPending, false
		}
		logger.LogWarn(ctx, common.LogText("Alipay trade query rejected trade_no=%s status_code=%d code=%q message=%q", topUp.TradeNo, rsp.StatusCode, rsp.ErrResponse.Code, rsp.ErrResponse.Message))
		return currentAlipayOrderStatus(topUp), false
	}

	switch rsp.TradeStatus {
	case alipayTradeStatusSuccess, alipayTradeStatusFinished:
		alreadyDone, late, err := model.RechargeAlipay(topUp.TradeNo, rsp.TotalAmount, callerIp)
		if err != nil {
			switch {
			case errors.Is(err, model.ErrTopUpAmountMismatch):
				logger.LogError(ctx, common.LogText("Alipay query amount mismatch trade_no=%s paid_amount=%q expected_money=%.2f", topUp.TradeNo, rsp.TotalAmount, topUp.Money))
				return currentAlipayOrderStatus(topUp), true
			case errors.Is(err, model.ErrTopUpLatePaymentRejected):
				logger.LogError(ctx, common.LogText("Alipay query late payment rejected outside grace trade_no=%s paid_amount=%q created_at=%d", topUp.TradeNo, rsp.TotalAmount, topUp.CreateTime))
				return currentAlipayOrderStatus(topUp), true
			case errors.Is(err, model.ErrPaymentMethodMismatch), errors.Is(err, model.ErrTopUpStatusInvalid), errors.Is(err, model.ErrTopUpNotFound):
				logger.LogWarn(ctx, common.LogText("Alipay query settlement rejected trade_no=%s error=%q", topUp.TradeNo, err.Error()))
				return currentAlipayOrderStatus(topUp), true
			default:
				logger.LogError(ctx, common.LogText("Alipay query settlement failed trade_no=%s error=%q", topUp.TradeNo, err.Error()))
				return currentAlipayOrderStatus(topUp), false
			}
		}
		alipayStatusQueryTimes.Delete(topUp.TradeNo)
		if alreadyDone {
			logger.LogInfo(ctx, common.LogText("Alipay query duplicate settlement ignored trade_no=%s", topUp.TradeNo))
		} else if late {
			logger.LogWarn(ctx, common.LogText("Alipay LATE top-up succeeded via query trade_no=%s", topUp.TradeNo))
		} else {
			logger.LogInfo(ctx, common.LogText("Alipay top-up succeeded via query trade_no=%s", topUp.TradeNo))
		}
		return common.TopUpStatusSuccess, true
	case alipayTradeStatusClosed:
		if topUp.Status == common.TopUpStatusExpired {
			return common.TopUpStatusExpired, true
		}
		if markAlipayOrderExpired(ctx, topUp, "query_trade_closed") {
			return common.TopUpStatusExpired, true
		}
		return common.TopUpStatusPending, false
	case alipayTradeStatusWaitBuyerPay:
		if topUp.Status == common.TopUpStatusExpired {
			return common.TopUpStatusExpired, false
		}
		if isAlipayOrderExpired(topUp) && closeExpiredAlipayOrder(ctx, client, topUp) {
			return common.TopUpStatusExpired, true
		}
		return common.TopUpStatusPending, false
	default:
		return currentAlipayOrderStatus(topUp), false
	}
}

// AlipayNotify 处理支付宝异步通知：验签 → 校验 app_id / 订单 / 金额 → 幂等入账 → 应答 success。
func AlipayNotify(c *gin.Context) {
	ctx := c.Request.Context()
	if !isAlipayWebhookEnabled() {
		logger.LogWarn(ctx, common.LogText("Alipay notify rejected reason=webhook_disabled path=%q client_ip=%s", c.Request.RequestURI, c.ClientIP()))
		c.String(http.StatusOK, "fail")
		return
	}

	notifyReq, err := alipay.ParseNotifyToBodyMap(c.Request)
	if err != nil || len(notifyReq) == 0 {
		logger.LogWarn(ctx, common.LogText("Alipay notify failed to parse form path=%q client_ip=%s error=%q", c.Request.RequestURI, c.ClientIP(), fmt.Sprintf("%v", err)))
		c.String(http.StatusOK, "fail")
		return
	}
	outTradeNo := notifyReq.GetString("out_trade_no")
	tradeStatus := notifyReq.GetString("trade_status")
	appID := notifyReq.GetString("app_id")
	logger.LogInfo(ctx, common.LogText("Alipay notify received path=%q client_ip=%s out_trade_no=%s trade_status=%s app_id=%s", c.Request.RequestURI, c.ClientIP(), outTradeNo, tradeStatus, appID))

	ok, err := alipay.VerifySignWithCert([]byte(setting.AlipayPublicCert), notifyReq)
	if err != nil || !ok {
		logger.LogWarn(ctx, common.LogText("Alipay notify signature verification failed path=%q client_ip=%s out_trade_no=%s error=%q", c.Request.RequestURI, c.ClientIP(), outTradeNo, fmt.Sprintf("%v", err)))
		c.String(http.StatusOK, "fail")
		return
	}
	if appID != strings.TrimSpace(setting.AlipayAppID) {
		logger.LogWarn(ctx, common.LogText("Alipay notify app_id mismatch path=%q client_ip=%s app_id=%q", c.Request.RequestURI, c.ClientIP(), appID))
		c.String(http.StatusOK, "fail")
		return
	}

	// 仅交易成功通知需要入账；其余状态直接确认，避免支付宝重试。
	if tradeStatus != alipayTradeStatusSuccess && tradeStatus != alipayTradeStatusFinished {
		if tradeStatus == alipayTradeStatusClosed && outTradeNo != "" {
			if topUp := model.GetTopUpByTradeNo(outTradeNo); topUp != nil &&
				topUp.PaymentProvider == model.PaymentProviderAlipay &&
				topUp.Status == common.TopUpStatusPending {
				if err := model.UpdatePendingTopUpStatus(outTradeNo, model.PaymentProviderAlipay, common.TopUpStatusExpired); err != nil {
					logger.LogWarn(ctx, common.LogText("Alipay notify failed to expire closed order out_trade_no=%s error=%q", outTradeNo, err.Error()))
				} else {
					alipayStatusQueryTimes.Delete(outTradeNo)
					logger.LogInfo(ctx, common.LogText("Alipay notify marked order expired out_trade_no=%s", outTradeNo))
				}
			}
		}
		logger.LogInfo(ctx, common.LogText("Alipay notify ignored non-success status out_trade_no=%s trade_status=%s", outTradeNo, tradeStatus))
		c.String(http.StatusOK, "success")
		return
	}
	if outTradeNo == "" {
		logger.LogWarn(ctx, common.LogText("Alipay notify missing out_trade_no path=%q client_ip=%s", c.Request.RequestURI, c.ClientIP()))
		c.String(http.StatusOK, "fail")
		return
	}
	topUp := model.GetTopUpByTradeNo(outTradeNo)
	if topUp == nil || topUp.PaymentProvider != model.PaymentProviderAlipay {
		logger.LogWarn(ctx, common.LogText("Alipay notify order not found or provider mismatch out_trade_no=%s", outTradeNo))
		c.String(http.StatusOK, "fail")
		return
	}

	// 进程内锁只是优化；重复/并发通知的正确性由 RechargeAlipay 的数据库行锁保证。
	LockOrder(outTradeNo)
	defer UnlockOrder(outTradeNo)
	alreadyDone, late, err := model.RechargeAlipay(outTradeNo, notifyReq.GetString("total_amount"), c.ClientIP())
	if err != nil {
		switch {
		case errors.Is(err, model.ErrTopUpAmountMismatch):
			logger.LogError(ctx, common.LogText("Alipay notify amount mismatch out_trade_no=%s total_amount=%q expected_money=%.2f", outTradeNo, notifyReq.GetString("total_amount"), topUp.Money))
		case errors.Is(err, model.ErrTopUpLatePaymentRejected):
			logger.LogError(ctx, common.LogText("Alipay notify late payment rejected outside grace out_trade_no=%s total_amount=%q created_at=%d", outTradeNo, notifyReq.GetString("total_amount"), topUp.CreateTime))
		case errors.Is(err, model.ErrTopUpNotFound), errors.Is(err, model.ErrPaymentMethodMismatch), errors.Is(err, model.ErrTopUpStatusInvalid):
			logger.LogWarn(ctx, common.LogText("Alipay notify settlement rejected out_trade_no=%s error=%q", outTradeNo, err.Error()))
		default:
			logger.LogError(ctx, common.LogText("Alipay notify settlement failed out_trade_no=%s error=%q", outTradeNo, err.Error()))
		}
		c.String(http.StatusOK, "fail")
		return
	}
	if alreadyDone {
		logger.LogInfo(ctx, common.LogText("Alipay duplicate notify ignored out_trade_no=%s", outTradeNo))
	} else if late {
		logger.LogWarn(ctx, common.LogText("Alipay LATE top-up succeeded via notify out_trade_no=%s", outTradeNo))
	} else {
		logger.LogInfo(ctx, common.LogText("Alipay top-up succeeded via notify out_trade_no=%s", outTradeNo))
	}
	c.String(http.StatusOK, "success")
}
