package model

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func insertAlipayTopUpForTest(t *testing.T, tradeNo string, userID int, amount int64, money float64, provider string) {
	t.Helper()
	topUp := &TopUp{
		UserId:          userID,
		Amount:          amount,
		Money:           money,
		TradeNo:         tradeNo,
		PaymentMethod:   PaymentMethodAlipay,
		PaymentProvider: provider,
		Status:          common.TopUpStatusPending,
		CreateTime:      time.Now().Unix(),
	}
	require.NoError(t, DB.Create(topUp).Error)
}

func setAlipayTopUpCreateTimeForTest(t *testing.T, tradeNo string, createTime int64) {
	t.Helper()
	require.NoError(t, DB.Model(&TopUp{}).Where("trade_no = ?", tradeNo).
		Update("create_time", createTime).Error)
}

func TestRechargeAlipaySuccessAndIdempotent(t *testing.T) {
	truncateTables(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	insertUserForPaymentGuardTest(t, 201, 0)
	insertAlipayTopUpForTest(t, "alipay-success", 201, 2, 7.30, PaymentProviderAlipay)

	alreadyDone, late, err := RechargeAlipay("alipay-success", "7.30", "127.0.0.1")
	require.NoError(t, err)
	assert.False(t, alreadyDone)
	assert.False(t, late)
	assert.Equal(t, common.TopUpStatusSuccess, getTopUpStatusForPaymentGuardTest(t, "alipay-success"))
	assert.Positive(t, GetTopUpByTradeNo("alipay-success").CompleteTime)

	expectedQuota, err := common.WalletQuotaFromDecimalStrict(
		decimal.NewFromInt(2).Mul(decimal.NewFromFloat(common.QuotaPerUnit)),
	)
	require.NoError(t, err)
	assert.Equal(t, expectedQuota, getUserQuotaForPaymentGuardTest(t, 201))

	// Duplicate callback must not credit twice.
	alreadyDone, late, err = RechargeAlipay("alipay-success", "7.30", "127.0.0.1")
	require.NoError(t, err)
	assert.True(t, alreadyDone)
	assert.False(t, late)
	assert.Equal(t, expectedQuota, getUserQuotaForPaymentGuardTest(t, 201))
}

func TestRechargeAlipayRejectsMismatchedAmount(t *testing.T) {
	truncateTables(t)
	insertUserForPaymentGuardTest(t, 202, 0)
	insertAlipayTopUpForTest(t, "alipay-amount", 202, 2, 7.30, PaymentProviderAlipay)

	for _, paid := range []string{"7.31", "0.01", "abc", ""} {
		alreadyDone, late, err := RechargeAlipay("alipay-amount", paid, "127.0.0.1")
		require.ErrorIs(t, err, ErrTopUpAmountMismatch, "paid=%q", paid)
		assert.False(t, alreadyDone)
		assert.False(t, late)
	}
	assert.Equal(t, common.TopUpStatusPending, getTopUpStatusForPaymentGuardTest(t, "alipay-amount"))
	assert.Equal(t, 0, getUserQuotaForPaymentGuardTest(t, 202))
}

func TestRechargeAlipayRejectsProviderMismatchAndInvalidStatus(t *testing.T) {
	truncateTables(t)
	insertUserForPaymentGuardTest(t, 203, 0)
	insertAlipayTopUpForTest(t, "alipay-provider", 203, 2, 7.30, PaymentProviderStripe)

	_, _, err := RechargeAlipay("alipay-provider", "7.30", "127.0.0.1")
	require.ErrorIs(t, err, ErrPaymentMethodMismatch)
	assert.Equal(t, common.TopUpStatusPending, getTopUpStatusForPaymentGuardTest(t, "alipay-provider"))
	assert.Equal(t, 0, getUserQuotaForPaymentGuardTest(t, 203))

	insertAlipayTopUpForTest(t, "alipay-failed", 203, 2, 7.30, PaymentProviderAlipay)
	require.NoError(t, DB.Model(&TopUp{}).Where("trade_no = ?", "alipay-failed").
		Update("status", common.TopUpStatusFailed).Error)
	_, _, err = RechargeAlipay("alipay-failed", "7.30", "127.0.0.1")
	require.ErrorIs(t, err, ErrTopUpStatusInvalid)
	assert.Equal(t, 0, getUserQuotaForPaymentGuardTest(t, 203))
}

func TestRechargeAlipayLatePaymentWithinGraceCredits(t *testing.T) {
	truncateTables(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	oldGrace := setting.AlipayLatePaymentGraceHours
	setting.AlipayLatePaymentGraceHours = 24
	t.Cleanup(func() {
		common.QuotaPerUnit = oldQuotaPerUnit
		setting.AlipayLatePaymentGraceHours = oldGrace
	})

	insertUserForPaymentGuardTest(t, 204, 0)
	insertAlipayTopUpForTest(t, "alipay-late-ok", 204, 2, 7.30, PaymentProviderAlipay)
	require.NoError(t, UpdatePendingTopUpStatus("alipay-late-ok", PaymentProviderAlipay, common.TopUpStatusExpired))

	alreadyDone, late, err := RechargeAlipay("alipay-late-ok", "7.30", "127.0.0.1")
	require.NoError(t, err)
	assert.False(t, alreadyDone)
	assert.True(t, late)
	assert.Equal(t, common.TopUpStatusSuccess, getTopUpStatusForPaymentGuardTest(t, "alipay-late-ok"))

	expectedQuota, err := common.WalletQuotaFromDecimalStrict(
		decimal.NewFromInt(2).Mul(decimal.NewFromFloat(common.QuotaPerUnit)),
	)
	require.NoError(t, err)
	assert.Equal(t, expectedQuota, getUserQuotaForPaymentGuardTest(t, 204))

	// Duplicate late settlement must not credit twice.
	alreadyDone, late, err = RechargeAlipay("alipay-late-ok", "7.30", "127.0.0.1")
	require.NoError(t, err)
	assert.True(t, alreadyDone)
	assert.False(t, late)
	assert.Equal(t, expectedQuota, getUserQuotaForPaymentGuardTest(t, 204))
}

func TestRechargeAlipayLatePaymentOutsideGraceRejected(t *testing.T) {
	truncateTables(t)
	oldGrace := setting.AlipayLatePaymentGraceHours
	setting.AlipayLatePaymentGraceHours = 24
	t.Cleanup(func() { setting.AlipayLatePaymentGraceHours = oldGrace })

	insertUserForPaymentGuardTest(t, 205, 0)
	insertAlipayTopUpForTest(t, "alipay-late-old", 205, 2, 7.30, PaymentProviderAlipay)
	require.NoError(t, UpdatePendingTopUpStatus("alipay-late-old", PaymentProviderAlipay, common.TopUpStatusExpired))
	setAlipayTopUpCreateTimeForTest(t, "alipay-late-old", time.Now().Add(-25*time.Hour).Unix())

	alreadyDone, late, err := RechargeAlipay("alipay-late-old", "7.30", "127.0.0.1")
	require.ErrorIs(t, err, ErrTopUpLatePaymentRejected)
	assert.False(t, alreadyDone)
	assert.False(t, late)
	assert.Equal(t, common.TopUpStatusExpired, getTopUpStatusForPaymentGuardTest(t, "alipay-late-old"))
	assert.Equal(t, 0, getUserQuotaForPaymentGuardTest(t, 205))

	// Grace=0 disables late auto-credit entirely.
	setting.AlipayLatePaymentGraceHours = 0
	insertAlipayTopUpForTest(t, "alipay-late-disabled", 205, 2, 7.30, PaymentProviderAlipay)
	require.NoError(t, UpdatePendingTopUpStatus("alipay-late-disabled", PaymentProviderAlipay, common.TopUpStatusExpired))
	_, _, err = RechargeAlipay("alipay-late-disabled", "7.30", "127.0.0.1")
	require.ErrorIs(t, err, ErrTopUpLatePaymentRejected)
	assert.Equal(t, common.TopUpStatusExpired, getTopUpStatusForPaymentGuardTest(t, "alipay-late-disabled"))
	assert.Equal(t, 0, getUserQuotaForPaymentGuardTest(t, 205))
}

func TestManualCompleteTopUpAllowsExpiredAlipayOrder(t *testing.T) {
	truncateTables(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	insertUserForPaymentGuardTest(t, 206, 0)
	insertAlipayTopUpForTest(t, "alipay-manual-expired", 206, 2, 7.30, PaymentProviderAlipay)
	require.NoError(t, UpdatePendingTopUpStatus("alipay-manual-expired", PaymentProviderAlipay, common.TopUpStatusExpired))

	require.NoError(t, ManualCompleteTopUp("alipay-manual-expired", "127.0.0.1"))
	assert.Equal(t, common.TopUpStatusSuccess, getTopUpStatusForPaymentGuardTest(t, "alipay-manual-expired"))
	expectedQuota, err := common.WalletQuotaFromDecimalStrict(
		decimal.NewFromInt(2).Mul(decimal.NewFromFloat(common.QuotaPerUnit)),
	)
	require.NoError(t, err)
	assert.Equal(t, expectedQuota, getUserQuotaForPaymentGuardTest(t, 206))

	// Completing again stays idempotent.
	require.NoError(t, ManualCompleteTopUp("alipay-manual-expired", "127.0.0.1"))
	assert.Equal(t, expectedQuota, getUserQuotaForPaymentGuardTest(t, 206))

	// Expired non-Alipay orders remain rejected.
	insertAlipayTopUpForTest(t, "stripe-manual-expired", 206, 2, 7.30, PaymentProviderStripe)
	require.NoError(t, UpdatePendingTopUpStatus("stripe-manual-expired", PaymentProviderStripe, common.TopUpStatusExpired))
	require.Error(t, ManualCompleteTopUp("stripe-manual-expired", "127.0.0.1"))
}
