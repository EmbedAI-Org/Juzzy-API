package controller

import (
	"context"
	"hash/fnv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"

	"github.com/bytedance/gopkg/util/gopool"
	wechatv3 "github.com/go-pay/gopay/wechat/v3"
)

const (
	wechatReconcileInterval          = 1 * time.Minute
	wechatReconcileBatchSize         = 20
	wechatReconcileExpiredBatchSize  = 10
	wechatReconcileRefundBatchSize   = 20
	wechatReconcileMinAge            = 1 * time.Minute
	wechatReconcileCallerIP          = "wechat-reconcile"
	wechatReconcileExpiredWindow     = 10 * time.Minute
	wechatRefundFastPollInterval     = 1 * time.Minute
	wechatRefundBackoffThreshold     = 5 * time.Minute
	wechatRefundSlowPollInitial      = 5 * time.Minute
	wechatRefundSlowPollMax          = 30 * time.Minute
	wechatRefundReconcileStateRetain = 24 * time.Hour
)

type wechatRefundReconcileState struct {
	firstSeen time.Time
	lastQuery time.Time
	nextQuery time.Time
}

var (
	wechatReconcileOnce    sync.Once
	wechatReconcileRunning atomic.Bool

	wechatReconcileExpiredCursor atomic.Int64
	wechatReconcilePendingCursor atomic.Int64
	wechatReconcileRefundCursor  atomic.Int64

	wechatExpiredRecheckDone        sync.Map // tradeNo -> time.Time
	wechatExpiredRecheckCleanupNano atomic.Int64

	wechatRefundReconcileMu     sync.Mutex
	wechatRefundReconcileStates = map[string]*wechatRefundReconcileState{}
)

// StartWechatOrderReconcileTask 启动仅主节点运行的微信支付对账任务：
// 查询并关闭超时待支付订单、复查宽限期内的迟到支付、主动查询处理中的退款单。
func StartWechatOrderReconcileTask() {
	wechatReconcileOnce.Do(func() {
		if !common.IsMasterNode {
			return
		}
		gopool.Go(func() {
			logger.LogInfo(context.Background(), common.LogText("WeChat pending order reconciliation task started: tick=%s", wechatReconcileInterval))
			ticker := time.NewTicker(wechatReconcileInterval)
			defer ticker.Stop()
			runWechatReconcileOnce()
			for range ticker.C {
				runWechatReconcileOnce()
			}
		})
	})
}

func wechatRefundPollInterval(age time.Duration, tradeNo string) time.Duration {
	interval := wechatRefundFastPollInterval
	if age >= wechatRefundBackoffThreshold {
		interval = wechatRefundSlowPollInitial
		extraSteps := int((age - wechatRefundBackoffThreshold) / wechatRefundBackoffThreshold)
		for range min(extraSteps, 3) {
			interval *= 2
		}
		if interval > wechatRefundSlowPollMax {
			interval = wechatRefundSlowPollMax
		}
	}
	// 按订单号生成稳定的 ±10% 抖动，避免大量退款单在同一时刻集中查询。
	h := fnv.New32a()
	_, _ = h.Write([]byte(tradeNo))
	jitterRange := int64(interval / 10)
	if jitterRange <= 0 {
		return interval
	}
	offset := int64(h.Sum32()%uint32(jitterRange*2+1)) - jitterRange
	return interval + time.Duration(offset)
}

func wechatRefundReconcileDue(tradeNo string, now time.Time) bool {
	wechatRefundReconcileMu.Lock()
	defer wechatRefundReconcileMu.Unlock()
	state, ok := wechatRefundReconcileStates[tradeNo]
	if !ok {
		wechatRefundReconcileStates[tradeNo] = &wechatRefundReconcileState{
			firstSeen: now,
			nextQuery: now.Add(wechatRefundPollInterval(0, tradeNo)),
		}
		// 首次发现退款中订单立即查询一次，后续按 1 分钟节流。
		state = wechatRefundReconcileStates[tradeNo]
		state.nextQuery = now
		return true
	}
	if now.Before(state.nextQuery) {
		return false
	}
	age := now.Sub(state.firstSeen)
	state.lastQuery = now
	state.nextQuery = now.Add(wechatRefundPollInterval(age, tradeNo))
	return true
}

func wechatRefundReconcileMarkQueried(tradeNo string, now time.Time) {
	wechatRefundReconcileMu.Lock()
	defer wechatRefundReconcileMu.Unlock()
	state, ok := wechatRefundReconcileStates[tradeNo]
	if !ok {
		state = &wechatRefundReconcileState{firstSeen: now}
		wechatRefundReconcileStates[tradeNo] = state
	}
	age := now.Sub(state.firstSeen)
	state.lastQuery = now
	state.nextQuery = now.Add(wechatRefundPollInterval(age, tradeNo))
}

func cleanupWechatRefundReconcileStates(now time.Time) {
	wechatRefundReconcileMu.Lock()
	defer wechatRefundReconcileMu.Unlock()
	for tradeNo, state := range wechatRefundReconcileStates {
		if state == nil || now.Sub(state.lastQuery) > wechatRefundReconcileStateRetain ||
			(state.lastQuery.IsZero() && now.Sub(state.firstSeen) > wechatRefundReconcileStateRetain) {
			delete(wechatRefundReconcileStates, tradeNo)
		}
	}
}

func runWechatReconcileOnce() {
	if !wechatReconcileRunning.CompareAndSwap(false, true) {
		return
	}
	defer wechatReconcileRunning.Store(false)

	if !isPaymentComplianceConfirmed() || !isWechatWebhookConfigured() {
		return
	}
	client := wechatClientProvider()
	if client == nil {
		return
	}

	ctx := context.Background()
	now := time.Now()
	cutoff := now.Add(-wechatReconcileMinAge).Unix()
	expiredCreatedAfter := now.Add(-(wechatPayValidDuration + wechatReconcileExpiredWindow)).Unix()
	expiredCreatedBefore := now.Add(-wechatPayValidDuration).Unix()

	lastCleanup := wechatExpiredRecheckCleanupNano.Load()
	if now.UnixNano()-lastCleanup > int64(wechatQueryTimeRetention) &&
		wechatExpiredRecheckCleanupNano.CompareAndSwap(lastCleanup, now.UnixNano()) {
		cleanupCutoff := now.Add(-wechatQueryTimeRetention)
		wechatExpiredRecheckDone.Range(func(key, value any) bool {
			if checkedAt, ok := value.(time.Time); ok && checkedAt.Before(cleanupCutoff) {
				wechatExpiredRecheckDone.Delete(key)
			}
			return true
		})
		cleanupWechatRefundReconcileStates(now)
	}

	processed := 0
	expiredAfterID := int(wechatReconcileExpiredCursor.Load())
	expiredTopUps, err := model.GetExpiredWechatTopUpsForLateCheck(
		expiredCreatedAfter, expiredCreatedBefore, expiredAfterID, wechatReconcileExpiredBatchSize,
	)
	if err != nil {
		logger.LogError(ctx, common.LogText("WeChat reconciliation failed to list recently expired orders: %q", sanitizeWechatLogValue(err.Error())))
	} else {
		if len(expiredTopUps) < wechatReconcileExpiredBatchSize {
			wechatReconcileExpiredCursor.Store(0)
		} else if len(expiredTopUps) > 0 {
			wechatReconcileExpiredCursor.Store(int64(expiredTopUps[len(expiredTopUps)-1].Id))
		}
		for _, topUp := range expiredTopUps {
			if topUp == nil || topUp.Status != common.TopUpStatusExpired {
				continue
			}
			if !model.IsWechatLateSettlementAllowed(topUp) {
				continue
			}
			if _, done := wechatExpiredRecheckDone.Load(topUp.TradeNo); done {
				continue
			}
			status, stopRecheck := settleWechatOrderByQuery(ctx, client, topUp, wechatReconcileCallerIP)
			processed++
			if stopRecheck && status != common.TopUpStatusSuccess {
				wechatExpiredRecheckDone.Store(topUp.TradeNo, now)
			}
		}
	}

	remaining := wechatReconcileBatchSize - processed
	if remaining > 0 {
		pendingAfterID := int(wechatReconcilePendingCursor.Load())
		pendingTopUps, err := model.GetPendingWechatTopUpsBefore(cutoff, pendingAfterID, remaining)
		if err != nil {
			logger.LogError(ctx, common.LogText("WeChat reconciliation failed to list pending orders: %q", sanitizeWechatLogValue(err.Error())))
		} else {
			if len(pendingTopUps) < remaining {
				wechatReconcilePendingCursor.Store(0)
			} else if len(pendingTopUps) > 0 {
				wechatReconcilePendingCursor.Store(int64(pendingTopUps[len(pendingTopUps)-1].Id))
			}
			for _, topUp := range pendingTopUps {
				if topUp == nil || topUp.Status != common.TopUpStatusPending {
					continue
				}
				settleWechatOrderByQuery(ctx, client, topUp, wechatReconcileCallerIP)
			}
		}
	}

	refundAfterID := int(wechatReconcileRefundCursor.Load())
	refundingTopUps, err := model.GetRefundingWechatTopUps(refundAfterID, wechatReconcileRefundBatchSize)
	if err != nil {
		logger.LogError(ctx, common.LogText("WeChat reconciliation failed to list refunding orders: %q", sanitizeWechatLogValue(err.Error())))
		return
	}
	if len(refundingTopUps) < wechatReconcileRefundBatchSize {
		wechatReconcileRefundCursor.Store(0)
	} else if len(refundingTopUps) > 0 {
		wechatReconcileRefundCursor.Store(int64(refundingTopUps[len(refundingTopUps)-1].Id))
	}
	for _, topUp := range refundingTopUps {
		if topUp == nil || topUp.Status != common.TopUpStatusSuccess ||
			topUp.RefundStatus != model.RefundStatusRefunding || topUp.RefundNo == "" {
			continue
		}
		if !wechatRefundReconcileDue(topUp.TradeNo, now) {
			continue
		}
		queryWechatRefundAndApply(ctx, client, topUp)
		wechatRefundReconcileMarkQueried(topUp.TradeNo, now)
	}
}

// queryWechatRefundAndApply 主动查询处理中的微信退款单并按结果更新本地状态。
func queryWechatRefundAndApply(ctx context.Context, client *wechatv3.ClientV3, topUp *model.TopUp) {
	decision := queryWechatRefund(ctx, client, topUp)
	switch decision.result {
	case wechatRefundDecisionSuccess:
		if _, err := confirmWechatRefundSuccess(ctx, topUp, wechatReconcileCallerIP); err != nil {
			logger.LogError(ctx, common.LogText("WeChat reconciliation refund success update failed trade_no=%s refund_no=%s error=%q", topUp.TradeNo, topUp.RefundNo, sanitizeWechatLogValue(err.Error())))
		}
	case wechatRefundDecisionFailed:
		if _, err := finishWechatRefundFailure(ctx, topUp, decision.reason, wechatReconcileCallerIP); err != nil {
			logger.LogError(ctx, common.LogText("WeChat reconciliation refund failure update failed trade_no=%s refund_no=%s error=%q", topUp.TradeNo, topUp.RefundNo, sanitizeWechatLogValue(err.Error())))
		}
	case wechatRefundDecisionAbnormal:
		if err := markWechatRefundAbnormalAndNotify(ctx, topUp, decision.reason); err != nil {
			logger.LogError(ctx, common.LogText("WeChat reconciliation refund abnormal update failed trade_no=%s refund_no=%s error=%q", topUp.TradeNo, topUp.RefundNo, sanitizeWechatLogValue(err.Error())))
		}
	}
}
