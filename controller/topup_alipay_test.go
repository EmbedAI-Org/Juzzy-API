package controller

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-pay/gopay"
	alipayv3 "github.com/go-pay/gopay/alipay/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const testAlipayAppID = "2021000000000001"

func restoreAlipaySettings(t *testing.T) {
	t.Helper()
	orig := struct {
		enabled                bool
		sandbox                bool
		appID                  string
		privateKey             string
		appCert                string
		rootCert               string
		publicCert             string
		notifyURL              string
		minTopUp               int
		lateGraceHours         int
		refundThresholdPercent int
		provider               func() *alipayv3.ClientV3
	}{
		setting.AlipayEnabled,
		setting.AlipaySandbox,
		setting.AlipayAppID,
		setting.AlipayPrivateKey,
		setting.AlipayAppCert,
		setting.AlipayRootCert,
		setting.AlipayPublicCert,
		setting.AlipayNotifyURL,
		setting.AlipayMinTopUp,
		setting.AlipayLatePaymentGraceHours,
		setting.AlipayRefundBalanceThresholdPercent,
		alipayClientProvider,
	}
	t.Cleanup(func() {
		setting.AlipayEnabled = orig.enabled
		setting.AlipaySandbox = orig.sandbox
		setting.AlipayAppID = orig.appID
		setting.AlipayPrivateKey = orig.privateKey
		setting.AlipayAppCert = orig.appCert
		setting.AlipayRootCert = orig.rootCert
		setting.AlipayPublicCert = orig.publicCert
		setting.AlipayNotifyURL = orig.notifyURL
		setting.AlipayMinTopUp = orig.minTopUp
		setting.AlipayLatePaymentGraceHours = orig.lateGraceHours
		setting.AlipayRefundBalanceThresholdPercent = orig.refundThresholdPercent
		alipayClientProvider = orig.provider
		alipayStatusQueryTimes = sync.Map{}
		alipayExpiredRecheckDone = sync.Map{}
		alipayExpiredRecheckCleanupNano.Store(0)
		alipayReconcileExpiredCursor.Store(0)
		alipayReconcilePendingCursor.Store(0)
	})
}

func setupAlipayTestDB(t *testing.T) {
	t.Helper()
	oldDB := model.DB
	oldLogDB := model.LOG_DB
	oldRedis := common.RedisEnabled
	oldBatch := common.BatchUpdateEnabled
	t.Cleanup(func() {
		model.DB = oldDB
		model.LOG_DB = oldLogDB
		common.RedisEnabled = oldRedis
		common.BatchUpdateEnabled = oldBatch
	})

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.TopUp{}, &model.Log{}, &model.AuditLog{}, &model.SubscriptionPlan{}, &model.SubscriptionOrder{}, &model.UserSubscription{}, &model.UserSession{}))

	model.DB = db
	model.LOG_DB = db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	model.InitColumnNames()
	common.RedisEnabled = false
	common.BatchUpdateEnabled = false
}

func setupAlipayEnabledForTest(t *testing.T) {
	t.Helper()
	confirmPaymentComplianceForTest(t)
	setting.AlipayEnabled = true
	setting.AlipaySandbox = true
	setting.AlipayAppID = testAlipayAppID
	setting.AlipayPrivateKey = "test-private-key"
	setting.AlipayAppCert = "test-app-cert"
	setting.AlipayRootCert = "test-root-cert"
	setting.AlipayPublicCert = "test-public-cert"
	setting.AlipayNotifyURL = ""
	setting.AlipayMinTopUp = 1
	setting.AlipayLatePaymentGraceHours = 24
	setting.AlipayRefundBalanceThresholdPercent = 98
}

func generateAlipayTestCert(t *testing.T) (certPEM string, priv *rsa.PrivateKey) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "alipay-test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	require.NoError(t, err)
	block := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	require.NotNil(t, block)
	return string(block), key
}

func encodeAlipayTestPrivateKey(t *testing.T, priv *rsa.PrivateKey) string {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	require.NoError(t, err)
	return base64.StdEncoding.EncodeToString(der)
}

func buildAlipayTestClient(t *testing.T, proxyURL string) *alipayv3.ClientV3 {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	client, err := alipayv3.NewClientV3("2021000000000001", encodeAlipayTestPrivateKey(t, key), false)
	require.NoError(t, err)
	client.SetProxyHost(proxyURL)
	return client
}

func signAlipayTestParams(t *testing.T, priv *rsa.PrivateKey, params map[string]string) url.Values {
	t.Helper()
	bm := gopay.BodyMap{}
	for k, v := range params {
		bm.Set(k, v)
	}
	signData := bm.EncodeAliPaySignParams()
	sum := sha256.Sum256([]byte(signData))
	sig, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, sum[:])
	require.NoError(t, err)
	bm.Set("sign_type", "RSA2")
	bm.Set("sign", base64.StdEncoding.EncodeToString(sig))

	values := url.Values{}
	for k, v := range bm {
		values.Set(k, fmt.Sprintf("%v", v))
	}
	return values
}

func insertAlipayControllerTestUser(t *testing.T, id int, quota int) {
	t.Helper()
	user := &model.User{
		Id:       id,
		Username: fmt.Sprintf("alipay-user-%d", id),
		Status:   common.UserStatusEnabled,
		Quota:    quota,
		Group:    "default",
		AffCode:  fmt.Sprintf("aff%d", id),
	}
	require.NoError(t, model.DB.Create(user).Error)
}

func insertAlipayControllerTestTopUp(t *testing.T, tradeNo string, userID int, amount int64, money float64) {
	t.Helper()
	topUp := &model.TopUp{
		UserId:          userID,
		Amount:          amount,
		Money:           money,
		TradeNo:         tradeNo,
		PaymentMethod:   model.PaymentMethodAlipay,
		PaymentProvider: model.PaymentProviderAlipay,
		CreateTime:      time.Now().Unix(),
		Status:          common.TopUpStatusPending,
	}
	require.NoError(t, model.DB.Create(topUp).Error)
}

func TestGetAlipayClientCachesByConfig(t *testing.T) {
	restoreAlipaySettings(t)
	certPEM, priv := generateAlipayTestCert(t)
	setting.AlipayAppID = testAlipayAppID
	setting.AlipayPrivateKey = encodeAlipayTestPrivateKey(t, priv)
	setting.AlipayAppCert = certPEM
	setting.AlipayRootCert = certPEM
	setting.AlipayPublicCert = certPEM
	setting.AlipaySandbox = true

	first := GetAlipayClient()
	require.NotNil(t, first)
	assert.Same(t, first, GetAlipayClient())

	setting.AlipaySandbox = false
	second := GetAlipayClient()
	require.NotNil(t, second)
	assert.NotSame(t, first, second)
	assert.Same(t, second, GetAlipayClient())

	setting.AlipayAppID = "2021000000000002"
	third := GetAlipayClient()
	require.NotNil(t, third)
	assert.NotSame(t, second, third)
	assert.Equal(t, "2021000000000002", third.AppId)

	setting.AlipayAppCert = ""
	assert.Nil(t, GetAlipayClient())
}

func TestAlipayWebhookEnabledRequiresTopUpAndWebhookConfig(t *testing.T) {
	restoreAlipaySettings(t)
	confirmPaymentComplianceForTest(t)
	setting.AlipayEnabled = true
	setting.AlipayAppID = "app"
	setting.AlipayPrivateKey = "key"
	setting.AlipayAppCert = "app-cert"
	setting.AlipayRootCert = "root-cert"
	setting.AlipayPublicCert = "public-cert"

	require.True(t, isAlipayWebhookEnabled())

	setting.AlipayEnabled = false
	require.False(t, isAlipayWebhookEnabled())

	setting.AlipayEnabled = true
	setting.AlipayPublicCert = ""
	require.False(t, isAlipayWebhookEnabled())
}

func TestAlipayPayAndQueryFlow(t *testing.T) {
	restoreAlipaySettings(t)
	gin.SetMode(gin.TestMode)
	setupAlipayTestDB(t)
	setupAlipayEnabledForTest(t)

	oldQuotaPerUnit := common.QuotaPerUnit
	oldPrice := operation_setting.Price
	oldDisplayType := operation_setting.GetGeneralSetting().QuotaDisplayType
	common.QuotaPerUnit = 500000
	operation_setting.Price = 7.3
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeUSD
	t.Cleanup(func() {
		common.QuotaPerUnit = oldQuotaPerUnit
		operation_setting.Price = oldPrice
		operation_setting.GetGeneralSetting().QuotaDisplayType = oldDisplayType
	})

	const notifyURL = "https://pay.example.com/api/alipay/notify"
	setting.AlipayNotifyURL = notifyURL

	var queryResponse string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/trade/query") {
			_, _ = w.Write([]byte(queryResponse))
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	alipayClientProvider = func() *alipayv3.ClientV3 {
		return buildAlipayTestClient(t, server.URL)
	}

	insertAlipayControllerTestUser(t, 301, 0)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Set("id", 301)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/user/alipay/pay", strings.NewReader(`{"amount":1}`))
	ctx.Request.Header.Set("Content-Type", "application/json")
	RequestAlipayPay(ctx)

	require.Equal(t, http.StatusOK, recorder.Code)
	var payBody struct {
		Message string `json:"message"`
		Data    struct {
			TradeNo  string `json:"trade_no"`
			PayUrl   string `json:"pay_url"`
			PayMoney string `json:"pay_money"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &payBody))
	require.Equal(t, "success", payBody.Message)
	require.NotEmpty(t, payBody.Data.TradeNo)
	assert.Equal(t, "7.30", payBody.Data.PayMoney)

	parsedPayURL, err := url.Parse(payBody.Data.PayUrl)
	require.NoError(t, err)
	assert.Equal(t, "/gateway.do", parsedPayURL.Path)
	payQuery := parsedPayURL.Query()
	assert.Equal(t, "alipay.trade.page.pay", payQuery.Get("method"))
	assert.Equal(t, testAlipayAppID, payQuery.Get("app_id"))
	assert.Equal(t, "RSA2", payQuery.Get("sign_type"))
	assert.NotEmpty(t, payQuery.Get("sign"))
	assert.Equal(t, notifyURL, payQuery.Get("notify_url"))
	var bizContent struct {
		OutTradeNo  string `json:"out_trade_no"`
		TotalAmount string `json:"total_amount"`
		Subject     string `json:"subject"`
		ProductCode string `json:"product_code"`
		TimeExpire  string `json:"time_expire"`
		QrPayMode   string `json:"qr_pay_mode"`
		QRCodeWidth int    `json:"qrcode_width"`
	}
	require.NoError(t, json.Unmarshal([]byte(payQuery.Get("biz_content")), &bizContent))
	assert.Equal(t, payBody.Data.TradeNo, bizContent.OutTradeNo)
	assert.Equal(t, "7.30", bizContent.TotalAmount)
	assert.Equal(t, "TUC1", bizContent.Subject)
	assert.Equal(t, "FAST_INSTANT_TRADE_PAY", bizContent.ProductCode)
	assert.Equal(t, "4", bizContent.QrPayMode)
	assert.Equal(t, 280, bizContent.QRCodeWidth)
	expireAt, err := time.ParseInLocation("2006-01-02 15:04:05", bizContent.TimeExpire, alipayTimeZone)
	require.NoError(t, err)
	assert.WithinDuration(t, time.Now().Add(alipayPayValidDuration), expireAt, 5*time.Second)

	topUp := model.GetTopUpByTradeNo(payBody.Data.TradeNo)
	require.NotNil(t, topUp)
	assert.Equal(t, common.TopUpStatusPending, topUp.Status)
	assert.Equal(t, model.PaymentProviderAlipay, topUp.PaymentProvider)
	assert.Equal(t, model.PaymentMethodAlipay, topUp.PaymentMethod)
	assert.Equal(t, int64(1), topUp.Amount)
	assert.InDelta(t, 7.30, topUp.Money, 0.0001)

	queryResponse = fmt.Sprintf(`{"trade_no":"2026122422001400000000000001","out_trade_no":%q,"trade_status":"TRADE_SUCCESS","total_amount":"7.30"}`, payBody.Data.TradeNo)
	recorder = httptest.NewRecorder()
	ctx, _ = gin.CreateTestContext(recorder)
	ctx.Set("id", 301)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/user/alipay/status?trade_no="+url.QueryEscape(payBody.Data.TradeNo), nil)
	GetAlipayStatus(ctx)

	require.Equal(t, http.StatusOK, recorder.Code)
	var statusBody struct {
		Success bool `json:"success"`
		Data    struct {
			TradeNo string `json:"trade_no"`
			Status  string `json:"status"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &statusBody))
	require.True(t, statusBody.Success)
	assert.Equal(t, common.TopUpStatusSuccess, statusBody.Data.Status)
	assert.Equal(t, common.TopUpStatusSuccess, model.GetTopUpByTradeNo(payBody.Data.TradeNo).Status)

	var user model.User
	require.NoError(t, model.DB.First(&user, 301).Error)
	assert.Equal(t, 500000, user.Quota)
}

func TestAlipayPayExpiresOrderWhenPagePayFails(t *testing.T) {
	restoreAlipaySettings(t)
	gin.SetMode(gin.TestMode)
	setupAlipayTestDB(t)
	setupAlipayEnabledForTest(t)

	// 零值客户端没有私钥，本地生成签名 URL 会失败。
	alipayClientProvider = func() *alipayv3.ClientV3 {
		return &alipayv3.ClientV3{}
	}

	insertAlipayControllerTestUser(t, 302, 0)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Set("id", 302)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/user/alipay/pay", strings.NewReader(`{"amount":1}`))
	ctx.Request.Header.Set("Content-Type", "application/json")
	require.NotPanics(t, func() { RequestAlipayPay(ctx) })

	var body struct {
		Message string `json:"message"`
		Data    string `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
	assert.Equal(t, "error", body.Message)

	var topUp model.TopUp
	require.NoError(t, model.DB.Where("user_id = ? AND payment_provider = ?", 302, model.PaymentProviderAlipay).First(&topUp).Error)
	assert.Equal(t, common.TopUpStatusExpired, topUp.Status)
}

func TestAlipayNotifyVerificationAndSettlement(t *testing.T) {
	restoreAlipaySettings(t)
	gin.SetMode(gin.TestMode)
	setupAlipayTestDB(t)
	setupAlipayEnabledForTest(t)
	certPEM, priv := generateAlipayTestCert(t)
	setting.AlipayPublicCert = certPEM

	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	insertAlipayControllerTestUser(t, 303, 0)
	insertAlipayControllerTestTopUp(t, "alipay-notify-ok", 303, 2, 7.30)
	insertAlipayControllerTestTopUp(t, "alipay-notify-pending", 303, 2, 7.30)

	router := gin.New()
	router.POST("/api/alipay/notify", AlipayNotify)

	postNotify := func(values url.Values) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/alipay/notify", strings.NewReader(values.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	baseParams := func(tradeNo, totalAmount, tradeStatus string) map[string]string {
		return map[string]string{
			"app_id":       testAlipayAppID,
			"out_trade_no": tradeNo,
			"total_amount": totalAmount,
			"trade_status": tradeStatus,
			"notify_type":  "trade_status_sync",
		}
	}

	// Invalid signature must not touch settlement.
	badSig := signAlipayTestParams(t, priv, baseParams("alipay-notify-ok", "7.30", "TRADE_SUCCESS"))
	badSig.Set("total_amount", "0.01")
	rec := postNotify(badSig)
	assert.Equal(t, "fail", rec.Body.String())
	assert.Equal(t, common.TopUpStatusPending, model.GetTopUpByTradeNo("alipay-notify-ok").Status)

	// Mismatched app_id with a valid signature must be rejected.
	mismatchApp := baseParams("alipay-notify-ok", "7.30", "TRADE_SUCCESS")
	mismatchApp["app_id"] = "2021999999999999"
	rec = postNotify(signAlipayTestParams(t, priv, mismatchApp))
	assert.Equal(t, "fail", rec.Body.String())
	assert.Equal(t, common.TopUpStatusPending, model.GetTopUpByTradeNo("alipay-notify-ok").Status)

	// Amount mismatch must be rejected and not credited.
	amountMismatch := baseParams("alipay-notify-pending", "7.31", "TRADE_SUCCESS")
	rec = postNotify(signAlipayTestParams(t, priv, amountMismatch))
	assert.Equal(t, "fail", rec.Body.String())
	assert.Equal(t, common.TopUpStatusPending, model.GetTopUpByTradeNo("alipay-notify-pending").Status)

	// Non-success status is acknowledged without settlement.
	notPaid := baseParams("alipay-notify-pending", "7.30", "WAIT_BUYER_PAY")
	rec = postNotify(signAlipayTestParams(t, priv, notPaid))
	assert.Equal(t, "success", rec.Body.String())
	assert.Equal(t, common.TopUpStatusPending, model.GetTopUpByTradeNo("alipay-notify-pending").Status)

	// Valid success notification settles once; duplicate notification is idempotent.
	successNotify := signAlipayTestParams(t, priv, baseParams("alipay-notify-ok", "7.30", "TRADE_SUCCESS"))
	rec = postNotify(successNotify)
	assert.Equal(t, "success", rec.Body.String())
	assert.Equal(t, common.TopUpStatusSuccess, model.GetTopUpByTradeNo("alipay-notify-ok").Status)

	var user model.User
	require.NoError(t, model.DB.First(&user, 303).Error)
	assert.Equal(t, 1000000, user.Quota)

	rec = postNotify(successNotify)
	assert.Equal(t, "success", rec.Body.String())
	require.NoError(t, model.DB.First(&user, 303).Error)
	assert.Equal(t, 1000000, user.Quota)
}

func TestAlipayNotifyDisabledRejects(t *testing.T) {
	restoreAlipaySettings(t)
	gin.SetMode(gin.TestMode)
	setting.AlipayEnabled = false

	req := httptest.NewRequest(http.MethodPost, "/api/alipay/notify", strings.NewReader("out_trade_no=1&trade_status=TRADE_SUCCESS"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	ctx.Request = req
	require.NotPanics(t, func() { AlipayNotify(ctx) })
	assert.Equal(t, "fail", rec.Body.String())
}

func TestGetAlipayMinTopupTokensMode(t *testing.T) {
	restoreAlipaySettings(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	oldDisplayType := operation_setting.GetGeneralSetting().QuotaDisplayType
	t.Cleanup(func() {
		common.QuotaPerUnit = oldQuotaPerUnit
		operation_setting.GetGeneralSetting().QuotaDisplayType = oldDisplayType
	})

	common.QuotaPerUnit = 500000
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeTokens
	setting.AlipayMinTopUp = 2
	assert.Equal(t, int64(1_000_000), getAlipayMinTopup())

	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeUSD
	assert.Equal(t, int64(2), getAlipayMinTopup())
}

func TestGetTopUpInfoOnlyListsEnabledPaymentMethods(t *testing.T) {
	restoreAlipaySettings(t)
	gin.SetMode(gin.TestMode)
	confirmPaymentComplianceForTest(t)
	setupAlipayEnabledForTest(t)

	origPayAddress := operation_setting.PayAddress
	origEpayID := operation_setting.EpayId
	origEpayKey := operation_setting.EpayKey
	origPayMethods := operation_setting.PayMethods
	paymentSetting := operation_setting.GetPaymentSetting()
	origSignType := paymentSetting.EpaySignType
	t.Cleanup(func() {
		operation_setting.PayAddress = origPayAddress
		operation_setting.EpayId = origEpayID
		operation_setting.EpayKey = origEpayKey
		operation_setting.PayMethods = origPayMethods
		paymentSetting.EpaySignType = origSignType
	})

	operation_setting.PayAddress = ""
	operation_setting.EpayId = ""
	operation_setting.EpayKey = ""
	paymentSetting.EpaySignType = operation_setting.EpaySignTypeMD5
	operation_setting.PayMethods = []map[string]string{
		{"name": "支付宝", "type": "alipay"},
		{"name": "微信", "type": "wxpay"},
	}
	setting.AlipayMinTopUp = 5

	type topUpInfoResponse struct {
		Success bool `json:"success"`
		Data    struct {
			EnableOnlineTopup bool                `json:"enable_online_topup"`
			EnableAlipayTopup bool                `json:"enable_alipay_topup"`
			AlipayMinTopup    int64               `json:"alipay_min_topup"`
			PayMethods        []map[string]string `json:"pay_methods"`
		} `json:"data"`
	}
	callGetTopUpInfo := func() topUpInfoResponse {
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Request = httptest.NewRequest(http.MethodGet, "/api/user/topup/info", nil)
		GetTopUpInfo(ctx)
		var body topUpInfoResponse
		require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
		require.True(t, body.Success)
		return body
	}

	body := callGetTopUpInfo()
	assert.False(t, body.Data.EnableOnlineTopup)
	assert.True(t, body.Data.EnableAlipayTopup)
	assert.Equal(t, int64(5), body.Data.AlipayMinTopup)
	require.Len(t, body.Data.PayMethods, 1)
	assert.Equal(t, model.PaymentMethodAlipay, body.Data.PayMethods[0]["type"])
	assert.Equal(t, "5", body.Data.PayMethods[0]["min_topup"])

	// When Epay is configured too, its methods are returned alongside Alipay direct.
	operation_setting.PayAddress = "https://pay.example.com"
	operation_setting.EpayId = "epay_id"
	operation_setting.EpayKey = "epay_key"
	body = callGetTopUpInfo()
	assert.True(t, body.Data.EnableOnlineTopup)
	types := make([]string, 0, len(body.Data.PayMethods))
	for _, method := range body.Data.PayMethods {
		types = append(types, method["type"])
	}
	assert.Equal(t, []string{"alipay", "wxpay", model.PaymentMethodAlipay}, types)
}

func TestAlipayNotifyTradeClosedExpiresPendingOrder(t *testing.T) {
	restoreAlipaySettings(t)
	gin.SetMode(gin.TestMode)
	setupAlipayTestDB(t)
	setupAlipayEnabledForTest(t)
	certPEM, priv := generateAlipayTestCert(t)
	setting.AlipayPublicCert = certPEM

	insertAlipayControllerTestUser(t, 304, 0)
	insertAlipayControllerTestTopUp(t, "alipay-notify-closed", 304, 2, 7.30)

	router := gin.New()
	router.POST("/api/alipay/notify", AlipayNotify)
	values := signAlipayTestParams(t, priv, map[string]string{
		"app_id":       testAlipayAppID,
		"out_trade_no": "alipay-notify-closed",
		"total_amount": "7.30",
		"trade_status": "TRADE_CLOSED",
		"notify_type":  "trade_status_sync",
	})
	req := httptest.NewRequest(http.MethodPost, "/api/alipay/notify", strings.NewReader(values.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	assert.Equal(t, "success", rec.Body.String())
	assert.Equal(t, common.TopUpStatusExpired, model.GetTopUpByTradeNo("alipay-notify-closed").Status)
	var user model.User
	require.NoError(t, model.DB.First(&user, 304).Error)
	assert.Equal(t, 0, user.Quota)
}

func TestAlipayReconcileSettlesPaidOrderWithoutNotify(t *testing.T) {
	restoreAlipaySettings(t)
	setupAlipayTestDB(t)
	setupAlipayEnabledForTest(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	const tradeNo = "alipay-reconcile-paid"
	queryCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/trade/query") {
			queryCalls++
			_, _ = fmt.Fprintf(w, `{"trade_no":"2026122422001400000000000002","out_trade_no":%q,"trade_status":"TRADE_SUCCESS","total_amount":"7.30"}`, tradeNo)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	alipayClientProvider = func() *alipayv3.ClientV3 {
		return buildAlipayTestClient(t, server.URL)
	}

	insertAlipayControllerTestUser(t, 310, 0)
	insertAlipayControllerTestTopUp(t, tradeNo, 310, 2, 7.30)
	require.NoError(t, model.DB.Model(&model.TopUp{}).Where("trade_no = ?", tradeNo).
		Update("create_time", time.Now().Add(-2*time.Minute).Unix()).Error)

	runAlipayReconcileOnce()

	assert.Equal(t, 1, queryCalls)
	topUp := model.GetTopUpByTradeNo(tradeNo)
	require.NotNil(t, topUp)
	assert.Equal(t, common.TopUpStatusSuccess, topUp.Status)
	var user model.User
	require.NoError(t, model.DB.First(&user, 310).Error)
	assert.Equal(t, 1000000, user.Quota)

	// A second pass must not credit again.
	runAlipayReconcileOnce()
	require.NoError(t, model.DB.First(&user, 310).Error)
	assert.Equal(t, 1000000, user.Quota)
	assert.Equal(t, 1, queryCalls)
}

func TestAlipayReconcileExpiresOldUnpaidOrders(t *testing.T) {
	restoreAlipaySettings(t)
	setupAlipayTestDB(t)
	setupAlipayEnabledForTest(t)

	const oldTradeNo = "alipay-reconcile-old"
	const recentTradeNo = "alipay-reconcile-recent"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/trade/query") {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"code":"ACQ.TRADE_NOT_EXIST","message":"Trade not exist"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	alipayClientProvider = func() *alipayv3.ClientV3 {
		return buildAlipayTestClient(t, server.URL)
	}

	insertAlipayControllerTestUser(t, 311, 0)
	insertAlipayControllerTestTopUp(t, oldTradeNo, 311, 1, 7.30)
	insertAlipayControllerTestTopUp(t, recentTradeNo, 311, 1, 7.30)
	require.NoError(t, model.DB.Model(&model.TopUp{}).Where("trade_no = ?", oldTradeNo).
		Update("create_time", time.Now().Add(-20*time.Minute).Unix()).Error)
	require.NoError(t, model.DB.Model(&model.TopUp{}).Where("trade_no = ?", recentTradeNo).
		Update("create_time", time.Now().Add(-2*time.Minute).Unix()).Error)

	runAlipayReconcileOnce()

	assert.Equal(t, common.TopUpStatusExpired, model.GetTopUpByTradeNo(oldTradeNo).Status)
	assert.Equal(t, common.TopUpStatusPending, model.GetTopUpByTradeNo(recentTradeNo).Status)
	var user model.User
	require.NoError(t, model.DB.First(&user, 311).Error)
	assert.Equal(t, 0, user.Quota)
}

func TestAlipayReconcileClosesExpiredWaitingOrder(t *testing.T) {
	restoreAlipaySettings(t)
	setupAlipayTestDB(t)
	setupAlipayEnabledForTest(t)

	const tradeNo = "alipay-reconcile-wait"
	closeCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/trade/query"):
			_, _ = fmt.Fprintf(w, `{"trade_no":"2026122422001400000000000003","out_trade_no":%q,"trade_status":"WAIT_BUYER_PAY","total_amount":"7.30"}`, tradeNo)
		case strings.HasSuffix(r.URL.Path, "/trade/close"):
			closeCalls++
			_, _ = fmt.Fprintf(w, `{"out_trade_no":%q}`, tradeNo)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	alipayClientProvider = func() *alipayv3.ClientV3 {
		return buildAlipayTestClient(t, server.URL)
	}

	insertAlipayControllerTestUser(t, 312, 0)
	insertAlipayControllerTestTopUp(t, tradeNo, 312, 1, 7.30)
	require.NoError(t, model.DB.Model(&model.TopUp{}).Where("trade_no = ?", tradeNo).
		Update("create_time", time.Now().Add(-20*time.Minute).Unix()).Error)

	runAlipayReconcileOnce()

	assert.Equal(t, 1, closeCalls)
	assert.Equal(t, common.TopUpStatusExpired, model.GetTopUpByTradeNo(tradeNo).Status)
	var user model.User
	require.NoError(t, model.DB.First(&user, 312).Error)
	assert.Equal(t, 0, user.Quota)
}

func TestAlipayReconcileRotatesPendingBatch(t *testing.T) {
	restoreAlipaySettings(t)
	setupAlipayTestDB(t)
	setupAlipayEnabledForTest(t)

	const userID = 315
	const orderCount = 25
	const newestTradeNo = "alipay-reconcile-rotate-24"
	queryCalls := 0
	newestQueried := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/trade/query") {
			body, _ := io.ReadAll(r.Body)
			queryCalls++
			if strings.Contains(string(body), newestTradeNo) {
				newestQueried++
			}
			_, _ = w.Write([]byte(`{"trade_no":"2026122422001400000000000010","out_trade_no":"mock","trade_status":"WAIT_BUYER_PAY","total_amount":"7.30"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	alipayClientProvider = func() *alipayv3.ClientV3 {
		return buildAlipayTestClient(t, server.URL)
	}

	insertAlipayControllerTestUser(t, userID, 0)
	for i := range orderCount {
		insertAlipayControllerTestTopUp(t, fmt.Sprintf("alipay-reconcile-rotate-%02d", i), userID, 1, 7.30)
	}
	require.NoError(t, model.DB.Model(&model.TopUp{}).Where("user_id = ?", userID).
		Update("create_time", time.Now().Add(-2*time.Minute).Unix()).Error)

	runAlipayReconcileOnce()
	runAlipayReconcileOnce()

	assert.Equal(t, orderCount, queryCalls)
	assert.Equal(t, 1, newestQueried)
}

func TestAlipayReconcileStopsRecheckingClosedExpiredOrders(t *testing.T) {
	restoreAlipaySettings(t)
	setupAlipayTestDB(t)
	setupAlipayEnabledForTest(t)

	const tradeNo = "alipay-reconcile-closed-once"
	queryCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/trade/query") {
			queryCalls++
			if queryCalls == 1 {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"code":"ACQ.SYSTEM_ERROR","message":"mock failure"}`))
				return
			}
			_, _ = fmt.Fprintf(w, `{"trade_no":"2026122422001400000000000011","out_trade_no":%q,"trade_status":"TRADE_CLOSED","total_amount":"7.30"}`, tradeNo)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	alipayClientProvider = func() *alipayv3.ClientV3 {
		return buildAlipayTestClient(t, server.URL)
	}

	insertAlipayControllerTestUser(t, 316, 0)
	insertAlipayControllerTestTopUp(t, tradeNo, 316, 1, 7.30)
	require.NoError(t, model.UpdatePendingTopUpStatus(tradeNo, model.PaymentProviderAlipay, common.TopUpStatusExpired))
	require.NoError(t, model.DB.Model(&model.TopUp{}).Where("trade_no = ?", tradeNo).
		Update("create_time", time.Now().Add(-16*time.Minute).Unix()).Error)

	// A transient query failure is retried on the next pass.
	runAlipayReconcileOnce()
	assert.Equal(t, 1, queryCalls)
	// A definitive closed result is final for this expired window.
	runAlipayReconcileOnce()
	assert.Equal(t, 2, queryCalls)
	runAlipayReconcileOnce()
	assert.Equal(t, 2, queryCalls)
	assert.Equal(t, common.TopUpStatusExpired, model.GetTopUpByTradeNo(tradeNo).Status)
}

func TestAlipayNotifyLatePaymentWithinGraceCredits(t *testing.T) {
	restoreAlipaySettings(t)
	gin.SetMode(gin.TestMode)
	setupAlipayTestDB(t)
	setupAlipayEnabledForTest(t)
	certPEM, priv := generateAlipayTestCert(t)
	setting.AlipayPublicCert = certPEM
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	const tradeNo = "alipay-late-notify"
	insertAlipayControllerTestUser(t, 313, 0)
	insertAlipayControllerTestTopUp(t, tradeNo, 313, 2, 7.30)
	require.NoError(t, model.UpdatePendingTopUpStatus(tradeNo, model.PaymentProviderAlipay, common.TopUpStatusExpired))

	router := gin.New()
	router.POST("/api/alipay/notify", AlipayNotify)
	notify := signAlipayTestParams(t, priv, map[string]string{
		"app_id":       testAlipayAppID,
		"out_trade_no": tradeNo,
		"total_amount": "7.30",
		"trade_status": "TRADE_SUCCESS",
		"notify_type":  "trade_status_sync",
	})
	post := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/alipay/notify", strings.NewReader(notify.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	rec := post()
	assert.Equal(t, "success", rec.Body.String())
	assert.Equal(t, common.TopUpStatusSuccess, model.GetTopUpByTradeNo(tradeNo).Status)
	var user model.User
	require.NoError(t, model.DB.First(&user, 313).Error)
	assert.Equal(t, 1000000, user.Quota)

	// Duplicate notify must remain idempotent.
	rec = post()
	assert.Equal(t, "success", rec.Body.String())
	require.NoError(t, model.DB.First(&user, 313).Error)
	assert.Equal(t, 1000000, user.Quota)
}

func TestAlipayNotifyLatePaymentBeyondGraceRejected(t *testing.T) {
	restoreAlipaySettings(t)
	gin.SetMode(gin.TestMode)
	setupAlipayTestDB(t)
	setupAlipayEnabledForTest(t)
	certPEM, priv := generateAlipayTestCert(t)
	setting.AlipayPublicCert = certPEM
	setting.AlipayLatePaymentGraceHours = 24

	const tradeNo = "alipay-late-notify-old"
	insertAlipayControllerTestUser(t, 316, 0)
	insertAlipayControllerTestTopUp(t, tradeNo, 316, 2, 7.30)
	require.NoError(t, model.UpdatePendingTopUpStatus(tradeNo, model.PaymentProviderAlipay, common.TopUpStatusExpired))
	require.NoError(t, model.DB.Model(&model.TopUp{}).Where("trade_no = ?", tradeNo).
		Update("create_time", time.Now().Add(-25*time.Hour).Unix()).Error)

	router := gin.New()
	router.POST("/api/alipay/notify", AlipayNotify)
	notify := signAlipayTestParams(t, priv, map[string]string{
		"app_id":       testAlipayAppID,
		"out_trade_no": tradeNo,
		"total_amount": "7.30",
		"trade_status": "TRADE_SUCCESS",
		"notify_type":  "trade_status_sync",
	})
	req := httptest.NewRequest(http.MethodPost, "/api/alipay/notify", strings.NewReader(notify.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	assert.Equal(t, "fail", rec.Body.String())
	assert.Equal(t, common.TopUpStatusExpired, model.GetTopUpByTradeNo(tradeNo).Status)
	var user model.User
	require.NoError(t, model.DB.First(&user, 316).Error)
	assert.Equal(t, 0, user.Quota)
}

func TestAlipayReconcileSettlesLatePaymentForExpiredOrder(t *testing.T) {
	restoreAlipaySettings(t)
	setupAlipayTestDB(t)
	setupAlipayEnabledForTest(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	const tradeNo = "alipay-late-reconcile"
	queryCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/trade/query") {
			queryCalls++
			_, _ = fmt.Fprintf(w, `{"trade_no":"2026122422001400000000000004","out_trade_no":%q,"trade_status":"TRADE_SUCCESS","total_amount":"7.30"}`, tradeNo)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	alipayClientProvider = func() *alipayv3.ClientV3 {
		return buildAlipayTestClient(t, server.URL)
	}

	insertAlipayControllerTestUser(t, 317, 0)
	insertAlipayControllerTestTopUp(t, tradeNo, 317, 2, 7.30)
	require.NoError(t, model.UpdatePendingTopUpStatus(tradeNo, model.PaymentProviderAlipay, common.TopUpStatusExpired))
	// Expired ~1 minute ago (create time 16 minutes ago), inside reconcile's
	// recently-expired window and the 24h late-payment grace window.
	require.NoError(t, model.DB.Model(&model.TopUp{}).Where("trade_no = ?", tradeNo).
		Update("create_time", time.Now().Add(-16*time.Minute).Unix()).Error)

	runAlipayReconcileOnce()

	assert.Equal(t, 1, queryCalls)
	assert.Equal(t, common.TopUpStatusSuccess, model.GetTopUpByTradeNo(tradeNo).Status)
	var user model.User
	require.NoError(t, model.DB.First(&user, 317).Error)
	assert.Equal(t, 1000000, user.Quota)

	// Subsequent reconcile passes must not query or credit again.
	runAlipayReconcileOnce()
	require.NoError(t, model.DB.First(&user, 317).Error)
	assert.Equal(t, 1000000, user.Quota)
	assert.Equal(t, 1, queryCalls)
}

func TestAlipayStatusQueriesLatePaymentForExpiredOrderWithinGrace(t *testing.T) {
	restoreAlipaySettings(t)
	setupAlipayTestDB(t)
	setupAlipayEnabledForTest(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	const tradeNo = "alipay-late-status"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/trade/query") {
			_, _ = fmt.Fprintf(w, `{"trade_no":"2026122422001400000000000005","out_trade_no":%q,"trade_status":"TRADE_SUCCESS","total_amount":"7.30"}`, tradeNo)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	alipayClientProvider = func() *alipayv3.ClientV3 {
		return buildAlipayTestClient(t, server.URL)
	}

	insertAlipayControllerTestUser(t, 318, 0)
	insertAlipayControllerTestTopUp(t, tradeNo, 318, 2, 7.30)
	require.NoError(t, model.UpdatePendingTopUpStatus(tradeNo, model.PaymentProviderAlipay, common.TopUpStatusExpired))

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Set("id", 318)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/user/alipay/status?trade_no="+url.QueryEscape(tradeNo), nil)
	GetAlipayStatus(ctx)

	require.Equal(t, http.StatusOK, recorder.Code)
	var body struct {
		Success bool `json:"success"`
		Data    struct {
			Status string `json:"status"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
	require.True(t, body.Success)
	assert.Equal(t, common.TopUpStatusSuccess, body.Data.Status)
	assert.Equal(t, common.TopUpStatusSuccess, model.GetTopUpByTradeNo(tradeNo).Status)
}

func TestAdminCompleteTopUpExpiredAlipayRequiresVerifiedPayment(t *testing.T) {
	restoreAlipaySettings(t)
	gin.SetMode(gin.TestMode)
	setupAlipayTestDB(t)
	setupAlipayEnabledForTest(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	queryStatus := http.StatusOK
	queryBody := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/trade/query") {
			w.WriteHeader(queryStatus)
			_, _ = w.Write([]byte(queryBody))
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	alipayClientProvider = func() *alipayv3.ClientV3 {
		return buildAlipayTestClient(t, server.URL)
	}

	callComplete := func(tradeNo string) (bool, string) {
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Request = httptest.NewRequest(http.MethodPost, "/api/user/topup/complete",
			strings.NewReader(fmt.Sprintf(`{"trade_no":%q}`, tradeNo)))
		ctx.Request.Header.Set("Content-Type", "application/json")
		AdminCompleteTopUp(ctx)
		var body struct {
			Success bool   `json:"success"`
			Message string `json:"message"`
		}
		require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
		return body.Success, body.Message
	}

	insertExpiredOrder := func(userID int, tradeNo string) {
		insertAlipayControllerTestUser(t, userID, 0)
		insertAlipayControllerTestTopUp(t, tradeNo, userID, 2, 7.30)
		require.NoError(t, model.UpdatePendingTopUpStatus(tradeNo, model.PaymentProviderAlipay, common.TopUpStatusExpired))
	}

	// 1) Alipay says the order is still waiting for payment -> rejected.
	insertExpiredOrder(320, "alipay-admin-wait")
	queryStatus = http.StatusOK
	queryBody = `{"trade_no":"2026122422001400000000000010","out_trade_no":"alipay-admin-wait","trade_status":"WAIT_BUYER_PAY","total_amount":"7.30"}`
	ok, _ := callComplete("alipay-admin-wait")
	assert.False(t, ok)
	assert.Equal(t, common.TopUpStatusExpired, model.GetTopUpByTradeNo("alipay-admin-wait").Status)
	assert.Equal(t, 0, getUserQuotaInControllerTest(t, 320))

	// 2) Amount mismatch -> rejected.
	insertExpiredOrder(321, "alipay-admin-amount")
	queryStatus = http.StatusOK
	queryBody = `{"trade_no":"2026122422001400000000000011","out_trade_no":"alipay-admin-amount","trade_status":"TRADE_SUCCESS","total_amount":"0.01"}`
	ok, _ = callComplete("alipay-admin-amount")
	assert.False(t, ok)
	assert.Equal(t, common.TopUpStatusExpired, model.GetTopUpByTradeNo("alipay-admin-amount").Status)
	assert.Equal(t, 0, getUserQuotaInControllerTest(t, 321))

	// 3) Trade does not exist -> rejected.
	insertExpiredOrder(322, "alipay-admin-missing")
	queryStatus = http.StatusBadRequest
	queryBody = `{"code":"ACQ.TRADE_NOT_EXIST","message":"Trade not exist"}`
	ok, _ = callComplete("alipay-admin-missing")
	assert.False(t, ok)
	assert.Equal(t, common.TopUpStatusExpired, model.GetTopUpByTradeNo("alipay-admin-missing").Status)
	assert.Equal(t, 0, getUserQuotaInControllerTest(t, 322))

	// 4) Alipay confirms paid and amount matches -> completed; repeat is idempotent.
	insertExpiredOrder(323, "alipay-admin-paid")
	queryStatus = http.StatusOK
	queryBody = `{"trade_no":"2026122422001400000000000012","out_trade_no":"alipay-admin-paid","trade_status":"TRADE_SUCCESS","total_amount":"7.30"}`
	ok, _ = callComplete("alipay-admin-paid")
	assert.True(t, ok)
	assert.Equal(t, common.TopUpStatusSuccess, model.GetTopUpByTradeNo("alipay-admin-paid").Status)
	assert.Equal(t, 1000000, getUserQuotaInControllerTest(t, 323))

	ok, _ = callComplete("alipay-admin-paid")
	assert.True(t, ok)
	assert.Equal(t, 1000000, getUserQuotaInControllerTest(t, 323))
}

func getUserQuotaInControllerTest(t *testing.T, userID int) int {
	t.Helper()
	var user model.User
	require.NoError(t, model.DB.First(&user, userID).Error)
	return user.Quota
}

func callAdminCompleteTopUpForTest(t *testing.T, tradeNo string, force bool) (bool, string) {
	t.Helper()
	payload := fmt.Sprintf(`{"trade_no":%q`, tradeNo)
	if force {
		payload += `,"force":true`
	}
	payload += `}`
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/user/topup/complete",
		strings.NewReader(payload))
	ctx.Request.Header.Set("Content-Type", "application/json")
	AdminCompleteTopUp(ctx)
	var body struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
	return body.Success, body.Message
}

func TestAdminCompleteTopUpPendingAlipayRequiresVerifiedPayment(t *testing.T) {
	restoreAlipaySettings(t)
	gin.SetMode(gin.TestMode)
	setupAlipayTestDB(t)
	setupAlipayEnabledForTest(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	queryStatus := http.StatusOK
	queryBody := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/trade/query") {
			w.WriteHeader(queryStatus)
			_, _ = w.Write([]byte(queryBody))
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	alipayClientProvider = func() *alipayv3.ClientV3 {
		return buildAlipayTestClient(t, server.URL)
	}

	// 1) Pending order, still waiting for payment -> rejected.
	insertAlipayControllerTestUser(t, 325, 0)
	insertAlipayControllerTestTopUp(t, "alipay-pending-wait", 325, 2, 7.30)
	queryBody = `{"trade_no":"2026122422001400000000000020","out_trade_no":"alipay-pending-wait","trade_status":"WAIT_BUYER_PAY","total_amount":"7.30"}`
	ok, _ := callAdminCompleteTopUpForTest(t, "alipay-pending-wait", false)
	assert.False(t, ok)
	assert.Equal(t, common.TopUpStatusPending, model.GetTopUpByTradeNo("alipay-pending-wait").Status)
	assert.Equal(t, 0, getUserQuotaInControllerTest(t, 325))

	// 2) Pending order, paid amount mismatch -> rejected.
	insertAlipayControllerTestUser(t, 326, 0)
	insertAlipayControllerTestTopUp(t, "alipay-pending-amount", 326, 2, 7.30)
	queryBody = `{"trade_no":"2026122422001400000000000021","out_trade_no":"alipay-pending-amount","trade_status":"TRADE_SUCCESS","total_amount":"0.01"}`
	ok, _ = callAdminCompleteTopUpForTest(t, "alipay-pending-amount", false)
	assert.False(t, ok)
	assert.Equal(t, common.TopUpStatusPending, model.GetTopUpByTradeNo("alipay-pending-amount").Status)
	assert.Equal(t, 0, getUserQuotaInControllerTest(t, 326))

	// 3) Pending order, Alipay confirms paid with matching amount -> completed.
	insertAlipayControllerTestUser(t, 327, 0)
	insertAlipayControllerTestTopUp(t, "alipay-pending-paid", 327, 2, 7.30)
	queryBody = `{"trade_no":"2026122422001400000000000022","out_trade_no":"alipay-pending-paid","trade_status":"TRADE_SUCCESS","total_amount":"7.30"}`
	ok, _ = callAdminCompleteTopUpForTest(t, "alipay-pending-paid", false)
	assert.True(t, ok)
	assert.Equal(t, common.TopUpStatusSuccess, model.GetTopUpByTradeNo("alipay-pending-paid").Status)
	assert.Equal(t, 1000000, getUserQuotaInControllerTest(t, 327))
}

func TestAdminCompleteTopUpForceBypassesAlipayVerification(t *testing.T) {
	restoreAlipaySettings(t)
	gin.SetMode(gin.TestMode)
	setupAlipayTestDB(t)
	setupAlipayEnabledForTest(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	queryCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/trade/query") {
			queryCalls++
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"code":"ACQ.SYSTEM_ERROR","message":"query unavailable"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	alipayClientProvider = func() *alipayv3.ClientV3 {
		return buildAlipayTestClient(t, server.URL)
	}

	insertAlipayControllerTestUser(t, 328, 0)
	insertAlipayControllerTestTopUp(t, "alipay-force-expired", 328, 1, 7.30)
	require.NoError(t, model.UpdatePendingTopUpStatus("alipay-force-expired", model.PaymentProviderAlipay, common.TopUpStatusExpired))
	ok, _ := callAdminCompleteTopUpForTest(t, "alipay-force-expired", true)
	assert.True(t, ok)
	assert.Equal(t, 0, queryCalls)
	assert.Equal(t, common.TopUpStatusSuccess, model.GetTopUpByTradeNo("alipay-force-expired").Status)
	assert.Equal(t, 500000, getUserQuotaInControllerTest(t, 328))

	insertAlipayControllerTestUser(t, 329, 0)
	insertAlipayControllerTestTopUp(t, "alipay-force-pending", 329, 1, 7.30)
	ok, _ = callAdminCompleteTopUpForTest(t, "alipay-force-pending", true)
	assert.True(t, ok)
	assert.Equal(t, 0, queryCalls)
	assert.Equal(t, common.TopUpStatusSuccess, model.GetTopUpByTradeNo("alipay-force-pending").Status)
	assert.Equal(t, 500000, getUserQuotaInControllerTest(t, 329))
}
