package model

import (
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"

	"github.com/shopspring/decimal"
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
	ThresholdQuota  int
	UserQuotaBefore int
	UserQuotaAfter  int
}

func lockAlipayTopUpByTradeNo(tx *gorm.DB, tradeNo string) (*TopUp, error) {
	var topUp TopUp
	if err := lockForUpdate(tx).Where("trade_no = ?", tradeNo).First(&topUp).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, common.NewMessage("Top-up order does not exist")
		}
		return nil, err
	}
	return &topUp, nil
}

// CalculateAlipayTopUpRefundQuota 按入账时的同一公式计算整单应扣回的额度。
func CalculateAlipayTopUpRefundQuota(topUp *TopUp) (int, error) {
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

// CalculateAlipayRefundThresholdQuota 计算普通同意退款所需的判定额度：
// 向上取整(refundQuota × percent / 100)，全程使用十进制避免溢出和舍入误差。
func CalculateAlipayRefundThresholdQuota(refundQuota int, percent int) (int, error) {
	if refundQuota <= 0 {
		return 0, ErrInvalidTopUpQuota
	}
	if percent < 1 || percent > 100 {
		return 0, common.NewMessage("Alipay refund balance threshold percent must be an integer between 1 and 100")
	}
	threshold := decimal.NewFromInt(int64(refundQuota)).
		Mul(decimal.NewFromInt(int64(percent))).
		Div(decimal.NewFromInt(100)).
		Ceil()
	quota, err := common.WalletQuotaFromDecimalStrict(threshold)
	if err != nil {
		return 0, ErrWalletQuotaLimitExceeded
	}
	return quota, nil
}

func refundApplyBalanceInsufficientError(currentQuota int, requiredQuota int) error {
	return common.NewMessage("Insufficient balance. Current balance: {{current_balance}}, required quota: {{required_quota}}", map[string]any{
		"current_balance": logger.FormatQuota(currentQuota),
		"required_quota":  logger.FormatQuota(requiredQuota),
	})
}

func refundApproveBalanceInsufficientError(currentQuota int, thresholdQuota int) error {
	return common.NewMessage("User balance is below the refund threshold. Current balance: {{current_balance}}, required threshold: {{threshold}}", map[string]any{
		"current_balance": logger.FormatQuota(currentQuota),
		"threshold":       logger.FormatQuota(thresholdQuota),
	})
}

// ApplyAlipayTopUpRefund 用户申请整单退款：仅本人、已支付的支付宝订单可申请，
// 申请时按全额检查当前余额，并在事务内加行锁与条件更新为待审核。
func ApplyAlipayTopUpRefund(userId int, tradeNo string) (*TopUp, int, error) {
	tradeNo = strings.TrimSpace(tradeNo)
	if userId <= 0 || tradeNo == "" {
		return nil, 0, common.NewMessage("Top-up order does not exist")
	}

	var updatedTopUp *TopUp
	var refundQuota int
	err := DB.Transaction(func(tx *gorm.DB) error {
		topUp, err := lockAlipayTopUpByTradeNo(tx, tradeNo)
		if err != nil {
			return err
		}
		if topUp.UserId != userId {
			return common.NewMessage("Top-up order does not exist")
		}
		if topUp.PaymentProvider != PaymentProviderAlipay {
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

		refundQuota, err = CalculateAlipayTopUpRefundQuota(topUp)
		if err != nil {
			return err
		}

		var user User
		if err := lockForUpdate(tx).Select("id", "quota").First(&user, userId).Error; err != nil {
			return err
		}
		if user.Quota < refundQuota {
			return refundApplyBalanceInsufficientError(user.Quota, refundQuota)
		}

		now := common.GetTimestamp()
		updateResult := tx.Model(&TopUp{}).
			Where("id = ? AND status = ? AND refund_status IN ?", topUp.Id, common.TopUpStatusSuccess, []string{"", RefundStatusRejected}).
			Updates(map[string]any{
				"refund_status":        RefundStatusPending,
				"refund_reject_reason": "",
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

// RejectAlipayTopUpRefund 管理员拒绝待审核退款申请，拒绝原因必填且不超过 255 字符。
func RejectAlipayTopUpRefund(tradeNo string, reason string) (*TopUp, error) {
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
		topUp, err := lockAlipayTopUpByTradeNo(tx, tradeNo)
		if err != nil {
			return err
		}
		if topUp.PaymentProvider != PaymentProviderAlipay || topUp.RefundStatus == "" {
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

// StartAlipayTopUpRefund 管理员同意（或强制）退款时，在事务内校验判定值、
// 加锁扣减用户额度并把订单推进到 refunding，随后由调用方调用支付宝退款。
func StartAlipayTopUpRefund(tradeNo string, force bool, thresholdPercent int) (*TopUpRefundStartResult, error) {
	tradeNo = strings.TrimSpace(tradeNo)
	if tradeNo == "" {
		return nil, common.NewMessage("Top-up order does not exist")
	}

	var startResult *TopUpRefundStartResult
	err := DB.Transaction(func(tx *gorm.DB) error {
		topUp, err := lockAlipayTopUpByTradeNo(tx, tradeNo)
		if err != nil {
			return err
		}
		if topUp.PaymentProvider != PaymentProviderAlipay {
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

		refundQuota, err := CalculateAlipayTopUpRefundQuota(topUp)
		if err != nil {
			return err
		}
		thresholdQuota, err := CalculateAlipayRefundThresholdQuota(refundQuota, thresholdPercent)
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
		if !force && user.Quota < thresholdQuota {
			return refundApproveBalanceInsufficientError(user.Quota, thresholdQuota)
		}

		userQuotaAfter, err := common.WalletQuotaFromDecimalStrict(
			decimal.NewFromInt(int64(user.Quota)).Sub(decimal.NewFromInt(int64(refundQuota))),
		)
		if err != nil || userQuotaAfter < -common.MaxWalletQuota || userQuotaAfter > common.MaxWalletQuota {
			return ErrWalletQuotaLimitExceeded
		}

		updateUser := tx.Model(&User{}).Where("id = ? AND quota >= ?", topUp.UserId, thresholdQuota)
		if force {
			// 强制退款跳过余额判定，只保留避免扣减后低于安全下限的条件。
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
				return refundApproveBalanceInsufficientError(latest.Quota, thresholdQuota)
			}
			return refundApproveBalanceInsufficientError(user.Quota, thresholdQuota)
		}

		topUpUpdateResult := tx.Model(&TopUp{}).
			Where("id = ? AND status = ? AND refund_status = ?", topUp.Id, common.TopUpStatusSuccess, RefundStatusPending).
			Updates(map[string]any{
				"refund_status": RefundStatusRefunding,
			})
		if topUpUpdateResult.Error != nil {
			return topUpUpdateResult.Error
		}
		if topUpUpdateResult.RowsAffected != 1 {
			return common.NewMessage("Refund request status changed; please refresh and try again")
		}

		topUp.RefundStatus = RefundStatusRefunding
		startResult = &TopUpRefundStartResult{
			TopUp:           topUp,
			RefundQuota:     refundQuota,
			ThresholdQuota:  thresholdQuota,
			UserQuotaBefore: user.Quota,
			UserQuotaAfter:  userQuotaAfter,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	delta := startResult.UserQuotaAfter - startResult.UserQuotaBefore
	syncUserQuotaCacheDelta(startResult.TopUp.UserId, delta, common.LogText("alipay refund deduction"))
	return startResult, nil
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
		topUp, err := lockAlipayTopUpByTradeNo(tx, tradeNo)
		if err != nil {
			return err
		}
		if topUp.PaymentProvider != PaymentProviderAlipay {
			return common.NewMessage("Refund request not found")
		}
		if topUp.RefundStatus == RefundStatusPending {
			updatedTopUp = topUp
			return nil
		}
		if topUp.RefundStatus != RefundStatusRefunding {
			return ErrTopUpRefundNotProcessing
		}

		refundQuota, err := CalculateAlipayTopUpRefundQuota(topUp)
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
		after, err := common.WalletQuotaFromDecimalStrict(
			decimal.NewFromInt(int64(user.Quota)).Add(decimal.NewFromInt(int64(refundQuota))),
		)
		if err != nil || after < -common.MaxWalletQuota || after > common.MaxWalletQuota {
			return ErrWalletQuotaLimitExceeded
		}

		maxCurrentQuota := common.MaxWalletQuota - refundQuota
		userUpdateResult := tx.Model(&User{}).
			Where("id = ? AND quota <= ?", topUp.UserId, maxCurrentQuota).
			UpdateColumn("quota", gorm.Expr("quota + ?", refundQuota))
		if userUpdateResult.Error != nil {
			return userUpdateResult.Error
		}
		if userUpdateResult.RowsAffected != 1 {
			return ErrWalletQuotaLimitExceeded
		}

		topUpUpdateResult := tx.Model(&TopUp{}).
			Where("id = ? AND refund_status = ?", topUp.Id, RefundStatusRefunding).
			Updates(map[string]any{
				"refund_status": RefundStatusPending,
				"refund_time":   0,
			})
		if topUpUpdateResult.Error != nil {
			return topUpUpdateResult.Error
		}
		if topUpUpdateResult.RowsAffected != 1 {
			return common.NewMessage("Refund request status changed; please refresh and try again")
		}

		topUp.RefundStatus = RefundStatusPending
		topUp.RefundTime = 0
		updatedTopUp = topUp
		restoredQuota = refundQuota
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

// MarkAlipayTopUpRefunded 将处理中的退款订单标记为已退款并记录退款时间。
func MarkAlipayTopUpRefunded(tradeNo string) (*TopUp, bool, error) {
	tradeNo = strings.TrimSpace(tradeNo)
	if tradeNo == "" {
		return nil, false, common.NewMessage("Top-up order does not exist")
	}

	var updatedTopUp *TopUp
	var changed bool
	err := DB.Transaction(func(tx *gorm.DB) error {
		topUp, err := lockAlipayTopUpByTradeNo(tx, tradeNo)
		if err != nil {
			return err
		}
		if topUp.PaymentProvider != PaymentProviderAlipay {
			return common.NewMessage("Refund request not found")
		}
		if topUp.RefundStatus == RefundStatusRefunded {
			updatedTopUp = topUp
			return nil
		}
		if topUp.RefundStatus != RefundStatusRefunding {
			return ErrTopUpRefundNotProcessing
		}

		now := common.GetTimestamp()
		updateResult := tx.Model(&TopUp{}).
			Where("id = ? AND refund_status = ?", topUp.Id, RefundStatusRefunding).
			Updates(map[string]any{
				"refund_status": RefundStatusRefunded,
				"refund_time":   now,
			})
		if updateResult.Error != nil {
			return updateResult.Error
		}
		if updateResult.RowsAffected != 1 {
			return common.NewMessage("Refund request status changed; please refresh and try again")
		}
		topUp.RefundStatus = RefundStatusRefunded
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

// GetAlipayTopUpRefundRequests 分页查询退款申请，支持按订单号/用户名/邮箱搜索和退款状态筛选。
func GetAlipayTopUpRefundRequests(keyword string, status string, pageInfo *common.PageInfo) ([]*TopUpRefundRequest, int64, error) {
	status = strings.TrimSpace(status)
	switch status {
	case "", RefundStatusPending, RefundStatusRefunding, RefundStatusRefunded, RefundStatusRejected:
	default:
		return nil, 0, common.NewMessage("Invalid refund status")
	}

	baseQuery := DB.Model(&TopUp{}).
		Joins("LEFT JOIN users ON users.id = top_ups.user_id").
		Where("top_ups.payment_provider = ? AND top_ups.refund_status <> ''", PaymentProviderAlipay)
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

// GetAlipayTopUpRefundPendingCount 返回待审核退款申请数量。
func GetAlipayTopUpRefundPendingCount() (int64, error) {
	var count int64
	err := DB.Model(&TopUp{}).
		Where("payment_provider = ? AND refund_status = ?", PaymentProviderAlipay, RefundStatusPending).
		Count(&count).Error
	return count, err
}
