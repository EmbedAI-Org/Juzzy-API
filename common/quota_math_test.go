package common

import (
	"fmt"
	"math"
	"testing"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 2000 quota per call * n=18446744073686646784 overflows int64; the constant
// below reproduces that oversized product for the saturation checks.
const overflowingProduct = 2000 * 1.8446744073686647e19

func TestQuotaPerUnitConst(t *testing.T) {
	var quotaPerUnit int64 = QuotaPerUnit
	assert.Equal(t, int64(500000), quotaPerUnit)
	assert.Equal(t, int64(1<<53-1), MaxQuota)
	assert.Equal(t, MaxQuota, MaxWalletQuota)
	assert.Equal(t, -MaxQuota, MinQuota)
}

func TestStrictConvertOverflow(t *testing.T) {
	for _, value := range []float64{math.Inf(1), math.Inf(-1), math.NaN(), float64(MaxQuota), float64(MinQuota)} {
		quota, err := QuotaFromFloatStrict(value)
		require.Error(t, err)
		assert.Zero(t, quota)
	}
	for _, value := range []decimal.Decimal{
		decimal.NewFromInt(MaxQuota).Add(decimal.NewFromInt(1)),
		decimal.NewFromInt(MinQuota).Sub(decimal.NewFromInt(1)),
	} {
		quota, err := QuotaFromDecimalStrict(value)
		require.Error(t, err)
		assert.Zero(t, quota)
	}
}

func TestBigQuotaRoundTrip(t *testing.T) {
	for _, expected := range []int64{2_147_483_648, 5_000_000_000, MaxQuota} {
		actual, err := QuotaFromDecimalStrict(decimal.NewFromInt(expected))
		require.NoError(t, err)
		assert.Equal(t, expected, actual)
	}
}

// TestQuotaFromFloat guards the billing invariant that oversized quota
// products (e.g. price multiplied by a huge user-supplied count) saturate
// instead of wrapping into a negative charge (credit). QuotaFromFloat
// truncates toward zero.
func TestQuotaFromFloat(t *testing.T) {
	assert.EqualValues(t, 42, QuotaFromFloat(42.4))
	assert.EqualValues(t, 42, QuotaFromFloat(42.9))
	assert.EqualValues(t, -42, QuotaFromFloat(-42.9))
	assert.EqualValues(t, MaxQuota, QuotaFromFloat(float64(MaxQuota)+42))
	assert.EqualValues(t, MaxQuota, QuotaFromFloat(overflowingProduct))
	assert.EqualValues(t, MinQuota, QuotaFromFloat(-overflowingProduct))
	assert.EqualValues(t, MaxQuota, QuotaFromFloat(math.Inf(1)))
	assert.EqualValues(t, MinQuota, QuotaFromFloat(math.Inf(-1)))
	assert.EqualValues(t, 0, QuotaFromFloat(math.NaN()))
}

// TestQuotaRound checks half-away-from-zero rounding with the same
// saturation policy.
func TestQuotaRound(t *testing.T) {
	assert.EqualValues(t, 42, QuotaRound(41.5))
	assert.EqualValues(t, 43, QuotaRound(42.5))
	assert.EqualValues(t, -43, QuotaRound(-42.5))
	assert.EqualValues(t, MaxQuota, QuotaRound(float64(MaxQuota)+2))
	assert.EqualValues(t, MaxQuota, QuotaRound(overflowingProduct))
	assert.EqualValues(t, MinQuota, QuotaRound(-overflowingProduct))
	assert.EqualValues(t, 0, QuotaRound(math.NaN()))
}

// TestQuotaFromDecimal checks the decimal entry point rounds and saturates
// consistently with the float variants.
func TestQuotaFromDecimal(t *testing.T) {
	assert.EqualValues(t, 43, QuotaFromDecimal(decimal.NewFromFloat(42.5)))
	assert.EqualValues(t, 42, QuotaFromDecimal(decimal.NewFromFloat(41.7)))
	assert.EqualValues(t, MaxQuota, QuotaFromDecimal(decimal.NewFromInt(2000).Mul(decimal.NewFromFloat(1.8446744073686647e19))))
	assert.EqualValues(t, MinQuota, QuotaFromDecimal(decimal.NewFromInt(-2000).Mul(decimal.NewFromFloat(1.8446744073686647e19))))
}

// TestQuotaFromFloatChecked verifies the clamp descriptor is nil in range and
// carries the correct kind/clamped value on saturation, so billing callers can
// audit the event.
func TestQuotaFromFloatChecked(t *testing.T) {
	quota, clamp := QuotaFromFloatChecked(42.9)
	assert.EqualValues(t, 42, quota)
	assert.Nil(t, clamp)

	quota, clamp = QuotaFromFloatChecked(overflowingProduct)
	assert.EqualValues(t, MaxQuota, quota)
	if assert.NotNil(t, clamp) {
		assert.EqualValues(t, "QuotaFromFloat", clamp.Op)
		assert.EqualValues(t, QuotaClampOverflow, clamp.Kind)
		assert.EqualValues(t, MaxQuota, clamp.Clamped)
	}

	quota, clamp = QuotaFromFloatChecked(-overflowingProduct)
	assert.EqualValues(t, MinQuota, quota)
	if assert.NotNil(t, clamp) {
		assert.EqualValues(t, QuotaClampUnderflow, clamp.Kind)
		assert.EqualValues(t, MinQuota, clamp.Clamped)
	}

	quota, clamp = QuotaFromFloatChecked(math.NaN())
	assert.EqualValues(t, 0, quota)
	if assert.NotNil(t, clamp) {
		assert.EqualValues(t, QuotaClampNaN, clamp.Kind)
		assert.EqualValues(t, 0, clamp.Clamped)
	}
}

func TestQuotaFromFloatStrictReturnsTypedClampError(t *testing.T) {
	quota, err := QuotaFromFloatStrict(42.9)
	require.NoError(t, err)
	assert.EqualValues(t, 42, quota)

	quota, err = QuotaFromFloatStrict(overflowingProduct)
	assert.Zero(t, quota)
	var clamp *QuotaClamp
	require.ErrorAs(t, err, &clamp)
	assert.EqualValues(t, QuotaClampOverflow, clamp.Kind)
	assert.EqualValues(t, MaxQuota, clamp.Clamped)
	assert.ErrorContains(t, err, "QuotaFromFloat")
	assert.ErrorContains(t, err, "overflow")
	assert.ErrorContains(t, err, "original=")
	assert.ErrorContains(t, err, fmt.Sprintf("clamped=%d", MaxQuota))
}

// TestQuotaRoundChecked verifies the rounding entry point reports clamps the
// same way.
func TestQuotaRoundChecked(t *testing.T) {
	quota, clamp := QuotaRoundChecked(42.5)
	assert.EqualValues(t, 43, quota)
	assert.Nil(t, clamp)

	quota, clamp = QuotaRoundChecked(overflowingProduct)
	assert.EqualValues(t, MaxQuota, quota)
	if assert.NotNil(t, clamp) {
		assert.EqualValues(t, "QuotaRound", clamp.Op)
		assert.EqualValues(t, QuotaClampOverflow, clamp.Kind)
	}
}

// TestQuotaFromDecimalChecked verifies the decimal entry point reports clamps.
func TestQuotaFromDecimalChecked(t *testing.T) {
	quota, clamp := QuotaFromDecimalChecked(decimal.NewFromFloat(41.7))
	assert.EqualValues(t, 42, quota)
	assert.Nil(t, clamp)

	quota, clamp = QuotaFromDecimalChecked(decimal.NewFromInt(2000).Mul(decimal.NewFromFloat(1.8446744073686647e19)))
	assert.EqualValues(t, MaxQuota, quota)
	if assert.NotNil(t, clamp) {
		assert.EqualValues(t, "QuotaFromDecimal", clamp.Op)
		assert.EqualValues(t, QuotaClampOverflow, clamp.Kind)
	}
}

func TestWalletQuotaFromDecimalStrict(t *testing.T) {
	quota, err := WalletQuotaFromDecimalStrict(decimal.NewFromInt(4_294_500_000))
	require.NoError(t, err)
	assert.EqualValues(t, 4_294_500_000, quota)

	quota, err = WalletQuotaFromDecimalStrict(decimal.NewFromInt(MaxWalletQuota))
	require.NoError(t, err)
	assert.EqualValues(t, MaxWalletQuota, quota)

	quota, err = WalletQuotaFromDecimalStrict(decimal.NewFromInt(MaxWalletQuota + 1))
	assert.Zero(t, quota)
	var clamp *QuotaClamp
	require.ErrorAs(t, err, &clamp)
	assert.EqualValues(t, "WalletQuotaFromDecimal", clamp.Op)
	assert.EqualValues(t, QuotaClampOverflow, clamp.Kind)
}
