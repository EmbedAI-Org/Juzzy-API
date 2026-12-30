package service

import (
	"errors"

	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
)

// ---------------------------------------------------------------------------
// FundingSource — 资金来源接口（钱包）
// ---------------------------------------------------------------------------

// FundingSource 抽象了预扣费的资金来源。
type FundingSource interface {
	// Source 返回资金来源标识："wallet"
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
// BillingSession 据此映射为 ErrorCodeInsufficientUserQuota。
var ErrInsufficientWalletQuota = errors.New("wallet quota insufficient")

type WalletFunding struct {
	tenantId         int64
	userId           int
	operationId      string
	consumed         int64                       // 实际预扣的用户额度
	debtQuota        int64                       // 本次会话允许欠费时记下的未偿部分
	allocations      []model.WalletLotAllocation // 按批次记录的预扣明细，用于精确退款与结算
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

// ReserveAllowDebt 预扣额度，余额不足的部分记为未偿欠款（不中断请求）。
func (w *WalletFunding) ReserveAllowDebt(amount int64) error {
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
			AllowDebt:   true,
		})
		if err != nil {
			return err
		}
		w.allocations = append(w.allocations, res.Allocations...)
		w.debtQuota += res.DebtQuota
		w.consumed += amount
		return nil
	}
	if err := model.DecreaseUserQuota(w.userId, amount, false); err != nil {
		return err
	}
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
				AllowDebt:   true,
			})
			if err != nil {
				return err
			}
			w.allocations = append(w.allocations, res.Allocations...)
			w.debtQuota += res.DebtQuota
			w.consumed += delta
			return nil
		}
		// delta < 0: refund -delta back to original lots in reverse allocation order (paid/prepaid last-used first or matching allocations).
		refund := -delta
		allocTotal := allocationsTotal(w.allocations)
		if refund > allocTotal && w.debtQuota > 0 {
			debtPart := min(refund-allocTotal, w.debtQuota)
			if err := model.DB.Transaction(func(tx *gorm.DB) error {
				cleared, err := model.ReverseOpenWalletDebt(tx, w.tenantId, w.userId, debtPart, w.operationId)
				if err != nil {
					return err
				}
				w.debtQuota -= cleared
				return nil
			}); err != nil {
				return err
			}
			refund = allocTotal
		}
		refundAllocs := sliceAllocationsForRefund(w.allocations, refund)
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
		if refund > 0 {
			return nil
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
	if w.usesFundingLots() && (len(w.allocations) > 0 || w.debtQuota > 0) {
		if w.debtQuota > 0 {
			excess := w.consumed - allocationsTotal(w.allocations)
			debtPart := min(excess, w.debtQuota)
			if debtPart > 0 {
				if err := model.DB.Transaction(func(tx *gorm.DB) error {
					cleared, err := model.ReverseOpenWalletDebt(tx, w.tenantId, w.userId, debtPart, w.operationId)
					if err != nil {
						return err
					}
					w.debtQuota -= cleared
					return nil
				}); err != nil {
					return err
				}
			}
		}
		if len(w.allocations) > 0 {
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
		return nil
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

func allocationsTotal(allocs []model.WalletLotAllocation) int64 {
	var total int64
	for _, a := range allocs {
		total += a.Quota
	}
	return total
}
