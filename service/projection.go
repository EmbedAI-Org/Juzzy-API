package service

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func lockBillingRowForUpdate(tx *gorm.DB) *gorm.DB {
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		return tx
	}
	return tx.Clauses(clause.Locking{Strength: "UPDATE"})
}

var (
	BillingOutboxLeaseDuration = 30 * time.Second
	BillingOutboxRetryBase     = 2 * time.Second
	BillingOutboxRetryMax      = 5 * time.Minute
)

func billingOutboxWorkerID() string {
	host, _ := os.Hostname()
	return fmt.Sprintf("%s:%d", host, os.Getpid())
}

func billingOutboxRetryDelay(retryCount int) time.Duration {
	delay := BillingOutboxRetryBase
	for i := 0; i < retryCount && delay < BillingOutboxRetryMax; i++ {
		delay *= 2
	}
	if delay > BillingOutboxRetryMax {
		delay = BillingOutboxRetryMax
	}
	return delay
}

// ClaimBillingOutbox atomically claims one pending/failed due row or an
// expired projecting row, using status + claim CAS so concurrent workers never
// project the same row twice.
func ClaimBillingOutbox(workerID string, lease time.Duration) (*model.BillingOutbox, error) {
	if model.DB == nil {
		return nil, nil
	}
	if workerID == "" {
		workerID = billingOutboxWorkerID()
	}
	if lease <= 0 {
		lease = BillingOutboxLeaseDuration
	}
	now := time.Now().Unix()
	leaseExpires := now + int64(lease/time.Second)
	if leaseExpires <= now {
		leaseExpires = now + 1
	}
	var claimed *model.BillingOutbox
	err := model.DB.Transaction(func(tx *gorm.DB) error {
		var rows []model.BillingOutbox
		if err := lockBillingRowForUpdate(tx).
			Where("(status IN ? AND (next_retry_at IS NULL OR next_retry_at = 0 OR next_retry_at <= ?)) OR (status = ? AND (lease_expires_at IS NULL OR lease_expires_at <= ?))",
				[]string{model.BillingOutboxStatusPending, model.BillingOutboxStatusFailed}, now,
				model.BillingOutboxStatusProjecting, now).
			Order("id asc").Limit(1).Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		row := rows[0]
		res := tx.Model(&model.BillingOutbox{}).
			Where("id = ? AND status = ?", row.Id, row.Status).
			Updates(map[string]any{
				"status":           model.BillingOutboxStatusProjecting,
				"claim_owner":      workerID,
				"lease_expires_at": leaseExpires,
				"updated_at":       now,
			})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return nil
		}
		row.Status = model.BillingOutboxStatusProjecting
		row.ClaimOwner = workerID
		row.LeaseExpiresAt = &leaseExpires
		row.UpdatedAt = now
		claimed = &row
		return nil
	})
	if err != nil {
		return nil, err
	}
	return claimed, nil
}

// ProjectBillingOutbox projects one outbox row atomically. The event, all
// shares, provider entries and the done marker commit in a single transaction;
// any failure rolls everything back.
func ProjectBillingOutbox(outboxID int64, workerID string) error {
	if model.DB == nil || outboxID <= 0 {
		return nil
	}
	if workerID == "" {
		workerID = billingOutboxWorkerID()
	}
	now := time.Now().Unix()
	err := model.DB.Transaction(func(tx *gorm.DB) error {
		var outbox model.BillingOutbox
		if err := lockBillingRowForUpdate(tx).First(&outbox, outboxID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		if outbox.Status == model.BillingOutboxStatusDone {
			return nil
		}
		if outbox.Status == model.BillingOutboxStatusProjecting && outbox.ClaimOwner != "" && outbox.ClaimOwner != workerID {
			if outbox.LeaseExpiresAt != nil && *outbox.LeaseExpiresAt > now {
				return nil
			}
		}
		payload, err := decodeBillingOutboxPayload(outbox.Payload)
		if err != nil {
			return ErrBillingProjectionPayloadMismatch
		}
		if err := projectRevenueEventTx(tx, &outbox, payload, now); err != nil {
			return err
		}
		return tx.Model(&model.BillingOutbox{}).
			Where("id = ? AND status <> ?", outbox.Id, model.BillingOutboxStatusDone).
			Updates(map[string]any{
				"status":           model.BillingOutboxStatusDone,
				"claim_owner":      "",
				"lease_expires_at": nil,
				"error_message":    "",
				"updated_at":       now,
			}).Error
	})
	if err != nil {
		markOutboxProjectionFailed(outboxID, workerID, err)
		return err
	}
	return nil
}

func markOutboxProjectionFailed(outboxID int64, workerID string, projectionErr error) {
	if model.DB == nil || outboxID <= 0 || projectionErr == nil {
		return
	}
	now := time.Now().Unix()
	var outbox model.BillingOutbox
	if err := model.DB.First(&outbox, outboxID).Error; err != nil {
		return
	}
	if outbox.Status == model.BillingOutboxStatusDone {
		return
	}
	nextRetry := now + int64(billingOutboxRetryDelay(outbox.RetryCount)/time.Second)
	if nextRetry <= now {
		nextRetry = now + 1
	}
	query := model.DB.Model(&model.BillingOutbox{}).Where("id = ? AND status <> ?", outboxID, model.BillingOutboxStatusDone)
	if outbox.Status == model.BillingOutboxStatusProjecting && outbox.ClaimOwner != "" && outbox.ClaimOwner != workerID {
		query = query.Where("claim_owner = ?", outbox.ClaimOwner)
	}
	_ = query.Updates(map[string]any{
		"status":           model.BillingOutboxStatusFailed,
		"retry_count":      gorm.Expr("retry_count + 1"),
		"next_retry_at":    nextRetry,
		"error_message":    projectionErr.Error(),
		"claim_owner":      "",
		"lease_expires_at": nil,
		"updated_at":       now,
	}).Error
}

// ProjectPendingBillingOutboxByOperationSeq projects one specific outbox row
// synchronously after a money transaction commits. A failure leaves the row
// failed/pending for the background recovery worker.
func ProjectPendingBillingOutboxByOperationSeq(operationID string, settlementSequence int) error {
	if model.DB == nil || operationID == "" {
		return nil
	}
	var outbox model.BillingOutbox
	if err := model.DB.Where("operation_id = ? AND settlement_sequence = ?", operationID, settlementSequence).First(&outbox).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	return ProjectBillingOutbox(outbox.Id, billingOutboxWorkerID())
}

// RunBillingProjectionPass claims and projects due outbox rows (pending/failed
// with retry due, plus expired projecting leases). Safe on every node.
func RunBillingProjectionPass(limit int) (int, error) {
	if model.DB == nil || !model.BillingOperationsAvailable() {
		return 0, nil
	}
	if limit <= 0 {
		limit = 100
	}
	workerID := billingOutboxWorkerID()
	processed := 0
	for i := 0; i < limit; i++ {
		claimed, err := ClaimBillingOutbox(workerID, BillingOutboxLeaseDuration)
		if err != nil {
			return processed, err
		}
		if claimed == nil {
			break
		}
		if err := ProjectBillingOutbox(claimed.Id, workerID); err != nil {
			continue
		}
		processed++
	}
	return processed, nil
}

// ProjectAllPendingBillingOutboxes drains all due outbox rows up to a large
// safety bound; used after money commits and in tests.
func ProjectAllPendingBillingOutboxes() (int, error) {
	total := 0
	for {
		count, err := RunBillingProjectionPass(200)
		if err != nil {
			return total, err
		}
		total += count
		if count == 0 {
			return total, nil
		}
	}
}

// RecoverPendingBillingOutboxEntries returns diagnostic hints for outbox rows
// that are not yet done (used by tests and maintenance logs).
func PendingBillingOutboxCount() (int64, error) {
	if model.DB == nil || !model.BillingOperationsAvailable() {
		return 0, nil
	}
	var count int64
	err := model.DB.Model(&model.BillingOutbox{}).
		Where("status <> ?", model.BillingOutboxStatusDone).Count(&count).Error
	return count, err
}

// EncodeBillingOutboxPayload is the single sanctioned encoder for outbox
// payloads shared by phase 07 and phase 08.
func EncodeBillingOutboxPayload(payload BillingOutboxPayload) string {
	return encodeBillingOutboxPayload(payload)
}

// FundingSourceDetailJSON builds the cumulative funding source breakdown for
// an operation using its price snapshot quota_per_unit.
func FundingSourceDetailJSON(tx *gorm.DB, op *model.BillingOperation) (string, error) {
	if op == nil {
		return "{}", nil
	}
	raw, _, err := BuildFundingSourceDetailTx(tx, op.OperationId, OperationQuotaPerUnit(op.PriceSnapshot))
	if strings.TrimSpace(raw) == "" {
		raw = "{}"
	}
	return raw, err
}

var _ = common.GetTimestamp
