package service

import (
	"errors"
	"time"

	"github.com/QuantumNous/new-api/model"
)

// ---------------------------------------------------------------------------
// FundingSource — 资金来源接口（钱包）
// ---------------------------------------------------------------------------

// FundingSource 抽象了预扣费的资金来源。
type FundingSource interface {
	// Source 返回资金来源标识："wallet" 或 "subscription"
	Source() string
	// PreConsume 从该资金来源预扣 amount 额度
	PreConsume(amount int64) error
	// Settle 根据差额调整资金来源（正数补扣，负数退还）
	Settle(delta int64) error
	// Refund 退还所有预扣费
	Refund() error
}

// ---------------------------------------------------------------------------
// WalletFunding — 钱包资金来源实现
// ---------------------------------------------------------------------------

// ErrInsufficientWalletQuota 钱包原子预扣失败（余额不足），未发生任何扣减。
// BillingSession 据此映射为 ErrorCodeInsufficientUserQuota，
// 使 wallet_first 等计费偏好可以回退到订阅。
var ErrInsufficientWalletQuota = errors.New("wallet quota insufficient")

type WalletFunding struct {
	tenantId    int64
	userId      int
	operationId string
	consumed    int64                       // 实际预扣的用户额度
	allocations []model.WalletLotAllocation // 按批次记录的预扣明细，用于精确退款与结算
}

func (w *WalletFunding) Source() string { return BillingSourceWallet }

func (w *WalletFunding) usesFundingLots() bool {
	return model.DB != nil && model.DB.Migrator().HasTable(&model.WalletFundingLot{})
}

func (w *WalletFunding) PreConsume(amount int64) error {
	if amount <= 0 {
		return nil
	}
	if frozen, _, err := model.IsUserWalletFrozen(w.userId); err != nil {
		return err
	} else if frozen {
		return model.ErrWalletFrozen
	}
	if w.usesFundingLots() {
		res, err := DebitWalletLots(model.DebitWalletLotsRequest{
			TenantId:    w.tenantId,
			UserId:      w.userId,
			Amount:      amount,
			ActionType:  model.WalletActionReserve,
			OperationId: w.operationId,
		})
		if err != nil {
			if errors.Is(err, model.ErrWalletInsufficientBalance) {
				return ErrInsufficientWalletQuota
			}
			return err
		}
		w.allocations = append(w.allocations, res.Allocations...)
		w.consumed += amount
		return nil
	}
	reserved, err := model.TryReserveUserQuota(w.userId, amount)
	if err != nil {
		return err
	}
	if !reserved {
		return ErrInsufficientWalletQuota
	}
	// 发送前补扣会再次预扣，累加后退款才能退回全部预扣。
	w.consumed += amount
	return nil
}

func (w *WalletFunding) Settle(delta int64) error {
	if delta == 0 {
		return nil
	}
	if w.usesFundingLots() {
		if delta > 0 {
			res, err := DebitWalletLots(model.DebitWalletLotsRequest{
				TenantId:    w.tenantId,
				UserId:      w.userId,
				Amount:      delta,
				ActionType:  model.WalletActionSettleDebit,
				OperationId: w.operationId,
			})
			if err != nil {
				return err
			}
			w.allocations = append(w.allocations, res.Allocations...)
			w.consumed += delta
			return nil
		}
		// delta < 0: refund -delta back to original lots in reverse allocation order (paid/prepaid last-used first or matching allocations).
		refundAllocs := sliceAllocationsForRefund(w.allocations, -delta)
		if len(refundAllocs) > 0 {
			_, err := RefundWalletLots(model.RefundWalletLotsRequest{
				TenantId:    w.tenantId,
				UserId:      w.userId,
				Allocations: refundAllocs,
				RepayDebt:   true,
				ActionType:  model.WalletActionSettleRefund,
				OperationId: w.operationId,
			})
			return err
		}
	}
	if delta > 0 {
		return model.DecreaseUserQuota(w.userId, delta, false)
	}
	return model.IncreaseUserQuota(w.userId, -delta, false)
}

func (w *WalletFunding) Refund() error {
	if w.consumed <= 0 {
		return nil
	}
	if w.usesFundingLots() && len(w.allocations) > 0 {
		_, err := RefundWalletLots(model.RefundWalletLotsRequest{
			TenantId:    w.tenantId,
			UserId:      w.userId,
			Allocations: w.allocations,
			RepayDebt:   true,
			ActionType:  model.WalletActionRefund,
			OperationId: w.operationId,
		})
		return err
	}
	// IncreaseUserQuota 是 quota += N 的非幂等操作，不能重试，否则会多退额度。
	// 订阅的 RefundSubscriptionPreConsume 有 requestId 幂等保护所以可以重试。
	return model.IncreaseUserQuota(w.userId, w.consumed, false)
}

// sliceAllocationsForRefund trims a reverse slice of consumed allocations totaling refundQuota
// so that settle refunds restore paid/prepaid lots before compensation lots (LIFO of consumption).
func sliceAllocationsForRefund(allocs []model.WalletLotAllocation, refundQuota int64) []model.WalletLotAllocation {
	if refundQuota <= 0 || len(allocs) == 0 {
		return nil
	}
	rem := refundQuota
	out := make([]model.WalletLotAllocation, 0, len(allocs))
	for i := len(allocs) - 1; i >= 0 && rem > 0; i-- {
		a := allocs[i]
		if a.Quota <= 0 {
			continue
		}
		take := min(rem, a.Quota)
		commTake := min(take, a.CommissionableQuota)
		out = append(out, model.WalletLotAllocation{
			LotId:               a.LotId,
			SourceType:          a.SourceType,
			Quota:               take,
			CommissionableQuota: commTake,
		})
		rem -= take
	}
	return out
}

// ---------------------------------------------------------------------------
// SubscriptionFunding — 订阅资金来源实现
// ---------------------------------------------------------------------------

type SubscriptionFunding struct {
	requestId      string
	userId         int
	modelName      string
	amount         int64 // 预扣的订阅额度（subConsume）
	subscriptionId int
	preConsumed    int64
	settledDelta   int64
	// 以下字段在 PreConsume 成功后填充，供 RelayInfo 同步使用
	AmountTotal     int64
	AmountUsedAfter int64
	PlanId          int
	PlanTitle       string
}

func (s *SubscriptionFunding) Source() string { return BillingSourceSubscription }

func (s *SubscriptionFunding) PreConsume(_ int64) error {
	// amount 参数被忽略，使用内部 s.amount（已在构造时根据 preConsumedQuota 计算）
	res, err := model.PreConsumeUserSubscription(s.requestId, s.userId, s.modelName, 0, s.amount)
	if err != nil {
		return err
	}
	s.subscriptionId = res.UserSubscriptionId
	s.preConsumed = res.PreConsumed
	s.AmountTotal = res.AmountTotal
	s.AmountUsedAfter = res.AmountUsedAfter
	// 获取订阅计划信息
	if planInfo, err := model.GetSubscriptionPlanInfoByUserSubscriptionId(res.UserSubscriptionId); err == nil && planInfo != nil {
		s.PlanId = planInfo.PlanId
		s.PlanTitle = planInfo.PlanTitle
	}
	return nil
}

func (s *SubscriptionFunding) Settle(delta int64) error {
	if delta == 0 {
		s.settledDelta = 0
		return nil
	}
	applied, err := model.SettleUserSubscriptionDelta(s.subscriptionId, int64(delta))
	if err != nil {
		return err
	}
	s.settledDelta = applied
	return nil
}

func (s *SubscriptionFunding) Refund() error {
	if s.preConsumed <= 0 {
		return nil
	}
	return refundWithRetry(func() error {
		return model.RefundSubscriptionPreConsume(s.requestId)
	})
}

// refundWithRetry 尝试多次执行退款操作以提高成功率，只能用于基于事务的退款函数！！！！！！
// try to refund with retries, only for refund functions based on transactions!!!
func refundWithRetry(fn func() error) error {
	if fn == nil {
		return nil
	}
	const maxAttempts = 3
	var lastErr error
	for i := range maxAttempts {
		if err := fn(); err == nil {
			return nil
		} else {
			lastErr = err
		}
		if i < maxAttempts-1 {
			time.Sleep(time.Duration(200*(i+1)) * time.Millisecond)
		}
	}
	return lastErr
}
