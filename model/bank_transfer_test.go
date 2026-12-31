package model

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func bankTransferTestReceiver() BankTransferReceiverSnapshot {
	return BankTransferReceiverSnapshot{
		AccountName:   "Example Receiving Co",
		BankName:      "Example Bank",
		AccountNumber: "6222021234567890123",
		BankCode:      "102100099996",
		Instructions:  "Include the order number in the transfer remarks",
	}
}

func bankTransferTestSubmission(fileName string, payerCompany string) BankTransferSubmission {
	return BankTransferSubmission{
		PayerCompany:        payerCompany,
		PayerBank:           "Example Payer Bank",
		BankTxnNo:           "USER-TXN-001",
		InvoiceTitle:        "Example Invoice Title",
		TaxNo:               "91310000TEST",
		InvoiceEmail:        "invoice@example.com",
		ReceiptFileName:     fileName,
		ReceiptOriginalName: "receipt.png",
		ReceiptMime:         "image/png",
		ReceiptSize:         1024,
		ReceiptSHA256:       strings.Repeat("a", 64),
	}
}

func TestBankTransferOrderStateMachineAndApproval(t *testing.T) {
	truncateTables(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	insertAlipayRefundTestUser(t, 710, 0, "bank-user-710", "bank710@example.com")
	insertAlipayRefundTestUser(t, 711, 0, "bank-user-711", "bank711@example.com")

	topUp, detail, err := CreateBankTransferOrder(710, 2, 10, 1000, bankTransferTestReceiver())
	require.NoError(t, err)
	assert.Equal(t, PaymentMethodBankTransfer, topUp.PaymentMethod)
	assert.Equal(t, PaymentProviderBankTransfer, topUp.PaymentProvider)
	assert.Equal(t, common.TopUpStatusPending, topUp.Status)
	assert.Equal(t, int64(1000), detail.PayAmountFen)
	assert.Equal(t, "Example Receiving Co", detail.ReceiverAccountName)
	assert.Equal(t, "Example Bank", detail.ReceiverBankName)
	assert.Equal(t, "6222021234567890123", detail.ReceiverAccountNumber)
	assert.Equal(t, "102100099996", detail.ReceiverBankCode)
	assert.Equal(t, "Include the order number in the transfer remarks", detail.ReceiverInstructions)
	assert.Empty(t, detail.ReviewStatus)

	submittedTopUp, submittedDetail, oldFile, err := SubmitBankTransferOrder(710, topUp.TradeNo, bankTransferTestSubmission("first.png", "Payer Co"))
	require.NoError(t, err)
	assert.Empty(t, oldFile)
	assert.Equal(t, common.TopUpStatusPending, submittedTopUp.Status)
	assert.Equal(t, BankTransferReviewStatusPending, submittedDetail.ReviewStatus)
	assert.NotZero(t, submittedDetail.SubmittedAt)

	// 待审核状态不可重复提交。
	_, _, _, err = SubmitBankTransferOrder(710, topUp.TradeNo, bankTransferTestSubmission("duplicate.png", "Payer Co"))
	require.Error(t, err)
	assert.Equal(t, "first.png", GetBankTransferDetailByTradeNo(topUp.TradeNo).ReceiptFileName)

	// 管理员拒绝后 TopUp 变为 failed/rejected，不改变额度。
	rejectedTopUp, rejectedDetail, err := RejectBankTransferOrder(topUp.TradeNo, "Receipt does not match", 9001)
	require.NoError(t, err)
	assert.Equal(t, common.TopUpStatusFailed, rejectedTopUp.Status)
	assert.Equal(t, BankTransferReviewStatusRejected, rejectedDetail.ReviewStatus)
	assert.Equal(t, "Receipt does not match", rejectedDetail.RejectReason)
	assert.Equal(t, 0, getUserQuotaFromDB(t, 710))

	// 拒绝后可修改信息并重新上传回单，无需重新下单，旧回单名返回给调用方删除。
	resubmittedTopUp, resubmittedDetail, oldFile, err := SubmitBankTransferOrder(710, topUp.TradeNo, bankTransferTestSubmission("second.png", "Updated Payer Co"))
	require.NoError(t, err)
	assert.Equal(t, "first.png", oldFile)
	assert.Equal(t, common.TopUpStatusPending, resubmittedTopUp.Status)
	assert.Equal(t, BankTransferReviewStatusPending, resubmittedDetail.ReviewStatus)
	assert.Empty(t, resubmittedDetail.RejectReason)
	assert.Equal(t, "Updated Payer Co", resubmittedDetail.PayerCompany)

	// 到账金额不一致保持待审核状态且不入账。
	_, _, _, err = ApproveBankTransferOrder(topUp.TradeNo, "10.01", "BANK-TXN-710", "", 9001, "127.0.0.1")
	require.Error(t, err)
	assert.Equal(t, BankTransferReviewStatusPending, GetBankTransferDetailByTradeNo(topUp.TradeNo).ReviewStatus)
	assert.Equal(t, 0, getUserQuotaFromDB(t, 710))

	approvedTopUp, approvedDetail, alreadyDone, err := ApproveBankTransferOrder(topUp.TradeNo, "10.00", "BANK-TXN-710", "checked", 9001, "127.0.0.1")
	require.NoError(t, err)
	assert.False(t, alreadyDone)
	assert.Equal(t, common.TopUpStatusSuccess, approvedTopUp.Status)
	assert.Equal(t, BankTransferReviewStatusApproved, approvedDetail.ReviewStatus)
	assert.Equal(t, "BANK-TXN-710", approvedDetail.BankTxnNo)
	assert.Equal(t, 9001, approvedDetail.ReviewedBy)
	assert.Equal(t, 1000000, getUserQuotaFromDB(t, 710))

	_, _, alreadyDone, err = ApproveBankTransferOrder(topUp.TradeNo, "10.00", "BANK-TXN-710", "checked", 9001, "127.0.0.1")
	require.NoError(t, err)
	assert.True(t, alreadyDone)
	assert.Equal(t, 1000000, getUserQuotaFromDB(t, 710))
	_, _, err = RejectBankTransferOrder(topUp.TradeNo, "too late", 9001)
	require.Error(t, err)

	// 银行流水号不能在其他已通过订单中重复使用。
	secondTopUp, _, err := CreateBankTransferOrder(711, 2, 10, 1000, bankTransferTestReceiver())
	require.NoError(t, err)
	_, _, _, err = SubmitBankTransferOrder(711, secondTopUp.TradeNo, bankTransferTestSubmission("second-user.png", "Second Payer"))
	require.NoError(t, err)
	_, _, _, err = ApproveBankTransferOrder(secondTopUp.TradeNo, "10.00", "BANK-TXN-710", "", 9001, "127.0.0.1")
	require.Error(t, err)
	assert.Equal(t, common.TopUpStatusPending, GetTopUpByTradeNo(secondTopUp.TradeNo).Status)
	_, _, _, err = ApproveBankTransferOrder(secondTopUp.TradeNo, "10.00", "BANK-TXN-711", "", 9001, "127.0.0.1")
	require.NoError(t, err)
	assert.Equal(t, 1000000, getUserQuotaFromDB(t, 711))
}

func TestBankTransferConcurrentApprovalCreditsQuotaOnceAndRespectsLimit(t *testing.T) {
	truncateTables(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 1
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	insertAlipayRefundTestUser(t, 720, 0, "bank-user-720", "bank720@example.com")
	topUp, _, err := CreateBankTransferOrder(720, 2, 2, 200, bankTransferTestReceiver())
	require.NoError(t, err)
	_, _, _, err = SubmitBankTransferOrder(720, topUp.TradeNo, bankTransferTestSubmission("concurrent.png", "Concurrent Payer"))
	require.NoError(t, err)

	var wg sync.WaitGroup
	results := make(chan bool, 2)
	errs := make(chan error, 2)
	for range 2 {
		wg.Go(func() {
			_, _, alreadyDone, approveErr := ApproveBankTransferOrder(topUp.TradeNo, "2.00", "BANK-TXN-720", "", 9001, "127.0.0.1")
			results <- alreadyDone
			errs <- approveErr
		})
	}
	wg.Wait()
	close(results)
	close(errs)
	for approveErr := range errs {
		require.NoError(t, approveErr)
	}
	alreadyCount := 0
	for result := range results {
		if result {
			alreadyCount++
		}
	}
	assert.Equal(t, 1, alreadyCount)
	assert.Equal(t, 2, getUserQuotaFromDB(t, 720))

	insertAlipayRefundTestUser(t, 721, common.MaxWalletQuota-1, "bank-user-721", "bank721@example.com")
	limitedTopUp, _, err := CreateBankTransferOrder(721, 2, 2, 200, bankTransferTestReceiver())
	require.NoError(t, err)
	_, _, _, err = SubmitBankTransferOrder(721, limitedTopUp.TradeNo, bankTransferTestSubmission("limit.png", "Limit Payer"))
	require.NoError(t, err)
	_, _, _, err = ApproveBankTransferOrder(limitedTopUp.TradeNo, "2.00", "BANK-TXN-721", "", 9001, "127.0.0.1")
	require.ErrorIs(t, err, ErrTopUpQuotaLimitExceeded)
	assert.Equal(t, common.TopUpStatusPending, GetTopUpByTradeNo(limitedTopUp.TradeNo).Status)
	assert.Equal(t, BankTransferReviewStatusPending, GetBankTransferDetailByTradeNo(limitedTopUp.TradeNo).ReviewStatus)
	assert.Equal(t, common.MaxWalletQuota-1, getUserQuotaFromDB(t, 721))
	var limitedClaimCount int64
	require.NoError(t, DB.Model(&BankTransferBankTxnClaim{}).Where("topup_id = ?", limitedTopUp.Id).Count(&limitedClaimCount).Error)
	assert.Zero(t, limitedClaimCount)
}

func TestBankTransferHistoryVisibilityAndIsolation(t *testing.T) {
	truncateTables(t)
	insertAlipayRefundTestUser(t, 730, 0, "bank-user-730", "bank730@example.com")
	insertAlipayRefundTestUser(t, 731, 0, "bank-user-731", "bank731@example.com")

	topUp, _, err := CreateBankTransferOrder(730, 2, 10, 1000, bankTransferTestReceiver())
	require.NoError(t, err)
	_, _, _, err = SubmitBankTransferOrder(730, topUp.TradeNo, bankTransferTestSubmission("history.png", "History Payer Co"))
	require.NoError(t, err)
	oldCreateTime := time.Now().Add(-60 * 24 * time.Hour).Unix()
	require.NoError(t, DB.Model(&TopUp{}).Where("id = ?", topUp.Id).Update("create_time", oldCreateTime).Error)

	userTopUps, total, err := GetUserTopUps(730, &common.PageInfo{Page: 1, PageSize: 10})
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Len(t, userTopUps, 1)
	require.NotNil(t, userTopUps[0].BankTransfer)
	assert.Equal(t, BankTransferReviewStatusPending, userTopUps[0].BankTransfer.ReviewStatus)
	assert.Empty(t, userTopUps[0].BankTransfer.PayerCompany)

	otherTopUps, total, err := GetUserTopUps(731, &common.PageInfo{Page: 1, PageSize: 10})
	require.NoError(t, err)
	assert.Zero(t, total)
	assert.Empty(t, otherTopUps)

	found, total, err := SearchUserTopUps(730, topUp.TradeNo, &common.PageInfo{Page: 1, PageSize: 10})
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Len(t, found, 1)
	require.NotNil(t, found[0].BankTransfer)

	adminRows, total, err := GetAllTopUps(&common.PageInfo{Page: 1, PageSize: 10})
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Len(t, adminRows, 1)
	require.NotNil(t, adminRows[0].BankTransfer)
	assert.Equal(t, "History Payer Co", adminRows[0].BankTransfer.PayerCompany)
	assert.Equal(t, "History Payer Co", adminRows[0].BankTransfer.PayerCompany)

	requests, total, err := GetBankTransferRequests("History Payer Co", BankTransferReviewStatusPending, &common.PageInfo{Page: 1, PageSize: 10})
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Len(t, requests, 1)
	assert.Equal(t, "bank-user-730", requests[0].Username)
	require.NotNil(t, requests[0].BankTransfer)
	assert.Equal(t, "History Payer Co", requests[0].BankTransfer.PayerCompany)

	count, err := GetBankTransferPendingCount()
	require.NoError(t, err)
	assert.EqualValues(t, 1, count)

	// 公对公订单不进入通用退款与管理员补单入账链路。
	_, _, err = ApplyTopUpRefund(730, topUp.TradeNo)
	require.Error(t, err)
	assert.Equal(t, 0, getUserQuotaFromDB(t, 730))
	require.Error(t, ManualCompleteTopUp(topUp.TradeNo, "127.0.0.1"))
	assert.Equal(t, 0, getUserQuotaFromDB(t, 730))
	assert.Equal(t, common.TopUpStatusPending, GetTopUpByTradeNo(topUp.TradeNo).Status)
}

func TestBankTransferBankTxnClaimUniquenessAndLifecycle(t *testing.T) {
	truncateTables(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 1
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	insertAlipayRefundTestUser(t, 740, 0, "bank-user-740", "bank740@example.com")
	insertAlipayRefundTestUser(t, 741, 0, "bank-user-741", "bank741@example.com")
	insertAlipayRefundTestUser(t, 742, 0, "bank-user-742", "bank742@example.com")

	claimCount := func() int64 {
		var count int64
		require.NoError(t, DB.Model(&BankTransferBankTxnClaim{}).Count(&count).Error)
		return count
	}

	// 拒绝、重新提交与金额校验失败都不能占用或遗留流水号占位。
	orderA, _, err := CreateBankTransferOrder(740, 2, 10, 1000, bankTransferTestReceiver())
	require.NoError(t, err)
	_, _, _, err = SubmitBankTransferOrder(740, orderA.TradeNo, bankTransferTestSubmission("a.png", "Payer A"))
	require.NoError(t, err)
	_, _, err = RejectBankTransferOrder(orderA.TradeNo, "wrong receipt", 9001)
	require.NoError(t, err)
	assert.Zero(t, claimCount())
	_, _, _, err = SubmitBankTransferOrder(740, orderA.TradeNo, bankTransferTestSubmission("a2.png", "Payer A"))
	require.NoError(t, err)
	assert.Zero(t, claimCount())
	_, _, _, err = ApproveBankTransferOrder(orderA.TradeNo, "10.01", " Bank-TXN-740 ", "", 9001, "127.0.0.1")
	require.Error(t, err)
	assert.Zero(t, claimCount())

	// 通过时保存 trim 后的展示值，并用大小写规范化后的流水号建立唯一占位。
	approvedTopUp, approvedDetail, alreadyDone, err := ApproveBankTransferOrder(orderA.TradeNo, "10.00", " Bank-TXN-740 ", "checked", 9001, "127.0.0.1")
	require.NoError(t, err)
	assert.False(t, alreadyDone)
	assert.Equal(t, common.TopUpStatusSuccess, approvedTopUp.Status)
	assert.Equal(t, "Bank-TXN-740", approvedDetail.BankTxnNo)
	assert.EqualValues(t, 1, claimCount())
	var claim BankTransferBankTxnClaim
	require.NoError(t, DB.Where("bank_txn_no = ?", "bank-txn-740").First(&claim).Error)
	assert.Equal(t, orderA.Id, claim.TopUpId)
	assert.Equal(t, 2, getUserQuotaFromDB(t, 740))

	// 已通过订单重复审核保持幂等，不重复占位或入账。
	_, _, alreadyDone, err = ApproveBankTransferOrder(orderA.TradeNo, "10.00", "bank-txn-740", "checked", 9001, "127.0.0.1")
	require.NoError(t, err)
	assert.True(t, alreadyDone)
	assert.EqualValues(t, 1, claimCount())
	assert.Equal(t, 2, getUserQuotaFromDB(t, 740))

	// 另一订单使用相同流水号（不同大小写）必须在审核事务内被拒绝且不回滚用户额度。
	orderB, _, err := CreateBankTransferOrder(741, 2, 10, 1000, bankTransferTestReceiver())
	require.NoError(t, err)
	_, _, _, err = SubmitBankTransferOrder(741, orderB.TradeNo, bankTransferTestSubmission("b.png", "Payer B"))
	require.NoError(t, err)
	_, _, _, err = ApproveBankTransferOrder(orderB.TradeNo, "10.00", "BANK-TXN-740", "", 9001, "127.0.0.1")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Bank transaction number has already been used")
	assert.Equal(t, common.TopUpStatusPending, GetTopUpByTradeNo(orderB.TradeNo).Status)
	assert.Equal(t, BankTransferReviewStatusPending, GetBankTransferDetailByTradeNo(orderB.TradeNo).ReviewStatus)
	assert.Zero(t, getUserQuotaFromDB(t, 741))
	assert.EqualValues(t, 1, claimCount())

	// 模拟其他实例已直接写入占位且本库无已通过明细时，审核仍受数据库唯一约束拒绝。
	orderC, _, err := CreateBankTransferOrder(742, 2, 10, 1000, bankTransferTestReceiver())
	require.NoError(t, err)
	_, _, _, err = SubmitBankTransferOrder(742, orderC.TradeNo, bankTransferTestSubmission("c.png", "Payer C"))
	require.NoError(t, err)
	remoteClaim := BankTransferBankTxnClaim{BankTxnNo: "remote-txn", TopUpId: 999999, CreateTime: time.Now().Unix()}
	require.NoError(t, DB.Create(&remoteClaim).Error)
	_, _, _, err = ApproveBankTransferOrder(orderC.TradeNo, "10.00", " REMOTE-TXN ", "", 9001, "127.0.0.1")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Bank transaction number has already been used")
	assert.Equal(t, common.TopUpStatusPending, GetTopUpByTradeNo(orderC.TradeNo).Status)
	assert.Zero(t, getUserQuotaFromDB(t, 742))
	assert.EqualValues(t, 2, claimCount())

	// 数据库唯一约束直接拒绝重复流水号与同一订单的第二个占位。
	duplicateTxnClaim := BankTransferBankTxnClaim{BankTxnNo: "remote-txn", TopUpId: orderC.Id, CreateTime: time.Now().Unix()}
	require.Error(t, DB.Create(&duplicateTxnClaim).Error)
	duplicateTopUpClaim := BankTransferBankTxnClaim{BankTxnNo: "another-txn", TopUpId: 999999, CreateTime: time.Now().Unix()}
	require.Error(t, DB.Create(&duplicateTopUpClaim).Error)
}

func TestBankTransferDetailMigrationDatabaseMatrix(t *testing.T) {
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
			tablePrefix := fmt.Sprintf("bank_transfer_detail_%d_", time.Now().UnixNano())
			db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: tablePrefix}})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)
			t.Cleanup(func() {
				assert.NoError(t, db.Migrator().DropTable(&BankTransferBankTxnClaim{}))
				assert.NoError(t, db.Migrator().DropTable(&BankTransferOrderDetail{}))
				assert.NoError(t, sqlDB.Close())
			})
			for range 2 {
				require.NoError(t, db.AutoMigrate(&BankTransferOrderDetail{}, &BankTransferBankTxnClaim{}))
			}
			migrator := db.Migrator()
			for _, column := range []string{
				"topup_id", "trade_no", "pay_amount_fen", "receiver_account_name", "receiver_bank_name",
				"receiver_account_number", "receiver_bank_code", "receiver_instructions",
				"payer_company", "payer_bank", "bank_txn_no",
				"invoice_title", "tax_no", "invoice_email", "receipt_file_name", "receipt_original_name",
				"receipt_mime", "receipt_size", "receipt_sha256", "review_status", "reject_reason",
				"review_remark", "submitted_at", "reviewed_by", "reviewed_at", "create_time", "update_time",
			} {
				require.True(t, migrator.HasColumn(&BankTransferOrderDetail{}, column), "missing column %s", column)
			}
			require.True(t, migrator.HasIndex(&BankTransferOrderDetail{}, "idx_bank_transfer_review_submitted"))
			require.True(t, migrator.HasIndex(&BankTransferOrderDetail{}, "idx_bank_transfer_order_details_topup_id"))
			require.True(t, migrator.HasIndex(&BankTransferOrderDetail{}, "idx_bank_transfer_order_details_bank_txn_no"))
			for _, column := range []string{"bank_txn_no", "topup_id", "create_time"} {
				require.True(t, migrator.HasColumn(&BankTransferBankTxnClaim{}, column), "missing claim column %s", column)
			}
			require.True(t, migrator.HasIndex(&BankTransferBankTxnClaim{}, "idx_bank_transfer_bank_txn_claims_bank_txn_no"))
			require.True(t, migrator.HasIndex(&BankTransferBankTxnClaim{}, "idx_bank_transfer_bank_txn_claims_topup_id"))
			firstClaim := BankTransferBankTxnClaim{BankTxnNo: "claim-dup", TopUpId: 101, CreateTime: time.Now().Unix()}
			require.NoError(t, db.Create(&firstClaim).Error)
			duplicateTxn := BankTransferBankTxnClaim{BankTxnNo: "claim-dup", TopUpId: 102, CreateTime: time.Now().Unix()}
			require.Error(t, db.Create(&duplicateTxn).Error)
			duplicateTopUp := BankTransferBankTxnClaim{BankTxnNo: "claim-other", TopUpId: 101, CreateTime: time.Now().Unix()}
			require.Error(t, db.Create(&duplicateTopUp).Error)
		})
	}
}
