package service

import (
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func prepareGapWallet(t *testing.T, db *gorm.DB, tenantID int64, userID int) {
	t.Helper()
	creditTestWallet(t, tenantID, userID, model.WalletLotSourceCustomerPaid, "topup:gap-wallet", 1, 115)
	require.NoError(t, db.Model(&model.WalletFundingLot{}).Where("user_id = ?", userID).Updates(map[string]any{
		"remaining_quota":          115,
		"issued_quota":             115,
		"commissionable_remaining": 115,
	}).Error)
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", userID).Update("quota", 115).Error)
}

func createFinalizedGapOperation(t *testing.T, db *gorm.DB, tenantID int64, userID int, operationID string) (*model.BillingOperation, *model.BillingReceivable) {
	t.Helper()
	info := testRelayInfo(tenantID, userID, 115)
	info.OperationId = operationID
	op, _, err := StartBillingOperation(info, 115)
	require.NoError(t, err)
	require.Equal(t, model.BillingAdmissionLastOrder, op.AdmissionMode)
	_, err = PrepareBillingOperationWithProvider(op.OperationId, 120, "", tenantID)
	require.NoError(t, err)
	finalized, err := FinalizeBillingOperation(op.OperationId)
	require.NoError(t, err)
	require.EqualValues(t, 120, finalized.ActualQuota)
	require.EqualValues(t, 115, finalized.FundingAppliedQuota)
	require.EqualValues(t, 5, finalized.FundingGapQuota)

	var rec model.BillingReceivable
	require.NoError(t, db.Where("operation_id = ?", op.OperationId).First(&rec).Error)
	require.EqualValues(t, 5, rec.OutstandingQuota)
	return finalized, &rec
}

func TestRepayWritesActionWithSettlementSequenceAndReplaysOnce(t *testing.T) {
	db, tenant, user := setupBillingOperationTestDB(t)
	prepareGapWallet(t, db, tenant.Id, user.Id)
	op, rec := createFinalizedGapOperation(t, db, tenant.Id, user.Id, "relay:repay-action:1")

	_, err := CreditWalletWithLot(model.CreditWalletLotRequest{
		TenantId: tenant.Id, UserId: user.Id,
		SourceType: model.WalletLotSourceCustomerPaid, SourceKey: "topup:repay-action",
		RefType: "topup", RefId: 77, NetCollectedMinor: 100, IssuedQuota: 500000, RepayDebt: true,
	})
	require.NoError(t, err)

	var stored model.BillingReceivable
	require.NoError(t, db.First(&stored, rec.Id).Error)
	assert.EqualValues(t, 5, stored.RepaidQuota)
	assert.Zero(t, stored.OutstandingQuota)

	var actions []model.BillingReceivableAction
	require.NoError(t, db.Where("operation_id = ? AND action_type = ?", op.OperationId, model.BillingReceivableActionRepay).
		Order("line_no asc").Find(&actions).Error)
	require.Len(t, actions, 1)
	assert.EqualValues(t, 5, actions[0].Quota)
	assert.Equal(t, model.WalletLotSourceCustomerPaid, actions[0].SourceType)
	assert.Equal(t, rec.SettlementSequence, actions[0].AdjustmentSequence)
	assert.EqualValues(t, rec.Id, actions[0].ReceivableId)
	assert.EqualValues(t, 77, actions[0].OrderId, "top-up repayment must reference the original order")

	var userAfter model.User
	require.NoError(t, db.First(&userAfter, user.Id).Error)
	assert.EqualValues(t, 499995, userAfter.Quota)

	// Replaying the same top-up source key must not repay twice or append an
	// additional action row.
	_, err = CreditWalletWithLot(model.CreditWalletLotRequest{
		TenantId: tenant.Id, UserId: user.Id,
		SourceType: model.WalletLotSourceCustomerPaid, SourceKey: "topup:repay-action",
		RefType: "topup", RefId: 77, NetCollectedMinor: 100, IssuedQuota: 500000, RepayDebt: true,
	})
	require.NoError(t, err)
	var actionCount int64
	require.NoError(t, db.Model(&model.BillingReceivableAction{}).
		Where("operation_id = ? AND action_type = ?", op.OperationId, model.BillingReceivableActionRepay).
		Count(&actionCount).Error)
	assert.EqualValues(t, 1, actionCount)
	require.NoError(t, db.First(&userAfter, user.Id).Error)
	assert.EqualValues(t, 499995, userAfter.Quota)
}

func TestWriteOffThenLateAdjustmentReversesLoss(t *testing.T) {
	db, tenant, user := setupBillingOperationTestDB(t)
	prepareGapWallet(t, db, tenant.Id, user.Id)
	op, rec := createFinalizedGapOperation(t, db, tenant.Id, user.Id, "relay:writeoff-reverse:1")

	writtenOff, err := model.WriteOffBillingReceivable(rec.Id, 5, 7, "overdue 90 days")
	require.NoError(t, err)
	assert.EqualValues(t, 5, writtenOff.WrittenOffQuota)
	assert.Zero(t, writtenOff.OutstandingQuota)
	var writeOffAction model.BillingReceivableAction
	require.NoError(t, db.Where("receivable_id = ? AND action_type = ?", rec.Id, model.BillingReceivableActionWriteoff).
		First(&writeOffAction).Error)

	adjusted, err := AdjustFinalizedBillingOperation(op.OperationId, 115, "late usage reduction")
	require.NoError(t, err)
	assert.EqualValues(t, 115, adjusted.ActualQuota)
	assert.Zero(t, adjusted.FundingGapQuota)
	assert.EqualValues(t, 115, adjusted.FundingAppliedQuota)

	var stored model.BillingReceivable
	require.NoError(t, db.First(&stored, rec.Id).Error)
	assert.Zero(t, stored.OutstandingQuota)
	assert.Zero(t, stored.WrittenOffQuota, "written-off loss must be reversed in the same transaction")
	assert.EqualValues(t, 5, stored.ReversedQuota)

	var reverse model.BillingReceivableAction
	require.NoError(t, db.Where("receivable_id = ? AND action_type = ?", rec.Id, model.BillingReceivableActionReverse).
		First(&reverse).Error)
	assert.Equal(t, "usage_adjustment", reverse.SourceType)
	assert.Equal(t, rec.SettlementSequence, reverse.AdjustmentSequence)
	assert.EqualValues(t, writeOffAction.Id, reverse.OriginalActionId)
	assert.EqualValues(t, 5, reverse.Quota)
	assert.Equal(t, "late usage reduction", reverse.Reason)

	var outboxes []model.BillingOutbox
	require.NoError(t, db.Where("operation_id = ?", op.OperationId).Order("settlement_sequence asc").Find(&outboxes).Error)
	require.Len(t, outboxes, 2)
	assert.Contains(t, outboxes[0].Payload, `"event_type":"final"`)
	assert.Contains(t, outboxes[1].Payload, `"event_type":"refund"`)
	assert.Contains(t, outboxes[1].Payload, `"amount":-5`)

	// Replay must not write a second reverse action or outbox row.
	replay, err := AdjustFinalizedBillingOperation(op.OperationId, 115, "late usage reduction")
	require.NoError(t, err)
	assert.EqualValues(t, 115, replay.ActualQuota)
	var actionCount, outboxCount int64
	require.NoError(t, db.Model(&model.BillingReceivableAction{}).Where("receivable_id = ?", rec.Id).Count(&actionCount).Error)
	assert.EqualValues(t, 2, actionCount)
	require.NoError(t, db.Model(&model.BillingOutbox{}).Where("operation_id = ?", op.OperationId).Count(&outboxCount).Error)
	assert.EqualValues(t, 2, outboxCount)
}

func TestLateAdjustmentReducesUnpaidReceivableUnderConcurrentReplay(t *testing.T) {
	db, tenant, user := setupBillingOperationTestDB(t)
	prepareGapWallet(t, db, tenant.Id, user.Id)
	op, rec := createFinalizedGapOperation(t, db, tenant.Id, user.Id, "relay:late-reduce:1")

	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			_, errs[idx] = AdjustFinalizedBillingOperation(op.OperationId, 115, "late usage reduction")
		}(i)
	}
	close(start)
	wg.Wait()
	require.NoError(t, errs[0])
	require.NoError(t, errs[1])

	var stored model.BillingOperation
	require.NoError(t, db.Where("operation_id = ?", op.OperationId).First(&stored).Error)
	assert.EqualValues(t, 115, stored.ActualQuota)
	assert.EqualValues(t, 115, stored.FundingAppliedQuota)
	assert.Zero(t, stored.FundingGapQuota)

	var storedRec model.BillingReceivable
	require.NoError(t, db.First(&storedRec, rec.Id).Error)
	assert.Zero(t, storedRec.OutstandingQuota)
	assert.EqualValues(t, 5, storedRec.ReversedQuota)
	assert.Zero(t, storedRec.WrittenOffQuota)

	var actions []model.BillingReceivableAction
	require.NoError(t, db.Where("receivable_id = ? AND action_type = ?", rec.Id, model.BillingReceivableActionReverse).Find(&actions).Error)
	require.Len(t, actions, 1, "concurrent replay must produce exactly one reverse action")
	assert.Equal(t, rec.SettlementSequence, actions[0].AdjustmentSequence)
	assert.Zero(t, actions[0].OriginalActionId)
	assert.EqualValues(t, 5, actions[0].Quota)

	var outboxCount int64
	require.NoError(t, db.Model(&model.BillingOutbox{}).Where("operation_id = ?", op.OperationId).Count(&outboxCount).Error)
	assert.EqualValues(t, 2, outboxCount, "one final outbox plus one refund adjustment")
}
