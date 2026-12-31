package service

import (
	"errors"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"gorm.io/gorm"
)

const (
	usageBillingPathLocal              = "local"
	usageBillingPathUpstream           = "upstream"
	usageBillingPathOpenAI             = "billing-usage-openai"
	usageBillingPathOpenAIEstimated    = "billing-usage-openai-estimated"
	usageBillingPathAnthropic          = "billing-usage-anthropic"
	usageBillingPathAnthropicEstimated = "billing-usage-anthropic-estimated"
	usageBillingPathGemini             = "billing-usage-gemini"
	usageBillingPathGeminiEstimated    = "billing-usage-gemini-estimated"
)

func effectiveBillingUsage(usage *dto.Usage) *dto.Usage {
	if billingUsage, ok := usageFromBillingUsage(usage); ok {
		return billingUsage
	}
	return usage
}

func usageBillingPathForLog(isLocalCountTokens bool, usage *dto.Usage) string {
	effectiveUsage, ok := usageFromBillingUsage(usage)
	if !ok {
		if isLocalCountTokens {
			return usageBillingPathLocal
		}
		return usageBillingPathUpstream
	}

	switch effectiveUsage.UsageSemantic {
	case dto.BillingUsageSemanticOpenAI:
		if usage.BillingUsage.Estimated {
			return usageBillingPathOpenAIEstimated
		}
		return usageBillingPathOpenAI
	case dto.BillingUsageSemanticAnthropic:
		if usage.BillingUsage.Estimated {
			return usageBillingPathAnthropicEstimated
		}
		return usageBillingPathAnthropic
	case dto.BillingUsageSemanticGemini:
		if usage.BillingUsage.Estimated {
			return usageBillingPathGeminiEstimated
		}
		return usageBillingPathGemini
	}

	return usageBillingPathUpstream
}

func appendUsageBillingPathForLog(other *model.LogOther, isLocalCountTokens bool, usage *dto.Usage) {
	if other == nil {
		return
	}
	other.SetAdmin("usage_billing_path", usageBillingPathForLog(isLocalCountTokens, usage))
}

func usageFromBillingUsage(usage *dto.Usage) (*dto.Usage, bool) {
	if usage == nil || usage.BillingUsage == nil {
		return nil, false
	}
	return usage.BillingUsage.CanonicalUsage()
}

// ---------------------------------------------------------------------------
// Stage 08 usage observation version fence
// ---------------------------------------------------------------------------

var (
	ErrBillingUsageObservationInvalid  = errors.New("billing usage observation is invalid")
	ErrBillingUsageObservationStale    = errors.New("billing usage observation is stale")
	ErrBillingUsageObservationConflict = errors.New("billing usage observation conflicts with applied state")
	ErrBillingUsageObservationDecrease = errors.New("billing usage observation decreases terminal usage without explicit reversal")
)

type BillingUsageObservationInput struct {
	OperationId         string
	Source              string
	SourceEventId       *string
	SourceRevision      *int64
	ObservationSequence int
	ActualQuota         int64
	PayloadSummary      string
	Reason              string
	ExplicitReversal    bool
	ReversalReason      string
}

type billingUsageCumulative struct {
	ActualQuota int64 `json:"actual_quota"`
}

func encodeBillingUsageCumulative(actualQuota int64) string {
	encoded, err := common.Marshal(billingUsageCumulative{ActualQuota: actualQuota})
	if err != nil {
		return "{}"
	}
	return string(encoded)
}

// ParseBillingUsageCumulativeQuota extracts actual_quota from a stored
// cumulative usage snapshot.
func ParseBillingUsageCumulativeQuota(raw string) (int64, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, false
	}
	var payload billingUsageCumulative
	if err := common.Unmarshal([]byte(trimmed), &payload); err != nil {
		return 0, false
	}
	return payload.ActualQuota, true
}

// ReserveBillingUsageObservationSequence persists an internal observation
// sequence before an upstream poll is sent. Without a reliable upstream
// revision, only an observation carrying a higher sequence may be applied.
func ReserveBillingUsageObservationSequence(operationID, source string) (int, error) {
	if model.DB == nil || operationID == "" || strings.TrimSpace(source) == "" {
		return 0, ErrBillingUsageObservationInvalid
	}
	var sequence int
	now := time.Now().Unix()
	err := model.DB.Transaction(func(tx *gorm.DB) error {
		op, err := model.FindBillingOperationTx(tx, operationID, true)
		if err != nil {
			return err
		}
		if op.Status == model.BillingOperationStatusRefunded || op.Status == model.BillingOperationStatusFailed {
			return ErrBillingOperationInvalidState
		}
		var maxSeq int
		if err := tx.Model(&model.BillingUsageObservation{}).
			Where("operation_id = ?", operationID).
			Select("COALESCE(MAX(observation_sequence), 0)").Scan(&maxSeq).Error; err != nil {
			return err
		}
		sequence = maxSeq + 1
		row := &model.BillingUsageObservation{
			OperationId:         operationID,
			ObservationSequence: sequence,
			Source:              source,
			AppliedStatus:       model.BillingObservationStatusPending,
			CreatedAt:           now,
		}
		return tx.Create(row).Error
	})
	if err != nil {
		return 0, err
	}
	return sequence, nil
}

func billingUsageObservationPayloadMatches(existing *model.BillingUsageObservation, input *BillingUsageObservationInput) bool {
	if existing == nil || input == nil {
		return false
	}
	if existing.Source != input.Source {
		return false
	}
	prevQuota, ok := ParseBillingUsageCumulativeQuota(existing.CumulativeUsage)
	if !ok && strings.TrimSpace(existing.CumulativeUsage) != "" {
		return false
	}
	if ok && prevQuota != input.ActualQuota {
		return false
	}
	if input.SourceRevision != nil {
		if existing.SourceRevision == nil || *existing.SourceRevision != *input.SourceRevision {
			return false
		}
	}
	return true
}

// ApplyBillingUsageObservation validates an observation against the version
// fence, writes billing_usage_observations first, and only then moves the
// operation's pending/final cumulative usage target. Stale, conflicting and
// unauthorized downward observations persist a rejected audit row and are not
// applied.
func ApplyBillingUsageObservation(input BillingUsageObservationInput) (bool, *model.BillingUsageObservation, error) {
	if model.DB == nil || strings.TrimSpace(input.OperationId) == "" || strings.TrimSpace(input.Source) == "" || input.ActualQuota < 0 || input.ObservationSequence < 0 {
		return false, nil, ErrBillingUsageObservationInvalid
	}
	if input.ExplicitReversal && strings.TrimSpace(input.ReversalReason) == "" {
		input.ReversalReason = strings.TrimSpace(input.Reason)
	}
	if input.ExplicitReversal && input.ReversalReason == "" {
		return false, nil, ErrBillingUsageObservationInvalid
	}
	var observation *model.BillingUsageObservation
	var applied bool
	var rejectErr error
	var result *model.BillingOperation
	var userQuotaDelta int64
	projectedSeq := -1
	now := time.Now().Unix()
	err := model.DB.Transaction(func(tx *gorm.DB) error {
		user, op, err := lockUserAndBillingOperationTx(tx, input.OperationId)
		if err != nil {
			return err
		}
		switch op.Status {
		case model.BillingOperationStatusRefunding, model.BillingOperationStatusRefunded, model.BillingOperationStatusFailed:
			return ErrBillingOperationInvalidState
		}

		var existingBySeq model.BillingUsageObservation
		hasSeqRow := false
		if input.ObservationSequence > 0 {
			err := tx.Where("operation_id = ? AND observation_sequence = ?", input.OperationId, input.ObservationSequence).
				First(&existingBySeq).Error
			if err == nil {
				hasSeqRow = true
				if existingBySeq.Source != input.Source {
					return ErrBillingUsageObservationConflict
				}
			} else if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
		}
		var maxSeq int
		if err := tx.Model(&model.BillingUsageObservation{}).
			Where("operation_id = ?", input.OperationId).
			Select("COALESCE(MAX(observation_sequence), 0)").Scan(&maxSeq).Error; err != nil {
			return err
		}

		writeRejected := func(reason string, errToReturn error) error {
			// Rejected audit rows never reserve a source_event_id so a later
			// valid observation for the same event id is not blocked by the
			// unique index.
			payloadSummary := input.PayloadSummary
			if payloadSummary == "" {
				payloadSummary = reason
			}
			if input.SourceEventId != nil && *input.SourceEventId != "" {
				payloadSummary = strings.TrimSpace(payloadSummary + " source_event_id=" + *input.SourceEventId)
			}
			row := &model.BillingUsageObservation{
				OperationId:     input.OperationId,
				Source:          input.Source,
				SourceEventId:   nil,
				SourceRevision:  input.SourceRevision,
				CumulativeUsage: encodeBillingUsageCumulative(input.ActualQuota),
				PayloadSummary:  payloadSummary,
				ReversalReason:  input.ReversalReason,
				AppliedStatus:   model.BillingObservationStatusRejected,
				CreatedAt:       now,
			}
			if hasSeqRow && existingBySeq.AppliedStatus == model.BillingObservationStatusPending {
				row.ObservationSequence = existingBySeq.ObservationSequence
				update := map[string]any{
					"source_event_id":  row.SourceEventId,
					"source_revision":  row.SourceRevision,
					"cumulative_usage": row.CumulativeUsage,
					"payload_summary":  row.PayloadSummary,
					"reversal_reason":  row.ReversalReason,
					"applied_status":   row.AppliedStatus,
				}
				if err := tx.Model(&model.BillingUsageObservation{}).Where("id = ?", existingBySeq.Id).Updates(update).Error; err != nil {
					return err
				}
				row.Id = existingBySeq.Id
			} else {
				row.ObservationSequence = input.ObservationSequence
				if row.ObservationSequence <= 0 || hasSeqRow || observationSequenceTakenTx(tx, input.OperationId, row.ObservationSequence) {
					row.ObservationSequence = maxSeq + 1
				}
				if err := tx.Create(row).Error; err != nil {
					return err
				}
			}
			observation = row
			rejectErr = errToReturn
			return nil
		}

		// Idempotent replay of the same source event id or same sequence.
		if input.SourceEventId != nil && strings.TrimSpace(*input.SourceEventId) != "" {
			var existingEvent model.BillingUsageObservation
			err := tx.Where("operation_id = ? AND source = ? AND source_event_id = ?", input.OperationId, input.Source, *input.SourceEventId).
				First(&existingEvent).Error
			if err == nil && existingEvent.AppliedStatus != model.BillingObservationStatusRejected {
				if billingUsageObservationPayloadMatches(&existingEvent, &input) {
					observation = &existingEvent
					applied = false
					return nil
				}
				return writeRejected("source event payload mismatch", ErrBillingUsageObservationConflict)
			}
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
		}
		if hasSeqRow && existingBySeq.AppliedStatus != model.BillingObservationStatusPending {
			if billingUsageObservationPayloadMatches(&existingBySeq, &input) {
				observation = &existingBySeq
				applied = false
				return nil
			}
			return writeRejected("observation sequence payload mismatch", ErrBillingUsageObservationConflict)
		}

		// Load the latest applied observation for this source.
		var lastApplied model.BillingUsageObservation
		hasLastApplied := false
		{
			err := tx.Where("operation_id = ? AND source = ? AND applied_status = ?", input.OperationId, input.Source, model.BillingObservationStatusApplied).
				Order("observation_sequence desc, id desc").First(&lastApplied).Error
			if err == nil {
				hasLastApplied = true
			} else if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
		}

		// Version fence.
		if input.SourceRevision != nil {
			if hasLastApplied && lastApplied.SourceRevision != nil {
				if *input.SourceRevision < *lastApplied.SourceRevision {
					return writeRejected("source revision went backwards", ErrBillingUsageObservationStale)
				}
				if *input.SourceRevision == *lastApplied.SourceRevision {
					if billingUsageObservationPayloadMatches(&lastApplied, &input) {
						observation = &lastApplied
						applied = false
						return nil
					}
					return writeRejected("same source revision with different payload", ErrBillingUsageObservationConflict)
				}
			}
		} else {
			if input.ObservationSequence <= 0 {
				if hasSeqRow {
					input.ObservationSequence = existingBySeq.ObservationSequence
				} else {
					input.ObservationSequence = maxSeq + 1
				}
			}
			if hasLastApplied && input.ObservationSequence <= lastApplied.ObservationSequence {
				if input.ObservationSequence == lastApplied.ObservationSequence &&
					billingUsageObservationPayloadMatches(&lastApplied, &input) {
					observation = &lastApplied
					applied = false
					return nil
				}
				return writeRejected("observation sequence is not newer", ErrBillingUsageObservationStale)
			}
		}

		// Terminal cumulative usage must not silently decrease. The operation's
		// current cumulative target and the latest applied observation both act
		// as a monotonic floor so an out-of-order source cannot undo usage
		// already committed by the operation or another observation.
		baselineQuota := op.ActualQuota
		if hasLastApplied {
			if previousQuota, ok := ParseBillingUsageCumulativeQuota(lastApplied.CumulativeUsage); ok && previousQuota > baselineQuota {
				baselineQuota = previousQuota
			}
		}
		if input.ActualQuota < baselineQuota && !input.ExplicitReversal {
			return writeRejected("terminal cumulative usage decreased without explicit reversal", ErrBillingUsageObservationDecrease)
		}

		// Persist the pending observation before touching the target.
		var row *model.BillingUsageObservation
		if hasSeqRow {
			row = &existingBySeq
			row.SourceEventId = input.SourceEventId
			row.SourceRevision = input.SourceRevision
			row.CumulativeUsage = encodeBillingUsageCumulative(input.ActualQuota)
			row.PayloadSummary = input.PayloadSummary
			row.ReversalReason = input.ReversalReason
			row.AppliedStatus = model.BillingObservationStatusPending
			if err := tx.Model(&model.BillingUsageObservation{}).Where("id = ?", row.Id).Updates(map[string]any{
				"source_event_id":  row.SourceEventId,
				"source_revision":  row.SourceRevision,
				"cumulative_usage": row.CumulativeUsage,
				"payload_summary":  row.PayloadSummary,
				"reversal_reason":  row.ReversalReason,
				"applied_status":   row.AppliedStatus,
			}).Error; err != nil {
				return err
			}
		} else {
			row = &model.BillingUsageObservation{
				OperationId:         input.OperationId,
				ObservationSequence: input.ObservationSequence,
				Source:              input.Source,
				SourceEventId:       input.SourceEventId,
				SourceRevision:      input.SourceRevision,
				CumulativeUsage:     encodeBillingUsageCumulative(input.ActualQuota),
				PayloadSummary:      input.PayloadSummary,
				ReversalReason:      input.ReversalReason,
				AppliedStatus:       model.BillingObservationStatusPending,
				CreatedAt:           now,
			}
			if row.ObservationSequence <= 0 {
				row.ObservationSequence = maxSeq + 1
			}
			if err := tx.Create(row).Error; err != nil {
				return err
			}
		}

		// Apply the target inside the same transaction.
		switch op.Status {
		case model.BillingOperationStatusFinalized:
			if input.ActualQuota != op.ActualQuota {
				reason := strings.TrimSpace(input.Reason)
				if reason == "" {
					reason = "usage observation " + input.Source
				}
				if input.ExplicitReversal {
					reason = input.ReversalReason
				}
				// Use a savepoint so a failed adjustment can never commit partial
				// wallet, receivable or outbox mutations while still recording the
				// rejected observation audit row.
				const applySavepoint = "billing_usage_apply"
				if spErr := tx.SavePoint(applySavepoint).Error; spErr != nil {
					return spErr
				}
				res, delta, seq, changed, err := applyFinalizedBillingAdjustmentInTx(tx, user, op, input.ActualQuota, reason)
				if err != nil {
					if rbErr := tx.RollbackTo(applySavepoint).Error; rbErr != nil {
						return rbErr
					}
					if updateErr := tx.Model(&model.BillingUsageObservation{}).Where("id = ?", row.Id).
						Update("applied_status", model.BillingObservationStatusRejected).Error; updateErr != nil {
						return updateErr
					}
					row.AppliedStatus = model.BillingObservationStatusRejected
					rejectErr = err
					observation = row
					return nil
				}
				result = res
				userQuotaDelta = delta
				if changed {
					projectedSeq = seq
				}
			}
		default: // open or settling: move the pending cumulative target only
			usageSnapshot, _ := common.Marshal(map[string]any{"actual_quota": input.ActualQuota, "source": input.Source})
			if err := tx.Model(&model.BillingOperation{}).Where("id = ?", op.Id).Updates(map[string]any{
				"actual_quota":   input.ActualQuota,
				"usage_snapshot": string(usageSnapshot),
				"version":        gorm.Expr("version + 1"),
			}).Error; err != nil {
				return err
			}
			op.ActualQuota = input.ActualQuota
			result = op
		}

		if input.ExplicitReversal {
			if err := tx.Model(&model.BillingUsageObservation{}).
				Where("operation_id = ? AND source = ? AND id <> ? AND applied_status = ?", input.OperationId, input.Source, row.Id, model.BillingObservationStatusApplied).
				Update("applied_status", model.BillingObservationStatusReversed).Error; err != nil {
				return err
			}
		}
		if err := tx.Model(&model.BillingUsageObservation{}).Where("id = ?", row.Id).Update("applied_status", model.BillingObservationStatusApplied).Error; err != nil {
			return err
		}
		row.AppliedStatus = model.BillingObservationStatusApplied
		observation = row
		applied = true
		return nil
	})
	if err != nil {
		return false, nil, err
	}
	if rejectErr != nil {
		return false, observation, rejectErr
	}
	if applied {
		postFinalizedBillingMutation(result, userQuotaDelta, projectedSeq, input.OperationId, "billing usage observation")
	}
	return applied, observation, nil
}

func observationSequenceTakenTx(tx *gorm.DB, operationID string, sequence int) bool {
	var count int64
	if err := tx.Model(&model.BillingUsageObservation{}).
		Where("operation_id = ? AND observation_sequence = ?", operationID, sequence).
		Count(&count).Error; err != nil {
		return false
	}
	return count > 0
}
