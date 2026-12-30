package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestWalletLedgerExposesGrossCreditAndDebtOffset(t *testing.T) {
	f := setupAccountIsolation(t)
	user := &User{Username: "ledger-user", Password: "offlineQA", Status: common.UserStatusEnabled, TenantId: f.tenantA.Id, AffCode: "lu"}
	require.NoError(t, f.db.Create(user).Error)

	// 1. Incur debt first: nothing in lots, allow debt 2,500,000 quota.
	require.NoError(t, f.db.Transaction(func(tx *gorm.DB) error {
		_, err := DebitWalletLotsTx(tx, DebitWalletLotsRequest{
			TenantId: user.TenantId, UserId: user.Id, OperationId: "ledger-debt", Amount: 2500000, AllowDebt: true,
		})
		return err
	}))

	// 2. Paid top-up: 10,000 fen = 50,000,000 quota; 2,500,000 repays debt, 47,500,000 lands in wallet.
	_, err := CreditWalletWithLotTx(f.db, CreditWalletLotRequest{
		TenantId: user.TenantId, UserId: user.Id, SourceType: WalletLotSourceCustomerPaid,
		SourceKey: "ledger-paid", RefType: "topup", RefId: 10, NetCollectedMinor: 10000, IssuedQuota: 50000000, RepayDebt: true,
	})
	require.NoError(t, err)

	// 3. Manual compensation remains a plain wallet credit.
	_, err = CreditWalletWithLotTx(f.db, CreditWalletLotRequest{
		TenantId: user.TenantId, UserId: user.Id, SourceType: WalletLotSourceManualCompensation,
		SourceKey: "ledger-comp", RefType: "comp", RefId: 1, IssuedQuota: 5000,
	})
	require.NoError(t, err)

	items, total, err := ListWalletFundingActions(user.TenantId, user.Id, 1, 20)
	require.NoError(t, err)
	require.EqualValues(t, 4, total)

	byAction := map[string]WalletFundingAction{}
	for _, item := range items {
		byAction[item.ActionType+":"+item.Note] = item
	}
	var credit, repay, comp, debt WalletFundingAction
	for _, item := range items {
		switch item.ActionType {
		case WalletActionCredit:
			credit = item
		case WalletActionRepayDebt:
			repay = item
		case WalletActionCompensation:
			comp = item
		case WalletActionDebtIncurred:
			debt = item
		}
	}
	require.NotZero(t, credit.Id)
	require.EqualValues(t, 47500000, credit.QuotaDelta)
	require.EqualValues(t, 50000000, credit.CreditedQuota)
	require.EqualValues(t, 2500000, credit.RepaidQuota)
	require.EqualValues(t, 47500000, credit.WalletQuota)

	require.NotZero(t, repay.Id)
	require.EqualValues(t, 2500000, repay.RepaidQuota)
	require.Zero(t, repay.CreditedQuota)
	require.Zero(t, repay.WalletQuota)

	require.NotZero(t, comp.Id)
	require.EqualValues(t, 5000, comp.CreditedQuota)
	require.Zero(t, comp.RepaidQuota)
	require.EqualValues(t, 5000, comp.WalletQuota)

	require.NotZero(t, debt.Id)
	require.Zero(t, debt.CreditedQuota)
	require.Zero(t, debt.RepaidQuota)
	require.Zero(t, debt.WalletQuota)
}

func TestWalletLedgerDoesNotLeakAcrossUsers(t *testing.T) {
	f := setupAccountIsolation(t)
	userA := &User{Username: "ledger-a", Password: "offlineQA", Status: common.UserStatusEnabled, TenantId: f.tenantA.Id, AffCode: "la"}
	userB := &User{Username: "ledger-b", Password: "offlineQA", Status: common.UserStatusEnabled, TenantId: f.tenantA.Id, AffCode: "lb"}
	require.NoError(t, f.db.Create(userA).Error)
	require.NoError(t, f.db.Create(userB).Error)
	require.NoError(t, f.db.Transaction(func(tx *gorm.DB) error {
		_, err := DebitWalletLotsTx(tx, DebitWalletLotsRequest{TenantId: userA.TenantId, UserId: userA.Id, OperationId: "ledger-a-debt", Amount: 100000, AllowDebt: true})
		return err
	}))
	_, err := CreditWalletWithLotTx(f.db, CreditWalletLotRequest{
		TenantId: userB.TenantId, UserId: userB.Id, SourceType: WalletLotSourceCustomerPaid,
		SourceKey: "ledger-b-paid", RefType: "topup", RefId: 11, NetCollectedMinor: 100, IssuedQuota: 500000, RepayDebt: true,
	})
	require.NoError(t, err)
	items, _, err := ListWalletFundingActions(userB.TenantId, userB.Id, 1, 20)
	require.NoError(t, err)
	for _, item := range items {
		require.Zero(t, item.RepaidQuota)
	}
}

func TestWalletLedgerHidesLegacyMerchantPrepaidWithoutMutatingHistory(t *testing.T) {
	f := setupAccountIsolation(t)
	user := &User{Username: "legacy-ledger-user", Password: "offlineQA", Status: common.UserStatusEnabled, TenantId: f.tenantA.Id, AffCode: "llu"}
	require.NoError(t, f.db.Create(user).Error)

	require.NoError(t, f.db.Transaction(func(tx *gorm.DB) error {
		_, err := DebitWalletLotsTx(tx, DebitWalletLotsRequest{
			TenantId:    user.TenantId,
			UserId:      user.Id,
			OperationId: "legacy-ledger-debt",
			Amount:      100000,
			AllowDebt:   true,
		})
		return err
	}))

	_, err := CreditWalletWithLotTx(f.db, CreditWalletLotRequest{
		TenantId:          user.TenantId,
		UserId:            user.Id,
		SourceType:        WalletLotSourceCustomerPaid,
		SourceKey:         "topup:legacy-ledger-visible",
		RefType:           "topup",
		RefId:             1,
		NetCollectedMinor: 60,
		IssuedQuota:       300000,
	})
	require.NoError(t, err)

	_, err = CreditWalletWithLotTx(f.db, CreditWalletLotRequest{
		TenantId:    user.TenantId,
		UserId:      user.Id,
		SourceType:  WalletLotSourceManualCompensation,
		SourceKey:   "compensation:legacy-ledger-visible",
		RefType:     "compensation",
		RefId:       2,
		IssuedQuota: 50000,
	})
	require.NoError(t, err)

	_, err = CreditWalletWithLotTx(f.db, CreditWalletLotRequest{
		TenantId:          user.TenantId,
		UserId:            user.Id,
		SourceType:        WalletLotSourceMerchantPrepaid,
		SourceKey:         "redemption:legacy-ledger",
		RefType:           "redemption",
		RefId:             7,
		NetCollectedMinor: 100,
		IssuedQuota:       500000,
		RepayDebt:         true,
	})
	require.NoError(t, err)

	summary, err := GetWalletSummary(user.TenantId, user.Id)
	require.NoError(t, err)
	require.EqualValues(t, 750000, summary.Quota)
	require.EqualValues(t, 300000, summary.CustomerPaidQuota)
	require.EqualValues(t, 50000, summary.ManualCompensationQuota)
	require.EqualValues(t, 400000, summary.MerchantPrepaidQuota)
	require.Zero(t, summary.OutstandingDebtQuota)
	require.Len(t, summary.Lots, 2)
	for _, lot := range summary.Lots {
		require.NotEqual(t, WalletLotSourceMerchantPrepaid, lot.SourceType)
	}

	pageOne, total, err := ListWalletFundingActions(user.TenantId, user.Id, 1, 2)
	require.NoError(t, err)
	require.EqualValues(t, 3, total)
	require.Len(t, pageOne, 2)
	require.Equal(t, WalletActionCompensation, pageOne[0].ActionType)
	require.Equal(t, WalletActionCredit, pageOne[1].ActionType)
	require.Equal(t, WalletLotSourceCustomerPaid, pageOne[1].SourceType)

	pageTwo, total, err := ListWalletFundingActions(user.TenantId, user.Id, 2, 2)
	require.NoError(t, err)
	require.EqualValues(t, 3, total)
	require.Len(t, pageTwo, 1)
	require.Equal(t, WalletActionDebtIncurred, pageTwo[0].ActionType)

	emptyPage, total, err := ListWalletFundingActions(user.TenantId, user.Id, 3, 2)
	require.NoError(t, err)
	require.EqualValues(t, 3, total)
	require.Empty(t, emptyPage)

	var legacyLots int64
	require.NoError(t, f.db.Model(&WalletFundingLot{}).
		Where("tenant_id = ? AND user_id = ? AND source_type = ?", user.TenantId, user.Id, WalletLotSourceMerchantPrepaid).
		Count(&legacyLots).Error)
	require.EqualValues(t, 1, legacyLots)

	var legacyLot WalletFundingLot
	require.NoError(t, f.db.Where("source_key = ?", "redemption:legacy-ledger").First(&legacyLot).Error)
	require.EqualValues(t, 400000, legacyLot.IssuedQuota)
	require.EqualValues(t, 400000, legacyLot.RemainingQuota)

	var legacyActions int64
	require.NoError(t, f.db.Model(&WalletFundingAction{}).
		Where("tenant_id = ? AND user_id = ? AND source_type = ?", user.TenantId, user.Id, WalletLotSourceMerchantPrepaid).
		Count(&legacyActions).Error)
	require.EqualValues(t, 2, legacyActions)

	var storedQuota int64
	require.NoError(t, f.db.Model(&User{}).Where("id = ?", user.Id).Select("quota").Scan(&storedQuota).Error)
	require.EqualValues(t, 750000, storedQuota)
}

func TestWalletLedgerHidesMerchantPrepaidOnlyHistory(t *testing.T) {
	f := setupAccountIsolation(t)
	user := &User{Username: "legacy-only-user", Password: "offlineQA", Status: common.UserStatusEnabled, TenantId: f.tenantA.Id, AffCode: "lou"}
	require.NoError(t, f.db.Create(user).Error)

	_, err := CreditWalletWithLotTx(f.db, CreditWalletLotRequest{
		TenantId:          user.TenantId,
		UserId:            user.Id,
		SourceType:        WalletLotSourceMerchantPrepaid,
		SourceKey:         "redemption:legacy-only",
		RefType:           "redemption",
		RefId:             8,
		NetCollectedMinor: 100,
		IssuedQuota:       500000,
	})
	require.NoError(t, err)

	summary, err := GetWalletSummary(user.TenantId, user.Id)
	require.NoError(t, err)
	require.EqualValues(t, 500000, summary.Quota)
	require.EqualValues(t, 500000, summary.MerchantPrepaidQuota)
	require.Zero(t, summary.CustomerPaidQuota)
	require.Zero(t, summary.ManualCompensationQuota)
	require.NotNil(t, summary.Lots)
	require.Empty(t, summary.Lots)

	items, total, err := ListWalletFundingActions(user.TenantId, user.Id, 1, 10)
	require.NoError(t, err)
	require.Zero(t, total)
	require.Empty(t, items)

	var legacyLotCount int64
	require.NoError(t, f.db.Model(&WalletFundingLot{}).
		Where("user_id = ? AND source_type = ?", user.Id, WalletLotSourceMerchantPrepaid).
		Count(&legacyLotCount).Error)
	require.EqualValues(t, 1, legacyLotCount)

	var legacyActionCount int64
	require.NoError(t, f.db.Model(&WalletFundingAction{}).
		Where("user_id = ? AND source_type = ?", user.Id, WalletLotSourceMerchantPrepaid).
		Count(&legacyActionCount).Error)
	require.EqualValues(t, 1, legacyActionCount)
}
