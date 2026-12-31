package controller

import (
	"bytes"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupBankTransferTest(t *testing.T) {
	t.Helper()
	orig := struct {
		enabled       bool
		accountName   string
		bankName      string
		accountNumber string
		bankCode      string
		instructions  string
		minTopUp      int
		provider      func(int) (bool, string)
		timeout       time.Duration
	}{
		setting.BankTransferEnabled,
		setting.BankTransferAccountName,
		setting.BankTransferBankName,
		setting.BankTransferAccountNumber,
		setting.BankTransferBankCode,
		setting.BankTransferInstructions,
		setting.BankTransferMinTopUp,
		bankTransferEligibilityProvider,
		bankTransferNotifyTimeout,
	}
	t.Cleanup(func() {
		setting.BankTransferEnabled = orig.enabled
		setting.BankTransferAccountName = orig.accountName
		setting.BankTransferBankName = orig.bankName
		setting.BankTransferAccountNumber = orig.accountNumber
		setting.BankTransferBankCode = orig.bankCode
		setting.BankTransferInstructions = orig.instructions
		setting.BankTransferMinTopUp = orig.minTopUp
		bankTransferEligibilityProvider = orig.provider
		bankTransferNotifyTimeout = orig.timeout
		bankTransferNotifies.Wait()
	})
	setupRefundNotificationTest(t)
	confirmPaymentComplianceForTest(t)
	oldPrice := operation_setting.Price
	operation_setting.Price = 1
	display := operation_setting.GetGeneralSetting().QuotaDisplayType
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeUSD
	t.Cleanup(func() {
		operation_setting.Price = oldPrice
		operation_setting.GetGeneralSetting().QuotaDisplayType = display
	})
	t.Setenv(bankTransferReceiptDirEnv, t.TempDir())
	setting.BankTransferEnabled = true
	setting.BankTransferAccountName = "Example Receiving Co"
	setting.BankTransferBankName = "Example Bank"
	setting.BankTransferAccountNumber = "6222021234567890123"
	setting.BankTransferBankCode = "102100099996"
	setting.BankTransferInstructions = "Include the order number in the transfer remarks"
	setting.BankTransferMinTopUp = 2
}

func callBankTransferJSON(t *testing.T, method string, handler gin.HandlerFunc, userId int, username string, path string, body any) map[string]any {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		raw, err := common.Marshal(body)
		require.NoError(t, err)
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
	}
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Set("id", userId)
	ctx.Set("role", common.RoleAdminUser)
	ctx.Set("username", username)
	ctx.Request = httptest.NewRequest(method, path, reader)
	ctx.Request.Header.Set("Content-Type", "application/json")
	handler(ctx)
	var response map[string]any
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response), string(recorder.Body.Bytes()))
	return response
}

func callBankTransferInfo(t *testing.T, userId int) map[string]any {
	t.Helper()
	response := callBankTransferJSON(t, http.MethodGet, GetTopUpInfo, userId, "user", "/api/user/topup/info", nil)
	require.Equal(t, true, response["success"])
	data, ok := response["data"].(map[string]any)
	require.True(t, ok)
	return data
}

func bankTransferPayMethodPresent(data map[string]any, methodType string) bool {
	methods, ok := data["pay_methods"].([]any)
	if !ok {
		return false
	}
	for _, raw := range methods {
		method, ok := raw.(map[string]any)
		if ok && method["type"] == methodType {
			return true
		}
	}
	return false
}

func callBankTransferPay(t *testing.T, userId int, amount int64) map[string]any {
	t.Helper()
	return callBankTransferJSON(t, http.MethodPost, RequestBankTransferPay, userId, "user", "/api/user/bank-transfer/pay", map[string]any{"amount": amount})
}

func bankTransferSubmitAndParse(t *testing.T, userId int, tradeNo string, fields map[string]string, fileName string, content []byte) (int, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	require.NoError(t, writer.WriteField("trade_no", tradeNo))
	for key, value := range fields {
		require.NoError(t, writer.WriteField(key, value))
	}
	if fileName != "" {
		part, err := writer.CreateFormFile("receipt", fileName)
		require.NoError(t, err)
		_, err = part.Write(content)
		require.NoError(t, err)
	}
	require.NoError(t, writer.Close())
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Set("id", userId)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/user/bank-transfer/submit", &buf)
	ctx.Request.Header.Set("Content-Type", writer.FormDataContentType())
	SubmitBankTransferOrder(ctx)
	var response map[string]any
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response), string(recorder.Body.Bytes()))
	return recorder.Code, response
}

func validPNGBytes(extra string) []byte {
	return append([]byte("\x89PNG\r\n\x1a\n"), []byte(extra)...)
}

func callBankTransferOrder(t *testing.T, userId int, tradeNo string) map[string]any {
	t.Helper()
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Set("id", userId)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/user/bank-transfer/order/"+tradeNo, nil)
	ctx.Params = gin.Params{{Key: "trade_no", Value: tradeNo}}
	GetBankTransferOrder(ctx)
	var response map[string]any
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	return response
}

func callBankTransferReceipt(t *testing.T, handler gin.HandlerFunc, userId int, tradeNo string) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Set("id", userId)
	ctx.Params = gin.Params{{Key: "trade_no", Value: tradeNo}}
	ctx.Request = httptest.NewRequest(http.MethodGet, "/receipt/"+tradeNo, nil)
	handler(ctx)
	return recorder
}

func TestBankTransferEligibilityAndCreateOrder(t *testing.T) {
	setupBankTransferTest(t)
	insertAlipayControllerTestUser(t, 401, 0)

	eligible, reason := getBankTransferEligibility(401)
	assert.True(t, eligible)
	assert.Empty(t, reason)

	info := callBankTransferInfo(t, 401)
	assert.Equal(t, true, info["enable_bank_transfer_topup"])
	assert.Equal(t, float64(2), info["bank_transfer_min_topup"])
	assert.Equal(t, true, info["bank_transfer_eligible"])
	assert.Equal(t, "", info["bank_transfer_ineligible_reason"])
	assert.True(t, bankTransferPayMethodPresent(info, model.PaymentMethodBankTransfer))

	bankTransferEligibilityProvider = func(userId int) (bool, string) {
		return false, bankTransferEnterpriseVerificationReason
	}
	info = callBankTransferInfo(t, 401)
	assert.Equal(t, false, info["bank_transfer_eligible"])
	assert.Equal(t, bankTransferEnterpriseVerificationReason, info["bank_transfer_ineligible_reason"])
	assert.True(t, bankTransferPayMethodPresent(info, model.PaymentMethodBankTransfer))

	payResponse := callBankTransferPay(t, 401, 2)
	assert.Equal(t, "error", payResponse["message"])
	assert.Equal(t, bankTransferEnterpriseVerificationMessage, payResponse["message_key"])
	_, response := bankTransferSubmitAndParse(t, 401, "any-trade", nil, "", nil)
	assert.Equal(t, bankTransferEnterpriseVerificationMessage, response["message_key"])
	var count int64
	require.NoError(t, model.DB.Model(&model.TopUp{}).Count(&count).Error)
	assert.Zero(t, count)

	bankTransferEligibilityProvider = func(userId int) (bool, string) { return true, "" }
	setting.BankTransferEnabled = false
	payResponse = callBankTransferPay(t, 401, 2)
	assert.Equal(t, "error", payResponse["message"])
	assert.Equal(t, "Payment information has not been configured by administrator", payResponse["message_key"])

	setting.BankTransferEnabled = true
	payResponse = callBankTransferPay(t, 401, 1)
	assert.Equal(t, "Top-up amount cannot be less than {{min}}", payResponse["message_key"])

	payResponse = callBankTransferPay(t, 401, 2)
	require.Equal(t, "success", payResponse["message"], fmt.Sprint(payResponse))
	data, ok := payResponse["data"].(map[string]any)
	require.True(t, ok)
	tradeNo, _ := data["trade_no"].(string)
	require.True(t, strings.HasPrefix(tradeNo, "BT"))
	assert.LessOrEqual(t, len(tradeNo), 32)
	assert.Equal(t, "2.00", data["pay_money"])
	assert.Equal(t, float64(200), data["pay_amount_fen"])
	assert.Equal(t, "pending", data["status"])
	assert.Equal(t, "", data["review_status"])
	assert.Equal(t, false, data["submitted"])
	receiver, ok := data["receiver"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "Example Receiving Co", receiver["account_name"])
	assert.Equal(t, "Example Bank", receiver["bank_name"])
	assert.Equal(t, "6222021234567890123", receiver["account_number"])
	assert.Equal(t, "102100099996", receiver["bank_code"])
	assert.Equal(t, "Include the order number in the transfer remarks", data["instructions"])

	topUp := model.GetTopUpByTradeNo(tradeNo)
	require.NotNil(t, topUp)
	assert.Equal(t, 401, topUp.UserId)
	assert.Equal(t, model.PaymentMethodBankTransfer, topUp.PaymentMethod)
	assert.Equal(t, model.PaymentProviderBankTransfer, topUp.PaymentProvider)
	assert.Equal(t, common.TopUpStatusPending, topUp.Status)
	assert.Equal(t, int64(2), topUp.Amount)
	detail := model.GetBankTransferDetailByTradeNo(tradeNo)
	require.NotNil(t, detail)
	assert.Equal(t, int64(200), detail.PayAmountFen)
	assert.Equal(t, "Example Receiving Co", detail.ReceiverAccountName)
	assert.Empty(t, detail.ReviewStatus)

	// 管理员后续修改或清空收款配置后，订单详情仍返回创建时的账户与说明快照。
	setting.BankTransferAccountName = "Changed Receiving Co"
	setting.BankTransferBankName = "Changed Bank"
	setting.BankTransferAccountNumber = "6222029999999999999"
	setting.BankTransferBankCode = ""
	setting.BankTransferInstructions = ""
	orderResponse := callBankTransferOrder(t, 401, tradeNo)
	require.Equal(t, true, orderResponse["success"], fmt.Sprint(orderResponse))
	orderData := orderResponse["data"].(map[string]any)
	receiver = orderData["receiver"].(map[string]any)
	assert.Equal(t, "Example Receiving Co", receiver["account_name"])
	assert.Equal(t, "Example Bank", receiver["bank_name"])
	assert.Equal(t, "6222021234567890123", receiver["account_number"])
	assert.Equal(t, "102100099996", receiver["bank_code"])
	assert.Equal(t, "Include the order number in the transfer remarks", orderData["instructions"])

	setting.BankTransferAccountName = ""
	setting.BankTransferBankName = ""
	setting.BankTransferAccountNumber = ""
	setting.BankTransferBankCode = ""
	setting.BankTransferInstructions = ""
	orderResponse = callBankTransferOrder(t, 401, tradeNo)
	require.Equal(t, true, orderResponse["success"], fmt.Sprint(orderResponse))
	orderData = orderResponse["data"].(map[string]any)
	receiver = orderData["receiver"].(map[string]any)
	assert.Equal(t, "Example Receiving Co", receiver["account_name"])
	assert.Equal(t, "Example Bank", receiver["bank_name"])
	assert.Equal(t, "6222021234567890123", receiver["account_number"])
	assert.Equal(t, "102100099996", receiver["bank_code"])
	assert.Equal(t, "Include the order number in the transfer remarks", orderData["instructions"])
}

func TestBankTransferSubmitReviewReceiptAndIsolation(t *testing.T) {
	setupBankTransferTest(t)
	insertAlipayControllerTestUser(t, 402, 0)
	insertAlipayControllerTestUser(t, 403, 0)
	insertAlipayControllerTestUser(t, 404, 0)

	payResponse := callBankTransferPay(t, 402, 2)
	require.Equal(t, "success", payResponse["message"], fmt.Sprint(payResponse))
	payData := payResponse["data"].(map[string]any)
	tradeNo := payData["trade_no"].(string)
	receiptDir := bankTransferReceiptDir()

	// 回单内容与扩展名不匹配、超过大小限制、缺少付款公司均拒绝且不写文件。
	_, response := bankTransferSubmitAndParse(t, 402, tradeNo, map[string]string{"payer_company": "Payer Co"}, "fake.png", []byte("not an image"))
	assert.Equal(t, bankTransferReceiptInvalidMessage, response["message_key"])
	_, response = bankTransferSubmitAndParse(t, 402, tradeNo, map[string]string{"payer_company": "Payer Co"}, "big.png", append(validPNGBytes(""), make([]byte, bankTransferReceiptMaxBytes)...))
	assert.Equal(t, bankTransferReceiptInvalidMessage, response["message_key"])
	_, response = bankTransferSubmitAndParse(t, 402, tradeNo, map[string]string{}, "valid.png", validPNGBytes("valid"))
	assert.Equal(t, "Payer company is required", response["message_key"])
	entries, err := os.ReadDir(receiptDir)
	require.NoError(t, err)
	assert.Empty(t, entries)

	// 非法文件路径访问必须拒绝。
	require.NoError(t, model.DB.Model(&model.BankTransferOrderDetail{}).
		Where("trade_no = ?", tradeNo).Update("receipt_file_name", "../secret.txt").Error)
	traversalResponse := callBankTransferReceipt(t, GetBankTransferReceipt, 402, tradeNo)
	assert.Contains(t, traversalResponse.Body.String(), `"success":false`)
	require.NoError(t, model.DB.Model(&model.BankTransferOrderDetail{}).
		Where("trade_no = ?", tradeNo).Update("receipt_file_name", "").Error)

	// 管理员异步通知不应包含完整银行账号。
	var mutex sync.Mutex
	var notifications []map[string]any
	webhookServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		if common.DecodeJson(r.Body, &payload) == nil {
			mutex.Lock()
			notifications = append(notifications, payload)
			mutex.Unlock()
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer webhookServer.Close()
	insertRefundNotificationAdmin(t, 901, "bank-admin-en", "en", webhookServer.URL+"/notify")
	insertRefundNotificationAdmin(t, 902, "bank-admin-zh", "zhCN", webhookServer.URL+"/notify")

	pngContent := validPNGBytes("first-valid-png")
	status, submitResponse := bankTransferSubmitAndParse(t, 402, tradeNo, map[string]string{
		"payer_company": "Payer Co",
		"payer_bank":    "Payer Bank",
		"bank_txn_no":   "USER-TXN-1",
		"invoice_title": "Invoice Title",
		"tax_no":        "TAX-001",
		"invoice_email": "invoice@example.com",
	}, "receipt.png", pngContent)
	require.Equal(t, http.StatusOK, status)
	require.Equal(t, "success", submitResponse["message"], fmt.Sprint(submitResponse))
	submitData := submitResponse["data"].(map[string]any)
	assert.Equal(t, "pending", submitData["review_status"])
	assert.Equal(t, true, submitData["submitted"])
	assert.Equal(t, false, submitData["can_submit"])
	bankTransferNotifies.Wait()
	mutex.Lock()
	require.NotEmpty(t, notifications)
	for _, payload := range notifications {
		assert.Equal(t, "topup_bank_transfer", payload["type"])
		content := fmt.Sprint(payload["content"])
		assert.Contains(t, content, tradeNo)
		assert.Contains(t, content, "Payer Co")
		assert.NotContains(t, content, setting.BankTransferAccountNumber)
	}
	mutex.Unlock()

	detail := model.GetBankTransferDetailByTradeNo(tradeNo)
	require.NotNil(t, detail)
	assert.Equal(t, model.BankTransferReviewStatusPending, detail.ReviewStatus)
	assert.True(t, isSafeBankTransferReceiptFileName(detail.ReceiptFileName))
	assert.True(t, strings.HasSuffix(detail.ReceiptFileName, ".png"))
	firstFileName := detail.ReceiptFileName
	_, err = os.Stat(filepath.Join(receiptDir, firstFileName))
	require.NoError(t, err)

	// 本人可查看回单并带安全响应头；其他用户不可访问，管理员可查看。
	ownerReceipt := callBankTransferReceipt(t, GetBankTransferReceipt, 402, tradeNo)
	assert.Equal(t, http.StatusOK, ownerReceipt.Code)
	assert.Equal(t, "nosniff", ownerReceipt.Header().Get("X-Content-Type-Options"))
	assert.Equal(t, "private, no-store", ownerReceipt.Header().Get("Cache-Control"))
	assert.Equal(t, "image/png", ownerReceipt.Header().Get("Content-Type"))
	assert.Equal(t, pngContent, ownerReceipt.Body.Bytes())
	otherReceipt := callBankTransferReceipt(t, GetBankTransferReceipt, 403, tradeNo)
	assert.Contains(t, otherReceipt.Body.String(), `"success":false`)
	adminReceipt := callBankTransferReceipt(t, AdminGetBankTransferReceipt, 901, tradeNo)
	assert.Equal(t, http.StatusOK, adminReceipt.Code)
	assert.Equal(t, pngContent, adminReceipt.Body.Bytes())

	// 管理员列表、待审核数量与拒绝流程。
	listResponse := callBankTransferJSON(t, http.MethodGet, GetBankTransferRequests, 901, "bank-admin", "/api/admin/topup/bank-transfer/requests?status=pending&keyword="+tradeNo, nil)
	require.Equal(t, true, listResponse["success"])
	listData := listResponse["data"].(map[string]any)
	assert.Equal(t, float64(1), listData["total"])
	items := listData["items"].([]any)
	require.Len(t, items, 1)
	item := items[0].(map[string]any)
	assert.Equal(t, "alipay-user-402", item["username"])
	bankInfo := item["bank_transfer"].(map[string]any)
	assert.Equal(t, "Payer Co", bankInfo["payer_company"])
	countResponse := callBankTransferJSON(t, http.MethodGet, GetBankTransferPendingCount, 901, "bank-admin", "/api/admin/topup/bank-transfer/pending_count", nil)
	assert.Equal(t, float64(1), countResponse["data"])

	rejectResponse := callBankTransferJSON(t, http.MethodPost, RejectBankTransfer, 9001, "bank-admin", "/api/admin/topup/bank-transfer/reject", map[string]any{
		"trade_no": tradeNo,
		"reason":   "Receipt is unclear",
	})
	require.Equal(t, true, rejectResponse["success"], fmt.Sprint(rejectResponse))
	assert.Equal(t, common.TopUpStatusFailed, model.GetTopUpByTradeNo(tradeNo).Status)
	assert.Equal(t, model.BankTransferReviewStatusRejected, model.GetBankTransferDetailByTradeNo(tradeNo).ReviewStatus)
	assert.Equal(t, "Receipt is unclear", model.GetBankTransferDetailByTradeNo(tradeNo).RejectReason)
	assert.Equal(t, 0, getUserQuotaInControllerTest(t, 402))
	assert.EqualValues(t, 1, countAuditAction(t, "user.topup_bank_transfer_reject"))

	orderResponse := callBankTransferOrder(t, 402, tradeNo)
	require.Equal(t, true, orderResponse["success"])
	orderData := orderResponse["data"].(map[string]any)
	assert.Equal(t, "Receipt is unclear", orderData["reject_reason"])
	assert.Equal(t, true, orderData["can_submit"])

	// 拒绝后重新提交：旧回单在事务成功后被删除，新回单生效并恢复待审核。
	newPNG := validPNGBytes("second-valid-png")
	_, submitResponse = bankTransferSubmitAndParse(t, 402, tradeNo, map[string]string{
		"payer_company": "Updated Payer Co",
	}, "new-receipt.png", newPNG)
	require.Equal(t, "success", submitResponse["message"], fmt.Sprint(submitResponse))
	bankTransferNotifies.Wait()
	detail = model.GetBankTransferDetailByTradeNo(tradeNo)
	assert.Equal(t, model.BankTransferReviewStatusPending, detail.ReviewStatus)
	assert.Empty(t, detail.RejectReason)
	assert.Equal(t, "Updated Payer Co", detail.PayerCompany)
	assert.NotEqual(t, firstFileName, detail.ReceiptFileName)
	_, err = os.Stat(filepath.Join(receiptDir, firstFileName))
	assert.True(t, os.IsNotExist(err))
	_, err = os.Stat(filepath.Join(receiptDir, detail.ReceiptFileName))
	require.NoError(t, err)

	// 到账金额不匹配拒绝通过且保持待审核；金额一致后入账一次。
	approveResponse := callBankTransferJSON(t, http.MethodPost, ApproveBankTransfer, 9001, "bank-admin", "/api/admin/topup/bank-transfer/approve", map[string]any{
		"trade_no":        tradeNo,
		"received_amount": "1.99",
		"bank_txn_no":     "BANK-TXN-402",
		"remark":          "checked",
	})
	assert.Equal(t, false, approveResponse["success"])
	assert.Equal(t, common.TopUpStatusPending, model.GetTopUpByTradeNo(tradeNo).Status)
	assert.Equal(t, 0, getUserQuotaInControllerTest(t, 402))

	approveResponse = callBankTransferJSON(t, http.MethodPost, ApproveBankTransfer, 9001, "bank-admin", "/api/admin/topup/bank-transfer/approve", map[string]any{
		"trade_no":        tradeNo,
		"received_amount": "2.00",
		"bank_txn_no":     "BANK-TXN-402",
		"remark":          "checked",
	})
	require.Equal(t, true, approveResponse["success"], fmt.Sprint(approveResponse))
	assert.Equal(t, common.TopUpStatusSuccess, model.GetTopUpByTradeNo(tradeNo).Status)
	assert.Equal(t, model.BankTransferReviewStatusApproved, model.GetBankTransferDetailByTradeNo(tradeNo).ReviewStatus)
	assert.Equal(t, 2, getUserQuotaInControllerTest(t, 402))
	assert.EqualValues(t, 1, countAuditAction(t, "user.topup_bank_transfer_approve"))

	duplicateResponse := callBankTransferJSON(t, http.MethodPost, ApproveBankTransfer, 9001, "bank-admin", "/api/admin/topup/bank-transfer/approve", map[string]any{
		"trade_no":        tradeNo,
		"received_amount": "2.00",
		"bank_txn_no":     "BANK-TXN-402",
		"remark":          "checked",
	})
	require.Equal(t, true, duplicateResponse["success"], fmt.Sprint(duplicateResponse))
	assert.Equal(t, 2, getUserQuotaInControllerTest(t, 402))
	var claimCount int64
	require.NoError(t, model.DB.Model(&model.BankTransferBankTxnClaim{}).Count(&claimCount).Error)
	assert.EqualValues(t, 1, claimCount)

	// 同一银行流水号不能用于另一笔订单。
	secondPay := callBankTransferPay(t, 403, 2)
	secondTradeNo := secondPay["data"].(map[string]any)["trade_no"].(string)
	_, submitResponse = bankTransferSubmitAndParse(t, 403, secondTradeNo, map[string]string{"payer_company": "Second Payer"}, "second.png", validPNGBytes("third-valid-png"))
	require.Equal(t, "success", submitResponse["message"], fmt.Sprint(submitResponse))
	bankTransferNotifies.Wait()
	dupTxnResponse := callBankTransferJSON(t, http.MethodPost, ApproveBankTransfer, 9001, "bank-admin", "/api/admin/topup/bank-transfer/approve", map[string]any{
		"trade_no":        secondTradeNo,
		"received_amount": "2.00",
		"bank_txn_no":     " bank-txn-402 ",
	})
	assert.Equal(t, false, dupTxnResponse["success"])
	assert.Equal(t, "Bank transaction number has already been used", dupTxnResponse["message_key"])
	assert.Equal(t, common.TopUpStatusPending, model.GetTopUpByTradeNo(secondTradeNo).Status)
	assert.Equal(t, 0, getUserQuotaInControllerTest(t, 403))
	require.NoError(t, model.DB.Model(&model.BankTransferBankTxnClaim{}).Count(&claimCount).Error)
	assert.EqualValues(t, 1, claimCount)

	// 通用补单与退款接口不得处理公对公订单。
	completeResponse := callBankTransferJSON(t, http.MethodPost, AdminCompleteTopUp, 9001, "bank-admin", "/api/user/topup/complete", map[string]any{"trade_no": secondTradeNo, "force": true})
	assert.NotEqual(t, true, completeResponse["success"])
	assert.Equal(t, common.TopUpStatusPending, model.GetTopUpByTradeNo(secondTradeNo).Status)
	assert.Equal(t, 0, getUserQuotaInControllerTest(t, 403))
	refundResponse := callBankTransferJSON(t, http.MethodPost, ApplyAlipayTopUpRefund, 403, "user", "/api/user/topup/refund/apply", map[string]any{"trade_no": secondTradeNo})
	assert.NotEqual(t, true, refundResponse["success"])
	refundList := callBankTransferJSON(t, http.MethodGet, GetAlipayTopUpRefundRequests, 9001, "bank-admin", "/api/user/topup/refund/requests", nil)
	require.Equal(t, true, refundList["success"])
	assert.Equal(t, float64(0), refundList["data"].(map[string]any)["total"])

	// 订单本人可看到长期历史订单与对公摘要；其他用户不可见。
	insertTimeResponse := callBankTransferJSON(t, http.MethodGet, GetUserTopUps, 402, "user", "/api/user/topup/self", nil)
	require.Equal(t, true, insertTimeResponse["success"])
	historyData := insertTimeResponse["data"].(map[string]any)
	assert.Equal(t, float64(1), historyData["total"])
	historyItems := historyData["items"].([]any)
	require.Len(t, historyItems, 1)
	historyItem := historyItems[0].(map[string]any)
	bt := historyItem["bank_transfer"].(map[string]any)
	assert.Equal(t, "approved", bt["review_status"])
	assert.Nil(t, bt["payer_company"])

}

func TestBankTransferAdminListHidesUnsubmittedOrders(t *testing.T) {
	setupBankTransferTest(t)
	insertAlipayControllerTestUser(t, 405, 0)
	insertAlipayControllerTestUser(t, 406, 0)

	listRequests := func(status string) map[string]any {
		path := "/api/admin/topup/bank-transfer/requests"
		if status != "" {
			path += "?status=" + status
		}
		response := callBankTransferJSON(t, http.MethodGet, GetBankTransferRequests, 9001, "bank-admin", path, nil)
		require.Equal(t, true, response["success"], fmt.Sprint(response))
		return response["data"].(map[string]any)
	}
	pendingCount := func() float64 {
		response := callBankTransferJSON(t, http.MethodGet, GetBankTransferPendingCount, 9001, "bank-admin", "/api/admin/topup/bank-transfer/pending_count", nil)
		require.Equal(t, true, response["success"], fmt.Sprint(response))
		return response["data"].(float64)
	}

	unsubmittedPay := callBankTransferPay(t, 405, 2)
	require.Equal(t, "success", unsubmittedPay["message"], fmt.Sprint(unsubmittedPay))
	unsubmittedTradeNo := unsubmittedPay["data"].(map[string]any)["trade_no"].(string)

	// 未提交订单不出现在管理员任何状态列表与待审核数量中，但用户历史仍可见。
	assert.EqualValues(t, 0, listRequests("")["total"])
	assert.EqualValues(t, 0, listRequests("pending")["total"])
	assert.EqualValues(t, 0, listRequests("approved")["total"])
	assert.EqualValues(t, 0, listRequests("rejected")["total"])
	assert.Zero(t, pendingCount())
	historyResponse := callBankTransferJSON(t, http.MethodGet, GetUserTopUps, 405, "user", "/api/user/topup/self", nil)
	require.Equal(t, true, historyResponse["success"], fmt.Sprint(historyResponse))
	historyData := historyResponse["data"].(map[string]any)
	assert.EqualValues(t, 1, historyData["total"])
	historyItems := historyData["items"].([]any)
	require.Len(t, historyItems, 1)
	assert.Equal(t, unsubmittedTradeNo, historyItems[0].(map[string]any)["trade_no"])

	// 提交后进入待审核列表与计数。
	_, submitResponse := bankTransferSubmitAndParse(t, 405, unsubmittedTradeNo, map[string]string{
		"payer_company": "Payer 405",
		"bank_txn_no":   "TXN-405",
	}, "receipt-405.png", validPNGBytes("receipt-405"))
	require.Equal(t, "success", submitResponse["message"], fmt.Sprint(submitResponse))
	bankTransferNotifies.Wait()
	assert.EqualValues(t, 1, listRequests("")["total"])
	assert.EqualValues(t, 1, listRequests("pending")["total"])
	assert.EqualValues(t, 0, listRequests("approved")["total"])
	assert.EqualValues(t, 0, listRequests("rejected")["total"])
	assert.EqualValues(t, 1, pendingCount())

	approveResponse := callBankTransferJSON(t, http.MethodPost, ApproveBankTransfer, 9001, "bank-admin", "/api/admin/topup/bank-transfer/approve", map[string]any{
		"trade_no":        unsubmittedTradeNo,
		"received_amount": "2.00",
		"bank_txn_no":     "TXN-405",
	})
	require.Equal(t, true, approveResponse["success"], fmt.Sprint(approveResponse))
	assert.EqualValues(t, 0, listRequests("pending")["total"])
	assert.EqualValues(t, 1, listRequests("approved")["total"])
	assert.EqualValues(t, 0, listRequests("rejected")["total"])
	assert.Zero(t, pendingCount())

	// 另一用户提交后拒绝，仅出现在已拒绝列表。
	secondPay := callBankTransferPay(t, 406, 2)
	secondTradeNo := secondPay["data"].(map[string]any)["trade_no"].(string)
	_, submitResponse = bankTransferSubmitAndParse(t, 406, secondTradeNo, map[string]string{
		"payer_company": "Payer 406",
		"bank_txn_no":   "TXN-406",
	}, "receipt-406.png", validPNGBytes("receipt-406"))
	require.Equal(t, "success", submitResponse["message"], fmt.Sprint(submitResponse))
	bankTransferNotifies.Wait()
	rejectResponse := callBankTransferJSON(t, http.MethodPost, RejectBankTransfer, 9001, "bank-admin", "/api/admin/topup/bank-transfer/reject", map[string]any{
		"trade_no": secondTradeNo,
		"reason":   "Receipt mismatch",
	})
	require.Equal(t, true, rejectResponse["success"], fmt.Sprint(rejectResponse))
	assert.EqualValues(t, 2, listRequests("")["total"])
	assert.EqualValues(t, 0, listRequests("pending")["total"])
	assert.EqualValues(t, 1, listRequests("approved")["total"])
	assert.EqualValues(t, 1, listRequests("rejected")["total"])
	assert.Zero(t, pendingCount())
}

func TestBankTransferCloseUnsubmittedOrderAndConcurrency(t *testing.T) {
	setupBankTransferTest(t)
	insertAlipayControllerTestUser(t, 407, 0)
	insertAlipayControllerTestUser(t, 408, 0)

	callClose := func(userId int, tradeNo string) map[string]any {
		return callBankTransferJSON(t, http.MethodPost, CloseBankTransferOrder, userId, "user", "/api/user/bank-transfer/close", map[string]any{"trade_no": tradeNo})
	}

	payResponse := callBankTransferPay(t, 407, 2)
	require.Equal(t, "success", payResponse["message"], fmt.Sprint(payResponse))
	tradeNo := payResponse["data"].(map[string]any)["trade_no"].(string)

	// 非本人不能关闭。
	response := callClose(408, tradeNo)
	assert.NotEqual(t, true, response["success"])
	assert.Equal(t, "Bank transfer order does not exist", response["message_key"])
	assert.Equal(t, common.TopUpStatusPending, model.GetTopUpByTradeNo(tradeNo).Status)

	// 未提交订单可关闭；重复关闭幂等。
	response = callClose(407, tradeNo)
	require.Equal(t, true, response["success"], fmt.Sprint(response))
	assert.Equal(t, common.TopUpStatusClosed, response["data"].(map[string]any)["status"])
	assert.Equal(t, common.TopUpStatusClosed, model.GetTopUpByTradeNo(tradeNo).Status)
	assert.Equal(t, 0, getUserQuotaInControllerTest(t, 407))
	response = callClose(407, tradeNo)
	require.Equal(t, true, response["success"], fmt.Sprint(response))
	assert.Equal(t, common.TopUpStatusClosed, response["data"].(map[string]any)["status"])

	// 关闭后不出现在管理员对公列表/待审核计数，但用户历史仍可见。
	listResponse := callBankTransferJSON(t, http.MethodGet, GetBankTransferRequests, 9001, "bank-admin", "/api/admin/topup/bank-transfer/requests", nil)
	require.Equal(t, true, listResponse["success"])
	assert.EqualValues(t, 0, listResponse["data"].(map[string]any)["total"])
	countResponse := callBankTransferJSON(t, http.MethodGet, GetBankTransferPendingCount, 9001, "bank-admin", "/api/admin/topup/bank-transfer/pending_count", nil)
	require.Equal(t, true, countResponse["success"])
	assert.Zero(t, countResponse["data"])
	historyResponse := callBankTransferJSON(t, http.MethodGet, GetUserTopUps, 407, "user", "/api/user/topup/self", nil)
	require.Equal(t, true, historyResponse["success"])
	historyData := historyResponse["data"].(map[string]any)
	assert.EqualValues(t, 1, historyData["total"])
	historyItem := historyData["items"].([]any)[0].(map[string]any)
	assert.Equal(t, tradeNo, historyItem["trade_no"])
	assert.Equal(t, common.TopUpStatusClosed, historyItem["status"])

	// 关闭后不能再提交回单。
	_, submitResponse := bankTransferSubmitAndParse(t, 407, tradeNo, map[string]string{"payer_company": "Late Payer"}, "late.png", validPNGBytes("closed"))
	assert.Equal(t, "error", submitResponse["message"])
	assert.Equal(t, "Bank transfer order cannot be submitted in its current status", submitResponse["message_key"])
	assert.Equal(t, common.TopUpStatusClosed, model.GetTopUpByTradeNo(tradeNo).Status)
	assert.Empty(t, model.GetBankTransferDetailByTradeNo(tradeNo).ReviewStatus)

	// 已提交待审核与已拒绝订单不能关闭。
	submittedPay := callBankTransferPay(t, 407, 2)
	submittedTradeNo := submittedPay["data"].(map[string]any)["trade_no"].(string)
	_, submitResponse = bankTransferSubmitAndParse(t, 407, submittedTradeNo, map[string]string{"payer_company": "Payer 407"}, "receipt.png", validPNGBytes("submitted"))
	require.Equal(t, "success", submitResponse["message"], fmt.Sprint(submitResponse))
	bankTransferNotifies.Wait()
	response = callClose(407, submittedTradeNo)
	assert.NotEqual(t, true, response["success"])
	assert.Equal(t, "Only unsubmitted bank transfer orders can be closed", response["message_key"])
	assert.Equal(t, common.TopUpStatusPending, model.GetTopUpByTradeNo(submittedTradeNo).Status)
	rejectResponse := callBankTransferJSON(t, http.MethodPost, RejectBankTransfer, 9001, "bank-admin", "/api/admin/topup/bank-transfer/reject", map[string]any{
		"trade_no": submittedTradeNo,
		"reason":   "Invalid receipt",
	})
	require.Equalf(t, true, rejectResponse["success"], "%+v", rejectResponse)
	response = callClose(407, submittedTradeNo)
	assert.NotEqual(t, true, response["success"])
	assert.Equal(t, "Only unsubmitted bank transfer orders can be closed", response["message_key"])
	assert.Equal(t, common.TopUpStatusFailed, model.GetTopUpByTradeNo(submittedTradeNo).Status)

	// 已通过订单不能关闭。
	approvedPay := callBankTransferPay(t, 408, 2)
	approvedTradeNo := approvedPay["data"].(map[string]any)["trade_no"].(string)
	_, submitResponse = bankTransferSubmitAndParse(t, 408, approvedTradeNo, map[string]string{
		"payer_company": "Payer 408",
		"bank_txn_no":   "TXN-CLOSE-408",
	}, "approved.png", validPNGBytes("approved"))
	require.Equal(t, "success", submitResponse["message"], fmt.Sprint(submitResponse))
	bankTransferNotifies.Wait()
	approveResponse := callBankTransferJSON(t, http.MethodPost, ApproveBankTransfer, 9001, "bank-admin", "/api/admin/topup/bank-transfer/approve", map[string]any{
		"trade_no":        approvedTradeNo,
		"received_amount": "2.00",
		"bank_txn_no":     "TXN-CLOSE-408",
	})
	require.Equal(t, true, approveResponse["success"], fmt.Sprint(approveResponse))
	response = callClose(408, approvedTradeNo)
	assert.NotEqual(t, true, response["success"])
	assert.Equal(t, "Only unsubmitted bank transfer orders can be closed", response["message_key"])
	assert.Equal(t, common.TopUpStatusSuccess, model.GetTopUpByTradeNo(approvedTradeNo).Status)

	// 关闭与提交回单并发时只能一方成功。
	racePay := callBankTransferPay(t, 407, 2)
	raceTradeNo := racePay["data"].(map[string]any)["trade_no"].(string)
	submission := model.BankTransferSubmission{
		PayerCompany:    "Race Payer",
		ReceiptFileName: "receipt.png",
		ReceiptSize:     100,
	}
	closeErrCh := make(chan error, 1)
	submitErrCh := make(chan error, 1)
	var wg sync.WaitGroup
	wg.Go(func() {
		_, _, err := model.CloseBankTransferOrder(407, raceTradeNo)
		closeErrCh <- err
	})
	wg.Go(func() {
		_, _, _, err := model.SubmitBankTransferOrder(407, raceTradeNo, submission)
		submitErrCh <- err
	})
	wg.Wait()
	close(closeErrCh)
	close(submitErrCh)
	closeErr := <-closeErrCh
	submitErr := <-submitErrCh
	assert.True(t, (closeErr == nil) != (submitErr == nil), "closeErr=%v submitErr=%v", closeErr, submitErr)
	raceTopUp := model.GetTopUpByTradeNo(raceTradeNo)
	raceDetail := model.GetBankTransferDetailByTradeNo(raceTradeNo)
	if closeErr == nil {
		assert.Error(t, submitErr)
		assert.Equal(t, common.TopUpStatusClosed, raceTopUp.Status)
		assert.Empty(t, raceDetail.ReviewStatus)
	} else {
		assert.NoError(t, submitErr)
		assert.Equal(t, common.TopUpStatusPending, raceTopUp.Status)
		assert.Equal(t, model.BankTransferReviewStatusPending, raceDetail.ReviewStatus)
	}
	assert.Equal(t, 0, getUserQuotaInControllerTest(t, 407))
}
