package model

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func insertAlipayRefundTestUser(t *testing.T, id int, quota int, username string, email string) *User {
	t.Helper()
	user := &User{
		Id:       id,
		Username: username,
		Email:    email,
		AffCode:  fmt.Sprintf("refund-aff-%d", id),
		Status:   common.UserStatusEnabled,
		Quota:    quota,
	}
	require.NoError(t, DB.Create(user).Error)
	return user
}

func insertAlipayRefundTopUp(t *testing.T, tradeNo string, userID int, amount int64, money float64, refundStatus string, refundRejectReason string) *TopUp {
	t.Helper()
	topUp := &TopUp{
		UserId:             userID,
		Amount:             amount,
		Money:              money,
		TradeNo:            tradeNo,
		PaymentMethod:      PaymentMethodAlipay,
		PaymentProvider:    PaymentProviderAlipay,
		Status:             common.TopUpStatusSuccess,
		CompleteTime:       common.GetTimestamp(),
		RefundStatus:       refundStatus,
		RefundRejectReason: refundRejectReason,
	}
	require.NoError(t, DB.Create(topUp).Error)
	return topUp
}

func assertMessageKey(t *testing.T, err error, key string) *common.Message {
	t.Helper()
	var message *common.Message
	require.True(t, errors.As(err, &message), "expected *common.Message, got %v", err)
	assert.Equal(t, key, message.Key)
	return message
}

func TestAlipayRefundQuota(t *testing.T) {
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	topUp := &TopUp{Amount: 2}
	quota, err := CalculateAlipayTopUpRefundQuota(topUp)
	require.NoError(t, err)
	assert.Equal(t, 1000000, quota)

	_, err = CalculateAlipayTopUpRefundQuota(&TopUp{})
	require.ErrorIs(t, err, ErrInvalidTopUpQuota)
}

func TestApplyAlipayTopUpRefundValidationAndReapply(t *testing.T) {
	truncateTables(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 1
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	user := insertAlipayRefundTestUser(t, 501, 50, "refund_user_501", "user501@example.com")
	insertAlipayRefundTestUser(t, 502, 50, "refund_user_502", "user502@example.com")
	topUp := insertAlipayRefundTopUp(t, "refund-apply", 501, 50, 50, "", "")

	_, _, err := ApplyAlipayTopUpRefund(502, topUp.TradeNo)
	assertMessageKey(t, err, "Top-up order does not exist")

	insertTopUpForPaymentGuardTest(t, "refund-pending-order", 501, PaymentProviderAlipay)
	_, _, err = ApplyAlipayTopUpRefund(501, "refund-pending-order")
	assertMessageKey(t, err, "Only successfully paid orders can be refunded")

	stripeOrder := insertAlipayRefundTopUp(t, "refund-stripe", 501, 50, 50, "", "")
	require.NoError(t, DB.Model(&TopUp{}).Where("id = ?", stripeOrder.Id).Update("payment_provider", PaymentProviderStripe).Error)
	_, _, err = ApplyAlipayTopUpRefund(501, stripeOrder.TradeNo)
	assertMessageKey(t, err, "Only Alipay direct top-up orders support refunds")

	updated, refundQuota, err := ApplyAlipayTopUpRefund(501, topUp.TradeNo)
	require.NoError(t, err)
	assert.Equal(t, 50, refundQuota)
	assert.Equal(t, RefundStatusPending, updated.RefundStatus)
	assert.NotZero(t, updated.RefundApplyTime)
	assert.Empty(t, updated.RefundRejectReason)
	reloaded := GetTopUpByTradeNo(topUp.TradeNo)
	require.NotNil(t, reloaded)
	assert.Equal(t, RefundStatusPending, reloaded.RefundStatus)

	_, _, err = ApplyAlipayTopUpRefund(501, topUp.TradeNo)
	assertMessageKey(t, err, "Refund request is already in progress")

	_, err = RejectAlipayTopUpRefund(topUp.TradeNo, "   ")
	assertMessageKey(t, err, "Rejection reason is required")
	_, err = RejectAlipayTopUpRefund(topUp.TradeNo, strings.Repeat("a", 256))
	assertMessageKey(t, err, "Rejection reason cannot exceed 255 characters")

	rejected, err := RejectAlipayTopUpRefund(topUp.TradeNo, " 不符合条件 ")
	require.NoError(t, err)
	assert.Equal(t, RefundStatusRejected, rejected.RefundStatus)
	assert.Equal(t, "不符合条件", rejected.RefundRejectReason)

	require.NoError(t, DB.Model(&TopUp{}).Where("id = ?", topUp.Id).Update("refund_apply_time", 123).Error)
	reapplied, _, err := ApplyAlipayTopUpRefund(501, topUp.TradeNo)
	require.NoError(t, err)
	assert.Equal(t, RefundStatusPending, reapplied.RefundStatus)
	assert.Empty(t, reapplied.RefundRejectReason)
	assert.Greater(t, reapplied.RefundApplyTime, int64(123))

	require.NoError(t, DB.Model(&TopUp{}).Where("id = ?", topUp.Id).Update("refund_status", RefundStatusRefunded).Error)
	_, _, err = ApplyAlipayTopUpRefund(501, topUp.TradeNo)
	assert.ErrorIs(t, err, ErrTopUpRefundAlreadyRefunded)

	require.NoError(t, DB.Model(&TopUp{}).Where("id = ?", topUp.Id).Update("refund_status", "").Error)
	require.NoError(t, DB.Model(&User{}).Where("id = ?", user.Id).Update("quota", 49).Error)
	_, _, err = ApplyAlipayTopUpRefund(501, topUp.TradeNo)
	message := assertMessageKey(t, err, "Insufficient balance. Current balance: {{current_balance}}, required quota: {{required_quota}}")
	assert.Contains(t, message.Params, "current_balance")
	assert.Contains(t, message.Params, "required_quota")
	assert.Equal(t, "", GetTopUpByTradeNo(topUp.TradeNo).RefundStatus)
}

func TestStartAlipayTopUpRefundBalanceForceAndRestore(t *testing.T) {
	truncateTables(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 1
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	user := insertAlipayRefundTestUser(t, 511, 49, "refund_user_511", "user511@example.com")
	insertAlipayRefundTopUp(t, "refund-start-low", 511, 50, 50, RefundStatusPending, "")

	_, err := StartAlipayTopUpRefund("refund-start-low", false)
	message := assertMessageKey(t, err, "Insufficient balance. Current balance: {{current_balance}}, required quota: {{required_quota}}")
	assert.Contains(t, message.Params, "current_balance")
	assert.Contains(t, message.Params, "required_quota")
	assert.Equal(t, 49, getUserQuotaForPaymentGuardTest(t, 511))
	assert.Equal(t, RefundStatusPending, GetTopUpByTradeNo("refund-start-low").RefundStatus)

	require.NoError(t, DB.Model(&User{}).Where("id = ?", user.Id).Update("quota", 50).Error)
	start, err := StartAlipayTopUpRefund("refund-start-low", false)
	require.NoError(t, err)
	assert.Equal(t, 50, start.RefundQuota)
	assert.Equal(t, 50, start.UserQuotaBefore)
	assert.Equal(t, 0, start.UserQuotaAfter)
	assert.Equal(t, 0, getUserQuotaForPaymentGuardTest(t, 511))
	assert.Equal(t, RefundStatusRefunding, GetTopUpByTradeNo("refund-start-low").RefundStatus)

	_, err = StartAlipayTopUpRefund("refund-start-low", false)
	assert.ErrorIs(t, err, ErrTopUpRefundRefunding)

	restoredTopUp, restoredQuota, err := RestoreAlipayTopUpRefund("refund-start-low")
	require.NoError(t, err)
	assert.Equal(t, 50, restoredQuota)
	assert.Equal(t, RefundStatusPending, restoredTopUp.RefundStatus)
	assert.Equal(t, 50, getUserQuotaForPaymentGuardTest(t, 511))
	_, restoredQuota, err = RestoreAlipayTopUpRefund("refund-start-low")
	require.NoError(t, err)
	assert.Zero(t, restoredQuota)
	assert.Equal(t, 50, getUserQuotaForPaymentGuardTest(t, 511))

	start, err = StartAlipayTopUpRefund("refund-start-low", false)
	require.NoError(t, err)
	assert.Equal(t, 0, start.UserQuotaAfter)
	marked, changed, err := MarkAlipayTopUpRefunded("refund-start-low")
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Equal(t, RefundStatusRefunded, marked.RefundStatus)
	assert.NotZero(t, marked.RefundTime)
	_, changed, err = MarkAlipayTopUpRefunded("refund-start-low")
	require.NoError(t, err)
	assert.False(t, changed)
	assert.Equal(t, 0, getUserQuotaForPaymentGuardTest(t, 511))

	insertAlipayRefundTestUser(t, 512, 10, "refund_user_512", "user512@example.com")
	insertAlipayRefundTopUp(t, "refund-start-force", 512, 50, 50, RefundStatusPending, "")
	start, err = StartAlipayTopUpRefund("refund-start-force", true)
	require.NoError(t, err)
	assert.Equal(t, -40, start.UserQuotaAfter)
	assert.Equal(t, -40, getUserQuotaForPaymentGuardTest(t, 512))

	insertAlipayRefundTestUser(t, 513, -common.MaxWalletQuota, "refund_user_513", "user513@example.com")
	insertAlipayRefundTopUp(t, "refund-start-overflow", 513, 50, 50, RefundStatusPending, "")
	_, err = StartAlipayTopUpRefund("refund-start-overflow", true)
	assert.ErrorIs(t, err, ErrWalletQuotaLimitExceeded)
	assert.Equal(t, -common.MaxWalletQuota, getUserQuotaForPaymentGuardTest(t, 513))
	assert.Equal(t, RefundStatusPending, GetTopUpByTradeNo("refund-start-overflow").RefundStatus)
}

func TestAlipayRefundRequestQueries(t *testing.T) {
	truncateTables(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 1
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	insertAlipayRefundTestUser(t, 521, 500, "refund_alice", "alice@example.com")
	insertAlipayRefundTestUser(t, 522, 300, "refund_bob", "bob@example.com")

	insertAlipayRefundTopUp(t, "refund-list-pending", 521, 20, 20, RefundStatusPending, "")
	insertAlipayRefundTopUp(t, "refund-list-refunding", 522, 30, 30, RefundStatusRefunding, "")
	insertAlipayRefundTopUp(t, "refund-list-rejected", 522, 40, 40, RefundStatusRejected, "duplicate")
	insertAlipayRefundTopUp(t, "refund-list-none", 521, 50, 50, "", "")

	page := &common.PageInfo{Page: 1, PageSize: 10}
	rows, total, err := GetAlipayTopUpRefundRequests("", "", page)
	require.NoError(t, err)
	assert.EqualValues(t, 3, total)
	require.Len(t, rows, 3)
	assert.Equal(t, "refund-list-pending", rows[0].TradeNo, "pending rows should come first")
	assert.Equal(t, RefundStatusPending, rows[0].RefundStatus)
	assert.Equal(t, "refund_alice", rows[0].Username)
	assert.Equal(t, "alice@example.com", rows[0].Email)
	assert.Equal(t, 500, rows[0].UserQuota)

	rows, total, err = GetAlipayTopUpRefundRequests("refund_bob", RefundStatusRejected, page)
	require.NoError(t, err)
	assert.EqualValues(t, 1, total)
	require.Len(t, rows, 1)
	assert.Equal(t, "refund-list-rejected", rows[0].TradeNo)
	assert.Equal(t, "duplicate", rows[0].RefundRejectReason)

	rows, total, err = GetAlipayTopUpRefundRequests("bob@example.com", "", page)
	require.NoError(t, err)
	assert.EqualValues(t, 2, total)
	assert.Len(t, rows, 2)

	_, _, err = GetAlipayTopUpRefundRequests("", "invalid", page)
	require.Error(t, err)

	count, err := GetAlipayTopUpRefundPendingCount()
	require.NoError(t, err)
	assert.EqualValues(t, 1, count)
}

func TestTopUpHistoryRefundFilter(t *testing.T) {
	truncateTables(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 1
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	now := common.GetTimestamp()
	user := insertAlipayRefundTestUser(t, 702, 1000, "history_order_user", "history_order@example.com")
	insertAlipayRefundTestUser(t, 703, 1000, "history_other_user", "history_other@example.com")

	createOrder := func(tradeNo string, userID int, provider string, method string, refundStatus string, createTime int64) {
		t.Helper()
		order := &TopUp{
			UserId:          userID,
			Amount:          10,
			Money:           10,
			TradeNo:         tradeNo,
			PaymentMethod:   method,
			PaymentProvider: provider,
			CreateTime:      createTime,
			CompleteTime:    createTime,
			Status:          common.TopUpStatusSuccess,
			RefundStatus:    refundStatus,
		}
		require.NoError(t, DB.Create(order).Error)
	}

	createOrder("order-plain", user.Id, PaymentProviderAlipay, PaymentMethodAlipay, "", now-100)
	createOrder("order-pending", user.Id, PaymentProviderAlipay, PaymentMethodAlipay, RefundStatusPending, now-100)
	createOrder("order-refunding", user.Id, PaymentProviderAlipay, PaymentMethodAlipay, RefundStatusRefunding, now-100)
	createOrder("order-refunded", user.Id, PaymentProviderAlipay, PaymentMethodAlipay, RefundStatusRefunded, now-100)
	createOrder("order-rejected", user.Id, PaymentProviderAlipay, PaymentMethodAlipay, RefundStatusRejected, now-100)
	createOrder("order-old", user.Id, PaymentProviderAlipay, PaymentMethodAlipay, RefundStatusRefunded, now-31*24*3600)
	createOrder("order-old-refundable", user.Id, PaymentProviderAlipay, PaymentMethodAlipay, "", now-40*24*3600)
	createOrder("order-old-stripe", user.Id, PaymentProviderStripe, PaymentMethodStripe, RefundStatusRefunded, now-31*24*3600)
	createOrder("order-other", 703, PaymentProviderAlipay, PaymentMethodAlipay, RefundStatusRefunded, now-100)

	page := &common.PageInfo{Page: 1, PageSize: 20}
	rows, total, err := GetUserTopUps(user.Id, page)
	require.NoError(t, err)
	assert.EqualValues(t, 7, total)
	assert.Equal(t, []string{
		"order-old-refundable", "order-old", "order-rejected", "order-refunded", "order-refunding", "order-pending", "order-plain",
	}, topUpTradeNos(rows))
	assert.NotContains(t, topUpTradeNos(rows), "order-old-stripe")

	refundRows, refundTotal, err := GetUserTopUps(user.Id, page, "any")
	require.NoError(t, err)
	assert.EqualValues(t, 5, refundTotal)
	assert.Equal(t, []string{
		"order-old", "order-rejected", "order-refunded", "order-refunding", "order-pending",
	}, topUpTradeNos(refundRows))
	assert.NotContains(t, topUpTradeNos(refundRows), "order-old-stripe")

	secondPage := &common.PageInfo{Page: 2, PageSize: 2}
	pagedRows, pagedTotal, err := GetUserTopUps(user.Id, secondPage, "any")
	require.NoError(t, err)
	assert.EqualValues(t, 5, pagedTotal)
	assert.Equal(t, []string{"order-refunded", "order-refunding"}, topUpTradeNos(pagedRows))

	searched, searchedTotal, err := SearchUserTopUps(user.Id, "order-old", page, "any")
	require.NoError(t, err)
	assert.EqualValues(t, 1, searchedTotal)
	assert.Equal(t, []string{"order-old"}, topUpTradeNos(searched))

	plainSearched, plainTotal, err := SearchUserTopUps(user.Id, "order-plain", page, "any")
	require.NoError(t, err)
	assert.EqualValues(t, 0, plainTotal)
	assert.Empty(t, plainSearched)

	oldRefundable, oldTotal, err := SearchUserTopUps(user.Id, "order-old-refundable", page)
	require.NoError(t, err)
	assert.EqualValues(t, 1, oldTotal)
	assert.Equal(t, []string{"order-old-refundable"}, topUpTradeNos(oldRefundable))

	_, refundQuota, err := ApplyAlipayTopUpRefund(user.Id, "order-old-refundable")
	require.NoError(t, err)
	assert.Equal(t, 10, refundQuota)
	assert.Equal(t, RefundStatusPending, GetTopUpByTradeNo("order-old-refundable").RefundStatus)
	refundRows, refundTotal, err = GetUserTopUps(user.Id, page, "any")
	require.NoError(t, err)
	assert.EqualValues(t, 6, refundTotal)
	assert.Equal(t, []string{
		"order-old-refundable", "order-old", "order-rejected", "order-refunded", "order-refunding", "order-pending",
	}, topUpTradeNos(refundRows))

	allRows, allTotal, err := GetAllTopUps(page)
	require.NoError(t, err)
	assert.EqualValues(t, 9, allTotal)
	require.Len(t, allRows, 9)
	for i := 1; i < len(allRows); i++ {
		assert.Greater(t, allRows[i-1].Id, allRows[i].Id)
	}

	searchAllRows, searchAllTotal, err := SearchAllTopUps("order-pending", page)
	require.NoError(t, err)
	assert.EqualValues(t, 1, searchAllTotal)
	assert.Equal(t, []string{"order-pending"}, topUpTradeNos(searchAllRows))
}

func topUpTradeNos(rows []*TopUp) []string {
	tradeNos := make([]string, len(rows))
	for i := range rows {
		tradeNos[i] = rows[i].TradeNo
	}
	return tradeNos
}

func TestRefundQuotaCacheDeltaSupportsNegativeBalance(t *testing.T) {
	truncateTables(t)
	useUserCacheMiniRedis(t)

	user := User{
		Username:    "refund-cache-negative",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		AuthVersion: 1,
		Quota:       100,
	}
	require.NoError(t, DB.Create(&user).Error)
	require.NoError(t, populateUserCache(user))

	syncUserQuotaCacheDelta(user.Id, -150, "test refund")
	cached, err := GetUserCache(user.Id)
	require.NoError(t, err)
	assert.Equal(t, -50, cached.Quota)
}

func insertWechatRefundTestTopUp(t *testing.T, tradeNo string, userID int, amount int64, money float64, payMoneyFen int64, refundStatus string) *TopUp {
	t.Helper()
	topUp := &TopUp{
		UserId:          userID,
		Amount:          amount,
		Money:           money,
		PayMoneyFen:     payMoneyFen,
		TradeNo:         tradeNo,
		PaymentMethod:   PaymentMethodWechat,
		PaymentProvider: PaymentProviderWechat,
		Status:          common.TopUpStatusSuccess,
		CompleteTime:    common.GetTimestamp(),
		CreateTime:      common.GetTimestamp(),
		RefundStatus:    refundStatus,
	}
	require.NoError(t, DB.Create(topUp).Error)
	return topUp
}

func TestWechatRefundStateMachineFailureAbnormalAndReapply(t *testing.T) {
	truncateTables(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 1
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	insertAlipayRefundTestUser(t, 531, 100, "wechat_refund_user", "wechat_refund@example.com")
	insertWechatRefundTestTopUp(t, "wechat-refund-order", 531, 50, 50, 5000, "")

	updated, refundQuota, err := ApplyTopUpRefund(531, "wechat-refund-order")
	require.NoError(t, err)
	assert.Equal(t, 50, refundQuota)
	assert.Equal(t, RefundStatusPending, updated.RefundStatus)

	start, err := StartTopUpRefund("wechat-refund-order", false)
	require.NoError(t, err)
	assert.Equal(t, RefundStatusRefunding, start.TopUp.RefundStatus)
	assert.Equal(t, 50, start.UserQuotaAfter)
	assert.NotEmpty(t, start.RefundNo)
	assert.LessOrEqual(t, len(start.RefundNo), 64)
	assert.Regexp(t, `^WXR[0-9A-Za-z]+$`, start.RefundNo)
	firstRefundNo := start.RefundNo
	assert.Equal(t, 50, getUserQuotaForPaymentGuardTest(t, 531))

	abnormal, changed, err := RecordWechatTopUpRefundAbnormal("wechat-refund-order", firstRefundNo, "ABNORMAL: test")
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Equal(t, RefundStatusRefunding, abnormal.RefundStatus)
	assert.Equal(t, "ABNORMAL: test", abnormal.RefundFailReason)
	assert.Equal(t, 50, getUserQuotaForPaymentGuardTest(t, 531))
	_, changed, err = RecordWechatTopUpRefundAbnormal("wechat-refund-order", firstRefundNo, "ABNORMAL: test")
	require.NoError(t, err)
	assert.False(t, changed)

	_, _, _, err = FailWechatTopUpRefund("wechat-refund-order", "wrong-refund-no", "CLOSED: test")
	require.ErrorIs(t, err, ErrTopUpRefundNoMismatch)
	assert.Equal(t, RefundStatusRefunding, GetTopUpByTradeNo("wechat-refund-order").RefundStatus)

	failed, restored, changed, err := FailWechatTopUpRefund("wechat-refund-order", firstRefundNo, "CLOSED: test")
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Equal(t, 50, restored)
	assert.Equal(t, RefundStatusRejected, failed.RefundStatus)
	assert.Equal(t, "CLOSED: test", failed.RefundFailReason)
	assert.Equal(t, 100, getUserQuotaForPaymentGuardTest(t, 531))
	_, restored, changed, err = FailWechatTopUpRefund("wechat-refund-order", firstRefundNo, "CLOSED: test")
	require.NoError(t, err)
	assert.False(t, changed)
	assert.Zero(t, restored)
	assert.Equal(t, 100, getUserQuotaForPaymentGuardTest(t, 531))

	reapplied, _, err := ApplyTopUpRefund(531, "wechat-refund-order")
	require.NoError(t, err)
	assert.Equal(t, RefundStatusPending, reapplied.RefundStatus)
	assert.Empty(t, reapplied.RefundFailReason)
	assert.Empty(t, reapplied.RefundNo)

	secondStart, err := StartTopUpRefund("wechat-refund-order", false)
	require.NoError(t, err)
	assert.NotEqual(t, firstRefundNo, secondStart.RefundNo)
	assert.Equal(t, RefundStatusRefunding, secondStart.TopUp.RefundStatus)
	assert.Equal(t, 50, getUserQuotaForPaymentGuardTest(t, 531))

	_, _, err = MarkTopUpRefundedWithRefundNo("wechat-refund-order", firstRefundNo)
	require.ErrorIs(t, err, ErrTopUpRefundNoMismatch)
	marked, changed, err := MarkTopUpRefundedWithRefundNo("wechat-refund-order", secondStart.RefundNo)
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Equal(t, RefundStatusRefunded, marked.RefundStatus)
	assert.NotZero(t, marked.RefundTime)
	_, changed, err = MarkTopUpRefundedWithRefundNo("wechat-refund-order", secondStart.RefundNo)
	require.NoError(t, err)
	assert.False(t, changed)
	assert.Equal(t, 50, getUserQuotaForPaymentGuardTest(t, 531))
}

func TestTopUpRefundRequestsIncludeBothProviders(t *testing.T) {
	truncateTables(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 1
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	insertAlipayRefundTestUser(t, 541, 100, "both_alipay", "both_alipay@example.com")
	insertAlipayRefundTestUser(t, 542, 100, "both_wechat", "both_wechat@example.com")
	insertAlipayRefundTopUp(t, "refund-mixed-alipay", 541, 20, 20, RefundStatusPending, "")
	insertWechatRefundTestTopUp(t, "refund-mixed-wechat", 542, 30, 30, 3000, RefundStatusPending)
	insertWechatRefundTestTopUp(t, "refund-mixed-wechat-refunding", 542, 40, 40, 4000, RefundStatusRefunding)

	page := &common.PageInfo{Page: 1, PageSize: 10}
	rows, total, err := GetAlipayTopUpRefundRequests("", "", page)
	require.NoError(t, err)
	assert.EqualValues(t, 3, total)
	require.Len(t, rows, 3)
	seen := map[string]bool{}
	for _, row := range rows {
		seen[row.TradeNo] = true
	}
	assert.True(t, seen["refund-mixed-alipay"])
	assert.True(t, seen["refund-mixed-wechat"])
	assert.True(t, seen["refund-mixed-wechat-refunding"])

	rows, total, err = GetTopUpRefundRequests("both_wechat", "", page)
	require.NoError(t, err)
	assert.EqualValues(t, 2, total)
	require.Len(t, rows, 2)

	count, err := GetAlipayTopUpRefundPendingCount()
	require.NoError(t, err)
	assert.EqualValues(t, 2, count)
}

func TestUserTopUpHistoryIncludesOldWechatSuccessOnly(t *testing.T) {
	truncateTables(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 1
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	oldTime := time.Now().Add(-40 * 24 * time.Hour).Unix()
	insertAlipayRefundTestUser(t, 711, 100, "wechat_history_user", "wechat_history@example.com")
	create := func(tradeNo, provider, status string) {
		t.Helper()
		require.NoError(t, DB.Create(&TopUp{
			UserId: 711, Amount: 10, Money: 10, TradeNo: tradeNo,
			PaymentMethod: provider, PaymentProvider: provider,
			CreateTime: oldTime, CompleteTime: oldTime, Status: status,
		}).Error)
	}
	create("old-wechat-success", PaymentProviderWechat, common.TopUpStatusSuccess)
	create("old-wechat-pending", PaymentProviderWechat, common.TopUpStatusPending)
	create("old-wechat-expired", PaymentProviderWechat, common.TopUpStatusExpired)
	create("old-alipay-success", PaymentProviderAlipay, common.TopUpStatusSuccess)

	page := &common.PageInfo{Page: 1, PageSize: 10}
	rows, total, err := GetUserTopUps(711, page)
	require.NoError(t, err)
	assert.EqualValues(t, 2, total)
	assert.Equal(t, []string{"old-alipay-success", "old-wechat-success"}, topUpTradeNos(rows))
	searched, searchedTotal, err := SearchUserTopUps(711, "old-wechat-success", page)
	require.NoError(t, err)
	assert.EqualValues(t, 1, searchedTotal)
	assert.Equal(t, []string{"old-wechat-success"}, topUpTradeNos(searched))
}

func TestWechatRefundFailureConcurrentRestoresQuotaOnce(t *testing.T) {
	truncateTables(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 1
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	insertAlipayRefundTestUser(t, 551, 100, "wechat_conc_user", "wechat_conc@example.com")
	insertWechatRefundTestTopUp(t, "wechat-refund-concurrent", 551, 50, 50, 5000, "")
	_, _, err := ApplyTopUpRefund(551, "wechat-refund-concurrent")
	require.NoError(t, err)
	start, err := StartTopUpRefund("wechat-refund-concurrent", false)
	require.NoError(t, err)
	assert.Equal(t, 50, getUserQuotaForPaymentGuardTest(t, 551))

	type result struct {
		restored int
		changed  bool
		err      error
	}
	results := make(chan result, 4)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			_, restored, changed, failErr := FailWechatTopUpRefund("wechat-refund-concurrent", start.RefundNo, "CLOSED: concurrent")
			results <- result{restored: restored, changed: changed, err: failErr}
		})
	}
	wg.Wait()
	close(results)
	restoredTotal, changedCount := 0, 0
	for res := range results {
		require.NoError(t, res.err)
		restoredTotal += res.restored
		if res.changed {
			changedCount++
		}
	}
	assert.Equal(t, 50, restoredTotal)
	assert.Equal(t, 1, changedCount)
	assert.Equal(t, 100, getUserQuotaForPaymentGuardTest(t, 551))
	assert.Equal(t, RefundStatusRejected, GetTopUpByTradeNo("wechat-refund-concurrent").RefundStatus)
}
