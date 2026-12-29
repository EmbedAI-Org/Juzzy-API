package controller

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	alipayv3 "github.com/go-pay/gopay/alipay/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type refundAPIResponse struct {
	Success       bool           `json:"success"`
	Message       string         `json:"message"`
	MessageKey    string         `json:"message_key"`
	MessageParams map[string]any `json:"message_params"`
	Data          map[string]any `json:"data"`
}

func insertAlipayRefundControllerUser(t *testing.T, id int, quota int, role int, username string) {
	t.Helper()
	user := &model.User{
		Id:       id,
		Username: username,
		Email:    fmt.Sprintf("%s@example.com", username),
		Role:     role,
		Status:   common.UserStatusEnabled,
		Quota:    quota,
		Group:    "default",
		AffCode:  fmt.Sprintf("refund-aff-%d", id),
	}
	require.NoError(t, model.DB.Create(user).Error)
}

func insertAlipayRefundControllerOrder(t *testing.T, tradeNo string, userID int, amount int64, money float64, refundStatus string) {
	t.Helper()
	topUp := &model.TopUp{
		UserId:          userID,
		Amount:          amount,
		Money:           money,
		TradeNo:         tradeNo,
		PaymentMethod:   model.PaymentMethodAlipay,
		PaymentProvider: model.PaymentProviderAlipay,
		CreateTime:      time.Now().Unix(),
		CompleteTime:    time.Now().Unix(),
		Status:          common.TopUpStatusSuccess,
		RefundStatus:    refundStatus,
	}
	require.NoError(t, model.DB.Create(topUp).Error)
}

func performApplyAlipayRefund(userID int, tradeNo string) (refundAPIResponse, error) {
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Set("id", userID)
	ctx.Set("role", common.RoleCommonUser)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/user/topup/refund/apply",
		strings.NewReader(fmt.Sprintf(`{"trade_no":%q}`, tradeNo)))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ApplyAlipayTopUpRefund(ctx)
	var body refundAPIResponse
	if err := common.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		return body, err
	}
	return body, nil
}

func callApplyAlipayRefund(t *testing.T, userID int, tradeNo string) refundAPIResponse {
	t.Helper()
	body, err := performApplyAlipayRefund(userID, tradeNo)
	require.NoError(t, err)
	return body
}

func callApplyAlipayRefundWithin(t *testing.T, userID int, tradeNo string, timeout time.Duration) refundAPIResponse {
	t.Helper()
	type applyResult struct {
		body refundAPIResponse
		err  error
	}
	resultCh := make(chan applyResult, 1)
	go func() {
		body, err := performApplyAlipayRefund(userID, tradeNo)
		resultCh <- applyResult{body: body, err: err}
	}()
	select {
	case result := <-resultCh:
		require.NoError(t, result.err)
		return result.body
	case <-time.After(timeout):
		t.Fatal("ApplyAlipayTopUpRefund blocked on notification")
		return refundAPIResponse{}
	}
}

func callApproveAlipayRefund(t *testing.T, tradeNo string, force bool) refundAPIResponse {
	t.Helper()
	payload := fmt.Sprintf(`{"trade_no":%q`, tradeNo)
	if force {
		payload += `,"force":true`
	}
	payload += `}`
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Set("id", 9001)
	ctx.Set("role", common.RoleAdminUser)
	ctx.Set("username", "refund-admin")
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/user/topup/refund/approve",
		strings.NewReader(payload))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ApproveAlipayTopUpRefund(ctx)
	var body refundAPIResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &body))
	return body
}

func callRejectAlipayRefund(t *testing.T, tradeNo string, reason string) refundAPIResponse {
	t.Helper()
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Set("id", 9001)
	ctx.Set("role", common.RoleAdminUser)
	ctx.Set("username", "refund-admin")
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/user/topup/refund/reject",
		strings.NewReader(fmt.Sprintf(`{"trade_no":%q,"reason":%q}`, tradeNo, reason)))
	ctx.Request.Header.Set("Content-Type", "application/json")
	RejectAlipayTopUpRefund(ctx)
	var body refundAPIResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &body))
	return body
}

func countAuditAction(t *testing.T, action string) int64 {
	t.Helper()
	var count int64
	require.NoError(t, model.LOG_DB.Model(&model.AuditLog{}).Where("action = ?", action).Count(&count).Error)
	return count
}

func setupRefundNotificationTest(t *testing.T) {
	t.Helper()
	restoreAlipaySettings(t)
	gin.SetMode(gin.TestMode)
	setupAlipayTestDB(t)
	require.NoError(t, i18n.Init())
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 1
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	oldNotifyLimit := constant.NotifyLimitCount
	constant.NotifyLimitCount = 100
	t.Cleanup(func() { constant.NotifyLimitCount = oldNotifyLimit })
	fetch := system_setting.GetFetchSetting()
	previousFetch := *fetch
	previousWorkerUrl := system_setting.WorkerUrl
	t.Cleanup(func() {
		*fetch = previousFetch
		system_setting.WorkerUrl = previousWorkerUrl
	})
	fetch.EnableSSRFProtection = false
	fetch.AllowPrivateIp = true
	system_setting.WorkerUrl = ""
	service.InitHttpClient()
}

func insertRefundNotificationAdmin(t *testing.T, id int, username string, language string, webhookURL string) {
	t.Helper()
	settingJSON, err := common.Marshal(dto.UserSetting{
		NotifyType: dto.NotifyTypeWebhook,
		WebhookUrl: webhookURL,
		Language:   language,
	})
	require.NoError(t, err)
	user := &model.User{
		Id:       id,
		Username: username,
		Role:     common.RoleAdminUser,
		Status:   common.UserStatusEnabled,
		Setting:  string(settingJSON),
		AffCode:  fmt.Sprintf("notify-aff-%d", id),
	}
	require.NoError(t, model.DB.Create(user).Error)
}

func TestApplyAlipayTopUpRefundNotifiesAdmins(t *testing.T) {
	setupRefundNotificationTest(t)

	var mutex sync.Mutex
	notifications := map[string][]struct {
		Type    string
		Title   string
		Content string
	}{}
	webhookServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Type    string `json:"type"`
			Title   string `json:"title"`
			Content string `json:"content"`
		}
		if err := common.DecodeJson(r.Body, &payload); err == nil {
			mutex.Lock()
			notifications[r.URL.Path] = append(notifications[r.URL.Path], struct {
				Type    string
				Title   string
				Content string
			}{payload.Type, payload.Title, payload.Content})
			mutex.Unlock()
		}
		if r.URL.Path == "/fail" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer webhookServer.Close()

	insertRefundNotificationAdmin(t, 801, "refund-admin-zh", "zhCN", webhookServer.URL+"/zh")
	insertRefundNotificationAdmin(t, 802, "refund-admin-en", "en", webhookServer.URL+"/en")
	insertRefundNotificationAdmin(t, 803, "refund-admin-fail", "en", webhookServer.URL+"/fail")
	insertAlipayRefundControllerUser(t, 601, 50, common.RoleCommonUser, "refund-applicant")
	insertAlipayRefundControllerOrder(t, "refund-notify-ok", 601, 50, 50, "")

	response := callApplyAlipayRefund(t, 601, "refund-notify-ok")
	require.True(t, response.Success)
	assert.Equal(t, "Refund request submitted", response.MessageKey)
	assert.Equal(t, "pending", model.GetTopUpByTradeNo("refund-notify-ok").RefundStatus)
	alipayRefundRequestNotifies.Wait()

	mutex.Lock()
	zhNotifications := append([]struct {
		Type    string
		Title   string
		Content string
	}{}, notifications["/zh"]...)
	enNotifications := append([]struct {
		Type    string
		Title   string
		Content string
	}{}, notifications["/en"]...)
	mutex.Unlock()

	require.Len(t, zhNotifications, 1)
	assert.Equal(t, dto.NotifyTypeTopupRefund, zhNotifications[0].Type)
	assert.Equal(t, "新的支付宝退款申请", zhNotifications[0].Title)
	assert.Contains(t, zhNotifications[0].Content, "refund-notify-ok")
	assert.Contains(t, zhNotifications[0].Content, "refund-applicant")
	assert.Contains(t, zhNotifications[0].Content, "50.00")
	assert.Contains(t, zhNotifications[0].Content, logger.FormatQuota(50))

	require.Len(t, enNotifications, 1)
	assert.Equal(t, "New Alipay refund request", enNotifications[0].Title)
	assert.Contains(t, enNotifications[0].Content, "refund-notify-ok")
	assert.Contains(t, enNotifications[0].Content, "refund-applicant")
	assert.Contains(t, enNotifications[0].Content, "50.00")

	// 通知失败不影响申请结果。
	insertAlipayRefundControllerOrder(t, "refund-notify-reapply", 601, 50, 50, "")
	response = callApplyAlipayRefund(t, 601, "refund-notify-reapply")
	require.True(t, response.Success)
	assert.Equal(t, "pending", model.GetTopUpByTradeNo("refund-notify-reapply").RefundStatus)
	alipayRefundRequestNotifies.Wait()

	// 余额不足和重复申请返回明确错误且不改变订单状态。
	insertAlipayRefundControllerUser(t, 602, 49, common.RoleCommonUser, "refund-poor-user")
	insertAlipayRefundControllerOrder(t, "refund-insufficient", 602, 50, 50, "")
	response = callApplyAlipayRefund(t, 602, "refund-insufficient")
	require.False(t, response.Success)
	assert.Equal(t, "Insufficient balance. Current balance: {{current_balance}}, required quota: {{required_quota}}", response.MessageKey)
	assert.Contains(t, response.MessageParams, "current_balance")
	assert.Contains(t, response.MessageParams, "required_quota")
	assert.Equal(t, "", model.GetTopUpByTradeNo("refund-insufficient").RefundStatus)

	response = callApplyAlipayRefund(t, 601, "refund-notify-ok")
	require.False(t, response.Success)
	assert.Equal(t, "Refund request is already in progress", response.MessageKey)

	response = callApplyAlipayRefund(t, 602, "refund-notify-ok")
	require.False(t, response.Success)
	assert.Equal(t, "Top-up order does not exist", response.MessageKey)
}

func TestApplyAlipayTopUpRefundNotificationTimeoutContinues(t *testing.T) {
	setupRefundNotificationTest(t)
	oldTimeout := alipayRefundNotifyTimeout
	alipayRefundNotifyTimeout = 100 * time.Millisecond
	t.Cleanup(func() { alipayRefundNotifyTimeout = oldTimeout })

	started := make(chan struct{}, 1)
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseWebhook := func() {
		releaseOnce.Do(func() { close(release) })
	}
	var mutex sync.Mutex
	okReceived := 0
	webhookServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/stuck":
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
			w.WriteHeader(http.StatusNoContent)
		case "/ok":
			mutex.Lock()
			okReceived++
			mutex.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(func() {
		releaseWebhook()
		webhookServer.Close()
	})
	insertRefundNotificationAdmin(t, 811, "refund-admin-stuck", "en", webhookServer.URL+"/stuck")
	insertRefundNotificationAdmin(t, 812, "refund-admin-ok", "en", webhookServer.URL+"/ok")
	insertAlipayRefundControllerUser(t, 651, 50, common.RoleCommonUser, "refund-timeout-applicant")
	insertAlipayRefundControllerOrder(t, "refund-notify-timeout", 651, 50, 50, "")

	response := callApplyAlipayRefundWithin(t, 651, "refund-notify-timeout", 2*time.Second)
	require.True(t, response.Success)
	assert.Equal(t, "Refund request submitted", response.MessageKey)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("stuck webhook was not called")
	}

	waitDone := make(chan struct{})
	go func() {
		alipayRefundRequestNotifies.Wait()
		close(waitDone)
	}()
	select {
	case <-waitDone:
	case <-time.After(2 * time.Second):
		t.Fatal("background notification did not finish after webhook timeout")
	}
	mutex.Lock()
	received := okReceived
	mutex.Unlock()
	assert.Equal(t, 1, received)
	releaseWebhook()
}

func TestApplyAlipayTopUpRefundDoesNotWaitForNotification(t *testing.T) {
	setupRefundNotificationTest(t)

	started := make(chan struct{}, 1)
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseWebhook := func() {
		releaseOnce.Do(func() { close(release) })
	}
	webhookServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(func() {
		releaseWebhook()
		webhookServer.Close()
	})
	insertRefundNotificationAdmin(t, 821, "refund-admin-slow", "en", webhookServer.URL)
	insertAlipayRefundControllerUser(t, 652, 50, common.RoleCommonUser, "refund-slow-applicant")
	insertAlipayRefundControllerOrder(t, "refund-notify-slow", 652, 50, 50, "")

	start := time.Now()
	response := callApplyAlipayRefundWithin(t, 652, "refund-notify-slow", 2*time.Second)
	elapsed := time.Since(start)
	require.True(t, response.Success)
	assert.Equal(t, "Refund request submitted", response.MessageKey)
	assert.Less(t, elapsed, time.Second)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("slow webhook was not called")
	}

	releaseWebhook()
	waitDone := make(chan struct{})
	go func() {
		alipayRefundRequestNotifies.Wait()
		close(waitDone)
	}()
	select {
	case <-waitDone:
	case <-time.After(2 * time.Second):
		t.Fatal("background notification did not finish after releasing webhook")
	}
}

func TestAlipayRefundApproveRejectListAndAudit(t *testing.T) {
	restoreAlipaySettings(t)
	gin.SetMode(gin.TestMode)
	setupAlipayTestDB(t)
	setupAlipayEnabledForTest(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 1
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })
	insertAlipayRefundControllerUser(t, 9001, 0, common.RoleAdminUser, "refund-admin")

	var mutex sync.Mutex
	refundRequests := make([]map[string]any, 0)
	refundStatus := http.StatusOK
	refundBody := `{"fund_change":"Y","refund_fee":"50.00"}`
	alipayServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bodyBytes, _ := io.ReadAll(r.Body)
		requestBody := map[string]any{}
		if len(bodyBytes) > 0 {
			_ = common.Unmarshal(bodyBytes, &requestBody)
		}
		if strings.HasSuffix(r.URL.Path, "/trade/refund") {
			mutex.Lock()
			refundRequests = append(refundRequests, requestBody)
			status, body := refundStatus, refundBody
			mutex.Unlock()
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
			return
		}
		http.NotFound(w, r)
	}))
	defer alipayServer.Close()
	alipayClientProvider = func() *alipayv3.ClientV3 {
		return buildAlipayTestClient(t, alipayServer.URL)
	}

	// 普通同意：余额 49 >= 判定值 49，扣 50 后为 -1。
	insertAlipayRefundControllerUser(t, 611, 49, common.RoleCommonUser, "refund-approve-user")
	insertAlipayRefundControllerOrder(t, "refund-approve-ok", 611, 50, 50, model.RefundStatusPending)
	response := callApproveAlipayRefund(t, "refund-approve-ok", false)
	require.True(t, response.Success)
	assert.Equal(t, "Refund completed", response.MessageKey)
	assert.Equal(t, -1, getUserQuotaInControllerTest(t, 611))
	topUp := model.GetTopUpByTradeNo("refund-approve-ok")
	assert.Equal(t, model.RefundStatusRefunded, topUp.RefundStatus)
	assert.NotZero(t, topUp.RefundTime)
	require.Len(t, refundRequests, 1)
	assert.Equal(t, "refund-approve-ok", refundRequests[0]["out_trade_no"])
	assert.Equal(t, "refund-approve-ok", refundRequests[0]["out_request_no"])
	assert.Equal(t, "50.00", refundRequests[0]["refund_amount"])
	assert.EqualValues(t, 1, countAuditAction(t, "user.topup_refund_approve"))
	var refundLogs []model.Log
	require.NoError(t, model.LOG_DB.Where("user_id = ? AND type = ?", 611, model.LogTypeTopup).Find(&refundLogs).Error)
	require.Len(t, refundLogs, 1)
	assert.Contains(t, refundLogs[0].Content, "Alipay refund succeeded")

	response = callApproveAlipayRefund(t, "refund-approve-ok", false)
	require.True(t, response.Success)
	assert.Equal(t, "Order has already been refunded", response.MessageKey)
	assert.Equal(t, true, response.Data["already_refunded"])
	assert.Equal(t, -1, getUserQuotaInControllerTest(t, 611))
	assert.Len(t, refundRequests, 1)
	assert.EqualValues(t, 1, countAuditAction(t, "user.topup_refund_approve"))
	require.NoError(t, model.LOG_DB.Where("user_id = ? AND type = ?", 611, model.LogTypeTopup).Find(&refundLogs).Error)
	assert.Len(t, refundLogs, 1)

	// 判定值不足：保持待审核，不调用支付宝。
	insertAlipayRefundControllerUser(t, 612, 48, common.RoleCommonUser, "refund-low-user")
	insertAlipayRefundControllerOrder(t, "refund-approve-low", 612, 50, 50, model.RefundStatusPending)
	response = callApproveAlipayRefund(t, "refund-approve-low", false)
	require.False(t, response.Success)
	assert.Equal(t, "User balance is below the refund threshold. Current balance: {{current_balance}}, required threshold: {{threshold}}", response.MessageKey)
	assert.Contains(t, response.MessageParams, "current_balance")
	assert.Contains(t, response.MessageParams, "threshold")
	assert.Equal(t, 48, getUserQuotaInControllerTest(t, 612))
	assert.Equal(t, model.RefundStatusPending, model.GetTopUpByTradeNo("refund-approve-low").RefundStatus)
	assert.Len(t, refundRequests, 1)

	// 强制退款：跳过余额校验，允许扣成负数。
	insertAlipayRefundControllerUser(t, 613, 10, common.RoleCommonUser, "refund-force-user")
	insertAlipayRefundControllerOrder(t, "refund-force-ok", 613, 50, 50, model.RefundStatusPending)
	response = callApproveAlipayRefund(t, "refund-force-ok", true)
	require.True(t, response.Success)
	assert.Equal(t, "Refund completed", response.MessageKey)
	assert.Equal(t, -40, getUserQuotaInControllerTest(t, 613))
	assert.Equal(t, model.RefundStatusRefunded, model.GetTopUpByTradeNo("refund-force-ok").RefundStatus)
	assert.EqualValues(t, 1, countAuditAction(t, "user.topup_refund_force_approve"))
	assert.Len(t, refundRequests, 2)

	// 拒绝原因必填；成功后记录审计并支持重新申请。
	insertAlipayRefundControllerOrder(t, "refund-reject-order", 611, 50, 50, model.RefundStatusPending)
	response = callRejectAlipayRefund(t, "refund-reject-order", "   ")
	require.False(t, response.Success)
	assert.Equal(t, "Rejection reason is required", response.MessageKey)
	assert.Equal(t, model.RefundStatusPending, model.GetTopUpByTradeNo("refund-reject-order").RefundStatus)

	response = callRejectAlipayRefund(t, "refund-reject-order", "duplicate request")
	require.True(t, response.Success)
	assert.Equal(t, "Refund request rejected", response.MessageKey)
	rejected := model.GetTopUpByTradeNo("refund-reject-order")
	assert.Equal(t, model.RefundStatusRejected, rejected.RefundStatus)
	assert.Equal(t, "duplicate request", rejected.RefundRejectReason)
	assert.EqualValues(t, 1, countAuditAction(t, "user.topup_refund_reject"))
	response = callRejectAlipayRefund(t, "refund-reject-order", "again")
	require.False(t, response.Success)

	// 列表带用户信息并支持状态/关键词筛选；待审核数量正确。
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/user/topup/refund/requests?p=1&page_size=10&status=pending&keyword=refund-low-user", nil)
	GetAlipayTopUpRefundRequests(ctx)
	var listBody struct {
		Success bool `json:"success"`
		Data    struct {
			Total int `json:"total"`
			Items []struct {
				TradeNo   string `json:"trade_no"`
				Username  string `json:"username"`
				Email     string `json:"email"`
				UserQuota int    `json:"user_quota"`
			} `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &listBody))
	require.True(t, listBody.Success)
	assert.Equal(t, 1, listBody.Data.Total)
	require.Len(t, listBody.Data.Items, 1)
	assert.Equal(t, "refund-approve-low", listBody.Data.Items[0].TradeNo)
	assert.Equal(t, "refund-low-user", listBody.Data.Items[0].Username)
	assert.Equal(t, "refund-low-user@example.com", listBody.Data.Items[0].Email)
	assert.Equal(t, 48, listBody.Data.Items[0].UserQuota)

	recorder = httptest.NewRecorder()
	ctx, _ = gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/user/topup/refund/pending_count", nil)
	GetAlipayTopUpRefundPendingCount(ctx)
	var countBody struct {
		Success bool  `json:"success"`
		Data    int64 `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &countBody))
	require.True(t, countBody.Success)
	assert.EqualValues(t, 1, countBody.Data)
}

func TestAlipayRefundProviderOutcomesAndRetry(t *testing.T) {
	restoreAlipaySettings(t)
	gin.SetMode(gin.TestMode)
	setupAlipayTestDB(t)
	setupAlipayEnabledForTest(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 1
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })
	insertAlipayRefundControllerUser(t, 9001, 0, common.RoleAdminUser, "refund-admin")

	var mutex sync.Mutex
	refundStatus := http.StatusOK
	refundBody := `{"fund_change":"Y"}`
	refundAbort := false
	queryStatus := http.StatusOK
	queryBody := `{"refund_status":"REFUND_SUCCESS","refund_amount":"50.00"}`
	refundCalls := 0
	queryCalls := 0
	setRefund := func(status int, body string) {
		mutex.Lock()
		refundStatus, refundBody = status, body
		mutex.Unlock()
	}
	setRefundAbort := func(abort bool) {
		mutex.Lock()
		refundAbort = abort
		mutex.Unlock()
	}
	setQuery := func(status int, body string) {
		mutex.Lock()
		queryStatus, queryBody = status, body
		mutex.Unlock()
	}
	alipayServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/trade/refund"):
			mutex.Lock()
			refundCalls++
			status, body := refundStatus, refundBody
			abort := refundAbort
			mutex.Unlock()
			if abort {
				if hijacker, ok := w.(http.Hijacker); ok {
					if conn, _, err := hijacker.Hijack(); err == nil {
						_ = conn.Close()
					}
				}
				return
			}
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		case strings.HasSuffix(r.URL.Path, "/trade/fastpay/refund/query"):
			mutex.Lock()
			queryCalls++
			status, body := queryStatus, queryBody
			mutex.Unlock()
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		default:
			http.NotFound(w, r)
		}
	}))
	defer alipayServer.Close()
	alipayClientProvider = func() *alipayv3.ClientV3 {
		return buildAlipayTestClient(t, alipayServer.URL)
	}

	// 明确失败：恢复额度并退回待审核，不产生退款审计/用户日志。
	insertAlipayRefundControllerUser(t, 621, 50, common.RoleCommonUser, "refund-fail-user")
	insertAlipayRefundControllerOrder(t, "refund-fail-order", 621, 50, 50, model.RefundStatusPending)
	setRefund(http.StatusBadRequest, `{"code":"ACQ.TRADE_STATUS_ERROR","message":"refund rejected"}`)
	response := callApproveAlipayRefund(t, "refund-fail-order", false)
	require.False(t, response.Success)
	assert.Equal(t, "Alipay refund failed: {{reason}}; user quota has been restored", response.MessageKey)
	assert.Equal(t, "ACQ.TRADE_STATUS_ERROR: refund rejected", response.MessageParams["reason"])
	assert.Contains(t, response.Message, "ACQ.TRADE_STATUS_ERROR: refund rejected")
	assert.Equal(t, 50, getUserQuotaInControllerTest(t, 621))
	topUp := model.GetTopUpByTradeNo("refund-fail-order")
	assert.Equal(t, model.RefundStatusPending, topUp.RefundStatus)
	assert.Zero(t, topUp.RefundTime)
	assert.EqualValues(t, 0, countAuditAction(t, "user.topup_refund_approve"))
	assert.Equal(t, 1, refundCalls)

	// 请求超时/网络异常：保持 refunding，可重试。
	insertAlipayRefundControllerUser(t, 624, 100, common.RoleCommonUser, "refund-timeout-user")
	insertAlipayRefundControllerOrder(t, "refund-timeout-order", 624, 50, 50, model.RefundStatusPending)
	setRefund(http.StatusOK, `{"fund_change":"Y"}`)
	setRefundAbort(true)
	response = callApproveAlipayRefund(t, "refund-timeout-order", false)
	require.True(t, response.Success)
	assert.Equal(t, "Refund is processing. Please retry later.", response.MessageKey)
	assert.Equal(t, "refunding", response.Data["refund_status"])
	assert.Equal(t, 50, getUserQuotaInControllerTest(t, 624))
	assert.Equal(t, model.RefundStatusRefunding, model.GetTopUpByTradeNo("refund-timeout-order").RefundStatus)
	setRefundAbort(false)
	response = callApproveAlipayRefund(t, "refund-timeout-order", false)
	require.True(t, response.Success)
	assert.Equal(t, "Refund completed", response.MessageKey)
	assert.Equal(t, 50, getUserQuotaInControllerTest(t, 624))
	assert.Equal(t, model.RefundStatusRefunded, model.GetTopUpByTradeNo("refund-timeout-order").RefundStatus)

	// fund_change=N 时查询确认成功。
	insertAlipayRefundControllerUser(t, 622, 100, common.RoleCommonUser, "refund-query-user")
	insertAlipayRefundControllerOrder(t, "refund-query-success", 622, 50, 50, model.RefundStatusPending)
	setRefund(http.StatusOK, `{"fund_change":"N"}`)
	setQuery(http.StatusOK, `{"refund_status":"REFUND_SUCCESS","refund_amount":"50.00"}`)
	response = callApproveAlipayRefund(t, "refund-query-success", false)
	require.True(t, response.Success)
	assert.Equal(t, "Refund completed", response.MessageKey)
	assert.Equal(t, 50, getUserQuotaInControllerTest(t, 622))
	assert.Equal(t, model.RefundStatusRefunded, model.GetTopUpByTradeNo("refund-query-success").RefundStatus)
	assert.Equal(t, 1, queryCalls)

	// 查询确认失败：恢复额度并退回待审核。
	insertAlipayRefundControllerUser(t, 625, 100, common.RoleCommonUser, "refund-query-fail-user")
	insertAlipayRefundControllerOrder(t, "refund-query-fail", 625, 50, 50, model.RefundStatusPending)
	setRefund(http.StatusOK, `{"fund_change":"N"}`)
	setQuery(http.StatusOK, `{"refund_status":"REFUND_FAIL"}`)
	response = callApproveAlipayRefund(t, "refund-query-fail", false)
	require.False(t, response.Success)
	assert.Equal(t, "Alipay refund failed: {{reason}}; user quota has been restored", response.MessageKey)
	assert.Equal(t, "REFUND_FAIL", response.MessageParams["reason"])
	assert.Contains(t, response.Message, "REFUND_FAIL")
	assert.Equal(t, 100, getUserQuotaInControllerTest(t, 625))
	assert.Equal(t, model.RefundStatusPending, model.GetTopUpByTradeNo("refund-query-fail").RefundStatus)

	// 结果不明确：保持 refunding，可按同一请求号重试并成功。
	approveAuditBefore := countAuditAction(t, "user.topup_refund_approve")
	insertAlipayRefundControllerUser(t, 623, 100, common.RoleCommonUser, "refund-retry-user")
	insertAlipayRefundControllerOrder(t, "refund-retry-order", 623, 50, 50, model.RefundStatusPending)
	setRefund(http.StatusOK, `{"fund_change":""}`)
	setQuery(http.StatusBadRequest, `{"code":"ACQ.SYSTEM_ERROR","message":"system busy"}`)
	response = callApproveAlipayRefund(t, "refund-retry-order", false)
	require.True(t, response.Success)
	assert.Equal(t, "Refund is processing. Please retry later.", response.MessageKey)
	assert.Equal(t, "refunding", response.Data["refund_status"])
	assert.Equal(t, 50, getUserQuotaInControllerTest(t, 623))
	assert.Equal(t, model.RefundStatusRefunding, model.GetTopUpByTradeNo("refund-retry-order").RefundStatus)
	assert.EqualValues(t, approveAuditBefore+1, countAuditAction(t, "user.topup_refund_approve"))
	refundCallsBeforeRetry := refundCalls

	setRefund(http.StatusOK, `{"fund_change":"Y"}`)
	response = callApproveAlipayRefund(t, "refund-retry-order", false)
	require.True(t, response.Success)
	assert.Equal(t, "Refund completed", response.MessageKey)
	assert.Equal(t, 50, getUserQuotaInControllerTest(t, 623))
	assert.Equal(t, model.RefundStatusRefunded, model.GetTopUpByTradeNo("refund-retry-order").RefundStatus)
	assert.Equal(t, refundCallsBeforeRetry+1, refundCalls)
	assert.EqualValues(t, approveAuditBefore+1, countAuditAction(t, "user.topup_refund_approve"))
}

func TestApproveAlipayRefundRequiresConfiguredClient(t *testing.T) {
	restoreAlipaySettings(t)
	gin.SetMode(gin.TestMode)
	setupAlipayTestDB(t)
	setupAlipayEnabledForTest(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 1
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })
	insertAlipayRefundControllerUser(t, 9001, 0, common.RoleAdminUser, "refund-admin")
	insertAlipayRefundControllerUser(t, 641, 49, common.RoleCommonUser, "refund-no-client-user")
	insertAlipayRefundControllerOrder(t, "refund-no-client", 641, 50, 50, model.RefundStatusPending)
	alipayClientProvider = func() *alipayv3.ClientV3 { return nil }

	approveAuditBefore := countAuditAction(t, "user.topup_refund_approve")
	forceAuditBefore := countAuditAction(t, "user.topup_refund_force_approve")
	response := callApproveAlipayRefund(t, "refund-no-client", false)
	require.False(t, response.Success)
	assert.Equal(t, "Alipay client is not configured", response.MessageKey)
	assert.Equal(t, 49, getUserQuotaInControllerTest(t, 641))
	topUp := model.GetTopUpByTradeNo("refund-no-client")
	require.NotNil(t, topUp)
	assert.Equal(t, model.RefundStatusPending, topUp.RefundStatus)
	assert.Zero(t, topUp.RefundTime)
	assert.EqualValues(t, approveAuditBefore, countAuditAction(t, "user.topup_refund_approve"))
	assert.EqualValues(t, forceAuditBefore, countAuditAction(t, "user.topup_refund_force_approve"))
}

func TestAlipayRefundApplyAfterRejectedResetsState(t *testing.T) {
	restoreAlipaySettings(t)
	gin.SetMode(gin.TestMode)
	setupAlipayTestDB(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 1
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	insertAlipayRefundControllerUser(t, 631, 50, common.RoleCommonUser, "refund-reapply-user")
	insertAlipayRefundControllerOrder(t, "refund-reapply-order", 631, 50, 50, model.RefundStatusRejected)
	require.NoError(t, model.DB.Model(&model.TopUp{}).Where("trade_no = ?", "refund-reapply-order").
		Updates(map[string]any{"refund_reject_reason": "old reason", "refund_apply_time": int64(1)}).Error)

	response := callApplyAlipayRefund(t, 631, "refund-reapply-order")
	require.True(t, response.Success)
	topUp := model.GetTopUpByTradeNo("refund-reapply-order")
	assert.Equal(t, model.RefundStatusPending, topUp.RefundStatus)
	assert.Empty(t, topUp.RefundRejectReason)
	assert.Greater(t, topUp.RefundApplyTime, int64(1))
	alipayRefundRequestNotifies.Wait()
}

type userTopUpListResponse struct {
	Success    bool   `json:"success"`
	MessageKey string `json:"message_key"`
	Data       struct {
		Total int           `json:"total"`
		Items []model.TopUp `json:"items"`
	} `json:"data"`
}

func callGetUserTopUps(t *testing.T, userID int, query string) userTopUpListResponse {
	t.Helper()
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Set("id", userID)
	ctx.Set("role", common.RoleCommonUser)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/user/topup/self?"+query, nil)
	GetUserTopUps(ctx)
	var body userTopUpListResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &body))
	return body
}

func TestGetUserTopUpsRefundStatusValidationAndFilter(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setupAlipayTestDB(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 1
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })
	insertAlipayRefundControllerUser(t, 601, 1000, common.RoleCommonUser, "topup-history-user")

	for _, invalid := range []string{"pending", "refunding", "refunded", "rejected", "all", "ANY"} {
		body := callGetUserTopUps(t, 601, "refund_status="+invalid)
		assert.False(t, body.Success, "refund_status=%s should be rejected", invalid)
		assert.Equal(t, "Invalid parameters", body.MessageKey)
	}

	now := time.Now().Unix()
	orders := []*model.TopUp{
		{UserId: 601, Amount: 1, Money: 1, TradeNo: "plain", PaymentMethod: model.PaymentMethodAlipay, PaymentProvider: model.PaymentProviderAlipay, CreateTime: now, Status: common.TopUpStatusSuccess},
		{UserId: 601, Amount: 2, Money: 2, TradeNo: "refunded-order", PaymentMethod: model.PaymentMethodAlipay, PaymentProvider: model.PaymentProviderAlipay, CreateTime: now - 10, Status: common.TopUpStatusSuccess, RefundStatus: model.RefundStatusRefunded},
		{UserId: 601, Amount: 3, Money: 3, TradeNo: "pending-refund", PaymentMethod: model.PaymentMethodAlipay, PaymentProvider: model.PaymentProviderAlipay, CreateTime: now - 20, Status: common.TopUpStatusSuccess, RefundStatus: model.RefundStatusPending},
		{UserId: 601, Amount: 6, Money: 6, TradeNo: "refunding-order", PaymentMethod: model.PaymentMethodAlipay, PaymentProvider: model.PaymentProviderAlipay, CreateTime: now - 25, Status: common.TopUpStatusSuccess, RefundStatus: model.RefundStatusRefunding},
		{UserId: 601, Amount: 7, Money: 7, TradeNo: "rejected-order", PaymentMethod: model.PaymentMethodAlipay, PaymentProvider: model.PaymentProviderAlipay, CreateTime: now - 30, Status: common.TopUpStatusSuccess, RefundStatus: model.RefundStatusRejected},
		{UserId: 601, Amount: 4, Money: 4, TradeNo: "old-refund", PaymentMethod: model.PaymentMethodAlipay, PaymentProvider: model.PaymentProviderAlipay, CreateTime: now - 31*24*3600, Status: common.TopUpStatusSuccess, RefundStatus: model.RefundStatusRefunded},
		{UserId: 601, Amount: 10, Money: 10, TradeNo: "old-refundable", PaymentMethod: model.PaymentMethodAlipay, PaymentProvider: model.PaymentProviderAlipay, CreateTime: now - 45*24*3600, Status: common.TopUpStatusSuccess},
		{UserId: 601, Amount: 6, Money: 6, TradeNo: "old-stripe", PaymentMethod: model.PaymentMethodStripe, PaymentProvider: model.PaymentProviderStripe, CreateTime: now - 31*24*3600, Status: common.TopUpStatusSuccess, RefundStatus: model.RefundStatusRefunded},
		{UserId: 602, Amount: 5, Money: 5, TradeNo: "other-user", PaymentMethod: model.PaymentMethodAlipay, PaymentProvider: model.PaymentProviderAlipay, CreateTime: now, Status: common.TopUpStatusSuccess, RefundStatus: model.RefundStatusRefunded},
	}
	for _, order := range orders {
		require.NoError(t, model.DB.Create(order).Error)
	}

	all := callGetUserTopUps(t, 601, "p=1&page_size=10")
	require.True(t, all.Success)
	assert.Equal(t, 7, all.Data.Total)
	require.Len(t, all.Data.Items, 7)
	assert.Equal(t, "old-refundable", all.Data.Items[0].TradeNo)
	for _, item := range all.Data.Items {
		assert.NotEqual(t, "old-stripe", item.TradeNo)
	}

	filtered := callGetUserTopUps(t, 601, "p=1&page_size=10&refund_status=any")
	require.True(t, filtered.Success)
	assert.Equal(t, 5, filtered.Data.Total)
	require.Len(t, filtered.Data.Items, 5)
	assert.Equal(t, "old-refund", filtered.Data.Items[0].TradeNo)
	assert.Equal(t, "rejected-order", filtered.Data.Items[1].TradeNo)
	assert.Equal(t, "refunding-order", filtered.Data.Items[2].TradeNo)
	assert.Equal(t, "pending-refund", filtered.Data.Items[3].TradeNo)
	assert.Equal(t, "refunded-order", filtered.Data.Items[4].TradeNo)

	paged := callGetUserTopUps(t, 601, "p=2&page_size=1&refund_status=any")
	require.True(t, paged.Success)
	assert.Equal(t, 5, paged.Data.Total)
	require.Len(t, paged.Data.Items, 1)
	assert.Equal(t, "rejected-order", paged.Data.Items[0].TradeNo)

	searched := callGetUserTopUps(t, 601, "p=1&page_size=10&keyword=pending-refund&refund_status=any")
	require.True(t, searched.Success)
	assert.Equal(t, 1, searched.Data.Total)
	require.Len(t, searched.Data.Items, 1)
	assert.Equal(t, "pending-refund", searched.Data.Items[0].TradeNo)

	applied := callApplyAlipayRefund(t, 601, "old-refundable")
	require.True(t, applied.Success)
	assert.Equal(t, "Refund request submitted", applied.MessageKey)
	assert.Equal(t, model.RefundStatusPending, model.GetTopUpByTradeNo("old-refundable").RefundStatus)
	afterApply := callGetUserTopUps(t, 601, "p=1&page_size=10&refund_status=any")
	require.True(t, afterApply.Success)
	assert.Equal(t, 6, afterApply.Data.Total)
	require.Len(t, afterApply.Data.Items, 6)
	assert.Equal(t, "old-refundable", afterApply.Data.Items[0].TradeNo)
	alipayRefundRequestNotifies.Wait()
}
