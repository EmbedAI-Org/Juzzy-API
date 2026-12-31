package model

import (
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/setting"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

type TopUp struct {
	Id              int     `json:"id"`
	UserId          int     `json:"user_id" gorm:"index"`
	Amount          int64   `json:"amount"`
	Money           float64 `json:"money"`
	TradeNo         string  `json:"trade_no" gorm:"unique;type:varchar(255);index"`
	PaymentMethod   string  `json:"payment_method" gorm:"type:varchar(50)"`
	PaymentProvider string  `json:"payment_provider" gorm:"type:varchar(50);default:'';index:idx_top_ups_provider_status_create,priority:1"`
	CreateTime      int64   `json:"create_time" gorm:"index:idx_top_ups_provider_status_create,priority:3"`
	CompleteTime    int64   `json:"complete_time"`
	Status          string  `json:"status" gorm:"type:varchar(20);index:idx_top_ups_provider_status_create,priority:2"`
	// 支付宝订单退款状态：'' 未申请 / pending 待审核 / refunding 退款处理中 / refunded 已退款 / rejected 已拒绝。
	RefundStatus       string `json:"refund_status" gorm:"type:varchar(20);default:''"`
	RefundRejectReason string `json:"refund_reject_reason" gorm:"type:varchar(255);default:''"`
	RefundApplyTime    int64  `json:"refund_apply_time"`
	RefundTime         int64  `json:"refund_time"`
	// 微信支付专用字段：微信支付订单号、实付金额（分）、Native 二维码链接、
	// 当前商户退款单号以及退款失败/异常原因。
	ProviderTradeNo  string `json:"provider_trade_no" gorm:"type:varchar(64);default:''"`
	PayMoneyFen      int64  `json:"pay_money_fen" gorm:"default:0"`
	PayURL           string `json:"-" gorm:"type:text"`
	RefundNo         string `json:"refund_no" gorm:"type:varchar(64);default:''"`
	RefundFailReason string `json:"refund_fail_reason" gorm:"type:varchar(255);default:''"`
	// 公对公转账订单的非持久化明细视图，仅查询返回列表时附加。
	BankTransfer *BankTransferOrderView `json:"bank_transfer,omitempty" gorm:"-"`
}

const (
	PaymentMethodAlipay       = "alipay_direct"
	PaymentMethodWechat       = "wechat_direct"
	PaymentMethodBankTransfer = "bank_transfer"
	PaymentMethodStripe       = "stripe"
	PaymentMethodCreem        = "creem"
	PaymentMethodWaffo        = "waffo"
	PaymentMethodWaffoPancake = "waffo_pancake"
	PaymentMethodBalance      = "balance"
)

const (
	PaymentProviderEpay         = "epay"
	PaymentProviderAlipay       = "alipay"
	PaymentProviderWechat       = "wechat"
	PaymentProviderBankTransfer = "bank_transfer"
	PaymentProviderStripe       = "stripe"
	PaymentProviderCreem        = "creem"
	PaymentProviderWaffo        = "waffo"
	PaymentProviderWaffoPancake = "waffo_pancake"
	PaymentProviderBalance      = "balance"
)

var (
	ErrPaymentMethodMismatch = errors.New("payment method mismatch")
	ErrTopUpNotFound         = errors.New("topup not found")
	ErrTopUpStatusInvalid    = errors.New("topup status invalid")
	ErrTopUpAmountMismatch   = errors.New("top-up amount mismatch")
	// ErrTopUpTransactionMismatch 表示微信支付交易号与已保存订单不一致。
	ErrTopUpTransactionMismatch = errors.New("payment transaction id mismatch")
	// ErrTopUpLatePaymentRejected 表示迟到支付超出宽限期或宽限期已关闭，不能自动入账。
	ErrTopUpLatePaymentRejected = errors.New("late payment outside grace period")
	// The quota errors reach the web console, so they carry message keys.
	ErrInvalidTopUpQuota        error = common.NewMessage("Invalid top-up quota")
	ErrTopUpQuotaLimitExceeded  error = common.NewMessage("Top-up quota limit exceeded")
	ErrWalletQuotaLimitExceeded error = common.NewMessage("Wallet quota limit exceeded")
)

func (topUp *TopUp) Insert() error {
	var err error
	err = DB.Create(topUp).Error
	return err
}

// IsTerminalTopUpStatus 报告充值订单是否已处于终态（成功、失败、过期或用户关闭）。
func IsTerminalTopUpStatus(status string) bool {
	switch status {
	case common.TopUpStatusSuccess, common.TopUpStatusFailed, common.TopUpStatusExpired, common.TopUpStatusClosed:
		return true
	default:
		return false
	}
}

func topUpQuotaMaxCurrent(creditedQuota int) (int, error) {
	if creditedQuota <= 0 || creditedQuota > common.MaxWalletQuota {
		return 0, ErrInvalidTopUpQuota
	}
	return common.MaxWalletQuota - creditedQuota, nil
}

// ValidateTopUpQuotaCapacity performs the user-facing pre-payment check. The
// settlement path repeats the same invariant with an atomic conditional
// update, because the wallet balance can change after checkout creation.
func ValidateTopUpQuotaCapacity(userId int, creditedQuota int) error {
	maxCurrentQuota, err := topUpQuotaMaxCurrent(creditedQuota)
	if err != nil {
		return err
	}

	var user User
	if err := DB.Select("quota").Where("id = ?", userId).First(&user).Error; err != nil {
		return err
	}
	if user.Quota > maxCurrentQuota {
		return ErrTopUpQuotaLimitExceeded
	}
	return nil
}

// creditTopUpQuota atomically enforces the wallet ceiling while adding quota.
// Keeping the predicate and increment in one UPDATE prevents two
// concurrent callbacks from both passing a separate read/check.
func creditTopUpQuota(tx *gorm.DB, userId int, creditedQuota int, updates map[string]any) error {
	maxCurrentQuota, err := topUpQuotaMaxCurrent(creditedQuota)
	if err != nil {
		return err
	}

	updateFields := make(map[string]any, len(updates)+1)
	maps.Copy(updateFields, updates)
	updateFields["quota"] = gorm.Expr("quota + ?", creditedQuota)

	result := tx.Model(&User{}).
		Where("id = ? AND quota <= ?", userId, maxCurrentQuota).
		Updates(updateFields)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 1 {
		return nil
	}

	var count int64
	if err := tx.Model(&User{}).Where("id = ?", userId).Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return gorm.ErrRecordNotFound
	}
	return ErrTopUpQuotaLimitExceeded
}

func (topUp *TopUp) Update() error {
	var err error
	err = DB.Save(topUp).Error
	return err
}

func GetTopUpById(id int) *TopUp {
	var topUp *TopUp
	var err error
	err = DB.Where("id = ?", id).First(&topUp).Error
	if err != nil {
		return nil
	}
	return topUp
}

func GetTopUpByTradeNo(tradeNo string) *TopUp {
	var topUp *TopUp
	var err error
	err = DB.Where("trade_no = ?", tradeNo).First(&topUp).Error
	if err != nil {
		return nil
	}
	return topUp
}

// GetPendingAlipayTopUpsBefore returns a batch of pending Alipay direct orders
// created no later than createdBefore, for background reconciliation. Passing
// afterID advances the scan past previously processed orders.
func getPendingTopUpsBefore(provider string, createdBefore int64, afterID int, limit int) ([]*TopUp, error) {
	if limit <= 0 {
		return nil, nil
	}
	query := DB.Where("payment_provider = ? AND status = ? AND create_time <= ?",
		provider, common.TopUpStatusPending, createdBefore)
	if afterID > 0 {
		query = query.Where("id > ?", afterID)
	}
	var topUps []*TopUp
	err := query.Order("id asc").Limit(limit).Find(&topUps).Error
	return topUps, err
}

func GetPendingAlipayTopUpsBefore(createdBefore int64, afterID int, limit int) ([]*TopUp, error) {
	return getPendingTopUpsBefore(PaymentProviderAlipay, createdBefore, afterID, limit)
}

// GetPendingWechatTopUpsBefore 返回一批待支付的微信直连订单，供后台对账任务查单/关单。
func GetPendingWechatTopUpsBefore(createdBefore int64, afterID int, limit int) ([]*TopUp, error) {
	return getPendingTopUpsBefore(PaymentProviderWechat, createdBefore, afterID, limit)
}

// GetExpiredAlipayTopUpsForLateCheck returns expired Alipay direct orders created
// within [createdAfter, createdBefore], used to re-check orders that expired
// recently for a possible late payment. Passing afterID advances the scan.
func getExpiredTopUpsForLateCheck(provider string, createdAfter, createdBefore int64, afterID int, limit int) ([]*TopUp, error) {
	if limit <= 0 {
		return nil, nil
	}
	query := DB.Where("payment_provider = ? AND status = ? AND create_time >= ? AND create_time <= ?",
		provider, common.TopUpStatusExpired, createdAfter, createdBefore)
	if afterID > 0 {
		query = query.Where("id > ?", afterID)
	}
	var topUps []*TopUp
	err := query.Order("id asc").Limit(limit).Find(&topUps).Error
	return topUps, err
}

func GetExpiredAlipayTopUpsForLateCheck(createdAfter, createdBefore int64, afterID int, limit int) ([]*TopUp, error) {
	return getExpiredTopUpsForLateCheck(PaymentProviderAlipay, createdAfter, createdBefore, afterID, limit)
}

// GetExpiredWechatTopUpsForLateCheck 返回宽限期内需要复查是否迟到支付的微信直连订单。
func GetExpiredWechatTopUpsForLateCheck(createdAfter, createdBefore int64, afterID int, limit int) ([]*TopUp, error) {
	return getExpiredTopUpsForLateCheck(PaymentProviderWechat, createdAfter, createdBefore, afterID, limit)
}

// IsAlipayLateSettlementAllowed reports whether an expired Alipay order is still
// inside the configured grace window and may be settled by a late payment.
func IsAlipayLateSettlementAllowed(topUp *TopUp) bool {
	if topUp == nil || topUp.CreateTime <= 0 || setting.AlipayLatePaymentGraceHours <= 0 {
		return false
	}
	deadline := time.Unix(topUp.CreateTime, 0).Add(
		time.Duration(setting.AlipayLatePaymentGraceHours) * time.Hour,
	)
	return !time.Now().After(deadline)
}

// IsWechatLateSettlementAllowed 报告超时微信订单是否仍在迟到支付宽限期内。
func IsWechatLateSettlementAllowed(topUp *TopUp) bool {
	if topUp == nil || topUp.CreateTime <= 0 || setting.WechatLatePaymentGraceHours <= 0 {
		return false
	}
	deadline := time.Unix(topUp.CreateTime, 0).Add(
		time.Duration(setting.WechatLatePaymentGraceHours) * time.Hour,
	)
	return !time.Now().After(deadline)
}

func UpdatePendingTopUpStatus(tradeNo string, expectedPaymentProvider string, targetStatus string) error {
	if tradeNo == "" {
		return errors.New("payment order number not provided")
	}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	return DB.Transaction(func(tx *gorm.DB) error {
		topUp := &TopUp{}
		if err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(topUp).Error; err != nil {
			return ErrTopUpNotFound
		}
		if expectedPaymentProvider != "" && topUp.PaymentProvider != expectedPaymentProvider {
			return ErrPaymentMethodMismatch
		}
		if topUp.Status != common.TopUpStatusPending {
			return ErrTopUpStatusInvalid
		}

		topUp.Status = targetStatus
		return tx.Save(topUp).Error
	})
}

// RechargeEpay 原子完成易支付订单：订单行锁、状态校验、成功更新与用户额度增加
// 在同一个事务内完成，因此同一订单的并发/重复回调（包括多实例部署下）最多充值一次。
// alreadyDone=true 表示订单此前已完成，本次为幂等重复回调。
// 进程内的 LockOrder 只是优化，正确性由本函数的数据库行锁保证。
func RechargeEpay(tradeNo string, actualPaymentMethod string, callerIp string) (alreadyDone bool, err error) {
	if tradeNo == "" {
		return false, errors.New("payment order number not provided")
	}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	var quotaToAdd int
	topUp := &TopUp{}
	err = DB.Transaction(func(tx *gorm.DB) error {
		if err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(topUp).Error; err != nil {
			return ErrTopUpNotFound
		}
		if topUp.PaymentProvider != PaymentProviderEpay {
			return ErrPaymentMethodMismatch
		}
		if topUp.Status == common.TopUpStatusSuccess {
			alreadyDone = true
			return nil
		}
		if topUp.Status != common.TopUpStatusPending {
			return ErrTopUpStatusInvalid
		}
		if actualPaymentMethod != "" && topUp.PaymentMethod != actualPaymentMethod {
			topUp.PaymentMethod = actualPaymentMethod
		}
		var quotaErr error
		quotaToAdd, quotaErr = common.WalletQuotaFromDecimalStrict(
			decimal.NewFromInt(topUp.Amount).Mul(decimal.NewFromFloat(common.QuotaPerUnit)),
		)
		if quotaErr != nil || quotaToAdd <= 0 {
			return ErrInvalidTopUpQuota
		}
		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		if err := tx.Save(topUp).Error; err != nil {
			return err
		}
		return creditTopUpQuota(tx, topUp.UserId, quotaToAdd, nil)
	})
	if err != nil {
		if !errors.Is(err, ErrTopUpNotFound) && !errors.Is(err, ErrPaymentMethodMismatch) && !errors.Is(err, ErrTopUpStatusInvalid) {
			common.SysError(common.LogText("epay topup failed: %s", err.Error()))
		}
		return false, err
	}
	if alreadyDone {
		return true, nil
	}
	syncCreditUserQuotaCache(topUp.UserId, quotaToAdd, common.LogText("epay topup"))

	common.SysLog(common.LogText("Epay top-up succeeded trade_no=%s user_id=%d quota_to_add=%d money=%.2f", topUp.TradeNo, topUp.UserId, quotaToAdd, topUp.Money))
	RecordTopupLog(topUp.UserId, common.NewMessage("Online top-up succeeded, amount added: {{quota}}, payment amount: {{amount}}", map[string]any{"quota": logger.FormatQuota(quotaToAdd), "amount": fmt.Sprintf("%f", topUp.Money)}), callerIp, topUp.PaymentMethod, PaymentProviderEpay)
	return false, nil
}

// RechargeAlipay 原子完成支付宝直连订单：订单行锁、状态校验、金额校验、
// 成功更新与用户额度增加在同一事务内完成，重复回调（含纯查单与通知并发）最多入账一次。
// pending 订单正常入账；expired 与用户主动关闭（closed）的订单在宽限期内收到支付宝成功结果时
// 也允许自动补入账（支付宝电脑网站支付链接在关闭时可能尚未在支付宝侧创建交易），
// 此时 late=true 供上层记录迟到支付日志/告警；宽限期外或 grace=0 仍拒绝并保持原状态。
// alreadyDone=true 表示订单此前已完成，本次为幂等重复请求。
func RechargeAlipay(tradeNo string, paidAmount string, callerIp string) (alreadyDone bool, late bool, err error) {
	if tradeNo == "" {
		return false, false, errors.New("payment order number not provided")
	}
	paid, err := decimal.NewFromString(strings.TrimSpace(paidAmount))
	if err != nil || paid.IsNegative() {
		return false, false, ErrTopUpAmountMismatch
	}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	var quotaToAdd int
	topUp := &TopUp{}
	err = DB.Transaction(func(tx *gorm.DB) error {
		if err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(topUp).Error; err != nil {
			return ErrTopUpNotFound
		}
		if topUp.PaymentProvider != PaymentProviderAlipay {
			return ErrPaymentMethodMismatch
		}
		if !paid.Equal(decimal.NewFromFloat(topUp.Money).Round(2)) {
			return ErrTopUpAmountMismatch
		}
		if topUp.Status == common.TopUpStatusSuccess {
			alreadyDone = true
			return nil
		}
		switch topUp.Status {
		case common.TopUpStatusPending:
		case common.TopUpStatusExpired, common.TopUpStatusClosed:
			if !IsAlipayLateSettlementAllowed(topUp) {
				return ErrTopUpLatePaymentRejected
			}
			late = true
		default:
			return ErrTopUpStatusInvalid
		}
		var quotaErr error
		quotaToAdd, quotaErr = common.WalletQuotaFromDecimalStrict(
			decimal.NewFromInt(topUp.Amount).Mul(decimal.NewFromFloat(common.QuotaPerUnit)),
		)
		if quotaErr != nil || quotaToAdd <= 0 {
			return ErrInvalidTopUpQuota
		}
		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		if err := tx.Save(topUp).Error; err != nil {
			return err
		}
		return creditTopUpQuota(tx, topUp.UserId, quotaToAdd, nil)
	})
	if err != nil {
		if !errors.Is(err, ErrTopUpNotFound) && !errors.Is(err, ErrPaymentMethodMismatch) &&
			!errors.Is(err, ErrTopUpStatusInvalid) && !errors.Is(err, ErrTopUpAmountMismatch) &&
			!errors.Is(err, ErrTopUpLatePaymentRejected) {
			common.SysError(common.LogText("alipay topup failed: %s", err.Error()))
		}
		return false, false, err
	}
	if alreadyDone {
		return true, false, nil
	}
	syncCreditUserQuotaCache(topUp.UserId, quotaToAdd, common.LogText("alipay topup"))

	if late {
		common.SysLog(common.LogText("Alipay LATE top-up succeeded trade_no=%s user_id=%d quota_to_add=%d money=%.2f created_at=%d", topUp.TradeNo, topUp.UserId, quotaToAdd, topUp.Money, topUp.CreateTime))
	} else {
		common.SysLog(common.LogText("Alipay top-up succeeded trade_no=%s user_id=%d quota_to_add=%d money=%.2f", topUp.TradeNo, topUp.UserId, quotaToAdd, topUp.Money))
	}
	RecordTopupLog(topUp.UserId, common.NewMessage("Online top-up succeeded, amount added: {{quota}}, payment amount: {{amount}}", map[string]any{"quota": logger.FormatQuota(quotaToAdd), "amount": fmt.Sprintf("%.2f", topUp.Money)}), callerIp, topUp.PaymentMethod, PaymentProviderAlipay)
	return false, late, nil
}

// RechargeWechat 原子完成微信直连订单：订单行锁、订单归属/金额/币种校验、
// 成功状态更新与用户额度增加在同一事务内完成。重复回调与查单并发时最多入账一次；
// expired 订单在宽限期内收到成功结果允许自动补入账（late=true）。
func RechargeWechat(tradeNo string, transactionId string, totalFen int64, currency string, callerIp string) (alreadyDone bool, late bool, err error) {
	tradeNo = strings.TrimSpace(tradeNo)
	transactionId = strings.TrimSpace(transactionId)
	if tradeNo == "" {
		return false, false, errors.New("payment order number not provided")
	}
	if transactionId == "" || totalFen <= 0 || currency != "CNY" {
		return false, false, ErrTopUpAmountMismatch
	}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	var quotaToAdd int
	topUp := &TopUp{}
	err = DB.Transaction(func(tx *gorm.DB) error {
		if err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(topUp).Error; err != nil {
			return ErrTopUpNotFound
		}
		if topUp.PaymentProvider != PaymentProviderWechat {
			return ErrPaymentMethodMismatch
		}
		if topUp.PayMoneyFen <= 0 || topUp.PayMoneyFen != totalFen || currency != "CNY" {
			return ErrTopUpAmountMismatch
		}
		if topUp.ProviderTradeNo != "" && topUp.ProviderTradeNo != transactionId {
			return ErrTopUpTransactionMismatch
		}
		if topUp.Status == common.TopUpStatusSuccess {
			alreadyDone = true
			if topUp.ProviderTradeNo == "" {
				if err := tx.Model(&TopUp{}).
					Where("id = ? AND provider_trade_no = ''", topUp.Id).
					UpdateColumn("provider_trade_no", transactionId).Error; err != nil {
					return err
				}
				topUp.ProviderTradeNo = transactionId
			}
			return nil
		}
		switch topUp.Status {
		case common.TopUpStatusPending:
		case common.TopUpStatusExpired:
			if !IsWechatLateSettlementAllowed(topUp) {
				return ErrTopUpLatePaymentRejected
			}
			late = true
		default:
			return ErrTopUpStatusInvalid
		}
		var quotaErr error
		quotaToAdd, quotaErr = common.WalletQuotaFromDecimalStrict(
			decimal.NewFromInt(topUp.Amount).Mul(decimal.NewFromFloat(common.QuotaPerUnit)),
		)
		if quotaErr != nil || quotaToAdd <= 0 {
			return ErrInvalidTopUpQuota
		}
		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		topUp.ProviderTradeNo = transactionId
		if err := tx.Save(topUp).Error; err != nil {
			return err
		}
		return creditTopUpQuota(tx, topUp.UserId, quotaToAdd, nil)
	})
	if err != nil {
		if !errors.Is(err, ErrTopUpNotFound) && !errors.Is(err, ErrPaymentMethodMismatch) &&
			!errors.Is(err, ErrTopUpStatusInvalid) && !errors.Is(err, ErrTopUpAmountMismatch) &&
			!errors.Is(err, ErrTopUpTransactionMismatch) && !errors.Is(err, ErrTopUpLatePaymentRejected) {
			common.SysError(common.LogText("wechat topup failed: %s", err.Error()))
		}
		return false, false, err
	}
	if alreadyDone {
		return true, false, nil
	}
	syncCreditUserQuotaCache(topUp.UserId, quotaToAdd, common.LogText("wechat topup"))

	if late {
		common.SysLog(common.LogText("WeChat LATE top-up succeeded trade_no=%s user_id=%d quota_to_add=%d money=%.2f created_at=%d", topUp.TradeNo, topUp.UserId, quotaToAdd, topUp.Money, topUp.CreateTime))
	} else {
		common.SysLog(common.LogText("WeChat top-up succeeded trade_no=%s user_id=%d quota_to_add=%d money=%.2f", topUp.TradeNo, topUp.UserId, quotaToAdd, topUp.Money))
	}
	RecordTopupLog(topUp.UserId, common.NewMessage("Online top-up succeeded, amount added: {{quota}}, payment amount: {{amount}}", map[string]any{"quota": logger.FormatQuota(quotaToAdd), "amount": fmt.Sprintf("%.2f", topUp.Money)}), callerIp, topUp.PaymentMethod, PaymentProviderWechat)
	return false, late, nil
}

func Recharge(referenceId string, customerId string, callerIp string) (err error) {
	if referenceId == "" {
		return errors.New("payment order number not provided")
	}

	var quota int
	topUp := &TopUp{}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	err = DB.Transaction(func(tx *gorm.DB) error {
		err := lockForUpdate(tx).Where(refCol+" = ?", referenceId).First(topUp).Error
		if err != nil {
			return errors.New("top-up order not found")
		}

		if topUp.PaymentProvider != PaymentProviderStripe {
			return ErrPaymentMethodMismatch
		}

		if topUp.Status != common.TopUpStatusPending {
			return errors.New("invalid top-up order status")
		}

		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		err = tx.Save(topUp).Error
		if err != nil {
			return err
		}

		quota, err = common.WalletQuotaFromDecimalStrict(
			decimal.NewFromFloat(topUp.Money).Mul(decimal.NewFromFloat(common.QuotaPerUnit)),
		)
		if err != nil || quota <= 0 {
			return ErrInvalidTopUpQuota
		}
		return creditTopUpQuota(tx, topUp.UserId, quota, map[string]any{
			"stripe_customer": customerId,
		})
	})

	if err != nil {
		common.SysError(common.LogText("topup failed: %s", err.Error()))
		return errors.New("top-up failed")
	}
	syncCreditUserQuotaCache(topUp.UserId, quota, common.LogText("stripe topup"))

	RecordTopupLog(topUp.UserId, common.NewMessage("Online top-up succeeded, amount added: {{quota}}, payment amount: {{amount}}", map[string]any{"quota": logger.FormatQuota(quota), "amount": topUp.Amount}), callerIp, topUp.PaymentMethod, PaymentMethodStripe)

	return nil
}

// topUpQueryWindowSeconds 限制充值记录查询的时间窗口（秒）。
const topUpQueryWindowSeconds int64 = 30 * 24 * 60 * 60

// 按退款状态筛选：any 表示所有非空退款状态（待审核、处理中、已退款、已拒绝）。
func filterUserTopUpsByRefundStatus(query *gorm.DB, refundStatus []string) *gorm.DB {
	if len(refundStatus) > 0 && refundStatus[0] == "any" {
		return query.Where("refund_status <> ''")
	}
	return query
}

// topUpQueryCutoff 返回允许查询的最早 create_time（秒级 Unix 时间戳）。
func topUpQueryCutoff() int64 {
	return common.GetTimestamp() - topUpQueryWindowSeconds
}

// userTopUpQueryCondition 返回用户历史订单可见条件：普通记录限制最近 30 天，
// 支付宝直连与微信直连的成功订单不受时间窗口限制，便于查看和申请退款；
// 公对公转账订单供本人长期查看回单与发票，不受时间窗口和状态限制。
func userTopUpQueryCondition(userId int) (string, []any) {
	return "user_id = ? AND (create_time >= ? OR (payment_provider = ? AND status = ?) OR (payment_provider = ? AND status = ?) OR payment_provider = ?)",
		[]any{userId, topUpQueryCutoff(), PaymentProviderAlipay, common.TopUpStatusSuccess, PaymentProviderWechat, common.TopUpStatusSuccess, PaymentProviderBankTransfer}
}

func GetUserTopUps(userId int, pageInfo *common.PageInfo, refundStatus ...string) (topups []*TopUp, total int64, err error) {
	// Start transaction
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	where, args := userTopUpQueryCondition(userId)
	query := filterUserTopUpsByRefundStatus(
		tx.Model(&TopUp{}).Where(where, args...),
		refundStatus,
	)

	// Get total count within transaction
	err = query.Count(&total).Error
	if err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	// Get paginated topups within same transaction
	err = query.Order("id desc").Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).Find(&topups).Error
	if err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	if err = attachBankTransferViews(tx, topups, false); err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	// Commit transaction
	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}

	return topups, total, nil
}

// GetAllTopUps 获取全平台的充值记录（管理员使用，不限制时间窗口）
func GetAllTopUps(pageInfo *common.PageInfo) (topups []*TopUp, total int64, err error) {
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	if err = tx.Model(&TopUp{}).Count(&total).Error; err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	if err = tx.Order("id desc").Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).Find(&topups).Error; err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	if err = attachBankTransferViews(tx, topups, true); err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}

	return topups, total, nil
}

// searchTopUpCountHardLimit 搜索充值记录时 COUNT 的安全上限，
// 防止对超大表执行无界 COUNT 触发 DoS。
const searchTopUpCountHardLimit = 10000

// SearchUserTopUps 按订单号搜索某用户的充值记录
func SearchUserTopUps(userId int, keyword string, pageInfo *common.PageInfo, refundStatus ...string) (topups []*TopUp, total int64, err error) {
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	where, args := userTopUpQueryCondition(userId)
	query := filterUserTopUpsByRefundStatus(
		tx.Model(&TopUp{}).Where(where, args...),
		refundStatus,
	)
	if keyword != "" {
		pattern, perr := sanitizeLikePattern(keyword)
		if perr != nil {
			tx.Rollback()
			return nil, 0, perr
		}
		query = query.Where("trade_no LIKE ? ESCAPE '!'", pattern)
	}

	if err = query.Limit(searchTopUpCountHardLimit).Count(&total).Error; err != nil {
		tx.Rollback()
		common.SysError(common.LogText("failed to count search topups: %s", err.Error()))
		return nil, 0, common.NewMessage("Failed to search top-up records")
	}

	if err = query.Order("id desc").Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).Find(&topups).Error; err != nil {
		tx.Rollback()
		common.SysError(common.LogText("failed to search topups: %s", err.Error()))
		return nil, 0, common.NewMessage("Failed to search top-up records")
	}

	if err = attachBankTransferViews(tx, topups, false); err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}
	return topups, total, nil
}

// SearchAllTopUps 按订单号搜索全平台充值记录（管理员使用，不限制时间窗口）
func SearchAllTopUps(keyword string, pageInfo *common.PageInfo) (topups []*TopUp, total int64, err error) {
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	query := tx.Model(&TopUp{})
	if keyword != "" {
		pattern, perr := sanitizeLikePattern(keyword)
		if perr != nil {
			tx.Rollback()
			return nil, 0, perr
		}
		query = query.Where("trade_no LIKE ? ESCAPE '!'", pattern)
	}

	if err = query.Limit(searchTopUpCountHardLimit).Count(&total).Error; err != nil {
		tx.Rollback()
		common.SysError(common.LogText("failed to count search topups: %s", err.Error()))
		return nil, 0, common.NewMessage("Failed to search top-up records")
	}

	if err = query.Order("id desc").Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).Find(&topups).Error; err != nil {
		tx.Rollback()
		common.SysError(common.LogText("failed to search topups: %s", err.Error()))
		return nil, 0, common.NewMessage("Failed to search top-up records")
	}

	if err = attachBankTransferViews(tx, topups, true); err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}
	return topups, total, nil
}

// ManualCompleteTopUp 管理员手动完成订单并给用户充值。
//
// 本函数信任调用方已完成必要的支付核验：对于支付宝/微信直连的 expired 订单，
// 调用方必须先向对应渠道查单确认已支付且金额一致（当前由 controller.AdminCompleteTopUp
// 完成核验后再调用本函数）。其他入口直接调用本函数会绕过该核验，导致未付款的
// expired 直连订单也能被入账。
func ManualCompleteTopUp(tradeNo string, callerIp string) error {
	return manualCompleteTopUp(tradeNo, "", callerIp)
}

// ManualCompleteWechatTopUp 管理员补单微信订单时同时保存微信支付订单号。
func ManualCompleteWechatTopUp(tradeNo string, providerTradeNo string, callerIp string) error {
	return manualCompleteTopUp(tradeNo, strings.TrimSpace(providerTradeNo), callerIp)
}

func manualCompleteTopUp(tradeNo string, providerTradeNo string, callerIp string) error {
	if tradeNo == "" {
		return common.NewMessage("Order number not provided")
	}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	var userId int
	var quotaToAdd int
	var payMoney float64
	var paymentMethod string

	err := DB.Transaction(func(tx *gorm.DB) error {
		topUp := &TopUp{}
		// 行级锁，避免并发补单
		if err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(topUp).Error; err != nil {
			return common.NewMessage("Top-up order does not exist")
		}

		if topUp.PaymentProvider == PaymentProviderBankTransfer {
			return common.NewMessage("Bank transfer orders must be reviewed in bank transfer management")
		}

		if providerTradeNo != "" {
			if topUp.PaymentProvider != PaymentProviderWechat {
				return common.NewMessage("Order is not pending payment and cannot be completed")
			}
			if topUp.ProviderTradeNo != "" && topUp.ProviderTradeNo != providerTradeNo {
				return ErrTopUpTransactionMismatch
			}
		}

		// 幂等处理：已成功直接返回
		if topUp.Status == common.TopUpStatusSuccess {
			return nil
		}

		// 管理员补单允许 pending，以及超出迟到支付宽限期后需要人工处理的
		// 支付宝/微信 expired 订单（例如用户已付款但自动补入账被宽限期拒绝）。
		allowExpiredDirect := topUp.Status == common.TopUpStatusExpired &&
			(topUp.PaymentProvider == PaymentProviderAlipay || topUp.PaymentProvider == PaymentProviderWechat)
		if topUp.Status != common.TopUpStatusPending && !allowExpiredDirect {
			return common.NewMessage("Order is not pending payment and cannot be completed")
		}

		// 计算应充值额度：
		// - Stripe 订单：Money 代表经分组倍率换算后的美元数量，直接 * QuotaPerUnit
		// - 其他订单（如易支付）：Amount 为美元数量，* QuotaPerUnit
		var quotaErr error
		if topUp.PaymentProvider == PaymentProviderStripe {
			quotaToAdd, quotaErr = common.WalletQuotaFromDecimalStrict(
				decimal.NewFromFloat(topUp.Money).Mul(decimal.NewFromFloat(common.QuotaPerUnit)),
			)
		} else {
			quotaToAdd, quotaErr = common.WalletQuotaFromDecimalStrict(
				decimal.NewFromInt(topUp.Amount).Mul(decimal.NewFromFloat(common.QuotaPerUnit)),
			)
		}
		if quotaErr != nil || quotaToAdd <= 0 {
			return ErrInvalidTopUpQuota
		}

		if providerTradeNo != "" {
			topUp.ProviderTradeNo = providerTradeNo
		}

		// 标记完成
		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		if err := tx.Save(topUp).Error; err != nil {
			return err
		}

		// 增加用户额度（立即写库，保持一致性）
		if err := creditTopUpQuota(tx, topUp.UserId, quotaToAdd, nil); err != nil {
			return err
		}

		userId = topUp.UserId
		payMoney = topUp.Money
		paymentMethod = topUp.PaymentMethod
		return nil
	})

	if err != nil {
		return err
	}

	// 事务外记录日志，避免阻塞
	syncCreditUserQuotaCache(userId, quotaToAdd, common.LogText("manual topup"))
	RecordTopupLog(userId, common.NewMessage("Administrator completed the order, amount added: {{quota}}, payment amount: {{amount}}", map[string]any{"quota": logger.FormatQuota(quotaToAdd), "amount": fmt.Sprintf("%f", payMoney)}), callerIp, paymentMethod, "admin")
	return nil
}
func RechargeCreem(referenceId string, customerEmail string, customerName string, callerIp string) (err error) {
	if referenceId == "" {
		return errors.New("payment order number not provided")
	}

	var quota int
	topUp := &TopUp{}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	err = DB.Transaction(func(tx *gorm.DB) error {
		err := lockForUpdate(tx).Where(refCol+" = ?", referenceId).First(topUp).Error
		if err != nil {
			return errors.New("top-up order not found")
		}

		if topUp.PaymentProvider != PaymentProviderCreem {
			return ErrPaymentMethodMismatch
		}

		if topUp.Status != common.TopUpStatusPending {
			return errors.New("invalid top-up order status")
		}

		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		err = tx.Save(topUp).Error
		if err != nil {
			return err
		}

		// Creem 直接使用 Amount 作为充值额度（整数）
		quota, err = common.WalletQuotaFromDecimalStrict(decimal.NewFromInt(topUp.Amount))
		if err != nil || quota <= 0 {
			return ErrInvalidTopUpQuota
		}

		// 构建更新字段，优先使用邮箱，如果邮箱为空则使用用户名
		updateFields := map[string]any{}

		// 如果有客户邮箱，尝试更新用户邮箱（仅当用户邮箱为空时）
		if customerEmail != "" {
			// 先检查用户当前邮箱是否为空
			var user User
			err = tx.Where("id = ?", topUp.UserId).First(&user).Error
			if err != nil {
				return err
			}

			// 如果用户邮箱为空，则更新为支付时使用的邮箱
			if user.Email == "" {
				updateFields["email"] = customerEmail
			}
		}

		return creditTopUpQuota(tx, topUp.UserId, quota, updateFields)
	})

	if err != nil {
		common.SysError(common.LogText("creem topup failed: %s", err.Error()))
		return errors.New("top-up failed")
	}
	syncCreditUserQuotaCache(topUp.UserId, quota, common.LogText("creem topup"))

	RecordTopupLog(topUp.UserId, common.NewMessage("{{provider}} top-up succeeded, amount added: {{quota}}, payment amount: {{amount}}", map[string]any{"provider": "Creem", "quota": quota, "amount": fmt.Sprintf("%.2f", topUp.Money)}), callerIp, topUp.PaymentMethod, PaymentMethodCreem)

	return nil
}

func RechargeWaffo(tradeNo string, callerIp string) (err error) {
	if tradeNo == "" {
		return errors.New("payment order number not provided")
	}

	var quotaToAdd int
	topUp := &TopUp{}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	err = DB.Transaction(func(tx *gorm.DB) error {
		err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(topUp).Error
		if err != nil {
			return errors.New("top-up order not found")
		}

		if topUp.PaymentProvider != PaymentProviderWaffo {
			return ErrPaymentMethodMismatch
		}

		if topUp.Status == common.TopUpStatusSuccess {
			return nil // 幂等：已成功直接返回
		}

		if topUp.Status != common.TopUpStatusPending {
			return errors.New("invalid top-up order status")
		}

		quotaToAdd, err = common.WalletQuotaFromDecimalStrict(
			decimal.NewFromInt(topUp.Amount).Mul(decimal.NewFromFloat(common.QuotaPerUnit)),
		)
		if err != nil || quotaToAdd <= 0 {
			return ErrInvalidTopUpQuota
		}

		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		if err := tx.Save(topUp).Error; err != nil {
			return err
		}

		return creditTopUpQuota(tx, topUp.UserId, quotaToAdd, nil)
	})

	if err != nil {
		common.SysError(common.LogText("waffo topup failed: %s", err.Error()))
		return errors.New("top-up failed")
	}
	syncCreditUserQuotaCache(topUp.UserId, quotaToAdd, common.LogText("waffo topup"))

	if quotaToAdd > 0 {
		RecordTopupLog(topUp.UserId, common.NewMessage("{{provider}} top-up succeeded, amount added: {{quota}}, payment amount: {{amount}}", map[string]any{"provider": "Waffo", "quota": logger.FormatQuota(quotaToAdd), "amount": fmt.Sprintf("%.2f", topUp.Money)}), callerIp, topUp.PaymentMethod, PaymentMethodWaffo)
	}

	return nil
}

func RechargeWaffoPancake(tradeNo string) (err error) {
	if tradeNo == "" {
		return errors.New("payment order number not provided")
	}

	var quotaToAdd int
	topUp := &TopUp{}

	refCol := "`trade_no`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		refCol = `"trade_no"`
	}

	err = DB.Transaction(func(tx *gorm.DB) error {
		err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(topUp).Error
		if err != nil {
			return errors.New("top-up order not found")
		}

		if topUp.PaymentProvider != PaymentProviderWaffoPancake {
			return ErrPaymentMethodMismatch
		}

		if topUp.Status == common.TopUpStatusSuccess {
			return nil
		}

		if topUp.Status != common.TopUpStatusPending {
			return errors.New("invalid top-up order status")
		}

		quotaToAdd, err = common.WalletQuotaFromDecimalStrict(
			decimal.NewFromInt(topUp.Amount).Mul(decimal.NewFromFloat(common.QuotaPerUnit)),
		)
		if err != nil || quotaToAdd <= 0 {
			return ErrInvalidTopUpQuota
		}

		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		if err := tx.Save(topUp).Error; err != nil {
			return err
		}

		return creditTopUpQuota(tx, topUp.UserId, quotaToAdd, nil)
	})

	if err != nil {
		common.SysError(common.LogText("waffo pancake topup failed: %s", err.Error()))
		return errors.New("top-up failed")
	}
	syncCreditUserQuotaCache(topUp.UserId, quotaToAdd, common.LogText("waffo pancake topup"))

	if quotaToAdd > 0 {
		RecordLog(topUp.UserId, LogTypeTopup, common.NewMessage("{{provider}} top-up succeeded, amount added: {{quota}}, payment amount: {{amount}}", map[string]any{"provider": "Waffo Pancake", "quota": logger.FormatQuota(quotaToAdd), "amount": fmt.Sprintf("%.2f", topUp.Money)}))
	}

	return nil
}
