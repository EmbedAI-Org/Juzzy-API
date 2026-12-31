package model

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/shopspring/decimal"
	"github.com/thanhpk/randstr"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	BankTransferReviewStatusPending  = "pending"
	BankTransferReviewStatusApproved = "approved"
	BankTransferReviewStatusRejected = "rejected"
)

// BankTransferOrderDetail 保存公对公转账订单的收款核对与审核信息。
// 回单文件只保存随机文件名，实际内容位于私有目录，不通过静态目录暴露。
type BankTransferOrderDetail struct {
	Id                    int    `json:"id"`
	TopUpId               int    `json:"topup_id" gorm:"column:topup_id;uniqueIndex:idx_bank_transfer_order_details_topup_id"`
	TradeNo               string `json:"trade_no" gorm:"type:varchar(64);index"`
	PayAmountFen          int64  `json:"pay_amount_fen"`
	ReceiverAccountName   string `json:"receiver_account_name" gorm:"type:varchar(128);default:''"`
	ReceiverBankName      string `json:"receiver_bank_name" gorm:"type:varchar(128);default:''"`
	ReceiverAccountNumber string `json:"receiver_account_number" gorm:"type:varchar(32);default:''"`
	ReceiverBankCode      string `json:"receiver_bank_code" gorm:"type:varchar(20);default:''"`
	ReceiverInstructions  string `json:"receiver_instructions" gorm:"type:varchar(2000);default:''"`
	PayerCompany          string `json:"payer_company" gorm:"type:varchar(255);default:''"`
	PayerBank             string `json:"payer_bank" gorm:"type:varchar(255);default:''"`
	BankTxnNo             string `json:"bank_txn_no" gorm:"type:varchar(128);default:'';index:idx_bank_transfer_order_details_bank_txn_no"`
	InvoiceTitle          string `json:"invoice_title" gorm:"type:varchar(255);default:''"`
	TaxNo                 string `json:"tax_no" gorm:"type:varchar(64);default:''"`
	InvoiceEmail          string `json:"invoice_email" gorm:"type:varchar(255);default:''"`
	ReceiptFileName       string `json:"-" gorm:"type:varchar(128);default:''"`
	ReceiptOriginalName   string `json:"-" gorm:"type:varchar(255);default:''"`
	ReceiptMime           string `json:"-" gorm:"type:varchar(64);default:''"`
	ReceiptSize           int64  `json:"-" gorm:"default:0"`
	ReceiptSHA256         string `json:"-" gorm:"type:varchar(64);default:''"`
	ReviewStatus          string `json:"review_status" gorm:"type:varchar(20);default:'';index:idx_bank_transfer_review_submitted,priority:1"`
	RejectReason          string `json:"reject_reason" gorm:"type:varchar(255);default:''"`
	ReviewRemark          string `json:"review_remark" gorm:"type:varchar(255);default:''"`
	SubmittedAt           int64  `json:"submitted_at" gorm:"default:0;index:idx_bank_transfer_review_submitted,priority:2"`
	ReviewedBy            int    `json:"reviewed_by" gorm:"default:0"`
	ReviewedAt            int64  `json:"reviewed_at" gorm:"default:0"`
	CreateTime            int64  `json:"create_time"`
	UpdateTime            int64  `json:"update_time"`
}

// BankTransferBankTxnClaim 是已通过订单银行流水号的唯一占用记录。
// 审核通过事务内写入，审核失败回滚不遗留；bank_txn_no 唯一约束由数据库保证，
// 不依赖进程内互斥锁，兼容 SQLite / MySQL / PostgreSQL。
type BankTransferBankTxnClaim struct {
	Id         int    `json:"id"`
	BankTxnNo  string `json:"bank_txn_no" gorm:"type:varchar(128);not null;uniqueIndex:idx_bank_transfer_bank_txn_claims_bank_txn_no"`
	TopUpId    int    `json:"topup_id" gorm:"column:topup_id;not null;uniqueIndex:idx_bank_transfer_bank_txn_claims_topup_id"`
	CreateTime int64  `json:"create_time"`
}

// BankTransferReceiverSnapshot 是创建订单时冻结的收款账户信息快照。
type BankTransferReceiverSnapshot struct {
	AccountName   string
	BankName      string
	AccountNumber string
	BankCode      string
	Instructions  string
}

// BankTransferOrderView 是附加到 TopUp 响应上的非持久化明细视图。
type BankTransferOrderView struct {
	PayAmountFen        int64  `json:"pay_amount_fen"`
	ReviewStatus        string `json:"review_status"`
	RejectReason        string `json:"reject_reason,omitempty"`
	SubmittedAt         int64  `json:"submitted_at"`
	ReviewedAt          int64  `json:"reviewed_at,omitempty"`
	HasReceipt          bool   `json:"has_receipt"`
	ReceiptOriginalName string `json:"receipt_original_name,omitempty"`
	ReceiptMime         string `json:"receipt_mime,omitempty"`
	ReceiptSize         int64  `json:"receipt_size,omitempty"`
	ReceiptSHA256       string `json:"receipt_sha256,omitempty"`
	PayerCompany        string `json:"payer_company,omitempty"`
	PayerBank           string `json:"payer_bank,omitempty"`
	BankTxnNo           string `json:"bank_txn_no,omitempty"`
	InvoiceTitle        string `json:"invoice_title,omitempty"`
	TaxNo               string `json:"tax_no,omitempty"`
	InvoiceEmail        string `json:"invoice_email,omitempty"`
	ReviewedBy          int    `json:"reviewed_by,omitempty"`
	ReviewRemark        string `json:"review_remark,omitempty"`
}

// BankTransferRequest 是管理员公对公审核列表中的订单视图。
type BankTransferRequest struct {
	TopUp
	Username     string                 `json:"username" gorm:"column:username"`
	Email        string                 `json:"email" gorm:"column:email"`
	BankTransfer *BankTransferOrderView `json:"bank_transfer,omitempty" gorm:"-"`
}

// BankTransferSubmission 是用户提交/重新提交回单时更新的明细字段。
type BankTransferSubmission struct {
	PayerCompany        string
	PayerBank           string
	BankTxnNo           string
	InvoiceTitle        string
	TaxNo               string
	InvoiceEmail        string
	ReceiptFileName     string
	ReceiptOriginalName string
	ReceiptMime         string
	ReceiptSize         int64
	ReceiptSHA256       string
}

func bankTransferSummaryView(detail *BankTransferOrderDetail) *BankTransferOrderView {
	if detail == nil {
		return nil
	}
	return &BankTransferOrderView{
		PayAmountFen:        detail.PayAmountFen,
		ReviewStatus:        detail.ReviewStatus,
		RejectReason:        detail.RejectReason,
		SubmittedAt:         detail.SubmittedAt,
		ReviewedAt:          detail.ReviewedAt,
		HasReceipt:          detail.ReceiptFileName != "",
		ReceiptOriginalName: detail.ReceiptOriginalName,
	}
}

func bankTransferAdminView(detail *BankTransferOrderDetail) *BankTransferOrderView {
	if detail == nil {
		return nil
	}
	view := bankTransferSummaryView(detail)
	view.ReceiptMime = detail.ReceiptMime
	view.ReceiptSize = detail.ReceiptSize
	view.ReceiptSHA256 = detail.ReceiptSHA256
	view.PayerCompany = detail.PayerCompany
	view.PayerBank = detail.PayerBank
	view.BankTxnNo = detail.BankTxnNo
	view.InvoiceTitle = detail.InvoiceTitle
	view.TaxNo = detail.TaxNo
	view.InvoiceEmail = detail.InvoiceEmail
	view.ReviewedBy = detail.ReviewedBy
	view.ReviewRemark = detail.ReviewRemark
	return view
}

func loadBankTransferDetailsByTopUpIDs(tx *gorm.DB, topups []*TopUp) (map[int]*BankTransferOrderDetail, error) {
	ids := make([]int, 0, len(topups))
	for _, topUp := range topups {
		if topUp != nil && topUp.PaymentProvider == PaymentProviderBankTransfer {
			ids = append(ids, topUp.Id)
		}
	}
	if len(ids) == 0 {
		return map[int]*BankTransferOrderDetail{}, nil
	}
	var details []*BankTransferOrderDetail
	if err := tx.Where("topup_id IN ?", ids).Find(&details).Error; err != nil {
		return nil, err
	}
	byTopUpID := make(map[int]*BankTransferOrderDetail, len(details))
	for _, detail := range details {
		byTopUpID[detail.TopUpId] = detail
	}
	return byTopUpID, nil
}

func attachBankTransferViews(tx *gorm.DB, topups []*TopUp, admin bool) error {
	if len(topups) == 0 {
		return nil
	}
	byTopUpID, err := loadBankTransferDetailsByTopUpIDs(tx, topups)
	if err != nil {
		return err
	}
	for _, topUp := range topups {
		if topUp == nil || topUp.PaymentProvider != PaymentProviderBankTransfer {
			continue
		}
		detail := byTopUpID[topUp.Id]
		if detail == nil {
			continue
		}
		if admin {
			topUp.BankTransfer = bankTransferAdminView(detail)
		} else {
			topUp.BankTransfer = bankTransferSummaryView(detail)
		}
	}
	return nil
}

func generateBankTransferTradeNo(tx *gorm.DB) (string, error) {
	for range 5 {
		candidate := fmt.Sprintf("BT%d%s", time.Now().UnixMilli(), randstr.String(6))
		var count int64
		if err := tx.Model(&TopUp{}).Where("trade_no = ?", candidate).Count(&count).Error; err != nil {
			return "", err
		}
		if count == 0 {
			return candidate, nil
		}
	}
	return "", errors.New("failed to generate bank transfer order number")
}

// CreateBankTransferOrder 在同一事务内创建公对公转账订单与明细，并冻结收款账户信息快照。
func CreateBankTransferOrder(userId int, amount int64, payMoney float64, payAmountFen int64, receiver BankTransferReceiverSnapshot) (*TopUp, *BankTransferOrderDetail, error) {
	if userId <= 0 || amount <= 0 || payAmountFen <= 0 || payMoney <= 0 {
		return nil, nil, common.NewMessage("Invalid parameters")
	}
	var topUp *TopUp
	var detail *BankTransferOrderDetail
	err := DB.Transaction(func(tx *gorm.DB) error {
		tradeNo, err := generateBankTransferTradeNo(tx)
		if err != nil {
			return err
		}
		now := common.GetTimestamp()
		topUp = &TopUp{
			UserId:          userId,
			Amount:          amount,
			Money:           payMoney,
			TradeNo:         tradeNo,
			PaymentMethod:   PaymentMethodBankTransfer,
			PaymentProvider: PaymentProviderBankTransfer,
			CreateTime:      now,
			Status:          common.TopUpStatusPending,
		}
		if err := tx.Create(topUp).Error; err != nil {
			return err
		}
		detail = &BankTransferOrderDetail{
			TopUpId:               topUp.Id,
			TradeNo:               tradeNo,
			PayAmountFen:          payAmountFen,
			ReceiverAccountName:   strings.TrimSpace(receiver.AccountName),
			ReceiverBankName:      strings.TrimSpace(receiver.BankName),
			ReceiverAccountNumber: strings.TrimSpace(receiver.AccountNumber),
			ReceiverBankCode:      strings.TrimSpace(receiver.BankCode),
			ReceiverInstructions:  strings.TrimSpace(receiver.Instructions),
			ReviewStatus:          "",
			CreateTime:            now,
			UpdateTime:            now,
		}
		return tx.Create(detail).Error
	})
	if err != nil {
		return nil, nil, err
	}
	return topUp, detail, nil
}

func GetBankTransferDetailByTradeNo(tradeNo string) *BankTransferOrderDetail {
	if strings.TrimSpace(tradeNo) == "" {
		return nil
	}
	var detail BankTransferOrderDetail
	if err := DB.Where("trade_no = ?", strings.TrimSpace(tradeNo)).First(&detail).Error; err != nil {
		return nil
	}
	return &detail
}

func GetBankTransferDetailByTopUpId(topUpId int) *BankTransferOrderDetail {
	if topUpId <= 0 {
		return nil
	}
	var detail BankTransferOrderDetail
	if err := DB.Where("topup_id = ?", topUpId).First(&detail).Error; err != nil {
		return nil
	}
	return &detail
}

func lockBankTransferDetail(tx *gorm.DB, topUpId int) (*BankTransferOrderDetail, error) {
	var detail BankTransferOrderDetail
	if err := lockForUpdate(tx).Where("topup_id = ?", topUpId).First(&detail).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, common.NewMessage("Bank transfer order details not found")
		}
		return nil, err
	}
	return &detail, nil
}

func validateBankTransferSubmission(input BankTransferSubmission) error {
	if strings.TrimSpace(input.PayerCompany) == "" {
		return common.NewMessage("Payer company is required")
	}
	if utf8.RuneCountInString(input.PayerCompany) > 255 ||
		utf8.RuneCountInString(input.PayerBank) > 255 ||
		utf8.RuneCountInString(input.BankTxnNo) > 128 ||
		utf8.RuneCountInString(input.InvoiceTitle) > 255 ||
		utf8.RuneCountInString(input.TaxNo) > 64 ||
		utf8.RuneCountInString(input.InvoiceEmail) > 255 {
		return common.NewMessage("Bank transfer payment information is too long")
	}
	if input.ReceiptFileName == "" || input.ReceiptSize <= 0 ||
		filepath.Base(input.ReceiptFileName) != input.ReceiptFileName ||
		strings.ContainsAny(input.ReceiptFileName, `/\`) ||
		strings.Contains(input.ReceiptFileName, "..") {
		return common.NewMessage("Payment receipt is required")
	}
	return nil
}

// SubmitBankTransferOrder 首次提交或拒绝后重新提交回单信息。返回旧回单文件名，
// 供调用方在事务成功后删除；事务失败时旧回单保持不变。
func SubmitBankTransferOrder(userId int, tradeNo string, input BankTransferSubmission) (*TopUp, *BankTransferOrderDetail, string, error) {
	tradeNo = strings.TrimSpace(tradeNo)
	if userId <= 0 || tradeNo == "" {
		return nil, nil, "", common.NewMessage("Bank transfer order does not exist")
	}
	if err := validateBankTransferSubmission(input); err != nil {
		return nil, nil, "", err
	}
	var topUp *TopUp
	var detail *BankTransferOrderDetail
	var oldReceiptFileName string
	err := DB.Transaction(func(tx *gorm.DB) error {
		row := &TopUp{}
		if err := lockForUpdate(tx).Where("trade_no = ?", tradeNo).First(row).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return common.NewMessage("Bank transfer order does not exist")
			}
			return err
		}
		if row.UserId != userId || row.PaymentProvider != PaymentProviderBankTransfer {
			return common.NewMessage("Bank transfer order does not exist")
		}
		lockedDetail, err := lockBankTransferDetail(tx, row.Id)
		if err != nil {
			return err
		}
		allowed := (row.Status == common.TopUpStatusPending && lockedDetail.ReviewStatus == "") ||
			(row.Status == common.TopUpStatusFailed && lockedDetail.ReviewStatus == BankTransferReviewStatusRejected)
		if !allowed {
			return common.NewMessage("Bank transfer order cannot be submitted in its current status")
		}
		oldReceiptFileName = lockedDetail.ReceiptFileName
		now := common.GetTimestamp()
		update := map[string]any{
			"payer_company":         strings.TrimSpace(input.PayerCompany),
			"payer_bank":            strings.TrimSpace(input.PayerBank),
			"bank_txn_no":           strings.TrimSpace(input.BankTxnNo),
			"invoice_title":         strings.TrimSpace(input.InvoiceTitle),
			"tax_no":                strings.TrimSpace(input.TaxNo),
			"invoice_email":         strings.TrimSpace(input.InvoiceEmail),
			"receipt_file_name":     input.ReceiptFileName,
			"receipt_original_name": input.ReceiptOriginalName,
			"receipt_mime":          input.ReceiptMime,
			"receipt_size":          input.ReceiptSize,
			"receipt_sha256":        input.ReceiptSHA256,
			"review_status":         BankTransferReviewStatusPending,
			"reject_reason":         "",
			"review_remark":         "",
			"submitted_at":          now,
			"reviewed_by":           0,
			"reviewed_at":           0,
			"update_time":           now,
		}
		if err := tx.Model(&BankTransferOrderDetail{}).
			Where("id = ? AND review_status = ?", lockedDetail.Id, lockedDetail.ReviewStatus).
			Updates(update).Error; err != nil {
			return err
		}
		topupUpdate := map[string]any{
			"status":        common.TopUpStatusPending,
			"complete_time": 0,
		}
		if err := tx.Model(&TopUp{}).
			Where("id = ? AND status = ?", row.Id, row.Status).
			Updates(topupUpdate).Error; err != nil {
			return err
		}
		row.Status = common.TopUpStatusPending
		row.CompleteTime = 0
		lockedDetail.PayerCompany = strings.TrimSpace(input.PayerCompany)
		lockedDetail.PayerBank = strings.TrimSpace(input.PayerBank)
		lockedDetail.BankTxnNo = strings.TrimSpace(input.BankTxnNo)
		lockedDetail.InvoiceTitle = strings.TrimSpace(input.InvoiceTitle)
		lockedDetail.TaxNo = strings.TrimSpace(input.TaxNo)
		lockedDetail.InvoiceEmail = strings.TrimSpace(input.InvoiceEmail)
		lockedDetail.ReceiptFileName = input.ReceiptFileName
		lockedDetail.ReceiptOriginalName = input.ReceiptOriginalName
		lockedDetail.ReceiptMime = input.ReceiptMime
		lockedDetail.ReceiptSize = input.ReceiptSize
		lockedDetail.ReceiptSHA256 = input.ReceiptSHA256
		lockedDetail.ReviewStatus = BankTransferReviewStatusPending
		lockedDetail.RejectReason = ""
		lockedDetail.ReviewRemark = ""
		lockedDetail.SubmittedAt = now
		lockedDetail.ReviewedBy = 0
		lockedDetail.ReviewedAt = 0
		lockedDetail.UpdateTime = now
		topUp = row
		detail = lockedDetail
		return nil
	})
	if err != nil {
		return nil, nil, "", err
	}
	return topUp, detail, oldReceiptFileName, nil
}

// ApproveBankTransferOrder 审核通过公对公订单：事务内校验金额、流水号唯一性并原子入账。
// 同一订单重复/并发审核返回 alreadyDone=true，不会重复增加额度。
func ApproveBankTransferOrder(tradeNo string, receivedAmount string, bankTxnNo string, remark string, reviewerID int, callerIp string) (*TopUp, *BankTransferOrderDetail, bool, error) {
	tradeNo = strings.TrimSpace(tradeNo)
	bankTxnNo = strings.TrimSpace(bankTxnNo)
	normalizedBankTxnNo := strings.ToLower(bankTxnNo)
	remark = strings.TrimSpace(remark)
	if tradeNo == "" {
		return nil, nil, false, common.NewMessage("Bank transfer order does not exist")
	}
	received, err := decimal.NewFromString(strings.TrimSpace(receivedAmount))
	if err != nil || !received.IsPositive() {
		return nil, nil, false, common.NewMessage("Received amount is invalid")
	}
	if bankTxnNo == "" {
		return nil, nil, false, common.NewMessage("Bank transaction number is required")
	}
	if utf8.RuneCountInString(bankTxnNo) > 128 || utf8.RuneCountInString(remark) > 255 {
		return nil, nil, false, common.NewMessage("Bank transfer review information is too long")
	}

	bankTransferReviewMu.Lock()
	defer bankTransferReviewMu.Unlock()

	var topUp *TopUp
	var detail *BankTransferOrderDetail
	var quotaToAdd int
	alreadyDone := false
	err = DB.Transaction(func(tx *gorm.DB) error {
		row := &TopUp{}
		if err := lockForUpdate(tx).Where("trade_no = ?", tradeNo).First(row).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return common.NewMessage("Bank transfer order does not exist")
			}
			return err
		}
		if row.PaymentProvider != PaymentProviderBankTransfer {
			return common.NewMessage("Bank transfer order does not exist")
		}
		lockedDetail, err := lockBankTransferDetail(tx, row.Id)
		if err != nil {
			return err
		}
		if !received.Mul(decimal.NewFromInt(100)).Equal(decimal.NewFromInt(lockedDetail.PayAmountFen)) {
			return common.NewMessage("Received amount does not match the order amount")
		}
		if row.Status == common.TopUpStatusSuccess && lockedDetail.ReviewStatus == BankTransferReviewStatusApproved {
			alreadyDone = true
			topUp = row
			detail = lockedDetail
			return nil
		}
		if row.Status != common.TopUpStatusPending || lockedDetail.ReviewStatus != BankTransferReviewStatusPending {
			return common.NewMessage("Only pending bank transfer payments can be approved")
		}
		var duplicateCount int64
		if err := tx.Model(&BankTransferOrderDetail{}).
			Where("LOWER(bank_txn_no) = ? AND review_status = ? AND topup_id <> ?", normalizedBankTxnNo, BankTransferReviewStatusApproved, lockedDetail.TopUpId).
			Count(&duplicateCount).Error; err != nil {
			return err
		}
		if duplicateCount > 0 {
			return common.NewMessage("Bank transaction number has already been used")
		}
		// 以数据库唯一约束占用规范化后的流水号；冲突时回滚整个审核事务。
		now := common.GetTimestamp()
		claim := BankTransferBankTxnClaim{
			BankTxnNo:  normalizedBankTxnNo,
			TopUpId:    lockedDetail.TopUpId,
			CreateTime: now,
		}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&claim).Error; err != nil {
			return err
		}
		var claimOwner BankTransferBankTxnClaim
		if err := tx.Where("bank_txn_no = ?", normalizedBankTxnNo).First(&claimOwner).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return common.NewMessage("Bank transaction number has already been used")
			}
			return err
		}
		if claimOwner.TopUpId != lockedDetail.TopUpId {
			return common.NewMessage("Bank transaction number has already been used")
		}
		quotaToAdd, err = common.WalletQuotaFromDecimalStrict(
			decimal.NewFromInt(row.Amount).Mul(decimal.NewFromFloat(common.QuotaPerUnit)),
		)
		if err != nil || quotaToAdd <= 0 {
			return ErrInvalidTopUpQuota
		}
		detailUpdate := map[string]any{
			"bank_txn_no":   bankTxnNo,
			"review_status": BankTransferReviewStatusApproved,
			"reject_reason": "",
			"review_remark": remark,
			"reviewed_by":   reviewerID,
			"reviewed_at":   now,
			"update_time":   now,
		}
		if err := tx.Model(&BankTransferOrderDetail{}).
			Where("id = ? AND review_status = ?", lockedDetail.Id, BankTransferReviewStatusPending).
			Updates(detailUpdate).Error; err != nil {
			return err
		}
		topUpUpdate := map[string]any{
			"status":        common.TopUpStatusSuccess,
			"complete_time": now,
		}
		if err := tx.Model(&TopUp{}).
			Where("id = ? AND status = ?", row.Id, common.TopUpStatusPending).
			Updates(topUpUpdate).Error; err != nil {
			return err
		}
		if err := creditTopUpQuota(tx, row.UserId, quotaToAdd, nil); err != nil {
			return err
		}
		row.Status = common.TopUpStatusSuccess
		row.CompleteTime = now
		lockedDetail.BankTxnNo = bankTxnNo
		lockedDetail.ReviewStatus = BankTransferReviewStatusApproved
		lockedDetail.RejectReason = ""
		lockedDetail.ReviewRemark = remark
		lockedDetail.ReviewedBy = reviewerID
		lockedDetail.ReviewedAt = now
		lockedDetail.UpdateTime = now
		topUp = row
		detail = lockedDetail
		return nil
	})
	if err != nil {
		return nil, nil, false, err
	}
	if alreadyDone {
		return topUp, detail, true, nil
	}
	syncCreditUserQuotaCache(topUp.UserId, quotaToAdd, common.LogText("bank transfer topup"))
	RecordTopupLog(topUp.UserId, common.NewMessage(
		"Online top-up succeeded, amount added: {{quota}}, payment amount: {{amount}}",
		map[string]any{
			"quota":  logger.FormatQuota(quotaToAdd),
			"amount": fmt.Sprintf("%.2f", topUp.Money),
		},
	), callerIp, topUp.PaymentMethod, PaymentProviderBankTransfer)
	return topUp, detail, false, nil
}

// RejectBankTransferOrder 拒绝待审核的公对公订单，不改变用户额度。
func RejectBankTransferOrder(tradeNo string, reason string, reviewerID int) (*TopUp, *BankTransferOrderDetail, error) {
	tradeNo = strings.TrimSpace(tradeNo)
	reason = strings.TrimSpace(reason)
	if tradeNo == "" {
		return nil, nil, common.NewMessage("Bank transfer order does not exist")
	}
	if reason == "" {
		return nil, nil, common.NewMessage("Rejection reason is required")
	}
	if utf8.RuneCountInString(reason) > 255 {
		return nil, nil, common.NewMessage("Rejection reason cannot exceed 255 characters")
	}

	bankTransferReviewMu.Lock()
	defer bankTransferReviewMu.Unlock()

	var topUp *TopUp
	var detail *BankTransferOrderDetail
	err := DB.Transaction(func(tx *gorm.DB) error {
		row := &TopUp{}
		if err := lockForUpdate(tx).Where("trade_no = ?", tradeNo).First(row).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return common.NewMessage("Bank transfer order does not exist")
			}
			return err
		}
		if row.PaymentProvider != PaymentProviderBankTransfer {
			return common.NewMessage("Bank transfer order does not exist")
		}
		lockedDetail, err := lockBankTransferDetail(tx, row.Id)
		if err != nil {
			return err
		}
		if row.Status != common.TopUpStatusPending || lockedDetail.ReviewStatus != BankTransferReviewStatusPending {
			return common.NewMessage("Only pending bank transfer payments can be rejected")
		}
		now := common.GetTimestamp()
		if err := tx.Model(&BankTransferOrderDetail{}).
			Where("id = ? AND review_status = ?", lockedDetail.Id, BankTransferReviewStatusPending).
			Updates(map[string]any{
				"review_status": BankTransferReviewStatusRejected,
				"reject_reason": reason,
				"review_remark": "",
				"reviewed_by":   reviewerID,
				"reviewed_at":   now,
				"update_time":   now,
			}).Error; err != nil {
			return err
		}
		if err := tx.Model(&TopUp{}).
			Where("id = ? AND status = ?", row.Id, common.TopUpStatusPending).
			Updates(map[string]any{"status": common.TopUpStatusFailed, "complete_time": 0}).Error; err != nil {
			return err
		}
		row.Status = common.TopUpStatusFailed
		row.CompleteTime = 0
		lockedDetail.ReviewStatus = BankTransferReviewStatusRejected
		lockedDetail.RejectReason = reason
		lockedDetail.ReviewRemark = ""
		lockedDetail.ReviewedBy = reviewerID
		lockedDetail.ReviewedAt = now
		lockedDetail.UpdateTime = now
		topUp = row
		detail = lockedDetail
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return topUp, detail, nil
}

// CloseBankTransferOrder 关闭从未提交审核的本人公对公待转账订单。
// 事务内先锁订单再锁明细，与提交回单互斥；已关闭订单重复调用保持幂等。
func CloseBankTransferOrder(userId int, tradeNo string) (*TopUp, *BankTransferOrderDetail, error) {
	tradeNo = strings.TrimSpace(tradeNo)
	if userId <= 0 || tradeNo == "" {
		return nil, nil, common.NewMessage("Bank transfer order does not exist")
	}
	var topUp *TopUp
	var detail *BankTransferOrderDetail
	err := DB.Transaction(func(tx *gorm.DB) error {
		row := &TopUp{}
		if err := lockForUpdate(tx).Where("trade_no = ?", tradeNo).First(row).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return common.NewMessage("Bank transfer order does not exist")
			}
			return err
		}
		if row.UserId != userId || row.PaymentProvider != PaymentProviderBankTransfer {
			return common.NewMessage("Bank transfer order does not exist")
		}
		lockedDetail, err := lockBankTransferDetail(tx, row.Id)
		if err != nil {
			return err
		}
		if row.Status == common.TopUpStatusClosed {
			topUp = row
			detail = lockedDetail
			return nil
		}
		if row.Status != common.TopUpStatusPending || lockedDetail.ReviewStatus != "" {
			return common.NewMessage("Only unsubmitted bank transfer orders can be closed")
		}
		result := tx.Model(&TopUp{}).
			Where("id = ? AND status = ?", row.Id, common.TopUpStatusPending).
			Update("status", common.TopUpStatusClosed)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return common.NewMessage("Bank transfer order cannot be closed in its current status")
		}
		row.Status = common.TopUpStatusClosed
		topUp = row
		detail = lockedDetail
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return topUp, detail, nil
}

// GetBankTransferRequests 分页查询公对公转账订单，支持关键词与审核状态筛选。
func GetBankTransferRequests(keyword string, status string, pageInfo *common.PageInfo) ([]*BankTransferRequest, int64, error) {
	status = strings.TrimSpace(status)
	switch status {
	case "", BankTransferReviewStatusPending, BankTransferReviewStatusApproved, BankTransferReviewStatusRejected:
	default:
		return nil, 0, common.NewMessage("Invalid bank transfer review status")
	}

	base := DB.Model(&TopUp{}).
		Joins("JOIN bank_transfer_order_details AS btd ON btd.topup_id = top_ups.id").
		Joins("LEFT JOIN users ON users.id = top_ups.user_id").
		Where("top_ups.payment_provider = ?", PaymentProviderBankTransfer).
		// 管理员列表仅展示用户已提交过的订单，未提交订单只保留在用户历史中。
		Where("btd.review_status <> ?", "")
	if status != "" {
		base = base.Where("btd.review_status = ?", status)
	}
	if keyword = strings.TrimSpace(keyword); keyword != "" {
		pattern, err := sanitizeLikePattern(keyword)
		if err != nil {
			return nil, 0, err
		}
		pattern = "%" + pattern + "%"
		base = base.Where(
			"(top_ups.trade_no LIKE ? ESCAPE '!' OR users.username LIKE ? ESCAPE '!' OR users.email LIKE ? ESCAPE '!' OR btd.payer_company LIKE ? ESCAPE '!' OR btd.bank_txn_no LIKE ? ESCAPE '!')",
			pattern, pattern, pattern, pattern, pattern,
		)
	}
	var total int64
	if err := base.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	rows := make([]*BankTransferRequest, 0)
	err := base.Session(&gorm.Session{}).
		Select("top_ups.*, users.username AS username, users.email AS email").
		Order("CASE btd.review_status WHEN 'pending' THEN 0 WHEN 'approved' THEN 1 WHEN 'rejected' THEN 2 ELSE 3 END, btd.submitted_at DESC, top_ups.id DESC").
		Limit(pageInfo.GetPageSize()).
		Offset(pageInfo.GetStartIdx()).
		Scan(&rows).Error
	if err != nil {
		return nil, 0, err
	}
	topups := make([]*TopUp, 0, len(rows))
	for _, row := range rows {
		topups = append(topups, &row.TopUp)
	}
	details, err := loadBankTransferDetailsByTopUpIDs(DB, topups)
	if err != nil {
		return nil, 0, err
	}
	for _, row := range rows {
		if detail := details[row.TopUp.Id]; detail != nil {
			row.BankTransfer = bankTransferAdminView(detail)
		}
	}
	return rows, total, nil
}

// GetBankTransferPendingCount 返回待审核的公对公转账订单数量。
func GetBankTransferPendingCount() (int64, error) {
	var count int64
	err := DB.Model(&BankTransferOrderDetail{}).
		Joins("JOIN top_ups ON top_ups.id = bank_transfer_order_details.topup_id").
		Where("top_ups.payment_provider = ? AND bank_transfer_order_details.review_status = ?",
			PaymentProviderBankTransfer, BankTransferReviewStatusPending).
		Count(&count).Error
	return count, err
}

var bankTransferReviewMu sync.Mutex
