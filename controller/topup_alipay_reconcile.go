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
	alipayReconcileMinAge    = 1 * time.Minute
	alipayReconcileCallerIP  = "alipay-reconcile"
	// Recently expired orders are re-queried for this window after expiry so a
	// late payment around the expiry moment can still be picked up even if the
	// async notification is delayed or lost.
	alipayReconcileExpiredWindow = 10 * time.Minute
)

var (
	alipayReconcileOnce    sync.Once
	alipayReconcileRunning atomic.Bool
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

	processed := 0
	expiredTopUps, err := model.GetExpiredAlipayTopUpsForLateCheck(expiredCreatedAfter, expiredCreatedBefore, alipayReconcileBatchSize)
	if err != nil {
		logger.LogError(ctx, common.LogText("Alipay reconciliation failed to list recently expired orders: %q", err.Error()))
	} else {
		for _, topUp := range expiredTopUps {
			if topUp == nil || topUp.Status != common.TopUpStatusExpired {
				continue
			}
			if !model.IsAlipayLateSettlementAllowed(topUp) {
				continue
			}
			settleAlipayOrderByQuery(ctx, client, topUp, alipayReconcileCallerIP)
			processed++
		}
	}

	remaining := alipayReconcileBatchSize - processed
	if remaining <= 0 {
		return
	}
	pendingTopUps, err := model.GetPendingAlipayTopUpsBefore(cutoff, remaining)
	if err != nil {
		logger.LogError(ctx, common.LogText("Alipay reconciliation failed to list pending orders: %q", err.Error()))
		return
	}
	for _, topUp := range pendingTopUps {
		if topUp == nil || topUp.Status != common.TopUpStatusPending {
			continue
		}
		settleAlipayOrderByQuery(ctx, client, topUp, alipayReconcileCallerIP)
	}
}
