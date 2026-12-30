package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
)

// Post-commit billing compensation.
//
// The money transaction (wallet lots, funding movements, operation status and
// outbox) is authoritative. Token quota, user/channel statistics and the
// consume log are applied afterwards as compensations. Each type has its own
// persisted status on billing_operations so a crash mid-way resumes only the
// unfinished types, and each type stores the cumulative target it reached so a
// replay never applies the same adjustment twice.

func markBillingCompensationFailed(column, operationID, message string) {
	if model.DB == nil || operationID == "" {
		return
	}
	_ = model.DB.Model(&model.BillingOperation{}).
		Where("operation_id = ?", operationID).
		Updates(map[string]any{
			column:                     model.BillingCompensationFailed,
			"compensation_retry_count": gorm.Expr("compensation_retry_count + 1"),
			"compensation_error":       message,
			"compensation_updated_at":  time.Now().Unix(),
		}).Error
}

// CompensateBillingToken reconciles the token quota to the operation's final
// actual quota. Desired cumulative delta is actual - pre_consumed; only the
// difference from the previously compensated delta is applied.
func CompensateBillingToken(operationID string) error {
	if model.DB == nil || operationID == "" {
		return nil
	}
	var tokenID int
	var tokenKey string
	var tokenDelta int64
	err := model.DB.Transaction(func(tx *gorm.DB) error {
		op, err := model.FindBillingOperationTx(tx, operationID, true)
		if err != nil {
			return err
		}
		if op.TokenCompensationStatus == model.BillingCompensationDone {
			return nil
		}
		desired := op.ActualQuota - op.PreConsumedQuota
		delta := desired - op.TokenCompensatedQuota
		if op.TokenId > 0 && delta != 0 {
			var token model.Token
			if err := tx.Select("key").First(&token, op.TokenId).Error; err != nil {
				if !errors.Is(err, gorm.ErrRecordNotFound) {
					return err
				}
			} else {
				tokenKey = token.Key
			}
			if err := model.ApplyTokenQuotaDeltaTx(tx, op.TokenId, op.CustomerTenantId, delta); err != nil {
				return err
			}
			tokenID = op.TokenId
			tokenDelta = delta
		}
		return tx.Model(&model.BillingOperation{}).Where("id = ?", op.Id).Updates(map[string]any{
			"token_compensation_status": model.BillingCompensationDone,
			"token_compensated_quota":   desired,
			"compensation_error":        "",
			"compensation_updated_at":   time.Now().Unix(),
		}).Error
	})
	if err != nil {
		markBillingCompensationFailed("token_compensation_status", operationID, err.Error())
		return err
	}
	if tokenDelta != 0 && tokenKey != "" {
		model.SyncTokenQuotaCacheDelta(tokenID, tokenKey, -tokenDelta, "billing token compensation")
	}
	return nil
}

// CompensateBillingStats reconciles users.used_quota / channels.used_quota to
// the operation's final actual quota. countRequest increments users'
// request_count once for a finalized operation.
func CompensateBillingStats(operationID string, countRequest bool) error {
	if model.DB == nil || operationID == "" {
		return nil
	}
	err := model.DB.Transaction(func(tx *gorm.DB) error {
		op, err := model.FindBillingOperationTx(tx, operationID, true)
		if err != nil {
			return err
		}
		if op.StatsCompensationStatus == model.BillingCompensationDone {
			return nil
		}
		desired := op.ActualQuota
		delta := desired - op.StatsCompensatedQuota
		requestDelta := int64(0)
		if countRequest && !op.StatsRequestCounted {
			requestDelta = 1
		}
		if delta != 0 || requestDelta != 0 {
			var user model.User
			if err := tx.Select("id", "used_quota", "request_count").First(&user, op.UserId).Error; err != nil {
				return err
			}
			newUsed := user.UsedQuota + delta
			if newUsed < common.MinQuota || newUsed > common.MaxQuota {
				return model.ErrWalletQuotaLimitExceeded
			}
			updates := map[string]any{"used_quota": newUsed}
			if requestDelta != 0 {
				updates["request_count"] = gorm.Expr("request_count + ?", requestDelta)
			}
			if err := tx.Model(&model.User{}).Where("id = ?", op.UserId).Updates(updates).Error; err != nil {
				return err
			}
			if op.ChannelId > 0 {
				var channel model.Channel
				chErr := tx.Select("id", "used_quota").First(&channel, op.ChannelId).Error
				if chErr == nil {
					newChannelUsed := channel.UsedQuota + delta
					if newChannelUsed < 0 {
						newChannelUsed = 0
					}
					if err := tx.Model(&model.Channel{}).Where("id = ?", op.ChannelId).Update("used_quota", newChannelUsed).Error; err != nil {
						return err
					}
				} else if !errors.Is(chErr, gorm.ErrRecordNotFound) {
					return chErr
				}
			}
		}
		return tx.Model(&model.BillingOperation{}).Where("id = ?", op.Id).Updates(map[string]any{
			"stats_compensation_status": model.BillingCompensationDone,
			"stats_compensated_quota":   desired,
			"stats_request_counted":     op.StatsRequestCounted || requestDelta != 0,
			"compensation_updated_at":   time.Now().Unix(),
		}).Error
	})
	if err != nil {
		markBillingCompensationFailed("stats_compensation_status", operationID, err.Error())
	}
	return err
}

// ConfirmBillingConsumeLog marks the consume log written by the request path
// as recorded so the recovery worker does not write a fallback log.
func ConfirmBillingConsumeLog(operationID string) {
	if model.DB == nil || operationID == "" || !model.BillingOperationsAvailable() {
		return
	}
	_ = model.DB.Model(&model.BillingOperation{}).
		Where("operation_id = ? AND consume_log_compensation_status <> ?", operationID, model.BillingCompensationDone).
		Updates(map[string]any{
			"consume_log_compensation_status": model.BillingCompensationDone,
			"compensation_updated_at":         time.Now().Unix(),
		}).Error
}

// CompensateBillingConsumeLog writes a fallback consume log for an operation
// whose request path did not persist one (for example a crash after the money
// commit). It is a no-op when a consume log for the operation already exists.
func CompensateBillingConsumeLog(operationID string) error {
	if model.DB == nil || operationID == "" {
		return nil
	}
	op, err := model.FindBillingOperation(operationID)
	if err != nil {
		return err
	}
	if op.ConsumeLogCompensationStatus == model.BillingCompensationDone {
		return nil
	}
	if err := model.RecordBillingCompensationConsumeLog(op); err != nil {
		markBillingCompensationFailed("consume_log_compensation_status", operationID, err.Error())
		return err
	}
	return model.DB.Model(&model.BillingOperation{}).
		Where("id = ?", op.Id).
		Updates(map[string]any{
			"consume_log_compensation_status": model.BillingCompensationDone,
			"compensation_error":              "",
			"compensation_updated_at":         time.Now().Unix(),
		}).Error
}

// RecordBillingStats routes user/channel usage statistics for a request. When
// the request is backed by a billing operation the operation's stats
// compensation performs the update atomically and idempotently; otherwise the
// legacy projection is used.
func RecordBillingStats(operationID string, userID, channelID int, quota int64, countRequest bool) {
	if operationID != "" && model.BillingOperationsAvailable() {
		if err := CompensateBillingStats(operationID, countRequest); err != nil {
			common.SysLog(common.LogText("billing stats compensation failed for %s: %s", operationID, err.Error()))
		}
		return
	}
	if countRequest {
		model.UpdateUserUsedQuotaAndRequestCount(userID, quota)
	} else {
		model.UpdateUserUsedQuota(userID, quota)
	}
	model.UpdateChannelUsedQuota(channelID, quota)
}

// RecoverPendingBillingCompensations resumes unfinished compensation types.
// Each operation is retried independently; failures stay persisted with retry
// metadata and never roll back confirmed money or block the outbox.
func RecoverPendingBillingCompensations(limit int) (int, error) {
	if model.DB == nil || !model.BillingOperationsAvailable() {
		return 0, nil
	}
	if limit <= 0 {
		limit = 100
	}
	var ops []model.BillingOperation
	if err := model.DB.Where(
		"token_compensation_status <> ? OR stats_compensation_status <> ? OR consume_log_compensation_status <> ?",
		model.BillingCompensationDone, model.BillingCompensationDone, model.BillingCompensationDone,
	).Order("id asc").Limit(limit).Find(&ops).Error; err != nil {
		return 0, err
	}
	processed := 0
	for i := range ops {
		op := &ops[i]
		changed := false
		if op.TokenCompensationStatus != model.BillingCompensationDone {
			if err := CompensateBillingToken(op.OperationId); err == nil {
				changed = true
			}
		}
		if op.StatsCompensationStatus != model.BillingCompensationDone {
			countRequest := op.Status == model.BillingOperationStatusFinalized && op.ActualQuota > 0
			if err := CompensateBillingStats(op.OperationId, countRequest); err == nil {
				changed = true
			}
		}
		if op.ConsumeLogCompensationStatus != model.BillingCompensationDone {
			if err := CompensateBillingConsumeLog(op.OperationId); err == nil {
				changed = true
			}
		}
		if changed {
			processed++
		}
	}
	return processed, nil
}

// BillingCompensationSummary is a small helper used by diagnostics/tests.
func BillingCompensationSummary(op *model.BillingOperation) string {
	if op == nil {
		return "<nil>"
	}
	payload, _ := json.Marshal(map[string]any{
		"operation_id":    op.OperationId,
		"token":           op.TokenCompensationStatus,
		"stats":           op.StatsCompensationStatus,
		"consume_log":     op.ConsumeLogCompensationStatus,
		"token_applied":   op.TokenCompensatedQuota,
		"stats_applied":   op.StatsCompensatedQuota,
		"request_counted": op.StatsRequestCounted,
	})
	return fmt.Sprintf("%s", payload)
}
