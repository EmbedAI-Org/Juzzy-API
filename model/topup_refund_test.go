package model

import (
	"errors"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func createAndConsumePaidTopUp(t *testing.T, f *accountIsolationFixture, user *User, tradeNo string, paidMinor, consumeQuota int64) *TopUp {
	t.Helper()
	order, err := CreatePaidTopUpOrder(PaidTopUpInput{
		TenantId: user.TenantId, UserId: user.Id, TradeNo: tradeNo,
		PaymentProvider: PaymentProviderEpay, PaymentMethod: "offline", PaidMinor: paidMinor,
	})
	require.NoError(t, err)
	_, err = CompletePaidTopUp(PaymentOrderTypeTopUp, tradeNo, PaymentProviderEpay, "offline", paidMinor)
	require.NoError(t, err)
	require.NoError(t, f.db.Transaction(func(tx *gorm.DB) error {
		_, err := DebitWalletLotsTx(tx, DebitWalletLotsRequest{
			TenantId: user.TenantId, UserId: user.Id, Amount: consumeQuota,
			OperationId: "consume:" + tradeNo, Note: "consume",
		})
		return err
	}))
	return order
}

func deletionCallerFor(user *User, forfeit bool) AccountDeletionCaller {
	return AccountDeletionCaller{
		TenantID: user.TenantId, UserID: user.Id, OperatorID: user.Id,
		RecentlyReauthenticated: true, AuthProofRef: "refund-proof", AuthProofExpiresAt: time.Now().Unix() + 600,
		ForfeitUnpaidBalance: forfeit,
	}
}

func TestAccountDeletionRefundsPaidBalanceThroughOriginalOrder(t *testing.T) {
	f := setupAccountIsolation(t)
	user := &User{Username: "refund-delete", Password: "offlineQA", Status: common.UserStatusEnabled, TenantId: f.tenantA.Id, AffCode: "rd"}
	require.NoError(t, f.db.Create(user).Error)
	require.NoError(t, f.db.Model(&User{}).Where("id = ?", user.Id).Update("used_quota", 30000000).Error)

	// Paid 100 CNY, consumed 60 CNY; the remaining 40 CNY must be refunded
	// through the original top-up order during account deletion.
	order := createAndConsumePaidTopUp(t, f, user, "refund-delete-100", 10000, 30000000)
	caller := deletionCallerFor(user, false)
	request, err := RequestAccountDeletion(caller)
	require.NoError(t, err)
	require.NoError(t, finalizeDeletion(t, request.Id, caller))

	var storedUser User
	require.NoError(t, f.db.Unscoped().First(&storedUser, user.Id).Error)
	require.True(t, storedUser.DeletedAt.Valid)
	require.Zero(t, storedUser.Quota)
	require.EqualValues(t, 30000000, storedUser.UsedQuota, "historical consumption must not be reversed")

	var storedOrder TopUp
	require.NoError(t, f.db.First(&storedOrder, order.Id).Error)
	require.EqualValues(t, 4000, storedOrder.RefundedMinor)
	require.EqualValues(t, 6000, storedOrder.NetCollectedMinor)
	require.Equal(t, common.TopUpStatusSuccess, storedOrder.Status)

	var lot WalletFundingLot
	require.NoError(t, f.db.Where("ref_id = ? AND source_type = ?", order.Id, WalletLotSourceCustomerPaid).First(&lot).Error)
	require.Zero(t, lot.RemainingQuota)
	require.Zero(t, lot.CommissionableRemaining)
	require.EqualValues(t, 6000, lot.NetCollectedMinor)
	require.Equal(t, WalletLotStatusRefunded, lot.Status)

	var refunds []WalletFundingAction
	require.NoError(t, f.db.Where("funding_lot_id = ? AND action_type = ?", lot.Id, WalletActionRefund).Find(&refunds).Error)
	require.Len(t, refunds, 1)
	require.EqualValues(t, -20000000, refunds[0].QuotaDelta)
	require.Equal(t, "topup", refunds[0].RefType)
	require.EqualValues(t, order.Id, refunds[0].RefId)

	var debits []WalletFundingAction
	require.NoError(t, f.db.Where("funding_lot_id = ? AND action_type = ?", lot.Id, WalletActionReserve).Find(&debits).Error)
	require.Len(t, debits, 1)
	require.EqualValues(t, -30000000, debits[0].QuotaDelta)

	var writeoffSum int64
	require.NoError(t, f.db.Model(&AccountDeletionWriteoff{}).Select("coalesce(sum(quota),0)").Scan(&writeoffSum).Error)
	require.Zero(t, writeoffSum)
}

func TestRefundPaidTopUpOriginalOrderIsIdempotentAndValidatesBounds(t *testing.T) {
	f := setupAccountIsolation(t)
	user := &User{Username: "refund-explicit", Password: "offlineQA", Status: common.UserStatusEnabled, TenantId: f.tenantA.Id, AffCode: "re"}
	require.NoError(t, f.db.Create(user).Error)
	order := createAndConsumePaidTopUp(t, f, user, "refund-explicit-100", 10000, 30000000)

	// Refund 10 CNY (1000 fen) partially; over-refund is rejected.
	res, err := RefundPaidTopUpOrder(PaidTopUpRefundRequest{TenantID: user.TenantId, TradeNo: order.TradeNo, RefundMinor: 1000})
	require.NoError(t, err)
	require.EqualValues(t, 1000, res.RefundedMinor)
	require.EqualValues(t, 5000000, res.RefundedQuota)
	_, err = RefundPaidTopUpOrder(PaidTopUpRefundRequest{TenantID: user.TenantId, TradeNo: order.TradeNo, RefundMinor: 30000})
	require.ErrorIs(t, err, ErrTopUpRefundExceedsBalance)
	_, err = RefundPaidTopUpOrder(PaidTopUpRefundRequest{TenantID: f.tenantB.Id, TradeNo: order.TradeNo})
	require.ErrorIs(t, err, ErrTopUpNotFound)

	// Full remaining refund (30 CNY) and an idempotent replay.
	res, err = RefundPaidTopUpOrder(PaidTopUpRefundRequest{TenantID: user.TenantId, TradeNo: order.TradeNo})
	require.NoError(t, err)
	require.EqualValues(t, 3000, res.RefundedMinor)
	require.EqualValues(t, 15000000, res.RefundedQuota)
	require.False(t, res.AlreadyDone)

	res, err = RefundPaidTopUpOrder(PaidTopUpRefundRequest{TenantID: user.TenantId, TradeNo: order.TradeNo})
	require.NoError(t, err)
	require.True(t, res.AlreadyDone)
	require.Zero(t, res.RefundedMinor)

	var storedOrder TopUp
	require.NoError(t, f.db.First(&storedOrder, order.Id).Error)
	require.EqualValues(t, 4000, storedOrder.RefundedMinor)
	require.EqualValues(t, 6000, storedOrder.NetCollectedMinor)
	var storedUser User
	require.NoError(t, f.db.First(&storedUser, user.Id).Error)
	require.Zero(t, storedUser.Quota)
	var refundCount int64
	require.NoError(t, f.db.Model(&WalletFundingAction{}).Where("user_id = ? AND action_type = ?", user.Id, WalletActionRefund).Count(&refundCount).Error)
	require.EqualValues(t, 2, refundCount)
}

func TestRefundPaidTopUpWithDebtRepayment(t *testing.T) {
	f := setupAccountIsolation(t)
	user := &User{Username: "refund-debt", Password: "offlineQA", Status: common.UserStatusEnabled, TenantId: f.tenantA.Id, AffCode: "rdebt"}
	require.NoError(t, f.db.Create(user).Error)

	// Incur 5 CNY debt, then pay 100 CNY: 5 CNY repays debt, 95 CNY enters lots.
	require.NoError(t, f.db.Transaction(func(tx *gorm.DB) error {
		_, err := DebitWalletLotsTx(tx, DebitWalletLotsRequest{TenantId: user.TenantId, UserId: user.Id, Amount: 2500000, AllowDebt: true, OperationId: "debt-5"})
		return err
	}))
	order := createAndConsumePaidTopUp(t, f, user, "refund-debt-100", 10000, 30000000)

	// Remaining paid balance is 35 CNY; refunding it leaves 65 CNY net
	// collected (60 CNY consumed + 5 CNY debt repayment).
	res, err := RefundPaidTopUpOrder(PaidTopUpRefundRequest{TenantID: user.TenantId, TradeNo: order.TradeNo})
	require.NoError(t, err)
	require.EqualValues(t, 3500, res.RefundedMinor)
	var storedOrder TopUp
	require.NoError(t, f.db.First(&storedOrder, order.Id).Error)
	require.EqualValues(t, 3500, storedOrder.RefundedMinor)
	require.EqualValues(t, 6500, storedOrder.NetCollectedMinor)
	var storedUser User
	require.NoError(t, f.db.First(&storedUser, user.Id).Error)
	require.Zero(t, storedUser.Quota)
	var lotSum int64
	require.NoError(t, f.db.Model(&WalletFundingLot{}).Where("user_id = ?", user.Id).Select("coalesce(sum(remaining_quota),0)").Scan(&lotSum).Error)
	require.Zero(t, lotSum)
}

func TestRefundPaidTopUpRejectsFullyConsumedOrder(t *testing.T) {
	f := setupAccountIsolation(t)
	user := &User{Username: "refund-consumed", Password: "offlineQA", Status: common.UserStatusEnabled, TenantId: f.tenantA.Id, AffCode: "rc"}
	require.NoError(t, f.db.Create(user).Error)
	order := createAndConsumePaidTopUp(t, f, user, "refund-consumed-100", 10000, 50000000)
	_, err := RefundPaidTopUpOrder(PaidTopUpRefundRequest{TenantID: user.TenantId, TradeNo: order.TradeNo})
	require.True(t, errors.Is(err, ErrTopUpNothingToRefund))
	var storedOrder TopUp
	require.NoError(t, f.db.First(&storedOrder, order.Id).Error)
	require.Zero(t, storedOrder.RefundedMinor)
	require.EqualValues(t, 10000, storedOrder.NetCollectedMinor)
}

func TestAccountDeletionRefundsPaidAndWritesOffUnpaidSeparately(t *testing.T) {
	f := setupAccountIsolation(t)
	user := &User{Username: "refund-mixed", Password: "offlineQA", Status: common.UserStatusEnabled, TenantId: f.tenantA.Id, AffCode: "rm"}
	require.NoError(t, f.db.Create(user).Error)
	order := createAndConsumePaidTopUp(t, f, user, "refund-mixed-100", 10000, 30000000)
	_, err := CreditWalletWithLotTx(f.db, CreditWalletLotRequest{
		TenantId: user.TenantId, UserId: user.Id, SourceType: WalletLotSourceManualCompensation,
		SourceKey: "comp:mixed", RefType: "comp", RefId: 99, IssuedQuota: 5000,
	})
	require.NoError(t, err)

	caller := deletionCallerFor(user, true)
	request, err := RequestAccountDeletion(caller)
	require.NoError(t, err)
	require.NoError(t, finalizeDeletion(t, request.Id, caller))

	var storedUser User
	require.NoError(t, f.db.Unscoped().First(&storedUser, user.Id).Error)
	require.True(t, storedUser.DeletedAt.Valid)
	require.Zero(t, storedUser.Quota)
	var storedOrder TopUp
	require.NoError(t, f.db.First(&storedOrder, order.Id).Error)
	require.EqualValues(t, 4000, storedOrder.RefundedMinor)
	require.EqualValues(t, 6000, storedOrder.NetCollectedMinor)
	var writeoffSum int64
	require.NoError(t, f.db.Model(&AccountDeletionWriteoff{}).Where("user_id = ?", user.Id).Select("coalesce(sum(quota),0)").Scan(&writeoffSum).Error)
	require.EqualValues(t, 5000, writeoffSum)
}
