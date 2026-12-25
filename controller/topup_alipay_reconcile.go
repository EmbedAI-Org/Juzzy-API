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
	cutoff := time.Now().Add(-alipayReconcileMinAge).Unix()
	topUps, err := model.GetPendingAlipayTopUpsBefore(cutoff, alipayReconcileBatchSize)
	if err != nil {
		logger.LogError(ctx, common.LogText("Alipay reconciliation failed to list pending orders: %q", err.Error()))
		return
	}
	for _, topUp := range topUps {
		if topUp == nil || topUp.Status != common.TopUpStatusPending {
			continue
		}
		settleAlipayOrderByQuery(ctx, client, topUp, alipayReconcileCallerIP)
	}
}
