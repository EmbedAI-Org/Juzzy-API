package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEnsureChannelProviderTenant(t *testing.T) {
	f := setupPhase05ModelTest(t)
	ch := &Channel{Name: "platform-default", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Models: "m", Group: "default"}
	require.NoError(t, EnsureChannelProviderTenant(ch))
	assert.Equal(t, f.platformID, ch.ProviderTenantId)

	bad := &Channel{Name: "bad", ProviderTenantId: 999999}
	assert.ErrorIs(t, EnsureChannelProviderTenant(bad), ErrChannelProviderInvalid)
	zero := &Channel{Name: "bad"}
	zero.ProviderTenantId = -1
	assert.ErrorIs(t, zero.Insert(), ErrChannelProviderInvalid)
}

func TestChannelSingleEnabledLifecycle(t *testing.T) {
	f := setupPhase05ModelTest(t)
	oldCache := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = false
	t.Cleanup(func() { common.MemoryCacheEnabled = oldCache })

	a := &Channel{Name: "center-a", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Models: "m1", Group: "default", ProviderTenantId: f.center.Id}
	require.NoError(t, a.Insert())

	// A second enabled channel for the same center is rejected.
	b := &Channel{Name: "center-b", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Models: "m1", Group: "default", ProviderTenantId: f.center.Id}
	assert.ErrorIs(t, b.Insert(), ErrChannelSingleEnabled)

	// Disable A, then creating enabled B succeeds.
	changed, err := UpdateChannelStatusWithError(a.Id, "", common.ChannelStatusManuallyDisabled, "replace")
	require.NoError(t, err)
	require.True(t, changed)
	require.NoError(t, b.Insert())
	assert.NotZero(t, b.Id)

	// While B is enabled, restoring A must be rejected.
	changed, err = UpdateChannelStatusWithError(a.Id, "", common.ChannelStatusEnabled, "restore")
	assert.ErrorIs(t, err, ErrChannelSingleEnabled)
	assert.False(t, changed)

	// Disable B, then A can be restored.
	changed, err = UpdateChannelStatusWithError(b.Id, "", common.ChannelStatusManuallyDisabled, "replace")
	require.NoError(t, err)
	require.True(t, changed)
	changed, err = UpdateChannelStatusWithError(a.Id, "", common.ChannelStatusEnabled, "restore")
	require.NoError(t, err)
	require.True(t, changed)

	// Another center is independent.
	other := &Channel{Name: "center2-a", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Models: "m1", Group: "default", ProviderTenantId: f.center2.Id}
	require.NoError(t, other.Insert())

	// Platform channels are not limited to one enabled channel.
	p1 := &Channel{Name: "platform-1", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Models: "m1", Group: "default", ProviderTenantId: f.platformID}
	p2 := &Channel{Name: "platform-2", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Models: "m1", Group: "default", ProviderTenantId: f.platformID}
	require.NoError(t, p1.Insert())
	require.NoError(t, p2.Insert())
}

func TestChannelHardDeleteGuard(t *testing.T) {
	f := setupPhase05ModelTest(t)
	oldCache := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = false
	t.Cleanup(func() { common.MemoryCacheEnabled = oldCache })
	ResetChannelInFlightRequestsForTest()
	t.Cleanup(ResetChannelInFlightRequestsForTest)

	// Enabled channels cannot be hard-deleted.
	enabled := &Channel{Name: "center-del-enabled", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Models: "del-model", Group: "default", ProviderTenantId: f.center.Id}
	require.NoError(t, enabled.Insert())
	assert.ErrorIs(t, HardDeleteChannel(enabled.Id), ErrChannelHardDeleteDisabled)

	// Disabled with an in-flight task is rejected.
	disabled := &Channel{Name: "center-del-disabled", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusManuallyDisabled, Models: "del-model", Group: "default", ProviderTenantId: f.center.Id}
	require.NoError(t, disabled.Insert())
	task := Task{TaskID: "t-1", Platform: constant.TaskPlatform("suno"), UserId: 1, Group: "default", ChannelId: disabled.Id, Status: TaskStatusQueued}
	require.NoError(t, DB.Create(&task).Error)
	assert.ErrorIs(t, HardDeleteChannel(disabled.Id), ErrChannelInFlight)

	// A local in-flight request also blocks deletion.
	require.NoError(t, DB.Model(&Task{}).Where("id = ?", task.ID).Update("status", TaskStatusSuccess).Error)
	release := RegisterChannelInFlight(disabled.Id)
	assert.ErrorIs(t, HardDeleteChannel(disabled.Id), ErrChannelInFlight)
	release()

	// History logs keep their channel snapshot after the channel is removed.
	require.NoError(t, DB.Create(&Log{
		UserId: 1, CreatedAt: common.GetTimestamp(), Type: LogTypeConsume, ModelName: "del-model",
		ChannelId: disabled.Id, ChannelNameSnapshot: disabled.Name, ChannelTypeSnapshot: disabled.Type,
		ProviderTenantId: f.center.Id, Content: "snapshot",
	}).Error)

	require.NoError(t, HardDeleteChannel(disabled.Id))
	var count int64
	require.NoError(t, DB.Model(&Channel{}).Where("id = ?", disabled.Id).Count(&count).Error)
	assert.Zero(t, count)
	var logRow Log
	require.NoError(t, DB.Where("channel_id = ?", disabled.Id).First(&logRow).Error)
	assert.Equal(t, disabled.Name, logRow.ChannelNameSnapshot)
	assert.Equal(t, disabled.Type, logRow.ChannelTypeSnapshot)
	assert.Equal(t, f.center.Id, logRow.ProviderTenantId)

	// Batch delete guard rejects the whole batch when one channel is enabled.
	batch := &Channel{Name: "center-del-batch", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusManuallyDisabled, Models: "del-model", Group: "default", ProviderTenantId: f.center2.Id}
	require.NoError(t, batch.Insert())
	_, err := BatchDeleteChannels([]int{enabled.Id, batch.Id})
	assert.ErrorIs(t, err, ErrChannelHardDeleteDisabled)
	require.NoError(t, DB.Model(&Channel{}).Where("id = ?", batch.Id).Count(&count).Error)
	assert.EqualValues(t, 1, count)
}
