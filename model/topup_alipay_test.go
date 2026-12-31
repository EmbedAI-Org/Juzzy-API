package model

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting"
	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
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

type legacyTopUpForReconcileIndexTest struct {
	Id              int
	UserId          int `gorm:"index"`
	Amount          int64
	Money           float64
	TradeNo         string `gorm:"unique;type:varchar(255);index"`
	PaymentMethod   string `gorm:"type:varchar(50)"`
	PaymentProvider string `gorm:"type:varchar(50);default:''"`
	CreateTime      int64
	CompleteTime    int64
	Status          string
	PayURL          string `gorm:"type:varchar(512);default:''"`
}

func TestTopUpReconcileIndexDatabaseMatrix(t *testing.T) {
	const indexName = "idx_top_ups_provider_status_create"
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var driver gorm.Dialector
			switch dialect {
			case "sqlite":
				driver = sqlite.Open(":memory:")
			case "mysql":
				dsn := os.Getenv("TEST_MYSQL_DSN")
				if dsn == "" {
					t.Skip("TEST_MYSQL_DSN is not configured")
				}
				driver = mysql.Open(dsn)
			case "postgres":
				dsn := os.Getenv("TEST_POSTGRES_DSN")
				if dsn == "" {
					t.Skip("TEST_POSTGRES_DSN is not configured")
				}
				driver = postgres.Open(dsn)
			}
			tablePrefix := fmt.Sprintf("topup_reconcile_idx_%d_", time.Now().UnixNano())
			db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: tablePrefix}})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)
			t.Cleanup(func() { assert.NoError(t, sqlDB.Close()) })
			tableName := tablePrefix + "top_ups"

			for _, upgrade := range []bool{false, true} {
				t.Run(fmt.Sprintf("upgrade=%v", upgrade), func(t *testing.T) {
					migrator := db.Migrator()
					t.Cleanup(func() {
						assert.NoError(t, migrator.DropTable(&TopUp{}))
					})
					var originalIndexes []gorm.Index
					if upgrade {
						require.NoError(t, db.Table(tableName).AutoMigrate(&legacyTopUpForReconcileIndexTest{}))
						row := legacyTopUpForReconcileIndexTest{
							UserId: 1, Amount: 2, Money: 7.30, TradeNo: "legacy-trade-no",
							PaymentMethod: PaymentMethodAlipay, PaymentProvider: PaymentProviderAlipay,
							CreateTime: 100, Status: common.TopUpStatusPending,
							PayURL: "https://legacy.example.com/pay",
						}
						require.NoError(t, db.Table(tableName).Create(&row).Error)
						originalIndexes, err = migrator.GetIndexes(tableName)
						require.NoError(t, err)
					}
					for range 2 {
						require.NoError(t, db.AutoMigrate(&TopUp{}))
					}

					require.True(t, migrator.HasIndex(&TopUp{}, indexName))
					for _, column := range []string{
						"refund_status", "refund_reject_reason", "refund_apply_time", "refund_time",
						"provider_trade_no", "pay_money_fen", "pay_url", "refund_no", "refund_fail_reason",
					} {
						require.True(t, migrator.HasColumn(&TopUp{}, column), "missing column %s", column)
					}
					longPayURL := "https://pay.example.com/gateway.do?biz_content=" + strings.Repeat("x", 700)
					longPayTopUp := &TopUp{
						UserId: 1, Amount: 2, Money: 7.30,
						TradeNo:       fmt.Sprintf("long-pay-url-%v", upgrade),
						PaymentMethod: PaymentMethodAlipay, PaymentProvider: PaymentProviderAlipay,
						CreateTime: 100, Status: common.TopUpStatusPending, PayURL: longPayURL,
					}
					require.NoError(t, db.Create(longPayTopUp).Error)
					var storedLongPay TopUp
					require.NoError(t, db.Where("trade_no = ?", longPayTopUp.TradeNo).First(&storedLongPay).Error)
					assert.Equal(t, longPayURL, storedLongPay.PayURL)
					assert.Greater(t, len(storedLongPay.PayURL), 512)
					var columns []string
					if dialect == "postgres" {
						require.NoError(t, db.Raw(`
SELECT attribute.attname
FROM pg_catalog.pg_index AS index_meta
CROSS JOIN LATERAL unnest(index_meta.indkey) WITH ORDINALITY AS index_column(attnum, ordinal_position)
JOIN pg_catalog.pg_attribute AS attribute
  ON attribute.attrelid = index_meta.indrelid AND attribute.attnum = index_column.attnum
WHERE index_meta.indexrelid = to_regclass(?)
ORDER BY index_column.ordinal_position
`, indexName).Scan(&columns).Error)
					} else {
						indexes, err := migrator.GetIndexes(&TopUp{})
						require.NoError(t, err)
						for _, index := range indexes {
							if index.Name() == indexName {
								columns = index.Columns()
								break
							}
						}
					}
					assert.Equal(t, []string{"payment_provider", "status", "create_time"}, columns)

					if upgrade {
						indexes, err := migrator.GetIndexes(tableName)
						require.NoError(t, err)
						byName := make(map[string]gorm.Index, len(indexes))
						for _, index := range indexes {
							byName[index.Name()] = index
						}
						for _, original := range originalIndexes {
							preserved, ok := byName[original.Name()]
							require.True(t, ok, "existing index %s must remain", original.Name())
							assert.Equal(t, original.Columns(), preserved.Columns(), original.Name())
							originalUnique, originalKnown := original.Unique()
							preservedUnique, preservedKnown := preserved.Unique()
							assert.Equal(t, originalKnown, preservedKnown, original.Name())
							assert.Equal(t, originalUnique, preservedUnique, original.Name())
						}
						var row TopUp
						require.NoError(t, db.Where("trade_no = ?", "legacy-trade-no").First(&row).Error)
						assert.Equal(t, PaymentProviderAlipay, row.PaymentProvider)
						assert.Equal(t, common.TopUpStatusPending, row.Status)
						assert.Equal(t, int64(100), row.CreateTime)
						assert.Empty(t, row.RefundStatus)
						assert.Empty(t, row.RefundRejectReason)
						assert.Zero(t, row.RefundApplyTime)
						assert.Zero(t, row.RefundTime)
						assert.Empty(t, row.ProviderTradeNo)
						assert.Zero(t, row.PayMoneyFen)
						assert.Equal(t, "https://legacy.example.com/pay", row.PayURL)
						assert.Empty(t, row.RefundNo)
						assert.Empty(t, row.RefundFailReason)

						duplicate := row
						duplicate.Id = 0
						assert.Error(t, db.Create(&duplicate).Error)
					}
				})
			}
		})
	}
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

func insertWechatTopUpForTest(t *testing.T, tradeNo string, userID int, amount int64, money float64, payMoneyFen int64, status string) *TopUp {
	t.Helper()
	topUp := &TopUp{
		UserId:          userID,
		Amount:          amount,
		Money:           money,
		PayMoneyFen:     payMoneyFen,
		TradeNo:         tradeNo,
		PaymentMethod:   PaymentMethodWechat,
		PaymentProvider: PaymentProviderWechat,
		Status:          status,
		CreateTime:      common.GetTimestamp(),
	}
	require.NoError(t, DB.Create(topUp).Error)
	return topUp
}

func insertWechatPaymentGuardUser(t *testing.T, id int, quota int) *User {
	t.Helper()
	user := &User{
		Id:       id,
		Username: fmt.Sprintf("wechat_payment_guard_user_%d", id),
		Email:    fmt.Sprintf("wechat_payment_guard_%d@example.com", id),
		Status:   common.UserStatusEnabled,
		Quota:    quota,
		AffCode:  fmt.Sprintf("wechat-payment-aff-%d", id),
	}
	require.NoError(t, DB.Create(user).Error)
	return user
}

func TestRechargeWechatSuccessIdempotentAndLatePayment(t *testing.T) {
	truncateTables(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	oldGrace := setting.WechatLatePaymentGraceHours
	common.QuotaPerUnit = 500000
	setting.WechatLatePaymentGraceHours = 24
	t.Cleanup(func() {
		common.QuotaPerUnit = oldQuotaPerUnit
		setting.WechatLatePaymentGraceHours = oldGrace
	})

	insertWechatPaymentGuardUser(t, 1201, 0)
	insertWechatTopUpForTest(t, "wechat-success", 1201, 2, 7.30, 730, common.TopUpStatusPending)

	alreadyDone, late, err := RechargeWechat("wechat-success", "4200000001", 730, "CNY", "127.0.0.1")
	require.NoError(t, err)
	assert.False(t, alreadyDone)
	assert.False(t, late)
	topUp := GetTopUpByTradeNo("wechat-success")
	require.NotNil(t, topUp)
	assert.Equal(t, common.TopUpStatusSuccess, topUp.Status)
	assert.Equal(t, "4200000001", topUp.ProviderTradeNo)
	assert.Positive(t, topUp.CompleteTime)
	assert.Equal(t, 1000000, getUserQuotaForPaymentGuardTest(t, 1201))

	alreadyDone, _, err = RechargeWechat("wechat-success", "4200000001", 730, "CNY", "127.0.0.1")
	require.NoError(t, err)
	assert.True(t, alreadyDone)
	assert.Equal(t, 1000000, getUserQuotaForPaymentGuardTest(t, 1201))

	_, _, err = RechargeWechat("wechat-success", "4200000002", 730, "CNY", "127.0.0.1")
	require.ErrorIs(t, err, ErrTopUpTransactionMismatch)
	_, _, err = RechargeWechat("wechat-success", "4200000001", 729, "CNY", "127.0.0.1")
	require.ErrorIs(t, err, ErrTopUpAmountMismatch)
	_, _, err = RechargeWechat("wechat-success", "4200000001", 730, "USD", "127.0.0.1")
	require.ErrorIs(t, err, ErrTopUpAmountMismatch)
	assert.Equal(t, 1000000, getUserQuotaForPaymentGuardTest(t, 1201))

	insertWechatPaymentGuardUser(t, 1202, 0)
	insertWechatTopUpForTest(t, "wechat-late", 1202, 1, 7.30, 730, common.TopUpStatusPending)
	require.NoError(t, UpdatePendingTopUpStatus("wechat-late", PaymentProviderWechat, common.TopUpStatusExpired))
	alreadyDone, late, err = RechargeWechat("wechat-late", "4200000003", 730, "CNY", "127.0.0.1")
	require.NoError(t, err)
	assert.False(t, alreadyDone)
	assert.True(t, late)
	assert.Equal(t, 500000, getUserQuotaForPaymentGuardTest(t, 1202))

	insertWechatPaymentGuardUser(t, 1203, 0)
	insertWechatTopUpForTest(t, "wechat-late-old", 1203, 1, 7.30, 730, common.TopUpStatusPending)
	require.NoError(t, UpdatePendingTopUpStatus("wechat-late-old", PaymentProviderWechat, common.TopUpStatusExpired))
	require.NoError(t, DB.Model(&TopUp{}).Where("trade_no = ?", "wechat-late-old").
		Update("create_time", time.Now().Add(-25*time.Hour).Unix()).Error)
	_, _, err = RechargeWechat("wechat-late-old", "4200000004", 730, "CNY", "127.0.0.1")
	require.ErrorIs(t, err, ErrTopUpLatePaymentRejected)
	assert.Equal(t, 0, getUserQuotaForPaymentGuardTest(t, 1203))
}

func TestManualCompleteWechatTopUpVerifiesOrderStateAndSavesTransaction(t *testing.T) {
	truncateTables(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 1
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	insertWechatPaymentGuardUser(t, 1211, 0)
	insertWechatTopUpForTest(t, "wechat-manual", 1211, 10, 10, 1000, common.TopUpStatusExpired)
	require.NoError(t, ManualCompleteWechatTopUp("wechat-manual", "wx-tx-manual", "127.0.0.1"))
	topUp := GetTopUpByTradeNo("wechat-manual")
	assert.Equal(t, common.TopUpStatusSuccess, topUp.Status)
	assert.Equal(t, "wx-tx-manual", topUp.ProviderTradeNo)
	assert.Equal(t, 10, getUserQuotaForPaymentGuardTest(t, 1211))
	require.NoError(t, ManualCompleteWechatTopUp("wechat-manual", "wx-tx-manual", "127.0.0.1"))
	assert.Equal(t, 10, getUserQuotaForPaymentGuardTest(t, 1211))
	require.ErrorIs(t, ManualCompleteWechatTopUp("wechat-manual", "wx-tx-other", "127.0.0.1"), ErrTopUpTransactionMismatch)
}

func TestRechargeWechatConcurrentIdempotent(t *testing.T) {
	truncateTables(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	insertWechatPaymentGuardUser(t, 1221, 0)
	insertWechatTopUpForTest(t, "wechat-concurrent", 1221, 2, 7.30, 730, common.TopUpStatusPending)

	type result struct {
		alreadyDone bool
		err         error
	}
	results := make(chan result, 4)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			alreadyDone, _, err := RechargeWechat("wechat-concurrent", "4200000009", 730, "CNY", "127.0.0.1")
			results <- result{alreadyDone: alreadyDone, err: err}
		})
	}
	wg.Wait()
	close(results)
	falseCount := 0
	for res := range results {
		require.NoError(t, res.err)
		if !res.alreadyDone {
			falseCount++
		}
	}
	assert.Equal(t, 1, falseCount)
	assert.Equal(t, 1000000, getUserQuotaForPaymentGuardTest(t, 1221))
	assert.Equal(t, common.TopUpStatusSuccess, GetTopUpByTradeNo("wechat-concurrent").Status)
}

func TestClosedAlipayLatePaymentWithinGraceCreditsOnce(t *testing.T) {
	truncateTables(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	oldGrace := setting.AlipayLatePaymentGraceHours
	common.QuotaPerUnit = 1
	setting.AlipayLatePaymentGraceHours = 24
	t.Cleanup(func() {
		common.QuotaPerUnit = oldQuotaPerUnit
		setting.AlipayLatePaymentGraceHours = oldGrace
	})

	insertUserForPaymentGuardTest(t, 207, 0)
	insertAlipayTopUpForTest(t, "alipay-closed-late", 207, 2, 7.30, PaymentProviderAlipay)
	require.NoError(t, UpdatePendingTopUpStatus("alipay-closed-late", PaymentProviderAlipay, common.TopUpStatusClosed))

	alreadyDone, late, err := RechargeAlipay("alipay-closed-late", "7.30", "127.0.0.1")
	require.NoError(t, err)
	assert.False(t, alreadyDone)
	assert.True(t, late)
	assert.Equal(t, common.TopUpStatusSuccess, getTopUpStatusForPaymentGuardTest(t, "alipay-closed-late"))
	assert.Equal(t, 2, getUserQuotaForPaymentGuardTest(t, 207))

	// 重复收到成功支付结果保持幂等，不重复入账。
	alreadyDone, late, err = RechargeAlipay("alipay-closed-late", "7.30", "127.0.0.1")
	require.NoError(t, err)
	assert.True(t, alreadyDone)
	assert.False(t, late)
	assert.Equal(t, common.TopUpStatusSuccess, getTopUpStatusForPaymentGuardTest(t, "alipay-closed-late"))
	assert.Equal(t, 2, getUserQuotaForPaymentGuardTest(t, 207))
}

func TestClosedTopUpRejectsLatePaymentOutsideGraceAndOtherOperations(t *testing.T) {
	truncateTables(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	oldGrace := setting.AlipayLatePaymentGraceHours
	common.QuotaPerUnit = 1
	setting.AlipayLatePaymentGraceHours = 24
	t.Cleanup(func() {
		common.QuotaPerUnit = oldQuotaPerUnit
		setting.AlipayLatePaymentGraceHours = oldGrace
	})

	// 管理员补单与退款申请仍拒绝 closed 订单，额度不变。
	insertWechatPaymentGuardUser(t, 208, 0)
	insertAlipayTopUpForTest(t, "alipay-closed-ops", 208, 2, 7.30, PaymentProviderAlipay)
	require.NoError(t, UpdatePendingTopUpStatus("alipay-closed-ops", PaymentProviderAlipay, common.TopUpStatusClosed))
	require.Error(t, ManualCompleteTopUp("alipay-closed-ops", "127.0.0.1"))
	_, _, err := ApplyTopUpRefund(208, "alipay-closed-ops")
	require.Error(t, err)
	assert.Equal(t, common.TopUpStatusClosed, getTopUpStatusForPaymentGuardTest(t, "alipay-closed-ops"))
	assert.Equal(t, 0, getUserQuotaForPaymentGuardTest(t, 208))

	// 超出宽限期后 closed 支付宝订单仍拒绝迟到入账并保持 closed。
	insertWechatPaymentGuardUser(t, 209, 0)
	insertAlipayTopUpForTest(t, "alipay-closed-old", 209, 2, 7.30, PaymentProviderAlipay)
	require.NoError(t, UpdatePendingTopUpStatus("alipay-closed-old", PaymentProviderAlipay, common.TopUpStatusClosed))
	setAlipayTopUpCreateTimeForTest(t, "alipay-closed-old", time.Now().Add(-25*time.Hour).Unix())
	alreadyDone, late, err := RechargeAlipay("alipay-closed-old", "7.30", "127.0.0.1")
	require.ErrorIs(t, err, ErrTopUpLatePaymentRejected)
	assert.False(t, alreadyDone)
	assert.False(t, late)
	assert.Equal(t, common.TopUpStatusClosed, getTopUpStatusForPaymentGuardTest(t, "alipay-closed-old"))
	assert.Equal(t, 0, getUserQuotaForPaymentGuardTest(t, 209))

	// grace=0 时同样拒绝并保持 closed。
	setting.AlipayLatePaymentGraceHours = 0
	insertWechatPaymentGuardUser(t, 210, 0)
	insertAlipayTopUpForTest(t, "alipay-closed-disabled", 210, 2, 7.30, PaymentProviderAlipay)
	require.NoError(t, UpdatePendingTopUpStatus("alipay-closed-disabled", PaymentProviderAlipay, common.TopUpStatusClosed))
	_, _, err = RechargeAlipay("alipay-closed-disabled", "7.30", "127.0.0.1")
	require.ErrorIs(t, err, ErrTopUpLatePaymentRejected)
	assert.Equal(t, common.TopUpStatusClosed, getTopUpStatusForPaymentGuardTest(t, "alipay-closed-disabled"))
	assert.Equal(t, 0, getUserQuotaForPaymentGuardTest(t, 210))

	// 微信 closed 订单仍被 RechargeAlipay/RechargeWechat 拒绝，且不支持补单/退款。
	insertWechatPaymentGuardUser(t, 1207, 0)
	insertWechatTopUpForTest(t, "wechat-closed", 1207, 2, 7.30, 730, common.TopUpStatusPending)
	require.NoError(t, UpdatePendingTopUpStatus("wechat-closed", PaymentProviderWechat, common.TopUpStatusClosed))
	_, _, err = RechargeAlipay("wechat-closed", "7.30", "127.0.0.1")
	require.ErrorIs(t, err, ErrPaymentMethodMismatch)
	_, _, err = RechargeWechat("wechat-closed", "4200000999", 730, "CNY", "127.0.0.1")
	require.ErrorIs(t, err, ErrTopUpStatusInvalid)
	require.Error(t, ManualCompleteWechatTopUp("wechat-closed", "4200000999", "127.0.0.1"))
	_, _, err = ApplyTopUpRefund(1207, "wechat-closed")
	require.Error(t, err)
	assert.Equal(t, common.TopUpStatusClosed, getTopUpStatusForPaymentGuardTest(t, "wechat-closed"))
	assert.Equal(t, 0, getUserQuotaForPaymentGuardTest(t, 1207))

	// 对账查询不会选出 closed 订单。
	now := time.Now().Unix()
	pendingAlipay, err := GetPendingAlipayTopUpsBefore(now+60, 0, 100)
	require.NoError(t, err)
	assert.Empty(t, pendingAlipay)
	pendingWechat, err := GetPendingWechatTopUpsBefore(now+60, 0, 100)
	require.NoError(t, err)
	assert.Empty(t, pendingWechat)
	expiredAlipay, err := GetExpiredAlipayTopUpsForLateCheck(now-3600, now+3600, 0, 100)
	require.NoError(t, err)
	assert.Empty(t, expiredAlipay)
	expiredWechat, err := GetExpiredWechatTopUpsForLateCheck(now-3600, now+3600, 0, 100)
	require.NoError(t, err)
	assert.Empty(t, expiredWechat)
}
