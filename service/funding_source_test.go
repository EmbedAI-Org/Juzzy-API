package service

import (
	"fmt"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupWalletFundingTestDB(t *testing.T) (*gorm.DB, *model.Tenant, *model.User) {
	t.Helper()
	prevDB := model.DB
	prevType := common.MainDatabaseType()
	prevRedis := common.RedisEnabled
	prevNow := model.CompensationNowFunc

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared&_txlock=immediate&_busy_timeout=5000", t.Name())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)

	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	common.RedisEnabled = false
	model.DB = db

	require.NoError(t, db.AutoMigrate(
		&model.Tenant{},
		&model.User{},
		&model.WalletFundingLot{},
		&model.WalletFundingAction{},
		&model.WalletDebtReceivable{},
		&model.WalletDebtRepayment{},
		&model.WalletFundingHold{},
		&model.WalletPendingEvent{},
		&model.ManualCompensation{},
		&model.CompensationMonthlyUsage{},
		&model.CompensationLimitConfig{},
	))

	tenant := &model.Tenant{
		Code:   "platform",
		Type:   model.TenantTypePlatform,
		Name:   "Platform",
		Status: model.TenantStatusEnabled,
	}
	require.NoError(t, db.Create(tenant).Error)

	user := &model.User{
		TenantId:    tenant.Id,
		Username:    "wallet_u1",
		Password:    "hashed-password-1234",
		DisplayName: "Wallet U1",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Quota:       0,
		AffCode:     "aff_u1",
	}
	require.NoError(t, db.Create(user).Error)

	t.Cleanup(func() {
		model.DB = prevDB
		common.SetMainDatabaseType(prevType)
		common.RedisEnabled = prevRedis
		model.CompensationNowFunc = prevNow
		_ = sqlDB.Close()
	})
	return db, tenant, user
}

func TestWalletProjectionInvariant(t *testing.T) {
	db, tenant, user := setupWalletFundingTestDB(t)

	// 1. Credit customer_paid (100 CNY = 10000 fen = 50,000,000 quota),
	// merchant_prepaid (10 CNY = 1000 fen = 5,000,000 quota),
	// and manual_compensation (2 CNY = 1,000,000 quota).
	_, err := CreditWalletWithLot(model.CreditWalletLotRequest{
		TenantId:          tenant.Id,
		UserId:            user.Id,
		SourceType:        model.WalletLotSourceCustomerPaid,
		SourceKey:         "topup:101:customer_paid",
		RefType:           "topup",
		RefId:             101,
		NetCollectedMinor: 10000,
		IssuedQuota:       50_000_000,
		RepayDebt:         true,
	})
	require.NoError(t, err)

	_, err = CreditWalletWithLot(model.CreditWalletLotRequest{
		TenantId:          tenant.Id,
		UserId:            user.Id,
		SourceType:        model.WalletLotSourceMerchantPrepaid,
		SourceKey:         "redemption:201",
		RefType:           "redemption",
		RefId:             201,
		NetCollectedMinor: 1000,
		IssuedQuota:       5_000_000,
		RepayDebt:         true,
	})
	require.NoError(t, err)

	_, err = model.UpdateCompensationLimitConfig(10_000, 100_000, 1)
	require.NoError(t, err)
	comp, compLot, replay, err := IssueManualCompensation(model.ManualCompensationRequest{
		TenantId:       tenant.Id,
		UserId:         user.Id,
		Quota:          1_000_000,
		Reason:         "incident compensation",
		IdempotencyKey: "comp-proj-1",
		OperatorUserId: 1,
	})
	require.NoError(t, err)
	require.False(t, replay)
	require.NotNil(t, comp)
	require.EqualValues(t, 0, compLot.CommissionableRemaining)

	var refreshed model.User
	require.NoError(t, db.First(&refreshed, user.Id).Error)
	assert.EqualValues(t, 56_000_000, refreshed.Quota)

	// 2. Consume 1,500,000 via WalletFunding: manual_compensation (1,000,000) must be consumed FIRST,
	// then 500,000 from customer_paid.
	wf := &WalletFunding{tenantId: tenant.Id, userId: user.Id, operationId: "op-consume-1"}
	require.NoError(t, wf.PreConsume(1_500_000))
	require.Len(t, wf.allocations, 2)
	assert.Equal(t, model.WalletLotSourceManualCompensation, wf.allocations[0].SourceType)
	assert.EqualValues(t, 1_000_000, wf.allocations[0].Quota)
	assert.Equal(t, model.WalletLotSourceCustomerPaid, wf.allocations[1].SourceType)
	assert.EqualValues(t, 500_000, wf.allocations[1].Quota)

	// Settle refund of 200,000 restores customer_paid (LIFO).
	require.NoError(t, wf.Settle(-200_000))
	require.NoError(t, db.First(&refreshed, user.Id).Error)
	assert.EqualValues(t, 54_700_000, refreshed.Quota)

	// Reconcile should find zero discrepancies.
	findings, err := ReconcileWalletProjection(tenant.Id, user.Id)
	require.NoError(t, err)
	assert.Empty(t, findings)

	// 3. Simulate corruption: directly corrupt users.quota without matching lot.
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", user.Id).Update("quota", refreshed.Quota+12345).Error)

	// Any funding transaction must roll back with ErrWalletProjectionMismatch.
	_, err = CreditWalletWithLot(model.CreditWalletLotRequest{
		TenantId:          tenant.Id,
		UserId:            user.Id,
		SourceType:        model.WalletLotSourceCustomerPaid,
		SourceKey:         "topup:102:customer_paid",
		NetCollectedMinor: 100,
		IssuedQuota:       500_000,
	})
	require.ErrorIs(t, err, model.ErrWalletProjectionMismatch)

	// Reconcile detects discrepancy, freezes wallet, and does NOT auto-modify users.quota.
	findings, err = ReconcileWalletProjection(tenant.Id, user.Id)
	require.NoError(t, err)
	require.Len(t, findings, 1)
	assert.True(t, findings[0].NewlyFrozen)
	assert.EqualValues(t, 12345, findings[0].DiscrepancyQuota)

	var afterReconcile model.User
	require.NoError(t, db.First(&afterReconcile, user.Id).Error)
	assert.EqualValues(t, refreshed.Quota+12345, afterReconcile.Quota)

	// New pre-consume must be rejected while frozen.
	wf2 := &WalletFunding{tenantId: tenant.Id, userId: user.Id, operationId: "op-blocked"}
	err = wf2.PreConsume(1000)
	require.ErrorIs(t, err, model.ErrWalletFrozen)

	// Unfreeze before Root fixes discrepancy must fail.
	_, _, err = ResolveWalletFundingHold(findings[0].HoldId, 1, "premature resolve", "")
	require.ErrorIs(t, err, model.ErrWalletHoldStillMismatch)

	// Root fixes underlying projection discrepancy -> unfreeze succeeds.
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", user.Id).Update("quota", refreshed.Quota).Error)
	hold, replayed, err := ResolveWalletFundingHold(findings[0].HoldId, 1, "verified against ledger", "reverted phantom delta")
	require.NoError(t, err)
	assert.Equal(t, model.WalletHoldStatusResolved, hold.Status)
	assert.Equal(t, 0, replayed)

	// Wallet works again after unfreeze.
	wf3 := &WalletFunding{tenantId: tenant.Id, userId: user.Id, operationId: "op-after-unfreeze"}
	require.NoError(t, wf3.PreConsume(100_000))
	require.NoError(t, wf3.Refund())
}

func TestFundingLotSourceTypes(t *testing.T) {
	_, tenant, user := setupWalletFundingTestDB(t)

	// Invalid source type rejected.
	_, err := CreditWalletWithLot(model.CreditWalletLotRequest{
		TenantId:    tenant.Id,
		UserId:      user.Id,
		SourceType:  "free_bonus",
		SourceKey:   "bonus:1",
		IssuedQuota: 1000,
	})
	require.ErrorIs(t, err, model.ErrWalletFundingSourceRequired)

	// customer_paid caps commissionable_remaining by net_collected_minor * 5000.
	paidRes, err := CreditWalletWithLot(model.CreditWalletLotRequest{
		TenantId:          tenant.Id,
		UserId:            user.Id,
		SourceType:        model.WalletLotSourceCustomerPaid,
		SourceKey:         "topup:301:customer_paid",
		NetCollectedMinor: 200, // 2 CNY = 1,000,000 quota
		IssuedQuota:       1_000_000,
	})
	require.NoError(t, err)
	assert.EqualValues(t, 1_000_000, paidRes.Lot.CommissionableRemaining)

	// merchant_prepaid caps commissionable_remaining by net_collected_minor * 5000.
	prepaidRes, err := CreditWalletWithLot(model.CreditWalletLotRequest{
		TenantId:          tenant.Id,
		UserId:            user.Id,
		SourceType:        model.WalletLotSourceMerchantPrepaid,
		SourceKey:         "redemption:302",
		NetCollectedMinor: 50, // 0.50 CNY = 250,000 quota
		IssuedQuota:       250_000,
	})
	require.NoError(t, err)
	assert.EqualValues(t, 250_000, prepaidRes.Lot.CommissionableRemaining)

	// manual_compensation with non-zero NetCollectedMinor rejected.
	_, err = CreditWalletWithLot(model.CreditWalletLotRequest{
		TenantId:          tenant.Id,
		UserId:            user.Id,
		SourceType:        model.WalletLotSourceManualCompensation,
		SourceKey:         "compensation:bad",
		NetCollectedMinor: 100,
		IssuedQuota:       500_000,
	})
	require.ErrorIs(t, err, model.ErrWalletFundingSourceRequired)

	// Valid manual_compensation has commissionable_remaining == 0.
	compRes, err := CreditWalletWithLot(model.CreditWalletLotRequest{
		TenantId:          tenant.Id,
		UserId:            user.Id,
		SourceType:        model.WalletLotSourceManualCompensation,
		SourceKey:         "compensation:303",
		NetCollectedMinor: 0,
		IssuedQuota:       500_000,
	})
	require.NoError(t, err)
	assert.EqualValues(t, 0, compRes.Lot.CommissionableRemaining)
	assert.EqualValues(t, 0, compRes.Lot.NetCollectedMinor)
}
