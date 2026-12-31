package controller

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/Calcium-Ion/go-epay/epay"
	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
	"github.com/shopspring/decimal"
)

var errTopUpCloseRetry = errors.New("top-up close retry")

type TopUpActionRequest struct {
	TradeNo string `json:"trade_no"`
}

func readTopUpActionTradeNo(c *gin.Context) (string, bool) {
	var req TopUpActionRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		paymentError(c, common.NewMessage("Invalid parameters"))
		return "", false
	}
	tradeNo := strings.TrimSpace(req.TradeNo)
	if tradeNo == "" {
		paymentError(c, common.NewMessage("Invalid parameters"))
		return "", false
	}
	return tradeNo, true
}

func GetTopUpInfo(c *gin.Context) {
	complianceConfirmed := operation_setting.IsPaymentComplianceConfirmed()

	// 获取支付方式：仅在易支付真正启用时返回 PayMethods，
	// 避免未配置易支付时默认的 alipay/wxpay 等入口与直连渠道重复或默认选中错误。
	payMethods := []map[string]string{}
	if complianceConfirmed && isEpayTopUpEnabled() {
		payMethods = append(payMethods, operation_setting.PayMethods...)
	}

	// 如果启用了 Stripe 支付，添加到支付方法列表
	if isStripeTopUpEnabled() {
		// 检查是否已经包含 Stripe
		hasStripe := false
		for _, method := range payMethods {
			if method["type"] == "stripe" {
				hasStripe = true
				break
			}
		}

		if !hasStripe {
			stripeMethod := map[string]string{
				"name":      "Stripe",
				"type":      "stripe",
				"color":     "#635BFF",
				"min_topup": strconv.Itoa(setting.StripeMinTopUp),
			}
			payMethods = append(payMethods, stripeMethod)
		}
	}

	// 如果启用了支付宝直连，添加到支付方法列表
	enableAlipay := isAlipayTopUpEnabled()
	if enableAlipay {
		hasAlipay := false
		for _, method := range payMethods {
			if method["type"] == model.PaymentMethodAlipay {
				hasAlipay = true
				break
			}
		}
		if !hasAlipay {
			payMethods = append(payMethods, map[string]string{
				"name":      "支付宝",
				"type":      model.PaymentMethodAlipay,
				"color":     "#1677FF",
				"min_topup": strconv.FormatInt(getAlipayMinTopup(), 10),
			})
		}
	}

	// 微信支付 Native 直连（普通商户 APIv3）支付方式。
	enableWechat := isWechatTopUpEnabled()
	if enableWechat {
		hasWechat := false
		for _, method := range payMethods {
			if method["type"] == model.PaymentMethodWechat {
				hasWechat = true
				break
			}
		}
		if !hasWechat {
			payMethods = append(payMethods, map[string]string{
				"name":      "微信支付",
				"type":      model.PaymentMethodWechat,
				"color":     "#07C160",
				"min_topup": strconv.FormatInt(getWechatMinTopup(), 10),
			})
		}
	}

	// 公对公转账充值方式；资格校验结果单独返回，资格不可用时仍在 pay_methods 中保留入口，
	// 由前端在页内显示企业认证提示，不隐藏支付方式按钮。
	enableBankTransfer := isBankTransferTopUpEnabled()
	if enableBankTransfer {
		hasBankTransfer := false
		for _, method := range payMethods {
			if method["type"] == model.PaymentMethodBankTransfer {
				hasBankTransfer = true
				break
			}
		}
		if !hasBankTransfer {
			payMethods = append(payMethods, map[string]string{
				"name":      "公对公转账",
				"type":      model.PaymentMethodBankTransfer,
				"color":     "#0F766E",
				"min_topup": strconv.FormatInt(getBankTransferMinTopup(), 10),
			})
		}
	}
	bankTransferEligible, bankTransferIneligibleReason := getBankTransferEligibility(c.GetInt("id"))

	// Waffo Pancake is displayed above the standard Waffo gateway.
	enableWaffoPancake := isWaffoPancakeTopUpEnabled()
	if enableWaffoPancake {
		hasWaffoPancake := false
		for _, method := range payMethods {
			if method["type"] == model.PaymentMethodWaffoPancake {
				hasWaffoPancake = true
				break
			}
		}

		if !hasWaffoPancake {
			payMethods = append(payMethods, map[string]string{
				"name":      "Waffo Pancake",
				"type":      model.PaymentMethodWaffoPancake,
				"color":     "#F97316",
				"min_topup": strconv.Itoa(setting.WaffoPancakeMinTopUp),
			})
		}
	}

	// 如果启用了 Waffo 支付，添加到支付方法列表
	enableWaffo := isWaffoTopUpEnabled()
	if enableWaffo {
		hasWaffo := false
		for _, method := range payMethods {
			if method["type"] == model.PaymentMethodWaffo {
				hasWaffo = true
				break
			}
		}

		if !hasWaffo {
			waffoMethod := map[string]string{
				"name":      "Waffo (Global Payment)",
				"type":      model.PaymentMethodWaffo,
				"color":     "#3B82F6",
				"min_topup": strconv.Itoa(setting.WaffoMinTopUp),
			}
			payMethods = append(payMethods, waffoMethod)
		}
	}

	data := gin.H{
		"enable_online_topup":              isEpayTopUpEnabled(),
		"enable_alipay_topup":              enableAlipay,
		"alipay_min_topup":                 getAlipayMinTopup(),
		"enable_wechat_topup":              enableWechat,
		"wechat_min_topup":                 getWechatMinTopup(),
		"enable_bank_transfer_topup":       enableBankTransfer,
		"bank_transfer_min_topup":          getBankTransferMinTopup(),
		"bank_transfer_eligible":           bankTransferEligible,
		"bank_transfer_ineligible_reason":  bankTransferIneligibleReason,
		"enable_stripe_topup":              isStripeTopUpEnabled(),
		"enable_creem_topup":               isCreemTopUpEnabled(),
		"enable_waffo_topup":               enableWaffo,
		"enable_waffo_pancake_topup":       enableWaffoPancake,
		"enable_redemption":                complianceConfirmed,
		"payment_compliance_confirmed":     complianceConfirmed,
		"payment_compliance_terms_version": operation_setting.CurrentComplianceTermsVersion,
		"waffo_pay_methods": func() any {
			if enableWaffo {
				return setting.GetWaffoPayMethods()
			}
			return nil
		}(),
		"creem_products":          setting.CreemProducts,
		"pay_methods":             payMethods,
		"min_topup":               operation_setting.MinTopUp,
		"stripe_min_topup":        setting.StripeMinTopUp,
		"waffo_min_topup":         setting.WaffoMinTopUp,
		"waffo_pancake_min_topup": setting.WaffoPancakeMinTopUp,
		"amount_options":          operation_setting.GetPaymentSetting().AmountOptions,
		"discount":                operation_setting.GetPaymentSetting().AmountDiscount,
		"topup_link":              common.TopUpLink,
	}
	common.ApiSuccess(c, data)
}

type EpayRequest struct {
	Amount        int64  `json:"amount"`
	PaymentMethod string `json:"payment_method"`
}

type AmountRequest struct {
	Amount int64 `json:"amount"`
}

func GetEpayClient() *epay.Client {
	if operation_setting.PayAddress == "" || operation_setting.EpayId == "" {
		return nil
	}
	config := &epay.Config{
		PartnerID: operation_setting.EpayId,
		Key:       operation_setting.EpayKey,
	}
	if paymentSetting := operation_setting.GetPaymentSetting(); paymentSetting.EpaySignType == operation_setting.EpaySignTypeRSA {
		config.SignType = epay.SignTypeRSA
		config.MerchantPrivateKey = paymentSetting.EpayMerchantPrivateKey
		config.PlatformPublicKey = paymentSetting.EpayPlatformPublicKey
	} else if operation_setting.EpayKey == "" {
		return nil
	}
	withUrl, err := epay.NewClient(config, operation_setting.PayAddress)
	if err != nil {
		return nil
	}
	return withUrl
}

func epayCallbackPartnerMatches(client *epay.Client, params map[string]string) bool {
	if client == nil || client.Config == nil {
		return false
	}
	if !strings.EqualFold(client.Config.SignType, epay.SignTypeRSA) {
		return true
	}
	expectedPID := client.Config.PartnerID
	if strings.TrimSpace(expectedPID) == "" {
		return false
	}
	return params["pid"] == expectedPID
}

func getPayMoney(amount int64, group string) float64 {
	dAmount := decimal.NewFromInt(amount)
	// 充值金额以“展示类型”为准：
	// - USD/CNY: 前端传 amount 为金额单位；TOKENS: 前端传 tokens，需要换成 USD 金额
	if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeTokens {
		dQuotaPerUnit := decimal.NewFromFloat(common.QuotaPerUnit)
		dAmount = dAmount.Div(dQuotaPerUnit)
	}

	topupGroupRatio := common.GetTopupGroupRatio(group)
	if topupGroupRatio == 0 {
		topupGroupRatio = 1
	}

	dTopupGroupRatio := decimal.NewFromFloat(topupGroupRatio)
	dPrice := decimal.NewFromFloat(operation_setting.Price)
	// apply optional preset discount by the original request amount (if configured), default 1.0
	discount := 1.0
	if ds, ok := operation_setting.GetPaymentSetting().AmountDiscount[int(amount)]; ok {
		if ds > 0 {
			discount = ds
		}
	}
	dDiscount := decimal.NewFromFloat(discount)

	payMoney := dAmount.Mul(dPrice).Mul(dTopupGroupRatio).Mul(dDiscount)

	return payMoney.InexactFloat64()
}

func getMinTopup() int64 {
	minTopup := operation_setting.MinTopUp
	if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeTokens {
		dMinTopup := decimal.NewFromInt(int64(minTopup))
		dQuotaPerUnit := decimal.NewFromFloat(common.QuotaPerUnit)
		quota, err := common.WalletQuotaFromDecimalStrict(dMinTopup.Mul(dQuotaPerUnit))
		if err != nil {
			return common.MaxWalletQuota
		}
		minTopup = quota
	}
	return int64(minTopup)
}

func getTopUpQuota(amount int64) (int, error) {
	quota := decimal.NewFromInt(amount)
	if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeTokens {
		quotaPerUnit := decimal.NewFromFloat(common.QuotaPerUnit)
		quota = decimal.NewFromInt(quota.Div(quotaPerUnit).IntPart()).Mul(quotaPerUnit)
	} else {
		quota = quota.Mul(decimal.NewFromFloat(common.QuotaPerUnit))
	}
	return common.WalletQuotaFromDecimalStrict(quota)
}

func getMaxTopUpAmount() int64 {
	if common.QuotaPerUnit <= 0 {
		return 0
	}
	quotaPerUnit := decimal.NewFromFloat(common.QuotaPerUnit)
	maxStoredAmount := decimal.NewFromInt(common.MaxWalletQuota).
		Div(quotaPerUnit).
		Floor()
	if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeTokens {
		return maxStoredAmount.Add(decimal.NewFromInt(1)).
			Mul(quotaPerUnit).
			Ceil().
			Sub(decimal.NewFromInt(1)).
			IntPart()
	}
	return maxStoredAmount.IntPart()
}

func validateCreditedQuota(quota decimal.Decimal) (int, error) {
	value, err := common.WalletQuotaFromDecimalStrict(quota)
	if err != nil {
		return 0, common.NewMessage("Top-up quota exceeds the range the system can represent")
	}
	if value <= 0 {
		return 0, common.NewMessage("Top-up quota must be greater than 0")
	}
	return value, nil
}

func validateTopUpQuota(amount int64) (int, error) {
	quota, err := getTopUpQuota(amount)
	if err == nil && quota > 0 {
		return quota, nil
	}
	maxAmount := getMaxTopUpAmount()
	if maxAmount > 0 && amount > maxAmount {
		return 0, common.NewMessage("Top-up amount cannot exceed {{max}}", map[string]any{"max": maxAmount})
	}
	return 0, common.NewMessage("Invalid top-up amount")
}

// paymentError answers payment endpoints in their {"message": "error",
// "data": text} shape. When err is or wraps a *common.Message, the response
// also carries message_key and message_params for the web console.
func paymentError(c *gin.Context, err error) {
	body := gin.H{"message": "error", "data": err.Error()}
	var message *common.Message
	if errors.As(err, &message) {
		maps.Copy(body, message.Fields())
	}
	c.JSON(http.StatusOK, body)
}

func rejectInvalidCreditedQuota(c *gin.Context, userId int, quota decimal.Decimal) bool {
	creditedQuota, err := validateCreditedQuota(quota)
	if err == nil {
		err = model.ValidateTopUpQuotaCapacity(userId, creditedQuota)
	}
	if err != nil {
		paymentError(c, err)
		return true
	}
	return false
}

func rejectInvalidTopUpQuota(c *gin.Context, userId int, amount int64) bool {
	creditedQuota, err := validateTopUpQuota(amount)
	if err == nil {
		err = model.ValidateTopUpQuotaCapacity(userId, creditedQuota)
	}
	if err != nil {
		paymentError(c, err)
		return true
	}
	return false
}

func RequestEpay(c *gin.Context) {
	var req EpayRequest
	err := c.ShouldBindJSON(&req)
	if err != nil {
		paymentError(c, common.NewMessage("Invalid parameters"))
		return
	}
	if req.Amount < getMinTopup() {
		paymentError(c, common.NewMessage("Top-up amount cannot be less than {{min}}", map[string]any{"min": getMinTopup()}))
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
	if payMoney < 0.01 {
		paymentError(c, common.NewMessage("Payment amount is too low"))
		return
	}

	if !operation_setting.ContainsPayMethod(req.PaymentMethod) {
		paymentError(c, common.NewMessage("Payment method does not exist"))
		return
	}

	callBackAddress := service.GetCallbackAddress()
	returnUrl, _ := url.Parse(paymentReturnPath("/usage-logs"))
	notifyUrl, _ := url.Parse(callBackAddress + "/api/user/epay/notify")
	tradeNo := fmt.Sprintf("%s%d", common.GetRandomString(6), time.Now().Unix())
	tradeNo = fmt.Sprintf("USR%dNO%s", id, tradeNo)
	client := GetEpayClient()
	if client == nil {
		paymentError(c, common.NewMessage("Payment information has not been configured by administrator"))
		return
	}
	uri, params, err := client.Purchase(&epay.PurchaseArgs{
		Type:           req.PaymentMethod,
		ServiceTradeNo: tradeNo,
		Name:           fmt.Sprintf("TUC%d", req.Amount),
		Money:          strconv.FormatFloat(payMoney, 'f', 2, 64),
		Device:         epay.PC,
		NotifyUrl:      notifyUrl,
		ReturnUrl:      returnUrl,
	})
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Epay failed to start payment user_id=%d trade_no=%s payment_method=%s amount=%d error=%q", id, tradeNo, req.PaymentMethod, req.Amount, err.Error()))
		paymentError(c, common.NewMessage("Failed to start payment"))
		return
	}
	amount := req.Amount
	if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeTokens {
		dAmount := decimal.NewFromInt(int64(amount))
		dQuotaPerUnit := decimal.NewFromFloat(common.QuotaPerUnit)
		amount = dAmount.Div(dQuotaPerUnit).IntPart()
	}
	topUp := &model.TopUp{
		UserId:          id,
		Amount:          amount,
		Money:           payMoney,
		TradeNo:         tradeNo,
		PaymentMethod:   req.PaymentMethod,
		PaymentProvider: model.PaymentProviderEpay,
		CreateTime:      time.Now().Unix(),
		Status:          common.TopUpStatusPending,
	}
	err = topUp.Insert()
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Epay failed to create top-up order user_id=%d trade_no=%s payment_method=%s amount=%d error=%q", id, tradeNo, req.PaymentMethod, req.Amount, err.Error()))
		paymentError(c, common.NewMessage("Failed to create order"))
		return
	}
	logger.LogInfo(c.Request.Context(), common.LogText("Epay top-up order created user_id=%d trade_no=%s payment_method=%s amount=%d money=%.2f uri=%q params=%q", id, tradeNo, req.PaymentMethod, req.Amount, payMoney, uri, common.GetJsonString(params)))
	c.JSON(http.StatusOK, gin.H{"message": "success", "data": params, "url": uri})
}

// tradeNo lock
var orderLocks sync.Map
var createLock sync.Mutex

// refCountedMutex 带引用计数的互斥锁，确保最后一个使用者才从 map 中删除
type refCountedMutex struct {
	mu       sync.Mutex
	refCount int
}

// LockOrder 尝试对给定订单号加锁
func LockOrder(tradeNo string) {
	createLock.Lock()
	var rcm *refCountedMutex
	if v, ok := orderLocks.Load(tradeNo); ok {
		rcm = v.(*refCountedMutex)
	} else {
		rcm = &refCountedMutex{}
		orderLocks.Store(tradeNo, rcm)
	}
	rcm.refCount++
	createLock.Unlock()
	rcm.mu.Lock()
}

// UnlockOrder 释放给定订单号的锁
func UnlockOrder(tradeNo string) {
	v, ok := orderLocks.Load(tradeNo)
	if !ok {
		return
	}
	rcm := v.(*refCountedMutex)
	rcm.mu.Unlock()

	createLock.Lock()
	rcm.refCount--
	if rcm.refCount == 0 {
		orderLocks.Delete(tradeNo)
	}
	createLock.Unlock()
}

func EpayNotify(c *gin.Context) {
	if !isEpayWebhookEnabled() {
		logger.LogWarn(c.Request.Context(), common.LogText("Epay webhook rejected reason=webhook_disabled path=%q client_ip=%s", c.Request.RequestURI, c.ClientIP()))
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}

	var params map[string]string

	if c.Request.Method == "POST" {
		// POST 请求：从 POST body 解析参数
		if err := c.Request.ParseForm(); err != nil {
			logger.LogError(c.Request.Context(), common.LogText("Epay webhook failed to parse POST form path=%q client_ip=%s error=%q", c.Request.RequestURI, c.ClientIP(), err.Error()))
			_, _ = c.Writer.Write([]byte("fail"))
			return
		}
		params = lo.Reduce(lo.Keys(c.Request.PostForm), func(r map[string]string, t string, i int) map[string]string {
			r[t] = c.Request.PostForm.Get(t)
			return r
		}, map[string]string{})
	} else {
		// GET 请求：从 URL Query 解析参数
		params = lo.Reduce(lo.Keys(c.Request.URL.Query()), func(r map[string]string, t string, i int) map[string]string {
			r[t] = c.Request.URL.Query().Get(t)
			return r
		}, map[string]string{})
	}
	logger.LogInfo(c.Request.Context(), common.LogText("Epay webhook received request path=%q client_ip=%s method=%s params=%q", c.Request.RequestURI, c.ClientIP(), c.Request.Method, common.GetJsonString(params)))

	if len(params) == 0 {
		logger.LogWarn(c.Request.Context(), common.LogText("Epay webhook params are empty path=%q client_ip=%s", c.Request.RequestURI, c.ClientIP()))
		_, _ = c.Writer.Write([]byte("fail"))
		return
	}
	client := GetEpayClient()
	if client == nil {
		logger.LogError(c.Request.Context(), common.LogText("Epay client is not initialized path=%q client_ip=%s", c.Request.RequestURI, c.ClientIP()))
		_, err := c.Writer.Write([]byte("fail"))
		if err != nil {
			logger.LogError(c.Request.Context(), common.LogText("Epay webhook failed to write response path=%q client_ip=%s error=%q", c.Request.RequestURI, c.ClientIP(), err.Error()))
		}
		return
	}
	verifyInfo, err := client.Verify(params)
	if err != nil || !verifyInfo.VerifyStatus {
		if _, writeErr := c.Writer.Write([]byte("fail")); writeErr != nil {
			logger.LogError(c.Request.Context(), common.LogText("Epay webhook failed to write response path=%q client_ip=%s error=%q", c.Request.RequestURI, c.ClientIP(), writeErr.Error()))
		}
		if err != nil {
			logger.LogWarn(c.Request.Context(), common.LogText("Epay webhook signature verification failed path=%q client_ip=%s verify_error=%q", c.Request.RequestURI, c.ClientIP(), err.Error()))
		} else {
			logger.LogWarn(c.Request.Context(), common.LogText("Epay webhook signature verification failed path=%q client_ip=%s verify_status=false", c.Request.RequestURI, c.ClientIP()))
		}
		return
	}
	if !epayCallbackPartnerMatches(client, params) {
		if _, writeErr := c.Writer.Write([]byte("fail")); writeErr != nil {
			logger.LogError(c.Request.Context(), common.LogText("Epay webhook failed to write response path=%q client_ip=%s error=%q", c.Request.RequestURI, c.ClientIP(), writeErr.Error()))
		}
		logger.LogWarn(c.Request.Context(), common.LogText("Epay webhook partner id mismatch path=%q client_ip=%s callback_pid=%q", c.Request.RequestURI, c.ClientIP(), params["pid"]))
		return
	}
	logger.LogInfo(c.Request.Context(), common.LogText("Epay webhook signature verified trade_no=%s callback_type=%s trade_status=%s client_ip=%s verify_info=%q", verifyInfo.ServiceTradeNo, verifyInfo.Type, verifyInfo.TradeStatus, c.ClientIP(), common.GetJsonString(verifyInfo)))

	if verifyInfo.TradeStatus == epay.StatusTradeSuccess {
		// 进程内锁只是优化；重复/并发回调的正确性由 RechargeEpay 的
		// 数据库行锁 + 事务内状态校验保证（多实例部署下同样安全）。
		LockOrder(verifyInfo.ServiceTradeNo)
		defer UnlockOrder(verifyInfo.ServiceTradeNo)
		alreadyDone, err := model.RechargeEpay(verifyInfo.ServiceTradeNo, verifyInfo.Type, c.ClientIP())
		if err != nil {
			switch {
			case errors.Is(err, model.ErrTopUpNotFound):
				logger.LogWarn(c.Request.Context(), common.LogText("Epay callback order not found trade_no=%s callback_type=%s client_ip=%s verify_info=%q", verifyInfo.ServiceTradeNo, verifyInfo.Type, c.ClientIP(), common.GetJsonString(verifyInfo)))
			case errors.Is(err, model.ErrPaymentMethodMismatch):
				logger.LogWarn(c.Request.Context(), common.LogText("Epay order payment gateway mismatch trade_no=%s callback_type=%s client_ip=%s", verifyInfo.ServiceTradeNo, verifyInfo.Type, c.ClientIP()))
			case errors.Is(err, model.ErrTopUpStatusInvalid):
				logger.LogWarn(c.Request.Context(), common.LogText("Epay order status invalid trade_no=%s callback_type=%s client_ip=%s", verifyInfo.ServiceTradeNo, verifyInfo.Type, c.ClientIP()))
			default:
				logger.LogError(c.Request.Context(), common.LogText("Epay top-up processing failed trade_no=%s client_ip=%s error=%q", verifyInfo.ServiceTradeNo, c.ClientIP(), err.Error()))
			}
			if _, writeErr := c.Writer.Write([]byte("fail")); writeErr != nil {
				logger.LogError(c.Request.Context(), common.LogText("Epay webhook failed to write response trade_no=%s client_ip=%s error=%q", verifyInfo.ServiceTradeNo, c.ClientIP(), writeErr.Error()))
			}
			return
		}
		if alreadyDone {
			logger.LogInfo(c.Request.Context(), common.LogText("Epay duplicate callback ignored trade_no=%s callback_type=%s client_ip=%s", verifyInfo.ServiceTradeNo, verifyInfo.Type, c.ClientIP()))
		} else {
			logger.LogInfo(c.Request.Context(), common.LogText("Epay top-up succeeded trade_no=%s callback_type=%s client_ip=%s", verifyInfo.ServiceTradeNo, verifyInfo.Type, c.ClientIP()))
		}
	} else {
		logger.LogInfo(c.Request.Context(), common.LogText("Epay webhook ignored event trade_no=%s callback_type=%s trade_status=%s client_ip=%s verify_info=%q", verifyInfo.ServiceTradeNo, verifyInfo.Type, verifyInfo.TradeStatus, c.ClientIP(), common.GetJsonString(verifyInfo)))
	}
	if _, writeErr := c.Writer.Write([]byte("success")); writeErr != nil {
		logger.LogError(c.Request.Context(), common.LogText("Epay webhook failed to write response trade_no=%s client_ip=%s error=%q", verifyInfo.ServiceTradeNo, c.ClientIP(), writeErr.Error()))
	}
}

func RequestAmount(c *gin.Context) {
	var req AmountRequest
	err := c.ShouldBindJSON(&req)
	if err != nil {
		paymentError(c, common.NewMessage("Invalid parameters"))
		return
	}

	if req.Amount < getMinTopup() {
		paymentError(c, common.NewMessage("Top-up amount cannot be less than {{min}}", map[string]any{"min": getMinTopup()}))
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
	if payMoney <= 0.01 {
		paymentError(c, common.NewMessage("Payment amount is too low"))
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "success", "data": strconv.FormatFloat(payMoney, 'f', 2, 64)})
}

func GetUserTopUps(c *gin.Context) {
	userId := c.GetInt("id")
	pageInfo := common.GetPageQuery(c)
	keyword := c.Query("keyword")
	refundStatus := strings.TrimSpace(c.Query("refund_status"))
	if refundStatus != "" && refundStatus != "any" {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}

	var (
		topups []*model.TopUp
		total  int64
		err    error
	)
	if keyword != "" {
		topups, total, err = model.SearchUserTopUps(userId, keyword, pageInfo, refundStatus)
	} else {
		topups, total, err = model.GetUserTopUps(userId, pageInfo, refundStatus)
	}
	if err != nil {
		common.ApiError(c, err)
		return
	}

	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(topups)
	common.ApiSuccess(c, pageInfo)
}

// GetAllTopUps 管理员获取全平台充值记录
func GetAllTopUps(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	keyword := c.Query("keyword")

	var (
		topups []*model.TopUp
		total  int64
		err    error
	)
	if keyword != "" {
		topups, total, err = model.SearchAllTopUps(keyword, pageInfo)
	} else {
		topups, total, err = model.GetAllTopUps(pageInfo)
	}
	if err != nil {
		common.ApiError(c, err)
		return
	}

	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(topups)
	common.ApiSuccess(c, pageInfo)
}

type AdminCompleteTopupRequest struct {
	TradeNo string `json:"trade_no"`
	Force   bool   `json:"force"`
}

// AdminCompleteTopUp 管理员补单接口
func AdminCompleteTopUp(c *gin.Context) {
	var req AdminCompleteTopupRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.TradeNo == "" {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}

	// 订单级互斥，防止并发补单
	LockOrder(req.TradeNo)
	defer UnlockOrder(req.TradeNo)

	topUp := model.GetTopUpByTradeNo(req.TradeNo)
	if topUp != nil && topUp.PaymentProvider == model.PaymentProviderBankTransfer {
		common.ApiError(c, common.NewMessage("Bank transfer orders must be reviewed in bank transfer management"))
		return
	}
	needsAlipayVerify := needsAlipayManualCompleteVerification(topUp)
	needsWechatVerify := needsWechatManualCompleteVerification(topUp)
	forceBypass := req.Force && needsAlipayVerify

	wechatTransactionID := ""
	if needsWechatVerify {
		// 微信直连补单始终先向微信查单确认已支付、商户号/AppID/金额/币种一致，force 也不允许绕过。
		transactionID, err := verifyWechatOrderPaidForManualComplete(c.Request.Context(), topUp)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		wechatTransactionID = transactionID
	} else if needsAlipayVerify && !req.Force {
		// 支付宝直连的 pending/expired 订单默认必须先向支付宝查单确认已支付且金额一致；
		// 只有在管理员显式传 force=true 强制补单时才跳过该校验。
		if err := verifyAlipayOrderPaidForManualComplete(c.Request.Context(), topUp); err != nil {
			common.ApiError(c, err)
			return
		}
	}

	var completeErr error
	if needsWechatVerify {
		completeErr = model.ManualCompleteWechatTopUp(req.TradeNo, wechatTransactionID, c.ClientIP())
	} else {
		completeErr = model.ManualCompleteTopUp(req.TradeNo, c.ClientIP())
	}
	if completeErr != nil {
		common.ApiError(c, completeErr)
		return
	}
	if forceBypass {
		logger.LogWarn(c.Request.Context(), common.LogText("Alipay manual completion bypassed payment verification trade_no=%s operator_id=%d target_user_id=%d client_ip=%s", req.TradeNo, c.GetInt("id"), topUp.UserId, c.ClientIP()))
		recordManageAudit(c, "user.topup_force_complete", map[string]any{
			"trade_no":       req.TradeNo,
			"target_user_id": topUp.UserId,
		})
	}
	common.ApiSuccess(c, nil)
}

// ResumeTopUp 恢复本人未过期的支付宝/微信待支付订单并返回已保存的支付链接；
// 已超过本地有效期的 pending 订单先向渠道查单结算或收敛为终态。
func ResumeTopUp(c *gin.Context) {
	ctx := c.Request.Context()
	tradeNo, ok := readTopUpActionTradeNo(c)
	if !ok {
		return
	}
	userId := c.GetInt("id")
	topUp := model.GetTopUpByTradeNo(tradeNo)
	if topUp == nil || topUp.UserId != userId {
		paymentError(c, common.NewMessage("Top-up order does not exist"))
		return
	}
	if topUp.PaymentProvider != model.PaymentProviderAlipay && topUp.PaymentProvider != model.PaymentProviderWechat {
		paymentError(c, common.NewMessage("Only Alipay or WeChat Pay orders can be resumed"))
		return
	}
	switch topUp.Status {
	case common.TopUpStatusPending:
	case common.TopUpStatusSuccess, common.TopUpStatusClosed, common.TopUpStatusExpired, common.TopUpStatusFailed:
		common.ApiSuccess(c, gin.H{
			"trade_no":       topUp.TradeNo,
			"status":         topUp.Status,
			"payment_method": topUp.PaymentMethod,
		})
		return
	default:
		paymentError(c, common.NewMessage("Top-up order does not exist"))
		return
	}

	validDuration := alipayPayValidDuration
	expired := isAlipayOrderExpired(topUp)
	if topUp.PaymentProvider == model.PaymentProviderWechat {
		validDuration = wechatPayValidDuration
		expired = isWechatOrderExpired(topUp)
	}
	if !expired {
		payURL := strings.TrimSpace(topUp.PayURL)
		if payURL == "" {
			paymentError(c, common.NewMessage("Payment link is unavailable for this order. Please close it and create a new order."))
			return
		}
		data := gin.H{
			"trade_no":       topUp.TradeNo,
			"status":         common.TopUpStatusPending,
			"payment_method": topUp.PaymentMethod,
			"expires_at":     time.Unix(topUp.CreateTime, 0).Add(validDuration).Unix(),
		}
		if topUp.PaymentProvider == model.PaymentProviderAlipay {
			data["pay_url"] = payURL
		} else {
			data["code_url"] = payURL
		}
		common.ApiSuccess(c, data)
		return
	}

	var status string
	var final bool
	if topUp.PaymentProvider == model.PaymentProviderAlipay {
		client := alipayClientProvider()
		if client == nil {
			paymentError(c, common.NewMessage("Failed to query payment status. Please try again."))
			return
		}
		status, final = settleAlipayOrderByQuery(ctx, client, topUp, c.ClientIP())
	} else {
		client := wechatClientProvider()
		if client == nil {
			paymentError(c, common.NewMessage("Failed to query payment status. Please try again."))
			return
		}
		status, final = settleWechatOrderByQuery(ctx, client, topUp, c.ClientIP())
	}
	fresh := model.GetTopUpByTradeNo(tradeNo)
	if fresh != nil && model.IsTerminalTopUpStatus(fresh.Status) {
		common.ApiSuccess(c, gin.H{
			"trade_no":       fresh.TradeNo,
			"status":         fresh.Status,
			"payment_method": fresh.PaymentMethod,
		})
		return
	}
	if !final || !model.IsTerminalTopUpStatus(status) {
		paymentError(c, common.NewMessage("Failed to query payment status. Please try again."))
		return
	}
	paymentError(c, common.NewMessage("Failed to query payment status. Please try again."))
}

// CloseTopUp 关闭本人待支付的支付宝/微信订单：先向渠道关单，成功后条件更新本地状态为 closed。
func CloseTopUp(c *gin.Context) {
	ctx := c.Request.Context()
	tradeNo, ok := readTopUpActionTradeNo(c)
	if !ok {
		return
	}
	userId := c.GetInt("id")
	topUp := model.GetTopUpByTradeNo(tradeNo)
	if topUp == nil || topUp.UserId != userId {
		paymentError(c, common.NewMessage("Top-up order does not exist"))
		return
	}
	if topUp.PaymentProvider != model.PaymentProviderAlipay && topUp.PaymentProvider != model.PaymentProviderWechat {
		paymentError(c, common.NewMessage("Only Alipay or WeChat Pay orders can be closed"))
		return
	}

	LockOrder(tradeNo)
	defer UnlockOrder(tradeNo)

	topUp = model.GetTopUpByTradeNo(tradeNo)
	if topUp == nil || topUp.UserId != userId {
		paymentError(c, common.NewMessage("Top-up order does not exist"))
		return
	}
	respondStatus := func(status string, paymentMethod string) {
		common.ApiSuccess(c, gin.H{
			"trade_no":       topUp.TradeNo,
			"status":         status,
			"payment_method": paymentMethod,
		})
	}
	switch topUp.Status {
	case common.TopUpStatusSuccess:
		paymentError(c, common.NewMessage("Order has been paid and cannot be closed"))
		return
	case common.TopUpStatusClosed, common.TopUpStatusExpired, common.TopUpStatusFailed:
		respondStatus(topUp.Status, topUp.PaymentMethod)
		return
	case common.TopUpStatusPending:
	default:
		paymentError(c, common.NewMessage("Top-up order does not exist"))
		return
	}

	if topUp.PaymentProvider == model.PaymentProviderAlipay {
		client := alipayClientProvider()
		if client == nil {
			paymentError(c, common.NewMessage("Failed to close order. Please try again."))
			return
		}
		closed, paid, err := closeAlipayPendingTopUp(ctx, client, topUp, c.ClientIP())
		if err != nil {
			if errors.Is(err, errTopUpCloseRetry) {
				paymentError(c, common.NewMessage("Failed to close order. Please try again."))
				return
			}
			paymentError(c, err)
			return
		}
		if paid {
			paymentError(c, common.NewMessage("Order has been paid and cannot be closed"))
			return
		}
		if !closed {
			paymentError(c, common.NewMessage("Failed to close order. Please try again."))
			return
		}
	} else {
		client := wechatClientProvider()
		if client == nil {
			paymentError(c, common.NewMessage("Failed to close order. Please try again."))
			return
		}
		closed, paid, err := closeWechatPendingTopUp(ctx, client, topUp, c.ClientIP())
		if err != nil {
			if errors.Is(err, errTopUpCloseRetry) {
				paymentError(c, common.NewMessage("Failed to close order. Please try again."))
				return
			}
			paymentError(c, err)
			return
		}
		if paid {
			paymentError(c, common.NewMessage("Order has been paid and cannot be closed"))
			return
		}
		if !closed {
			paymentError(c, common.NewMessage("Failed to close order. Please try again."))
			return
		}
	}

	if err := model.UpdatePendingTopUpStatus(tradeNo, topUp.PaymentProvider, common.TopUpStatusClosed); err != nil {
		fresh := model.GetTopUpByTradeNo(tradeNo)
		if fresh != nil {
			switch fresh.Status {
			case common.TopUpStatusSuccess:
				paymentError(c, common.NewMessage("Order has been paid and cannot be closed"))
				return
			case common.TopUpStatusClosed, common.TopUpStatusExpired, common.TopUpStatusFailed:
				respondStatus(fresh.Status, fresh.PaymentMethod)
				return
			}
		}
		logger.LogWarn(ctx, common.LogText("failed to mark top-up order closed trade_no=%s provider=%s error=%q", tradeNo, topUp.PaymentProvider, err.Error()))
		paymentError(c, common.NewMessage("Failed to close order. Please try again."))
		return
	}
	if topUp.PaymentProvider == model.PaymentProviderAlipay {
		alipayStatusQueryTimes.Delete(tradeNo)
		logger.LogInfo(ctx, common.LogText("Alipay top-up order closed by user trade_no=%s user_id=%d", tradeNo, topUp.UserId))
	} else {
		wechatStatusQueryTimes.Delete(tradeNo)
		logger.LogInfo(ctx, common.LogText("WeChat top-up order closed by user trade_no=%s user_id=%d", tradeNo, topUp.UserId))
	}
	respondStatus(common.TopUpStatusClosed, topUp.PaymentMethod)
}
