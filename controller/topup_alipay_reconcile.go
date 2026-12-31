package controller

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"

	"github.com/bytedance/gopkg/util/gopool"
)

const (
	alipayReconcileInterval  = 1 * time.Minute
	alipayReconcileBatchSize = 20
	// Leave at least half of each tick's budget for pending orders even when
	// recently expired orders are numerous.
	alipayReconcileExpiredBatchSize = 10
	alipayReconcileMinAge           = 1 * time.Minute
	alipayReconcileCallerIP         = "alipay-reconcile"
	// Recently expired orders are re-queried for this window after expiry so a
	// late payment around the expiry moment can still be picked up even if the
	// async notification is delayed or lost.
	alipayReconcileExpiredWindow = 10 * time.Minute
)

var (
	alipayReconcileOnce    sync.Once
	alipayReconcileRunning atomic.Bool

	// Cursors rotate through each query so a full batch of old unchanged rows
	// cannot starve newer orders.
	alipayReconcileExpiredCursor atomic.Int64
	alipayReconcilePendingCursor atomic.Int64
	// Orders whose late-payment re-check reached a final outcome (closed or not
	// found) are not queried again during the same expired window.
	alipayExpiredRecheckDone        sync.Map // tradeNo -> time.Time
	alipayExpiredRecheckCleanupNano atomic.Int64
)

// StartAlipayOrderReconcileTask starts the master-only background task that
// queries pending Alipay direct orders and settles or expires them.
func StartAlipayOrderReconcileTask() {
	alipayReconcileOnce.Do(func() {
		if !common.IsMasterNode {
			return
		}
		gopool.Go(func() {
			logger.LogInfo(context.Background(), common.LogText("Alipay pending order reconciliation task started: tick=%s", alipayReconcileInterval))
			ticker := time.NewTicker(alipayReconcileInterval)
			defer ticker.Stop()
			runAlipayReconcileOnce()
			for range ticker.C {
				runAlipayReconcileOnce()
			}
		})
	})
}

func runAlipayReconcileOnce() {
	if !alipayReconcileRunning.CompareAndSwap(false, true) {
		return
	}
	defer alipayReconcileRunning.Store(false)

	if !isAlipayTopUpEnabled() {
		return
	}
	client := alipayClientProvider()
	if client == nil {
		return
	}

	ctx := context.Background()
	now := time.Now()
	cutoff := now.Add(-alipayReconcileMinAge).Unix()
	// Re-check expired orders only during a short window after expiry
	// (alipayPayValidDuration .. +alipayReconcileExpiredWindow) to catch a late
	// payment around the expiry boundary without querying every abandoned order
	// for the whole grace period. Later late payments rely on async notify.
	expiredCreatedAfter := now.Add(-(alipayPayValidDuration + alipayReconcileExpiredWindow)).Unix()
	expiredCreatedBefore := now.Add(-alipayPayValidDuration).Unix()

	lastCleanup := alipayExpiredRecheckCleanupNano.Load()
	if now.UnixNano()-lastCleanup > int64(alipayQueryTimeRetention) &&
		alipayExpiredRecheckCleanupNano.CompareAndSwap(lastCleanup, now.UnixNano()) {
		cleanupCutoff := now.Add(-alipayQueryTimeRetention)
		alipayExpiredRecheckDone.Range(func(key, value any) bool {
			if checkedAt, ok := value.(time.Time); ok && checkedAt.Before(cleanupCutoff) {
				alipayExpiredRecheckDone.Delete(key)
			}
			return true
		})
	}

	processed := 0
	expiredAfterID := int(alipayReconcileExpiredCursor.Load())
	expiredTopUps, err := model.GetExpiredAlipayTopUpsForLateCheck(
		expiredCreatedAfter, expiredCreatedBefore, expiredAfterID, alipayReconcileExpiredBatchSize,
	)
	if err != nil {
		logger.LogError(ctx, common.LogText("Alipay reconciliation failed to list recently expired orders: %q", err.Error()))
	} else {
		if len(expiredTopUps) < alipayReconcileExpiredBatchSize {
			alipayReconcileExpiredCursor.Store(0)
		} else {
			alipayReconcileExpiredCursor.Store(int64(expiredTopUps[len(expiredTopUps)-1].Id))
		}
		for _, topUp := range expiredTopUps {
			if topUp == nil || topUp.Status != common.TopUpStatusExpired {
				continue
			}
			if !model.IsAlipayLateSettlementAllowed(topUp) {
				continue
			}
			if _, done := alipayExpiredRecheckDone.Load(topUp.TradeNo); done {
				continue
			}
			status, stopRecheck := settleAlipayOrderByQuery(ctx, client, topUp, alipayReconcileCallerIP)
			processed++
			if stopRecheck && status != common.TopUpStatusSuccess {
				alipayExpiredRecheckDone.Store(topUp.TradeNo, now)
			}
		}
	}

	remaining := alipayReconcileBatchSize - processed
	if remaining <= 0 {
		return
	}
	pendingAfterID := int(alipayReconcilePendingCursor.Load())
	pendingTopUps, err := model.GetPendingAlipayTopUpsBefore(cutoff, pendingAfterID, remaining)
	if err != nil {
		logger.LogError(ctx, common.LogText("Alipay reconciliation failed to list pending orders: %q", err.Error()))
		return
	}
	if len(pendingTopUps) < remaining {
		alipayReconcilePendingCursor.Store(0)
	} else {
		alipayReconcilePendingCursor.Store(int64(pendingTopUps[len(pendingTopUps)-1].Id))
	}
	for _, topUp := range pendingTopUps {
		if topUp == nil || topUp.Status != common.TopUpStatusPending {
			continue
		}
		settleAlipayOrderByQuery(ctx, client, topUp, alipayReconcileCallerIP)
	}
}
