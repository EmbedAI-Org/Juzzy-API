package controller

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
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
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"github.com/thanhpk/randstr"
)

const (
	bankTransferReceiptMaxBytes = 5 << 20
	bankTransferRequestMaxBytes = bankTransferReceiptMaxBytes + (1 << 20)

	bankTransferReceiptDirEnv     = "BANK_TRANSFER_RECEIPT_DIR"
	bankTransferDefaultReceiptDir = "data/bank_transfer_receipts"

	bankTransferEnterpriseVerificationReason  = "enterprise_verification_required"
	bankTransferEnterpriseVerificationMessage = "Tip: Please complete enterprise verification first. After approval, you can make bank transfer payments."
	bankTransferUnavailableMessage            = "Bank transfer top-up is not available for your account"
	bankTransferReceiptInvalidMessage         = "Payment receipt must be a JPEG, PNG, or PDF file up to 5MB"
)

var (
	bankTransferNotifies       sync.WaitGroup
	bankTransferNotifyTimeout  = 10 * time.Second
	bankTransferReceiptFileErr = errors.New("invalid bank transfer receipt file")

	// bankTransferEligibilityProvider 便于测试注入企业资格校验结果。
	// 默认所有用户可用；未来企业实名认证/账户等级校验统一接入 getBankTransferEligibility，
	// 返回 false 时必须返回稳定 reason code（如 enterprise_verification_required），
	// 调用点包括 GetTopUpInfo、RequestBankTransferPay 和 SubmitBankTransferOrder。
	bankTransferEligibilityProvider = func(userId int) (bool, string) {
		return true, ""
	}
)

// getBankTransferEligibility 返回用户是否具备公对公转账资格。
// 当前阶段所有用户可用；后续接入企业实名认证/账户等级时，在此处校验并返回稳定的
// reason code（例如 enterprise_verification_required），无需修改前端资格判断逻辑。
func getBankTransferEligibility(userId int) (eligible bool, reason string) {
	return bankTransferEligibilityProvider(userId)
}

func bankTransferEligibilityError(reason string) error {
	switch strings.TrimSpace(reason) {
	case bankTransferEnterpriseVerificationReason:
		return common.NewMessage(bankTransferEnterpriseVerificationMessage)
	default:
		return common.NewMessage(bankTransferUnavailableMessage)
	}
}

func getBankTransferMinTopup() int64 {
	minTopup := setting.BankTransferMinTopUp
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

// bankTransferReceiptDir 返回回单私有存储目录（可通过 BANK_TRANSFER_RECEIPT_DIR 配置）。
// 多实例部署时，该目录必须挂载到所有实例共享的私有持久化存储；上传先写临时文件再
// 原子重命名，读取只接受数据库保存的随机文件名，避免路径穿越和半写文件。
func bankTransferReceiptDir() string {
	if dir := strings.TrimSpace(os.Getenv(bankTransferReceiptDirEnv)); dir != "" {
		return dir
	}
	return bankTransferDefaultReceiptDir
}

func isSafeBankTransferReceiptFileName(name string) bool {
	return name != "" &&
		len(name) <= 128 &&
		filepath.Base(name) == name &&
		!strings.ContainsAny(name, `/\`) &&
		!strings.Contains(name, "..")
}

func resolveBankTransferReceiptPath(name string) (string, error) {
	if !isSafeBankTransferReceiptFileName(name) {
		return "", bankTransferReceiptFileErr
	}
	base, err := filepath.Abs(bankTransferReceiptDir())
	if err != nil {
		return "", err
	}
	full := filepath.Join(base, name)
	rel, err := filepath.Rel(base, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", bankTransferReceiptFileErr
	}
	return full, nil
}

func bankTransferReceiverData() gin.H {
	return gin.H{
		"account_name":   strings.TrimSpace(setting.BankTransferAccountName),
		"bank_name":      strings.TrimSpace(setting.BankTransferBankName),
		"account_number": strings.TrimSpace(setting.BankTransferAccountNumber),
		"bank_code":      strings.TrimSpace(setting.BankTransferBankCode),
	}
}

func currentBankTransferReceiverSnapshot() model.BankTransferReceiverSnapshot {
	return model.BankTransferReceiverSnapshot{
		AccountName:   strings.TrimSpace(setting.BankTransferAccountName),
		BankName:      strings.TrimSpace(setting.BankTransferBankName),
		AccountNumber: strings.TrimSpace(setting.BankTransferAccountNumber),
		BankCode:      strings.TrimSpace(setting.BankTransferBankCode),
		Instructions:  strings.TrimSpace(setting.BankTransferInstructions),
	}
}

func bankTransferCanSubmit(topUp *model.TopUp, detail *model.BankTransferOrderDetail) bool {
	if topUp == nil || detail == nil {
		return false
	}
	return (topUp.Status == common.TopUpStatusPending && detail.ReviewStatus == "") ||
		(topUp.Status == common.TopUpStatusFailed && detail.ReviewStatus == model.BankTransferReviewStatusRejected)
}

func buildBankTransferOrderData(topUp *model.TopUp, detail *model.BankTransferOrderDetail) gin.H {
	if topUp == nil {
		return gin.H{}
	}
	receiver := bankTransferReceiverData()
	instructions := strings.TrimSpace(setting.BankTransferInstructions)
	if detail != nil && (detail.ReceiverAccountName != "" ||
		detail.ReceiverBankName != "" ||
		detail.ReceiverAccountNumber != "" ||
		detail.ReceiverBankCode != "" ||
		detail.ReceiverInstructions != "") {
		// 优先返回下单时冻结的收款信息快照，避免管理员后续修改配置影响旧订单。
		receiver = gin.H{
			"account_name":   detail.ReceiverAccountName,
			"bank_name":      detail.ReceiverBankName,
			"account_number": detail.ReceiverAccountNumber,
			"bank_code":      detail.ReceiverBankCode,
		}
		instructions = detail.ReceiverInstructions
	}
	data := gin.H{
		"trade_no":      topUp.TradeNo,
		"status":        topUp.Status,
		"pay_money":     fmt.Sprintf("%.2f", topUp.Money),
		"create_time":   topUp.CreateTime,
		"complete_time": topUp.CompleteTime,
		"receiver":      receiver,
		"instructions":  instructions,
		"can_submit":    false,
		"submitted":     false,
	}
	if detail != nil {
		data["review_status"] = detail.ReviewStatus
		data["reject_reason"] = detail.RejectReason
		data["pay_amount_fen"] = detail.PayAmountFen
		data["submitted_at"] = detail.SubmittedAt
		data["reviewed_at"] = detail.ReviewedAt
		data["submitted"] = detail.SubmittedAt > 0 || detail.ReviewStatus != ""
		data["can_submit"] = bankTransferCanSubmit(topUp, detail)
		data["payer_company"] = detail.PayerCompany
		data["payer_bank"] = detail.PayerBank
		data["bank_txn_no"] = detail.BankTxnNo
		data["invoice_title"] = detail.InvoiceTitle
		data["tax_no"] = detail.TaxNo
		data["invoice_email"] = detail.InvoiceEmail
		data["has_receipt"] = detail.ReceiptFileName != ""
		data["receipt_original_name"] = detail.ReceiptOriginalName
		data["receipt_mime"] = detail.ReceiptMime
		data["receipt_size"] = detail.ReceiptSize
	}
	return data
}

func bankTransferReceiptExt(mimeType string) string {
	switch mimeType {
	case "image/jpeg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "application/pdf":
		return ".pdf"
	default:
		return ""
	}
}

func sanitizeBankTransferReceiptName(name string) string {
	name = strings.ReplaceAll(strings.TrimSpace(name), `\`, "/")
	name = filepath.Base(name)
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, name)
	if name == "" || name == "." || name == "/" {
		return "receipt"
	}
	runes := []rune(name)
	if len(runes) > 120 {
		name = string(runes[:120])
	}
	return name
}

type bankTransferStoredReceipt struct {
	FileName     string
	OriginalName string
	Mime         string
	Size         int64
	SHA256       string
}

func saveBankTransferReceipt(data []byte, originalName string) (*bankTransferStoredReceipt, error) {
	if len(data) == 0 || len(data) > bankTransferReceiptMaxBytes {
		return nil, common.NewMessage(bankTransferReceiptInvalidMessage)
	}
	detected := http.DetectContentType(data)
	ext := bankTransferReceiptExt(detected)
	if ext == "" {
		return nil, common.NewMessage(bankTransferReceiptInvalidMessage)
	}
	dir := bankTransferReceiptDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	fileName := randstr.String(32) + ext
	temp, err := os.CreateTemp(dir, ".upload-*")
	if err != nil {
		return nil, err
	}
	tempName := temp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tempName)
		}
	}()
	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		return nil, err
	}
	if err := temp.Close(); err != nil {
		return nil, err
	}
	finalPath := filepath.Join(dir, fileName)
	if err := os.Rename(tempName, finalPath); err != nil {
		return nil, err
	}
	cleanup = false
	sum := sha256.Sum256(data)
	return &bankTransferStoredReceipt{
		FileName:     fileName,
		OriginalName: sanitizeBankTransferReceiptName(originalName),
		Mime:         detected,
		Size:         int64(len(data)),
		SHA256:       hex.EncodeToString(sum[:]),
	}, nil
}

func removeBankTransferReceiptFile(name string) {
	if !isSafeBankTransferReceiptFileName(name) {
		return
	}
	path, err := resolveBankTransferReceiptPath(name)
	if err != nil {
		return
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		common.SysLog(common.LogText("failed to remove bank transfer receipt file: %s", err.Error()))
	}
}

func serveBankTransferReceipt(c *gin.Context, detail *model.BankTransferOrderDetail) {
	if detail == nil || detail.ReceiptFileName == "" {
		common.ApiError(c, common.NewMessage("Payment receipt not found"))
		return
	}
	path, err := resolveBankTransferReceiptPath(detail.ReceiptFileName)
	if err != nil {
		common.ApiError(c, common.NewMessage("Payment receipt not found"))
		return
	}
	file, err := os.Open(path)
	if err != nil {
		common.ApiError(c, common.NewMessage("Payment receipt not found"))
		return
	}
	defer file.Close()
	stat, err := file.Stat()
	if err != nil || stat.IsDir() {
		common.ApiError(c, common.NewMessage("Payment receipt not found"))
		return
	}
	contentType := detail.ReceiptMime
	if bankTransferReceiptExt(contentType) == "" {
		contentType = "application/octet-stream"
	}
	originalName := sanitizeBankTransferReceiptName(detail.ReceiptOriginalName)
	disposition := mime.FormatMediaType("inline", map[string]string{"filename": originalName})
	if disposition == "" {
		disposition = "inline"
	}
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Cache-Control", "private, no-store")
	c.Header("Content-Type", contentType)
	c.Header("Content-Length", strconv.FormatInt(stat.Size(), 10))
	c.Header("Content-Disposition", disposition)
	c.Status(http.StatusOK)
	_, _ = io.Copy(c.Writer, file)
}

type BankTransferPayRequest struct {
	Amount int64 `json:"amount"`
}

// RequestBankTransferPay 创建公对公转账订单，不调用任何外部银行或支付接口。
func RequestBankTransferPay(c *gin.Context) {
	ctx := c.Request.Context()
	var req BankTransferPayRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		paymentError(c, common.NewMessage("Invalid parameters"))
		return
	}
	if !isBankTransferTopUpEnabled() {
		paymentError(c, common.NewMessage("Payment information has not been configured by administrator"))
		return
	}
	userId := c.GetInt("id")
	if eligible, reason := getBankTransferEligibility(userId); !eligible {
		paymentError(c, bankTransferEligibilityError(reason))
		return
	}
	minTopup := getBankTransferMinTopup()
	if req.Amount < minTopup {
		paymentError(c, common.NewMessage("Top-up amount cannot be less than {{min}}", map[string]any{"min": minTopup}))
		return
	}
	if rejectInvalidTopUpQuota(c, userId, req.Amount) {
		return
	}
	group, err := model.GetUserGroup(userId, true)
	if err != nil {
		paymentError(c, common.NewMessage("Failed to get the user group"))
		return
	}
	payMoney := getPayMoney(req.Amount, group)
	payAmount, payAmountFen, err := normalizeWechatPayAmount(payMoney)
	if err != nil {
		if err.Error() == "invalid payment amount" {
			paymentError(c, common.NewMessage("Invalid parameters"))
		} else {
			paymentError(c, common.NewMessage("Payment amount is too low"))
		}
		return
	}
	topUpAmount := req.Amount
	if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeTokens {
		topUpAmount = decimal.NewFromInt(req.Amount).
			Div(decimal.NewFromFloat(common.QuotaPerUnit)).
			IntPart()
	}
	topUp, detail, err := model.CreateBankTransferOrder(userId, topUpAmount, payAmount.InexactFloat64(), payAmountFen, currentBankTransferReceiverSnapshot())
	if err != nil {
		logger.LogError(ctx, common.LogText("Bank transfer failed to create order user_id=%d amount=%d error=%q", userId, req.Amount, err.Error()))
		paymentError(c, common.NewMessage("Failed to create order"))
		return
	}
	logger.LogInfo(ctx, common.LogText("Bank transfer order created user_id=%d trade_no=%s amount=%d pay_amount_fen=%d", userId, topUp.TradeNo, req.Amount, payAmountFen))
	c.JSON(http.StatusOK, gin.H{
		"message": "success",
		"data":    buildBankTransferOrderData(topUp, detail),
	})
}

// GetBankTransferOrder 返回本人公对公订单详情，供历史订单重新打开页内面板与查看回单状态。
func GetBankTransferOrder(c *gin.Context) {
	userId := c.GetInt("id")
	tradeNo := strings.TrimSpace(c.Param("trade_no"))
	if tradeNo == "" {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	topUp := model.GetTopUpByTradeNo(tradeNo)
	if topUp == nil || topUp.UserId != userId || topUp.PaymentProvider != model.PaymentProviderBankTransfer {
		common.ApiError(c, common.NewMessage("Bank transfer order does not exist"))
		return
	}
	detail := model.GetBankTransferDetailByTradeNo(tradeNo)
	if detail == nil {
		common.ApiError(c, common.NewMessage("Bank transfer order does not exist"))
		return
	}
	common.ApiSuccess(c, buildBankTransferOrderData(topUp, detail))
}

// SubmitBankTransferOrder 接收 multipart 回单与付款信息，首次提交或拒绝后重新提交。
func SubmitBankTransferOrder(c *gin.Context) {
	ctx := c.Request.Context()
	userId := c.GetInt("id")
	if eligible, reason := getBankTransferEligibility(userId); !eligible {
		paymentError(c, bankTransferEligibilityError(reason))
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, bankTransferRequestMaxBytes)
	if err := c.Request.ParseMultipartForm(32 << 20); err != nil {
		paymentError(c, common.NewMessage("Invalid parameters"))
		return
	}
	if c.Request.MultipartForm != nil {
		defer c.Request.MultipartForm.RemoveAll()
	}
	tradeNo := strings.TrimSpace(c.Request.FormValue("trade_no"))
	if tradeNo == "" {
		paymentError(c, common.NewMessage("Invalid parameters"))
		return
	}
	topUp := model.GetTopUpByTradeNo(tradeNo)
	if topUp == nil || topUp.UserId != userId || topUp.PaymentProvider != model.PaymentProviderBankTransfer {
		paymentError(c, common.NewMessage("Bank transfer order does not exist"))
		return
	}
	detail := model.GetBankTransferDetailByTradeNo(tradeNo)
	if detail == nil || !bankTransferCanSubmit(topUp, detail) {
		paymentError(c, common.NewMessage("Bank transfer order cannot be submitted in its current status"))
		return
	}
	payerCompany := strings.TrimSpace(c.Request.FormValue("payer_company"))
	if payerCompany == "" {
		paymentError(c, common.NewMessage("Payer company is required"))
		return
	}
	invoiceEmail := strings.TrimSpace(c.Request.FormValue("invoice_email"))
	fileHeader, err := c.FormFile("receipt")
	if err != nil || fileHeader == nil {
		paymentError(c, common.NewMessage("Payment receipt is required"))
		return
	}
	if fileHeader.Size <= 0 || fileHeader.Size > bankTransferReceiptMaxBytes {
		paymentError(c, common.NewMessage(bankTransferReceiptInvalidMessage))
		return
	}
	file, err := fileHeader.Open()
	if err != nil {
		paymentError(c, common.NewMessage(bankTransferReceiptInvalidMessage))
		return
	}
	data, err := io.ReadAll(io.LimitReader(file, bankTransferReceiptMaxBytes+1))
	_ = file.Close()
	if err != nil || len(data) == 0 || len(data) > bankTransferReceiptMaxBytes {
		paymentError(c, common.NewMessage(bankTransferReceiptInvalidMessage))
		return
	}
	stored, err := saveBankTransferReceipt(data, fileHeader.Filename)
	if err != nil {
		if commonErr, ok := err.(*common.Message); ok {
			paymentError(c, commonErr)
		} else {
			logger.LogError(ctx, common.LogText("Bank transfer failed to store receipt trade_no=%s error=%q", tradeNo, err.Error()))
			paymentError(c, common.NewMessage("Failed to save payment receipt"))
		}
		return
	}
	input := model.BankTransferSubmission{
		PayerCompany:        payerCompany,
		PayerBank:           strings.TrimSpace(c.Request.FormValue("payer_bank")),
		BankTxnNo:           strings.TrimSpace(c.Request.FormValue("bank_txn_no")),
		InvoiceTitle:        strings.TrimSpace(c.Request.FormValue("invoice_title")),
		TaxNo:               strings.TrimSpace(c.Request.FormValue("tax_no")),
		InvoiceEmail:        invoiceEmail,
		ReceiptFileName:     stored.FileName,
		ReceiptOriginalName: stored.OriginalName,
		ReceiptMime:         stored.Mime,
		ReceiptSize:         stored.Size,
		ReceiptSHA256:       stored.SHA256,
	}
	updatedTopUp, updatedDetail, oldFileName, err := model.SubmitBankTransferOrder(userId, tradeNo, input)
	if err != nil {
		removeBankTransferReceiptFile(stored.FileName)
		paymentError(c, err)
		return
	}
	if oldFileName != "" && oldFileName != stored.FileName {
		removeBankTransferReceiptFile(oldFileName)
	}
	logger.LogInfo(ctx, common.LogText("Bank transfer payment submitted user_id=%d trade_no=%s payer_company=%q", userId, tradeNo, input.PayerCompany))
	money := updatedTopUp.Money
	bankTransferNotifies.Go(func() {
		notifyBankTransferSubmitted(updatedTopUp.TradeNo, userId, money, input.PayerCompany)
	})
	c.JSON(http.StatusOK, gin.H{
		"message": "success",
		"data":    buildBankTransferOrderData(updatedTopUp, updatedDetail),
	})
}

func notifyBankTransferSubmitted(tradeNo string, userId int, money float64, payerCompany string) {
	user, err := model.GetUserById(userId, false)
	if err != nil {
		common.SysLog(common.LogText("failed to load bank transfer requester user_id=%d trade_no=%s: %s", userId, tradeNo, err.Error()))
		return
	}
	params := map[string]any{
		"TradeNo":      tradeNo,
		"Username":     user.Username,
		"UserId":       userId,
		"Amount":       fmt.Sprintf("%.2f", money),
		"PayerCompany": payerCompany,
	}
	sentCount := service.NotifyAdminsWithTimeout(dto.NotifyTypeTopupBankTransfer, bankTransferNotifyTimeout, func(lang string) (string, string) {
		return i18n.Translate(lang, i18n.MsgBankTransferSubmittedSubject),
			i18n.Translate(lang, i18n.MsgBankTransferSubmittedContent, params)
	})
	common.SysLog(common.LogText("bank transfer submitted notifications sent: %d trade_no=%s", sentCount, tradeNo))
}

// GetBankTransferReceipt 仅订单本人可查看回单。
func GetBankTransferReceipt(c *gin.Context) {
	userId := c.GetInt("id")
	tradeNo := strings.TrimSpace(c.Param("trade_no"))
	topUp := model.GetTopUpByTradeNo(tradeNo)
	if topUp == nil || topUp.UserId != userId || topUp.PaymentProvider != model.PaymentProviderBankTransfer {
		common.ApiError(c, common.NewMessage("Payment receipt not found"))
		return
	}
	serveBankTransferReceipt(c, model.GetBankTransferDetailByTradeNo(tradeNo))
}

// CloseBankTransferOrder 关闭本人从未提交审核的公对公待转账订单，不调用外部接口。
func CloseBankTransferOrder(c *gin.Context) {
	ctx := c.Request.Context()
	tradeNo, ok := readTopUpActionTradeNo(c)
	if !ok {
		return
	}
	userId := c.GetInt("id")
	topUp, _, err := model.CloseBankTransferOrder(userId, tradeNo)
	if err != nil {
		paymentError(c, err)
		return
	}
	logger.LogInfo(ctx, common.LogText("Bank transfer order closed by user user_id=%d trade_no=%s", userId, topUp.TradeNo))
	common.ApiSuccess(c, gin.H{
		"trade_no": topUp.TradeNo,
		"status":   topUp.Status,
	})
}

// GetBankTransferRequests 管理员查询公对公订单列表。
func GetBankTransferRequests(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	keyword := c.Query("keyword")
	status := strings.TrimSpace(c.Query("status"))
	rows, total, err := model.GetBankTransferRequests(keyword, status, pageInfo)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(rows)
	common.ApiSuccess(c, pageInfo)
}

// GetBankTransferPendingCount 返回待审核公对公订单数量。
func GetBankTransferPendingCount(c *gin.Context) {
	count, err := model.GetBankTransferPendingCount()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, count)
}

// AdminGetBankTransferReceipt 管理员查看任意公对公订单回单。
func AdminGetBankTransferReceipt(c *gin.Context) {
	tradeNo := strings.TrimSpace(c.Param("trade_no"))
	topUp := model.GetTopUpByTradeNo(tradeNo)
	if topUp == nil || topUp.PaymentProvider != model.PaymentProviderBankTransfer {
		common.ApiError(c, common.NewMessage("Payment receipt not found"))
		return
	}
	serveBankTransferReceipt(c, model.GetBankTransferDetailByTradeNo(tradeNo))
}

type BankTransferApproveRequest struct {
	TradeNo        string `json:"trade_no"`
	ReceivedAmount any    `json:"received_amount"`
	BankTxnNo      string `json:"bank_txn_no"`
	Remark         string `json:"remark"`
}

func bankTransferReceivedAmountText(value any) string {
	switch v := value.(type) {
	case string:
		return strings.TrimSpace(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	default:
		return ""
	}
}

// ApproveBankTransfer 管理员核对到账金额与银行流水号后通过公对公订单。
func ApproveBankTransfer(c *gin.Context) {
	var req BankTransferApproveRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	req.TradeNo = strings.TrimSpace(req.TradeNo)
	receivedAmount := bankTransferReceivedAmountText(req.ReceivedAmount)
	if req.TradeNo == "" || receivedAmount == "" || strings.TrimSpace(req.BankTxnNo) == "" {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	topUp, detail, alreadyDone, err := model.ApproveBankTransferOrder(
		req.TradeNo,
		receivedAmount,
		req.BankTxnNo,
		req.Remark,
		c.GetInt("id"),
		c.ClientIP(),
	)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if !alreadyDone && topUp != nil {
		recordManageAudit(c, "user.topup_bank_transfer_approve", map[string]any{
			"trade_no":        topUp.TradeNo,
			"target_user_id":  topUp.UserId,
			"amount":          fmt.Sprintf("%.2f", topUp.Money),
			"bank_txn_no":     detail.BankTxnNo,
			"received_amount": receivedAmount,
		})
	}
	common.ApiSuccessT(c, "Bank transfer payment approved", gin.H{
		"trade_no":         topUp.TradeNo,
		"status":           topUp.Status,
		"review_status":    detail.ReviewStatus,
		"already_approved": alreadyDone,
	})
}

type BankTransferRejectRequest struct {
	TradeNo string `json:"trade_no"`
	Reason  string `json:"reason"`
}

// RejectBankTransfer 管理员拒绝待审核公对公订单，不扣减也不增加用户额度。
func RejectBankTransfer(c *gin.Context) {
	var req BankTransferRejectRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	topUp, detail, err := model.RejectBankTransferOrder(req.TradeNo, req.Reason, c.GetInt("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	recordManageAudit(c, "user.topup_bank_transfer_reject", map[string]any{
		"trade_no":       topUp.TradeNo,
		"target_user_id": topUp.UserId,
		"amount":         fmt.Sprintf("%.2f", topUp.Money),
		"reason":         detail.RejectReason,
	})
	common.ApiSuccessT(c, "Bank transfer payment rejected", gin.H{
		"trade_no":      topUp.TradeNo,
		"status":        topUp.Status,
		"review_status": detail.ReviewStatus,
	})
}
