package model

import (
	"fmt"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func insertUserForPaymentGuardTest(t *testing.T, id int, quota int64) *User {
	t.Helper()
	user := &User{
		Id:       id,
		TenantId: platformTenantId.Load(),
		Username: fmt.Sprintf("payment_guard_user_%d", id),
		Status:   common.UserStatusEnabled,
		Quota:    quota,
	}
	require.NoError(t, DB.Create(user).Error)
	return user
}

func insertTopUpForPaymentGuardTest(t *testing.T, tradeNo string, userID int, paymentProvider string) *TopUp {
	t.Helper()
	topUp := &TopUp{
		TenantId:        platformTenantId.Load(),
		UserId:          userID,
		Amount:          2,
		Money:           2.00,
		TradeNo:         tradeNo,
		OrderType:       PaymentOrderTypeTopUp,
		PaidMinor:       200,
		QuotaPerUnit:    common.QuotaPerUnit,
		QuotaToCredit:   2 * common.QuotaPerUnit,
		PaymentMethod:   "alipay",
		PaymentProvider: paymentProvider,
		Status:          common.TopUpStatusPending,
		CreateTime:      time.Now().Unix(),
	}
	require.NoError(t, topUp.Insert())
	return topUp
}

func getTopUpStatusForPaymentGuardTest(t *testing.T, tradeNo string) string {
	t.Helper()
	topUp := GetTopUpByTradeNo(tradeNo)
	require.NotNil(t, topUp)
	return topUp.Status
}

func getUserQuotaForPaymentGuardTest(t *testing.T, userID int) int64 {
	t.Helper()
	var user User
	require.NoError(t, DB.Select("quota").Where("id = ?", userID).First(&user).Error)
	return user.Quota
}

func TestUpdatePendingTopUpStatus_RejectsMismatchedPaymentProvider(t *testing.T) {
	testCases := []struct {
		name                    string
		tradeNo                 string
		storedPaymentProvider   string
		expectedPaymentProvider string
		targetStatus            string
	}{
		{
			name:                    "pending expire",
			tradeNo:                 "topup-expire-guard",
			storedPaymentProvider:   PaymentProviderWaffo,
			expectedPaymentProvider: PaymentProviderEpay,
			targetStatus:            common.TopUpStatusExpired,
		},
		{
			name:                    "failed",
			tradeNo:                 "topup-failed-guard",
			storedPaymentProvider:   PaymentProviderWaffoPancake,
			expectedPaymentProvider: PaymentProviderWaffo,
			targetStatus:            common.TopUpStatusFailed,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			truncateTables(t)
			insertUserForPaymentGuardTest(t, 150, 0)
			insertTopUpForPaymentGuardTest(t, tc.tradeNo, 150, tc.storedPaymentProvider)

			err := UpdatePendingTopUpStatus(tc.tradeNo, tc.expectedPaymentProvider, tc.targetStatus)
			require.ErrorIs(t, err, ErrPaymentMethodMismatch)
			assert.EqualValues(t, common.TopUpStatusPending, getTopUpStatusForPaymentGuardTest(t, tc.tradeNo))
		})
	}
}

func TestRechargeEpayCreditsQuotaExactlyOnce(t *testing.T) {
	truncateTables(t)

	user := insertUserForPaymentGuardTest(t, 501, 0)
	order := insertTopUpForPaymentGuardTest(t, "EPAYTESTONCE", user.Id, PaymentProviderEpay)

	alreadyDone, err := RechargeEpay(order.TradeNo, "alipay", "127.0.0.1", order.PaidMinor)
	require.NoError(t, err)
	assert.False(t, alreadyDone)
	assert.EqualValues(t, 2*500000, getUserQuotaForPaymentGuardTest(t, user.Id))

	reloaded := GetTopUpByTradeNo(order.TradeNo)
	require.NotNil(t, reloaded)
	assert.EqualValues(t, common.TopUpStatusSuccess, reloaded.Status)
	assert.NotZero(t, reloaded.CompleteTime)

	alreadyDone, err = RechargeEpay(order.TradeNo, "alipay", "127.0.0.1", order.PaidMinor)
	require.NoError(t, err)
	assert.True(t, alreadyDone)
	assert.EqualValues(t, 2*500000, getUserQuotaForPaymentGuardTest(t, user.Id))

	var lotCount int64
	require.NoError(t, DB.Model(&WalletFundingLot{}).Where("user_id = ?", user.Id).Count(&lotCount).Error)
	assert.EqualValues(t, 1, lotCount)
}

func TestRechargeEpayConvertsCNYMinorExactly(t *testing.T) {
	truncateTables(t)

	user := insertUserForPaymentGuardTest(t, 507, 0)
	order100 := insertTopUpForPaymentGuardTest(t, "EPAYTEST100", user.Id, PaymentProviderEpay)
	order100.PaidMinor = 10000
	order100.QuotaToCredit = 50_000_000
	require.NoError(t, DB.Save(order100).Error)

	_, err := RechargeEpay(order100.TradeNo, "alipay", "127.0.0.1", 10000)
	require.NoError(t, err)
	assert.EqualValues(t, 50_000_000, getUserQuotaForPaymentGuardTest(t, user.Id))

	orderCent := insertTopUpForPaymentGuardTest(t, "EPAYTESTCENT", user.Id, PaymentProviderEpay)
	orderCent.PaidMinor = 1
	orderCent.QuotaToCredit = 5000
	require.NoError(t, DB.Save(orderCent).Error)

	_, err = RechargeEpay(orderCent.TradeNo, "alipay", "127.0.0.1", 1)
	require.NoError(t, err)
	assert.EqualValues(t, 50_005_000, getUserQuotaForPaymentGuardTest(t, user.Id))
}

func TestRechargeEpayRepaysDebtBeforeWalletCredit(t *testing.T) {
	truncateTables(t)

	user := insertUserForPaymentGuardTest(t, 508, 0)
	// Outstanding debt of 5 CNY (2,500,000 quota).
	require.NoError(t, CreateWalletDebtReceivableTx(DB, &WalletDebtReceivable{
		TenantId:       user.TenantId,
		UserId:         user.Id,
		PrincipalQuota: 5 * common.QuotaPerUnit,
		Status:         WalletDebtStatusOpen,
	}))

	order := insertTopUpForPaymentGuardTest(t, "EPAYTESTDEBT", user.Id, PaymentProviderEpay)
	order.PaidMinor = 10000
	order.QuotaToCredit = 50_000_000
	require.NoError(t, DB.Save(order).Error)

	_, err := RechargeEpay(order.TradeNo, "alipay", "127.0.0.1", 10000)
	require.NoError(t, err)
	// 100 - 5 = 95 CNY credited to wallet.
	assert.EqualValues(t, 95*common.QuotaPerUnit, getUserQuotaForPaymentGuardTest(t, user.Id))

	var receivable WalletDebtReceivable
	require.NoError(t, DB.Where("user_id = ?", user.Id).First(&receivable).Error)
	assert.EqualValues(t, WalletDebtStatusRepaid, receivable.Status)
	assert.Zero(t, receivable.RemainingQuota)

	var summary WalletSummary
	summaryPtr, err := GetWalletSummary(user.TenantId, user.Id)
	require.NoError(t, err)
	summary = *summaryPtr
	assert.EqualValues(t, 0, summary.OutstandingDebtQuota)
	assert.EqualValues(t, 95*common.QuotaPerUnit, summary.CustomerPaidQuota)
}

func TestRechargeEpayKeepsRedisAndDatabaseCreditInSync(t *testing.T) {
	truncateTables(t)
	useUserCacheMiniRedis(t)

	user := insertUserForPaymentGuardTest(t, 502, 7)
	require.NoError(t, DB.Create(&WalletFundingLot{
		TenantId:                user.TenantId,
		UserId:                  user.Id,
		SourceType:              WalletLotSourceManualCompensation,
		SourceKey:               "test-redis-sync-7",
		IssuedQuota:             7,
		RemainingQuota:          7,
		CommissionableRemaining: 0,
		NetCollectedMinor:       0,
		Status:                  WalletLotStatusActive,
		Version:                 1,
	}).Error)
	require.NoError(t, populateUserCache(*user))
	order := insertTopUpForPaymentGuardTest(t, "EPAYTESTREDISSYNC", user.Id, PaymentProviderEpay)

	alreadyDone, err := RechargeEpay(order.TradeNo, "alipay", "127.0.0.1", order.PaidMinor)
	require.NoError(t, err)
	assert.False(t, alreadyDone)
	assert.EqualValues(t, 1_000_007, getUserQuotaForPaymentGuardTest(t, user.Id))
	cached, err := cacheGetUserBase(user.Id)
	require.NoError(t, err)
	assert.EqualValues(t, 1_000_007, cached.Quota)

	alreadyDone, err = RechargeEpay(order.TradeNo, "alipay", "127.0.0.1", order.PaidMinor)
	require.NoError(t, err)
	assert.True(t, alreadyDone)
	cached, err = cacheGetUserBase(user.Id)
	require.NoError(t, err)
	assert.EqualValues(t, 1_000_007, cached.Quota)
}

func TestRechargeEpayUpdatesPaymentMethodToActual(t *testing.T) {
	truncateTables(t)

	user := insertUserForPaymentGuardTest(t, 503, 0)
	order := insertTopUpForPaymentGuardTest(t, "EPAYTESTMETHOD", user.Id, PaymentProviderEpay)

	alreadyDone, err := RechargeEpay(order.TradeNo, "wxpay", "127.0.0.1", order.PaidMinor)
	require.NoError(t, err)
	assert.False(t, alreadyDone)

	reloaded := GetTopUpByTradeNo(order.TradeNo)
	require.NotNil(t, reloaded)
	assert.EqualValues(t, "wxpay", reloaded.PaymentMethod)
	assert.EqualValues(t, 2*500000, getUserQuotaForPaymentGuardTest(t, user.Id))
}

func TestRechargeEpayRejectsForeignAndNonPendingOrders(t *testing.T) {
	truncateTables(t)

	user := insertUserForPaymentGuardTest(t, 504, 7)

	t.Run("order from another payment provider", func(t *testing.T) {
		order := insertTopUpForPaymentGuardTest(t, "EPAYTESTSTRIPE", user.Id, PaymentProviderWaffo)
		_, err := RechargeEpay(order.TradeNo, "alipay", "127.0.0.1", order.PaidMinor)
		assert.ErrorIs(t, err, ErrPaymentMethodMismatch)
		assert.EqualValues(t, 7, getUserQuotaForPaymentGuardTest(t, user.Id))
	})

	t.Run("order that is not pending", func(t *testing.T) {
		order := insertTopUpForPaymentGuardTest(t, "EPAYTESTEXPIRED", user.Id, PaymentProviderEpay)
		require.NoError(t, DB.Model(order).Update("status", common.TopUpStatusExpired).Error)
		_, err := RechargeEpay(order.TradeNo, "alipay", "127.0.0.1", order.PaidMinor)
		assert.ErrorIs(t, err, ErrTopUpStatusInvalid)
		assert.EqualValues(t, 7, getUserQuotaForPaymentGuardTest(t, user.Id))
	})

	t.Run("missing order", func(t *testing.T) {
		_, err := RechargeEpay("EPAYTESTMISSING", "alipay", "127.0.0.1", 200)
		assert.ErrorIs(t, err, ErrPaymentOrderKeyNotFound)
	})
}

func TestRechargeEpayRejectsAmountMismatch(t *testing.T) {
	truncateTables(t)

	user := insertUserForPaymentGuardTest(t, 509, 0)
	order := insertTopUpForPaymentGuardTest(t, "EPAYTESTMISMATCH", user.Id, PaymentProviderEpay)

	_, err := RechargeEpay(order.TradeNo, "alipay", "127.0.0.1", order.PaidMinor-1)
	require.ErrorIs(t, err, ErrPaymentAmountMismatch)
	assert.EqualValues(t, 0, getUserQuotaForPaymentGuardTest(t, user.Id))
	assert.EqualValues(t, common.TopUpStatusPending, getTopUpStatusForPaymentGuardTest(t, order.TradeNo))
}

func TestRechargeEpayRejectsQuotaOverflowBeforeCompletingOrder(t *testing.T) {
	truncateTables(t)

	user := insertUserForPaymentGuardTest(t, 505, 3)
	order := insertTopUpForPaymentGuardTest(t, "EPAYTESTOVERFLOW", user.Id, PaymentProviderEpay)
	require.NoError(t, DB.Model(order).Update("quota_to_credit", common.MaxWalletQuota+1).Error)

	_, err := RechargeEpay(order.TradeNo, "alipay", "127.0.0.1", order.PaidMinor)
	require.Error(t, err)
	assert.EqualValues(t, 3, getUserQuotaForPaymentGuardTest(t, user.Id))
	assert.EqualValues(t, common.TopUpStatusPending, getTopUpStatusForPaymentGuardTest(t, order.TradeNo))
}

func TestRechargeEpayEnforcesFinalWalletQuotaLimit(t *testing.T) {
	testCases := []struct {
		name         string
		currentQuota int64
		wantErr      bool
		wantQuota    int64
		wantStatus   string
	}{
		{
			name:         "allows exact highest representable wallet balance",
			currentQuota: common.MaxWalletQuota - 1_000_000,
			wantQuota:    common.MaxWalletQuota,
			wantStatus:   common.TopUpStatusSuccess,
		},
		{
			name:         "rejects balance above wallet quota domain",
			currentQuota: common.MaxWalletQuota - 999_999,
			wantErr:      true,
			wantQuota:    common.MaxWalletQuota - 999_999,
			wantStatus:   common.TopUpStatusPending,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			truncateTables(t)
			user := insertUserForPaymentGuardTest(t, 506, tc.currentQuota)
			require.NoError(t, DB.Create(&WalletFundingLot{
				TenantId:                user.TenantId,
				UserId:                  user.Id,
				SourceType:              WalletLotSourceManualCompensation,
				SourceKey:               fmt.Sprintf("test-wallet-limit-%d", tc.currentQuota),
				IssuedQuota:             tc.currentQuota,
				RemainingQuota:          tc.currentQuota,
				CommissionableRemaining: 0,
				NetCollectedMinor:       0,
				Status:                  WalletLotStatusActive,
				Version:                 1,
			}).Error)
			order := insertTopUpForPaymentGuardTest(t, "EPAYTESTWALLETLIMIT", user.Id, PaymentProviderEpay)

			_, err := RechargeEpay(order.TradeNo, "alipay", "127.0.0.1", order.PaidMinor)
			if tc.wantErr {
				require.ErrorIs(t, err, ErrTopUpQuotaLimitExceeded)
			} else {
				require.NoError(t, err)
			}
			assert.EqualValues(t, tc.wantQuota, getUserQuotaForPaymentGuardTest(t, user.Id))
			assert.EqualValues(t, tc.wantStatus, getTopUpStatusForPaymentGuardTest(t, order.TradeNo))
		})
	}
}

func TestPaymentOrderKeyUniquePerOrderType(t *testing.T) {
	truncateTables(t)

	tenantID := platformTenantId.Load()
	key := &PaymentOrderKey{TenantId: tenantID, OrderType: PaymentOrderTypeTopUp, TradeNo: "SAME-TEXT", OrderTable: PaymentOrderTableTopUp, OrderId: 1}
	require.NoError(t, CreatePaymentOrderKeyTx(DB, key))

	dup := &PaymentOrderKey{TenantId: tenantID, OrderType: PaymentOrderTypeTopUp, TradeNo: "SAME-TEXT", OrderTable: PaymentOrderTableTopUp, OrderId: 2}
	require.ErrorIs(t, CreatePaymentOrderKeyTx(DB, dup), ErrPaymentOrderKeyExists)

	otherType := &PaymentOrderKey{TenantId: tenantID, OrderType: PaymentOrderTypeMerchantPrepaid, TradeNo: "SAME-TEXT", OrderTable: PaymentOrderTableMerchantPrepaid, OrderId: 3}
	require.NoError(t, CreatePaymentOrderKeyTx(DB, otherType))

	found, err := FindPaymentOrderKey(PaymentOrderTypeMerchantPrepaid, "SAME-TEXT")
	require.NoError(t, err)
	assert.EqualValues(t, 3, found.OrderId)
}
