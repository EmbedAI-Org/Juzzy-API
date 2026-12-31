package model

import (
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupBillingReceivableTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	prevDB := DB
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "receivable.db")+"?_pragma=busy_timeout(5000)"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&BillingOperation{},
		&BillingReceivable{},
		&BillingReceivableAction{},
		&WalletDebtReceivable{},
		&BillingOutbox{},
	))
	DB = db
	t.Cleanup(func() { DB = prevDB })
	return db
}

func TestAppendBillingReceivableActionIdempotentAndRejectsPayloadMismatch(t *testing.T) {
	db := setupBillingReceivableTestDB(t)
	rec := &BillingReceivable{
		TenantId: 1, UserId: 2, ProviderTenantId: 3,
		OperationId: "op-action", SettlementSequence: 2,
		OriginalQuota: 5, OutstandingQuota: 5, Version: 1,
	}
	require.NoError(t, db.Create(rec).Error)

	action := &BillingReceivableAction{
		TenantId: 1, UserId: 2, ReceivableId: rec.Id,
		OperationId: "op-action", ActionType: BillingReceivableActionRepay,
		SourceType: "topup", RequestKey: "topup:action-1", RequestHash: "hash-1",
		LineNo: 0, Quota: 5, OutstandingAfterQuota: 0, AdjustmentSequence: rec.SettlementSequence,
	}
	var first *BillingReceivableAction
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		var err error
		first, err = AppendBillingReceivableActionTx(tx, action)
		return err
	}))
	require.NotNil(t, first)

	var replay *BillingReceivableAction
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		var err error
		replay, err = AppendBillingReceivableActionTx(tx, action)
		return err
	}))
	require.NotNil(t, replay)
	assert.Equal(t, first.Id, replay.Id)

	var count int64
	require.NoError(t, db.Model(&BillingReceivableAction{}).Count(&count).Error)
	assert.EqualValues(t, 1, count)

	conflict := *action
	conflict.Quota = 4
	conflict.RequestHash = "hash-2"
	err := db.Transaction(func(tx *gorm.DB) error {
		_, err := AppendBillingReceivableActionTx(tx, &conflict)
		return err
	})
	assert.ErrorIs(t, err, ErrBillingReceivableActionConflict)
}

func TestWriteOffBillingReceivableRecordsActionAndDebt(t *testing.T) {
	db := setupBillingReceivableTestDB(t)
	var rec *BillingReceivable
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		var err error
		rec, err = CreateBillingReceivableTx(tx, &BillingReceivable{
			TenantId: 1, UserId: 2, ProviderTenantId: 3,
			OperationId: "op-writeoff", SettlementSequence: 4,
			OriginalQuota: 5, Version: 1,
		})
		return err
	}))
	debt := &WalletDebtReceivable{
		TenantId: 1, UserId: 2, ProviderTenantId: 3,
		OperationId: "op-writeoff", PrincipalQuota: 5, RemainingQuota: 5,
		Status: WalletDebtStatusOpen,
	}
	require.NoError(t, db.Create(debt).Error)

	updated, err := WriteOffBillingReceivable(rec.Id, 5, 7, "overdue 90 days")
	require.NoError(t, err)
	assert.Zero(t, updated.OutstandingQuota)
	assert.EqualValues(t, 5, updated.WrittenOffQuota)
	assert.EqualValues(t, 2, updated.Version)

	var action BillingReceivableAction
	require.NoError(t, db.Where("receivable_id = ? AND action_type = ?", rec.Id, BillingReceivableActionWriteoff).First(&action).Error)
	assert.EqualValues(t, 5, action.Quota)
	assert.Equal(t, 7, action.OperatorId)
	assert.Equal(t, "overdue 90 days", action.Reason)
	assert.Equal(t, "manual_writeoff", action.SourceType)
	assert.Equal(t, rec.SettlementSequence, action.AdjustmentSequence)

	var storedDebt WalletDebtReceivable
	require.NoError(t, db.First(&storedDebt, debt.Id).Error)
	assert.Zero(t, storedDebt.RemainingQuota)
	assert.Equal(t, WalletDebtStatusWrittenOff, storedDebt.Status)

	_, err = WriteOffBillingReceivable(rec.Id, 5, 7, "duplicate writeoff")
	assert.ErrorIs(t, err, ErrBillingReceivableActionInvalid)
}

func TestReduceBillingReceivableGapAndReverseWriteOff(t *testing.T) {
	db := setupBillingReceivableTestDB(t)
	var rec *BillingReceivable
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		var err error
		rec, err = CreateBillingReceivableTx(tx, &BillingReceivable{
			TenantId: 1, UserId: 2, ProviderTenantId: 3,
			OperationId: "op-gap", SettlementSequence: 2,
			OriginalQuota: 10, WrittenOffQuota: 4, OutstandingQuota: 6, Version: 1,
		})
		return err
	}))
	debt := &WalletDebtReceivable{
		TenantId: 1, UserId: 2, ProviderTenantId: 3,
		OperationId: "op-gap", PrincipalQuota: 10, RemainingQuota: 6,
		Status: WalletDebtStatusOpen,
	}
	require.NoError(t, db.Create(debt).Error)
	var writeOff *BillingReceivableAction
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		var err error
		writeOff, err = AppendBillingReceivableActionTx(tx, &BillingReceivableAction{
			TenantId: 1, UserId: 2, ReceivableId: rec.Id,
			OperationId: "op-gap", ActionType: BillingReceivableActionWriteoff,
			SourceType: "manual_writeoff", RequestKey: "writeoff:op-gap:1",
			RequestHash: "writeoff-hash", LineNo: 0, Quota: 4,
			OutstandingAfterQuota: 6, AdjustmentSequence: 2,
			OperatorId: 7, Reason: "overdue",
		})
		return err
	}))

	const reductionSeq = 3
	const reason = "late usage reduction"
	var applied int64
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		var err error
		applied, err = ReduceBillingReceivableGapTx(tx, "op-gap", 8, reductionSeq, reason)
		return err
	}))
	assert.EqualValues(t, 8, applied)

	var stored BillingReceivable
	require.NoError(t, db.First(&stored, rec.Id).Error)
	assert.Zero(t, stored.OutstandingQuota)
	assert.EqualValues(t, 2, stored.WrittenOffQuota)
	assert.EqualValues(t, 8, stored.ReversedQuota)
	assert.EqualValues(t, 2, stored.Version)

	var actions []BillingReceivableAction
	require.NoError(t, db.Where("receivable_id = ? AND action_type = ?", rec.Id, BillingReceivableActionReverse).
		Order("id asc").Find(&actions).Error)
	require.Len(t, actions, 2)
	for _, action := range actions {
		assert.Equal(t, "usage_adjustment", action.SourceType)
		assert.Equal(t, reason, action.Reason)
		assert.Equal(t, "gap_reduce:op-gap:3", action.RequestKey)
		assert.Equal(t, rec.SettlementSequence, action.AdjustmentSequence, "must use the receivable's real settlement sequence")
	}
	assert.Zero(t, actions[0].OriginalActionId)
	assert.EqualValues(t, 6, actions[0].Quota)
	assert.EqualValues(t, writeOff.Id, actions[1].OriginalActionId)
	assert.EqualValues(t, 2, actions[1].Quota)

	// The written-off loss and wallet debt allocations are reversed in the
	// same transaction, reducing the outstanding debt by the 8 quota removed.
	var storedDebt WalletDebtReceivable
	require.NoError(t, db.First(&storedDebt, debt.Id).Error)
	assert.Zero(t, storedDebt.RemainingQuota)
	assert.Equal(t, WalletDebtStatusRepaid, storedDebt.Status)

	// Replaying the exact same reduction is idempotent.
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		again, err := ReduceBillingReceivableGapTx(tx, "op-gap", 8, reductionSeq, reason)
		if err != nil {
			return err
		}
		assert.EqualValues(t, 8, again)
		return nil
	}))
	var actionCount int64
	require.NoError(t, db.Model(&BillingReceivableAction{}).Where("receivable_id = ?", rec.Id).Count(&actionCount).Error)
	assert.EqualValues(t, 3, actionCount, "one writeoff plus two reverse lines; replay must not duplicate")

	// A different payload on the same reduction key is rejected.
	err := db.Transaction(func(tx *gorm.DB) error {
		_, err := ReduceBillingReceivableGapTx(tx, "op-gap", 8, reductionSeq, "different reason")
		return err
	})
	assert.ErrorIs(t, err, ErrBillingReceivableActionConflict)
}
