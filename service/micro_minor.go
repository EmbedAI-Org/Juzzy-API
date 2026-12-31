package service

import (
	"math/big"
	"sort"

	"github.com/QuantumNous/new-api/model"
)

const (
	microMinorScale     int64 = model.MicroMinorScale
	cncMinorPerMajor    int64 = model.CNCMinorPerMajor
	ratioBpsDenominator int64 = model.RatioBpsDenominator
)

var ErrMicroMinorOverflow = model.ErrMicroMinorOverflow

type MicroMinorShare struct {
	BeneficiaryId int64
	RuleItemId    int64
	RatioBps      int
	PayableMicro  int64
	SortOrder     int
}

type MicroMinorRuleItem struct {
	RuleItemId    int64
	BeneficiaryId int64
	RatioBps      int
	SortOrder     int
}

// QuotaToMicroMinor converts a signed quota amount to CNY micro_minor with
// half-away-from-zero rounding.
func QuotaToMicroMinor(quota, quotaPerUnit int64) (int64, error) {
	return model.QuotaToMicroMinor(quota, quotaPerUnit)
}

// MultiplyRatioRoundHalfAway multiplies a signed micro_minor amount by ratio
// bps and rounds half-away-from-zero.
func MultiplyRatioRoundHalfAway(valueMicro int64, ratioBps int) (int64, error) {
	return model.MultiplyRatioRoundHalfAway(valueMicro, ratioBps)
}

// OperationQuotaPerUnit extracts quota_per_unit from the operation price
// snapshot and falls back to the system default.
func OperationQuotaPerUnit(priceSnapshot string) int64 {
	return model.OperationQuotaPerUnit(priceSnapshot)
}

// AllocateLargestRemainder distributes commissionable_micro_minor across
// frozen rule items with the deterministic largest-remainder method. Negative
// totals are allocated on their absolute value and then negated. The sum of
// shares always equals totalMicroMinor exactly.
func AllocateLargestRemainder(totalMicroMinor int64, items []MicroMinorRuleItem) ([]MicroMinorShare, error) {
	if totalMicroMinor == 0 || len(items) == 0 {
		return nil, nil
	}
	sorted := make([]MicroMinorRuleItem, len(items))
	copy(sorted, items)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].SortOrder != sorted[j].SortOrder {
			return sorted[i].SortOrder < sorted[j].SortOrder
		}
		if sorted[i].BeneficiaryId != sorted[j].BeneficiaryId {
			return sorted[i].BeneficiaryId < sorted[j].BeneficiaryId
		}
		return sorted[i].RuleItemId < sorted[j].RuleItemId
	})
	totalRatio := 0
	for _, item := range sorted {
		if item.RatioBps <= 0 {
			return nil, model.ErrSettlementRuleInvalid
		}
		totalRatio += item.RatioBps
	}
	if totalRatio != int(ratioBpsDenominator) {
		return nil, model.ErrSettlementRuleInvalid
	}
	negative := totalMicroMinor < 0
	absTotal := new(big.Int).Abs(big.NewInt(totalMicroMinor))
	denom := big.NewInt(ratioBpsDenominator)
	type allocation struct {
		index     int
		share     int64
		remainder *big.Int
	}
	allocs := make([]allocation, len(sorted))
	var sumBase int64
	for i, item := range sorted {
		product := new(big.Int).Mul(absTotal, big.NewInt(int64(item.RatioBps)))
		base, rem := new(big.Int), new(big.Int)
		base.QuoRem(product, denom, rem)
		if !base.IsInt64() {
			return nil, ErrMicroMinorOverflow
		}
		allocs[i] = allocation{index: i, share: base.Int64(), remainder: rem}
		sumBase += base.Int64()
	}
	if !absTotal.IsInt64() {
		return nil, ErrMicroMinorOverflow
	}
	leftover := absTotal.Int64() - sumBase
	if leftover < 0 || leftover > int64(len(sorted)) {
		return nil, model.ErrSettlementRuleInvalid
	}
	order := make([]int, len(sorted))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool {
		ia, ib := order[a], order[b]
		cmp := allocs[ia].remainder.Cmp(allocs[ib].remainder)
		if cmp != 0 {
			return cmp > 0
		}
		sa, sb := sorted[ia], sorted[ib]
		if sa.SortOrder != sb.SortOrder {
			return sa.SortOrder < sb.SortOrder
		}
		if sa.BeneficiaryId != sb.BeneficiaryId {
			return sa.BeneficiaryId < sb.BeneficiaryId
		}
		return sa.RuleItemId < sb.RuleItemId
	})
	for i := int64(0); i < leftover; i++ {
		allocs[order[i]].share++
	}
	shares := make([]MicroMinorShare, 0, len(sorted))
	for i, item := range sorted {
		payable := allocs[i].share
		if negative {
			payable = -payable
		}
		shares = append(shares, MicroMinorShare{
			BeneficiaryId: item.BeneficiaryId,
			RuleItemId:    item.RuleItemId,
			RatioBps:      item.RatioBps,
			PayableMicro:  payable,
			SortOrder:     item.SortOrder,
		})
	}
	return shares, nil
}
