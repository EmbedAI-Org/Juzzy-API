package service

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTaskLateAdjustmentReusesOperation(t *testing.T) {
	db, tenant, user := setupBillingOperationTestDB(t)
	creditTestWallet(t, tenant.Id, user.Id, model.WalletLotSourceCustomerPaid, "topup:task-adjust", 100, 500000)

	info := testRelayInfo(tenant.Id, user.Id, 100)
	info.BillingMaxChargeQuota = int64Ptr(150)
	info.OperationId = "relay:task-adjust:1"
	op, _, err := StartBillingOperation(info, 100)
	require.NoError(t, err)

	if _, err := PrepareBillingOperationWithProvider(op.OperationId, 100, "", tenant.Id); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	finalized, err := FinalizeBillingOperation(op.OperationId)
	require.NoError(t, err)
	require.EqualValues(t, 100, finalized.ActualQuota)

	var userAfter model.User
	require.NoError(t, db.First(&userAfter, user.Id).Error)
	assert.EqualValues(t, 499900, userAfter.Quota)

	// Poll-time recalculation increases the charge: same operation id, a new
	// settlement sequence and an adjustment outbox row.
	adjusted, err := AdjustFinalizedBillingOperation(op.OperationId, 120, "recalculated from tokens")
	require.NoError(t, err)
	assert.Equal(t, model.BillingOperationStatusFinalized, adjusted.Status)
	assert.EqualValues(t, 120, adjusted.ActualQuota)
	assert.Equal(t, 2, adjusted.NextSettlementSeq)
	require.NoError(t, db.First(&userAfter, user.Id).Error)
	assert.EqualValues(t, 499880, userAfter.Quota)

	var outboxes []model.BillingOutbox
	require.NoError(t, db.Where("operation_id = ?", op.OperationId).Order("settlement_sequence asc").Find(&outboxes).Error)
	require.Len(t, outboxes, 2)
	assert.Contains(t, outboxes[0].Payload, `"event_type":"final"`)
	assert.Contains(t, outboxes[1].Payload, `"event_type":"adjustment"`)
	assert.Contains(t, outboxes[1].Payload, `"amount":20`)

	var movements []model.BillingFundingMovement
	require.NoError(t, db.Where("operation_id = ?", op.OperationId).Order("action_sequence asc").Find(&movements).Error)
	assert.Equal(t, model.BillingMovementAdjustment, movements[len(movements)-1].ActionType)

	// Replaying the same target must not write another movement or outbox row.
	replay, err := AdjustFinalizedBillingOperation(op.OperationId, 120, "recalculated from tokens")
	require.NoError(t, err)
	assert.EqualValues(t, 120, replay.ActualQuota)
	var outboxCount int64
	require.NoError(t, db.Model(&model.BillingOutbox{}).Where("operation_id = ?", op.OperationId).Count(&outboxCount).Error)
	assert.EqualValues(t, 2, outboxCount)
	require.NoError(t, db.First(&userAfter, user.Id).Error)
	assert.EqualValues(t, 499880, userAfter.Quota)

	// A late reduction refunds the difference back to the original lots.
	refunded, err := AdjustFinalizedBillingOperation(op.OperationId, 80, "task settle refund")
	require.NoError(t, err)
	assert.EqualValues(t, 80, refunded.ActualQuota)
	require.NoError(t, db.First(&userAfter, user.Id).Error)
	assert.EqualValues(t, 499920, userAfter.Quota)

	// Full failure refund resets the charge to zero.
	cancelled, err := AdjustFinalizedBillingOperation(op.OperationId, 0, "task failed")
	require.NoError(t, err)
	assert.EqualValues(t, 0, cancelled.ActualQuota)
	require.NoError(t, db.First(&userAfter, user.Id).Error)
	assert.EqualValues(t, 500000, userAfter.Quota)
}

func TestTaskLateAdjustmentCapsAtAvailableBalance(t *testing.T) {
	db, tenant, user := setupBillingOperationTestDB(t)
	creditTestWallet(t, tenant.Id, user.Id, model.WalletLotSourceCustomerPaid, "topup:task-cap", 1, 120)

	info := testRelayInfo(tenant.Id, user.Id, 100)
	info.BillingMaxChargeQuota = int64Ptr(100)
	info.OperationId = "relay:task-cap:1"
	op, _, err := StartBillingOperation(info, 100)
	require.NoError(t, err)
	if _, err := PrepareBillingOperationWithProvider(op.OperationId, 100, "", tenant.Id); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if _, err := FinalizeBillingOperation(op.OperationId); err != nil {
		t.Fatalf("finalize: %v", err)
	}

	// Only 20 quota remains; the rest is absorbed by the provider and never
	// becomes a receivable.
	adjusted, err := AdjustFinalizedBillingOperation(op.OperationId, 200, "late usage")
	require.NoError(t, err)
	assert.EqualValues(t, 120, adjusted.ActualQuota)
	assert.EqualValues(t, 80, adjusted.ProviderExcessQuota)
	assert.Zero(t, adjusted.FundingGapQuota)
	var recCount int64
	require.NoError(t, db.Model(&model.BillingReceivable{}).Count(&recCount).Error)
	assert.Zero(t, recCount)
}

func TestBillingCompensationIndependentTypes(t *testing.T) {
	db, tenant, user := setupBillingOperationTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.Log{}))
	prevLogDB := model.LOG_DB
	model.LOG_DB = db
	defer func() { model.LOG_DB = prevLogDB }()

	creditTestWallet(t, tenant.Id, user.Id, model.WalletLotSourceCustomerPaid, "topup:comp", 1, 50000)
	token := &model.Token{
		UserId:      user.Id,
		TenantId:    tenant.Id,
		Key:         "comp-token-" + common.GetRandomString(8),
		Name:        "comp-test",
		Status:      common.TokenStatusEnabled,
		ExpiredTime: -1,
		RemainQuota: 1000,
	}
	require.NoError(t, db.Create(token).Error)
	channel := &model.Channel{
		Name:             "comp-channel",
		Type:             1,
		Status:           common.ChannelStatusEnabled,
		Key:              "k",
		Models:           "test-model",
		Group:            "default",
		UsedQuota:        0,
		ProviderTenantId: tenant.Id,
	}
	require.NoError(t, db.Create(channel).Error)

	info := testRelayInfo(tenant.Id, user.Id, 100)
	info.BillingMaxChargeQuota = int64Ptr(150)
	info.OperationId = "relay:comp:1"
	info.TokenId = token.Id
	info.ChannelMeta = &relaycommon.ChannelMeta{ChannelId: channel.Id}
	op, _, err := StartBillingOperation(info, 100)
	require.NoError(t, err)
	if _, err := PrepareBillingOperationWithProvider(op.OperationId, 120, "", tenant.Id); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if _, err := FinalizeBillingOperation(op.OperationId); err != nil {
		t.Fatalf("finalize: %v", err)
	}

	// Token compensation ran right after commit: reserved 100, settled 120.
	var afterToken model.Token
	require.NoError(t, db.First(&afterToken, token.Id).Error)
	assert.EqualValues(t, 880, afterToken.RemainQuota)
	assert.EqualValues(t, 120, afterToken.UsedQuota)

	// Stats and consume log stayed pending: the request path writes the rich
	// log and stats explicitly. Simulate a crash right after the money commit.
	stored, err := model.FindBillingOperation(op.OperationId)
	require.NoError(t, err)
	assert.Equal(t, model.BillingCompensationDone, stored.TokenCompensationStatus)
	assert.NotEqual(t, model.BillingCompensationDone, stored.StatsCompensationStatus)
	assert.NotEqual(t, model.BillingCompensationDone, stored.ConsumeLogCompensationStatus)

	processed, err := RecoverPendingBillingCompensations(10)
	require.NoError(t, err)
	assert.Equal(t, 1, processed)

	var afterUser model.User
	require.NoError(t, db.First(&afterUser, user.Id).Error)
	assert.EqualValues(t, 120, afterUser.UsedQuota)
	assert.EqualValues(t, 1, afterUser.RequestCount)
	var afterChannel model.Channel
	require.NoError(t, db.First(&afterChannel, channel.Id).Error)
	assert.EqualValues(t, 120, afterChannel.UsedQuota)

	var logCount int64
	require.NoError(t, db.Model(&model.Log{}).Where("user_id = ? AND type = ?", user.Id, model.LogTypeConsume).Count(&logCount).Error)
	assert.EqualValues(t, 1, logCount)

	// Replay must neither re-apply token/stats nor write a second consume log.
	require.NoError(t, CompensateBillingToken(op.OperationId))
	require.NoError(t, CompensateBillingStats(op.OperationId, true))
	require.NoError(t, CompensateBillingConsumeLog(op.OperationId))
	processed, err = RecoverPendingBillingCompensations(10)
	require.NoError(t, err)
	assert.Zero(t, processed)
	require.NoError(t, db.First(&afterToken, token.Id).Error)
	assert.EqualValues(t, 120, afterToken.UsedQuota)
	assert.EqualValues(t, 880, afterToken.RemainQuota)
	require.NoError(t, db.First(&afterUser, user.Id).Error)
	assert.EqualValues(t, 120, afterUser.UsedQuota)
	assert.EqualValues(t, 1, afterUser.RequestCount)
	require.NoError(t, db.Model(&model.Log{}).Where("user_id = ? AND type = ?", user.Id, model.LogTypeConsume).Count(&logCount).Error)
	assert.EqualValues(t, 1, logCount)
}

func TestHardDeleteChannelBlockedByOpenBillingOperation(t *testing.T) {
	db, tenant, user := setupBillingOperationTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.Ability{}, &model.Task{}))
	creditTestWallet(t, tenant.Id, user.Id, model.WalletLotSourceCustomerPaid, "topup:del-chan", 1, 50000)

	channel := &model.Channel{
		Name:             "delete-guard",
		Type:             1,
		Status:           common.ChannelStatusEnabled,
		Key:              "k",
		Models:           "test-model",
		Group:            "default",
		ProviderTenantId: tenant.Id,
	}
	require.NoError(t, db.Create(channel).Error)

	info := testRelayInfo(tenant.Id, user.Id, 100)
	info.BillingMaxChargeQuota = int64Ptr(100)
	info.OperationId = "relay:delchan:1"
	info.ChannelMeta = &relaycommon.ChannelMeta{ChannelId: channel.Id}
	op, _, err := StartBillingOperation(info, 100)
	require.NoError(t, err)

	// Disabling the channel is allowed, but hard delete must wait until the
	// operation settles.
	require.NoError(t, db.Model(&model.Channel{}).Where("id = ?", channel.Id).Update("status", common.ChannelStatusManuallyDisabled).Error)
	assert.ErrorIs(t, model.HardDeleteChannel(channel.Id), model.ErrChannelInFlight)

	if _, err := PrepareBillingOperationWithProvider(op.OperationId, 50, "", tenant.Id); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if _, err := FinalizeBillingOperation(op.OperationId); err != nil {
		t.Fatalf("finalize: %v", err)
	}
	assert.NoError(t, model.HardDeleteChannel(channel.Id))
}

func TestRecoverySettlingRegistersGap(t *testing.T) {
	db, tenant, user := setupBillingOperationTestDB(t)
	creditTestWallet(t, tenant.Id, user.Id, model.WalletLotSourceCustomerPaid, "topup:recover-gap", 1, 115)
	require.NoError(t, db.Model(&model.WalletFundingLot{}).Where("user_id = ?", user.Id).Updates(map[string]any{
		"remaining_quota":          115,
		"issued_quota":             115,
		"commissionable_remaining": 115,
	}).Error)
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", user.Id).Update("quota", 115).Error)

	info := testRelayInfo(tenant.Id, user.Id, 115)
	info.OperationId = "relay:recover-gap:1"
	op, _, err := StartBillingOperation(info, 115)
	require.NoError(t, err)
	if _, err := PrepareBillingOperationWithProvider(op.OperationId, 120, "", tenant.Id); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	processed, err := RecoverPendingBillingOperations(10)
	require.NoError(t, err)
	assert.Equal(t, 1, processed)

	stored, err := model.FindBillingOperation(op.OperationId)
	require.NoError(t, err)
	assert.Equal(t, model.BillingOperationStatusFinalized, stored.Status)
	assert.EqualValues(t, 5, stored.FundingGapQuota)
	var rec model.BillingReceivable
	require.NoError(t, db.Where("operation_id = ?", op.OperationId).First(&rec).Error)
	assert.EqualValues(t, 5, rec.OutstandingQuota)
	var lastOrders int64
	require.NoError(t, db.Model(&model.BillingLastOrder{}).Where("user_id = ?", user.Id).Count(&lastOrders).Error)
	assert.Zero(t, lastOrders)

	// Completed operations are never recovered again.
	processed, err = RecoverPendingBillingOperations(10)
	require.NoError(t, err)
	assert.Zero(t, processed)
}
