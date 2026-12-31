package service

import (
	"context"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRecalculateTaskQuotaByTokensUsesFrozenContext(t *testing.T) {
	previous := ratio_setting.ModelRatio2JSONString()
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"test-model":7}`))
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(previous))
	})

	truncate(t)
	seedUser(t, 35, 10_000)
	task := &model.Task{
		UserId: 35,
		Status: model.TaskStatusSuccess,
		Group:  "default",
		PrivateData: model.TaskPrivateData{
			BillingContext: &model.TaskBillingContext{
				ModelRatio:      2,
				GroupRatio:      2,
				OtherRatios:     map[string]float64{"duration": 1.5},
				OriginModelName: "test-model",
			},
		},
	}
	ok := RecalculateTaskQuotaByTokens(context.Background(), task, 100)
	require.True(t, ok)
	// 100 * 2 * 2 * 1.5 = 600, independent of the global ratio (7).
	assert.EqualValues(t, 600, task.Quota)
}

func TestRecalculateTaskQuotaByTokensSkipsExpressionTasks(t *testing.T) {
	task := &model.Task{
		Status: model.TaskStatusSuccess,
		Group:  "default",
		PrivateData: model.TaskPrivateData{
			BillingContext: &model.TaskBillingContext{
				ModelRatio:      2,
				GroupRatio:      1,
				TieredSnapshot:  &billingexpr.BillingSnapshot{},
				OriginModelName: "test-model",
			},
		},
	}
	assert.False(t, RecalculateTaskQuotaByTokens(context.Background(), task, 100))
}
