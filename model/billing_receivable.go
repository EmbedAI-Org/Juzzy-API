package model

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"
)

var (
	ErrBillingReceivableActionInvalid  = errors.New("invalid billing receivable action")
	ErrBillingReceivableActionConflict = errors.New("billing receivable action payload mismatch")
)

func billingReceivableActionHash(parts ...any) string {
	sum := sha256.Sum256([]byte(fmt.Sprint(parts...)))
	return hex.EncodeToString(sum[:])
}

func billingReceivableRepayRequestKey(sourceKey string) string {
	key := "repay:" + sourceKey
	if len(key) <= 128 {
		return key
	}
	return "repay:sha:" + billingReceivableActionHash("repay", sourceKey)
}

// AppendBillingReceivableActionTx appends one receivable action line with
// idempotency keyed by (tenant_id, user_id, request_key, line_no). Replaying
// the same payload returns the committed row; a different payload is rejected.
func AppendBillingReceivableActionTx(tx *gorm.DB, action *BillingReceivableAction) (*BillingReceivableAction, error) {
	if tx == nil || action == nil {
		return nil, ErrBillingReceivableActionInvalid
	}
	switch action.ActionType {
	case BillingReceivableActionRepay, BillingReceivableActionWriteoff, BillingReceivableActionReverse:
	default:
		return nil, ErrBillingReceivableActionInvalid
	}
	if action.TenantId <= 0 || action.UserId <= 0 || action.ReceivableId <= 0 ||
		strings.TrimSpace(action.OperationId) == "" || strings.TrimSpace(action.SourceType) == "" ||
		strings.TrimSpace(action.RequestKey) == "" || action.Quota <= 0 ||
		action.OutstandingAfterQuota < 0 || action.LineNo < 0 {
		return nil, ErrBillingReceivableActionInvalid
	}
	if len(action.RequestKey) > 128 || len(action.SourceType) > 32 || len(action.RequestHash) > 64 {
		return nil, ErrBillingReceivableActionInvalid
	}
	findExisting := func() (*BillingReceivableAction, error) {
		var existing BillingReceivableAction
		err := tx.Where("tenant_id = ? AND user_id = ? AND request_key = ? AND line_no = ?",
			action.TenantId, action.UserId, action.RequestKey, action.LineNo).First(&existing).Error
		if err != nil {
			return nil, err
		}
		if existing.ReceivableId != action.ReceivableId || existing.OperationId != action.OperationId ||
			existing.ActionType != action.ActionType || existing.SourceType != action.SourceType ||
			existing.RequestHash != action.RequestHash || existing.Quota != action.Quota ||
			existing.OutstandingAfterQuota != action.OutstandingAfterQuota ||
			existing.OriginalActionId != action.OriginalActionId {
			return nil, ErrBillingReceivableActionConflict
		}
		return &existing, nil
	}
	existing, err := findExisting()
	if err == nil {
		return existing, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	if err := tx.Create(action).Error; err != nil {
		if replay, replayErr := findExisting(); replayErr == nil {
			return replay, nil
		} else if errors.Is(replayErr, ErrBillingReceivableActionConflict) {
			return nil, replayErr
		}
		return nil, err
	}
	return action, nil
}

// WriteOffBillingReceivable writes off an unpaid receivable (Root review). It
// records the writeoff action with operator and reason, and marks the wallet
// debt receivable written off when fully covered.
func WriteOffBillingReceivable(receivableID, quota int64, operatorID int, reason string) (*BillingReceivable, error) {
	if DB == nil || receivableID <= 0 || quota <= 0 || operatorID <= 0 || strings.TrimSpace(reason) == "" {
		return nil, ErrBillingReceivableActionInvalid
	}
	var result *BillingReceivable
	err := DB.Transaction(func(tx *gorm.DB) error {
		var rec BillingReceivable
		if err := lockForUpdate(tx).First(&rec, receivableID).Error; err != nil {
			return err
		}
		write := min(quota, rec.OutstandingQuota)
		if write <= 0 {
			return ErrBillingReceivableActionInvalid
		}
		newOutstanding := rec.OutstandingQuota - write
		if newOutstanding < 0 {
			return ErrBillingReceivableInvalid
		}
		writeResult := tx.Model(&BillingReceivable{}).Where("id = ? AND version = ?", rec.Id, rec.Version).Updates(map[string]any{
			"written_off_quota": gorm.Expr("written_off_quota + ?", write),
			"outstanding_quota": gorm.Expr("outstanding_quota - ?", write),
			"version":           gorm.Expr("version + 1"),
		})
		if writeResult.Error != nil {
			return writeResult.Error
		}
		if writeResult.RowsAffected != 1 {
			return ErrBillingReceivableInvalid
		}
		var existingWriteOffs int64
		if err := tx.Model(&BillingReceivableAction{}).
			Where("receivable_id = ? AND action_type = ?", rec.Id, BillingReceivableActionWriteoff).
			Count(&existingWriteOffs).Error; err != nil {
			return err
		}
		action := &BillingReceivableAction{
			TenantId:              rec.TenantId,
			UserId:                rec.UserId,
			ReceivableId:          rec.Id,
			OperationId:           rec.OperationId,
			ActionType:            BillingReceivableActionWriteoff,
			SourceType:            "manual_writeoff",
			RequestKey:            fmt.Sprintf("writeoff:%d:%d", rec.Id, existingWriteOffs+1),
			RequestHash:           billingReceivableActionHash("writeoff", rec.OperationId, rec.Id, write, operatorID, reason),
			LineNo:                0,
			Quota:                 write,
			OutstandingAfterQuota: newOutstanding,
			AdjustmentSequence:    rec.SettlementSequence,
			OperatorId:            operatorID,
			Reason:                reason,
		}
		if _, err := AppendBillingReceivableActionTx(tx, action); err != nil {
			return err
		}
		if tx.Migrator().HasTable(&WalletDebtReceivable{}) && rec.OperationId != "" {
			var debts []WalletDebtReceivable
			if err := lockForUpdate(tx).
				Where("operation_id = ? AND remaining_quota > 0", rec.OperationId).
				Order("id asc").Find(&debts).Error; err != nil {
				return err
			}
			left := write
			for i := range debts {
				if left <= 0 {
					break
				}
				debt := &debts[i]
				cut := min(left, debt.RemainingQuota)
				newRemaining := debt.RemainingQuota - cut
				status := debt.Status
				if newRemaining == 0 {
					status = WalletDebtStatusWrittenOff
				}
				if err := tx.Model(&WalletDebtReceivable{}).Where("id = ?", debt.Id).Updates(map[string]any{
					"remaining_quota": newRemaining,
					"status":          status,
				}).Error; err != nil {
					return err
				}
				left -= cut
			}
		}
		var updated BillingReceivable
		if err := tx.First(&updated, rec.Id).Error; err != nil {
			return err
		}
		result = &updated
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// ReduceBillingReceivableGapTx reduces the receivable linked to operationID
// after a late usage reduction. It locks the receivable rows, reverses unpaid
// outstanding first and previously written-off loss next, appends reverse
// actions keyed by the receivable's real settlement sequence and restores the
// corresponding wallet debt remaining quota.
func ReduceBillingReceivableGapTx(tx *gorm.DB, operationID string, cut int64, reductionSeq int, reason string) (int64, error) {
	if tx == nil || operationID == "" || cut <= 0 {
		return 0, nil
	}
	if !tx.Migrator().HasTable(&BillingReceivable{}) {
		return 0, nil
	}
	requestKey := fmt.Sprintf("gap_reduce:%s:%d", operationID, reductionSeq)
	if tx.Migrator().HasTable(&BillingReceivableAction{}) {
		var existingActions []BillingReceivableAction
		if err := tx.Where("operation_id = ? AND request_key = ?", operationID, requestKey).
			Order("id asc").Find(&existingActions).Error; err != nil {
			return 0, err
		}
		if len(existingActions) > 0 {
			var applied int64
			for _, action := range existingActions {
				if action.ActionType != BillingReceivableActionReverse || action.SourceType != "usage_adjustment" || action.Reason != reason {
					return 0, ErrBillingReceivableActionConflict
				}
				applied += action.Quota
			}
			if applied > cut {
				return 0, ErrBillingReceivableActionConflict
			}
			return applied, nil
		}
	}
	var receivables []BillingReceivable
	if err := lockForUpdate(tx).
		Where("operation_id = ? AND (outstanding_quota > 0 OR written_off_quota > 0)", operationID).
		Order("settlement_sequence asc, id asc").Find(&receivables).Error; err != nil {
		return 0, err
	}
	if len(receivables) == 0 {
		return 0, nil
	}
	remaining := cut
	var applied int64
	lineNo := 0
	for i := range receivables {
		if remaining <= 0 {
			break
		}
		rec := &receivables[i]
		outReduce := min(remaining, rec.OutstandingQuota)
		remaining -= outReduce
		writeOffReverse := min(remaining, rec.WrittenOffQuota)
		remaining -= writeOffReverse
		if outReduce+writeOffReverse <= 0 {
			continue
		}
		newOutstanding := rec.OutstandingQuota - outReduce
		updateResult := tx.Model(&BillingReceivable{}).Where("id = ? AND version = ?", rec.Id, rec.Version).Updates(map[string]any{
			"outstanding_quota": gorm.Expr("outstanding_quota - ?", outReduce),
			"written_off_quota": gorm.Expr("written_off_quota - ?", writeOffReverse),
			"reversed_quota":    gorm.Expr("reversed_quota + ?", outReduce+writeOffReverse),
			"version":           gorm.Expr("version + 1"),
		})
		if updateResult.Error != nil {
			return 0, updateResult.Error
		}
		if updateResult.RowsAffected != 1 {
			return 0, ErrBillingReceivableInvalid
		}
		if outReduce > 0 {
			action := &BillingReceivableAction{
				TenantId:              rec.TenantId,
				UserId:                rec.UserId,
				ReceivableId:          rec.Id,
				OperationId:           rec.OperationId,
				ActionType:            BillingReceivableActionReverse,
				SourceType:            "usage_adjustment",
				RequestKey:            requestKey,
				RequestHash:           billingReceivableActionHash("gap_reverse", operationID, rec.OperationId, rec.Id, outReduce, reductionSeq),
				LineNo:                lineNo,
				Quota:                 outReduce,
				OutstandingAfterQuota: newOutstanding,
				AdjustmentSequence:    rec.SettlementSequence,
				Reason:                reason,
			}
			if _, err := AppendBillingReceivableActionTx(tx, action); err != nil {
				return 0, err
			}
			lineNo++
		}
		if writeOffReverse > 0 {
			left := writeOffReverse
			var writeOffActions []BillingReceivableAction
			if err := tx.Where("receivable_id = ? AND action_type = ?", rec.Id, BillingReceivableActionWriteoff).
				Order("id asc").Find(&writeOffActions).Error; err != nil {
				return 0, err
			}
			for _, writeOff := range writeOffActions {
				if left <= 0 {
					break
				}
				var alreadyReversed int64
				if err := tx.Model(&BillingReceivableAction{}).
					Where("original_action_id = ? AND action_type = ?", writeOff.Id, BillingReceivableActionReverse).
					Select("COALESCE(SUM(quota), 0)").Scan(&alreadyReversed).Error; err != nil {
					return 0, err
				}
				available := writeOff.Quota - alreadyReversed
				if available <= 0 {
					continue
				}
				take := min(left, available)
				action := &BillingReceivableAction{
					TenantId:              rec.TenantId,
					UserId:                rec.UserId,
					ReceivableId:          rec.Id,
					OperationId:           rec.OperationId,
					ActionType:            BillingReceivableActionReverse,
					SourceType:            "usage_adjustment",
					RequestKey:            requestKey,
					RequestHash:           billingReceivableActionHash("gap_reverse_writeoff", operationID, rec.OperationId, rec.Id, writeOff.Id, take, reductionSeq),
					LineNo:                lineNo,
					Quota:                 take,
					OutstandingAfterQuota: newOutstanding,
					OriginalActionId:      writeOff.Id,
					AdjustmentSequence:    rec.SettlementSequence,
					Reason:                reason,
				}
				if _, err := AppendBillingReceivableActionTx(tx, action); err != nil {
					return 0, err
				}
				lineNo++
				left -= take
			}
			if left > 0 {
				action := &BillingReceivableAction{
					TenantId:              rec.TenantId,
					UserId:                rec.UserId,
					ReceivableId:          rec.Id,
					OperationId:           rec.OperationId,
					ActionType:            BillingReceivableActionReverse,
					SourceType:            "usage_adjustment",
					RequestKey:            requestKey,
					RequestHash:           billingReceivableActionHash("gap_reverse_writeoff_legacy", operationID, rec.OperationId, rec.Id, left, reductionSeq),
					LineNo:                lineNo,
					Quota:                 left,
					OutstandingAfterQuota: newOutstanding,
					AdjustmentSequence:    rec.SettlementSequence,
					Reason:                reason,
				}
				if _, err := AppendBillingReceivableActionTx(tx, action); err != nil {
					return 0, err
				}
				lineNo++
			}
		}
		applied += outReduce + writeOffReverse
	}
	if applied > 0 && tx.Migrator().HasTable(&WalletDebtReceivable{}) {
		var debts []WalletDebtReceivable
		if err := lockForUpdate(tx).
			Where("operation_id = ? AND remaining_quota > 0", operationID).
			Order("id asc").Find(&debts).Error; err != nil {
			return 0, err
		}
		left := applied
		for i := range debts {
			if left <= 0 {
				break
			}
			debt := &debts[i]
			cutDebt := min(left, debt.RemainingQuota)
			newRemaining := debt.RemainingQuota - cutDebt
			status := debt.Status
			if newRemaining == 0 {
				status = WalletDebtStatusRepaid
			}
			if err := tx.Model(&WalletDebtReceivable{}).Where("id = ?", debt.Id).Updates(map[string]any{
				"remaining_quota": newRemaining,
				"status":          status,
			}).Error; err != nil {
				return 0, err
			}
			left -= cutDebt
		}
	}
	return applied, nil
}

// ReverseBillingReceivableRepayTx reverses part of a committed repayment
// action (payment reversal). It restores the receivable outstanding amount and
// the matching wallet debt remaining quota, and appends a reverse action that
// points at the original repay action.
func ReverseBillingReceivableRepayTx(tx *gorm.DB, originalActionID, quota int64, reversalKey, reason string) (int64, error) {
	if tx == nil || originalActionID <= 0 || quota < 0 || strings.TrimSpace(reversalKey) == "" {
		return 0, ErrBillingReceivableActionInvalid
	}
	var action BillingReceivableAction
	if err := lockForUpdate(tx).First(&action, originalActionID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return 0, ErrBillingReceivableActionInvalid
		}
		return 0, err
	}
	if action.ActionType != BillingReceivableActionRepay {
		return 0, ErrBillingReceivableActionInvalid
	}
	var reversed int64
	if err := tx.Model(&BillingReceivableAction{}).
		Where("original_action_id = ? AND action_type = ?", action.Id, BillingReceivableActionReverse).
		Select("COALESCE(SUM(quota), 0)").Scan(&reversed).Error; err != nil {
		return 0, err
	}
	available := action.Quota - reversed
	if available <= 0 {
		return 0, ErrBillingReceivableActionConflict
	}
	if quota == 0 {
		quota = available
	}
	take := min(quota, available)
	var rec BillingReceivable
	if err := lockForUpdate(tx).First(&rec, action.ReceivableId).Error; err != nil {
		return 0, err
	}
	if rec.RepaidQuota < take {
		return 0, ErrBillingReceivableInvalid
	}
	newOutstanding := rec.OutstandingQuota + take
	newRepaid := rec.RepaidQuota - take
	if newOutstanding+newRepaid+rec.WrittenOffQuota+rec.ReversedQuota != rec.OriginalQuota {
		return 0, ErrBillingReceivableInvalid
	}
	result := tx.Model(&BillingReceivable{}).Where("id = ? AND version = ?", rec.Id, rec.Version).Updates(map[string]any{
		"repaid_quota":      newRepaid,
		"outstanding_quota": newOutstanding,
		"version":           gorm.Expr("version + 1"),
	})
	if result.Error != nil {
		return 0, result.Error
	}
	if result.RowsAffected != 1 {
		return 0, ErrBillingReceivableInvalid
	}
	reverseAction := &BillingReceivableAction{
		TenantId:              rec.TenantId,
		UserId:                rec.UserId,
		ReceivableId:          rec.Id,
		OperationId:           rec.OperationId,
		ActionType:            BillingReceivableActionReverse,
		SourceType:            "payment_reversal",
		RequestKey:            reversalKey,
		RequestHash:           billingReceivableActionHash("reverse_repay", rec.OperationId, rec.Id, action.Id, take),
		LineNo:                0,
		Quota:                 take,
		OutstandingAfterQuota: newOutstanding,
		OriginalActionId:      action.Id,
		AdjustmentSequence:    action.AdjustmentSequence,
		Reason:                reason,
	}
	if _, err := AppendBillingReceivableActionTx(tx, reverseAction); err != nil {
		return 0, err
	}
	if tx.Migrator().HasTable(&WalletDebtReceivable{}) {
		var debts []WalletDebtReceivable
		if err := lockForUpdate(tx).
			Where("operation_id = ? AND remaining_quota < principal_quota", rec.OperationId).
			Order("id asc").Find(&debts).Error; err != nil {
			return 0, err
		}
		left := take
		for i := range debts {
			if left <= 0 {
				break
			}
			debt := &debts[i]
			capacity := debt.PrincipalQuota - debt.RemainingQuota
			if capacity <= 0 {
				continue
			}
			add := min(left, capacity)
			if err := tx.Model(&WalletDebtReceivable{}).Where("id = ?", debt.Id).Updates(map[string]any{
				"remaining_quota": debt.RemainingQuota + add,
				"status":          WalletDebtStatusOpen,
			}).Error; err != nil {
				return 0, err
			}
			left -= add
		}
		if left > 0 {
			return 0, ErrBillingReceivableInvalid
		}
	}
	return take, nil
}
