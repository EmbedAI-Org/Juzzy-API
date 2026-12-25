package model

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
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

func TestRechargeAlipaySuccessAndIdempotent(t *testing.T) {
	truncateTables(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	insertUserForPaymentGuardTest(t, 201, 0)
	insertAlipayTopUpForTest(t, "alipay-success", 201, 2, 7.30, PaymentProviderAlipay)

	alreadyDone, err := RechargeAlipay("alipay-success", "7.30", "127.0.0.1")
	require.NoError(t, err)
	assert.False(t, alreadyDone)
	assert.Equal(t, common.TopUpStatusSuccess, getTopUpStatusForPaymentGuardTest(t, "alipay-success"))
	assert.Positive(t, GetTopUpByTradeNo("alipay-success").CompleteTime)

	expectedQuota, err := common.WalletQuotaFromDecimalStrict(
		decimal.NewFromInt(2).Mul(decimal.NewFromFloat(common.QuotaPerUnit)),
	)
	require.NoError(t, err)
	assert.Equal(t, expectedQuota, getUserQuotaForPaymentGuardTest(t, 201))

	// Duplicate callback must not credit twice.
	alreadyDone, err = RechargeAlipay("alipay-success", "7.30", "127.0.0.1")
	require.NoError(t, err)
	assert.True(t, alreadyDone)
	assert.Equal(t, expectedQuota, getUserQuotaForPaymentGuardTest(t, 201))
}

func TestRechargeAlipayRejectsMismatchedAmount(t *testing.T) {
	truncateTables(t)
	insertUserForPaymentGuardTest(t, 202, 0)
	insertAlipayTopUpForTest(t, "alipay-amount", 202, 2, 7.30, PaymentProviderAlipay)

	for _, paid := range []string{"7.31", "0.01", "abc", ""} {
		alreadyDone, err := RechargeAlipay("alipay-amount", paid, "127.0.0.1")
		require.ErrorIs(t, err, ErrTopUpAmountMismatch, "paid=%q", paid)
		assert.False(t, alreadyDone)
	}
	assert.Equal(t, common.TopUpStatusPending, getTopUpStatusForPaymentGuardTest(t, "alipay-amount"))
	assert.Equal(t, 0, getUserQuotaForPaymentGuardTest(t, 202))
}

func TestRechargeAlipayRejectsProviderMismatchAndInvalidStatus(t *testing.T) {
	truncateTables(t)
	insertUserForPaymentGuardTest(t, 203, 0)
	insertAlipayTopUpForTest(t, "alipay-provider", 203, 2, 7.30, PaymentProviderStripe)

	_, err := RechargeAlipay("alipay-provider", "7.30", "127.0.0.1")
	require.ErrorIs(t, err, ErrPaymentMethodMismatch)
	assert.Equal(t, common.TopUpStatusPending, getTopUpStatusForPaymentGuardTest(t, "alipay-provider"))
	assert.Equal(t, 0, getUserQuotaForPaymentGuardTest(t, 203))

	insertAlipayTopUpForTest(t, "alipay-expired", 203, 2, 7.30, PaymentProviderAlipay)
	require.NoError(t, UpdatePendingTopUpStatus("alipay-expired", PaymentProviderAlipay, common.TopUpStatusExpired))

	_, err = RechargeAlipay("alipay-expired", "7.30", "127.0.0.1")
	require.ErrorIs(t, err, ErrTopUpStatusInvalid)
	assert.Equal(t, common.TopUpStatusExpired, getTopUpStatusForPaymentGuardTest(t, "alipay-expired"))
	assert.Equal(t, 0, getUserQuotaForPaymentGuardTest(t, 203))
}
