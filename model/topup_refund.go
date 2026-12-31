package model

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"

	"github.com/shopspring/decimal"
	"github.com/thanhpk/randstr"
	"gorm.io/gorm"
)

const (
	RefundStatusPending   = "pending"
	RefundStatusRefunding = "refunding"
	RefundStatusRefunded  = "refunded"
	RefundStatusRejected  = "rejected"
)

var (
	ErrTopUpRefundAlreadyRefunded = common.NewMessage("Order has already been refunded")
	ErrTopUpRefundRefunding       = common.NewMessage("Refund request is already being processed")
	ErrTopUpRefundNotPending      = common.NewMessage("Refund request is not pending review")
	ErrTopUpRefundNotProcessing   = common.NewMessage("Refund request is not being processed")
	ErrTopUpRefundNoMismatch      = errors.New("refund number does not match")
)

// TopUpRefundRequest 是管理员退款列表中的订单视图，附带当前用户信息。
type TopUpRefundRequest struct {
	TopUp
	Username  string `json:"username" gorm:"column:username"`
	Email     string `json:"email" gorm:"column:email"`
	UserQuota int    `json:"user_quota" gorm:"column:user_quota"`
}

// TopUpRefundStartResult 记录管理员同意退款时已扣减额度及更新后的订单状态。
type TopUpRefundStartResult struct {
	TopUp           *TopUp
	RefundQuota     int
	UserQuotaBefore int
	UserQuotaAfter  int
	RefundNo        string
}

func lockTopUpByTradeNo(tx *gorm.DB, tradeNo string) (*TopUp, error) {
	var topUp TopUp
	if err := lockForUpdate(tx).Where("trade_no = ?", tradeNo).First(&topUp).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, common.NewMessage("Top-up order does not exist")
		}
		return nil, err
	}
	return &topUp, nil
}

func lockAlipayTopUpByTradeNo(tx *gorm.DB, tradeNo string) (*TopUp, error) {
	return lockTopUpByTradeNo(tx, tradeNo)
}

func isSupportedRefundProvider(provider string) bool {
	return provider == PaymentProviderAlipay || provider == PaymentProviderWechat
}

// CalculateTopUpRefundQuota 按入账时的同一公式计算整单应扣回的额度。
func CalculateTopUpRefundQuota(topUp *TopUp) (int, error) {
	if topUp == nil || topUp.Amount <= 0 {
		return 0, ErrInvalidTopUpQuota
	}
	quota, err := common.WalletQuotaFromDecimalStrict(
		decimal.NewFromInt(topUp.Amount).Mul(decimal.NewFromFloat(common.QuotaPerUnit)),
	)
	if err != nil || quota <= 0 {
		return 0, ErrInvalidTopUpQuota
	}
	return quota, nil
}

// CalculateAlipayTopUpRefundQuota 保留原有函数名，供支付宝退款路径继续调用。
func CalculateAlipayTopUpRefundQuota(topUp *TopUp) (int, error) {
	return CalculateTopUpRefundQuota(topUp)
}

func refundBalanceInsufficientError(currentQuota int, requiredQuota int) error {
	return common.NewMessage("Insufficient balance. Current balance: {{current_balance}}, required quota: {{required_quota}}", map[string]any{
		"current_balance": logger.FormatQuota(currentQuota),
		"required_quota":  logger.FormatQuota(requiredQuota),
	})
}

// ApplyTopUpRefund 用户申请整单退款：仅本人、已支付的支付宝/微信直连订单可申请，
// 申请时按全额检查当前余额，并在事务内加行锁与条件更新为待审核。
func ApplyTopUpRefund(userId int, tradeNo string) (*TopUp, int, error) {
	tradeNo = strings.TrimSpace(tradeNo)
	if userId <= 0 || tradeNo == "" {
		return nil, 0, common.NewMessage("Top-up order does not exist")
	}

	var updatedTopUp *TopUp
	var refundQuota int
	err := DB.Transaction(func(tx *gorm.DB) error {
		topUp, err := lockTopUpByTradeNo(tx, tradeNo)
		if err != nil {
			return err
		}
		if topUp.UserId != userId {
			return common.NewMessage("Top-up order does not exist")
		}
		if !isSupportedRefundProvider(topUp.PaymentProvider) {
			return common.NewMessage("Only Alipay direct top-up orders support refunds")
		}
		if topUp.Status != common.TopUpStatusSuccess {
			return common.NewMessage("Only successfully paid orders can be refunded")
		}
		switch topUp.RefundStatus {
		case "", RefundStatusRejected:
		case RefundStatusPending, RefundStatusRefunding:
			return common.NewMessage("Refund request is already in progress")
		case RefundStatusRefunded:
			return ErrTopUpRefundAlreadyRefunded
		default:
			return common.NewMessage("Refund request status is invalid")
		}

		refundQuota, err = CalculateTopUpRefundQuota(topUp)
		if err != nil {
			return err
		}

		var user User
		if err := lockForUpdate(tx).Select("id", "quota").First(&user, userId).Error; err != nil {
			return err
		}
		if user.Quota < refundQuota {
			return refundBalanceInsufficientError(user.Quota, refundQuota)
		}

		now := common.GetTimestamp()
		updateResult := tx.Model(&TopUp{}).
			Where("id = ? AND status = ? AND refund_status IN ?", topUp.Id, common.TopUpStatusSuccess, []string{"", RefundStatusRejected}).
			Updates(map[string]any{
				"refund_status":        RefundStatusPending,
				"refund_reject_reason": "",
				"refund_fail_reason":   "",
				"refund_no":            "",
				"refund_apply_time":    now,
				"refund_time":          0,
			})
		if updateResult.Error != nil {
			return updateResult.Error
		}
		if updateResult.RowsAffected != 1 {
			return common.NewMessage("Refund request status changed; please refresh and try again")
		}

		topUp.RefundStatus = RefundStatusPending
		topUp.RefundRejectReason = ""
		topUp.RefundFailReason = ""
		topUp.RefundNo = ""
		topUp.RefundApplyTime = now
		topUp.RefundTime = 0
		updatedTopUp = topUp
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	return updatedTopUp, refundQuota, nil
}

// ApplyAlipayTopUpRefund 保留原有函数名；当前通用退款申请同时支持支付宝与微信直连。
func ApplyAlipayTopUpRefund(userId int, tradeNo string) (*TopUp, int, error) {
	return ApplyTopUpRefund(userId, tradeNo)
}

// RejectTopUpRefund 管理员拒绝待审核退款申请，拒绝原因必填且不超过 255 字符。
func RejectTopUpRefund(tradeNo string, reason string) (*TopUp, error) {
	tradeNo = strings.TrimSpace(tradeNo)
	reason = strings.TrimSpace(reason)
	if tradeNo == "" {
		return nil, common.NewMessage("Top-up order does not exist")
	}
	if reason == "" {
		return nil, common.NewMessage("Rejection reason is required")
	}
	if utf8.RuneCountInString(reason) > 255 {
		return nil, common.NewMessage("Rejection reason cannot exceed 255 characters")
	}

	var updatedTopUp *TopUp
	err := DB.Transaction(func(tx *gorm.DB) error {
		topUp, err := lockTopUpByTradeNo(tx, tradeNo)
		if err != nil {
			return err
		}
		if !isSupportedRefundProvider(topUp.PaymentProvider) || topUp.RefundStatus == "" {
			return common.NewMessage("Refund request not found")
		}
		switch topUp.RefundStatus {
		case RefundStatusPending:
		case RefundStatusRefunded:
			return ErrTopUpRefundAlreadyRefunded
		default:
			return common.NewMessage("Only pending refund requests can be rejected")
		}

		updateResult := tx.Model(&TopUp{}).
			Where("id = ? AND refund_status = ?", topUp.Id, RefundStatusPending).
			Updates(map[string]any{
				"refund_status":        RefundStatusRejected,
				"refund_reject_reason": reason,
			})
		if updateResult.Error != nil {
			return updateResult.Error
		}
		if updateResult.RowsAffected != 1 {
			return common.NewMessage("Refund request status changed; please refresh and try again")
		}
		topUp.RefundStatus = RefundStatusRejected
		topUp.RefundRejectReason = reason
		updatedTopUp = topUp
		return nil
	})
	if err != nil {
		return nil, err
	}
	return updatedTopUp, nil
}

// RejectAlipayTopUpRefund 保留原有函数名。
func RejectAlipayTopUpRefund(tradeNo string, reason string) (*TopUp, error) {
	return RejectTopUpRefund(tradeNo, reason)
}

func generateWechatRefundNo(tx *gorm.DB) (string, error) {
	for range 5 {
		candidate := fmt.Sprintf("WXR%d%s", time.Now().UnixMilli(), randstr.String(8))
		var count int64
		if err := tx.Model(&TopUp{}).Where("refund_no = ?", candidate).Count(&count).Error; err != nil {
			return "", err
		}
		if count == 0 {
			return candidate, nil
		}
	}
	return "", errors.New("failed to generate unique refund number")
}

// StartTopUpRefund 管理员同意（或强制）退款时，在事务内校验余额、
// 加锁扣减用户额度、生成并持久化商户退款单号并把订单推进到 refunding。
func StartTopUpRefund(tradeNo string, force bool) (*TopUpRefundStartResult, error) {
	tradeNo = strings.TrimSpace(tradeNo)
	if tradeNo == "" {
		return nil, common.NewMessage("Top-up order does not exist")
	}

	var startResult *TopUpRefundStartResult
	err := DB.Transaction(func(tx *gorm.DB) error {
		topUp, err := lockTopUpByTradeNo(tx, tradeNo)
		if err != nil {
			return err
		}
		if !isSupportedRefundProvider(topUp.PaymentProvider) {
			return common.NewMessage("Refund request not found")
		}
		switch topUp.RefundStatus {
		case RefundStatusPending:
		case RefundStatusRefunded:
			return ErrTopUpRefundAlreadyRefunded
		case RefundStatusRefunding:
			return ErrTopUpRefundRefunding
		default:
			return ErrTopUpRefundNotPending
		}
		if topUp.Status != common.TopUpStatusSuccess {
			return common.NewMessage("Only successfully paid orders can be refunded")
		}

		refundQuota, err := CalculateTopUpRefundQuota(topUp)
		if err != nil {
			return err
		}

		var user User
		if err := lockForUpdate(tx).Select("id", "quota").First(&user, topUp.UserId).Error; err != nil {
			return err
		}
		if user.Quota > common.MaxWalletQuota || user.Quota < -common.MaxWalletQuota {
			return ErrWalletQuotaLimitExceeded
		}
		if !force && user.Quota < refundQuota {
			return refundBalanceInsufficientError(user.Quota, refundQuota)
		}

		userQuotaAfter, err := common.WalletQuotaFromDecimalStrict(
			decimal.NewFromInt(int64(user.Quota)).Sub(decimal.NewFromInt(int64(refundQuota))),
		)
		if err != nil || userQuotaAfter < -common.MaxWalletQuota || userQuotaAfter > common.MaxWalletQuota {
			return ErrWalletQuotaLimitExceeded
		}

		updateUser := tx.Model(&User{}).Where("id = ? AND quota >= ?", topUp.UserId, refundQuota)
		if force {
			// 强制退款跳过余额校验，只保留避免扣减后低于安全下限的条件。
			updateUser = tx.Model(&User{}).Where("id = ? AND quota >= ?", topUp.UserId, refundQuota-common.MaxWalletQuota)
		}
		userUpdateResult := updateUser.UpdateColumn("quota", gorm.Expr("quota - ?", refundQuota))
		if userUpdateResult.Error != nil {
			return userUpdateResult.Error
		}
		if userUpdateResult.RowsAffected != 1 {
			if force {
				return ErrWalletQuotaLimitExceeded
			}
			var latest User
			if latestErr := tx.Select("quota").First(&latest, topUp.UserId).Error; latestErr == nil {
				return refundBalanceInsufficientError(latest.Quota, refundQuota)
			}
			return refundBalanceInsufficientError(user.Quota, refundQuota)
		}

		refundNo := topUp.TradeNo
		if topUp.PaymentProvider == PaymentProviderWechat {
			refundNo, err = generateWechatRefundNo(tx)
			if err != nil {
				return err
			}
		}

		topUpUpdateResult := tx.Model(&TopUp{}).
			Where("id = ? AND status = ? AND refund_status = ?", topUp.Id, common.TopUpStatusSuccess, RefundStatusPending).
			Updates(map[string]any{
				"refund_status":      RefundStatusRefunding,
				"refund_no":          refundNo,
				"refund_fail_reason": "",
				"refund_time":        0,
			})
		if topUpUpdateResult.Error != nil {
			return topUpUpdateResult.Error
		}
		if topUpUpdateResult.RowsAffected != 1 {
			return common.NewMessage("Refund request status changed; please refresh and try again")
		}

		topUp.RefundStatus = RefundStatusRefunding
		topUp.RefundNo = refundNo
		topUp.RefundFailReason = ""
		topUp.RefundTime = 0
		startResult = &TopUpRefundStartResult{
			TopUp:           topUp,
			RefundQuota:     refundQuota,
			UserQuotaBefore: user.Quota,
			UserQuotaAfter:  userQuotaAfter,
			RefundNo:        refundNo,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	delta := startResult.UserQuotaAfter - startResult.UserQuotaBefore
	syncUserQuotaCacheDelta(startResult.TopUp.UserId, delta, common.LogText("wechat/alipay refund deduction"))
	return startResult, nil
}

// StartAlipayTopUpRefund 保留原有函数名。
func StartAlipayTopUpRefund(tradeNo string, force bool) (*TopUpRefundStartResult, error) {
	return StartTopUpRefund(tradeNo, force)
}

func restoreRefundQuotaInTx(tx *gorm.DB, topUp *TopUp, expectedRefundNo string, updates map[string]any) (int, error) {
	refundQuota, err := CalculateTopUpRefundQuota(topUp)
	if err != nil {
		return 0, err
	}
	var user User
	if err := lockForUpdate(tx).Select("id", "quota").First(&user, topUp.UserId).Error; err != nil {
		return 0, err
	}
	if user.Quota > common.MaxWalletQuota || user.Quota < -common.MaxWalletQuota {
		return 0, ErrWalletQuotaLimitExceeded
	}
	after, err := common.WalletQuotaFromDecimalStrict(
		decimal.NewFromInt(int64(user.Quota)).Add(decimal.NewFromInt(int64(refundQuota))),
	)
	if err != nil || after < -common.MaxWalletQuota || after > common.MaxWalletQuota {
		return 0, ErrWalletQuotaLimitExceeded
	}

	maxCurrentQuota := common.MaxWalletQuota - refundQuota
	userUpdateResult := tx.Model(&User{}).
		Where("id = ? AND quota <= ?", topUp.UserId, maxCurrentQuota).
		UpdateColumn("quota", gorm.Expr("quota + ?", refundQuota))
	if userUpdateResult.Error != nil {
		return 0, userUpdateResult.Error
	}
	if userUpdateResult.RowsAffected != 1 {
		return 0, ErrWalletQuotaLimitExceeded
	}

	topUpQuery := tx.Model(&TopUp{}).Where("id = ? AND refund_status = ?", topUp.Id, RefundStatusRefunding)
	if expectedRefundNo != "" {
		topUpQuery = topUpQuery.Where("refund_no = ?", expectedRefundNo)
	}
	topUpUpdateResult := topUpQuery.Updates(updates)
	if topUpUpdateResult.Error != nil {
		return 0, topUpUpdateResult.Error
	}
	if topUpUpdateResult.RowsAffected != 1 {
		return 0, common.NewMessage("Refund request status changed; please refresh and try again")
	}
	return refundQuota, nil
}

// RestoreAlipayTopUpRefund 在支付宝明确退款失败后恢复额度并把订单退回待审核。
// 重复调用时若订单已不在 refunding，返回 restoredQuota=0 避免重复加回。
func RestoreAlipayTopUpRefund(tradeNo string) (*TopUp, int, error) {
	tradeNo = strings.TrimSpace(tradeNo)
	if tradeNo == "" {
		return nil, 0, common.NewMessage("Top-up order does not exist")
	}

	var updatedTopUp *TopUp
	var restoredQuota int
	err := DB.Transaction(func(tx *gorm.DB) error {
		topUp, err := lockTopUpByTradeNo(tx, tradeNo)
		if err != nil {
			return err
		}
		if !isSupportedRefundProvider(topUp.PaymentProvider) {
			return common.NewMessage("Refund request not found")
		}
		if topUp.RefundStatus == RefundStatusPending {
			updatedTopUp = topUp
			return nil
		}
		if topUp.RefundStatus != RefundStatusRefunding {
			return ErrTopUpRefundNotProcessing
		}

		restoredQuota, err = restoreRefundQuotaInTx(tx, topUp, "", map[string]any{
			"refund_status": RefundStatusPending,
			"refund_time":   0,
		})
		if err != nil {
			return err
		}
		topUp.RefundStatus = RefundStatusPending
		topUp.RefundTime = 0
		updatedTopUp = topUp
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	if restoredQuota > 0 {
		syncUserQuotaCacheDelta(updatedTopUp.UserId, restoredQuota, common.LogText("alipay refund restore"))
	}
	return updatedTopUp, restoredQuota, nil
}

// FailWechatTopUpRefund 在微信明确退款关闭/拒绝后恢复额度并把状态置为 rejected，
// 保留失败原因；同一退款单号重复调用幂等返回 changed=false，不会重复恢复额度。
func FailWechatTopUpRefund(tradeNo string, refundNo string, reason string) (*TopUp, int, bool, error) {
	tradeNo = strings.TrimSpace(tradeNo)
	refundNo = strings.TrimSpace(refundNo)
	reason = truncateRefundText(strings.TrimSpace(reason), 255)
	if tradeNo == "" {
		return nil, 0, false, common.NewMessage("Top-up order does not exist")
	}

	var updatedTopUp *TopUp
	var restoredQuota int
	var changed bool
	err := DB.Transaction(func(tx *gorm.DB) error {
		topUp, err := lockTopUpByTradeNo(tx, tradeNo)
		if err != nil {
			return err
		}
		if topUp.PaymentProvider != PaymentProviderWechat {
			return common.NewMessage("Refund request not found")
		}
		if refundNo != "" && topUp.RefundNo != refundNo {
			return ErrTopUpRefundNoMismatch
		}
		if topUp.RefundStatus == RefundStatusRefunded || topUp.RefundStatus == RefundStatusRejected {
			updatedTopUp = topUp
			return nil
		}
		if topUp.RefundStatus != RefundStatusRefunding {
			return ErrTopUpRefundNotProcessing
		}
		restoredQuota, err = restoreRefundQuotaInTx(tx, topUp, refundNo, map[string]any{
			"refund_status":      RefundStatusRejected,
			"refund_fail_reason": reason,
			"refund_time":        0,
		})
		if err != nil {
			return err
		}
		topUp.RefundStatus = RefundStatusRejected
		topUp.RefundFailReason = reason
		topUp.RefundTime = 0
		updatedTopUp = topUp
		changed = true
		return nil
	})
	if err != nil {
		return nil, 0, false, err
	}
	if restoredQuota > 0 {
		syncUserQuotaCacheDelta(updatedTopUp.UserId, restoredQuota, common.LogText("wechat refund restore"))
	}
	return updatedTopUp, restoredQuota, changed, nil
}

// RecordWechatTopUpRefundAbnormal 将退款异常原因写入仍在处理中的微信退款单，
// 保持 refunding 状态且不恢复额度，重复通知同一原因时 changed=false。
func RecordWechatTopUpRefundAbnormal(tradeNo string, refundNo string, reason string) (*TopUp, bool, error) {
	tradeNo = strings.TrimSpace(tradeNo)
	refundNo = strings.TrimSpace(refundNo)
	reason = truncateRefundText(strings.TrimSpace(reason), 255)
	if tradeNo == "" {
		return nil, false, common.NewMessage("Top-up order does not exist")
	}
	var updatedTopUp *TopUp
	var changed bool
	err := DB.Transaction(func(tx *gorm.DB) error {
		topUp, err := lockTopUpByTradeNo(tx, tradeNo)
		if err != nil {
			return err
		}
		if topUp.PaymentProvider != PaymentProviderWechat {
			return common.NewMessage("Refund request not found")
		}
		if refundNo != "" && topUp.RefundNo != refundNo {
			return ErrTopUpRefundNoMismatch
		}
		if topUp.RefundStatus != RefundStatusRefunding {
			updatedTopUp = topUp
			return nil
		}
		if topUp.RefundFailReason == reason {
			updatedTopUp = topUp
			return nil
		}
		updateResult := tx.Model(&TopUp{}).
			Where("id = ? AND refund_status = ?", topUp.Id, RefundStatusRefunding).
			Update("refund_fail_reason", reason)
		if updateResult.Error != nil {
			return updateResult.Error
		}
		if updateResult.RowsAffected != 1 {
			return common.NewMessage("Refund request status changed; please refresh and try again")
		}
		topUp.RefundFailReason = reason
		updatedTopUp = topUp
		changed = true
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	return updatedTopUp, changed, nil
}

// MarkTopUpRefundedWithRefundNo 将处理中的退款订单标记为已退款并记录退款时间。
// expectedRefundNo 非空时同时校验当前退款单号，防止旧回调覆盖新一次退款尝试。
func MarkTopUpRefundedWithRefundNo(tradeNo string, expectedRefundNo string) (*TopUp, bool, error) {
	tradeNo = strings.TrimSpace(tradeNo)
	expectedRefundNo = strings.TrimSpace(expectedRefundNo)
	if tradeNo == "" {
		return nil, false, common.NewMessage("Top-up order does not exist")
	}

	var updatedTopUp *TopUp
	var changed bool
	err := DB.Transaction(func(tx *gorm.DB) error {
		topUp, err := lockTopUpByTradeNo(tx, tradeNo)
		if err != nil {
			return err
		}
		if !isSupportedRefundProvider(topUp.PaymentProvider) {
			return common.NewMessage("Refund request not found")
		}
		if expectedRefundNo != "" && topUp.RefundNo != expectedRefundNo {
			return ErrTopUpRefundNoMismatch
		}
		if topUp.RefundStatus == RefundStatusRefunded {
			updatedTopUp = topUp
			return nil
		}
		if topUp.RefundStatus != RefundStatusRefunding {
			return ErrTopUpRefundNotProcessing
		}

		now := common.GetTimestamp()
		query := tx.Model(&TopUp{}).Where("id = ? AND refund_status = ?", topUp.Id, RefundStatusRefunding)
		if expectedRefundNo != "" {
			query = query.Where("refund_no = ?", expectedRefundNo)
		}
		updateResult := query.Updates(map[string]any{
			"refund_status":      RefundStatusRefunded,
			"refund_fail_reason": "",
			"refund_time":        now,
		})
		if updateResult.Error != nil {
			return updateResult.Error
		}
		if updateResult.RowsAffected != 1 {
			return common.NewMessage("Refund request status changed; please refresh and try again")
		}
		topUp.RefundStatus = RefundStatusRefunded
		topUp.RefundFailReason = ""
		topUp.RefundTime = now
		updatedTopUp = topUp
		changed = true
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	return updatedTopUp, changed, nil
}

// MarkTopUpRefunded 保留原有函数名。
func MarkTopUpRefunded(tradeNo string) (*TopUp, bool, error) {
	return MarkTopUpRefundedWithRefundNo(tradeNo, "")
}

// MarkAlipayTopUpRefunded 保留原有函数名。
func MarkAlipayTopUpRefunded(tradeNo string) (*TopUp, bool, error) {
	return MarkTopUpRefundedWithRefundNo(tradeNo, "")
}

func truncateRefundText(value string, maxRunes int) string {
	if utf8.RuneCountInString(value) <= maxRunes {
		return value
	}
	runes := []rune(value)
	return string(runes[:maxRunes])
}

// GetTopUpRefundRequests 分页查询支付宝与微信退款申请，支持按订单号/用户名/邮箱搜索和退款状态筛选。
func GetTopUpRefundRequests(keyword string, status string, pageInfo *common.PageInfo) ([]*TopUpRefundRequest, int64, error) {
	status = strings.TrimSpace(status)
	switch status {
	case "", RefundStatusPending, RefundStatusRefunding, RefundStatusRefunded, RefundStatusRejected:
	default:
		return nil, 0, common.NewMessage("Invalid refund status")
	}

	providers := []string{PaymentProviderAlipay, PaymentProviderWechat}
	baseQuery := DB.Model(&TopUp{}).
		Joins("LEFT JOIN users ON users.id = top_ups.user_id").
		Where("top_ups.payment_provider IN ? AND top_ups.refund_status <> ''", providers)
	if status != "" {
		baseQuery = baseQuery.Where("top_ups.refund_status = ?", status)
	}
	if keyword = strings.TrimSpace(keyword); keyword != "" {
		pattern, err := sanitizeLikePattern(keyword)
		if err != nil {
			return nil, 0, err
		}
		pattern = "%" + pattern + "%"
		baseQuery = baseQuery.Where(
			"(top_ups.trade_no LIKE ? ESCAPE '!' OR users.username LIKE ? ESCAPE '!' OR users.email LIKE ? ESCAPE '!')",
			pattern, pattern, pattern,
		)
	}

	var total int64
	if err := baseQuery.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	rows := make([]*TopUpRefundRequest, 0)
	err := baseQuery.
		Select("top_ups.*, users.username AS username, users.email AS email, users.quota AS user_quota").
		Order("CASE top_ups.refund_status WHEN 'pending' THEN 0 WHEN 'refunding' THEN 1 ELSE 2 END, top_ups.refund_apply_time DESC, top_ups.id DESC").
		Limit(pageInfo.GetPageSize()).
		Offset(pageInfo.GetStartIdx()).
		Scan(&rows).Error
	if err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}

// GetAlipayTopUpRefundRequests 保留原有函数名；结果同时包含微信退款申请。
func GetAlipayTopUpRefundRequests(keyword string, status string, pageInfo *common.PageInfo) ([]*TopUpRefundRequest, int64, error) {
	return GetTopUpRefundRequests(keyword, status, pageInfo)
}

// GetTopUpRefundPendingCount 返回支付宝与微信待审核退款申请数量。
func GetTopUpRefundPendingCount() (int64, error) {
	var count int64
	err := DB.Model(&TopUp{}).
		Where("payment_provider IN ? AND refund_status = ?", []string{PaymentProviderAlipay, PaymentProviderWechat}, RefundStatusPending).
		Count(&count).Error
	return count, err
}

// GetAlipayTopUpRefundPendingCount 保留原有函数名。
func GetAlipayTopUpRefundPendingCount() (int64, error) {
	return GetTopUpRefundPendingCount()
}

// GetRefundingWechatTopUps 返回一批退款处理中的微信直连订单，供后台对账任务主动查询退款结果。
func GetRefundingWechatTopUps(afterID int, limit int) ([]*TopUp, error) {
	if limit <= 0 {
		return nil, nil
	}
	query := DB.Where("payment_provider = ? AND refund_status = ?", PaymentProviderWechat, RefundStatusRefunding)
	if afterID > 0 {
		query = query.Where("id > ?", afterID)
	}
	var topUps []*TopUp
	err := query.Order("id asc").Limit(limit).Find(&topUps).Error
	return topUps, err
}
