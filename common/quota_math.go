package common

import (
	"fmt"
	"math"

	"github.com/shopspring/decimal"
)

// Quota conversions share one JavaScript-safe 64-bit domain. Billing paths use
// strict conversion to reject overflow; display paths may retain saturation.
const (
	MaxQuota       int64 = 1<<53 - 1
	MinQuota       int64 = -(1<<53 - 1)
	MaxWalletQuota int64 = 1<<53 - 1
)

// ValidateWalletQuota enforces both bounds shared by wallet mutations.
func ValidateWalletQuota(quota int64) error {
	if quota > MaxWalletQuota || quota < -MaxWalletQuota {
		return fmt.Errorf("wallet quota must be between %d and %d", -MaxWalletQuota, MaxWalletQuota)
	}
	return nil
}

// QuotaClampKind identifies why a quota conversion had to be saturated.
type QuotaClampKind string

const (
	QuotaClampOverflow  QuotaClampKind = "overflow"
	QuotaClampUnderflow QuotaClampKind = "underflow"
	QuotaClampNaN       QuotaClampKind = "nan"
)

// QuotaClamp describes a conversion whose input fell outside the supported
// range (or was NaN) and was therefore clamped.
type QuotaClamp struct {
	Op       string         `json:"op"`
	Kind     QuotaClampKind `json:"kind"`
	Original float64        `json:"original"`
	Clamped  int64          `json:"clamped"`
}

func (c *QuotaClamp) Error() string {
	if c == nil {
		return ""
	}
	return fmt.Sprintf("quota conversion (%s) %s: original=%g, clamped=%d", c.Op, c.Kind, c.Original, c.Clamped)
}

// AuditMap renders the marker stored under a log's quota_saturation field.
func (c *QuotaClamp) AuditMap() map[string]any {
	if c == nil {
		return nil
	}
	return map[string]any{
		"op":       c.Op,
		"kind":     c.Kind,
		"original": c.Original,
		"clamped":  c.Clamped,
	}
}

func saturateQuota(value float64, op string) (int64, *QuotaClamp) {
	return saturateQuotaBounded(value, op, MaxQuota, MinQuota)
}

func saturateQuotaBounded(value float64, op string, maxQuota int64, minQuota int64) (int64, *QuotaClamp) {
	var clamp *QuotaClamp
	switch {
	case math.IsNaN(value):
		clamp = &QuotaClamp{Op: op, Kind: QuotaClampNaN, Original: value, Clamped: 0}
	case value >= float64(maxQuota) || math.IsInf(value, 1):
		clamp = &QuotaClamp{Op: op, Kind: QuotaClampOverflow, Original: value, Clamped: maxQuota}
	case value <= float64(minQuota) || math.IsInf(value, -1):
		clamp = &QuotaClamp{Op: op, Kind: QuotaClampUnderflow, Original: value, Clamped: minQuota}
	default:
		return int64(value), nil
	}
	SysError(clamp.Error())
	return clamp.Clamped, clamp
}

func saturateDecimalBounded(d decimal.Decimal, op string, maxQuota int64, minQuota int64) (int64, *QuotaClamp) {
	rounded := d.Round(0)
	var clamp *QuotaClamp
	switch {
	case rounded.Cmp(decimal.NewFromInt(maxQuota)) > 0:
		original, _ := rounded.Float64()
		clamp = &QuotaClamp{Op: op, Kind: QuotaClampOverflow, Original: original, Clamped: maxQuota}
	case rounded.Cmp(decimal.NewFromInt(minQuota)) < 0:
		original, _ := rounded.Float64()
		clamp = &QuotaClamp{Op: op, Kind: QuotaClampUnderflow, Original: original, Clamped: minQuota}
	default:
		// The bounds are checked before IntPart, so conversion cannot wrap.
		return rounded.IntPart(), nil
	}
	SysError(clamp.Error())
	return clamp.Clamped, clamp
}

func strictQuota(quota int64, clamp *QuotaClamp) (int64, error) {
	if clamp != nil {
		return 0, clamp
	}
	return quota, nil
}

// QuotaFromFloat truncates toward zero with saturation.
func QuotaFromFloat(value float64) int64 {
	quota, _ := QuotaFromFloatChecked(value)
	return quota
}

func QuotaFromFloatChecked(value float64) (int64, *QuotaClamp) {
	return saturateQuota(value, "QuotaFromFloat")
}

func QuotaFromFloatStrict(value float64) (int64, error) {
	return strictQuota(QuotaFromFloatChecked(value))
}

// QuotaRound rounds half away from zero with saturation.
func QuotaRound(value float64) int64 {
	quota, _ := QuotaRoundChecked(value)
	return quota
}

func QuotaRoundChecked(value float64) (int64, *QuotaClamp) {
	return saturateQuota(math.Round(value), "QuotaRound")
}

func QuotaRoundStrict(value float64) (int64, error) {
	return strictQuota(QuotaRoundChecked(value))
}

// QuotaFromDecimal rounds half away from zero with saturation.
func QuotaFromDecimal(d decimal.Decimal) int64 {
	quota, _ := QuotaFromDecimalChecked(d)
	return quota
}

func QuotaFromDecimalChecked(d decimal.Decimal) (int64, *QuotaClamp) {
	return saturateDecimalBounded(d, "QuotaFromDecimal", MaxQuota, MinQuota)
}

func QuotaFromDecimalStrict(d decimal.Decimal) (int64, error) {
	return strictQuota(QuotaFromDecimalChecked(d))
}

func WalletQuotaFromDecimalStrict(d decimal.Decimal) (int64, error) {
	return strictQuota(saturateDecimalBounded(d, "WalletQuotaFromDecimal", MaxWalletQuota, -MaxWalletQuota))
}
