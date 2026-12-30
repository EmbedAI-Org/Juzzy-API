package service

import (
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestQuotaToMicroMinor(t *testing.T) {
	value, err := QuotaToMicroMinor(1, 500000)
	require.NoError(t, err)
	assert.EqualValues(t, 200, value)

	value, err = QuotaToMicroMinor(-1, 500000)
	require.NoError(t, err)
	assert.EqualValues(t, -200, value)

	// 1 quota at 3 quota per CNY: 100*1e6/3 = 33333333.333... rounds to 33333333,
	// 2 quota rounds up to 66666667.
	value, err = QuotaToMicroMinor(1, 3)
	require.NoError(t, err)
	assert.EqualValues(t, 33333333, value)
	value, err = QuotaToMicroMinor(2, 3)
	require.NoError(t, err)
	assert.EqualValues(t, 66666667, value)
	value, err = QuotaToMicroMinor(-2, 3)
	require.NoError(t, err)
	assert.EqualValues(t, -66666667, value)
}

func TestLargestRemainder(t *testing.T) {
	shares, err := AllocateLargestRemainder(200, []MicroMinorRuleItem{
		{BeneficiaryId: 1, RuleItemId: 11, RatioBps: 2000, SortOrder: 0},
		{BeneficiaryId: 2, RuleItemId: 12, RatioBps: 8000, SortOrder: 1},
	})
	require.NoError(t, err)
	require.Len(t, shares, 2)
	assert.EqualValues(t, 40, shares[0].PayableMicro)
	assert.EqualValues(t, 160, shares[1].PayableMicro)

	shares, err = AllocateLargestRemainder(200, []MicroMinorRuleItem{
		{BeneficiaryId: 1, RuleItemId: 11, RatioBps: 3300, SortOrder: 0},
		{BeneficiaryId: 2, RuleItemId: 12, RatioBps: 6700, SortOrder: 1},
	})
	require.NoError(t, err)
	require.Len(t, shares, 2)
	var sum int64
	for _, share := range shares {
		sum += share.PayableMicro
	}
	assert.EqualValues(t, 200, sum)
	assert.EqualValues(t, 66, shares[0].PayableMicro)
	assert.EqualValues(t, 134, shares[1].PayableMicro)

	// Negative allocation is symmetric.
	neg, err := AllocateLargestRemainder(-200, []MicroMinorRuleItem{
		{BeneficiaryId: 1, RuleItemId: 11, RatioBps: 3300, SortOrder: 0},
		{BeneficiaryId: 2, RuleItemId: 12, RatioBps: 6700, SortOrder: 1},
	})
	require.NoError(t, err)
	assert.EqualValues(t, -66, neg[0].PayableMicro)
	assert.EqualValues(t, -134, neg[1].PayableMicro)

	_, err = AllocateLargestRemainder(1, []MicroMinorRuleItem{
		{BeneficiaryId: 1, RuleItemId: 11, RatioBps: 5000, SortOrder: 0},
	})
	assert.ErrorIs(t, err, model.ErrSettlementRuleInvalid)
}

func TestMultiplyRatioRoundHalfAway(t *testing.T) {
	value, err := MultiplyRatioRoundHalfAway(10000, 6000)
	require.NoError(t, err)
	assert.EqualValues(t, 6000, value)
	value, err = MultiplyRatioRoundHalfAway(1, 5000)
	require.NoError(t, err)
	assert.EqualValues(t, 1, value)
	value, err = MultiplyRatioRoundHalfAway(-1, 5000)
	require.NoError(t, err)
	assert.EqualValues(t, -1, value)
	value, err = MultiplyRatioRoundHalfAway(3, 3333)
	require.NoError(t, err)
	assert.EqualValues(t, 1, value)
}

func TestLargestRemainderHighPrecision(t *testing.T) {
	items := []MicroMinorRuleItem{
		{BeneficiaryId: 1, RuleItemId: 11, RatioBps: 3333, SortOrder: 0},
		{BeneficiaryId: 2, RuleItemId: 12, RatioBps: 3333, SortOrder: 1},
		{BeneficiaryId: 3, RuleItemId: 13, RatioBps: 3334, SortOrder: 2},
	}
	for _, total := range []int64{9007199254740993, -9007199254740993} {
		shares, err := AllocateLargestRemainder(total, items)
		require.NoError(t, err)
		require.Len(t, shares, 3)
		var sum int64
		for _, share := range shares {
			sum += share.PayableMicro
		}
		assert.Equal(t, total, sum)
	}
	positive, err := AllocateLargestRemainder(9007199254740993, items)
	require.NoError(t, err)
	negative, err := AllocateLargestRemainder(-9007199254740993, items)
	require.NoError(t, err)
	for i := range positive {
		assert.Equal(t, positive[i].PayableMicro, -negative[i].PayableMicro)
	}
}
