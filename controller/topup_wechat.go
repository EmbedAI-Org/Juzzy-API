package controller

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/gin-gonic/gin"
	"github.com/go-pay/crypto/xpem"
	"github.com/go-pay/gopay"
	wechatv3 "github.com/go-pay/gopay/wechat/v3"
	"github.com/shopspring/decimal"
	"github.com/thanhpk/randstr"
)

const (
	wechatPayValidDuration         = 15 * time.Minute
	wechatStatusQueryMinInterval   = 2 * time.Second
	wechatQueryTimeout             = 10 * time.Second
	wechatQueryTimeRetention       = time.Hour
	wechatNotifyMaxBodyBytes       = 1 << 20
	wechatNotifyTimestampTolerance = 5 * time.Minute

	wechatTradeStateSuccess  = "SUCCESS"
	wechatTradeStateRefund   = "REFUND"
	wechatTradeStateNotPay   = "NOTPAY"
	wechatTradeStateClosed   = "CLOSED"
	wechatTradeStateRevoked  = "REVOKED"
	wechatTradeStatePaying   = "USERPAYING"
	wechatTradeStatePayError = "PAYERROR"
	wechatOrderNotExistCode  = "ORDER_NOT_EXIST"
	wechatOrderClosedCode    = "ORDER_CLOSED"
	wechatCurrencyCNY        = "CNY"
)

var (
	// wechatClientProvider 便于测试注入替身客户端。
	wechatClientProvider = GetWechatPayClient
	// wechatStatusQueryTimes 记录每笔订单最近一次主动查单时间，避免前端轮询放大到微信支付。
	wechatStatusQueryTimes     sync.Map
	wechatQueryTimeCleanupNano atomic.Int64
	wechatTimeZone             = time.FixedZone("CST", 8*3600)
)

type wechatClientConfigKey struct {
	mchID        string
	serialNo     string
	apiV3Key     string
	privateKey   string
	publicKeyPEM string
	publicKeyID  string
}

type wechatClientCacheState struct {
	mu          sync.Mutex
	initialized bool
	key         wechatClientConfigKey
	client      *wechatv3.ClientV3
}

var wechatClientCache wechatClientCacheState

// wechatRequestMeta 用于从响应头捕获 Request-ID，日志中关联对应微信请求。
type wechatRequestMeta struct {
	mu        sync.Mutex
	requestID string
}

type wechatRequestMetaKey struct{}

func withWechatRequestMeta(ctx context.Context) (context.Context, *wechatRequestMeta) {
	meta := &wechatRequestMeta{}
	return context.WithValue(ctx, wechatRequestMetaKey{}, meta), meta
}

func (m *wechatRequestMeta) setRequestID(id string) {
	if m == nil || strings.TrimSpace(id) == "" {
		return
	}
	m.mu.Lock()
	m.requestID = strings.TrimSpace(id)
	m.mu.Unlock()
}

func (m *wechatRequestMeta) getRequestID() string {
	if m == nil {
		return ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.requestID
}

type wechatTraceTransport struct {
	next http.RoundTripper
}

func (t *wechatTraceTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	next := t.next
	if next == nil {
		next = http.DefaultTransport
	}
	res, err := next.RoundTrip(req)
	if res != nil && req != nil {
		if meta, ok := req.Context().Value(wechatRequestMetaKey{}).(*wechatRequestMeta); ok {
			meta.setRequestID(res.Header.Get("Request-Id"))
		}
	}
	return res, err
}

func clearWechatClientCache() {
	wechatClientCache.mu.Lock()
	wechatClientCache.initialized = false
	wechatClientCache.key = wechatClientConfigKey{}
	wechatClientCache.client = nil
	wechatClientCache.mu.Unlock()
}

// GetWechatPayClient 按当前配置构建微信支付 APIv3 客户端，配置未变化时复用。
// 私钥/APIv3 密钥仅参与客户端构建，不写入日志或返回值。
func GetWechatPayClient() *wechatv3.ClientV3 {
	mchID := strings.TrimSpace(setting.WechatPayMchID)
	serialNo := strings.TrimSpace(setting.WechatPaySerialNo)
	apiV3Key := strings.TrimSpace(setting.WechatPayAPIv3Key)
	privateKey := setting.NormalizeWechatPrivateKeyPEM(setting.WechatPayPrivateKey)
	publicKeyPEM := strings.TrimSpace(setting.WechatPayPublicKeyPEM)
	publicKeyID := strings.TrimSpace(setting.WechatPayPublicKeyID)
	if mchID == "" || serialNo == "" || apiV3Key == "" || privateKey == "" ||
		publicKeyPEM == "" || publicKeyID == "" || len([]byte(apiV3Key)) != 32 {
		clearWechatClientCache()
		return nil
	}

	key := wechatClientConfigKey{
		mchID:        mchID,
		serialNo:     serialNo,
		apiV3Key:     apiV3Key,
		privateKey:   privateKey,
		publicKeyPEM: publicKeyPEM,
		publicKeyID:  publicKeyID,
	}
	wechatClientCache.mu.Lock()
	defer wechatClientCache.mu.Unlock()
	if wechatClientCache.initialized && wechatClientCache.key == key {
		return wechatClientCache.client
	}

	built, err := wechatv3.NewClientV3(mchID, serialNo, apiV3Key, privateKey)
	if err == nil {
		err = built.AutoVerifySignByPublicKey([]byte(publicKeyPEM), publicKeyID)
	}
	var client *wechatv3.ClientV3
	if err != nil {
		// 不记录证书/密钥内容或解析细节，避免敏感配置进入日志。
		common.SysError(common.LogText("failed to create WeChat Pay client"))
	} else {
		hc := built.GetHttpClient()
		if hc != nil && hc.HttpClient != nil {
			next := hc.HttpClient.Transport
			if next == nil {
				next = http.DefaultTransport
			}
			hc.SetTransport(&wechatTraceTransport{next: next})
			hc.SetTimeout(wechatQueryTimeout)
		}
		client = built
	}
	wechatClientCache.key = key
	wechatClientCache.client = client
	wechatClientCache.initialized = true
	return client
}

func getWechatMinTopup() int64 {
	minTopup := setting.WechatMinTopUp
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

func sanitizeWechatLogValue(value string) string {
	value = strings.TrimSpace(value)
	for _, secret := range []string{
		strings.TrimSpace(setting.WechatPayPrivateKey),
		strings.TrimSpace(setting.WechatPayAPIv3Key),
		strings.TrimSpace(setting.WechatPayPublicKeyPEM),
	} {
		if secret != "" {
			value = strings.ReplaceAll(value, secret, "[redacted]")
		}
	}
	value = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, value)
	runes := []rune(value)
	if len(runes) > 200 {
		value = string(runes[:200]) + "..."
	}
	return value
}

func wechatErrorText(code, message string) string {
	code = sanitizeWechatLogValue(code)
	message = sanitizeWechatLogValue(message)
	if code != "" && message != "" {
		return code + ": " + message
	}
	if code != "" {
		return code
	}
	return message
}

func wechatRequestLogSuffix(requestID string) string {
	if requestID == "" {
		return ""
	}
	return " request_id=" + requestID
}

func recordWechatQueryTime(tradeNo string, now time.Time) {
	wechatStatusQueryTimes.Store(tradeNo, now)
	lastCleanup := wechatQueryTimeCleanupNano.Load()
	if now.UnixNano()-lastCleanup <= int64(wechatQueryTimeRetention) {
		return
	}
	if !wechatQueryTimeCleanupNano.CompareAndSwap(lastCleanup, now.UnixNano()) {
		return
	}
	cutoff := now.Add(-wechatQueryTimeRetention)
	wechatStatusQueryTimes.Range(func(key, value any) bool {
		if t, ok := value.(time.Time); ok && t.Before(cutoff) {
			wechatStatusQueryTimes.Delete(key)
		}
		return true
	})
}

func normalizeWechatPayAmount(payMoney float64) (decimal.Decimal, int64, error) {
	if math.IsNaN(payMoney) || math.IsInf(payMoney, 0) {
		return decimal.Zero, 0, errors.New("invalid payment amount")
	}
	formatted := strconv.FormatFloat(payMoney, 'f', 2, 64)
	amount, err := decimal.NewFromString(formatted)
	if err != nil || !amount.IsPositive() || amount.LessThan(decimal.NewFromFloat(0.01)) {
		return decimal.Zero, 0, errors.New("payment amount is too low")
	}
	fenDec := amount.Mul(decimal.NewFromInt(100))
	if !fenDec.IsInteger() || !fenDec.IsPositive() ||
		fenDec.GreaterThan(decimal.NewFromInt(math.MaxInt64)) {
		return decimal.Zero, 0, errors.New("invalid payment amount")
	}
	return amount, fenDec.IntPart(), nil
}

func generateWechatTradeNo() string {
	return fmt.Sprintf("WX%d%s", time.Now().UnixMilli(), randstr.String(8))
}

func expirePendingWechatTopUp(tradeNo string) {
	if err := model.UpdatePendingTopUpStatus(tradeNo, model.PaymentProviderWechat, common.TopUpStatusExpired); err != nil {
		logger.LogWarn(context.Background(), common.LogText("WeChat failed to expire pending top-up trade_no=%s error=%q", tradeNo, sanitizeWechatLogValue(err.Error())))
	}
	wechatStatusQueryTimes.Delete(tradeNo)
}

type WechatPayRequest struct {
	Amount int64 `json:"amount"`
}

// RequestWechatPay 创建微信支付 Native 订单，返回二维码 code_url。
func RequestWechatPay(c *gin.Context) {
	ctx := c.Request.Context()
	var req WechatPayRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		paymentError(c, common.NewMessage("Invalid parameters"))
		return
	}
	if !isWechatTopUpEnabled() {
		paymentError(c, common.NewMessage("Payment information has not been configured by administrator"))
		return
	}
	if req.Amount < getWechatMinTopup() {
		paymentError(c, common.NewMessage("Top-up amount cannot be less than {{min}}", map[string]any{"min": getWechatMinTopup()}))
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
	payAmount, payMoneyFen, err := normalizeWechatPayAmount(payMoney)
	if err != nil {
		if err.Error() == "invalid payment amount" {
			paymentError(c, common.NewMessage("Invalid parameters"))
		} else {
			paymentError(c, common.NewMessage("Payment amount is too low"))
		}
		return
	}

	client := wechatClientProvider()
	if client == nil {
		paymentError(c, common.NewMessage("Payment information has not been configured by administrator"))
		return
	}
	notifyURL, _ := wechatNotifyURLs()
	if setting.ValidateWechatNotifyURL(notifyURL) != nil {
		paymentError(c, common.NewMessage("Payment information has not been configured by administrator"))
		return
	}

	tradeNo := generateWechatTradeNo()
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
		PayMoneyFen:     payMoneyFen,
		TradeNo:         tradeNo,
		PaymentMethod:   model.PaymentMethodWechat,
		PaymentProvider: model.PaymentProviderWechat,
		CreateTime:      time.Now().Unix(),
		Status:          common.TopUpStatusPending,
	}
	if err := topUp.Insert(); err != nil {
		logger.LogError(ctx, common.LogText("WeChat failed to create top-up order user_id=%d trade_no=%s amount=%d error=%q", id, tradeNo, req.Amount, sanitizeWechatLogValue(err.Error())))
		paymentError(c, common.NewMessage("Failed to create order"))
		return
	}

	description := fmt.Sprintf("TUC%d", req.Amount)
	if len([]rune(description)) > 127 {
		description = string([]rune(description)[:127])
	}
	bm := gopay.BodyMap{}
	bm.Set("appid", strings.TrimSpace(setting.WechatPayAppID))
	bm.Set("mchid", strings.TrimSpace(setting.WechatPayMchID))
	bm.Set("description", description)
	bm.Set("out_trade_no", tradeNo)
	bm.Set("time_expire", time.Now().In(wechatTimeZone).Add(wechatPayValidDuration).Format(time.RFC3339))
	bm.Set("notify_url", notifyURL)
	bm.Set("amount", gopay.BodyMap{
		"total":    payMoneyFen,
		"currency": wechatCurrencyCNY,
	})

	traceCtx, meta := withWechatRequestMeta(ctx)
	callCtx, cancel := context.WithTimeout(traceCtx, wechatQueryTimeout)
	defer cancel()
	rsp, err := client.V3TransactionNative(callCtx, bm)
	requestID := meta.getRequestID()
	if err != nil {
		// 网络异常/超时属于结果不确定，保留待支付订单供查询/关单，不复用订单号。
		logger.LogWarn(ctx, common.LogText("WeChat native pay request ambiguous trade_no=%s%s error=%q", tradeNo, wechatRequestLogSuffix(requestID), sanitizeWechatLogValue(err.Error())))
		paymentError(c, common.NewMessage("Failed to start payment"))
		return
	}
	if rsp == nil {
		logger.LogWarn(ctx, common.LogText("WeChat native pay returned empty response trade_no=%s%s", tradeNo, wechatRequestLogSuffix(requestID)))
		paymentError(c, common.NewMessage("Failed to start payment"))
		return
	}
	if rsp.Code != wechatv3.Success {
		code := rsp.ErrResponse.Code
		message := rsp.ErrResponse.Message
		logger.LogWarn(ctx, common.LogText("WeChat native pay rejected trade_no=%s%s status=%d error=%q", tradeNo, wechatRequestLogSuffix(requestID), rsp.Code, wechatErrorText(code, message)))
		expirePendingWechatTopUp(tradeNo)
		paymentError(c, common.NewMessage("Failed to start payment"))
		return
	}
	codeURL := ""
	if rsp.Response != nil {
		codeURL = strings.TrimSpace(rsp.Response.CodeUrl)
	}
	if codeURL == "" || len(codeURL) > 512 {
		logger.LogWarn(ctx, common.LogText("WeChat native pay returned invalid code_url trade_no=%s%s", tradeNo, wechatRequestLogSuffix(requestID)))
		expirePendingWechatTopUp(tradeNo)
		paymentError(c, common.NewMessage("Failed to start payment"))
		return
	}
	if err := model.DB.Model(&model.TopUp{}).
		Where("id = ? AND status = ?", topUp.Id, common.TopUpStatusPending).
		Update("pay_url", codeURL).Error; err != nil {
		logger.LogWarn(ctx, common.LogText("WeChat failed to store pay_url trade_no=%s%s error=%q", tradeNo, wechatRequestLogSuffix(requestID), sanitizeWechatLogValue(err.Error())))
	}
	topUp.PayURL = codeURL

	logger.LogInfo(ctx, common.LogText("WeChat top-up order created user_id=%d trade_no=%s amount=%d money=%s%s", id, tradeNo, req.Amount, payAmount.StringFixed(2), wechatRequestLogSuffix(requestID)))
	c.JSON(http.StatusOK, gin.H{
		"message": "success",
		"data": gin.H{
			"trade_no":      tradeNo,
			"code_url":      codeURL,
			"pay_money":     payAmount.StringFixed(2),
			"pay_money_fen": payMoneyFen,
			"expires_at":    time.Now().Add(wechatPayValidDuration).Unix(),
		},
	})
}

func isWechatOrderExpired(topUp *model.TopUp) bool {
	if topUp == nil || topUp.CreateTime <= 0 {
		return false
	}
	return time.Now().After(time.Unix(topUp.CreateTime, 0).Add(wechatPayValidDuration))
}

func currentWechatOrderStatus(topUp *model.TopUp) string {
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

func markWechatOrderExpired(ctx context.Context, topUp *model.TopUp, reason string) bool {
	if err := model.UpdatePendingTopUpStatus(topUp.TradeNo, model.PaymentProviderWechat, common.TopUpStatusExpired); err != nil {
		logger.LogWarn(ctx, common.LogText("WeChat failed to expire order trade_no=%s reason=%s error=%q", topUp.TradeNo, reason, sanitizeWechatLogValue(err.Error())))
		return false
	}
	wechatStatusQueryTimes.Delete(topUp.TradeNo)
	logger.LogInfo(ctx, common.LogText("WeChat pending order expired trade_no=%s reason=%s", topUp.TradeNo, reason))
	return true
}

func markWechatOrderFailed(ctx context.Context, topUp *model.TopUp, reason string) bool {
	if err := model.UpdatePendingTopUpStatus(topUp.TradeNo, model.PaymentProviderWechat, common.TopUpStatusFailed); err != nil {
		logger.LogWarn(ctx, common.LogText("WeChat failed to mark order failed trade_no=%s reason=%s error=%q", topUp.TradeNo, reason, sanitizeWechatLogValue(err.Error())))
		return false
	}
	wechatStatusQueryTimes.Delete(topUp.TradeNo)
	logger.LogWarn(ctx, common.LogText("WeChat pending order marked failed trade_no=%s reason=%s", topUp.TradeNo, reason))
	return true
}

func closeExpiredWechatOrder(ctx context.Context, client *wechatv3.ClientV3, topUp *model.TopUp) bool {
	traceCtx, meta := withWechatRequestMeta(ctx)
	closeCtx, cancel := context.WithTimeout(traceCtx, wechatQueryTimeout)
	defer cancel()
	rsp, err := client.V3TransactionCloseOrder(closeCtx, topUp.TradeNo)
	requestID := meta.getRequestID()
	if err != nil {
		logger.LogWarn(ctx, common.LogText("WeChat order close failed trade_no=%s%s error=%q", topUp.TradeNo, wechatRequestLogSuffix(requestID), sanitizeWechatLogValue(err.Error())))
		return false
	}
	if rsp == nil {
		return false
	}
	if rsp.Code != wechatv3.Success {
		code := rsp.ErrResponse.Code
		message := rsp.ErrResponse.Message
		if strings.EqualFold(code, wechatOrderClosedCode) || strings.EqualFold(code, wechatOrderNotExistCode) {
			return markWechatOrderExpired(ctx, topUp, "close_order_closed")
		}
		logger.LogWarn(ctx, common.LogText("WeChat order close rejected trade_no=%s%s status=%d error=%q", topUp.TradeNo, wechatRequestLogSuffix(requestID), rsp.Code, wechatErrorText(code, message)))
		return false
	}
	return markWechatOrderExpired(ctx, topUp, "close")
}

// closeWechatPendingTopUp 调用微信关单；订单已支付时按现有结算逻辑入账并返回 paid=true，
// 渠道明确已关闭/订单不存在返回 closed=true，网络或结果不明确返回可重试错误。
func closeWechatPendingTopUp(ctx context.Context, client *wechatv3.ClientV3, topUp *model.TopUp, callerIp string) (closed bool, paid bool, err error) {
	traceCtx, meta := withWechatRequestMeta(ctx)
	closeCtx, cancel := context.WithTimeout(traceCtx, wechatQueryTimeout)
	defer cancel()
	rsp, err := client.V3TransactionCloseOrder(closeCtx, topUp.TradeNo)
	requestID := meta.getRequestID()
	if err != nil {
		logger.LogWarn(ctx, common.LogText("WeChat user close order failed trade_no=%s%s error=%q", topUp.TradeNo, wechatRequestLogSuffix(requestID), sanitizeWechatLogValue(err.Error())))
		return false, false, errTopUpCloseRetry
	}
	if rsp == nil {
		return false, false, errTopUpCloseRetry
	}
	if rsp.Code == wechatv3.Success {
		return true, false, nil
	}
	code := strings.TrimSpace(rsp.ErrResponse.Code)
	if strings.EqualFold(code, wechatOrderClosedCode) || strings.EqualFold(code, wechatOrderNotExistCode) {
		return true, false, nil
	}
	logger.LogWarn(ctx, common.LogText("WeChat user close order rejected trade_no=%s%s status=%d error=%q", topUp.TradeNo, wechatRequestLogSuffix(requestID), rsp.Code, wechatErrorText(code, rsp.ErrResponse.Message)))

	queryCtx, queryCancel := context.WithTimeout(traceCtx, wechatQueryTimeout)
	defer queryCancel()
	queryRsp, queryErr := client.V3TransactionQueryOrder(queryCtx, wechatv3.OutTradeNo, topUp.TradeNo)
	queryRequestID := meta.getRequestID()
	if queryErr != nil || queryRsp == nil {
		if queryErr != nil {
			logger.LogWarn(ctx, common.LogText("WeChat close fallback query failed trade_no=%s%s error=%q", topUp.TradeNo, wechatRequestLogSuffix(queryRequestID), sanitizeWechatLogValue(queryErr.Error())))
		}
		return false, false, errTopUpCloseRetry
	}
	if queryRsp.Code != wechatv3.Success {
		queryCode := strings.TrimSpace(queryRsp.ErrResponse.Code)
		if strings.EqualFold(queryCode, wechatOrderNotExistCode) {
			return true, false, nil
		}
		logger.LogWarn(ctx, common.LogText("WeChat close fallback query rejected trade_no=%s%s status=%d error=%q", topUp.TradeNo, wechatRequestLogSuffix(queryRequestID), queryRsp.Code, wechatErrorText(queryCode, queryRsp.ErrResponse.Message)))
		return false, false, errTopUpCloseRetry
	}
	order := queryRsp.Response
	if err := validateWechatQueryIdentity(topUp, order); err != nil {
		logger.LogError(ctx, common.LogText("WeChat close fallback query identity mismatch trade_no=%s%s reason=%s", topUp.TradeNo, wechatRequestLogSuffix(queryRequestID), err.Error()))
		return false, false, errTopUpCloseRetry
	}
	switch order.TradeState {
	case wechatTradeStateSuccess:
		if order.TransactionId == "" {
			return false, false, errTopUpCloseRetry
		}
		if err := validateWechatQueryAmount(topUp, order.Amount); err != nil {
			logger.LogError(ctx, common.LogText("WeChat close fallback query amount invalid trade_no=%s%s reason=%s", topUp.TradeNo, wechatRequestLogSuffix(queryRequestID), err.Error()))
			return false, false, errTopUpCloseRetry
		}
		alreadyDone, late, settleErr := model.RechargeWechat(
			topUp.TradeNo, order.TransactionId, int64(order.Amount.Total), order.Amount.Currency, callerIp,
		)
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
			logger.LogError(ctx, common.LogText("WeChat close fallback settlement failed trade_no=%s%s error=%q", topUp.TradeNo, wechatRequestLogSuffix(queryRequestID), sanitizeWechatLogValue(settleErr.Error())))
			return false, false, errTopUpCloseRetry
		}
		wechatStatusQueryTimes.Delete(topUp.TradeNo)
		if alreadyDone {
			logger.LogInfo(ctx, common.LogText("WeChat close fallback duplicate settlement ignored trade_no=%s%s", topUp.TradeNo, wechatRequestLogSuffix(queryRequestID)))
		} else if late {
			logger.LogWarn(ctx, common.LogText("WeChat close fallback LATE top-up succeeded trade_no=%s%s", topUp.TradeNo, wechatRequestLogSuffix(queryRequestID)))
		} else {
			logger.LogInfo(ctx, common.LogText("WeChat close fallback top-up succeeded trade_no=%s%s", topUp.TradeNo, wechatRequestLogSuffix(queryRequestID)))
		}
		return false, true, nil
	case wechatTradeStateClosed:
		return true, false, nil
	case wechatTradeStateNotPay, wechatTradeStatePaying:
		return false, false, errTopUpCloseRetry
	default:
		return false, false, errTopUpCloseRetry
	}
}

func validateWechatQueryIdentity(topUp *model.TopUp, order *wechatv3.QueryOrder) error {
	if order == nil {
		return errors.New("empty query response")
	}
	if order.OutTradeNo != topUp.TradeNo {
		return errors.New("out_trade_no mismatch")
	}
	if order.Mchid != strings.TrimSpace(setting.WechatPayMchID) {
		return errors.New("mchid mismatch")
	}
	if order.Appid != strings.TrimSpace(setting.WechatPayAppID) {
		return errors.New("appid mismatch")
	}
	return nil
}

func validateWechatQueryAmount(topUp *model.TopUp, amount *wechatv3.Amount) error {
	if amount == nil {
		return errors.New("missing amount")
	}
	if topUp.PayMoneyFen <= 0 || int64(amount.Total) != topUp.PayMoneyFen {
		return errors.New("amount mismatch")
	}
	if amount.Currency != wechatCurrencyCNY {
		return errors.New("currency mismatch")
	}
	if amount.PayerCurrency != "" && amount.PayerCurrency != wechatCurrencyCNY {
		return errors.New("payer currency mismatch")
	}
	return nil
}

// settleWechatOrderByQuery 查询微信订单并完成入账/过期/失败状态收敛。
// 第二个返回值表示结果是否已终止（后台对账不再反复复查）。
func settleWechatOrderByQuery(ctx context.Context, client *wechatv3.ClientV3, topUp *model.TopUp, callerIp string) (string, bool) {
	if topUp != nil && (topUp.Status == common.TopUpStatusSuccess || topUp.Status == common.TopUpStatusClosed || topUp.Status == common.TopUpStatusFailed) {
		return currentWechatOrderStatus(topUp), true
	}
	traceCtx, meta := withWechatRequestMeta(ctx)
	queryCtx, cancel := context.WithTimeout(traceCtx, wechatQueryTimeout)
	defer cancel()
	rsp, err := client.V3TransactionQueryOrder(queryCtx, wechatv3.OutTradeNo, topUp.TradeNo)
	requestID := meta.getRequestID()
	if err != nil {
		logger.LogWarn(ctx, common.LogText("WeChat order query failed trade_no=%s%s error=%q", topUp.TradeNo, wechatRequestLogSuffix(requestID), sanitizeWechatLogValue(err.Error())))
		return currentWechatOrderStatus(topUp), false
	}
	if rsp == nil {
		logger.LogWarn(ctx, common.LogText("WeChat order query returned empty response trade_no=%s%s", topUp.TradeNo, wechatRequestLogSuffix(requestID)))
		return currentWechatOrderStatus(topUp), false
	}
	if rsp.Code != wechatv3.Success {
		code := rsp.ErrResponse.Code
		message := rsp.ErrResponse.Message
		if strings.EqualFold(code, wechatOrderNotExistCode) {
			if topUp.Status == common.TopUpStatusExpired {
				return common.TopUpStatusExpired, true
			}
			if isWechatOrderExpired(topUp) && markWechatOrderExpired(ctx, topUp, "query_order_not_exist") {
				return common.TopUpStatusExpired, true
			}
			return currentWechatOrderStatus(topUp), false
		}
		logger.LogWarn(ctx, common.LogText("WeChat order query rejected trade_no=%s%s status=%d error=%q", topUp.TradeNo, wechatRequestLogSuffix(requestID), rsp.Code, wechatErrorText(code, message)))
		return currentWechatOrderStatus(topUp), false
	}
	order := rsp.Response
	if err := validateWechatQueryIdentity(topUp, order); err != nil {
		logger.LogError(ctx, common.LogText("WeChat order query identity mismatch trade_no=%s%s reason=%s", topUp.TradeNo, wechatRequestLogSuffix(requestID), err.Error()))
		return currentWechatOrderStatus(topUp), true
	}

	switch order.TradeState {
	case wechatTradeStateSuccess:
		if order.TransactionId == "" {
			logger.LogError(ctx, common.LogText("WeChat order query missing transaction_id trade_no=%s%s", topUp.TradeNo, wechatRequestLogSuffix(requestID)))
			return currentWechatOrderStatus(topUp), true
		}
		if err := validateWechatQueryAmount(topUp, order.Amount); err != nil {
			logger.LogError(ctx, common.LogText("WeChat order query amount invalid trade_no=%s%s reason=%s", topUp.TradeNo, wechatRequestLogSuffix(requestID), err.Error()))
			return currentWechatOrderStatus(topUp), true
		}
		alreadyDone, late, rechargeErr := model.RechargeWechat(
			topUp.TradeNo, order.TransactionId, int64(order.Amount.Total), order.Amount.Currency, callerIp,
		)
		if rechargeErr != nil {
			switch {
			case errors.Is(rechargeErr, model.ErrTopUpAmountMismatch),
				errors.Is(rechargeErr, model.ErrTopUpTransactionMismatch):
				logger.LogError(ctx, common.LogText("WeChat order query settlement mismatch trade_no=%s%s error=%q", topUp.TradeNo, wechatRequestLogSuffix(requestID), sanitizeWechatLogValue(rechargeErr.Error())))
			case errors.Is(rechargeErr, model.ErrTopUpLatePaymentRejected):
				logger.LogError(ctx, common.LogText("WeChat order query late payment rejected outside grace trade_no=%s%s created_at=%d", topUp.TradeNo, wechatRequestLogSuffix(requestID), topUp.CreateTime))
			case errors.Is(rechargeErr, model.ErrPaymentMethodMismatch),
				errors.Is(rechargeErr, model.ErrTopUpStatusInvalid),
				errors.Is(rechargeErr, model.ErrTopUpNotFound),
				errors.Is(rechargeErr, model.ErrInvalidTopUpQuota):
				logger.LogWarn(ctx, common.LogText("WeChat order query settlement rejected trade_no=%s%s error=%q", topUp.TradeNo, wechatRequestLogSuffix(requestID), sanitizeWechatLogValue(rechargeErr.Error())))
			default:
				logger.LogError(ctx, common.LogText("WeChat order query settlement failed trade_no=%s%s error=%q", topUp.TradeNo, wechatRequestLogSuffix(requestID), sanitizeWechatLogValue(rechargeErr.Error())))
				return currentWechatOrderStatus(topUp), false
			}
			return currentWechatOrderStatus(topUp), true
		}
		wechatStatusQueryTimes.Delete(topUp.TradeNo)
		if alreadyDone {
			logger.LogInfo(ctx, common.LogText("WeChat query duplicate settlement ignored trade_no=%s%s", topUp.TradeNo, wechatRequestLogSuffix(requestID)))
		} else if late {
			logger.LogWarn(ctx, common.LogText("WeChat LATE top-up succeeded via query trade_no=%s%s", topUp.TradeNo, wechatRequestLogSuffix(requestID)))
		} else {
			logger.LogInfo(ctx, common.LogText("WeChat top-up succeeded via query trade_no=%s%s", topUp.TradeNo, wechatRequestLogSuffix(requestID)))
		}
		return common.TopUpStatusSuccess, true
	case wechatTradeStateClosed:
		if topUp.Status == common.TopUpStatusExpired {
			return common.TopUpStatusExpired, true
		}
		if markWechatOrderExpired(ctx, topUp, "query_trade_closed") {
			return common.TopUpStatusExpired, true
		}
		return currentWechatOrderStatus(topUp), false
	case wechatTradeStateNotPay:
		if topUp.Status == common.TopUpStatusExpired {
			return common.TopUpStatusExpired, false
		}
		if isWechatOrderExpired(topUp) && closeExpiredWechatOrder(ctx, client, topUp) {
			return common.TopUpStatusExpired, true
		}
		return common.TopUpStatusPending, false
	case wechatTradeStatePayError:
		if topUp.Status == common.TopUpStatusPending && markWechatOrderFailed(ctx, topUp, "query_trade_payerror") {
			return common.TopUpStatusFailed, true
		}
		return currentWechatOrderStatus(topUp), true
	case wechatTradeStateRevoked:
		if topUp.Status == common.TopUpStatusPending && markWechatOrderFailed(ctx, topUp, "query_trade_revoked") {
			return common.TopUpStatusFailed, true
		}
		return currentWechatOrderStatus(topUp), true
	case wechatTradeStatePaying:
		return currentWechatOrderStatus(topUp), false
	case wechatTradeStateRefund:
		logger.LogWarn(ctx, common.LogText("WeChat order query returned refunded state for local pending order trade_no=%s%s", topUp.TradeNo, wechatRequestLogSuffix(requestID)))
		return currentWechatOrderStatus(topUp), true
	default:
		logger.LogWarn(ctx, common.LogText("WeChat order query unknown trade_state trade_no=%s%s trade_state=%s", topUp.TradeNo, wechatRequestLogSuffix(requestID), sanitizeWechatLogValue(order.TradeState)))
		return currentWechatOrderStatus(topUp), false
	}
}

func queryWechatOrderAndSettle(ctx context.Context, topUp *model.TopUp, callerIp string) string {
	now := time.Now()
	if last, ok := wechatStatusQueryTimes.Load(topUp.TradeNo); ok {
		if lastTime, ok := last.(time.Time); ok && now.Sub(lastTime) < wechatStatusQueryMinInterval {
			return currentWechatOrderStatus(topUp)
		}
	}
	recordWechatQueryTime(topUp.TradeNo, now)
	client := wechatClientProvider()
	if client == nil {
		return currentWechatOrderStatus(topUp)
	}
	status, _ := settleWechatOrderByQuery(ctx, client, topUp, callerIp)
	return status
}

// GetWechatStatus 供前端轮询微信订单状态；pending 或宽限期 expired 订单按节流频率主动查单。
func GetWechatStatus(c *gin.Context) {
	ctx := c.Request.Context()
	userId := c.GetInt("id")
	tradeNo := strings.TrimSpace(c.Query("trade_no"))
	if tradeNo == "" {
		paymentError(c, common.NewMessage("Invalid parameters"))
		return
	}
	topUp := model.GetTopUpByTradeNo(tradeNo)
	if topUp == nil || topUp.UserId != userId || topUp.PaymentProvider != model.PaymentProviderWechat {
		paymentError(c, common.NewMessage("Top-up order not found"))
		return
	}
	status := topUp.Status
	canQuery := status == common.TopUpStatusPending ||
		(status == common.TopUpStatusExpired && model.IsWechatLateSettlementAllowed(topUp))
	if canQuery {
		status = queryWechatOrderAndSettle(ctx, topUp, c.ClientIP())
	} else {
		wechatStatusQueryTimes.Delete(tradeNo)
	}
	common.ApiSuccess(c, gin.H{
		"trade_no":   tradeNo,
		"status":     status,
		"expires_at": time.Unix(topUp.CreateTime, 0).Add(wechatPayValidDuration).Unix(),
	})
}

type wechatNotifyEnvelope struct {
	ID           string             `json:"id"`
	CreateTime   string             `json:"create_time"`
	EventType    string             `json:"event_type"`
	Summary      string             `json:"summary"`
	ResourceType string             `json:"resource_type"`
	Resource     *wechatv3.Resource `json:"resource"`
}

type wechatNotifyAmount struct {
	Total         int64  `json:"total"`
	PayerTotal    int64  `json:"payer_total"`
	Currency      string `json:"currency"`
	PayerCurrency string `json:"payer_currency"`
}

type wechatPayNotifyResource struct {
	Appid         string              `json:"appid"`
	Mchid         string              `json:"mchid"`
	OutTradeNo    string              `json:"out_trade_no"`
	TransactionId string              `json:"transaction_id"`
	TradeType     string              `json:"trade_type"`
	TradeState    string              `json:"trade_state"`
	Amount        *wechatNotifyAmount `json:"amount"`
}

type wechatRefundNotifyAmount struct {
	Total       int64  `json:"total"`
	Refund      int64  `json:"refund"`
	PayerTotal  int64  `json:"payer_total"`
	PayerRefund int64  `json:"payer_refund"`
	Currency    string `json:"currency"`
}

type wechatRefundNotifyResource struct {
	Mchid               string                    `json:"mchid"`
	OutTradeNo          string                    `json:"out_trade_no"`
	TransactionId       string                    `json:"transaction_id"`
	OutRefundNo         string                    `json:"out_refund_no"`
	RefundId            string                    `json:"refund_id"`
	RefundStatus        string                    `json:"refund_status"`
	SuccessTime         string                    `json:"success_time"`
	UserReceivedAccount string                    `json:"user_received_account"`
	Amount              *wechatRefundNotifyAmount `json:"amount"`
}

func respondWechatNotifyFailure(c *gin.Context, status int, message string) {
	c.JSON(status, gin.H{"code": "FAIL", "message": message})
}

// verifyWechatNotifyEnvelope 校验回调请求头、时间戳、公钥序列号、签名并解析报文。
// 验签/解密失败时不返回调用方业务数据，由调用方以 4xx/5xx 应答。
func verifyWechatNotifyEnvelope(c *gin.Context) (*wechatNotifyEnvelope, int, string) {
	ctx := c.Request.Context()
	if !isWechatWebhookEnabled() {
		logger.LogWarn(ctx, common.LogText("WeChat notify rejected reason=webhook_disabled path=%q client_ip=%s", c.Request.RequestURI, c.ClientIP()))
		return nil, http.StatusServiceUnavailable, "webhook disabled"
	}
	if c.Request.Body == nil {
		return nil, http.StatusBadRequest, "empty body"
	}
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, wechatNotifyMaxBodyBytes+1))
	if err != nil || len(body) == 0 || len(body) > wechatNotifyMaxBodyBytes {
		logger.LogWarn(ctx, common.LogText("WeChat notify rejected reason=invalid_body path=%q client_ip=%s", c.Request.RequestURI, c.ClientIP()))
		return nil, http.StatusBadRequest, "invalid body"
	}
	timestamp := strings.TrimSpace(c.GetHeader("Wechatpay-Timestamp"))
	nonce := strings.TrimSpace(c.GetHeader("Wechatpay-Nonce"))
	signature := strings.TrimSpace(c.GetHeader("Wechatpay-Signature"))
	serial := strings.TrimSpace(c.GetHeader("Wechatpay-Serial"))
	if timestamp == "" || nonce == "" || signature == "" || serial == "" {
		logger.LogWarn(ctx, common.LogText("WeChat notify rejected reason=missing_signature_headers path=%q client_ip=%s", c.Request.RequestURI, c.ClientIP()))
		return nil, http.StatusBadRequest, "missing signature headers"
	}
	timestampSeconds, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		logger.LogWarn(ctx, common.LogText("WeChat notify rejected reason=invalid_timestamp path=%q client_ip=%s", c.Request.RequestURI, c.ClientIP()))
		return nil, http.StatusBadRequest, "invalid timestamp"
	}
	now := time.Now()
	if delta := now.Sub(time.Unix(timestampSeconds, 0)); delta > wechatNotifyTimestampTolerance || delta < -wechatNotifyTimestampTolerance {
		logger.LogWarn(ctx, common.LogText("WeChat notify rejected reason=stale_timestamp path=%q client_ip=%s", c.Request.RequestURI, c.ClientIP()))
		return nil, http.StatusBadRequest, "stale timestamp"
	}
	if serial != strings.TrimSpace(setting.WechatPayPublicKeyID) {
		logger.LogWarn(ctx, common.LogText("WeChat notify rejected reason=serial_mismatch path=%q client_ip=%s serial=%q", c.Request.RequestURI, c.ClientIP(), sanitizeWechatLogValue(serial)))
		return nil, http.StatusBadRequest, "serial mismatch"
	}
	publicKey, err := xpem.DecodePublicKey([]byte(strings.TrimSpace(setting.WechatPayPublicKeyPEM)))
	if err != nil || publicKey == nil {
		logger.LogError(ctx, common.LogText("WeChat notify rejected reason=public_key_invalid path=%q client_ip=%s", c.Request.RequestURI, c.ClientIP()))
		return nil, http.StatusInternalServerError, "public key unavailable"
	}
	if err := wechatv3.V3VerifySignByPK(timestamp, nonce, string(body), signature, publicKey); err != nil {
		logger.LogWarn(ctx, common.LogText("WeChat notify rejected reason=signature_invalid path=%q client_ip=%s", c.Request.RequestURI, c.ClientIP()))
		return nil, http.StatusBadRequest, "invalid signature"
	}
	var envelope wechatNotifyEnvelope
	if err := common.Unmarshal(body, &envelope); err != nil {
		logger.LogWarn(ctx, common.LogText("WeChat notify rejected reason=invalid_envelope path=%q client_ip=%s", c.Request.RequestURI, c.ClientIP()))
		return nil, http.StatusBadRequest, "invalid envelope"
	}
	if envelope.Resource == nil || strings.TrimSpace(envelope.Resource.Ciphertext) == "" || strings.TrimSpace(envelope.Resource.Nonce) == "" {
		logger.LogWarn(ctx, common.LogText("WeChat notify rejected reason=missing_resource path=%q client_ip=%s", c.Request.RequestURI, c.ClientIP()))
		return nil, http.StatusBadRequest, "missing resource"
	}
	if envelope.Resource.Algorithm != "" && envelope.Resource.Algorithm != "AEAD_AES_256_GCM" {
		logger.LogWarn(ctx, common.LogText("WeChat notify rejected reason=unsupported_algorithm path=%q client_ip=%s", c.Request.RequestURI, c.ClientIP()))
		return nil, http.StatusBadRequest, "unsupported algorithm"
	}
	return &envelope, 0, ""
}

func decryptWechatNotifyResource(resource *wechatv3.Resource, out any) error {
	if resource == nil {
		return errors.New("missing resource")
	}
	plain, err := wechatv3.V3DecryptNotifyCipherTextToBytes(
		resource.Ciphertext, resource.Nonce, resource.AssociatedData, strings.TrimSpace(setting.WechatPayAPIv3Key),
	)
	if err != nil {
		return err
	}
	return common.Unmarshal(plain, out)
}

// WechatPayNotify 处理微信支付成功回调：验签 → 解密 → 核对商户/订单/金额/币种 → 幂等入账 → 应答。
func WechatPayNotify(c *gin.Context) {
	ctx := c.Request.Context()
	envelope, status, reason := verifyWechatNotifyEnvelope(c)
	if envelope == nil {
		respondWechatNotifyFailure(c, status, reason)
		return
	}
	if envelope.EventType != "TRANSACTION.SUCCESS" {
		logger.LogWarn(ctx, common.LogText("WeChat pay notify rejected reason=unexpected_event_type path=%q client_ip=%s event_type=%s", c.Request.RequestURI, c.ClientIP(), sanitizeWechatLogValue(envelope.EventType)))
		respondWechatNotifyFailure(c, http.StatusBadRequest, "unsupported event")
		return
	}
	var resource wechatPayNotifyResource
	if err := decryptWechatNotifyResource(envelope.Resource, &resource); err != nil {
		logger.LogWarn(ctx, common.LogText("WeChat pay notify rejected reason=decrypt_failed path=%q client_ip=%s", c.Request.RequestURI, c.ClientIP()))
		respondWechatNotifyFailure(c, http.StatusBadRequest, "decrypt failed")
		return
	}
	tradeNo := strings.TrimSpace(resource.OutTradeNo)
	if resource.Mchid != strings.TrimSpace(setting.WechatPayMchID) ||
		resource.Appid != strings.TrimSpace(setting.WechatPayAppID) {
		logger.LogWarn(ctx, common.LogText("WeChat pay notify rejected reason=merchant_mismatch trade_no=%s", tradeNo))
		respondWechatNotifyFailure(c, http.StatusBadRequest, "merchant mismatch")
		return
	}
	if tradeNo == "" || strings.TrimSpace(resource.TransactionId) == "" ||
		resource.TradeState != wechatTradeStateSuccess {
		logger.LogWarn(ctx, common.LogText("WeChat pay notify rejected reason=invalid_resource trade_no=%s trade_state=%s", tradeNo, sanitizeWechatLogValue(resource.TradeState)))
		respondWechatNotifyFailure(c, http.StatusBadRequest, "invalid transaction")
		return
	}
	if resource.Amount == nil || resource.Amount.Currency != wechatCurrencyCNY ||
		(resource.Amount.PayerCurrency != "" && resource.Amount.PayerCurrency != wechatCurrencyCNY) {
		logger.LogWarn(ctx, common.LogText("WeChat pay notify rejected reason=currency_mismatch trade_no=%s", tradeNo))
		respondWechatNotifyFailure(c, http.StatusBadRequest, "currency mismatch")
		return
	}
	topUp := model.GetTopUpByTradeNo(tradeNo)
	if topUp == nil || topUp.PaymentProvider != model.PaymentProviderWechat {
		logger.LogWarn(ctx, common.LogText("WeChat pay notify rejected reason=order_not_found trade_no=%s", tradeNo))
		respondWechatNotifyFailure(c, http.StatusBadRequest, "order not found")
		return
	}
	if topUp.PayMoneyFen <= 0 || resource.Amount.Total != topUp.PayMoneyFen {
		logger.LogError(ctx, common.LogText("WeChat pay notify rejected reason=amount_mismatch trade_no=%s total=%d expected_fen=%d", tradeNo, resource.Amount.Total, topUp.PayMoneyFen))
		respondWechatNotifyFailure(c, http.StatusBadRequest, "amount mismatch")
		return
	}
	if topUp.ProviderTradeNo != "" && topUp.ProviderTradeNo != resource.TransactionId {
		logger.LogError(ctx, common.LogText("WeChat pay notify rejected reason=transaction_mismatch trade_no=%s", tradeNo))
		respondWechatNotifyFailure(c, http.StatusBadRequest, "transaction mismatch")
		return
	}

	LockOrder(tradeNo)
	defer UnlockOrder(tradeNo)
	alreadyDone, late, err := model.RechargeWechat(
		tradeNo, resource.TransactionId, resource.Amount.Total, resource.Amount.Currency, c.ClientIP(),
	)
	if err != nil {
		switch {
		case errors.Is(err, model.ErrTopUpAmountMismatch), errors.Is(err, model.ErrTopUpTransactionMismatch):
			logger.LogError(ctx, common.LogText("WeChat pay notify settlement mismatch trade_no=%s error=%q", tradeNo, sanitizeWechatLogValue(err.Error())))
			respondWechatNotifyFailure(c, http.StatusBadRequest, "amount or transaction mismatch")
		case errors.Is(err, model.ErrTopUpLatePaymentRejected):
			logger.LogError(ctx, common.LogText("WeChat pay notify late payment rejected outside grace trade_no=%s created_at=%d", tradeNo, topUp.CreateTime))
			respondWechatNotifyFailure(c, http.StatusBadRequest, "late payment rejected")
		case errors.Is(err, model.ErrTopUpNotFound), errors.Is(err, model.ErrPaymentMethodMismatch), errors.Is(err, model.ErrTopUpStatusInvalid):
			logger.LogWarn(ctx, common.LogText("WeChat pay notify settlement rejected trade_no=%s error=%q", tradeNo, sanitizeWechatLogValue(err.Error())))
			respondWechatNotifyFailure(c, http.StatusBadRequest, "order cannot be settled")
		default:
			logger.LogError(ctx, common.LogText("WeChat pay notify settlement failed trade_no=%s error=%q", tradeNo, sanitizeWechatLogValue(err.Error())))
			respondWechatNotifyFailure(c, http.StatusInternalServerError, "settlement failed")
		}
		return
	}
	if alreadyDone {
		logger.LogInfo(ctx, common.LogText("WeChat duplicate pay notify ignored trade_no=%s", tradeNo))
	} else if late {
		logger.LogWarn(ctx, common.LogText("WeChat LATE top-up succeeded via notify trade_no=%s", tradeNo))
	} else {
		logger.LogInfo(ctx, common.LogText("WeChat top-up succeeded via notify trade_no=%s", tradeNo))
	}
	c.Status(http.StatusOK)
}

// 保留这些引用在单独退款文件中实现，避免支付成功回调依赖退款状态逻辑。
var _ = xpem.DecodePublicKey

func needsWechatManualCompleteVerification(topUp *model.TopUp) bool {
	return topUp != nil &&
		topUp.PaymentProvider == model.PaymentProviderWechat &&
		(topUp.Status == common.TopUpStatusPending || topUp.Status == common.TopUpStatusExpired)
}

// verifyWechatOrderPaidForManualComplete 管理员补单前向微信查单确认已支付，
// 并核对商户号、AppID、订单号、交易号、金额（分）与币种。
func verifyWechatOrderPaidForManualComplete(ctx context.Context, topUp *model.TopUp) (string, error) {
	client := wechatClientProvider()
	if client == nil {
		return "", common.NewMessage("WeChat Pay client is not configured")
	}
	traceCtx, meta := withWechatRequestMeta(ctx)
	queryCtx, cancel := context.WithTimeout(traceCtx, wechatQueryTimeout)
	defer cancel()
	rsp, err := client.V3TransactionQueryOrder(queryCtx, wechatv3.OutTradeNo, topUp.TradeNo)
	requestID := meta.getRequestID()
	if err != nil {
		logger.LogWarn(ctx, common.LogText("WeChat manual complete query failed trade_no=%s%s error=%q", topUp.TradeNo, wechatRequestLogSuffix(requestID), sanitizeWechatLogValue(err.Error())))
		return "", common.NewMessage("WeChat Pay order query failed; cannot complete the order")
	}
	if rsp == nil {
		return "", common.NewMessage("WeChat Pay order query failed; cannot complete the order")
	}
	if rsp.Code != wechatv3.Success {
		code := strings.TrimSpace(rsp.ErrResponse.Code)
		message := strings.TrimSpace(rsp.ErrResponse.Message)
		logger.LogWarn(ctx, common.LogText("WeChat manual complete query rejected trade_no=%s%s status=%d error=%q", topUp.TradeNo, wechatRequestLogSuffix(requestID), rsp.Code, wechatErrorText(code, message)))
		return "", common.NewMessage("WeChat Pay order is not paid; cannot complete the order")
	}
	order := rsp.Response
	if order == nil {
		return "", common.NewMessage("WeChat Pay order is not paid; cannot complete the order")
	}
	if order.OutTradeNo != topUp.TradeNo {
		logger.LogError(ctx, common.LogText("WeChat manual complete out_trade_no mismatch trade_no=%s%s", topUp.TradeNo, wechatRequestLogSuffix(requestID)))
		return "", common.NewMessage("WeChat Pay order information does not match")
	}
	if err := validateWechatQueryIdentity(topUp, order); err != nil {
		logger.LogError(ctx, common.LogText("WeChat manual complete identity mismatch trade_no=%s%s reason=%s", topUp.TradeNo, wechatRequestLogSuffix(requestID), err.Error()))
		return "", common.NewMessage("WeChat Pay order information does not match")
	}
	if order.TradeState != wechatTradeStateSuccess || strings.TrimSpace(order.TransactionId) == "" {
		logger.LogWarn(ctx, common.LogText("WeChat manual complete order not paid trade_no=%s%s trade_state=%s", topUp.TradeNo, wechatRequestLogSuffix(requestID), sanitizeWechatLogValue(order.TradeState)))
		return "", common.NewMessage("WeChat Pay order is not paid; cannot complete the order")
	}
	if err := validateWechatQueryAmount(topUp, order.Amount); err != nil {
		logger.LogError(ctx, common.LogText("WeChat manual complete amount invalid trade_no=%s%s reason=%s", topUp.TradeNo, wechatRequestLogSuffix(requestID), err.Error()))
		return "", common.NewMessage("WeChat Pay paid amount does not match the order amount")
	}
	return strings.TrimSpace(order.TransactionId), nil
}
