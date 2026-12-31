package controller

import (
	"bytes"
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	wechatv3 "github.com/go-pay/gopay/wechat/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testWechatMchID           = "1900000109"
	testWechatAppID           = "wx0000000000000000"
	testWechatMerchantSerial  = "0123456789ABCDEF0123456789ABCDEF01234567"
	testWechatAPIv3Key        = "0123456789abcdef0123456789abcdef"
	testWechatPublicKeyID     = "PUB_KEY_ID_3000000001"
	testWechatNotifyURL       = "https://pay.example.com/api/wechat/notify"
	testWechatRefundNotifyURL = "https://pay.example.com/api/wechat/refund-notify"
)

func restoreWechatSettings(t *testing.T) {
	t.Helper()
	orig := struct {
		enabled        bool
		mchID          string
		appID          string
		serialNo       string
		privateKey     string
		apiV3Key       string
		publicKeyPEM   string
		publicKeyID    string
		notifyURL      string
		refundNotify   string
		minTopUp       int
		lateGraceHours int
		provider       func() *wechatv3.ClientV3
		notifyTimeout  time.Duration
	}{
		setting.WechatPayEnabled,
		setting.WechatPayMchID,
		setting.WechatPayAppID,
		setting.WechatPaySerialNo,
		setting.WechatPayPrivateKey,
		setting.WechatPayAPIv3Key,
		setting.WechatPayPublicKeyPEM,
		setting.WechatPayPublicKeyID,
		setting.WechatNotifyURL,
		setting.WechatRefundNotifyURL,
		setting.WechatMinTopUp,
		setting.WechatLatePaymentGraceHours,
		wechatClientProvider,
		wechatRefundNotifyTimeout,
	}
	t.Cleanup(func() {
		setting.WechatPayEnabled = orig.enabled
		setting.WechatPayMchID = orig.mchID
		setting.WechatPayAppID = orig.appID
		setting.WechatPaySerialNo = orig.serialNo
		setting.WechatPayPrivateKey = orig.privateKey
		setting.WechatPayAPIv3Key = orig.apiV3Key
		setting.WechatPayPublicKeyPEM = orig.publicKeyPEM
		setting.WechatPayPublicKeyID = orig.publicKeyID
		setting.WechatNotifyURL = orig.notifyURL
		setting.WechatRefundNotifyURL = orig.refundNotify
		setting.WechatMinTopUp = orig.minTopUp
		setting.WechatLatePaymentGraceHours = orig.lateGraceHours
		wechatClientProvider = orig.provider
		wechatRefundNotifyTimeout = orig.notifyTimeout
		wechatStatusQueryTimes = sync.Map{}
		wechatQueryTimeCleanupNano.Store(0)
		wechatReconcileExpiredCursor.Store(0)
		wechatReconcilePendingCursor.Store(0)
		wechatReconcileRefundCursor.Store(0)
		wechatExpiredRecheckDone = sync.Map{}
		wechatExpiredRecheckCleanupNano.Store(0)
		wechatRefundReconcileMu.Lock()
		wechatRefundReconcileStates = map[string]*wechatRefundReconcileState{}
		wechatRefundReconcileMu.Unlock()
		clearWechatClientCache()
	})
}

func setupWechatEnabledForTest(t *testing.T) {
	t.Helper()
	restoreWechatSettings(t)
	confirmPaymentComplianceForTest(t)
	setting.WechatPayEnabled = true
	setting.WechatPayMchID = testWechatMchID
	setting.WechatPayAppID = testWechatAppID
	setting.WechatPaySerialNo = testWechatMerchantSerial
	setting.WechatPayPrivateKey = "test-private-key"
	setting.WechatPayAPIv3Key = testWechatAPIv3Key
	setting.WechatPayPublicKeyPEM = "test-public-key-pem"
	setting.WechatPayPublicKeyID = testWechatPublicKeyID
	setting.WechatNotifyURL = testWechatNotifyURL
	setting.WechatRefundNotifyURL = testWechatRefundNotifyURL
	setting.WechatMinTopUp = 1
	setting.WechatLatePaymentGraceHours = 24
}

func generateWechatTestRSAKey(t *testing.T) (*rsa.PrivateKey, string, string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	privateDER, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)
	publicDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	require.NoError(t, err)
	privatePEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privateDER})
	publicPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: publicDER})
	require.NotNil(t, privatePEM)
	require.NotNil(t, publicPEM)
	return key, string(privatePEM), string(publicPEM)
}

type capturedWechatRequest struct {
	method        string
	path          string
	rawQuery      string
	body          map[string]any
	authorization string
}

type wechatTestServer struct {
	t             *testing.T
	mu            sync.Mutex
	platformKey   *rsa.PrivateKey
	platformKeyID string
	handler       func(method, path, rawQuery string, body map[string]any) (int, any)
	requests      []capturedWechatRequest
	forceErr      error
	requestCount  int
}

func (s *wechatTestServer) RoundTrip(req *http.Request) (*http.Response, error) {
	var bodyBytes []byte
	if req.Body != nil {
		bodyBytes, _ = io.ReadAll(req.Body)
		_ = req.Body.Close()
	}
	var parsedBody map[string]any
	if len(bodyBytes) > 0 {
		_ = common.Unmarshal(bodyBytes, &parsedBody)
	}
	s.mu.Lock()
	s.requestCount++
	captured := capturedWechatRequest{
		method:        req.Method,
		path:          req.URL.Path,
		rawQuery:      req.URL.RawQuery,
		body:          parsedBody,
		authorization: req.Header.Get("Authorization"),
	}
	s.requests = append(s.requests, captured)
	forceErr := s.forceErr
	handler := s.handler
	s.mu.Unlock()
	if forceErr != nil {
		return nil, forceErr
	}
	status, response := handler(req.Method, req.URL.Path, req.URL.RawQuery, parsedBody)
	var responseBytes []byte
	if response != nil {
		var err error
		responseBytes, err = common.Marshal(response)
		require.NoError(s.t, err)
	}
	timestamp := fmt.Sprintf("%d", time.Now().Unix())
	nonce := fmt.Sprintf("nonce%d", time.Now().UnixNano())
	signBody := timestamp + "\n" + nonce + "\n" + string(responseBytes) + "\n"
	sum := sha256.Sum256([]byte(signBody))
	signature, err := rsa.SignPKCS1v15(rand.Reader, s.platformKey, crypto.SHA256, sum[:])
	require.NoError(s.t, err)
	header := make(http.Header)
	header.Set("Wechatpay-Timestamp", timestamp)
	header.Set("Wechatpay-Nonce", nonce)
	header.Set("Wechatpay-Signature", base64.StdEncoding.EncodeToString(signature))
	header.Set("Wechatpay-Serial", s.platformKeyID)
	header.Set("Request-Id", fmt.Sprintf("req-%d", s.requestCount))
	header.Set("Content-Type", "application/json")
	return &http.Response{
		StatusCode: status,
		Status:     fmt.Sprintf("%d %s", status, http.StatusText(status)),
		Header:     header,
		Body:       io.NopCloser(bytes.NewReader(responseBytes)),
		Request:    req,
	}, nil
}

func (s *wechatTestServer) snapshotRequests() []capturedWechatRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := make([]capturedWechatRequest, len(s.requests))
	copy(result, s.requests)
	return result
}

func (s *wechatTestServer) setForceError(err error) {
	s.mu.Lock()
	s.forceErr = err
	s.mu.Unlock()
}

func newWechatMockClient(t *testing.T, handler func(method, path, rawQuery string, body map[string]any) (int, any)) (*wechatv3.ClientV3, *wechatTestServer, *rsa.PrivateKey, string) {
	t.Helper()
	platformKey, _, platformPublicPEM := generateWechatTestRSAKey(t)
	_, merchantPrivatePEM, _ := generateWechatTestRSAKey(t)
	client, err := wechatv3.NewClientV3(testWechatMchID, testWechatMerchantSerial, testWechatAPIv3Key, merchantPrivatePEM)
	require.NoError(t, err)
	require.NoError(t, client.AutoVerifySignByPublicKey([]byte(platformPublicPEM), testWechatPublicKeyID))
	server := &wechatTestServer{
		t:             t,
		platformKey:   platformKey,
		platformKeyID: testWechatPublicKeyID,
		handler:       handler,
	}
	client.GetHttpClient().SetTransport(server)
	return client, server, platformKey, platformPublicPEM
}

func insertWechatControllerTestUser(t *testing.T, id int, quota int) {
	t.Helper()
	user := &model.User{
		Id:       id,
		Username: fmt.Sprintf("wechat-user-%d", id),
		Email:    fmt.Sprintf("wechat-user-%d@example.com", id),
		Status:   common.UserStatusEnabled,
		Quota:    quota,
		Group:    "default",
		AffCode:  fmt.Sprintf("wechat-aff-%d", id),
	}
	require.NoError(t, model.DB.Create(user).Error)
}

func insertWechatControllerTestTopUp(t *testing.T, tradeNo string, userID int, amount int64, money float64, payMoneyFen int64, status string) *model.TopUp {
	t.Helper()
	topUp := &model.TopUp{
		UserId:          userID,
		Amount:          amount,
		Money:           money,
		PayMoneyFen:     payMoneyFen,
		TradeNo:         tradeNo,
		PaymentMethod:   model.PaymentMethodWechat,
		PaymentProvider: model.PaymentProviderWechat,
		CreateTime:      time.Now().Unix(),
		Status:          status,
	}
	require.NoError(t, model.DB.Create(topUp).Error)
	return topUp
}

func callWechatPay(t *testing.T, userID int, amount int64) (refundAPIResponse, string) {
	t.Helper()
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Set("id", userID)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/user/wechat/pay",
		strings.NewReader(fmt.Sprintf(`{"amount":%d}`, amount)))
	ctx.Request.Header.Set("Content-Type", "application/json")
	RequestWechatPay(ctx)
	var raw map[string]any
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &raw))
	message, _ := raw["message"].(string)
	messageKey, _ := raw["message_key"].(string)
	if message == "success" {
		data, _ := raw["data"].(map[string]any)
		tradeNo, _ := data["trade_no"].(string)
		return refundAPIResponse{Success: true, Message: message}, tradeNo
	}
	return refundAPIResponse{Message: message, MessageKey: messageKey}, ""
}

func callWechatStatus(userID int, tradeNo string) refundAPIResponse {
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Set("id", userID)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/user/wechat/status?trade_no="+tradeNo, nil)
	GetWechatStatus(ctx)
	var body refundAPIResponse
	_ = common.Unmarshal(recorder.Body.Bytes(), &body)
	return body
}

func payNotifyResource(tradeNo, transactionID string, totalFen int64, currency string) map[string]any {
	return map[string]any{
		"appid":          testWechatAppID,
		"mchid":          testWechatMchID,
		"out_trade_no":   tradeNo,
		"transaction_id": transactionID,
		"trade_type":     "NATIVE",
		"trade_state":    "SUCCESS",
		"amount": map[string]any{
			"total":          totalFen,
			"payer_total":    totalFen,
			"currency":       currency,
			"payer_currency": currency,
		},
	}
}

func refundNotifyResource(outTradeNo, outRefundNo, transactionID, refundStatus string, totalFen, refundFen int64, currency string) map[string]any {
	amount := map[string]any{
		"total":        totalFen,
		"refund":       refundFen,
		"payer_total":  totalFen,
		"payer_refund": refundFen,
	}
	if currency != "" {
		amount["currency"] = currency
	}
	return map[string]any{
		"mchid":                 testWechatMchID,
		"out_trade_no":          outTradeNo,
		"transaction_id":        transactionID,
		"out_refund_no":         outRefundNo,
		"refund_id":             "5030000000000000000000000001",
		"refund_status":         refundStatus,
		"success_time":          time.Now().Format(time.RFC3339),
		"user_received_account": "支付用户零钱",
		"amount":                amount,
	}
}

func encryptWechatTestResource(t *testing.T, apiV3Key string, resource any, nonce string) string {
	t.Helper()
	plain, err := common.Marshal(resource)
	require.NoError(t, err)
	block, err := aes.NewCipher([]byte(apiV3Key))
	require.NoError(t, err)
	gcm, err := cipher.NewGCM(block)
	require.NoError(t, err)
	ciphertext := gcm.Seal(nil, []byte(nonce), plain, []byte("test"))
	return base64.StdEncoding.EncodeToString(ciphertext)
}

type wechatNotifyRequestOptions struct {
	platformKey       *rsa.PrivateKey
	serial            string
	eventType         string
	originalType      string
	apiV3Key          string
	timestamp         int64
	corruptCiphertext bool
	badSignature      bool
}

func buildWechatNotifyRequest(t *testing.T, opts wechatNotifyRequestOptions, resource map[string]any) *http.Request {
	t.Helper()
	nonce := "123456789012"
	ciphertext := encryptWechatTestResource(t, opts.apiV3Key, resource, nonce)
	if opts.corruptCiphertext {
		ciphertext = "invalid-ciphertext"
	}
	envelope := map[string]any{
		"id":            "EV-TEST-" + fmt.Sprintf("%d", time.Now().UnixNano()),
		"create_time":   time.Now().Format(time.RFC3339),
		"event_type":    opts.eventType,
		"summary":       "test",
		"resource_type": "encrypt-resource",
		"resource": map[string]any{
			"algorithm":       "AEAD_AES_256_GCM",
			"original_type":   opts.originalType,
			"ciphertext":      ciphertext,
			"associated_data": "test",
			"nonce":           nonce,
		},
	}
	body, err := common.Marshal(envelope)
	require.NoError(t, err)
	timestamp := opts.timestamp
	if timestamp == 0 {
		timestamp = time.Now().Unix()
	}
	headerNonce := "nonce-test"
	timestampText := fmt.Sprintf("%d", timestamp)
	signBody := timestampText + "\n" + headerNonce + "\n" + string(body) + "\n"
	sum := sha256.Sum256([]byte(signBody))
	signature, err := rsa.SignPKCS1v15(rand.Reader, opts.platformKey, crypto.SHA256, sum[:])
	require.NoError(t, err)
	signatureText := base64.StdEncoding.EncodeToString(signature)
	if opts.badSignature {
		signatureText = "WECHATPAY/SIGNTEST/" + signatureText
	}
	req := httptest.NewRequest(http.MethodPost, "/api/wechat/notify", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Wechatpay-Timestamp", timestampText)
	req.Header.Set("Wechatpay-Nonce", headerNonce)
	req.Header.Set("Wechatpay-Signature", signatureText)
	req.Header.Set("Wechatpay-Serial", opts.serial)
	return req
}

func postWechatNotify(t *testing.T, handler gin.HandlerFunc, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = req
	handler(ctx)
	return recorder
}

func setupWechatControllerTest(t *testing.T) {
	t.Helper()
	setupWechatEnabledForTest(t)
	gin.SetMode(gin.TestMode)
	setupAlipayTestDB(t)
}

func TestWechatPayCreateAndStatusQueryCreditsOnce(t *testing.T) {
	setupWechatControllerTest(t)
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
	insertWechatControllerTestUser(t, 3001, 0)

	var tradeNo string
	client, server, _, _ := newWechatMockClient(t, func(method, path, rawQuery string, body map[string]any) (int, any) {
		switch {
		case method == http.MethodPost && path == "/v3/pay/transactions/native":
			if rawTradeNo, ok := body["out_trade_no"].(string); ok {
				tradeNo = rawTradeNo
			}
			return http.StatusOK, map[string]any{"code_url": "weixin://wxpay/bizpayurl?pr=test"}
		case method == http.MethodGet && strings.HasPrefix(path, "/v3/pay/transactions/out-trade-no/"):
			return http.StatusOK, map[string]any{
				"appid": testWechatAppID, "mchid": testWechatMchID,
				"out_trade_no": tradeNo, "transaction_id": "4200000000000001",
				"trade_type": "NATIVE", "trade_state": "SUCCESS",
				"amount": map[string]any{"total": 730, "payer_total": 730, "currency": "CNY", "payer_currency": "CNY"},
			}
		default:
			http.Error(httptest.NewRecorder(), "unexpected", http.StatusNotFound)
			return http.StatusNotFound, map[string]any{"code": "RESOURCE_NOT_EXISTS", "message": "not found"}
		}
	})
	wechatClientProvider = func() *wechatv3.ClientV3 { return client }

	// z 使用直接调用读取响应字段并验证下单参数和落库。
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Set("id", 3001)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/user/wechat/pay", strings.NewReader(`{"amount":1}`))
	ctx.Request.Header.Set("Content-Type", "application/json")
	RequestWechatPay(ctx)
	var payBody struct {
		Message string `json:"message"`
		Data    struct {
			TradeNo     string `json:"trade_no"`
			CodeURL     string `json:"code_url"`
			PayMoney    string `json:"pay_money"`
			PayMoneyFen int64  `json:"pay_money_fen"`
			ExpiresAt   int64  `json:"expires_at"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payBody))
	require.Equal(t, "success", payBody.Message)
	assert.Equal(t, "weixin://wxpay/bizpayurl?pr=test", payBody.Data.CodeURL)
	assert.Equal(t, "7.30", payBody.Data.PayMoney)
	assert.Equal(t, int64(730), payBody.Data.PayMoneyFen)
	assert.NotZero(t, payBody.Data.ExpiresAt)
	assert.GreaterOrEqual(t, len(payBody.Data.TradeNo), 6)
	assert.LessOrEqual(t, len(payBody.Data.TradeNo), 32)
	assert.Regexp(t, `^[0-9A-Za-z_-]+$`, payBody.Data.TradeNo)

	requests := server.snapshotRequests()
	require.Len(t, requests, 1)
	assert.Equal(t, "/v3/pay/transactions/native", requests[0].path)
	assert.Contains(t, requests[0].authorization, `mchid="`+testWechatMchID+`"`)
	assert.Contains(t, requests[0].authorization, `serial_no="`+testWechatMerchantSerial+`"`)
	nativeBody := requests[0].body
	assert.Equal(t, testWechatAppID, nativeBody["appid"])
	assert.Equal(t, testWechatMchID, nativeBody["mchid"])
	assert.Equal(t, payBody.Data.TradeNo, nativeBody["out_trade_no"])
	assert.Equal(t, testWechatNotifyURL, nativeBody["notify_url"])
	assert.LessOrEqual(t, len([]rune(fmt.Sprint(nativeBody["description"]))), 127)
	assert.Equal(t, "CNY", nativeBody["amount"].(map[string]any)["currency"])
	assert.EqualValues(t, 730, nativeBody["amount"].(map[string]any)["total"])
	expireAt, err := time.Parse(time.RFC3339, fmt.Sprint(nativeBody["time_expire"]))
	require.NoError(t, err)
	assert.WithinDuration(t, time.Now().Add(wechatPayValidDuration), expireAt, 5*time.Second)

	topUp := model.GetTopUpByTradeNo(payBody.Data.TradeNo)
	require.NotNil(t, topUp)
	assert.Equal(t, common.TopUpStatusPending, topUp.Status)
	assert.Equal(t, model.PaymentMethodWechat, topUp.PaymentMethod)
	assert.Equal(t, model.PaymentProviderWechat, topUp.PaymentProvider)
	assert.Equal(t, int64(730), topUp.PayMoneyFen)
	assert.Equal(t, "weixin://wxpay/bizpayurl?pr=test", topUp.PayURL)

	// 其他用户不能查询该订单。
	insertWechatControllerTestUser(t, 3002, 0)
	otherResponse := callWechatStatus(3002, payBody.Data.TradeNo)
	assert.False(t, otherResponse.Success)
	otherResponse = callWechatStatus(3002, payBody.Data.TradeNo)
	assert.False(t, otherResponse.Success)

	statusResponse := callWechatStatus(3001, payBody.Data.TradeNo)
	require.True(t, statusResponse.Success)
	assert.Equal(t, common.TopUpStatusSuccess, statusResponse.Data["status"])
	assert.Equal(t, 500000, getUserQuotaInControllerTest(t, 3001))
	settled := model.GetTopUpByTradeNo(payBody.Data.TradeNo)
	assert.Equal(t, common.TopUpStatusSuccess, settled.Status)
	assert.Equal(t, "4200000000000001", settled.ProviderTradeNo)

	// 本地成功优先，不再调用微信查单，也不重复入账。
	requestsBefore := len(server.snapshotRequests())
	statusResponse = callWechatStatus(3001, payBody.Data.TradeNo)
	require.True(t, statusResponse.Success)
	assert.Equal(t, common.TopUpStatusSuccess, statusResponse.Data["status"])
	assert.Len(t, server.snapshotRequests(), requestsBefore)
	assert.Equal(t, 500000, getUserQuotaInControllerTest(t, 3001))
}

func TestWechatPayFailureMarksExpiredAndAmbiguousKeepsPending(t *testing.T) {
	setupWechatControllerTest(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	oldPrice := operation_setting.Price
	oldDisplayType := operation_setting.GetGeneralSetting().QuotaDisplayType
	common.QuotaPerUnit = 1
	operation_setting.Price = 1
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeUSD
	t.Cleanup(func() {
		common.QuotaPerUnit = oldQuotaPerUnit
		operation_setting.Price = oldPrice
		operation_setting.GetGeneralSetting().QuotaDisplayType = oldDisplayType
	})
	insertWechatControllerTestUser(t, 3011, 0)

	explicitClient, _, _, _ := newWechatMockClient(t, func(method, path, rawQuery string, body map[string]any) (int, any) {
		return http.StatusBadRequest, map[string]any{"code": "PARAM_ERROR", "message": "bad request"}
	})
	wechatClientProvider = func() *wechatv3.ClientV3 { return explicitClient }
	response, _ := callWechatPay(t, 3011, 1)
	assert.False(t, response.Success)
	var topUp model.TopUp
	require.NoError(t, model.DB.Where("user_id = ? AND payment_provider = ?", 3011, model.PaymentProviderWechat).Order("id desc").First(&topUp).Error)
	assert.Equal(t, common.TopUpStatusExpired, topUp.Status)

	ambiguousClient, ambiguousServer, _, _ := newWechatMockClient(t, func(method, path, rawQuery string, body map[string]any) (int, any) {
		return http.StatusOK, map[string]any{"code_url": "weixin://wxpay/bizpayurl?pr=test"}
	})
	ambiguousServer.setForceError(errors.New("network timeout"))
	wechatClientProvider = func() *wechatv3.ClientV3 { return ambiguousClient }
	response, _ = callWechatPay(t, 3011, 1)
	assert.False(t, response.Success)
	var pending model.TopUp
	require.NoError(t, model.DB.Where("user_id = ? AND status = ?", 3011, common.TopUpStatusPending).First(&pending).Error)
	assert.Equal(t, model.PaymentProviderWechat, pending.PaymentProvider)

	// 金额校验：非正数、超过上限都拒绝建单。
	operation_setting.Price = 0
	response, _ = callWechatPay(t, 3011, 1)
	assert.False(t, response.Success)
	operation_setting.Price = 1e18
	response, _ = callWechatPay(t, 3011, 1)
	assert.False(t, response.Success)
}

func TestWechatPayNotifyVerificationAndSettlement(t *testing.T) {
	setupWechatControllerTest(t)
	platformKey, _, platformPublicPEM := generateWechatTestRSAKey(t)
	setting.WechatPayPublicKeyPEM = platformPublicPEM
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	insertWechatControllerTestUser(t, 3021, 0)
	insertWechatControllerTestTopUp(t, "wechat-notify-ok", 3021, 2, 7.30, 730, common.TopUpStatusPending)
	insertWechatControllerTestTopUp(t, "wechat-notify-pending", 3021, 2, 7.30, 730, common.TopUpStatusPending)

	opts := func(eventType, originalType string, timestamp int64, serial string, corrupt, badSig bool) wechatNotifyRequestOptions {
		return wechatNotifyRequestOptions{
			platformKey:       platformKey,
			serial:            serial,
			eventType:         eventType,
			originalType:      originalType,
			apiV3Key:          testWechatAPIv3Key,
			timestamp:         timestamp,
			corruptCiphertext: corrupt,
			badSignature:      badSig,
		}
	}
	validResource := payNotifyResource("wechat-notify-ok", "4200000000000101", 730, "CNY")

	// 验签探测流量/坏签名、过期时间戳、序列号不一致、解密失败都必须拒绝且不改状态。
	cases := []struct {
		name     string
		request  func() *http.Request
		resource map[string]any
	}{
		{
			name: "bad signature probe",
			request: func() *http.Request {
				return buildWechatNotifyRequest(t, opts("TRANSACTION.SUCCESS", "transaction", 0, testWechatPublicKeyID, false, true), validResource)
			},
		},
		{
			name: "stale timestamp",
			request: func() *http.Request {
				return buildWechatNotifyRequest(t, opts("TRANSACTION.SUCCESS", "transaction", time.Now().Add(-10*time.Minute).Unix(), testWechatPublicKeyID, false, false), validResource)
			},
		},
		{
			name: "serial mismatch",
			request: func() *http.Request {
				return buildWechatNotifyRequest(t, opts("TRANSACTION.SUCCESS", "transaction", 0, "PUB_KEY_ID_OTHER", false, false), validResource)
			},
		},
		{
			name: "decrypt failed",
			request: func() *http.Request {
				return buildWechatNotifyRequest(t, opts("TRANSACTION.SUCCESS", "transaction", 0, testWechatPublicKeyID, true, false), validResource)
			},
		},
		{
			name: "unexpected event",
			request: func() *http.Request {
				return buildWechatNotifyRequest(t, opts("TRANSACTION.CLOSED", "transaction", 0, testWechatPublicKeyID, false, false), validResource)
			},
		},
		{
			name: "unknown order",
			request: func() *http.Request {
				return buildWechatNotifyRequest(t, opts("TRANSACTION.SUCCESS", "transaction", 0, testWechatPublicKeyID, false, false),
					payNotifyResource("wechat-notify-unknown", "4200000000000109", 730, "CNY"))
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := postWechatNotify(t, WechatPayNotify, tc.request())
			assert.GreaterOrEqual(t, rec.Code, 400)
			assert.Equal(t, common.TopUpStatusPending, model.GetTopUpByTradeNo("wechat-notify-ok").Status)
			assert.Equal(t, 0, getUserQuotaInControllerTest(t, 3021))
		})
	}

	mutations := []struct {
		name   string
		mutate func(map[string]any)
	}{
		{"mchid mismatch", func(r map[string]any) { r["mchid"] = "1900000999" }},
		{"appid mismatch", func(r map[string]any) { r["appid"] = "wx9999999999999999" }},
		{"amount mismatch", func(r map[string]any) { r["amount"].(map[string]any)["total"] = 731 }},
		{"currency mismatch", func(r map[string]any) { r["amount"].(map[string]any)["currency"] = "USD" }},
		{"trade state mismatch", func(r map[string]any) { r["trade_state"] = "NOTPAY" }},
	}
	for _, tc := range mutations {
		t.Run(tc.name, func(t *testing.T) {
			resource := payNotifyResource("wechat-notify-pending", "4200000000000102", 730, "CNY")
			tc.mutate(resource)
			req := buildWechatNotifyRequest(t, opts("TRANSACTION.SUCCESS", "transaction", 0, testWechatPublicKeyID, false, false), resource)
			rec := postWechatNotify(t, WechatPayNotify, req)
			assert.GreaterOrEqual(t, rec.Code, 400)
			assert.Equal(t, common.TopUpStatusPending, model.GetTopUpByTradeNo("wechat-notify-pending").Status)
			assert.Equal(t, 0, getUserQuotaInControllerTest(t, 3021))
		})
	}

	validReq := buildWechatNotifyRequest(t, opts("TRANSACTION.SUCCESS", "transaction", 0, testWechatPublicKeyID, false, false), validResource)
	rec := postWechatNotify(t, WechatPayNotify, validReq)
	assert.Equal(t, http.StatusOK, rec.Code)
	topUp := model.GetTopUpByTradeNo("wechat-notify-ok")
	assert.Equal(t, common.TopUpStatusSuccess, topUp.Status)
	assert.Equal(t, "4200000000000101", topUp.ProviderTradeNo)
	assert.Equal(t, 1000000, getUserQuotaInControllerTest(t, 3021))

	duplicateReq := buildWechatNotifyRequest(t, opts("TRANSACTION.SUCCESS", "transaction", 0, testWechatPublicKeyID, false, false), validResource)
	rec = postWechatNotify(t, WechatPayNotify, duplicateReq)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, 1000000, getUserQuotaInControllerTest(t, 3021))
}

func TestWechatManualCompleteVerificationCannotBypass(t *testing.T) {
	setupWechatControllerTest(t)
	// 关闭开关后已有订单仍应允许管理员经查单核验补单。
	setting.WechatPayEnabled = false
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 1
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	insertWechatControllerTestUser(t, 9001, 0)
	insertWechatControllerTestUser(t, 3031, 0)
	topUp := insertWechatControllerTestTopUp(t, "wechat-manual-order", 3031, 2, 7.30, 730, common.TopUpStatusExpired)

	var mutex sync.Mutex
	queryState := "NOTPAY"
	handler := func(method, path, rawQuery string, body map[string]any) (int, any) {
		mutex.Lock()
		state := queryState
		mutex.Unlock()
		response := map[string]any{
			"appid": testWechatAppID, "mchid": testWechatMchID,
			"out_trade_no": topUp.TradeNo, "transaction_id": "4200000000000201",
			"trade_type": "NATIVE", "trade_state": state,
			"amount": map[string]any{"total": 730, "currency": "CNY", "payer_currency": "CNY"},
		}
		return http.StatusOK, response
	}
	client, _, _, _ := newWechatMockClient(t, handler)
	wechatClientProvider = func() *wechatv3.ClientV3 { return client }

	callComplete := func(force bool) refundAPIResponse {
		payload := fmt.Sprintf(`{"trade_no":%q`, topUp.TradeNo)
		if force {
			payload += `,"force":true`
		}
		payload += `}`
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Set("id", 9001)
		ctx.Set("role", common.RoleAdminUser)
		ctx.Set("username", "wechat-admin")
		ctx.Request = httptest.NewRequest(http.MethodPost, "/api/user/topup/complete", strings.NewReader(payload))
		ctx.Request.Header.Set("Content-Type", "application/json")
		AdminCompleteTopUp(ctx)
		var body refundAPIResponse
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &body))
		return body
	}

	// 未支付时即使 force=true 也不能绕过微信查单。
	response := callComplete(true)
	assert.False(t, response.Success)
	assert.Equal(t, "WeChat Pay order is not paid; cannot complete the order", response.MessageKey)
	assert.Equal(t, common.TopUpStatusExpired, model.GetTopUpByTradeNo(topUp.TradeNo).Status)
	assert.Equal(t, 0, getUserQuotaInControllerTest(t, 3031))

	for _, tc := range []struct {
		name   string
		mutate func(map[string]any)
	}{
		{"mchid mismatch", func(r map[string]any) { r["mchid"] = "bad-mchid" }},
		{"appid mismatch", func(r map[string]any) { r["appid"] = "bad-appid" }},
		{"amount mismatch", func(r map[string]any) { r["amount"].(map[string]any)["total"] = 731 }},
		{"currency mismatch", func(r map[string]any) { r["amount"].(map[string]any)["currency"] = "USD" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mutex.Lock()
			queryState = "SUCCESS"
			mutex.Unlock()
			badClient, _, _, _ := newWechatMockClient(t, func(method, path, rawQuery string, body map[string]any) (int, any) {
				resource := map[string]any{
					"appid": testWechatAppID, "mchid": testWechatMchID,
					"out_trade_no": topUp.TradeNo, "transaction_id": "4200000000000201",
					"trade_type": "NATIVE", "trade_state": "SUCCESS",
					"amount": map[string]any{"total": 730, "currency": "CNY", "payer_currency": "CNY"},
				}
				tc.mutate(resource)
				return http.StatusOK, resource
			})
			wechatClientProvider = func() *wechatv3.ClientV3 { return badClient }
			response := callComplete(false)
			assert.False(t, response.Success)
			assert.Equal(t, common.TopUpStatusExpired, model.GetTopUpByTradeNo(topUp.TradeNo).Status)
			assert.Equal(t, 0, getUserQuotaInControllerTest(t, 3031))
		})
	}

	mutex.Lock()
	queryState = "SUCCESS"
	mutex.Unlock()
	wechatClientProvider = func() *wechatv3.ClientV3 { return client }
	response = callComplete(true)
	require.True(t, response.Success)
	completed := model.GetTopUpByTradeNo(topUp.TradeNo)
	assert.Equal(t, common.TopUpStatusSuccess, completed.Status)
	assert.Equal(t, "4200000000000201", completed.ProviderTradeNo)
	assert.Equal(t, 2, getUserQuotaInControllerTest(t, 3031))
}

func TestWechatSettingsRedactionAndClientCache(t *testing.T) {
	setupWechatControllerTest(t)
	merchantKey, merchantPrivatePEM, _ := generateWechatTestRSAKey(t)
	_ = merchantKey
	_, _, platformPublicPEM := generateWechatTestRSAKey(t)
	setting.WechatPayPrivateKey = merchantPrivatePEM
	setting.WechatPayPublicKeyPEM = platformPublicPEM
	setting.WechatPaySerialNo = testWechatMerchantSerial
	setting.WechatPayAPIv3Key = testWechatAPIv3Key
	clearWechatClientCache()

	first := GetWechatPayClient()
	require.NotNil(t, first)
	assert.Same(t, first, GetWechatPayClient())

	setting.WechatPayAPIv3Key = "short"
	assert.Nil(t, GetWechatPayClient())
	setting.WechatPayAPIv3Key = testWechatAPIv3Key
	second := GetWechatPayClient()
	require.NotNil(t, second)
	assert.NotSame(t, first, second)

	_, _, otherPublicPEM := generateWechatTestRSAKey(t)
	setting.WechatPayPublicKeyPEM = otherPublicPEM
	third := GetWechatPayClient()
	require.NotNil(t, third)
	assert.NotSame(t, second, third)

	// GetOptions 不得返回私钥、APIv3 密钥和公钥内容。
	common.OptionMapRWMutex.Lock()
	if common.OptionMap == nil {
		common.OptionMap = map[string]string{}
	}
	oldOptions := map[string]string{}
	oldOptionExisted := map[string]bool{}
	secrets := map[string]string{
		"WechatPayPrivateKey":   merchantPrivatePEM,
		"WechatPayAPIv3Key":     testWechatAPIv3Key,
		"WechatPayPublicKeyPEM": otherPublicPEM,
		"WechatPayEnabled":      "true",
	}
	for key, value := range secrets {
		oldValue, existed := common.OptionMap[key]
		oldOptions[key] = oldValue
		oldOptionExisted[key] = existed
		common.OptionMap[key] = value
	}
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		for key, existed := range oldOptionExisted {
			if !existed {
				delete(common.OptionMap, key)
			} else {
				common.OptionMap[key] = oldOptions[key]
			}
		}
		common.OptionMapRWMutex.Unlock()
	})

	oldServerAddress := system_setting.ServerAddress
	system_setting.ServerAddress = "https://api.example.com"
	t.Cleanup(func() { system_setting.ServerAddress = oldServerAddress })

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/option/", nil)
	GetOptions(ctx)
	responseText := recorder.Body.String()
	for key, secret := range map[string]string{
		"WechatPayPrivateKey":   merchantPrivatePEM,
		"WechatPayAPIv3Key":     testWechatAPIv3Key,
		"WechatPayPublicKeyPEM": otherPublicPEM,
	} {
		assert.NotContains(t, responseText, secret, key)
		assert.NotContains(t, responseText, `"`+key+`"`, key)
	}
	var optionsResponse struct {
		Success bool           `json:"success"`
		Data    []model.Option `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &optionsResponse))
	require.True(t, optionsResponse.Success)
	returned := make(map[string]string, len(optionsResponse.Data))
	for _, option := range optionsResponse.Data {
		returned[option.Key] = option.Value
	}
	assert.Equal(t, "true", returned["WechatPayEnabled"])
	assert.Equal(t, "true", returned["WechatPayPrivateKeyConfigured"])
	assert.Equal(t, "true", returned["WechatPayAPIv3KeyConfigured"])
	assert.Equal(t, "true", returned["WechatPayPublicKeyPEMConfigured"])
	assert.Equal(t, "true", returned["WechatNotifyURLValid"])
	assert.Equal(t, "true", returned["WechatServerAddressNotifyURLValid"])

	// GetTopUpInfo 在启用时返回微信支付方式和最低充值金额。
	setting.WechatMinTopUp = 5
	recorder = httptest.NewRecorder()
	ctx, _ = gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/user/topup/info", nil)
	GetTopUpInfo(ctx)
	var info struct {
		Success bool `json:"success"`
		Data    struct {
			EnableWechat bool                `json:"enable_wechat_topup"`
			WechatMin    int64               `json:"wechat_min_topup"`
			PayMethods   []map[string]string `json:"pay_methods"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &info))
	require.True(t, info.Success)
	assert.True(t, info.Data.EnableWechat)
	assert.Equal(t, int64(5), info.Data.WechatMin)
	foundWechat := false
	for _, method := range info.Data.PayMethods {
		if method["type"] == model.PaymentMethodWechat {
			foundWechat = true
			assert.Equal(t, "5", method["min_topup"])
		}
	}
	assert.True(t, foundWechat)
}

func TestWechatPayDisabledHidesMethodAndRejectsNewOrders(t *testing.T) {
	setupWechatControllerTest(t)
	setting.WechatPayEnabled = false
	setting.WechatMinTopUp = 2
	require.True(t, isWechatWebhookEnabled())
	require.True(t, isWechatWebhookConfigured())
	require.False(t, isWechatTopUpEnabled())

	insertWechatControllerTestUser(t, 3231, 0)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/user/topup/info", nil)
	GetTopUpInfo(ctx)
	var info struct {
		Success bool `json:"success"`
		Data    struct {
			EnableWechat bool                `json:"enable_wechat_topup"`
			PayMethods   []map[string]string `json:"pay_methods"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &info))
	require.True(t, info.Success)
	assert.False(t, info.Data.EnableWechat)
	for _, method := range info.Data.PayMethods {
		assert.NotEqual(t, model.PaymentMethodWechat, method["type"])
	}

	clientCalled := false
	wechatClientProvider = func() *wechatv3.ClientV3 {
		clientCalled = true
		return nil
	}
	response, _ := callWechatPay(t, 3231, 2)
	assert.False(t, response.Success)
	assert.Equal(t, "Payment information has not been configured by administrator", response.MessageKey)
	assert.False(t, clientCalled)
	var count int64
	require.NoError(t, model.DB.Model(&model.TopUp{}).Where("user_id = ? AND payment_provider = ?", 3231, model.PaymentProviderWechat).Count(&count).Error)
	assert.Zero(t, count)
}

func TestWechatPayDisabledStillSettlesPayNotify(t *testing.T) {
	setupWechatControllerTest(t)
	setting.WechatPayEnabled = false
	platformKey, _, platformPublicPEM := generateWechatTestRSAKey(t)
	setting.WechatPayPublicKeyPEM = platformPublicPEM
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	insertWechatControllerTestUser(t, 3232, 0)
	insertWechatControllerTestTopUp(t, "wechat-disabled-notify", 3232, 2, 7.30, 730, common.TopUpStatusPending)
	req := buildWechatNotifyRequest(t, wechatNotifyRequestOptions{
		platformKey: platformKey, serial: testWechatPublicKeyID,
		eventType: "TRANSACTION.SUCCESS", originalType: "transaction",
		apiV3Key: testWechatAPIv3Key,
	}, payNotifyResource("wechat-disabled-notify", "4200000000000301", 730, "CNY"))
	rec := postWechatNotify(t, WechatPayNotify, req)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, common.TopUpStatusSuccess, model.GetTopUpByTradeNo("wechat-disabled-notify").Status)
	assert.Equal(t, 1000000, getUserQuotaInControllerTest(t, 3232))
}

func TestWechatPayDisabledStillRunsRefundReconcile(t *testing.T) {
	setupWechatControllerTest(t)
	setting.WechatPayEnabled = false
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 1
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })
	insertWechatControllerTestUser(t, 3233, 100)
	insertWechatControllerTestTopUp(t, "wechat-disabled-refund", 3233, 20, 20, 2000, common.TopUpStatusSuccess)
	_, _, err := model.ApplyTopUpRefund(3233, "wechat-disabled-refund")
	require.NoError(t, err)
	started, err := model.StartTopUpRefund("wechat-disabled-refund", false)
	require.NoError(t, err)
	require.Equal(t, 80, getUserQuotaInControllerTest(t, 3233))

	queried := false
	client, _, _, _ := newWechatMockClient(t, func(method, path, rawQuery string, body map[string]any) (int, any) {
		if method == http.MethodGet && path == "/v3/refund/domestic/refunds/"+started.RefundNo {
			queried = true
			return http.StatusOK, map[string]any{
				"refund_id": "5030000000000000000000000301", "out_refund_no": started.RefundNo,
				"out_trade_no": "wechat-disabled-refund", "status": "SUCCESS",
				"amount": map[string]any{"total": 2000, "refund": 2000, "currency": "CNY"},
			}
		}
		return http.StatusNotFound, map[string]any{"code": "RESOURCE_NOT_EXISTS", "message": "not found"}
	})
	wechatClientProvider = func() *wechatv3.ClientV3 { return client }
	runWechatReconcileOnce()
	assert.True(t, queried)
	assert.Equal(t, model.RefundStatusRefunded, model.GetTopUpByTradeNo("wechat-disabled-refund").RefundStatus)
	assert.Equal(t, 80, getUserQuotaInControllerTest(t, 3233))
}

func TestWechatRefundApprovalAcceptanceRetrySuccessAndPrecheck(t *testing.T) {
	setupWechatControllerTest(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 1
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })
	insertWechatControllerTestUser(t, 9001, 0)
	insertWechatControllerTestUser(t, 3101, 50)
	insertWechatControllerTestUser(t, 3102, 50)
	insertWechatControllerTestUser(t, 3103, 10)
	insertWechatControllerTestTopUp(t, "wechat-refund-approve", 3101, 50, 50, 5000, common.TopUpStatusSuccess)
	insertWechatControllerTestTopUp(t, "wechat-refund-no-client", 3102, 50, 50, 5000, common.TopUpStatusSuccess)
	insertWechatControllerTestTopUp(t, "wechat-refund-force", 3103, 50, 50, 5000, common.TopUpStatusSuccess)

	var mutex sync.Mutex
	refundBodies := make([]map[string]any, 0)
	refundPaths := make([]string, 0)
	queryMode := "not_found"
	handler := func(method, path, rawQuery string, body map[string]any) (int, any) {
		mutex.Lock()
		defer mutex.Unlock()
		switch {
		case method == http.MethodPost && path == "/v3/refund/domestic/refunds":
			copied := map[string]any{}
			for k, v := range body {
				copied[k] = v
			}
			refundBodies = append(refundBodies, copied)
			refundPaths = append(refundPaths, path)
			outRefundNo, _ := body["out_refund_no"].(string)
			outTradeNo, _ := body["out_trade_no"].(string)
			return http.StatusOK, map[string]any{
				"refund_id": "5030000000000000000000000101", "out_refund_no": outRefundNo,
				"out_trade_no": outTradeNo, "transaction_id": "4200000000000301",
				"status": "PROCESSING",
				"amount": map[string]any{"total": 5000, "refund": 5000, "currency": "CNY"},
			}
		case method == http.MethodGet && strings.HasPrefix(path, "/v3/refund/domestic/refunds/"):
			if queryMode == "success" {
				outRefundNo := strings.TrimPrefix(path, "/v3/refund/domestic/refunds/")
				return http.StatusOK, map[string]any{
					"refund_id": "5030000000000000000000000101", "out_refund_no": outRefundNo,
					"out_trade_no": "wechat-refund-approve", "transaction_id": "4200000000000301",
					"status": "SUCCESS",
					"amount": map[string]any{"total": 5000, "refund": 5000, "currency": "CNY"},
				}
			}
			return http.StatusNotFound, map[string]any{"code": "RESOURCE_NOT_EXISTS", "message": "not found"}
		default:
			return http.StatusNotFound, map[string]any{"code": "RESOURCE_NOT_EXISTS", "message": "not found"}
		}
	}
	client, server, _, _ := newWechatMockClient(t, handler)
	wechatClientProvider = func() *wechatv3.ClientV3 { return client }

	response := callApplyAlipayRefund(t, 3101, "wechat-refund-approve")
	require.True(t, response.Success)
	assert.Equal(t, model.RefundStatusPending, model.GetTopUpByTradeNo("wechat-refund-approve").RefundStatus)
	wechatRefundNotifies.Wait()

	response = callApproveAlipayRefund(t, "wechat-refund-approve", false)
	require.True(t, response.Success)
	assert.Equal(t, "Refund is processing. Please retry later.", response.MessageKey)
	assert.Equal(t, "refunding", response.Data["refund_status"])
	assert.EqualValues(t, 50, response.Data["refund_quota"])
	topUp := model.GetTopUpByTradeNo("wechat-refund-approve")
	assert.Equal(t, model.RefundStatusRefunding, topUp.RefundStatus)
	assert.NotEmpty(t, topUp.RefundNo)
	assert.Equal(t, 0, getUserQuotaInControllerTest(t, 3101))
	refundNo := topUp.RefundNo
	require.Len(t, refundBodies, 1)
	assert.Equal(t, "wechat-refund-approve", refundBodies[0]["out_trade_no"])
	assert.Equal(t, refundNo, refundBodies[0]["out_refund_no"])
	assert.Equal(t, testWechatRefundNotifyURL, refundBodies[0]["notify_url"])
	amount := refundBodies[0]["amount"].(map[string]any)
	assert.EqualValues(t, 5000, amount["refund"])
	assert.EqualValues(t, 5000, amount["total"])
	assert.Equal(t, "CNY", amount["currency"])
	assert.NotContains(t, refundBodies[0], "transaction_id")

	// 结果不明时保持 refunding；重试必须复用同一个 out_refund_no。
	response = callApproveAlipayRefund(t, "wechat-refund-approve", false)
	require.True(t, response.Success)
	assert.Equal(t, "Refund is processing. Please retry later.", response.MessageKey)
	assert.Len(t, refundBodies, 2)
	assert.Equal(t, refundNo, refundBodies[1]["out_refund_no"])

	// 主动查询确认 SUCCESS 后才标记已退款。
	mutex.Lock()
	queryMode = "success"
	mutex.Unlock()
	response = callApproveAlipayRefund(t, "wechat-refund-approve", false)
	require.True(t, response.Success)
	assert.Equal(t, "Refund completed", response.MessageKey)
	assert.Equal(t, "refunded", response.Data["refund_status"])
	topUp = model.GetTopUpByTradeNo("wechat-refund-approve")
	assert.Equal(t, model.RefundStatusRefunded, topUp.RefundStatus)
	assert.NotZero(t, topUp.RefundTime)
	assert.Equal(t, refundNo, topUp.RefundNo)
	assert.Equal(t, 0, getUserQuotaInControllerTest(t, 3101))
	refundCallsAfterSuccess := len(refundBodies)

	response = callApproveAlipayRefund(t, "wechat-refund-approve", false)
	require.True(t, response.Success)
	assert.Equal(t, "Order has already been refunded", response.MessageKey)
	assert.Equal(t, true, response.Data["already_refunded"])
	assert.Len(t, refundBodies, refundCallsAfterSuccess)

	// 审批前必须检查微信客户端，客户端未配置时不能扣减额度。
	require.NoError(t, model.DB.Model(&model.TopUp{}).Where("trade_no = ?", "wechat-refund-no-client").
		Update("refund_status", model.RefundStatusPending).Error)
	wechatClientProvider = func() *wechatv3.ClientV3 { return nil }
	response = callApproveAlipayRefund(t, "wechat-refund-no-client", false)
	require.False(t, response.Success)
	assert.Equal(t, "WeChat Pay client is not configured", response.MessageKey)
	assert.Equal(t, 50, getUserQuotaInControllerTest(t, 3102))
	assert.Equal(t, model.RefundStatusPending, model.GetTopUpByTradeNo("wechat-refund-no-client").RefundStatus)
	wechatClientProvider = func() *wechatv3.ClientV3 { return client }

	// 强制退款允许余额不足，但仍扣减全额且检查客户端。
	require.NoError(t, model.DB.Model(&model.TopUp{}).Where("trade_no = ?", "wechat-refund-force").
		Update("refund_status", model.RefundStatusPending).Error)
	response = callApproveAlipayRefund(t, "wechat-refund-force", true)
	require.True(t, response.Success)
	assert.Equal(t, "refunding", response.Data["refund_status"])
	assert.Equal(t, -40, getUserQuotaInControllerTest(t, 3103))
	_ = server
}

func TestWechatRefundExplicitRefusalRestoresQuotaAndNewAttemptUsesNewRefundNo(t *testing.T) {
	setupWechatControllerTest(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 1
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })
	insertWechatControllerTestUser(t, 3111, 50)
	insertWechatControllerTestTopUp(t, "wechat-refund-refused", 3111, 50, 50, 5000, common.TopUpStatusSuccess)

	var mutex sync.Mutex
	applyStatus := http.StatusBadRequest
	applyBody := map[string]any{"code": "NOT_ENOUGH", "message": "insufficient balance"}
	refundNos := make([]string, 0)
	handler := func(method, path, rawQuery string, body map[string]any) (int, any) {
		mutex.Lock()
		defer mutex.Unlock()
		if method == http.MethodPost && path == "/v3/refund/domestic/refunds" {
			outRefundNo, _ := body["out_refund_no"].(string)
			refundNos = append(refundNos, outRefundNo)
			if applyStatus != http.StatusOK {
				return applyStatus, applyBody
			}
			outTradeNo, _ := body["out_trade_no"].(string)
			return http.StatusOK, map[string]any{
				"refund_id": "5030000000000000000000000102", "out_refund_no": outRefundNo,
				"out_trade_no": outTradeNo, "status": "PROCESSING",
				"amount": map[string]any{"total": 5000, "refund": 5000, "currency": "CNY"},
			}
		}
		return http.StatusNotFound, map[string]any{"code": "RESOURCE_NOT_EXISTS", "message": "not found"}
	}
	client, _, _, _ := newWechatMockClient(t, handler)
	wechatClientProvider = func() *wechatv3.ClientV3 { return client }

	response := callApplyAlipayRefund(t, 3111, "wechat-refund-refused")
	require.True(t, response.Success)
	response = callApproveAlipayRefund(t, "wechat-refund-refused", false)
	require.False(t, response.Success)
	assert.Equal(t, "WeChat refund failed: {{reason}}; user quota has been restored", response.MessageKey)
	assert.Equal(t, "NOT_ENOUGH: insufficient balance", response.MessageParams["reason"])
	assert.Equal(t, 50, getUserQuotaInControllerTest(t, 3111))
	first := model.GetTopUpByTradeNo("wechat-refund-refused")
	assert.Equal(t, model.RefundStatusRejected, first.RefundStatus)
	assert.Contains(t, first.RefundFailReason, "NOT_ENOUGH")
	firstRefundNo := first.RefundNo
	assert.NotEmpty(t, firstRefundNo)
	wechatRefundNotifies.Wait()

	// 失败后可重新申请，新一次尝试生成新的 out_refund_no。
	response = callApplyAlipayRefund(t, 3111, "wechat-refund-refused")
	require.True(t, response.Success)
	assert.Equal(t, model.RefundStatusPending, model.GetTopUpByTradeNo("wechat-refund-refused").RefundStatus)
	mutex.Lock()
	applyStatus = http.StatusOK
	applyBody = nil
	mutex.Unlock()
	response = callApproveAlipayRefund(t, "wechat-refund-refused", false)
	require.True(t, response.Success)
	assert.Equal(t, "refunding", response.Data["refund_status"])
	second := model.GetTopUpByTradeNo("wechat-refund-refused")
	assert.Equal(t, model.RefundStatusRefunding, second.RefundStatus)
	assert.NotEqual(t, firstRefundNo, second.RefundNo)
	assert.Equal(t, 0, getUserQuotaInControllerTest(t, 3111))
	require.GreaterOrEqual(t, len(refundNos), 2)
	assert.Equal(t, firstRefundNo, refundNos[0])
	assert.Equal(t, second.RefundNo, refundNos[len(refundNos)-1])
	wechatRefundNotifies.Wait()
}

func TestWechatRefundAbnormalKeepsQuotaAndClosedRestores(t *testing.T) {
	setupWechatControllerTest(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 1
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })
	insertWechatControllerTestUser(t, 3121, 50)
	insertWechatControllerTestTopUp(t, "wechat-refund-abnormal", 3121, 50, 50, 5000, common.TopUpStatusSuccess)

	var mutex sync.Mutex
	queryStatus := "ABNORMAL"
	handler := func(method, path, rawQuery string, body map[string]any) (int, any) {
		mutex.Lock()
		defer mutex.Unlock()
		switch {
		case method == http.MethodPost && path == "/v3/refund/domestic/refunds":
			outRefundNo, _ := body["out_refund_no"].(string)
			outTradeNo, _ := body["out_trade_no"].(string)
			return http.StatusOK, map[string]any{
				"refund_id": "5030000000000000000000000103", "out_refund_no": outRefundNo,
				"out_trade_no": outTradeNo, "status": "PROCESSING",
				"amount": map[string]any{"total": 5000, "refund": 5000, "currency": "CNY"},
			}
		case method == http.MethodGet && strings.HasPrefix(path, "/v3/refund/domestic/refunds/"):
			outRefundNo := strings.TrimPrefix(path, "/v3/refund/domestic/refunds/")
			return http.StatusOK, map[string]any{
				"refund_id": "5030000000000000000000000103", "out_refund_no": outRefundNo,
				"out_trade_no": "wechat-refund-abnormal", "status": queryStatus,
				"amount": map[string]any{"total": 5000, "refund": 5000, "currency": "CNY"},
			}
		default:
			return http.StatusNotFound, map[string]any{"code": "RESOURCE_NOT_EXISTS", "message": "not found"}
		}
	}
	client, _, _, _ := newWechatMockClient(t, handler)
	wechatClientProvider = func() *wechatv3.ClientV3 { return client }

	response := callApplyAlipayRefund(t, 3121, "wechat-refund-abnormal")
	require.True(t, response.Success)
	response = callApproveAlipayRefund(t, "wechat-refund-abnormal", false)
	require.True(t, response.Success)
	assert.Equal(t, "refunding", response.Data["refund_status"])
	topUp := model.GetTopUpByTradeNo("wechat-refund-abnormal")
	assert.Equal(t, model.RefundStatusRefunding, topUp.RefundStatus)
	assert.Contains(t, topUp.RefundFailReason, "ABNORMAL")
	assert.Equal(t, 0, getUserQuotaInControllerTest(t, 3121))
	assert.EqualValues(t, 1, countAuditAction(t, "user.topup_refund_abnormal"))

	// 重复 ABNORMAL 不应重复通知或改变状态。
	response = callApproveAlipayRefund(t, "wechat-refund-abnormal", false)
	require.True(t, response.Success)
	assert.EqualValues(t, 1, countAuditAction(t, "user.topup_refund_abnormal"))

	// 只有 CLOSED 终态才恢复额度并进入 rejected。
	mutex.Lock()
	queryStatus = "CLOSED"
	mutex.Unlock()
	response = callApproveAlipayRefund(t, "wechat-refund-abnormal", false)
	require.False(t, response.Success)
	assert.Equal(t, "WeChat refund failed: {{reason}}; user quota has been restored", response.MessageKey)
	assert.Contains(t, fmt.Sprint(response.MessageParams["reason"]), "CLOSED")
	assert.Equal(t, 50, getUserQuotaInControllerTest(t, 3121))
	topUp = model.GetTopUpByTradeNo("wechat-refund-abnormal")
	assert.Equal(t, model.RefundStatusRejected, topUp.RefundStatus)
	assert.Contains(t, topUp.RefundFailReason, "CLOSED")
	assert.EqualValues(t, 1, countAuditAction(t, "user.topup_refund_failed"))
	wechatRefundNotifies.Wait()

	reapply := callApplyAlipayRefund(t, 3121, "wechat-refund-abnormal")
	require.True(t, reapply.Success)
	assert.Equal(t, model.RefundStatusPending, model.GetTopUpByTradeNo("wechat-refund-abnormal").RefundStatus)
	wechatRefundNotifies.Wait()
}

func setupWechatRefundNotifyOrder(t *testing.T, userID int, quota int, tradeNo string, amount int64, fen int64, txID string) *model.TopUp {
	t.Helper()
	insertWechatControllerTestUser(t, userID, quota)
	topUp := insertWechatControllerTestTopUp(t, tradeNo, userID, amount, float64(amount), fen, common.TopUpStatusSuccess)
	require.NoError(t, model.DB.Model(&model.TopUp{}).Where("id = ?", topUp.Id).
		Updates(map[string]any{"provider_trade_no": txID, "complete_time": time.Now().Unix()}).Error)
	_, _, err := model.ApplyTopUpRefund(userID, tradeNo)
	require.NoError(t, err)
	_, err = model.StartTopUpRefund(tradeNo, false)
	require.NoError(t, err)
	return model.GetTopUpByTradeNo(tradeNo)
}

func TestWechatRefundNotifyVerificationAndStateMachine(t *testing.T) {
	setupWechatControllerTest(t)
	// 关闭开关后已有订单的退款回调仍须正常处理。
	setting.WechatPayEnabled = false
	platformKey, _, platformPublicPEM := generateWechatTestRSAKey(t)
	setting.WechatPayPublicKeyPEM = platformPublicPEM
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 1
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	topUp := setupWechatRefundNotifyOrder(t, 3131, 100, "wechat-refund-notify-success", 50, 5000, "4200000000000401")
	require.Equal(t, model.RefundStatusRefunding, topUp.RefundStatus)
	require.Equal(t, 50, getUserQuotaInControllerTest(t, 3131))
	refundNo := topUp.RefundNo

	baseOpts := func(eventType, originalType string, timestamp int64, serial string, corrupt, badSig bool) wechatNotifyRequestOptions {
		return wechatNotifyRequestOptions{
			platformKey: platformKey, serial: serial, eventType: eventType, originalType: originalType,
			apiV3Key: testWechatAPIv3Key, timestamp: timestamp, corruptCiphertext: corrupt, badSignature: badSig,
		}
	}
	validResource := refundNotifyResource(topUp.TradeNo, refundNo, "4200000000000401", "SUCCESS", 5000, 5000, "CNY")
	validReq := func() *http.Request {
		return buildWechatNotifyRequest(t, baseOpts("REFUND.SUCCESS", "refund", 0, testWechatPublicKeyID, false, false), validResource)
	}

	failureCases := []struct {
		name    string
		request func() *http.Request
	}{
		{"bad signature", func() *http.Request {
			return buildWechatNotifyRequest(t, baseOpts("REFUND.SUCCESS", "refund", 0, testWechatPublicKeyID, false, true), validResource)
		}},
		{"stale timestamp", func() *http.Request {
			return buildWechatNotifyRequest(t, baseOpts("REFUND.SUCCESS", "refund", time.Now().Add(-10*time.Minute).Unix(), testWechatPublicKeyID, false, false), validResource)
		}},
		{"serial mismatch", func() *http.Request {
			return buildWechatNotifyRequest(t, baseOpts("REFUND.SUCCESS", "refund", 0, "PUB_KEY_ID_OTHER", false, false), validResource)
		}},
		{"decrypt failed", func() *http.Request {
			return buildWechatNotifyRequest(t, baseOpts("REFUND.SUCCESS", "refund", 0, testWechatPublicKeyID, true, false), validResource)
		}},
		{"event status mismatch", func() *http.Request {
			return buildWechatNotifyRequest(t, baseOpts("REFUND.CLOSED", "refund", 0, testWechatPublicKeyID, false, false), validResource)
		}},
		{"unknown order", func() *http.Request {
			resource := refundNotifyResource("wechat-refund-unknown", refundNo, "4200000000000401", "SUCCESS", 5000, 5000, "CNY")
			return buildWechatNotifyRequest(t, baseOpts("REFUND.SUCCESS", "refund", 0, testWechatPublicKeyID, false, false), resource)
		}},
	}
	for _, tc := range failureCases {
		t.Run(tc.name, func(t *testing.T) {
			rec := postWechatNotify(t, WechatRefundNotify, tc.request())
			assert.GreaterOrEqual(t, rec.Code, 400)
			updated := model.GetTopUpByTradeNo(topUp.TradeNo)
			assert.Equal(t, model.RefundStatusRefunding, updated.RefundStatus)
			assert.Equal(t, 50, getUserQuotaInControllerTest(t, 3131))
			assert.Zero(t, updated.RefundTime)
		})
	}

	mutations := []struct {
		name   string
		mutate func(map[string]any)
	}{
		{"mchid mismatch", func(r map[string]any) { r["mchid"] = "1900000999" }},
		{"out_trade_no mismatch", func(r map[string]any) { r["out_trade_no"] = "other-order" }},
		{"out_refund_no mismatch", func(r map[string]any) { r["out_refund_no"] = "other-refund" }},
		{"transaction mismatch", func(r map[string]any) { r["transaction_id"] = "4200000099999999" }},
		{"total mismatch", func(r map[string]any) { r["amount"].(map[string]any)["total"] = 5001 }},
		{"refund mismatch", func(r map[string]any) { r["amount"].(map[string]any)["refund"] = 4999 }},
		{"currency mismatch", func(r map[string]any) { r["amount"].(map[string]any)["currency"] = "USD" }},
	}
	for _, tc := range mutations {
		t.Run(tc.name, func(t *testing.T) {
			resource := refundNotifyResource(topUp.TradeNo, refundNo, "4200000000000401", "SUCCESS", 5000, 5000, "CNY")
			tc.mutate(resource)
			req := buildWechatNotifyRequest(t, baseOpts("REFUND.SUCCESS", "refund", 0, testWechatPublicKeyID, false, false), resource)
			rec := postWechatNotify(t, WechatRefundNotify, req)
			assert.GreaterOrEqual(t, rec.Code, 400)
			assert.Equal(t, model.RefundStatusRefunding, model.GetTopUpByTradeNo(topUp.TradeNo).RefundStatus)
			assert.Equal(t, 50, getUserQuotaInControllerTest(t, 3131))
		})
	}

	rec := postWechatNotify(t, WechatRefundNotify, validReq())
	assert.Equal(t, http.StatusOK, rec.Code)
	refunded := model.GetTopUpByTradeNo(topUp.TradeNo)
	assert.Equal(t, model.RefundStatusRefunded, refunded.RefundStatus)
	assert.NotZero(t, refunded.RefundTime)
	assert.Equal(t, 50, getUserQuotaInControllerTest(t, 3131))

	// 重复 SUCCESS 通知幂等。
	rec = postWechatNotify(t, WechatRefundNotify, validReq())
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, 50, getUserQuotaInControllerTest(t, 3131))

	// ABNORMAL 不恢复额度，CLOSED 恢复一次并允许重新申请；退款通知缺少 currency 仍按官方文档接受。
	second := setupWechatRefundNotifyOrder(t, 3132, 100, "wechat-refund-notify-abnormal", 30, 3000, "4200000000000402")
	require.Equal(t, 70, getUserQuotaInControllerTest(t, 3132))
	abnormalResource := refundNotifyResource(second.TradeNo, second.RefundNo, "", "ABNORMAL", 3000, 3000, "")
	delete(abnormalResource, "transaction_id")
	abnormalReq := buildWechatNotifyRequest(t, baseOpts("REFUND.ABNORMAL", "refund", 0, testWechatPublicKeyID, false, false), abnormalResource)
	rec = postWechatNotify(t, WechatRefundNotify, abnormalReq)
	assert.Equal(t, http.StatusOK, rec.Code)
	updatedSecond := model.GetTopUpByTradeNo(second.TradeNo)
	assert.Equal(t, model.RefundStatusRefunding, updatedSecond.RefundStatus)
	assert.Contains(t, updatedSecond.RefundFailReason, "ABNORMAL")
	assert.Equal(t, 70, getUserQuotaInControllerTest(t, 3132))
	abnormalCount := countAuditAction(t, "user.topup_refund_abnormal")
	assert.EqualValues(t, 1, abnormalCount)

	duplicateAbnormal := buildWechatNotifyRequest(t, baseOpts("REFUND.ABNORMAL", "refund", 0, testWechatPublicKeyID, false, false), abnormalResource)
	rec = postWechatNotify(t, WechatRefundNotify, duplicateAbnormal)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.EqualValues(t, abnormalCount, countAuditAction(t, "user.topup_refund_abnormal"))

	closedResource := refundNotifyResource(second.TradeNo, second.RefundNo, "4200000000000402", "CLOSED", 3000, 3000, "CNY")
	closedReq := buildWechatNotifyRequest(t, baseOpts("REFUND.CLOSED", "refund", 0, testWechatPublicKeyID, false, false), closedResource)
	rec = postWechatNotify(t, WechatRefundNotify, closedReq)
	assert.Equal(t, http.StatusOK, rec.Code)
	closedTopUp := model.GetTopUpByTradeNo(second.TradeNo)
	assert.Equal(t, model.RefundStatusRejected, closedTopUp.RefundStatus)
	assert.Contains(t, closedTopUp.RefundFailReason, "CLOSED")
	assert.Equal(t, 100, getUserQuotaInControllerTest(t, 3132))
	failedCount := countAuditAction(t, "user.topup_refund_failed")
	assert.EqualValues(t, 1, failedCount)

	duplicateClosed := buildWechatNotifyRequest(t, baseOpts("REFUND.CLOSED", "refund", 0, testWechatPublicKeyID, false, false), closedResource)
	rec = postWechatNotify(t, WechatRefundNotify, duplicateClosed)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.EqualValues(t, failedCount, countAuditAction(t, "user.topup_refund_failed"))
	assert.Equal(t, 100, getUserQuotaInControllerTest(t, 3132))
	reapply := callApplyAlipayRefund(t, 3132, second.TradeNo)
	require.True(t, reapply.Success)
	wechatRefundNotifies.Wait()
}

func TestWechatRefundPollIntervalBackoffAndJitter(t *testing.T) {
	fast := wechatRefundPollInterval(0, "trade-a")
	assert.GreaterOrEqual(t, fast, wechatRefundFastPollInterval*9/10)
	assert.LessOrEqual(t, fast, wechatRefundFastPollInterval*11/10)
	slow := wechatRefundPollInterval(10*time.Minute, "trade-a")
	assert.GreaterOrEqual(t, slow, 9*time.Minute)
	assert.LessOrEqual(t, slow, 11*time.Minute)
	slowMax := wechatRefundPollInterval(2*time.Hour, "trade-a")
	assert.GreaterOrEqual(t, slowMax, wechatRefundSlowPollMax*9/10)
	assert.LessOrEqual(t, slowMax, wechatRefundSlowPollMax*11/10)
	assert.Equal(t, fast, wechatRefundPollInterval(0, "trade-a"))
}

func TestWechatReconcilePendingTimeoutLateAndQueryThrottle(t *testing.T) {
	setupWechatControllerTest(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })
	insertWechatControllerTestUser(t, 3201, 0)
	insertWechatControllerTestUser(t, 3202, 0)
	insertWechatControllerTestTopUp(t, "wechat-rec-paid", 3201, 2, 7.30, 730, common.TopUpStatusPending)
	insertWechatControllerTestTopUp(t, "wechat-rec-timeout", 3201, 1, 1, 100, common.TopUpStatusPending)
	insertWechatControllerTestTopUp(t, "wechat-rec-late", 3202, 1, 1, 100, common.TopUpStatusPending)
	require.NoError(t, model.UpdatePendingTopUpStatus("wechat-rec-late", model.PaymentProviderWechat, common.TopUpStatusExpired))
	require.NoError(t, model.DB.Model(&model.TopUp{}).Where("trade_no = ?", "wechat-rec-paid").
		Update("create_time", time.Now().Add(-2*time.Minute).Unix()).Error)
	require.NoError(t, model.DB.Model(&model.TopUp{}).Where("trade_no = ?", "wechat-rec-timeout").
		Update("create_time", time.Now().Add(-20*time.Minute).Unix()).Error)
	require.NoError(t, model.DB.Model(&model.TopUp{}).Where("trade_no = ?", "wechat-rec-late").
		Update("create_time", time.Now().Add(-16*time.Minute).Unix()).Error)

	var mutex sync.Mutex
	queryCounts := map[string]int{}
	closeCalls := 0
	handler := func(method, path, rawQuery string, body map[string]any) (int, any) {
		mutex.Lock()
		defer mutex.Unlock()
		switch {
		case method == http.MethodGet && strings.HasPrefix(path, "/v3/pay/transactions/out-trade-no/"):
			tradeNo := strings.TrimPrefix(path, "/v3/pay/transactions/out-trade-no/")
			queryCounts[tradeNo]++
			if tradeNo == "wechat-rec-timeout" {
				return http.StatusOK, map[string]any{
					"appid": testWechatAppID, "mchid": testWechatMchID,
					"out_trade_no": tradeNo, "transaction_id": "", "trade_type": "NATIVE", "trade_state": "NOTPAY",
				}
			}
			fen := 730
			if tradeNo == "wechat-rec-late" {
				fen = 100
			}
			return http.StatusOK, map[string]any{
				"appid": testWechatAppID, "mchid": testWechatMchID,
				"out_trade_no": tradeNo, "transaction_id": "tx-" + tradeNo,
				"trade_type": "NATIVE", "trade_state": "SUCCESS",
				"amount": map[string]any{"total": fen, "payer_total": fen, "currency": "CNY", "payer_currency": "CNY"},
			}
		case method == http.MethodPost && strings.HasSuffix(path, "/close"):
			closeCalls++
			return http.StatusNoContent, nil
		default:
			return http.StatusNotFound, map[string]any{"code": "RESOURCE_NOT_EXISTS", "message": "not found"}
		}
	}
	client, _, _, _ := newWechatMockClient(t, handler)
	wechatClientProvider = func() *wechatv3.ClientV3 { return client }

	runWechatReconcileOnce()
	assert.Equal(t, common.TopUpStatusSuccess, model.GetTopUpByTradeNo("wechat-rec-paid").Status)
	assert.Equal(t, common.TopUpStatusExpired, model.GetTopUpByTradeNo("wechat-rec-timeout").Status)
	assert.Equal(t, common.TopUpStatusSuccess, model.GetTopUpByTradeNo("wechat-rec-late").Status)
	assert.Equal(t, 1, closeCalls)
	assert.Equal(t, 1000000, getUserQuotaInControllerTest(t, 3201))
	assert.Equal(t, 500000, getUserQuotaInControllerTest(t, 3202))
	assert.Equal(t, 1, queryCounts["wechat-rec-paid"])
	assert.Equal(t, 1, queryCounts["wechat-rec-timeout"])
	assert.Equal(t, 1, queryCounts["wechat-rec-late"])

	runWechatReconcileOnce()
	assert.Equal(t, 1000000, getUserQuotaInControllerTest(t, 3201))
	assert.Equal(t, 500000, getUserQuotaInControllerTest(t, 3202))
	assert.Equal(t, 1, queryCounts["wechat-rec-paid"])
}

func TestWechatReconcileRefundingQueriesAndBackoff(t *testing.T) {
	setupWechatControllerTest(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 1
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })
	insertWechatControllerTestUser(t, 3211, 100)
	insertWechatControllerTestUser(t, 3212, 100)
	insertWechatControllerTestUser(t, 3213, 100)
	insertWechatControllerTestTopUp(t, "wechat-rec-refund-a", 3211, 20, 20, 2000, common.TopUpStatusSuccess)
	insertWechatControllerTestTopUp(t, "wechat-rec-refund-b", 3212, 30, 30, 3000, common.TopUpStatusSuccess)
	insertWechatControllerTestTopUp(t, "wechat-rec-refund-c", 3213, 10, 10, 1000, common.TopUpStatusSuccess)
	_, _, err := model.ApplyTopUpRefund(3211, "wechat-rec-refund-a")
	require.NoError(t, err)
	startA, err := model.StartTopUpRefund("wechat-rec-refund-a", false)
	require.NoError(t, err)
	_, _, err = model.ApplyTopUpRefund(3212, "wechat-rec-refund-b")
	require.NoError(t, err)
	startB, err := model.StartTopUpRefund("wechat-rec-refund-b", false)
	require.NoError(t, err)
	_, _, err = model.ApplyTopUpRefund(3213, "wechat-rec-refund-c")
	require.NoError(t, err)
	startC, err := model.StartTopUpRefund("wechat-rec-refund-c", false)
	require.NoError(t, err)

	var mutex sync.Mutex
	refundQueryCounts := map[string]int{}
	handler := func(method, path, rawQuery string, body map[string]any) (int, any) {
		mutex.Lock()
		defer mutex.Unlock()
		if method == http.MethodGet && strings.HasPrefix(path, "/v3/refund/domestic/refunds/") {
			refundNo := strings.TrimPrefix(path, "/v3/refund/domestic/refunds/")
			refundQueryCounts[refundNo]++
			status := "ABNORMAL"
			total := 1000
			tradeNo := "wechat-rec-refund-c"
			if refundNo == startA.RefundNo {
				status, total, tradeNo = "SUCCESS", 2000, "wechat-rec-refund-a"
			} else if refundNo == startB.RefundNo {
				status, total, tradeNo = "CLOSED", 3000, "wechat-rec-refund-b"
			}
			return http.StatusOK, map[string]any{
				"refund_id": "5030000000000000000000000201", "out_refund_no": refundNo,
				"out_trade_no": tradeNo, "status": status,
				"amount": map[string]any{"total": total, "refund": total, "currency": "CNY"},
			}
		}
		return http.StatusNotFound, map[string]any{"code": "RESOURCE_NOT_EXISTS", "message": "not found"}
	}
	client, _, _, _ := newWechatMockClient(t, handler)
	wechatClientProvider = func() *wechatv3.ClientV3 { return client }

	runWechatReconcileOnce()
	assert.Equal(t, common.TopUpStatusSuccess, model.GetTopUpByTradeNo("wechat-rec-refund-a").Status)
	assert.Equal(t, model.RefundStatusRefunded, model.GetTopUpByTradeNo("wechat-rec-refund-a").RefundStatus)
	assert.Equal(t, 80, getUserQuotaInControllerTest(t, 3211))
	assert.Equal(t, model.RefundStatusRejected, model.GetTopUpByTradeNo("wechat-rec-refund-b").RefundStatus)
	assert.Contains(t, model.GetTopUpByTradeNo("wechat-rec-refund-b").RefundFailReason, "CLOSED")
	assert.Equal(t, 100, getUserQuotaInControllerTest(t, 3212))
	assert.Equal(t, model.RefundStatusRefunding, model.GetTopUpByTradeNo("wechat-rec-refund-c").RefundStatus)
	assert.Contains(t, model.GetTopUpByTradeNo("wechat-rec-refund-c").RefundFailReason, "ABNORMAL")
	assert.Equal(t, 90, getUserQuotaInControllerTest(t, 3213))
	assert.Equal(t, 1, refundQueryCounts[startA.RefundNo])
	assert.Equal(t, 1, refundQueryCounts[startB.RefundNo])
	assert.Equal(t, 1, refundQueryCounts[startC.RefundNo])
	assert.EqualValues(t, 1, countAuditAction(t, "user.topup_refund_abnormal"))
	assert.EqualValues(t, 1, countAuditAction(t, "user.topup_refund_failed"))
	wechatRefundNotifies.Wait()

	// 1 分钟内再次对账不应重新查询处理中的退款单，ABNORMAL 不会被自动恢复额度。
	runWechatReconcileOnce()
	assert.Equal(t, 1, refundQueryCounts[startC.RefundNo])
	assert.Equal(t, 90, getUserQuotaInControllerTest(t, 3213))
}

func TestWechatRefundNotificationsTranslate(t *testing.T) {
	setupRefundNotificationTest(t)

	var mutex sync.Mutex
	notifications := map[string][]struct {
		Title   string
		Content string
	}{}
	webhookServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Title   string `json:"title"`
			Content string `json:"content"`
		}
		if err := common.DecodeJson(r.Body, &payload); err == nil {
			mutex.Lock()
			notifications[r.URL.Path] = append(notifications[r.URL.Path], struct {
				Title   string
				Content string
			}{payload.Title, payload.Content})
			mutex.Unlock()
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer webhookServer.Close()
	insertRefundNotificationAdmin(t, 831, "wechat-admin-zh", "zhCN", webhookServer.URL+"/zh")
	insertRefundNotificationAdmin(t, 832, "wechat-admin-en", "en", webhookServer.URL+"/en")
	insertAlipayRefundControllerUser(t, 627, 50, common.RoleCommonUser, "wechat-notify-user")
	insertWechatControllerTestTopUp(t, "wechat-notify-request", 627, 50, 50, 5000, common.TopUpStatusSuccess)

	response := callApplyAlipayRefund(t, 627, "wechat-notify-request")
	require.True(t, response.Success)
	wechatRefundNotifies.Wait()

	mutex.Lock()
	zhList := append([]struct {
		Title   string
		Content string
	}{}, notifications["/zh"]...)
	enList := append([]struct {
		Title   string
		Content string
	}{}, notifications["/en"]...)
	mutex.Unlock()
	require.NotEmpty(t, zhList)
	assert.Equal(t, "新的微信支付退款申请", zhList[0].Title)
	assert.Contains(t, zhList[0].Content, "wechat-notify-request")
	assert.Contains(t, zhList[0].Content, "wechat-notify-user")
	require.NotEmpty(t, enList)
	assert.Equal(t, "New WeChat Pay refund request", enList[0].Title)
	assert.Contains(t, enList[0].Content, "wechat-notify-request")

	notifyWechatRefundAbnormal("wechat-notify-request", 627, 50, "WXR123", "ABNORMAL: test")
	notifyWechatRefundFailed("wechat-notify-request", 627, 50, "WXR123", "CLOSED: test")
	mutex.Lock()
	defer mutex.Unlock()
	require.NotEmpty(t, notifications["/zh"])
	foundAbnormal, foundFailed := false, false
	for _, item := range notifications["/zh"] {
		if item.Title == "微信支付退款异常" {
			foundAbnormal = true
			assert.Contains(t, item.Content, "WXR123")
		}
		if item.Title == "微信支付退款失败" {
			foundFailed = true
			assert.Contains(t, item.Content, "WXR123")
		}
	}
	assert.True(t, foundAbnormal)
	assert.True(t, foundFailed)
}

func TestWechatResumeTopUpFlow(t *testing.T) {
	setupWechatControllerTest(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 1
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })
	insertWechatControllerTestUser(t, 3301, 0)
	insertWechatControllerTestUser(t, 3302, 0)

	queryCalls := 0
	closeCalls := 0
	queryMode := "SUCCESS"
	queryErrStatus := http.StatusBadRequest
	closeStatus := http.StatusNoContent
	var closeResponse any
	handler := func(method, path, rawQuery string, body map[string]any) (int, any) {
		switch {
		case method == http.MethodGet && strings.HasPrefix(path, "/v3/pay/transactions/out-trade-no/"):
			queryCalls++
			tradeNo := strings.TrimPrefix(path, "/v3/pay/transactions/out-trade-no/")
			if queryMode == "ERROR" {
				return queryErrStatus, map[string]any{"code": "SYSTEM_ERROR", "message": "busy"}
			}
			if queryMode == "NOTPAY" {
				return http.StatusOK, map[string]any{
					"appid": testWechatAppID, "mchid": testWechatMchID,
					"out_trade_no": tradeNo, "transaction_id": "", "trade_type": "NATIVE", "trade_state": "NOTPAY",
				}
			}
			return http.StatusOK, map[string]any{
				"appid": testWechatAppID, "mchid": testWechatMchID,
				"out_trade_no": tradeNo, "transaction_id": "4200000000003301",
				"trade_type": "NATIVE", "trade_state": "SUCCESS",
				"amount": map[string]any{"total": 730, "payer_total": 730, "currency": "CNY", "payer_currency": "CNY"},
			}
		case method == http.MethodPost && strings.HasSuffix(path, "/close"):
			closeCalls++
			if closeStatus == http.StatusNoContent {
				return http.StatusNoContent, nil
			}
			return closeStatus, closeResponse
		default:
			return http.StatusNotFound, map[string]any{"code": "RESOURCE_NOT_EXISTS", "message": "not found"}
		}
	}
	client, _, _, _ := newWechatMockClient(t, handler)
	wechatClientProvider = func() *wechatv3.ClientV3 { return client }

	insertWechatControllerTestTopUp(t, "resume-wechat-ok", 3301, 2, 7.30, 730, common.TopUpStatusPending)
	require.NoError(t, model.DB.Model(&model.TopUp{}).Where("trade_no = ?", "resume-wechat-ok").
		Update("pay_url", "weixin://wxpay/bizpayurl?pr=resume").Error)
	response := callTopUpAction(t, ResumeTopUp, 3301, "/api/user/topup/resume", "resume-wechat-ok")
	require.True(t, response.Success, "%+v", response)
	assert.Equal(t, common.TopUpStatusPending, response.Data["status"])
	assert.Equal(t, model.PaymentMethodWechat, response.Data["payment_method"])
	assert.Equal(t, "weixin://wxpay/bizpayurl?pr=resume", response.Data["code_url"])
	assert.NotZero(t, response.Data["expires_at"])
	assert.Zero(t, queryCalls)

	response = callTopUpAction(t, ResumeTopUp, 3302, "/api/user/topup/resume", "resume-wechat-ok")
	assert.False(t, response.Success)
	assert.Equal(t, "Top-up order does not exist", response.MessageKey)

	insertWechatControllerTestTopUp(t, "resume-wechat-stripe", 3301, 2, 7.30, 730, common.TopUpStatusPending)
	require.NoError(t, model.DB.Model(&model.TopUp{}).Where("trade_no = ?", "resume-wechat-stripe").
		Update("payment_provider", model.PaymentProviderStripe).Error)
	response = callTopUpAction(t, ResumeTopUp, 3301, "/api/user/topup/resume", "resume-wechat-stripe")
	assert.False(t, response.Success)
	assert.Equal(t, "Only Alipay or WeChat Pay orders can be resumed", response.MessageKey)

	for _, status := range []string{common.TopUpStatusSuccess, common.TopUpStatusClosed, common.TopUpStatusExpired, common.TopUpStatusFailed} {
		tradeNo := "resume-wechat-terminal-" + status
		insertWechatControllerTestTopUp(t, tradeNo, 3301, 2, 7.30, 730, common.TopUpStatusPending)
		require.NoError(t, model.DB.Model(&model.TopUp{}).Where("trade_no = ?", tradeNo).Update("status", status).Error)
		response = callTopUpAction(t, ResumeTopUp, 3301, "/api/user/topup/resume", tradeNo)
		require.True(t, response.Success, "status=%s", status)
		assert.Equal(t, status, response.Data["status"])
	}
	assert.Zero(t, queryCalls)

	insertWechatControllerTestTopUp(t, "resume-wechat-no-link", 3301, 2, 7.30, 730, common.TopUpStatusPending)
	response = callTopUpAction(t, ResumeTopUp, 3301, "/api/user/topup/resume", "resume-wechat-no-link")
	assert.False(t, response.Success)
	assert.Equal(t, "Payment link is unavailable for this order. Please close it and create a new order.", response.MessageKey)

	// 已过本地有效期且渠道已支付：入账并返回 success。
	insertWechatControllerTestTopUp(t, "resume-wechat-paid", 3301, 2, 7.30, 730, common.TopUpStatusPending)
	require.NoError(t, model.DB.Model(&model.TopUp{}).Where("trade_no = ?", "resume-wechat-paid").
		Update("create_time", time.Now().Add(-20*time.Minute).Unix()).Error)
	queryMode = "SUCCESS"
	response = callTopUpAction(t, ResumeTopUp, 3301, "/api/user/topup/resume", "resume-wechat-paid")
	require.True(t, response.Success, "%+v", response)
	assert.Equal(t, common.TopUpStatusSuccess, response.Data["status"])
	settled := model.GetTopUpByTradeNo("resume-wechat-paid")
	assert.Equal(t, common.TopUpStatusSuccess, settled.Status)
	assert.Equal(t, "4200000000003301", settled.ProviderTradeNo)
	assert.Equal(t, 2, getUserQuotaInControllerTest(t, 3301))

	// 已过本地有效期且渠道未支付：关单后返回 expired。
	insertWechatControllerTestTopUp(t, "resume-wechat-unpaid", 3301, 2, 7.30, 730, common.TopUpStatusPending)
	require.NoError(t, model.DB.Model(&model.TopUp{}).Where("trade_no = ?", "resume-wechat-unpaid").
		Update("create_time", time.Now().Add(-20*time.Minute).Unix()).Error)
	queryMode = "NOTPAY"
	closeStatus = http.StatusNoContent
	response = callTopUpAction(t, ResumeTopUp, 3301, "/api/user/topup/resume", "resume-wechat-unpaid")
	require.True(t, response.Success, "%+v", response)
	assert.Equal(t, common.TopUpStatusExpired, response.Data["status"])
	assert.Equal(t, common.TopUpStatusExpired, model.GetTopUpByTradeNo("resume-wechat-unpaid").Status)
	assert.Equal(t, 2, getUserQuotaInControllerTest(t, 3301))
	assert.Equal(t, 1, closeCalls)

	// 查询失败时保留 pending 并返回可重试错误。
	insertWechatControllerTestTopUp(t, "resume-wechat-query-fail", 3301, 2, 7.30, 730, common.TopUpStatusPending)
	require.NoError(t, model.DB.Model(&model.TopUp{}).Where("trade_no = ?", "resume-wechat-query-fail").
		Update("create_time", time.Now().Add(-20*time.Minute).Unix()).Error)
	queryMode = "ERROR"
	response = callTopUpAction(t, ResumeTopUp, 3301, "/api/user/topup/resume", "resume-wechat-query-fail")
	assert.False(t, response.Success)
	assert.Equal(t, "Failed to query payment status. Please try again.", response.MessageKey)
	assert.Equal(t, common.TopUpStatusPending, model.GetTopUpByTradeNo("resume-wechat-query-fail").Status)
	assert.Equal(t, 2, getUserQuotaInControllerTest(t, 3301))

	// 渠道订单不存在时按现有逻辑视为已关闭并置为 expired。
	insertWechatControllerTestTopUp(t, "resume-wechat-close-missing", 3301, 2, 7.30, 730, common.TopUpStatusPending)
	require.NoError(t, model.DB.Model(&model.TopUp{}).Where("trade_no = ?", "resume-wechat-close-missing").
		Update("create_time", time.Now().Add(-20*time.Minute).Unix()).Error)
	queryMode = "NOTPAY"
	closeStatus = http.StatusBadRequest
	closeResponse = map[string]any{"code": "ORDER_NOT_EXIST", "message": "order not exist"}
	response = callTopUpAction(t, ResumeTopUp, 3301, "/api/user/topup/resume", "resume-wechat-close-missing")
	require.True(t, response.Success, "%+v", response)
	assert.Equal(t, common.TopUpStatusExpired, response.Data["status"])
	assert.Equal(t, common.TopUpStatusExpired, model.GetTopUpByTradeNo("resume-wechat-close-missing").Status)

	// 未支付订单关单失败时同样保留 pending 并返回可重试错误。
	insertWechatControllerTestTopUp(t, "resume-wechat-close-fail", 3301, 2, 7.30, 730, common.TopUpStatusPending)
	require.NoError(t, model.DB.Model(&model.TopUp{}).Where("trade_no = ?", "resume-wechat-close-fail").
		Update("create_time", time.Now().Add(-20*time.Minute).Unix()).Error)
	queryMode = "NOTPAY"
	closeStatus = http.StatusBadRequest
	closeResponse = map[string]any{"code": "SYSTEM_ERROR", "message": "busy"}
	beforeCloseCalls := closeCalls
	response = callTopUpAction(t, ResumeTopUp, 3301, "/api/user/topup/resume", "resume-wechat-close-fail")
	assert.False(t, response.Success)
	assert.Equal(t, "Failed to query payment status. Please try again.", response.MessageKey)
	assert.Equal(t, common.TopUpStatusPending, model.GetTopUpByTradeNo("resume-wechat-close-fail").Status)
	assert.Equal(t, beforeCloseCalls+1, closeCalls)
}

func TestWechatCloseTopUpFlow(t *testing.T) {
	setupWechatControllerTest(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 1
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })
	insertWechatControllerTestUser(t, 3311, 0)
	insertWechatControllerTestUser(t, 3312, 0)

	queryCalls := 0
	closeCalls := 0
	queryStatus := http.StatusOK
	queryResponse := map[string]any{}
	closeStatus := http.StatusNoContent
	var closeResponse any
	var closeHook func()
	var hookErr error
	handler := func(method, path, rawQuery string, body map[string]any) (int, any) {
		switch {
		case method == http.MethodPost && strings.HasSuffix(path, "/close"):
			closeCalls++
			if closeHook != nil {
				closeHook()
			}
			if closeStatus == http.StatusNoContent {
				return http.StatusNoContent, nil
			}
			return closeStatus, closeResponse
		case method == http.MethodGet && strings.HasPrefix(path, "/v3/pay/transactions/out-trade-no/"):
			queryCalls++
			return queryStatus, queryResponse
		default:
			return http.StatusNotFound, map[string]any{"code": "RESOURCE_NOT_EXISTS", "message": "not found"}
		}
	}
	client, _, _, _ := newWechatMockClient(t, handler)
	wechatClientProvider = func() *wechatv3.ClientV3 { return client }

	insertWechatControllerTestTopUp(t, "close-wechat-ok", 3311, 2, 7.30, 730, common.TopUpStatusPending)
	response := callTopUpAction(t, CloseTopUp, 3311, "/api/user/topup/close", "close-wechat-ok")
	require.True(t, response.Success, "%+v", response)
	assert.Equal(t, common.TopUpStatusClosed, response.Data["status"])
	assert.Equal(t, common.TopUpStatusClosed, model.GetTopUpByTradeNo("close-wechat-ok").Status)
	assert.Equal(t, 0, getUserQuotaInControllerTest(t, 3311))
	assert.Equal(t, 1, closeCalls)
	response = callTopUpAction(t, CloseTopUp, 3311, "/api/user/topup/close", "close-wechat-ok")
	require.True(t, response.Success)
	assert.Equal(t, common.TopUpStatusClosed, response.Data["status"])
	assert.Equal(t, 1, closeCalls)

	insertWechatControllerTestTopUp(t, "close-wechat-expired", 3311, 2, 7.30, 730, common.TopUpStatusPending)
	require.NoError(t, model.UpdatePendingTopUpStatus("close-wechat-expired", model.PaymentProviderWechat, common.TopUpStatusExpired))
	response = callTopUpAction(t, CloseTopUp, 3311, "/api/user/topup/close", "close-wechat-expired")
	require.True(t, response.Success)
	assert.Equal(t, common.TopUpStatusExpired, response.Data["status"])
	assert.Equal(t, 1, closeCalls)

	insertWechatControllerTestTopUp(t, "close-wechat-local-success", 3311, 2, 7.30, 730, common.TopUpStatusPending)
	require.NoError(t, model.DB.Model(&model.TopUp{}).Where("trade_no = ?", "close-wechat-local-success").Update("status", common.TopUpStatusSuccess).Error)
	response = callTopUpAction(t, CloseTopUp, 3311, "/api/user/topup/close", "close-wechat-local-success")
	assert.False(t, response.Success)
	assert.Equal(t, "Order has been paid and cannot be closed", response.MessageKey)
	assert.Equal(t, 1, closeCalls)

	// 渠道返回已支付并通过查单确认后入账，不能覆盖为 closed。
	insertWechatControllerTestTopUp(t, "close-wechat-paid", 3311, 2, 7.30, 730, common.TopUpStatusPending)
	closeStatus = http.StatusBadRequest
	closeResponse = map[string]any{"code": "ORDERPAID", "message": "order paid"}
	queryStatus = http.StatusOK
	queryResponse = map[string]any{
		"appid": testWechatAppID, "mchid": testWechatMchID,
		"out_trade_no": "close-wechat-paid", "transaction_id": "4200000000003311",
		"trade_type": "NATIVE", "trade_state": "SUCCESS",
		"amount": map[string]any{"total": 730, "payer_total": 730, "currency": "CNY", "payer_currency": "CNY"},
	}
	response = callTopUpAction(t, CloseTopUp, 3311, "/api/user/topup/close", "close-wechat-paid")
	assert.False(t, response.Success)
	assert.Equal(t, "Order has been paid and cannot be closed", response.MessageKey)
	assert.Equal(t, common.TopUpStatusSuccess, model.GetTopUpByTradeNo("close-wechat-paid").Status)
	assert.Equal(t, 2, getUserQuotaInControllerTest(t, 3311))
	assert.Equal(t, 2, closeCalls)
	assert.Equal(t, 1, queryCalls)
	response = callTopUpAction(t, CloseTopUp, 3311, "/api/user/topup/close", "close-wechat-paid")
	assert.False(t, response.Success)
	assert.Equal(t, "Order has been paid and cannot be closed", response.MessageKey)
	assert.Equal(t, 2, getUserQuotaInControllerTest(t, 3311))
	assert.Equal(t, 2, closeCalls)

	// 渠道异常且查单不确定时保持 pending。
	insertWechatControllerTestTopUp(t, "close-wechat-error", 3311, 2, 7.30, 730, common.TopUpStatusPending)
	closeStatus = http.StatusBadRequest
	closeResponse = map[string]any{"code": "SYSTEM_ERROR", "message": "busy"}
	queryStatus = http.StatusBadRequest
	queryResponse = map[string]any{"code": "SYSTEM_ERROR", "message": "busy"}
	response = callTopUpAction(t, CloseTopUp, 3311, "/api/user/topup/close", "close-wechat-error")
	assert.False(t, response.Success)
	assert.Equal(t, "Failed to close order. Please try again.", response.MessageKey)
	assert.Equal(t, common.TopUpStatusPending, model.GetTopUpByTradeNo("close-wechat-error").Status)
	assert.Equal(t, 2, getUserQuotaInControllerTest(t, 3311))

	// 渠道已关闭/订单不存在视为关闭成功。
	insertWechatControllerTestTopUp(t, "close-wechat-closed-channel", 3311, 2, 7.30, 730, common.TopUpStatusPending)
	closeStatus = http.StatusBadRequest
	closeResponse = map[string]any{"code": "ORDER_CLOSED", "message": "order closed"}
	response = callTopUpAction(t, CloseTopUp, 3311, "/api/user/topup/close", "close-wechat-closed-channel")
	require.True(t, response.Success, "%+v", response)
	assert.Equal(t, common.TopUpStatusClosed, model.GetTopUpByTradeNo("close-wechat-closed-channel").Status)
	insertWechatControllerTestTopUp(t, "close-wechat-not-exist", 3311, 2, 7.30, 730, common.TopUpStatusPending)
	closeResponse = map[string]any{"code": "ORDER_NOT_EXIST", "message": "not exist"}
	response = callTopUpAction(t, CloseTopUp, 3311, "/api/user/topup/close", "close-wechat-not-exist")
	require.True(t, response.Success, "%+v", response)
	assert.Equal(t, common.TopUpStatusClosed, model.GetTopUpByTradeNo("close-wechat-not-exist").Status)

	// 关闭期间回调先入账：不能覆盖为 closed，也不重复入账。
	insertWechatControllerTestTopUp(t, "close-wechat-race", 3311, 2, 7.30, 730, common.TopUpStatusPending)
	closeStatus = http.StatusNoContent
	closeHook = func() {
		_, _, err := model.RechargeWechat("close-wechat-race", "4200000000003312", 730, "CNY", "callback")
		hookErr = err
	}
	response = callTopUpAction(t, CloseTopUp, 3311, "/api/user/topup/close", "close-wechat-race")
	closeHook = nil
	require.NoError(t, hookErr)
	assert.False(t, response.Success)
	assert.Equal(t, "Order has been paid and cannot be closed", response.MessageKey)
	assert.Equal(t, common.TopUpStatusSuccess, model.GetTopUpByTradeNo("close-wechat-race").Status)
	assert.Equal(t, 4, getUserQuotaInControllerTest(t, 3311))

	insertWechatControllerTestTopUp(t, "close-wechat-stripe", 3311, 2, 7.30, 730, common.TopUpStatusPending)
	require.NoError(t, model.DB.Model(&model.TopUp{}).Where("trade_no = ?", "close-wechat-stripe").
		Update("payment_provider", model.PaymentProviderStripe).Error)
	response = callTopUpAction(t, CloseTopUp, 3311, "/api/user/topup/close", "close-wechat-stripe")
	assert.False(t, response.Success)
	assert.Equal(t, "Only Alipay or WeChat Pay orders can be closed", response.MessageKey)
	insertWechatControllerTestTopUp(t, "close-wechat-other", 3311, 2, 7.30, 730, common.TopUpStatusPending)
	response = callTopUpAction(t, CloseTopUp, 3312, "/api/user/topup/close", "close-wechat-other")
	assert.False(t, response.Success)
	assert.Equal(t, "Top-up order does not exist", response.MessageKey)
	assert.Equal(t, common.TopUpStatusPending, model.GetTopUpByTradeNo("close-wechat-other").Status)
}
