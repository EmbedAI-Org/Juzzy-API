package service

import (
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func listUsageObservations(t *testing.T, operationID string) []model.BillingUsageObservation {
	t.Helper()
	var rows []model.BillingUsageObservation
	require.NoError(t, model.DB.Where("operation_id = ?", operationID).Order("id asc").Find(&rows).Error)
	return rows
}

func TestReserveBillingUsageObservationSequenceMonotonic(t *testing.T) {
	db, seller, user := setupBillingOperationTestDB(t)
	center := createRevenueTenant(t, db, "center", model.TenantTypeComputeCenter)
	seedCenterOnlyRevenueRule(t, db, seller.Id, center.Id)
	creditTestWallet(t, seller.Id, user.Id, model.WalletLotSourceCustomerPaid, "paid:usage-seq-monotonic", 1, 100)

	info := revenueRelayInfo(seller.Id, user.Id, center.Id, 10)
	info.OperationId = "op:usage-seq-monotonic"
	info.BillingMaxChargeQuota = int64Ptr(10)
	op, _, err := StartBillingOperation(info, 10)
	require.NoError(t, err)
	require.Equal(t, model.BillingOperationStatusOpen, op.Status)

	first, err := ReserveBillingUsageObservationSequence(op.OperationId, "poll")
	require.NoError(t, err)
	second, err := ReserveBillingUsageObservationSequence(op.OperationId, "poll")
	require.NoError(t, err)
	third, err := ReserveBillingUsageObservationSequence(op.OperationId, "upstream")
	require.NoError(t, err)
	assert.Equal(t, 1, first)
	assert.Equal(t, 2, second)
	assert.Equal(t, 3, third)

	rows := listUsageObservations(t, op.OperationId)
	require.Len(t, rows, 3)
	for i, row := range rows {
		assert.Equal(t, i+1, row.ObservationSequence)
		assert.Equal(t, model.BillingObservationStatusPending, row.AppliedStatus)
	}
}

func TestUsageObservationVersionFence(t *testing.T) {
	db, seller, user := setupBillingOperationTestDB(t)
	center := createRevenueTenant(t, db, "center", model.TenantTypeComputeCenter)
	seedCenterOnlyRevenueRule(t, db, seller.Id, center.Id)
	creditTestWallet(t, seller.Id, user.Id, model.WalletLotSourceCustomerPaid, "paid:usage-fence", 1, 1000)

	info := revenueRelayInfo(seller.Id, user.Id, center.Id, 100)
	info.OperationId = "op:usage-fence"
	info.BillingMaxChargeQuota = int64Ptr(100)
	op, _, err := StartBillingOperation(info, 100)
	require.NoError(t, err)
	require.Equal(t, model.BillingOperationStatusOpen, op.Status)

	seq1, err := ReserveBillingUsageObservationSequence(op.OperationId, "upstream")
	require.NoError(t, err)
	seq2, err := ReserveBillingUsageObservationSequence(op.OperationId, "upstream")
	require.NoError(t, err)

	rev2, rev1, rev3 := int64(2), int64(1), int64(3)
	applied, obs, err := ApplyBillingUsageObservation(BillingUsageObservationInput{
		OperationId: op.OperationId, Source: "upstream", SourceRevision: &rev2,
		ObservationSequence: seq1, ActualQuota: 50, PayloadSummary: "rev2",
	})
	require.NoError(t, err)
	require.True(t, applied)
	require.NotNil(t, obs)
	assert.Equal(t, model.BillingObservationStatusApplied, obs.AppliedStatus)
	require.NoError(t, db.First(op, op.Id).Error)
	assert.EqualValues(t, 50, op.ActualQuota)
	assert.Equal(t, model.BillingOperationStatusOpen, op.Status)

	// A lower revision is rejected and recorded as rejected audit, without
	// touching the operation target.
	applied, obs, err = ApplyBillingUsageObservation(BillingUsageObservationInput{
		OperationId: op.OperationId, Source: "upstream", SourceRevision: &rev1,
		ObservationSequence: seq2, ActualQuota: 60, PayloadSummary: "stale rev1",
	})
	require.ErrorIs(t, err, ErrBillingUsageObservationStale)
	assert.False(t, applied)
	require.NotNil(t, obs)
	assert.Equal(t, model.BillingObservationStatusRejected, obs.AppliedStatus)
	assert.Nil(t, obs.SourceEventId)
	require.NoError(t, db.First(op, op.Id).Error)
	assert.EqualValues(t, 50, op.ActualQuota)

	// Same revision with identical payload is idempotent.
	applied, obs, err = ApplyBillingUsageObservation(BillingUsageObservationInput{
		OperationId: op.OperationId, Source: "upstream", SourceRevision: &rev2,
		ObservationSequence: 0, ActualQuota: 50, PayloadSummary: "rev2 replay",
	})
	require.NoError(t, err)
	assert.False(t, applied)
	require.NotNil(t, obs)
	assert.EqualValues(t, 50, mustUsageQuota(t, obs))

	// Same revision with a different payload is rejected as a conflict.
	applied, obs, err = ApplyBillingUsageObservation(BillingUsageObservationInput{
		OperationId: op.OperationId, Source: "upstream", SourceRevision: &rev2,
		ObservationSequence: 0, ActualQuota: 55, PayloadSummary: "conflict rev2",
	})
	require.ErrorIs(t, err, ErrBillingUsageObservationConflict)
	assert.False(t, applied)
	require.NotNil(t, obs)
	assert.Equal(t, model.BillingObservationStatusRejected, obs.AppliedStatus)

	// Higher revision applies and records the source event id.
	eventID := "evt-usage-1"
	applied, obs, err = ApplyBillingUsageObservation(BillingUsageObservationInput{
		OperationId: op.OperationId, Source: "upstream", SourceEventId: &eventID,
		SourceRevision: &rev3, ActualQuota: 70, PayloadSummary: "rev3",
	})
	require.NoError(t, err)
	require.True(t, applied)
	require.NotNil(t, obs)
	assert.Equal(t, eventID, *obs.SourceEventId)
	require.NoError(t, db.First(op, op.Id).Error)
	assert.EqualValues(t, 70, op.ActualQuota)

	// Duplicate source event id with the same payload is idempotent even when
	// the caller no longer knows the original observation sequence.
	applied, obs, err = ApplyBillingUsageObservation(BillingUsageObservationInput{
		OperationId: op.OperationId, Source: "upstream", SourceEventId: &eventID,
		SourceRevision: &rev3, ActualQuota: 70, PayloadSummary: "rev3 replay",
	})
	require.NoError(t, err)
	assert.False(t, applied)
	require.NotNil(t, obs)
	assert.Equal(t, eventID, *obs.SourceEventId)

	// Duplicate source event id with a different payload is rejected and the
	// rejected audit row does not occupy the unique source_event_id slot.
	applied, obs, err = ApplyBillingUsageObservation(BillingUsageObservationInput{
		OperationId: op.OperationId, Source: "upstream", SourceEventId: &eventID,
		SourceRevision: &rev3, ActualQuota: 75, PayloadSummary: "evt conflict",
	})
	require.ErrorIs(t, err, ErrBillingUsageObservationConflict)
	assert.False(t, applied)
	require.NotNil(t, obs)
	assert.Equal(t, model.BillingObservationStatusRejected, obs.AppliedStatus)
	assert.Nil(t, obs.SourceEventId)

	// Freeze the operation at the applied target so terminal decrease rules
	// can be verified.
	prepared, freezeErr := PrepareBillingOperationWithProvider(op.OperationId, 70, "", center.Id)
	require.NoError(t, freezeErr)
	require.Equal(t, model.BillingOperationStatusSettling, prepared.Status)
	final, err := FinalizeBillingOperation(op.OperationId)
	require.NoError(t, err)
	require.Equal(t, model.BillingOperationStatusFinalized, final.Status)
	require.EqualValues(t, 70, final.ActualQuota)
	var walletBefore model.User
	require.NoError(t, db.First(&walletBefore, user.Id).Error)
	assert.EqualValues(t, 930, walletBefore.Quota)

	// Terminal cumulative usage decrease without explicit reversal is rejected.
	rev4 := int64(4)
	applied, obs, err = ApplyBillingUsageObservation(BillingUsageObservationInput{
		OperationId: op.OperationId, Source: "upstream", SourceRevision: &rev4,
		ActualQuota: 60, PayloadSummary: "terminal decrease",
	})
	require.ErrorIs(t, err, ErrBillingUsageObservationDecrease)
	assert.False(t, applied)
	require.NotNil(t, obs)
	assert.Equal(t, model.BillingObservationStatusRejected, obs.AppliedStatus)
	require.NoError(t, db.First(final, final.Id).Error)
	assert.EqualValues(t, 70, final.ActualQuota)

	// Explicit reversal applies the downward correction, creates a negative
	// refund event and marks prior applied observations for the same source as
	// reversed.
	rev5 := int64(5)
	applied, obs, err = ApplyBillingUsageObservation(BillingUsageObservationInput{
		OperationId: op.OperationId, Source: "upstream", SourceRevision: &rev5,
		ActualQuota: 50, PayloadSummary: "explicit reversal",
		ExplicitReversal: true, ReversalReason: "upstream overcount correction",
	})
	require.NoError(t, err)
	require.True(t, applied)
	require.NotNil(t, obs)
	assert.Equal(t, model.BillingObservationStatusApplied, obs.AppliedStatus)
	require.NoError(t, db.First(final, final.Id).Error)
	assert.EqualValues(t, 50, final.ActualQuota)
	assert.Equal(t, model.BillingOperationStatusFinalized, final.Status)

	var walletAfter model.User
	require.NoError(t, db.First(&walletAfter, user.Id).Error)
	assert.EqualValues(t, 950, walletAfter.Quota)

	events := listRevenueEvents(t, op.OperationId)
	require.Len(t, events, 2)
	assert.Equal(t, model.BillingEventTypeFinal, events[0].EventType)
	assert.Equal(t, model.BillingEventTypeRefund, events[1].EventType)
	assert.EqualValues(t, -20, events[1].Amount)
	assert.Equal(t, "upstream overcount correction", events[1].AdjustmentReason)

	rows := listUsageObservations(t, op.OperationId)
	var appliedRows, reversedRows int
	for _, row := range rows {
		if row.Source != "upstream" {
			continue
		}
		switch row.AppliedStatus {
		case model.BillingObservationStatusApplied:
			appliedRows++
		case model.BillingObservationStatusReversed:
			reversedRows++
		}
	}
	assert.Equal(t, 1, appliedRows)
	assert.GreaterOrEqual(t, reversedRows, 1)
}

func TestUsageObservationSequenceOutOfOrder(t *testing.T) {
	db, seller, user := setupBillingOperationTestDB(t)
	center := createRevenueTenant(t, db, "center", model.TenantTypeComputeCenter)
	seedCenterOnlyRevenueRule(t, db, seller.Id, center.Id)
	creditTestWallet(t, seller.Id, user.Id, model.WalletLotSourceCustomerPaid, "paid:usage-out-of-order", 1, 100)

	info := revenueRelayInfo(seller.Id, user.Id, center.Id, 10)
	info.OperationId = "op:usage-out-of-order"
	info.BillingMaxChargeQuota = int64Ptr(10)
	op, _, err := StartBillingOperation(info, 10)
	require.NoError(t, err)

	aSeq, err := ReserveBillingUsageObservationSequence(op.OperationId, "poll")
	require.NoError(t, err)
	bSeq, err := ReserveBillingUsageObservationSequence(op.OperationId, "poll")
	require.NoError(t, err)

	// B (seq 2) returns first and applies.
	applied, _, err := ApplyBillingUsageObservation(BillingUsageObservationInput{
		OperationId: op.OperationId, Source: "poll", ObservationSequence: bSeq, ActualQuota: 8,
	})
	require.NoError(t, err)
	require.True(t, applied)

	// A (seq 1) returns late and must not overwrite B's newer result.
	applied, obs, err := ApplyBillingUsageObservation(BillingUsageObservationInput{
		OperationId: op.OperationId, Source: "poll", ObservationSequence: aSeq, ActualQuota: 5,
	})
	require.ErrorIs(t, err, ErrBillingUsageObservationStale)
	assert.False(t, applied)
	require.NotNil(t, obs)
	assert.Equal(t, model.BillingObservationStatusRejected, obs.AppliedStatus)
	require.NoError(t, db.First(op, op.Id).Error)
	assert.EqualValues(t, 8, op.ActualQuota)

	// Higher sequence still decreases only with an explicit reversal.
	cSeq, err := ReserveBillingUsageObservationSequence(op.OperationId, "poll")
	require.NoError(t, err)
	_, _, err = ApplyBillingUsageObservation(BillingUsageObservationInput{
		OperationId: op.OperationId, Source: "poll", ObservationSequence: cSeq, ActualQuota: 6,
	})
	require.ErrorIs(t, err, ErrBillingUsageObservationDecrease)
	require.NoError(t, db.First(op, op.Id).Error)
	assert.EqualValues(t, 8, op.ActualQuota)

	dSeq, err := ReserveBillingUsageObservationSequence(op.OperationId, "poll")
	require.NoError(t, err)
	applied, _, err = ApplyBillingUsageObservation(BillingUsageObservationInput{
		OperationId: op.OperationId, Source: "poll", ObservationSequence: dSeq, ActualQuota: 6,
		ExplicitReversal: true, ReversalReason: "poll correction",
	})
	require.NoError(t, err)
	require.True(t, applied)
	require.NoError(t, db.First(op, op.Id).Error)
	assert.EqualValues(t, 6, op.ActualQuota)
}

func TestUsageObservationApplyFailureRollsBackAndRecordsRejected(t *testing.T) {
	db, seller, user := setupBillingOperationTestDB(t)
	center := createRevenueTenant(t, db, "center", model.TenantTypeComputeCenter)
	seedCenterOnlyRevenueRule(t, db, seller.Id, center.Id)
	creditTestWallet(t, seller.Id, user.Id, model.WalletLotSourceCustomerPaid, "paid:usage-rollback", 1, 1000)

	info := revenueRelayInfo(seller.Id, user.Id, center.Id, 120)
	info.OperationId = "op:usage-rollback"
	info.BillingMaxChargeQuota = int64Ptr(120)
	op, _, err := StartBillingOperation(info, 120)
	require.NoError(t, err)
	prepared, freezeErr := PrepareBillingOperationWithProvider(op.OperationId, 120, "", center.Id)
	require.NoError(t, freezeErr)
	require.Equal(t, model.BillingOperationStatusSettling, prepared.Status)
	final, err := FinalizeBillingOperation(op.OperationId)
	require.NoError(t, err)
	require.Equal(t, model.BillingOperationStatusFinalized, final.Status)
	require.EqualValues(t, 120, final.ActualQuota)

	conflictSeq := final.NextSettlementSeq
	_, err = model.CreateBillingOutboxTx(db, final.OperationId, conflictSeq, "{}")
	require.NoError(t, err)

	var userBefore model.User
	require.NoError(t, db.First(&userBefore, user.Id).Error)
	var lotBefore model.WalletFundingLot
	require.NoError(t, db.Where("tenant_id = ? AND user_id = ?", seller.Id, user.Id).First(&lotBefore).Error)
	var movementCountBefore int64
	require.NoError(t, db.Model(&model.BillingFundingMovement{}).Where("operation_id = ?", final.OperationId).Count(&movementCountBefore).Error)

	applied, obs, err := ApplyBillingUsageObservation(BillingUsageObservationInput{
		OperationId: final.OperationId, Source: "upstream",
		ActualQuota: 100, PayloadSummary: "adjust to 100",
		ExplicitReversal: true, ReversalReason: "overcount",
	})
	require.ErrorIs(t, err, model.ErrBillingFundingPayloadMismatch)
	assert.False(t, applied)
	require.NotNil(t, obs)
	assert.Equal(t, model.BillingObservationStatusRejected, obs.AppliedStatus)

	var userAfter model.User
	require.NoError(t, db.First(&userAfter, user.Id).Error)
	assert.Equal(t, userBefore.Quota, userAfter.Quota)
	var lotAfter model.WalletFundingLot
	require.NoError(t, db.First(&lotAfter, lotBefore.Id).Error)
	assert.Equal(t, lotBefore.RemainingQuota, lotAfter.RemainingQuota)
	assert.Equal(t, lotBefore.CommissionableRemaining, lotAfter.CommissionableRemaining)

	var movementCountAfter int64
	require.NoError(t, db.Model(&model.BillingFundingMovement{}).Where("operation_id = ?", final.OperationId).Count(&movementCountAfter).Error)
	assert.Equal(t, movementCountBefore, movementCountAfter)

	var outboxAfter model.BillingOutbox
	require.NoError(t, db.Where("operation_id = ? AND settlement_sequence = ?", final.OperationId, conflictSeq).First(&outboxAfter).Error)
	assert.Equal(t, "{}", outboxAfter.Payload)
	assert.Equal(t, model.BillingOutboxStatusPending, outboxAfter.Status)

	var opAfter model.BillingOperation
	require.NoError(t, db.First(&opAfter, final.Id).Error)
	assert.EqualValues(t, 120, opAfter.ActualQuota)
	assert.Equal(t, model.BillingOperationStatusFinalized, opAfter.Status)
	assert.Len(t, listRevenueEvents(t, final.OperationId), 1)
}

func mustUsageQuota(t *testing.T, obs *model.BillingUsageObservation) int64 {
	t.Helper()
	quota, ok := ParseBillingUsageCumulativeQuota(obs.CumulativeUsage)
	require.True(t, ok)
	return quota
}
