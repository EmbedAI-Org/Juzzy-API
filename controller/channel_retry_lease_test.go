package controller

import (
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func retryLeaseChannelIDs(t *testing.T) []int {
	t.Helper()
	var leases []model.ChannelInFlight
	require.NoError(t, model.DB.Find(&leases).Error)
	ids := make([]int, 0, len(leases))
	for _, lease := range leases {
		ids = append(ids, lease.ChannelId)
	}
	return ids
}

func seedRetryLeaseChannels(t *testing.T, modelName string) int64 {
	t.Helper()
	tenantID := model.GetPlatformTenantId()
	require.NoError(t, model.DB.Create(&model.Model{ModelName: modelName, Status: 1}).Error)
	for i := 1; i <= 2; i++ {
		channel := model.Channel{
			Id:               i,
			Name:             modelName,
			Key:              "offline",
			ProviderTenantId: tenantID,
			Type:             constant.ChannelTypeOpenAI,
			Models:           modelName,
			Group:            "default",
			Status:           common.ChannelStatusEnabled,
			Priority:         common.GetPointer(int64(3 - i)),
			Weight:           common.GetPointer(uint(1)),
		}
		require.NoError(t, channel.Insert())
	}
	return tenantID
}

func TestRelayRetryRegistersAndReleasesInFlightLease(t *testing.T) {
	modelManagementDB(t, "sqlite", "")
	common.MemoryCacheEnabled = false
	const modelName = "qa-retry-lease"
	tenantID := seedRetryLeaseChannels(t, modelName)

	ctx := newPinRetryContext()
	common.SetContextKey(ctx, constant.ContextKeyUserGroup, "default")
	middleware.SetTenantContext(ctx, middleware.TenantContext{TenantID: tenantID, TenantType: "platform"})
	require.Nil(t, middleware.EnforceTenantModelPolicy(ctx, modelName))
	first, _, selectErr := service.SelectChannelForRequest(ctx, modelName, &service.RetryParam{
		Ctx: ctx, TokenGroup: "default", ModelName: modelName,
	})
	require.Nil(t, selectErr)
	require.NotNil(t, first)
	require.Nil(t, middleware.SetupContextForSelectedChannel(ctx, first, modelName))
	releaseFirst := model.RegisterChannelInFlight(first.Id)
	defer releaseFirst()

	retry := &service.RetryParam{Ctx: ctx, TokenGroup: "default", ModelName: modelName}
	retry.IncreaseRetry()
	info := &relaycommon.RelayInfo{
		ChannelMeta:     &relaycommon.ChannelMeta{},
		OriginModelName: modelName,
		UsingGroup:      "default",
	}
	second, getErr := getChannel(ctx, info, retry)
	require.Nil(t, getErr)
	require.NotNil(t, second)
	require.NotEqual(t, first.Id, second.Id)
	require.ElementsMatch(t, []int{first.Id, second.Id}, retryLeaseChannelIDs(t))

	_, disableErr := model.UpdateChannelStatusWithError(second.Id, "", common.ChannelStatusManuallyDisabled, "qa")
	require.NoError(t, disableErr)
	require.ErrorIs(t, model.HardDeleteChannel(second.Id), model.ErrChannelInFlight)

	// Relay defers ReleaseRetryChannelInFlight; callers must be able to release
	// explicitly and the release must be idempotent.
	ReleaseRetryChannelInFlight(ctx)
	ReleaseRetryChannelInFlight(ctx)
	require.Equal(t, []int{first.Id}, retryLeaseChannelIDs(t))
	require.NoError(t, model.HardDeleteChannel(second.Id))
}

func TestTaskRetryRegistersAndReleasesInFlightLease(t *testing.T) {
	modelManagementDB(t, "sqlite", "")
	common.MemoryCacheEnabled = false
	previousRetryTimes := common.RetryTimes
	previousLogConsume := common.LogConsumeEnabled
	common.RetryTimes = 1
	common.LogConsumeEnabled = false
	t.Cleanup(func() {
		common.RetryTimes = previousRetryTimes
		common.LogConsumeEnabled = previousLogConsume
	})

	const modelName = "qa-task-retry-lease"
	tenantID := seedRetryLeaseChannels(t, modelName)

	events := make([]string, 0, 4)
	billing := &taskSubmissionTestBilling{events: &events}
	c := taskSubmissionTestContext()
	common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
	middleware.SetTenantContext(c, middleware.TenantContext{TenantID: tenantID, TenantType: "platform"})
	info := &relaycommon.RelayInfo{
		UserId:          1,
		UsingGroup:      "default",
		TokenGroup:      "default",
		OriginModelName: modelName,
		Billing:         billing,
		TaskRelayInfo:   &relaycommon.TaskRelayInfo{PublicTaskID: "task_retry_lease"},
		ChannelMeta:     &relaycommon.ChannelMeta{},
	}

	var firstChannelID int
	releaseFirst := func() {}
	attempts := 0
	var secondChannelID int
	outcome, taskErr := executeTaskSubmissionWith(c, info, func(c *gin.Context, _ *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *dto.TaskError) {
		attempts++
		channelID := c.GetInt(string(constant.ContextKeyChannelId))
		if attempts == 1 {
			firstChannelID = channelID
			// The distributor middleware holds the first attempt's lease for
			// the lifetime of the request.
			releaseFirst = model.RegisterChannelInFlight(channelID)
			return nil, &dto.TaskError{StatusCode: http.StatusInternalServerError, Message: "upstream failed"}
		}
		secondChannelID = channelID
		require.NotEqual(t, firstChannelID, secondChannelID)
		require.ElementsMatch(t, []int{firstChannelID, secondChannelID}, retryLeaseChannelIDs(t))
		_, err := model.UpdateChannelStatusWithError(secondChannelID, "", common.ChannelStatusManuallyDisabled, "qa")
		require.NoError(t, err)
		require.ErrorIs(t, model.HardDeleteChannel(secondChannelID), model.ErrChannelInFlight)
		return &relay.TaskSubmitResult{
			UpstreamTaskID: "upstream_retry_lease",
			Platform:       constant.TaskPlatform("plugin"),
		}, nil
	})
	defer releaseFirst()

	require.Equal(t, 2, attempts)
	require.Nil(t, taskErr)
	require.NotNil(t, outcome)
	require.Equal(t, []int{firstChannelID}, retryLeaseChannelIDs(t))
	require.NoError(t, model.HardDeleteChannel(secondChannelID))

	releaseFirst()
	require.Empty(t, retryLeaseChannelIDs(t))
}
