package service

import (
	"context"
	"fmt"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupBillingCompensationFixture(t *testing.T) (*gorm.DB, *model.Tenant, *model.User, *model.Token, *model.Channel) {
	t.Helper()
	db, tenant, user := setupBillingOperationTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.Log{}))
	creditTestWallet(t, tenant.Id, user.Id, model.WalletLotSourceCustomerPaid, "topup:comp-worker", 1, 50000)

	token := &model.Token{
		UserId:      user.Id,
		TenantId:    tenant.Id,
		Key:         "comp-worker-token-" + common.GetRandomString(8),
		Name:        "comp-worker-test",
		Status:      common.TokenStatusEnabled,
		ExpiredTime: -1,
		RemainQuota: 1000,
	}
	require.NoError(t, db.Create(token).Error)
	channel := &model.Channel{
		Name:             "comp-worker-channel",
		Type:             1,
		Status:           common.ChannelStatusEnabled,
		Key:              "k",
		Models:           "test-model",
		Group:            "default",
		ProviderTenantId: tenant.Id,
	}
	require.NoError(t, db.Create(channel).Error)
	return db, tenant, user, token, channel
}

func compensationTestInfo(tenantID int64, userID, tokenID, channelID int, operationID string, estimated int64, maxCharge *int64) *relaycommon.RelayInfo {
	info := testRelayInfo(tenantID, userID, estimated)
	info.OperationId = operationID
	info.TokenId = tokenID
	info.BillingMaxChargeQuota = maxCharge
	info.ChannelMeta = &relaycommon.ChannelMeta{ChannelId: channelID}
	return info
}

func TestRecoverPendingBillingCompensationsSkipsInFlightOperations(t *testing.T) {
	db, tenant, user, token, channel := setupBillingCompensationFixture(t)
	info := compensationTestInfo(tenant.Id, user.Id, token.Id, channel.Id, "relay:comp-inflight:1", 100, int64Ptr(150))
	op, _, err := StartBillingOperation(info, 100)
	require.NoError(t, err)
	require.Equal(t, model.BillingOperationStatusOpen, op.Status)

	assertCompensationWorkerIgnoresInFlight := func(stage string) {
		t.Helper()
		processed, err := RecoverPendingBillingCompensations(10)
		require.NoError(t, err, stage)
		assert.Zero(t, processed, stage)

		var storedToken model.Token
		require.NoError(t, db.First(&storedToken, token.Id).Error)
		assert.EqualValues(t, 850, storedToken.RemainQuota, stage)
		assert.EqualValues(t, 150, storedToken.UsedQuota, stage)

		var storedUser model.User
		require.NoError(t, db.First(&storedUser, user.Id).Error)
		assert.Zero(t, storedUser.UsedQuota, stage)
		assert.Zero(t, storedUser.RequestCount, stage)

		var storedChannel model.Channel
		require.NoError(t, db.First(&storedChannel, channel.Id).Error)
		assert.Zero(t, storedChannel.UsedQuota, stage)

		var logs int64
		require.NoError(t, db.Model(&model.Log{}).Where("user_id = ? AND type = ?", user.Id, model.LogTypeConsume).Count(&logs).Error)
		assert.Zero(t, logs, stage)

		var storedOp model.BillingOperation
		require.NoError(t, db.Where("operation_id = ?", op.OperationId).First(&storedOp).Error)
		assert.Equal(t, model.BillingCompensationPending, storedOp.TokenCompensationStatus, stage)
		assert.Equal(t, model.BillingCompensationPending, storedOp.StatsCompensationStatus, stage)
		assert.Equal(t, model.BillingCompensationPending, storedOp.ConsumeLogCompensationStatus, stage)
	}

	// open: a long streaming request must never be compensated early.
	assertCompensationWorkerIgnoresInFlight("open")

	// settling: the money transaction is in progress and still owns the quotas.
	_, err = PrepareBillingOperationWithProvider(op.OperationId, 120, "", tenant.Id)
	require.NoError(t, err)
	var settling model.BillingOperation
	require.NoError(t, db.Where("operation_id = ?", op.OperationId).First(&settling).Error)
	require.Equal(t, model.BillingOperationStatusSettling, settling.Status)
	assertCompensationWorkerIgnoresInFlight("settling")

	// refunding: phase one of a failure refund committed; phase two still owns it.
	require.NoError(t, db.Model(&model.BillingOperation{}).Where("id = ?", op.Id).Update("status", model.BillingOperationStatusRefunding).Error)
	assertCompensationWorkerIgnoresInFlight("refunding")
}

func TestRecoverPendingBillingCompensationsRefundedSkipsStatsAndConsumeLog(t *testing.T) {
	db, tenant, user, token, channel := setupBillingCompensationFixture(t)
	info := compensationTestInfo(tenant.Id, user.Id, token.Id, channel.Id, "relay:comp-refunded:1", 100, int64Ptr(150))
	op, _, err := StartBillingOperation(info, 100)
	require.NoError(t, err)

	refunded, err := CancelBillingOperation(op.OperationId, "upstream failed")
	require.NoError(t, err)
	require.Equal(t, model.BillingOperationStatusRefunded, refunded.Status)

	// Token compensation already restored the pre-consumed quota right after
	// the refund committed. Stats and consume log are still pending.
	var storedToken model.Token
	require.NoError(t, db.First(&storedToken, token.Id).Error)
	assert.EqualValues(t, 1000, storedToken.RemainQuota)
	assert.Zero(t, storedToken.UsedQuota)

	processed, err := RecoverPendingBillingCompensations(10)
	require.NoError(t, err)
	assert.Equal(t, 1, processed)

	var storedUser model.User
	require.NoError(t, db.First(&storedUser, user.Id).Error)
	assert.Zero(t, storedUser.UsedQuota)
	assert.Zero(t, storedUser.RequestCount)
	var storedChannel model.Channel
	require.NoError(t, db.First(&storedChannel, channel.Id).Error)
	assert.Zero(t, storedChannel.UsedQuota)

	var logs int64
	require.NoError(t, db.Model(&model.Log{}).Where("user_id = ? AND type = ?", user.Id, model.LogTypeConsume).Count(&logs).Error)
	assert.Zero(t, logs, "refunded operations must not write a consume log")

	var storedOp model.BillingOperation
	require.NoError(t, db.Where("operation_id = ?", op.OperationId).First(&storedOp).Error)
	assert.Equal(t, model.BillingCompensationDone, storedOp.TokenCompensationStatus)
	assert.Equal(t, model.BillingCompensationDone, storedOp.StatsCompensationStatus)
	assert.Equal(t, model.BillingCompensationDone, storedOp.ConsumeLogCompensationStatus)

	processed, err = RecoverPendingBillingCompensations(10)
	require.NoError(t, err)
	assert.Zero(t, processed)
}

func TestRecoverPendingBillingCompensationsFailedWithoutPreConsume(t *testing.T) {
	db, tenant, user, token, channel := setupBillingCompensationFixture(t)
	info := compensationTestInfo(tenant.Id, user.Id, token.Id, channel.Id, "relay:comp-failed:1", 0, nil)
	op, _, err := StartBillingOperation(info, 0)
	require.NoError(t, err)
	require.Zero(t, op.PreConsumedQuota)

	failed, err := CancelBillingOperation(op.OperationId, "rejected before upstream")
	require.NoError(t, err)
	require.Equal(t, model.BillingOperationStatusFailed, failed.Status)

	processed, err := RecoverPendingBillingCompensations(10)
	require.NoError(t, err)
	assert.Equal(t, 1, processed)

	var storedToken model.Token
	require.NoError(t, db.First(&storedToken, token.Id).Error)
	assert.EqualValues(t, 1000, storedToken.RemainQuota)
	assert.Zero(t, storedToken.UsedQuota)
	var storedUser model.User
	require.NoError(t, db.First(&storedUser, user.Id).Error)
	assert.Zero(t, storedUser.UsedQuota)
	assert.Zero(t, storedUser.RequestCount)
	var logs int64
	require.NoError(t, db.Model(&model.Log{}).Where("user_id = ? AND type = ?", user.Id, model.LogTypeConsume).Count(&logs).Error)
	assert.Zero(t, logs, "failed operations must not write a consume log")
}

func TestCompensateBillingStatsUsesAtomicIncrement(t *testing.T) {
	db, tenant, user, token, channel := setupBillingCompensationFixture(t)
	info := compensationTestInfo(tenant.Id, user.Id, token.Id, channel.Id, "relay:comp-atomic:1", 100, int64Ptr(150))
	op, _, err := StartBillingOperation(info, 100)
	require.NoError(t, err)
	if _, err := PrepareBillingOperationWithProvider(op.OperationId, 120, "", tenant.Id); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if _, err := FinalizeBillingOperation(op.OperationId); err != nil {
		t.Fatalf("finalize: %v", err)
	}

	// Simulate other committed writers between any stale read and the update:
	// a read-modify-write implementation would overwrite these +10 increments.
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", user.Id).Updates(map[string]any{
		"used_quota":    1000,
		"request_count": 0,
	}).Error)
	require.NoError(t, db.Model(&model.Channel{}).Where("id = ?", channel.Id).Update("used_quota", 200).Error)

	armed := true
	fired := map[string]bool{}
	const callbackName = "test:concurrent_used_quota_increment"
	require.NoError(t, db.Callback().Update().Before("gorm:update").Register(callbackName, func(tx *gorm.DB) {
		if !armed {
			return
		}
		table := tx.Statement.Table
		var id int
		switch table {
		case "users":
			id = user.Id
		case "channels":
			id = channel.Id
		default:
			return
		}
		if fired[table] {
			return
		}
		fired[table] = true
		if _, err := tx.Statement.ConnPool.ExecContext(context.Background(),
			fmt.Sprintf("UPDATE %s SET used_quota = used_quota + 10 WHERE id = ?", table), id); err != nil {
			t.Errorf("inject concurrent update: %v", err)
		}
	}))
	t.Cleanup(func() { _ = db.Callback().Update().Remove(callbackName) })

	require.NoError(t, CompensateBillingStats(op.OperationId, true))
	armed = false

	var storedUser model.User
	require.NoError(t, db.First(&storedUser, user.Id).Error)
	assert.EqualValues(t, 1130, storedUser.UsedQuota, "the concurrent +10 increment must not be lost")
	assert.EqualValues(t, 1, storedUser.RequestCount)
	var storedChannel model.Channel
	require.NoError(t, db.First(&storedChannel, channel.Id).Error)
	assert.EqualValues(t, 330, storedChannel.UsedQuota, "channel used_quota must also be an atomic increment")

	// Replaying the same compensation must not apply the delta twice.
	require.NoError(t, CompensateBillingStats(op.OperationId, true))
	require.NoError(t, db.First(&storedUser, user.Id).Error)
	assert.EqualValues(t, 1130, storedUser.UsedQuota)
	require.NoError(t, db.First(&storedChannel, channel.Id).Error)
	assert.EqualValues(t, 330, storedChannel.UsedQuota)
}

func TestCompensateBillingStatsReportsChannelOverflow(t *testing.T) {
	db, tenant, user, token, channel := setupBillingCompensationFixture(t)
	info := compensationTestInfo(tenant.Id, user.Id, token.Id, channel.Id, "relay:comp-overflow:1", 100, int64Ptr(150))
	op, _, err := StartBillingOperation(info, 100)
	require.NoError(t, err)
	if _, err := PrepareBillingOperationWithProvider(op.OperationId, 120, "", tenant.Id); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if _, err := FinalizeBillingOperation(op.OperationId); err != nil {
		t.Fatalf("finalize: %v", err)
	}

	require.NoError(t, db.Model(&model.Channel{}).Where("id = ?", channel.Id).Update("used_quota", common.MaxQuota-5).Error)
	err = CompensateBillingStats(op.OperationId, true)
	require.ErrorIs(t, err, model.ErrWalletQuotaLimitExceeded)

	var storedChannel model.Channel
	require.NoError(t, db.First(&storedChannel, channel.Id).Error)
	assert.EqualValues(t, common.MaxQuota-5, storedChannel.UsedQuota)
	var storedUser model.User
	require.NoError(t, db.First(&storedUser, user.Id).Error)
	assert.Zero(t, storedUser.UsedQuota, "the overflowing stats transaction must roll back the user update")
	var storedOp model.BillingOperation
	require.NoError(t, db.Where("operation_id = ?", op.OperationId).First(&storedOp).Error)
	assert.Equal(t, model.BillingCompensationFailed, storedOp.StatsCompensationStatus)

	require.NoError(t, db.Model(&model.Channel{}).Where("id = ?", channel.Id).Update("used_quota", 0).Error)
	require.NoError(t, CompensateBillingStats(op.OperationId, true))
	require.NoError(t, db.First(&storedChannel, channel.Id).Error)
	assert.EqualValues(t, 120, storedChannel.UsedQuota)
	require.NoError(t, db.First(&storedUser, user.Id).Error)
	assert.EqualValues(t, 120, storedUser.UsedQuota)
	require.NoError(t, db.Where("operation_id = ?", op.OperationId).First(&storedOp).Error)
	assert.Equal(t, model.BillingCompensationDone, storedOp.StatsCompensationStatus)
}
