package service

import (
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func buildTestOutboxPayload(operationID string, seq int, op *model.BillingOperation, providerID int64, amount, commissionable int64, entries []model.BillingProviderEntryPayload) BillingOutboxPayload {
	detail := fundingSourceDetail{
		Sources: []fundingSourceSummary{{
			SourceType:          model.WalletLotSourceCustomerPaid,
			ConsumedQuota:       200,
			CommissionableQuota: 200,
			ConsumedMicroMinor:  microForQuota(200),
			CommissionableMicro: microForQuota(200),
		}},
		TotalConsumed:   200,
		TotalCommission: 200,
		Epoch:           "cumulative",
		QuotaPerUnit:    common.QuotaPerUnit,
	}
	raw, _ := common.Marshal(detail)
	provider := providerID
	return BillingOutboxPayload{
		OperationId:          operationID,
		SettlementSequence:   seq,
		EventType:            model.BillingEventTypeAdjustment,
		Amount:               amount,
		CommissionableAmount: commissionable,
		FinalQuota:           op.ActualQuota + amount,
		ActualQuota:          op.ActualQuota + amount,
		PreConsumedQuota:     op.PreConsumedQuota,
		FundingApplied:       op.FundingAppliedQuota,
		FundingGap:           op.FundingGapQuota,
		ProviderTenantId:     &provider,
		CustomerTenantId:     op.CustomerTenantId,
		UserId:               op.UserId,
		ModelName:            op.ModelName,
		ChannelId:            op.ChannelId,
		TokenId:              op.TokenId,
		CreatedAt:            op.CreatedAt,
		FundingSourceDetail:  string(raw),
		PriceRuleSnapshot:    op.PriceSnapshot,
		ProviderEntries:      entries,
	}
}

func TestOperationSettlementUniqueIndexes(t *testing.T) {
	db, _, _ := setupBillingOperationTestDB(t)
	assert.True(t, db.Migrator().HasIndex(&model.BillingOutbox{}, "ux_outbox_op_settle_seq"))
	assert.True(t, db.Migrator().HasIndex(&model.RevenueEvent{}, "ux_revenue_event_op_settle_seq"))

	firstOutbox := &model.BillingOutbox{OperationId: "op:unique-outbox", SettlementSequence: 0, Payload: "{}", Status: model.BillingOutboxStatusPending}
	require.NoError(t, db.Create(firstOutbox).Error)
	dupOutbox := &model.BillingOutbox{OperationId: "op:unique-outbox", SettlementSequence: 0, Payload: "{}", Status: model.BillingOutboxStatusPending}
	assert.Error(t, db.Create(dupOutbox).Error)

	firstEvent := &model.RevenueEvent{
		OperationId: "op:unique-event", SettlementSequence: 0, ProjectionSeq: 1,
		EventType: model.BillingEventTypeFinal, CustomerTenantId: 1, ProviderTenantId: 2,
		Amount: 1, CommissionableAmount: 1, Currency: model.RevenueCurrencyCNY,
	}
	require.NoError(t, db.Create(firstEvent).Error)
	dupEvent := *firstEvent
	dupEvent.Id = 0
	assert.Error(t, db.Create(&dupEvent).Error)
}

func TestProjectionAtomic(t *testing.T) {
	db, seller, user := setupBillingOperationTestDB(t)
	center := createRevenueTenant(t, db, "center", model.TenantTypeComputeCenter)
	distributor := createRevenueTenant(t, db, "dist", model.TenantTypeDistributor)
	platform := createRevenueTenant(t, db, "platform2", model.TenantTypePlatform)
	seedThreeWayRevenueRule(t, db, seller.Id, center.Id, distributor.Id, platform.Id, 6000, 2000, 2000)
	creditTestWallet(t, seller.Id, user.Id, model.WalletLotSourceCustomerPaid, "paid:atomic", 1, 120)

	info := revenueRelayInfo(seller.Id, user.Id, center.Id, 120)
	info.OperationId = "op:projection-atomic"
	info.BillingMaxChargeQuota = int64Ptr(120)
	op := runRevenueOperation(t, info, 120, 120, center.Id)
	baseEvents := listRevenueEvents(t, op.OperationId)
	require.Len(t, baseEvents, 1)
	baseShares := listRevenueShares(t, baseEvents[0].Id)
	require.Len(t, baseShares, 3)

	seq := op.NextSettlementSeq
	// Event and shares are projected before the explicit provider entry fails;
	// the whole transaction must roll back.
	badPayload := buildTestOutboxPayload(op.OperationId, seq, op, center.Id, 10, 10, []model.BillingProviderEntryPayload{{
		EntryType:        model.ProviderEntryTypeCompensationCost,
		BeneficiaryId:    999999,
		RuleItemId:       1,
		RatioBps:         6000,
		AmountMicroMinor: 100,
		SourceActionKey:  "bad:entry",
	}})
	outbox, err := model.CreateBillingOutboxTx(db, op.OperationId, seq, EncodeBillingOutboxPayload(badPayload))
	require.NoError(t, err)
	err = ProjectBillingOutbox(outbox.Id, "worker-atomic")
	assert.Error(t, err)

	var storedOutbox model.BillingOutbox
	require.NoError(t, db.First(&storedOutbox, outbox.Id).Error)
	assert.Equal(t, model.BillingOutboxStatusFailed, storedOutbox.Status)
	assert.Equal(t, 1, storedOutbox.RetryCount)
	assert.NotEmpty(t, storedOutbox.ErrorMessage)

	events := listRevenueEvents(t, op.OperationId)
	require.Len(t, events, 1, "failed projection must not leave a revenue event behind")
	var shareCount int64
	require.NoError(t, db.Model(&model.RevenueShare{}).Count(&shareCount).Error)
	assert.EqualValues(t, 3, shareCount, "failed projection must not leave shares behind")
	var entryCount int64
	require.NoError(t, db.Model(&model.ProviderEntry{}).Where("source_action_key = ?", "bad:entry").Count(&entryCount).Error)
	assert.EqualValues(t, 0, entryCount)

	// Fix payload and recover the failed row.
	goodPayload := buildTestOutboxPayload(op.OperationId, seq, op, center.Id, 10, 10, nil)
	require.NoError(t, db.Model(&model.BillingOutbox{}).Where("id = ?", outbox.Id).Update("payload", EncodeBillingOutboxPayload(goodPayload)).Error)
	require.NoError(t, ProjectBillingOutbox(outbox.Id, "worker-atomic"))
	events = listRevenueEvents(t, op.OperationId)
	require.Len(t, events, 2)
	assert.EqualValues(t, 10, events[1].Amount)
	assert.EqualValues(t, 10, events[1].CommissionableAmount)
	require.Len(t, listRevenueShares(t, events[1].Id), 3)
	require.NoError(t, db.First(&storedOutbox, outbox.Id).Error)
	assert.Equal(t, model.BillingOutboxStatusDone, storedOutbox.Status)
}

func TestOutboxRecovery(t *testing.T) {
	db, seller, user := setupBillingOperationTestDB(t)
	center := createRevenueTenant(t, db, "center", model.TenantTypeComputeCenter)
	seedCenterOnlyRevenueRule(t, db, seller.Id, center.Id)
	creditTestWallet(t, seller.Id, user.Id, model.WalletLotSourceCustomerPaid, "paid:recovery", 1, 500)

	info := revenueRelayInfo(seller.Id, user.Id, center.Id, 100)
	info.OperationId = "op:outbox-recovery"
	info.BillingMaxChargeQuota = int64Ptr(100)
	op := runRevenueOperation(t, info, 100, 100, center.Id)

	seq := op.NextSettlementSeq
	payload := buildTestOutboxPayload(op.OperationId, seq, op, center.Id, 5, 0, nil)
	_, err := model.CreateBillingOutboxTx(db, op.OperationId, seq, EncodeBillingOutboxPayload(payload))
	require.NoError(t, err)

	// Payload conflict on the same operation/sequence is rejected.
	conflict := buildTestOutboxPayload(op.OperationId, seq, op, center.Id, 6, 0, nil)
	_, err = model.CreateBillingOutboxTx(db, op.OperationId, seq, EncodeBillingOutboxPayload(conflict))
	assert.ErrorIs(t, err, model.ErrBillingFundingPayloadMismatch)

	// Concurrent claim: only one worker wins.
	var wg sync.WaitGroup
	claims := make([]*model.BillingOutbox, 2)
	claimErrs := make([]error, 2)
	for i, worker := range []string{"worker-A", "worker-B"} {
		wg.Add(1)
		go func(idx int, id string) {
			defer wg.Done()
			claims[idx], claimErrs[idx] = ClaimBillingOutbox(id, time.Minute)
		}(i, worker)
	}
	wg.Wait()
	require.NoError(t, claimErrs[0])
	require.NoError(t, claimErrs[1])
	var claimed *model.BillingOutbox
	claimCount := 0
	for _, c := range claims {
		if c != nil {
			claimed = c
			claimCount++
		}
	}
	require.Equal(t, 1, claimCount)
	require.NotNil(t, claimed)
	assert.Equal(t, model.BillingOutboxStatusProjecting, claimed.Status)
	owner := claimed.ClaimOwner
	other := "worker-other"
	if owner == other {
		other = "worker-other-2"
	}

	// Valid lease cannot be stolen and another worker cannot project it.
	stolen, err := ClaimBillingOutbox(other, time.Minute)
	require.NoError(t, err)
	assert.Nil(t, stolen)
	require.NoError(t, ProjectBillingOutbox(claimed.Id, other))
	var stored model.BillingOutbox
	require.NoError(t, db.First(&stored, claimed.Id).Error)
	assert.Equal(t, model.BillingOutboxStatusProjecting, stored.Status)

	// Expired lease can be reclaimed by another worker.
	expired := time.Now().Unix() - 5
	require.NoError(t, db.Model(&model.BillingOutbox{}).Where("id = ?", claimed.Id).Update("lease_expires_at", expired).Error)
	reclaimed, err := ClaimBillingOutbox(other, time.Minute)
	require.NoError(t, err)
	require.NotNil(t, reclaimed)
	assert.Equal(t, claimed.Id, reclaimed.Id)
	assert.Equal(t, other, reclaimed.ClaimOwner)

	require.NoError(t, ProjectBillingOutbox(reclaimed.Id, other))
	require.NoError(t, db.First(&stored, claimed.Id).Error)
	assert.Equal(t, model.BillingOutboxStatusDone, stored.Status)
	events := listRevenueEvents(t, op.OperationId)
	require.Len(t, events, 2)
	assert.EqualValues(t, 5, events[1].Amount)
	// Replaying a completed row is a no-op.
	require.NoError(t, ProjectBillingOutbox(reclaimed.Id, owner))
	require.Len(t, listRevenueEvents(t, op.OperationId), 2)

	// Failed backoff delays the next claim until next_retry_at.
	secondSeq := op.NextSettlementSeq + 1
	badPayload := payload
	badPayload.SettlementSequence = secondSeq
	badPayload.EventType = "bogus"
	badOutbox, err := model.CreateBillingOutboxTx(db, op.OperationId, secondSeq, EncodeBillingOutboxPayload(badPayload))
	require.NoError(t, err)
	failedClaim, err := ClaimBillingOutbox("worker-backoff", time.Minute)
	require.NoError(t, err)
	require.NotNil(t, failedClaim)
	assert.Error(t, ProjectBillingOutbox(failedClaim.Id, "worker-backoff"))
	stored = model.BillingOutbox{}
	require.NoError(t, db.First(&stored, failedClaim.Id).Error)
	assert.Equal(t, model.BillingOutboxStatusFailed, stored.Status)
	assert.Equal(t, 1, stored.RetryCount)
	assert.Greater(t, stored.NextRetryAt, time.Now().Unix()-1)

	none, err := ClaimBillingOutbox("worker-backoff-2", time.Minute)
	require.NoError(t, err)
	assert.Nil(t, none, "failed outbox should respect next_retry_at backoff")

	require.NoError(t, db.Model(&model.BillingOutbox{}).Where("id = ?", badOutbox.Id).Updates(map[string]any{
		"next_retry_at": time.Now().Unix() - 1,
		"payload":       EncodeBillingOutboxPayload(payload),
	}).Error)
	// payload now has the first sequence; keep it aligned for a clean recovery.
	fixed := buildTestOutboxPayload(op.OperationId, secondSeq, op, center.Id, 7, 0, nil)
	require.NoError(t, db.Model(&model.BillingOutbox{}).Where("id = ?", badOutbox.Id).Update("payload", EncodeBillingOutboxPayload(fixed)).Error)
	retried, err := ClaimBillingOutbox("worker-backoff-2", time.Minute)
	require.NoError(t, err)
	require.NotNil(t, retried)
	assert.Equal(t, badOutbox.Id, retried.Id)
	require.NoError(t, ProjectBillingOutbox(retried.Id, "worker-backoff-2"))
	stored = model.BillingOutbox{}
	require.NoError(t, db.First(&stored, badOutbox.Id).Error)
	assert.Equal(t, model.BillingOutboxStatusDone, stored.Status)
	events = listRevenueEvents(t, op.OperationId)
	require.Len(t, events, 3)
	assert.EqualValues(t, 7, events[2].Amount)
}

var _ = gorm.ErrRecordNotFound
