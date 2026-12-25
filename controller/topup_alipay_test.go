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
		enabled    bool
		sandbox    bool
		appID      string
		privateKey string
		appCert    string
		rootCert   string
		publicCert string
		notifyURL  string
		minTopUp   int
		provider   func() *alipayv3.ClientV3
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
		alipayClientProvider = orig.provider
		alipayStatusQueryTimes = sync.Map{}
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
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.TopUp{}, &model.Log{}, &model.SubscriptionPlan{}, &model.SubscriptionOrder{}, &model.UserSubscription{}, &model.UserSession{}))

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

	var precreateStatus int
	var queryResponse string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/trade/precreate"):
			if precreateStatus != 0 && precreateStatus != http.StatusOK {
				w.WriteHeader(precreateStatus)
				_, _ = w.Write([]byte(`{"code":"ACQ.SYSTEM_ERROR","message":"mock failure"}`))
				return
			}
			_, _ = w.Write([]byte(`{"out_trade_no":"mock","qr_code":"https://qr.alipay.com/bax-test"}`))
		case strings.HasSuffix(r.URL.Path, "/trade/query"):
			_, _ = w.Write([]byte(queryResponse))
		default:
			http.NotFound(w, r)
		}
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
			QrCode   string `json:"qr_code"`
			PayMoney string `json:"pay_money"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &payBody))
	require.Equal(t, "success", payBody.Message)
	require.NotEmpty(t, payBody.Data.TradeNo)
	assert.Equal(t, "https://qr.alipay.com/bax-test", payBody.Data.QrCode)
	assert.Equal(t, "7.30", payBody.Data.PayMoney)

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

func TestAlipayPayExpiresOrderWhenPrecreateFails(t *testing.T) {
	restoreAlipaySettings(t)
	gin.SetMode(gin.TestMode)
	setupAlipayTestDB(t)
	setupAlipayEnabledForTest(t)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"code":"ACQ.SYSTEM_ERROR","message":"mock failure"}`))
	}))
	defer server.Close()
	alipayClientProvider = func() *alipayv3.ClientV3 {
		return buildAlipayTestClient(t, server.URL)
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
