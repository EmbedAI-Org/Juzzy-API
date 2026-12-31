package service

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupBillingOperationTestDB(t *testing.T) (*gorm.DB, *model.Tenant, *model.User) {
	t.Helper()
	db, tenant, user := setupWalletFundingTestDB(t)
	require.NoError(t, db.AutoMigrate(
		&model.Token{},
		&model.BillingOperation{},
		&model.BillingFundingMovement{},
		&model.BillingUsageObservation{},
		&model.BillingOutbox{},
		&model.BillingReceivable{},
		&model.BillingReceivableAction{},
		&model.BillingLastOrder{},
		&model.TenantModelSource{},
		&model.TenantSettlementScope{},
		&model.TenantSettlementRule{},
		&model.TenantSettlementBeneficiary{},
		&model.TenantSettlementRuleItem{},
		&model.RevenueEvent{},
		&model.RevenueShare{},
		&model.ProviderEntry{},
	))
	seedTestSettlementRule(t, db, tenant.Id, tenant.Id, nil, 10000)
	return db, tenant, user
}

var testSettlementSeedCounter atomic.Int64

// seedTestSettlementRule inserts an active settlement scope/rule for a tenant
// and provider. modelName nil means the tenant default scope; ratios are
// beneficiary ratios in basis points and must total 10000.
func seedTestSettlementRule(t *testing.T, db *gorm.DB, tenantID, providerID int64, modelName *string, ratios ...int) *model.TenantSettlementRule {
	t.Helper()
	seq := testSettlementSeedCounter.Add(1)
	total := 0
	items := make([]model.TenantSettlementRuleItem, 0, len(ratios))
	for i, ratio := range ratios {
		total += ratio
		beneficiary := model.TenantSettlementBeneficiary{
			Type:   model.TenantSettlementBeneficiaryPlatform,
			Code:   fmt.Sprintf("test-ben-%d-%d-%d-%d-%d", tenantID, providerID, seq, len(ratios), i),
			Status: model.TenantSettlementBeneficiaryActive,
		}
		if providerID > 0 && i == 0 {
			beneficiary.Type = model.TenantSettlementBeneficiaryComputeCenter
			beneficiary.TenantId = &providerID
		}
		require.NoError(t, db.Create(&beneficiary).Error)
		items = append(items, model.TenantSettlementRuleItem{BeneficiaryId: beneficiary.Id, RatioBps: ratio, SortOrder: i})
	}
	require.Equal(t, 10000, total, "test settlement rule ratios must total 10000")
	ruleType := model.TenantSettlementScopeDefault
	specificity := 0
	scopeKey := fmt.Sprintf("test:%d:%d:%d:default", tenantID, providerID, seq)
	if modelName != nil {
		ruleType = model.TenantSettlementScopeModelProvider
		specificity = 3
		scopeKey = fmt.Sprintf("test:%d:%d:%d:model:%s", tenantID, providerID, seq, *modelName)
	}
	provider := providerID
	scope := model.TenantSettlementScope{
		TenantId:         tenantID,
		ModelName:        modelName,
		ProviderTenantId: &provider,
		RuleType:         ruleType,
		Specificity:      specificity,
		Status:           model.TenantSettlementScopeStatusActive,
		ScopeKey:         scopeKey,
	}
	require.NoError(t, db.Create(&scope).Error)
	rule := model.TenantSettlementRule{ScopeId: scope.Id, ValidFrom: 0, Version: 1, Status: model.TenantSettlementRuleStatusActive}
	require.NoError(t, db.Create(&rule).Error)
	for i := range items {
		items[i].RuleId = rule.Id
		require.NoError(t, db.Create(&items[i]).Error)
	}
	return &rule
}

func creditTestWallet(t *testing.T, tenantID int64, userID int, sourceType, sourceKey string, netMinor, issuedQuota int64) {
	t.Helper()
	_, err := CreditWalletWithLot(model.CreditWalletLotRequest{
		TenantId:          tenantID,
		UserId:            userID,
		SourceType:        sourceType,
		SourceKey:         sourceKey,
		RefType:           "test",
		RefId:             1,
		NetCollectedMinor: netMinor,
		IssuedQuota:       issuedQuota,
		RepayDebt:         true,
	})
	require.NoError(t, err)
}

func testRelayInfo(tenantID int64, userID int, estimated int64) *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		UserId:           userID,
		CustomerTenantId: tenantID,
		OriginModelName:  "test-model",
		StartTime:        time.Now(),
	}
}

func int64Ptr(v int64) *int64 { return &v }

func TestConcurrentPrewithhold(t *testing.T) {
	db, tenant, user := setupBillingOperationTestDB(t)
	creditTestWallet(t, tenant.Id, user.Id, model.WalletLotSourceCustomerPaid, "topup:conc", 1, 50000)

	const attempts = 2
	var wg sync.WaitGroup
	var successes int32
	errs := make([]error, attempts)
	infos := make([]*relaycommon.RelayInfo, attempts)
	for i := 0; i < attempts; i++ {
		info := testRelayInfo(tenant.Id, user.Id, 30000)
		info.BillingMaxChargeQuota = int64Ptr(50000)
		info.OperationId = fmt.Sprintf("relay:conc:%d", i)
		infos[i] = info
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, _, err := StartBillingOperation(infos[idx], 30000)
			errs[idx] = err
			if err == nil {
				atomic.AddInt32(&successes, 1)
			}
		}(i)
	}
	wg.Wait()
	assert.EqualValues(t, 1, successes, "exactly one operation may be admitted: %v", errs)
	var userAfter model.User
	require.NoError(t, db.First(&userAfter, user.Id).Error)
	assert.GreaterOrEqual(t, userAfter.Quota, int64(0))

	// Unlimited token must not bypass wallet admission.
	_, _, err := StartBillingOperation(&relaycommon.RelayInfo{
		UserId:                user.Id,
		CustomerTenantId:      tenant.Id,
		OriginModelName:       "test-model",
		StartTime:             time.Now(),
		BillingMaxChargeQuota: int64Ptr(50000),
		TokenUnlimited:        true,
	}, 30000)
	assert.Error(t, err)
}

func TestWithholdFundingLotAtomic(t *testing.T) {
	db, tenant, user := setupBillingOperationTestDB(t)
	creditTestWallet(t, tenant.Id, user.Id, model.WalletLotSourceCustomerPaid, "topup:atomic", 1, 1000)

	// Insufficient balance: nothing may be written.
	info := testRelayInfo(tenant.Id, user.Id, 2000)
	info.BillingMaxChargeQuota = int64Ptr(2000)
	_, _, err := StartBillingOperation(info, 2000)
	require.Error(t, err)
	var opCount int64
	require.NoError(t, db.Model(&model.BillingOperation{}).Count(&opCount).Error)
	assert.Zero(t, opCount)
	var moveCount int64
	require.NoError(t, db.Model(&model.BillingFundingMovement{}).Count(&moveCount).Error)
	assert.Zero(t, moveCount)
	var userAfter model.User
	require.NoError(t, db.First(&userAfter, user.Id).Error)
	assert.EqualValues(t, 1000, userAfter.Quota)

	// Projection mismatch (user quota far above lot sum): whole transaction rolls back.
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", user.Id).Update("quota", 5000).Error)
	_, _, err = StartBillingOperation(testRelayInfo(tenant.Id, user.Id, 100), 100)
	require.Error(t, err)
	require.NoError(t, db.Model(&model.BillingOperation{}).Count(&opCount).Error)
	assert.Zero(t, opCount)
	require.NoError(t, db.Model(&model.BillingFundingMovement{}).Count(&moveCount).Error)
	assert.Zero(t, moveCount)
}

func TestStateMachine(t *testing.T) {
	db, tenant, user := setupBillingOperationTestDB(t)
	creditTestWallet(t, tenant.Id, user.Id, model.WalletLotSourceCustomerPaid, "topup:sm", 100, 500000)

	// open -> settling -> finalized
	info := testRelayInfo(tenant.Id, user.Id, 150)
	info.BillingMaxChargeQuota = int64Ptr(150)
	info.OperationId = "relay:sm:1"
	op, funding, err := StartBillingOperation(info, 150)
	require.NoError(t, err)
	require.Equal(t, model.BillingAdmissionNormal, op.AdmissionMode)
	require.EqualValues(t, 150, op.PreConsumedQuota)
	require.EqualValues(t, 150, funding.consumed)

	_, err = PrepareBillingOperationWithProvider(op.OperationId, 120, "", tenant.Id)
	require.NoError(t, err)
	finalized, err := FinalizeBillingOperation(op.OperationId)
	require.NoError(t, err)
	require.Equal(t, model.BillingOperationStatusFinalized, finalized.Status)
	assert.EqualValues(t, 120, finalized.ActualQuota)
	assert.EqualValues(t, 120, finalized.FundingAppliedQuota)
	assert.Zero(t, finalized.FundingGapQuota)
	assert.EqualValues(t, 120, finalized.CommissionableActualQuota)
	var userAfter model.User
	require.NoError(t, db.First(&userAfter, user.Id).Error)
	assert.EqualValues(t, 499880, userAfter.Quota)
	var outbox model.BillingOutbox
	require.NoError(t, db.Where("operation_id = ?", op.OperationId).First(&outbox).Error)
	assert.Equal(t, 0, outbox.SettlementSequence)

	// open -> refunding -> refunded
	info2 := testRelayInfo(tenant.Id, user.Id, 100)
	info2.BillingMaxChargeQuota = int64Ptr(100)
	info2.OperationId = "relay:sm:2"
	op2, _, err := StartBillingOperation(info2, 100)
	require.NoError(t, err)
	refunded, err := CancelBillingOperation(op2.OperationId, "upstream failed")
	require.NoError(t, err)
	require.Equal(t, model.BillingOperationStatusRefunded, refunded.Status)
	require.NoError(t, db.First(&userAfter, user.Id).Error)
	assert.EqualValues(t, 499880, userAfter.Quota)

	// open (reliable failure, no consume) -> failed, no movement
	freeInfo := testRelayInfo(tenant.Id, user.Id, 0)
	freeInfo.OperationId = "relay:sm:free"
	op3, _, err := StartBillingOperation(freeInfo, 0)
	require.NoError(t, err)
	require.EqualValues(t, 0, op3.PreConsumedQuota)
	failed, err := CancelBillingOperation(op3.OperationId, "cancelled")
	require.NoError(t, err)
	require.Equal(t, model.BillingOperationStatusFailed, failed.Status)
	var freeMoves int64
	require.NoError(t, db.Model(&model.BillingFundingMovement{}).Where("operation_id = ?", op3.OperationId).Count(&freeMoves).Error)
	assert.Zero(t, freeMoves)
}

func TestLastOrderGapAndTopUpRepayment(t *testing.T) {
	db, tenant, user := setupBillingOperationTestDB(t)
	creditTestWallet(t, tenant.Id, user.Id, model.WalletLotSourceCustomerPaid, "topup:gap", 1, 23000) // 115 quota? see below
	// Adjust to exactly 115 quota with matching lot to model a wallet that
	// only covers the estimated amount.
	require.NoError(t, db.Model(&model.WalletFundingLot{}).Where("user_id = ?", user.Id).Updates(map[string]any{
		"remaining_quota":          115,
		"issued_quota":             115,
		"commissionable_remaining": 115,
	}).Error)
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", user.Id).Update("quota", 115).Error)

	info := testRelayInfo(tenant.Id, user.Id, 115)
	info.OperationId = "relay:gap:1" // max charge unknown -> last_order
	op, _, err := StartBillingOperation(info, 115)
	require.NoError(t, err)
	require.Equal(t, model.BillingAdmissionLastOrder, op.AdmissionMode)
	_, err = PrepareBillingOperationWithProvider(op.OperationId, 120, "", tenant.Id)
	require.NoError(t, err)
	finalized, err := FinalizeBillingOperation(op.OperationId)
	require.NoError(t, err)
	require.Equal(t, model.BillingOperationStatusFinalized, finalized.Status)
	assert.EqualValues(t, 120, finalized.ActualQuota)
	assert.EqualValues(t, 115, finalized.FundingAppliedQuota)
	assert.EqualValues(t, 5, finalized.FundingGapQuota)

	var rec model.BillingReceivable
	require.NoError(t, db.Where("operation_id = ?", op.OperationId).First(&rec).Error)
	assert.EqualValues(t, 5, rec.OriginalQuota)
	assert.EqualValues(t, 5, rec.OutstandingQuota)

	// Last-order hold is released after finalization.
	var lastOrders int64
	require.NoError(t, db.Model(&model.BillingLastOrder{}).Where("user_id = ?", user.Id).Count(&lastOrders).Error)
	assert.Zero(t, lastOrders)

	// Outstanding debt blocks a new operation.
	_, _, err = StartBillingOperation(testRelayInfo(tenant.Id, user.Id, 10), 10)
	require.ErrorIs(t, err, ErrBillingOperationOutstandingDebt)

	// Top up 100 fen (500,000 quota): 5 quota repays the receivable first.
	creditTestWallet(t, tenant.Id, user.Id, model.WalletLotSourceCustomerPaid, "topup:repay", 100, 500000)
	require.NoError(t, db.Where("operation_id = ?", op.OperationId).First(&rec).Error)
	assert.EqualValues(t, 5, rec.RepaidQuota)
	assert.Zero(t, rec.OutstandingQuota)
	var userAfter model.User
	require.NoError(t, db.First(&userAfter, user.Id).Error)
	assert.EqualValues(t, 499995, userAfter.Quota)
}

func TestMixedFundingOrder(t *testing.T) {
	db, tenant, user := setupBillingOperationTestDB(t)
	// 50 manual compensation (non-commissionable) + 10 paid, then top up 40
	// paid while the last-order operation is in flight. Re-pre-consume keeps
	// the frozen consumption order and finalize refunds the paid lot first.
	creditTestWallet(t, tenant.Id, user.Id, model.WalletLotSourceManualCompensation, "comp:mix", 0, 50)
	creditTestWallet(t, tenant.Id, user.Id, model.WalletLotSourceCustomerPaid, "topup:mix-a", 1, 10)

	info := testRelayInfo(tenant.Id, user.Id, 60)
	info.OperationId = "relay:mix:1" // unknown max -> last_order reserves all available
	op, _, err := StartBillingOperation(info, 60)
	require.NoError(t, err)
	require.Equal(t, model.BillingAdmissionLastOrder, op.AdmissionMode)

	// A top-up during a last-order operation keeps the hold and becomes
	// available for re-pre-consume.
	creditTestWallet(t, tenant.Id, user.Id, model.WalletLotSourceCustomerPaid, "topup:mix-b", 1, 40)
	applied, _, err := ReserveBillingOperation(op.OperationId, info, 100, false)
	require.NoError(t, err)
	require.EqualValues(t, 40, applied)

	_, err = PrepareBillingOperationWithProvider(op.OperationId, 80, "", tenant.Id)
	require.NoError(t, err)
	finalized, err := FinalizeBillingOperation(op.OperationId)
	require.NoError(t, err)
	require.Equal(t, model.BillingOperationStatusFinalized, finalized.Status)
	assert.EqualValues(t, 80, finalized.FundingAppliedQuota)
	assert.EqualValues(t, 30, finalized.CommissionableActualQuota)

	// Compensation 50 consumed first, paid 50 consumed, paid refunded 20.
	var compLot, paidLot model.WalletFundingLot
	require.NoError(t, db.Where("tenant_id = ? AND user_id = ? AND source_type = ? AND source_key = ?", tenant.Id, user.Id, model.WalletLotSourceManualCompensation, "comp:mix").First(&compLot).Error)
	require.NoError(t, db.Where("tenant_id = ? AND user_id = ? AND source_type = ? AND source_key = ?", tenant.Id, user.Id, model.WalletLotSourceCustomerPaid, "topup:mix-a").First(&paidLot).Error)
	var paidTotalRemaining, paidTotalComm int64
	var paidLots []model.WalletFundingLot
	require.NoError(t, db.Where("tenant_id = ? AND user_id = ? AND source_type = ?", tenant.Id, user.Id, model.WalletLotSourceCustomerPaid).Find(&paidLots).Error)
	for _, lot := range paidLots {
		paidTotalRemaining += lot.RemainingQuota
		paidTotalComm += lot.CommissionableRemaining
	}
	assert.Zero(t, compLot.RemainingQuota)
	assert.EqualValues(t, 20, paidTotalRemaining)
	assert.EqualValues(t, 20, paidTotalComm)
	var userAfter model.User
	require.NoError(t, db.First(&userAfter, user.Id).Error)
	assert.EqualValues(t, 20, userAfter.Quota)
}

func TestBillingOperationMovementReplayIdempotent(t *testing.T) {
	db, tenant, user := setupBillingOperationTestDB(t)
	creditTestWallet(t, tenant.Id, user.Id, model.WalletLotSourceCustomerPaid, "topup:replay", 1, 5000)
	info := testRelayInfo(tenant.Id, user.Id, 100)
	info.BillingMaxChargeQuota = int64Ptr(100)
	info.OperationId = "relay:replay:1"
	op, _, err := StartBillingOperation(info, 100)
	require.NoError(t, err)

	// Same operation id dispatch is idempotent: it must not double-charge.
	replay, _, err := StartBillingOperation(info, 100)
	require.NoError(t, err)
	assert.Equal(t, op.OperationId, replay.OperationId)
	var userAfter model.User
	require.NoError(t, db.First(&userAfter, user.Id).Error)
	assert.EqualValues(t, 4900, userAfter.Quota)
	var moves int64
	require.NoError(t, db.Model(&model.BillingFundingMovement{}).Where("operation_id = ?", op.OperationId).Count(&moves).Error)
	assert.EqualValues(t, 1, moves)
}

func TestBillingOperationLargeQuota(t *testing.T) {
	db, tenant, user := setupBillingOperationTestDB(t)
	const large int64 = 5_000_000_000
	creditTestWallet(t, tenant.Id, user.Id, model.WalletLotSourceCustomerPaid, "topup:large", 1_000_000, large)

	info := testRelayInfo(tenant.Id, user.Id, large)
	info.BillingMaxChargeQuota = int64Ptr(large)
	info.OperationId = "relay:large:1"
	op, _, err := StartBillingOperation(info, large)
	require.NoError(t, err)
	require.EqualValues(t, large, op.PreConsumedQuota)
	var userAfter model.User
	require.NoError(t, db.First(&userAfter, user.Id).Error)
	assert.EqualValues(t, 0, userAfter.Quota)
	refunded, err := CancelBillingOperation(op.OperationId, "cancelled")
	require.NoError(t, err)
	require.Equal(t, model.BillingOperationStatusRefunded, refunded.Status)
	require.NoError(t, db.First(&userAfter, user.Id).Error)
	assert.EqualValues(t, large, userAfter.Quota)
}

func TestBillingQuotaOverflowRollsBack(t *testing.T) {
	db, tenant, user := setupBillingOperationTestDB(t)
	creditTestWallet(t, tenant.Id, user.Id, model.WalletLotSourceCustomerPaid, "topup:bound", 1, 5000)
	info := testRelayInfo(tenant.Id, user.Id, common.MaxQuota)
	info.BillingMaxChargeQuota = int64Ptr(common.MaxQuota)
	info.OperationId = "relay:bound:1"
	_, _, err := StartBillingOperation(info, common.MaxQuota)
	require.Error(t, err)
	var userAfter model.User
	require.NoError(t, db.First(&userAfter, user.Id).Error)
	assert.EqualValues(t, 5000, userAfter.Quota)
	var ops int64
	require.NoError(t, db.Model(&model.BillingOperation{}).Count(&ops).Error)
	assert.Zero(t, ops)
}

func TestRecoveryPendingOperationsIdempotent(t *testing.T) {
	db, tenant, user := setupBillingOperationTestDB(t)
	creditTestWallet(t, tenant.Id, user.Id, model.WalletLotSourceCustomerPaid, "topup:recover", 1, 5000)

	// settling operation left by a crash before finalize
	info := testRelayInfo(tenant.Id, user.Id, 100)
	info.BillingMaxChargeQuota = int64Ptr(100)
	info.OperationId = "relay:recover:1"
	op, _, err := StartBillingOperation(info, 100)
	require.NoError(t, err)
	_, err = PrepareBillingOperationWithProvider(op.OperationId, 50, "", tenant.Id)
	require.NoError(t, err)

	// refunding operation left by a crash in the second cancel phase
	info2 := testRelayInfo(tenant.Id, user.Id, 100)
	info2.BillingMaxChargeQuota = int64Ptr(100)
	info2.OperationId = "relay:recover:2"
	op2, _, err := StartBillingOperation(info2, 100)
	require.NoError(t, err)
	require.NoError(t, db.Model(&model.BillingOperation{}).Where("id = ?", op2.Id).Update("status", model.BillingOperationStatusRefunding).Error)

	processed, err := RecoverPendingBillingOperations(10)
	require.NoError(t, err)
	assert.Equal(t, 2, processed)

	var rec1, rec2 model.BillingOperation
	require.NoError(t, db.Where("operation_id = ?", op.OperationId).First(&rec1).Error)
	require.NoError(t, db.Where("operation_id = ?", op2.OperationId).First(&rec2).Error)
	assert.Equal(t, model.BillingOperationStatusFinalized, rec1.Status)
	assert.Equal(t, model.BillingOperationStatusRefunded, rec2.Status)

	// Wallet holds: first operation settled 50, second refunded 100 -> 5000-50=4950
	var userAfter model.User
	require.NoError(t, db.First(&userAfter, user.Id).Error)
	assert.EqualValues(t, 4950, userAfter.Quota)

	// Recovery is idempotent.
	processed, err = RecoverPendingBillingOperations(10)
	require.NoError(t, err)
	assert.Zero(t, processed)
}

func TestBillingOperationSyncsRedisQuotaCaches(t *testing.T) {
	db, tenant, user := setupBillingOperationTestDB(t)
	creditTestWallet(t, tenant.Id, user.Id, model.WalletLotSourceCustomerPaid, "topup:cache-sync", 1, 10000)
	token := &model.Token{
		UserId:      user.Id,
		TenantId:    tenant.Id,
		Key:         "billing-cache-sync-token",
		Status:      common.TokenStatusEnabled,
		RemainQuota: 5000,
		ExpiredTime: -1,
	}
	require.NoError(t, db.Create(token).Error)

	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	previousRDB, previousEnabled := common.RDB, common.RedisEnabled
	common.RDB, common.RedisEnabled = client, true
	t.Cleanup(func() {
		common.RDB, common.RedisEnabled = previousRDB, previousEnabled
		_ = client.Close()
	})

	// Warm the user cache from the database and seed the token hash with the
	// same fields the read cache maintains before any billing mutation.
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", user.Id).Update("auth_version", 1).Error)
	user.AuthVersion = 1
	_, err := model.GetUserCache(user.Id)
	require.NoError(t, err)
	tokenCacheKey := fmt.Sprintf("token:%s", common.GenerateHMAC(token.Key))
	cacheCtx := context.Background()
	require.NoError(t, client.HSet(cacheCtx, tokenCacheKey,
		"Id", token.Id,
		"RemainQuota", token.RemainQuota,
		"UsedQuota", token.UsedQuota,
		"AccessedTime", token.AccessedTime,
	).Err())
	readTokenRemain := func() int64 {
		raw, err := client.HGet(cacheCtx, tokenCacheKey, "RemainQuota").Result()
		require.NoError(t, err)
		value, err := strconv.ParseInt(raw, 10, 64)
		require.NoError(t, err)
		return value
	}

	info := testRelayInfo(tenant.Id, user.Id, 1000)
	info.TokenId = token.Id
	info.TokenKey = token.Key
	info.BillingMaxChargeQuota = int64Ptr(1000)
	info.OperationId = "relay:cache-sync:1"
	op, _, err := StartBillingOperation(info, 1000)
	require.NoError(t, err)

	cachedQuota, err := model.GetUserQuota(user.Id, false)
	require.NoError(t, err)
	assert.EqualValues(t, 9000, cachedQuota, "pre-consume must reach the user quota cache")
	assert.EqualValues(t, 4000, readTokenRemain(), "pre-consume must reach the token quota cache")

	_, err = PrepareBillingOperation(op.OperationId, 0, "")
	require.NoError(t, err)
	_, err = FinalizeBillingOperation(op.OperationId)
	require.NoError(t, err)

	cachedQuota, err = model.GetUserQuota(user.Id, false)
	require.NoError(t, err)
	assert.EqualValues(t, 10000, cachedQuota, "finalize refund must reach the user quota cache")
	assert.EqualValues(t, 5000, readTokenRemain(), "token compensation must reach the token quota cache")
}
