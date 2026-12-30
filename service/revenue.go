package service

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
)

var (
	ErrBillingProjectionPayloadMismatch = errors.New("billing projection payload mismatch")
	ErrBillingProjectionInvalidAmount   = errors.New("billing projection amount is invalid")
	ErrRevenueOriginalShareMissing      = errors.New("original revenue share is missing")
)

const billingUsagePeriodZoneOffset = 8 * 3600

type BillingProviderEntryPayload = model.BillingProviderEntryPayload
type BillingOutboxPayload = model.BillingOutboxPayload

func encodeBillingOutboxPayload(payload BillingOutboxPayload) string {
	encoded, err := common.Marshal(payload)
	if err != nil {
		return "{}"
	}
	return string(encoded)
}

func decodeBillingOutboxPayload(raw string) (*BillingOutboxPayload, error) {
	var payload BillingOutboxPayload
	if err := common.Unmarshal([]byte(raw), &payload); err != nil {
		return nil, err
	}
	return &payload, nil
}

type fundingSourceSummary struct {
	SourceType          string `json:"source_type"`
	ConsumedQuota       int64  `json:"consumed_quota"`
	CommissionableQuota int64  `json:"commissionable_quota"`
	ConsumedMicroMinor  int64  `json:"consumed_micro_minor,string"`
	CommissionableMicro int64  `json:"commissionable_micro_minor,string"`
}

type fundingSourceDetail struct {
	Sources         []fundingSourceSummary `json:"sources"`
	TotalConsumed   int64                  `json:"total_consumed_quota"`
	TotalCommission int64                  `json:"total_commissionable_quota"`
	Epoch           string                 `json:"source"`
	QuotaPerUnit    int64                  `json:"quota_per_unit"`
}

// BuildFundingSourceDetailTx aggregates the operation's effective funding
// movements by source. Manual compensation consumption is always
// non-commissionable; paid/prepaid sources carry their own commissionable
// amounts.
func BuildFundingSourceDetailTx(tx *gorm.DB, operationID string, quotaPerUnit int64) (string, fundingSourceDetail, error) {
	detail := fundingSourceDetail{QuotaPerUnit: quotaPerUnit}
	if quotaPerUnit <= 0 {
		quotaPerUnit = int64(common.QuotaPerUnit)
		detail.QuotaPerUnit = quotaPerUnit
	}
	if tx == nil || operationID == "" || !tx.Migrator().HasTable(&model.BillingFundingMovement{}) {
		return "{}", detail, nil
	}
	var movements []model.BillingFundingMovement
	if err := tx.Where("operation_id = ?", operationID).Order("action_sequence asc, id asc").Find(&movements).Error; err != nil {
		return "", detail, err
	}
	type agg struct {
		consumed int64
		comm     int64
	}
	bySource := map[string]*agg{}
	for _, movement := range movements {
		if movement.FundingSource == "" {
			continue
		}
		entry := bySource[movement.FundingSource]
		if entry == nil {
			entry = &agg{}
			bySource[movement.FundingSource] = entry
		}
		entry.consumed += -movement.AppliedDelta
		if movement.FundingSource == model.WalletLotSourceManualCompensation {
			entry.comm += 0
		} else {
			entry.comm += -movement.Commissionable
		}
	}
	keys := make([]string, 0, len(bySource))
	for key := range bySource {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	detail.Sources = make([]fundingSourceSummary, 0, len(keys))
	for _, key := range keys {
		entry := bySource[key]
		consumedMicro, err := QuotaToMicroMinor(entry.consumed, quotaPerUnit)
		if err != nil {
			return "", detail, err
		}
		commMicro, err := QuotaToMicroMinor(entry.comm, quotaPerUnit)
		if err != nil {
			return "", detail, err
		}
		detail.Sources = append(detail.Sources, fundingSourceSummary{
			SourceType:          key,
			ConsumedQuota:       entry.consumed,
			CommissionableQuota: entry.comm,
			ConsumedMicroMinor:  consumedMicro,
			CommissionableMicro: commMicro,
		})
		detail.TotalConsumed += entry.consumed
		detail.TotalCommission += entry.comm
	}
	detail.Epoch = "cumulative"
	encoded, err := common.Marshal(detail)
	if err != nil {
		return "", detail, err
	}
	return string(encoded), detail, nil
}

func parseFundingSourceDetail(raw string) (fundingSourceDetail, error) {
	var detail fundingSourceDetail
	if strings.TrimSpace(raw) == "" {
		return detail, nil
	}
	if err := common.Unmarshal([]byte(raw), &detail); err != nil {
		return detail, err
	}
	return detail, nil
}

func (d fundingSourceDetail) paidConsumedQuota() int64 {
	var paid int64
	for _, source := range d.Sources {
		if source.SourceType == model.WalletLotSourceManualCompensation {
			continue
		}
		paid += source.ConsumedQuota
	}
	return paid
}

func (d fundingSourceDetail) compensationConsumedQuota() int64 {
	for _, source := range d.Sources {
		if source.SourceType == model.WalletLotSourceManualCompensation {
			return source.ConsumedQuota
		}
	}
	return 0
}

// operationNetCollectedCapMicroMinorTx returns the cumulative commissionable
// CNY micro_minor ceiling derived from the paid/prepaid funding lots that
// actually funded the operation. Each referenced lot contributes its
// NetCollectedMinor (fen) multiplied by 1_000_000 once, regardless of how many
// movements reference it. Manual compensation and legacy wallet fallback
// sources contribute zero.
func operationNetCollectedCapMicroMinorTx(tx *gorm.DB, operationID string) (int64, error) {
	if tx == nil || operationID == "" || !tx.Migrator().HasTable(&model.BillingFundingMovement{}) || !tx.Migrator().HasTable(&model.WalletFundingLot{}) {
		return 0, nil
	}
	var movements []model.BillingFundingMovement
	if err := tx.Where("operation_id = ?", operationID).Find(&movements).Error; err != nil {
		return 0, err
	}
	seen := make(map[int64]struct{})
	lotIDs := make([]int64, 0)
	for _, movement := range movements {
		if movement.FundingSource == "" || movement.FundingSource == model.WalletLotSourceManualCompensation || movement.FundingSource == model.BillingFundingSourceWallet {
			continue
		}
		reference := strings.TrimSpace(movement.FundingReference)
		if reference == "" {
			continue
		}
		lotID, err := strconv.ParseInt(reference, 10, 64)
		if err != nil || lotID <= 0 {
			continue
		}
		if _, ok := seen[lotID]; ok {
			continue
		}
		seen[lotID] = struct{}{}
		lotIDs = append(lotIDs, lotID)
	}
	if len(lotIDs) == 0 {
		return 0, nil
	}
	var lots []model.WalletFundingLot
	if err := tx.Where("id IN ?", lotIDs).Find(&lots).Error; err != nil {
		return 0, err
	}
	var netMinor int64
	for _, lot := range lots {
		if lot.NetCollectedMinor <= 0 {
			continue
		}
		if netMinor > math.MaxInt64-lot.NetCollectedMinor {
			return 0, ErrMicroMinorOverflow
		}
		netMinor += lot.NetCollectedMinor
	}
	if netMinor <= 0 {
		return 0, nil
	}
	if netMinor > math.MaxInt64/model.MicroMinorScale {
		return 0, ErrMicroMinorOverflow
	}
	return netMinor * model.MicroMinorScale, nil
}

func commissionableMicroWithinNetCap(priorMicro, deltaMicro, capMicro int64) error {
	if deltaMicro > 0 {
		if priorMicro > math.MaxInt64-deltaMicro {
			return ErrBillingProjectionInvalidAmount
		}
		if priorMicro+deltaMicro > capMicro {
			return ErrBillingProjectionInvalidAmount
		}
		return nil
	}
	// Non-increasing corrections stay allowed even if a later refund reduced
	// NetCollectedMinor below the already-projected cumulative amount.
	if deltaMicro < 0 && priorMicro < math.MinInt64-deltaMicro {
		return ErrBillingProjectionInvalidAmount
	}
	return nil
}

func usagePeriodForOperation(createdAt int64) string {
	location := time.FixedZone("Asia/Shanghai", billingUsagePeriodZoneOffset)
	return time.Unix(createdAt, 0).In(location).Format("2006-01-02")
}

func providerTenantIDForOperation(op *model.BillingOperation, payload *BillingOutboxPayload) int64 {
	if payload != nil && payload.ProviderTenantId != nil && *payload.ProviderTenantId > 0 {
		return *payload.ProviderTenantId
	}
	if op != nil {
		if op.ProviderTenantId != nil && *op.ProviderTenantId > 0 {
			return *op.ProviderTenantId
		}
		if op.RequestedProviderTenantId != nil && *op.RequestedProviderTenantId > 0 {
			return *op.RequestedProviderTenantId
		}
		if op.CustomerTenantId > 0 {
			return op.CustomerTenantId
		}
	}
	return 0
}

// projectRevenueEventTx writes the revenue event, shares and provider entries
// for one outbox row inside the caller's transaction.
func projectRevenueEventTx(tx *gorm.DB, outbox *model.BillingOutbox, payload *BillingOutboxPayload, now int64) error {
	if tx == nil || outbox == nil || payload == nil {
		return ErrBillingProjectionPayloadMismatch
	}
	if payload.OperationId != outbox.OperationId || payload.SettlementSequence != outbox.SettlementSequence {
		return ErrBillingProjectionPayloadMismatch
	}
	op, err := model.FindBillingOperationTx(tx, outbox.OperationId, false)
	if err != nil {
		return err
	}
	providerTenantID := providerTenantIDForOperation(op, payload)
	if providerTenantID <= 0 {
		return model.ErrSettlementRuleFreezeMissing
	}
	quotaPerUnit := OperationQuotaPerUnit(op.PriceSnapshot)
	if strings.TrimSpace(op.PriceSnapshot) == "" && payload.PriceRuleSnapshot != "" {
		quotaPerUnit = OperationQuotaPerUnit(payload.PriceRuleSnapshot)
	}
	ruleSnapshot := (*model.SettlementRuleSnapshot)(nil)
	if strings.TrimSpace(op.RuleSnapshot) != "" {
		ruleSnapshot, err = model.DecodeSettlementRuleSnapshot(op.RuleSnapshot)
		if err != nil {
			return model.ErrSettlementRuleFreezeMissing
		}
	}

	fundingDetailRaw := strings.TrimSpace(payload.FundingSourceDetail)
	var fundingDetail fundingSourceDetail
	if fundingDetailRaw != "" {
		fundingDetail, err = parseFundingSourceDetail(fundingDetailRaw)
		if err != nil {
			return ErrBillingProjectionPayloadMismatch
		}
	} else {
		fundingDetailRaw, fundingDetail, err = BuildFundingSourceDetailTx(tx, outbox.OperationId, quotaPerUnit)
		if err != nil {
			return err
		}
	}

	if !payload.EntryOnly {
		existing, err := model.FindRevenueEventByOperationSeqTx(tx, outbox.OperationId, outbox.SettlementSequence)
		if err != nil {
			return err
		}
		if existing != nil {
			if existing.EventType != payload.EventType || existing.Amount != payload.Amount ||
				existing.CommissionableAmount != payload.CommissionableAmount || existing.FinalQuota != payload.FinalQuota {
				return ErrBillingProjectionPayloadMismatch
			}
		} else if payload.Amount != 0 || payload.CommissionableAmount != 0 {
			event, err := buildRevenueEventTx(tx, op, outbox, payload, providerTenantID, quotaPerUnit, fundingDetailRaw, fundingDetail)
			if err != nil {
				return err
			}
			event, err = model.CreateRevenueEventTx(tx, event)
			if err != nil {
				return err
			}
			if err := projectRevenueSharesTx(tx, op, event, ruleSnapshot, outbox, now); err != nil {
				return err
			}
		}
	}

	if err := projectExplicitProviderEntriesTx(tx, op, outbox, payload, providerTenantID, ruleSnapshot, now); err != nil {
		return err
	}
	if !payload.EntryOnly {
		if err := projectCompensationCostTx(tx, op, outbox, providerTenantID, quotaPerUnit, fundingDetail, ruleSnapshot, now); err != nil {
			return err
		}
	}
	return nil
}

func buildRevenueEventTx(tx *gorm.DB, op *model.BillingOperation, outbox *model.BillingOutbox, payload *BillingOutboxPayload,
	providerTenantID, quotaPerUnit int64, fundingDetailRaw string, fundingDetail fundingSourceDetail) (*model.RevenueEvent, error) {
	amount := payload.Amount
	comm := payload.CommissionableAmount
	eventType := payload.EventType
	if eventType == "" {
		if outbox.SettlementSequence == 0 {
			eventType = model.BillingEventTypeFinal
		} else {
			eventType = model.BillingEventTypeAdjustment
		}
	}
	switch eventType {
	case model.BillingEventTypeFinal, model.BillingEventTypeAdjustment, model.BillingEventTypeRefund:
	default:
		return nil, ErrBillingProjectionPayloadMismatch
	}
	reason := strings.TrimSpace(payload.Reason)
	if eventType != model.BillingEventTypeFinal && reason == "" {
		reason = eventType
	}
	var priorAmount, priorComm, priorCommMicro int64
	if err := tx.Model(&model.RevenueEvent{}).
		Where("operation_id = ? AND settlement_sequence <> ?", outbox.OperationId, outbox.SettlementSequence).
		Select("COALESCE(SUM(amount), 0), COALESCE(SUM(commissionable_amount), 0), COALESCE(SUM(commissionable_micro_minor), 0)").
		Row().Scan(&priorAmount, &priorComm, &priorCommMicro); err != nil {
		return nil, err
	}
	cumAmount := priorAmount + amount
	cumComm := priorComm + comm
	if cumAmount < 0 || cumComm < 0 || cumComm > cumAmount {
		return nil, ErrBillingProjectionInvalidAmount
	}
	if amount > 0 && comm > amount {
		return nil, ErrBillingProjectionInvalidAmount
	}
	if amount < 0 && comm < amount {
		return nil, ErrBillingProjectionInvalidAmount
	}
	if amount == 0 && comm > 0 && cumComm > cumAmount {
		return nil, ErrBillingProjectionInvalidAmount
	}
	// Commissionable quota may never exceed paid/prepaid consumed quota;
	// manual compensation is never commissionable.
	paidCapQuota := fundingDetail.paidConsumedQuota()
	if cumComm > paidCapQuota {
		return nil, ErrBillingProjectionInvalidAmount
	}
	consumptionMicro, err := QuotaToMicroMinor(amount, quotaPerUnit)
	if err != nil {
		return nil, err
	}
	commMicro, err := QuotaToMicroMinor(comm, quotaPerUnit)
	if err != nil {
		return nil, err
	}
	netCapMicro, err := operationNetCollectedCapMicroMinorTx(tx, outbox.OperationId)
	if err != nil {
		return nil, err
	}
	if err := commissionableMicroWithinNetCap(priorCommMicro, commMicro, netCapMicro); err != nil {
		return nil, err
	}
	var originalEventID *int64
	if outbox.SettlementSequence > 0 {
		first, err := model.FindFirstNonZeroRevenueEventTx(tx, outbox.OperationId)
		if err != nil {
			return nil, err
		}
		if first != nil {
			id := first.Id
			originalEventID = &id
		}
	}
	priceRuleSnapshot := strings.TrimSpace(op.PriceSnapshot)
	if priceRuleSnapshot == "" {
		priceRuleSnapshot = payload.PriceRuleSnapshot
	}
	if priceRuleSnapshot == "" {
		priceRuleSnapshot = "{}"
	}
	event := &model.RevenueEvent{
		OperationId:              outbox.OperationId,
		SettlementSequence:       outbox.SettlementSequence,
		ProjectionSeq:            outbox.Id,
		EventType:                eventType,
		CustomerTenantId:         op.CustomerTenantId,
		ProviderTenantId:         providerTenantID,
		UserId:                   op.UserId,
		TokenId:                  op.TokenId,
		ChannelId:                op.ChannelId,
		ModelName:                op.ModelName,
		UsagePeriod:              usagePeriodForOperation(op.CreatedAt),
		PreConsumedQuota:         op.PreConsumedQuota,
		FinalQuota:               payload.FinalQuota,
		Amount:                   amount,
		ConsumptionMicroMinor:    consumptionMicro,
		CommissionableAmount:     comm,
		CommissionableMicroMinor: commMicro,
		Currency:                 model.RevenueCurrencyCNY,
		FundingSourceDetail:      fundingDetailRaw,
		PriceRuleSnapshot:        priceRuleSnapshot,
		OriginalEventId:          originalEventID,
		AdjustmentReason:         reason,
	}
	return event, nil
}

func projectRevenueSharesTx(tx *gorm.DB, op *model.BillingOperation, event *model.RevenueEvent, snapshot *model.SettlementRuleSnapshot, outbox *model.BillingOutbox, now int64) error {
	if event.CommissionableMicroMinor == 0 {
		return nil
	}
	if snapshot == nil {
		return model.ErrSettlementRuleFreezeMissing
	}
	items := make([]MicroMinorRuleItem, 0, len(snapshot.Items))
	for _, item := range snapshot.Items {
		items = append(items, MicroMinorRuleItem{
			RuleItemId:    item.RuleItemId,
			BeneficiaryId: item.BeneficiaryId,
			RatioBps:      item.RatioBps,
			SortOrder:     item.SortOrder,
		})
	}
	allocated, err := AllocateLargestRemainder(event.CommissionableMicroMinor, items)
	if err != nil {
		return err
	}
	firstComm, err := model.FindFirstCommissionableRevenueEventTx(tx, outbox.OperationId)
	if err != nil {
		return err
	}
	var firstShares map[int64]int64
	if firstComm != nil && firstComm.Id != event.Id {
		firstShares = map[int64]int64{}
		rows, err := model.ListRevenueSharesByEventTx(tx, firstComm.Id)
		if err != nil {
			return err
		}
		for _, row := range rows {
			firstShares[row.BeneficiaryId] = row.Id
		}
	}
	ruleJSON := model.EncodeSettlementRuleSnapshot(snapshot)
	for _, share := range allocated {
		if share.PayableMicro == 0 {
			continue
		}
		var originalShareID *int64
		if firstShares != nil {
			// Link only to the same beneficiary's share in the first non-zero
			// commissionable event. If that event allocated zero micro_minor to
			// this beneficiary, no zero share is fabricated and the link stays
			// empty instead of pointing at a later adjustment share.
			if id, ok := firstShares[share.BeneficiaryId]; ok {
				originalShareID = &id
			}
		}
		row := &model.RevenueShare{
			EventId:           event.Id,
			BeneficiaryId:     share.BeneficiaryId,
			RuleItemId:        share.RuleItemId,
			RatioBps:          share.RatioBps,
			PayableMicroMinor: share.PayableMicro,
			UsagePeriod:       event.UsagePeriod,
			SettlementPeriod:  nil,
			ProjectionSeq:     outbox.Id,
			OriginalShareId:   originalShareID,
			RuleSnapshot:      ruleJSON,
			CreatedAt:         now,
		}
		if _, err := model.CreateRevenueShareTx(tx, row); err != nil {
			return err
		}
	}
	return nil
}

func validateBeneficiaryInSnapshot(snapshot *model.SettlementRuleSnapshot, providerTenantID, beneficiaryID, ruleItemID int64) error {
	if snapshot == nil {
		return model.ErrSettlementRuleFreezeMissing
	}
	center, ok := snapshot.FindCenterBeneficiary(providerTenantID)
	if !ok || center.BeneficiaryId != beneficiaryID {
		return model.ErrProviderEntryInvalid
	}
	if ruleItemID > 0 && center.RuleItemId != ruleItemID {
		return model.ErrProviderEntryInvalid
	}
	return nil
}

func projectExplicitProviderEntriesTx(tx *gorm.DB, op *model.BillingOperation, outbox *model.BillingOutbox, payload *BillingOutboxPayload,
	providerTenantID int64, snapshot *model.SettlementRuleSnapshot, now int64) error {
	if len(payload.ProviderEntries) == 0 {
		return nil
	}
	for _, entry := range payload.ProviderEntries {
		if err := validateBeneficiaryInSnapshot(snapshot, providerTenantID, entry.BeneficiaryId, entry.RuleItemId); err != nil {
			return err
		}
		row := &model.ProviderEntry{
			CustomerTenantId:   op.CustomerTenantId,
			ProviderTenantId:   providerTenantID,
			BeneficiaryId:      entry.BeneficiaryId,
			ProjectionSeq:      outbox.Id,
			RuleItemId:         entry.RuleItemId,
			OperationId:        outbox.OperationId,
			SettlementSequence: outbox.SettlementSequence,
			EntryType:          entry.EntryType,
			SourceActionKey:    entry.SourceActionKey,
			RatioBps:           entry.RatioBps,
			AmountMicroMinor:   entry.AmountMicroMinor,
			OriginalEntryId:    entry.OriginalEntryId,
			CreatedAt:          now,
		}
		if _, err := model.AppendProviderEntryTx(tx, row); err != nil {
			return err
		}
	}
	return nil
}

func projectCompensationCostTx(tx *gorm.DB, op *model.BillingOperation, outbox *model.BillingOutbox,
	providerTenantID, quotaPerUnit int64, fundingDetail fundingSourceDetail, snapshot *model.SettlementRuleSnapshot, now int64) error {
	compQuota := fundingDetail.compensationConsumedQuota()
	if compQuota <= 0 {
		// Resolve existing net target still: if compensation consumption was
		// later refunded to zero, target 0 requires reversing prior entries.
	}
	if snapshot == nil {
		if compQuota > 0 {
			return model.ErrSettlementRuleFreezeMissing
		}
		return nil
	}
	center, ok := snapshot.FindCenterBeneficiary(providerTenantID)
	if !ok {
		if compQuota > 0 {
			return model.ErrSettlementRuleFreezeMissing
		}
		return nil
	}
	compMicro, err := QuotaToMicroMinor(compQuota, quotaPerUnit)
	if err != nil {
		return err
	}
	targetMicro, err := MultiplyRatioRoundHalfAway(compMicro, center.RatioBps)
	if err != nil {
		return err
	}
	existingNet, err := model.SumProviderEntriesByOperationTypeTx(tx, outbox.OperationId, model.ProviderEntryTypeCompensationCost, center.BeneficiaryId)
	if err != nil {
		return err
	}
	delta := targetMicro - existingNet
	if delta == 0 {
		return nil
	}
	if delta > 0 {
		row := &model.ProviderEntry{
			CustomerTenantId:   op.CustomerTenantId,
			ProviderTenantId:   providerTenantID,
			BeneficiaryId:      center.BeneficiaryId,
			ProjectionSeq:      outbox.Id,
			RuleItemId:         center.RuleItemId,
			OperationId:        outbox.OperationId,
			SettlementSequence: outbox.SettlementSequence,
			EntryType:          model.ProviderEntryTypeCompensationCost,
			SourceActionKey:    fmt.Sprintf("comp:%d:%d:pos", outbox.SettlementSequence, center.BeneficiaryId),
			RatioBps:           center.RatioBps,
			AmountMicroMinor:   delta,
			CreatedAt:          now,
		}
		_, err := model.AppendProviderEntryTx(tx, row)
		return err
	}
	remaining := -delta
	line := 0
	var positives []model.ProviderEntry
	if err := tx.Where("operation_id = ? AND entry_type = ? AND beneficiary_id = ? AND amount_micro_minor > 0",
		outbox.OperationId, model.ProviderEntryTypeCompensationCost, center.BeneficiaryId).
		Order("id asc").Find(&positives).Error; err != nil {
		return err
	}
	for i := range positives {
		if remaining <= 0 {
			break
		}
		original := &positives[i]
		if original.CreatedAt > now {
			continue
		}
		var reversed int64
		if err := tx.Model(&model.ProviderEntry{}).
			Where("original_entry_id = ?", original.Id).
			Select("COALESCE(SUM(amount_micro_minor), 0)").Scan(&reversed).Error; err != nil {
			return err
		}
		available := original.AmountMicroMinor + reversed
		if available <= 0 {
			continue
		}
		take := min(remaining, available)
		origID := original.Id
		row := &model.ProviderEntry{
			CustomerTenantId:   op.CustomerTenantId,
			ProviderTenantId:   providerTenantID,
			BeneficiaryId:      center.BeneficiaryId,
			ProjectionSeq:      outbox.Id,
			RuleItemId:         center.RuleItemId,
			OperationId:        outbox.OperationId,
			SettlementSequence: outbox.SettlementSequence,
			EntryType:          model.ProviderEntryTypeCompensationCost,
			SourceActionKey:    fmt.Sprintf("comp:%d:%d:rev:%d:%d", outbox.SettlementSequence, center.BeneficiaryId, original.Id, line),
			RatioBps:           center.RatioBps,
			AmountMicroMinor:   -take,
			OriginalEntryId:    &origID,
			CreatedAt:          now,
		}
		if _, err := model.AppendProviderEntryTx(tx, row); err != nil {
			return err
		}
		remaining -= take
		line++
	}
	if remaining > 0 {
		return model.ErrProviderEntryLimitExceed
	}
	return nil
}

func formatMicroMinor(value int64) string {
	return strconv.FormatInt(value, 10)
}
