package model

import (
	"errors"
	"math/big"
	"strings"

	"github.com/QuantumNous/new-api/common"
)

const (
	MicroMinorScale     int64 = 1_000_000
	CNCMinorPerMajor    int64 = 100
	RatioBpsDenominator int64 = 10000
)

var ErrMicroMinorOverflow = errors.New("micro_minor amount overflows int64")

// QuotaToMicroMinor converts a signed quota amount to CNY micro_minor:
//
//	quota * 100 * 1_000_000 / quota_per_unit
//
// with half-away-from-zero rounding when the division is not exact.
func QuotaToMicroMinor(quota, quotaPerUnit int64) (int64, error) {
	if quotaPerUnit <= 0 {
		quotaPerUnit = int64(common.QuotaPerUnit)
	}
	if quota == 0 {
		return 0, nil
	}
	numerator := new(big.Int).Mul(big.NewInt(quota), big.NewInt(CNCMinorPerMajor*MicroMinorScale))
	denominator := big.NewInt(quotaPerUnit)
	quotient, remainder := new(big.Int), new(big.Int)
	quotient.QuoRem(numerator, denominator, remainder)
	absRem := new(big.Int).Abs(remainder)
	twice := new(big.Int).Lsh(absRem, 1)
	if twice.Cmp(denominator) >= 0 {
		if numerator.Sign() >= 0 {
			quotient.Add(quotient, big.NewInt(1))
		} else {
			quotient.Sub(quotient, big.NewInt(1))
		}
	}
	if !quotient.IsInt64() {
		return 0, ErrMicroMinorOverflow
	}
	return quotient.Int64(), nil
}

// MultiplyRatioRoundHalfAway multiplies a signed micro_minor amount by ratio
// bps and rounds to an integer micro_minor half-away-from-zero.
func MultiplyRatioRoundHalfAway(valueMicro int64, ratioBps int) (int64, error) {
	if valueMicro == 0 || ratioBps == 0 {
		return 0, nil
	}
	numerator := new(big.Int).Mul(big.NewInt(valueMicro), big.NewInt(int64(ratioBps)))
	denominator := big.NewInt(RatioBpsDenominator)
	quotient, remainder := new(big.Int), new(big.Int)
	quotient.QuoRem(numerator, denominator, remainder)
	absRem := new(big.Int).Abs(remainder)
	twice := new(big.Int).Lsh(absRem, 1)
	if twice.Cmp(denominator) >= 0 {
		if numerator.Sign() >= 0 {
			quotient.Add(quotient, big.NewInt(1))
		} else {
			quotient.Sub(quotient, big.NewInt(1))
		}
	}
	if !quotient.IsInt64() {
		return 0, ErrMicroMinorOverflow
	}
	return quotient.Int64(), nil
}

// OperationQuotaPerUnit extracts quota_per_unit from a price snapshot and
// falls back to the system default.
func OperationQuotaPerUnit(priceSnapshot string) int64 {
	trimmed := strings.TrimSpace(priceSnapshot)
	if trimmed != "" {
		var payload struct {
			QuotaPerUnit int64 `json:"quota_per_unit"`
		}
		if common.Unmarshal([]byte(trimmed), &payload) == nil && payload.QuotaPerUnit > 0 {
			return payload.QuotaPerUnit
		}
	}
	return int64(common.QuotaPerUnit)
}

// MicroMinorToQuota converts a CNY micro_minor amount back to quota with
// half-away-from-zero rounding using the supplied quota_per_unit snapshot.
func MicroMinorToQuota(microMinor, quotaPerUnit int64) (int64, error) {
	if quotaPerUnit <= 0 {
		quotaPerUnit = int64(common.QuotaPerUnit)
	}
	if microMinor == 0 {
		return 0, nil
	}
	numerator := new(big.Int).Mul(big.NewInt(microMinor), big.NewInt(quotaPerUnit))
	denominator := big.NewInt(CNCMinorPerMajor * MicroMinorScale)
	quotient, remainder := new(big.Int), new(big.Int)
	quotient.QuoRem(numerator, denominator, remainder)
	absRem := new(big.Int).Abs(remainder)
	twice := new(big.Int).Lsh(absRem, 1)
	if twice.Cmp(denominator) >= 0 {
		if numerator.Sign() >= 0 {
			quotient.Add(quotient, big.NewInt(1))
		} else {
			quotient.Sub(quotient, big.NewInt(1))
		}
	}
	if !quotient.IsInt64() {
		return 0, ErrMicroMinorOverflow
	}
	return quotient.Int64(), nil
}
