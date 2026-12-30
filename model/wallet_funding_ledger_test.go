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

