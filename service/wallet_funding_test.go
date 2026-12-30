package service

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestManualCompensationDualLimitsAndIdempotency(t *testing.T) {
	db, tenantA, userA := setupWalletFundingTestDB(t)

	tenantB := &model.Tenant{
		Code:   "dist-b",
		Type:   model.TenantTypeDistributor,
		Name:   "Dist B",
		Status: model.TenantStatusEnabled,
	}
	require.NoError(t, db.Create(tenantB).Error)
	userB := &model.User{
		TenantId:    tenantB.Id,
		Username:    "wallet_u2",
		Password:    "hashed-password-1234",
		DisplayName: "Wallet U2",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Quota:       0,
		AffCode:     "aff_u2",
	}
	require.NoError(t, db.Create(userB).Error)

	// 1. Disabled by default (unconfigured / zero limits).
	_, _, _, err := IssueManualCompensation(model.ManualCompensationRequest{
		TenantId:       tenantA.Id,
		UserId:         userA.Id,
		Quota:          500_000,
		Reason:         "test",
		IdempotencyKey: "k-disabled",
		OperatorUserId: 1,
	})
	require.ErrorIs(t, err, model.ErrCompensationDisabled)

	// 2. Single limit cannot exceed monthly limit.
	_, err = model.UpdateCompensationLimitConfig(2000, 1000, 1)
	require.ErrorIs(t, err, model.ErrCompensationLimitInvalid)

	// Configure 10 CNY single (1000 fen = 5,000,000 quota), 15 CNY monthly (1500 fen = 7,500,000 quota).
	_, err = model.UpdateCompensationLimitConfig(1000, 1500, 1)
	require.NoError(t, err)

	// 3. Blank reason, cross-tenant mismatch, exceeding single limit all rejected.
	_, _, _, err = IssueManualCompensation(model.ManualCompensationRequest{
		TenantId:       tenantA.Id,
		UserId:         userA.Id,
		Quota:          500_000,
		Reason:         "   ",
		IdempotencyKey: "k-blank-reason",
		OperatorUserId: 1,
	})
	require.ErrorIs(t, err, model.ErrCompensationReasonRequired)

	_, _, _, err = IssueManualCompensation(model.ManualCompensationRequest{
		TenantId:       tenantB.Id,
		UserId:         userA.Id, // belongs to tenantA!
		Quota:          500_000,
		Reason:         "cross tenant",
		IdempotencyKey: "k-cross-tenant",
		OperatorUserId: 1,
	})
	require.ErrorIs(t, err, model.ErrCompensationTenantMismatch)

	_, _, _, err = IssueManualCompensation(model.ManualCompensationRequest{
		TenantId:       tenantA.Id,
		UserId:         userA.Id,
		Quota:          5_000_001, // > 10 CNY
		Reason:         "over single",
		IdempotencyKey: "k-over-single",
		OperatorUserId: 1,
	})
	require.ErrorIs(t, err, model.ErrCompensationSingleLimitExceeded)

	// 4. Fix clock to 2026-12-31 23:59:50 Asia/Shanghai (month 2026-12).
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	require.NoError(t, err)
	model.CompensationNowFunc = func() time.Time {
		return time.Date(2026, 12, 31, 23, 59, 50, 0, shanghai)
	}

	// Issue 5 CNY (2,500,000) to tenantA -> remaining monthly budget is 10 CNY (5,000,000), enough for ONE 5M issuance.
	comp1, lot1, replay1, err := IssueManualCompensation(model.ManualCompensationRequest{
		TenantId:       tenantA.Id,
		UserId:         userA.Id,
		Quota:          2_500_000,
		Reason:         "credit A",
		IdempotencyKey: "k-dec-1",
		OperatorUserId: 1,
	})
	require.NoError(t, err)
	assert.False(t, replay1)
	assert.Equal(t, "2026-12", comp1.UsageMonth)
	assert.EqualValues(t, 2_500_000, lot1.RemainingQuota)

	// 5. Concurrent two 5,000,000 issuances across two tenants sharing ONE platform monthly pool:
	// only ONE may succeed!
	var wg sync.WaitGroup
	var succeeded atomic.Int32
	var monthlyFailed atomic.Int32
	reqs := []model.ManualCompensationRequest{
		{TenantId: tenantA.Id, UserId: userA.Id, Quota: 5_000_000, Reason: "race A", IdempotencyKey: "k-race-A", OperatorUserId: 1},
		{TenantId: tenantB.Id, UserId: userB.Id, Quota: 5_000_000, Reason: "race B", IdempotencyKey: "k-race-B", OperatorUserId: 1},
	}
	for _, r := range reqs {
		wg.Add(1)
		go func(req model.ManualCompensationRequest) {
			defer wg.Done()
			_, _, _, e := IssueManualCompensation(req)
			if e == nil {
				succeeded.Add(1)
			} else if assert.ErrorIs(t, e, model.ErrCompensationMonthlyLimitExceeded) {
				monthlyFailed.Add(1)
			}
		}(r)
	}
	wg.Wait()
	assert.EqualValues(t, 1, succeeded.Load())
	assert.EqualValues(t, 1, monthlyFailed.Load())

	// 6. Advance clock across Asia/Shanghai midnight to 2027-01-01 00:00:05 (+08:00).
	model.CompensationNowFunc = func() time.Time {
		return time.Date(2027, 1, 1, 0, 0, 5, 0, shanghai)
	}

	// Cross-month idempotent retry of k-dec-1 returns original 2026-12 record and does NOT charge 2027-01!
	compRetry, _, isReplay, err := IssueManualCompensation(model.ManualCompensationRequest{
		TenantId:       tenantA.Id,
		UserId:         userA.Id,
		Quota:          2_500_000,
		Reason:         "credit A",
		IdempotencyKey: "k-dec-1",
		OperatorUserId: 1,
	})
	require.NoError(t, err)
	assert.True(t, isReplay)
	assert.Equal(t, comp1.Id, compRetry.Id)
	assert.Equal(t, "2026-12", compRetry.UsageMonth)

	// Same idempotency key with different parameters must be rejected.
	_, _, _, err = IssueManualCompensation(model.ManualCompensationRequest{
		TenantId:       tenantA.Id,
		UserId:         userA.Id,
		Quota:          1_000_000,
		Reason:         "credit A",
		IdempotencyKey: "k-dec-1",
		OperatorUserId: 1,
	})
	require.ErrorIs(t, err, model.ErrCompensationIdempotencyConflict)

	// Verify 2027-01 has 0 used quota so far.
	statusJan, err := model.GetCompensationLimitsStatus()
	require.NoError(t, err)
	assert.Equal(t, "2027-01", statusJan.Month)
	assert.EqualValues(t, 0, statusJan.UsedQuota)

	// 7. Issue in 2027-01, then lower monthly limit below already-used -> no retroactive clawback, but blocks new issuances.
	_, _, _, err = IssueManualCompensation(model.ManualCompensationRequest{
		TenantId:       tenantB.Id,
		UserId:         userB.Id,
		Quota:          3_000_000, // 6 CNY
		Reason:         "jan comp",
		IdempotencyKey: "k-jan-1",
		OperatorUserId: 1,
	})
	require.NoError(t, err)

	_, err = model.UpdateCompensationLimitConfig(500, 500, 1) // lower monthly to 5 CNY (2.5M < 3M already used)
	require.NoError(t, err)

	_, _, _, err = IssueManualCompensation(model.ManualCompensationRequest{
		TenantId:       tenantB.Id,
		UserId:         userB.Id,
		Quota:          500_000,
		Reason:         "should be blocked after limit lowered",
		IdempotencyKey: "k-jan-2",
		OperatorUserId: 1,
	})
	require.ErrorIs(t, err, model.ErrCompensationMonthlyLimitExceeded)
}

func TestWalletHoldPendingEventsReplayAndCrashRecovery(t *testing.T) {
	db, tenant, user := setupWalletFundingTestDB(t)

	// Seed 1,000,000 paid quota and consume 400,000 (to have an allocation we can refund while frozen).
	_, err := CreditWalletWithLot(model.CreditWalletLotRequest{
		TenantId:          tenant.Id,
		UserId:            user.Id,
		SourceType:        model.WalletLotSourceCustomerPaid,
		SourceKey:         "topup:hold-seed",
		RefType:           "topup",
		RefId:             500,
		NetCollectedMinor: 200,
		IssuedQuota:       1_000_000,
	})
	require.NoError(t, err)

	debitRes, err := DebitWalletLots(model.DebitWalletLotsRequest{
		TenantId:    tenant.Id,
		UserId:      user.Id,
		Amount:      400_000,
		OperationId: "op-in-flight-1",
	})
	require.NoError(t, err)
	require.Len(t, debitRes.Allocations, 1)

	// Corrupt users.quota to trigger freeze via reconciliation.
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", user.Id).Update("quota", 600_000+999).Error)
	findings, err := ReconcileWalletProjection(tenant.Id, user.Id)
	require.NoError(t, err)
	require.Len(t, findings, 1)
	holdID := findings[0].HoldId

	// 1. New pre-consume must be rejected.
	_, err = DebitWalletLots(model.DebitWalletLotsRequest{
		TenantId: tenant.Id,
		UserId:   user.Id,
		Amount:   100_000,
	})
	require.ErrorIs(t, err, model.ErrWalletFrozen)

	// 2. While frozen: receive duplicate payment webhook + refund of in-flight op.
	payReq := model.CreditWalletLotRequest{
		TenantId:          tenant.Id,
		UserId:            user.Id,
		SourceType:        model.WalletLotSourceCustomerPaid,
		SourceKey:         "topup:501:customer_paid",
		RefType:           "topup",
		RefId:             501,
		NetCollectedMinor: 100, // 500,000 quota
		IssuedQuota:       500_000,
		RepayDebt:         true,
	}
	creditRes, pending1, err := ReceivePaymentCreditWithHoldGuard(payReq, model.WalletPendingEventPaymentCredit, "webhook:topup:501:seq1", 1)
	require.NoError(t, err)
	assert.Nil(t, creditRes)
	require.NotNil(t, pending1)

	// Duplicate webhook delivery must be idempotent (returns same pending record).
	_, pendingDup, err := ReceivePaymentCreditWithHoldGuard(payReq, model.WalletPendingEventPaymentCredit, "webhook:topup:501:seq1", 1)
	require.NoError(t, err)
	require.NotNil(t, pendingDup)
	assert.Equal(t, pending1.Id, pendingDup.Id)

	// Refund while frozen is also durably persisted.
	_, pendingRefund, err := ReceiveRefundWithHoldGuard(model.RefundWalletLotsRequest{
		TenantId:    tenant.Id,
		UserId:      user.Id,
		Allocations: debitRes.Allocations,
		RepayDebt:   true,
		ActionKey:   "refund:op-in-flight-1:seq1",
		RefType:     "operation",
		RefId:       1,
		OperationId: "op-in-flight-1",
	}, "refund:op-in-flight-1:seq1", 1)
	require.NoError(t, err)
	require.NotNil(t, pendingRefund)

	// Root fixes the phantom +999 discrepancy back to 600,000, then unfreezes.
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", user.Id).Update("quota", 600_000).Error)
	resolvedHold, replayed, err := ResolveWalletFundingHold(holdID, 1, "fixed discrepancy", "")
	require.NoError(t, err)
	assert.Equal(t, model.WalletHoldStatusResolved, resolvedHold.Status)
	assert.Equal(t, 2, replayed)

	// Calling ReplayPendingWalletEvents again must replay 0 events (idempotent!).
	replayedAgain, err := model.ReplayPendingWalletEvents(tenant.Id, user.Id)
	require.NoError(t, err)
	assert.Equal(t, 0, replayedAgain)

	// Final balance = 600,000 + 500,000 (payment) + 400,000 (refund) = 1,500,000.
	var finalUser model.User
	require.NoError(t, db.First(&finalUser, user.Id).Error)
	assert.EqualValues(t, 1_500_000, finalUser.Quota)

	postFindings, err := ReconcileWalletProjection(tenant.Id, user.Id)
	require.NoError(t, err)
	assert.Empty(t, postFindings)
}

func TestConcurrentCreditDebitReconcileNoFalseFreeze(t *testing.T) {
	db, tenant, user := setupWalletFundingTestDB(t)

	// Seed initial balance 10,000,000.
	_, err := CreditWalletWithLot(model.CreditWalletLotRequest{
		TenantId:          tenant.Id,
		UserId:            user.Id,
		SourceType:        model.WalletLotSourceCustomerPaid,
		SourceKey:         "topup:conc-seed",
		NetCollectedMinor: 2000,
		IssuedQuota:       10_000_000,
	})
	require.NoError(t, err)

	var wg sync.WaitGroup
	var totalCredited atomic.Int64
	var totalDebited atomic.Int64

	// Concurrent credits
	for i := range 10 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			res, e := CreditWalletWithLot(model.CreditWalletLotRequest{
				TenantId:          tenant.Id,
				UserId:            user.Id,
				SourceType:        model.WalletLotSourceCustomerPaid,
				SourceKey:         fmt.Sprintf("topup:conc-%d", idx),
				NetCollectedMinor: 100,
				IssuedQuota:       500_000,
			})
			if e == nil && res != nil && !res.IdempotentReplay {
				totalCredited.Add(res.WalletQuotaAdded)
			}
		}(i)
	}

	// Concurrent debits
	for i := range 10 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, e := DebitWalletLots(model.DebitWalletLotsRequest{
				TenantId:    tenant.Id,
				UserId:      user.Id,
				Amount:      200_000,
				OperationId: fmt.Sprintf("op-conc-%d", idx),
			})
			if e == nil {
				totalDebited.Add(200_000)
			}
		}(i)
	}

	// Concurrent reconciliations
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			findings, e := ReconcileWalletProjection(tenant.Id, user.Id)
			assert.NoError(t, e)
			assert.Empty(t, findings)
		}()
	}

	wg.Wait()

	var finalUser model.User
	require.NoError(t, db.First(&finalUser, user.Id).Error)
	expected := 10_000_000 + totalCredited.Load() - totalDebited.Load()
	assert.EqualValues(t, expected, finalUser.Quota)

	frozen, _, err := model.IsUserWalletFrozen(user.Id)
	require.NoError(t, err)
	assert.False(t, frozen)
}

func TestListManualCompensationsEnrichesTenantAndUsernames(t *testing.T) {
	db, tenant, user := setupWalletFundingTestDB(t)

	rootOp := &model.User{
		TenantId:    tenant.Id,
		Username:    "root_operator",
		Password:    "hashed-password-1234",
		DisplayName: "Root Operator",
		Role:        common.RoleRootUser,
		Status:      common.UserStatusEnabled,
		Quota:       0,
		AffCode:     "aff_root_op",
	}
	require.NoError(t, db.Create(rootOp).Error)

	_, err := model.UpdateCompensationLimitConfig(10_000, 100_000, rootOp.Id)
	require.NoError(t, err)

	for i := range 3 {
		_, _, _, err := IssueManualCompensation(model.ManualCompensationRequest{
			TenantId:       tenant.Id,
			UserId:         user.Id,
			Quota:          500_000,
			Reason:         fmt.Sprintf("comp #%d", i+1),
			IdempotencyKey: fmt.Sprintf("enrich-key-%d", i+1),
			OperatorUserId: rootOp.Id,
		})
		require.NoError(t, err)
	}

	items, total, err := model.ListManualCompensations(0, 0, "", 1, 2)
	require.NoError(t, err)
	assert.EqualValues(t, 3, total)
	require.Len(t, items, 2)
	for _, item := range items {
		assert.Equal(t, tenant.Name, item.TenantName)
		assert.Equal(t, tenant.Code, item.TenantCode)
		assert.Equal(t, user.Username, item.Username)
		assert.Equal(t, rootOp.Username, item.OperatorUsername)
	}

	page2, total2, err := model.ListManualCompensations(0, 0, "", 2, 2)
	require.NoError(t, err)
	assert.EqualValues(t, 3, total2)
	require.Len(t, page2, 1)
	assert.Equal(t, "comp #1", page2[0].Reason)
	assert.Equal(t, rootOp.Username, page2[0].OperatorUsername)
}

func TestDebitAllowDebtSyncsQuotaCacheWithActualWalletDeduction(t *testing.T) {
	_, tenant, user := setupWalletFundingTestDB(t)
	_, err := CreditWalletWithLot(model.CreditWalletLotRequest{
		TenantId: tenant.Id, UserId: user.Id, SourceType: model.WalletLotSourceCustomerPaid,
		SourceKey: "paid:cache-debt", RefType: "topup", RefId: 21, NetCollectedMinor: 100, IssuedQuota: 500000,
	})
	require.NoError(t, err)
	useIndependentAuthSessionRedis(t)

	// Hydrate the cache with the starting balance.
	startCache, err := model.GetUserQuota(user.Id, false)
	require.NoError(t, err)
	require.EqualValues(t, 500000, startCache)

	wallet := &WalletFunding{tenantId: tenant.Id, userId: user.Id, operationId: "cache-debt-op"}
	require.NoError(t, wallet.ReserveAllowDebt(750000))

	dbQuota, err := model.GetUserQuota(user.Id, true)
	require.NoError(t, err)
	cacheQuota, err := model.GetUserQuota(user.Id, false)
	require.NoError(t, err)
	require.EqualValues(t, 0, dbQuota)
	require.Equal(t, dbQuota, cacheQuota, "cache must only deduct the covered part, not the debt part")

	_, err = CreditWalletWithLot(model.CreditWalletLotRequest{
		TenantId: tenant.Id, UserId: user.Id, SourceType: model.WalletLotSourceCustomerPaid,
		SourceKey: "paid:cache-debt-repay", RefType: "topup", RefId: 22, NetCollectedMinor: 100, IssuedQuota: 500000, RepayDebt: true,
	})
	require.NoError(t, err)
	dbQuota, err = model.GetUserQuota(user.Id, true)
	require.NoError(t, err)
	cacheQuota, err = model.GetUserQuota(user.Id, false)
	require.NoError(t, err)
	require.EqualValues(t, 250000, dbQuota)
	require.Equal(t, dbQuota, cacheQuota, "debt repayment must not double-count in cache")
}
