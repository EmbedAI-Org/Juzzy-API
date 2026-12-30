package model

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const anonymizedUsernameLength = 20

var anonymizedUsernamePattern = regexp.MustCompile(`^d_[0-9a-f]{18}$`)

// IsReservedDeletionUsername reports whether username collides with the
// irreversible placeholder format written by account anonymization.
func IsReservedDeletionUsername(username string) bool {
	return anonymizedUsernamePattern.MatchString(strings.ToLower(strings.TrimSpace(username)))
}

// IsReservedDeletionEmail reports whether email belongs to the reserved
// deleted-account domain.
func IsReservedDeletionEmail(email string) bool {
	normalized := strings.ToLower(strings.TrimSpace(email))
	return strings.HasSuffix(normalized, "@"+DeletedEmailDomain)
}

// GenerateAnonymizedUsername creates a fresh d_ + 18 hex placeholder using 9
// bytes from crypto/rand, keeping the total at 20 ASCII characters.
func GenerateAnonymizedUsername() (string, error) {
	buf := make([]byte, 9)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return "d_" + hex.EncodeToString(buf), nil
}

func anonymizedEmailFor(username string) string {
	return strings.ToLower(username) + "@" + DeletedEmailDomain
}

// ValidateUserIdentityAllowed rejects reserved anonymization placeholders on
// every account creation or rename path.
func ValidateUserIdentityAllowed(username, email string) error {
	if IsReservedDeletionUsername(username) {
		return errors.New("username is reserved")
	}
	if email != "" && IsReservedDeletionEmail(email) {
		return errors.New("email domain is reserved")
	}
	return nil
}

// AccountDeletionCaller describes the verified operator initiating or
// finalizing an account deletion. All fields are derived server-side.
type AccountDeletionCaller struct {
	TenantID                int64
	UserID                  int
	OperatorID              int
	IsRoot                  bool
	AuthProofRef            string
	AuthProofExpiresAt      int64
	RecentlyReauthenticated bool
	// ForfeitUnpaidBalance records the user's explicit confirmation that
	// non-refundable unpaid balances (manual compensation / redeemed prepaid
	// quota) are abandoned so they may be written off before deletion.
	ForfeitUnpaidBalance bool
}

func (caller AccountDeletionCaller) authorizedFor(req *AccountDeletionRequest) bool {
	if req == nil || caller.TenantID <= 0 || caller.TenantID != req.TenantId {
		return false
	}
	if !caller.IsRoot && caller.OperatorID != req.OperatorId {
		return false
	}
	return caller.RecentlyReauthenticated || caller.IsRoot
}

// RequestAccountDeletion creates (or returns) the single active deletion
// request for a user within their tenant.
func RequestAccountDeletion(caller AccountDeletionCaller) (*AccountDeletionRequest, error) {
	if caller.TenantID <= 0 || caller.UserID <= 0 {
		return nil, ErrAccountDeletionForbidden
	}
	if !caller.IsRoot && caller.OperatorID != caller.UserID {
		return nil, ErrAccountDeletionForbidden
	}
	if !caller.RecentlyReauthenticated && !caller.IsRoot {
		return nil, ErrAccountDeletionForbidden
	}
	if caller.AuthProofRef == "" || caller.AuthProofExpiresAt <= time.Now().Unix() {
		return nil, ErrAccountDeletionProofStale
	}
	var result *AccountDeletionRequest
	err := DB.Transaction(func(tx *gorm.DB) error {
		var user User
		if err := lockForUpdate(tx).First(&user, caller.UserID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAccountDeletionNotFound
			}
			return err
		}
		if user.TenantId != caller.TenantID {
			return ErrAccountDeletionForbidden
		}
		if user.Role >= common.RoleRootUser {
			return ErrAccountDeletionForbidden
		}
		now := time.Now().Unix()
		var existing AccountDeletionRequest
		err := lockForUpdate(tx).Where("user_id = ?", caller.UserID).Order("id desc").First(&existing).Error
		if err == nil {
			switch existing.Status {
			case AccountDeletionStatusAnonymized:
				result = &existing
				return nil
			case AccountDeletionStatusPending, AccountDeletionStatusClearing:
				// Re-authenticating after a previous proof expired refreshes the
				// stored proof so finalization can proceed with the new proof.
				if err := tx.Model(&AccountDeletionRequest{}).Where("id = ?", existing.Id).Updates(map[string]any{
					"auth_proof_ref":        caller.AuthProofRef,
					"auth_proof_expires_at": caller.AuthProofExpiresAt,
					"updated_at":            now,
				}).Error; err != nil {
					return err
				}
				existing.AuthProofRef = caller.AuthProofRef
				existing.AuthProofExpiresAt = caller.AuthProofExpiresAt
				existing.UpdatedAt = now
				result = &existing
				return nil
			}
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		request := &AccountDeletionRequest{
			TenantId:           caller.TenantID,
			UserId:             caller.UserID,
			OperatorId:         caller.OperatorID,
			AuthProofRef:       caller.AuthProofRef,
			AuthProofExpiresAt: caller.AuthProofExpiresAt,
			Status:             AccountDeletionStatusPending,
			CreatedAt:          now,
			UpdatedAt:          now,
		}
		if err := tx.Create(request).Error; err != nil {
			return err
		}
		result = request
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// hasBillingHistory reports whether the account still holds wallet balance,
// outstanding debt or pending wallet settlement that must be cleared before
// the account can be anonymized.
func hasBillingHistory(tx *gorm.DB, user *User) (bool, error) {
	if user == nil {
		return false, nil
	}
	if user.Quota != 0 || user.AffQuota != 0 || user.AffHistoryQuota != 0 {
		return true, nil
	}
	var count int64
	if err := tx.Model(&WalletDebtReceivable{}).
		Where("tenant_id = ? AND user_id = ? AND remaining_quota > 0", user.TenantId, user.Id).
		Count(&count).Error; err != nil {
		return false, err
	}
	if count > 0 {
		return true, nil
	}
	if err := tx.Model(&WalletFundingHold{}).
		Where("tenant_id = ? AND user_id = ? AND status = ?", user.TenantId, user.Id, WalletHoldStatusActive).
		Count(&count).Error; err != nil {
		return false, err
	}
	if count > 0 {
		return true, nil
	}
	if err := tx.Model(&WalletPendingEvent{}).
		Where("tenant_id = ? AND user_id = ? AND status = ?", user.TenantId, user.Id, WalletPendingStatusPending).
		Count(&count).Error; err != nil {
		return false, err
	}
	if count > 0 {
		return true, nil
	}
	if tx.Migrator().HasTable(&TopUp{}) {
		if err := tx.Model(&TopUp{}).
			Where("tenant_id = ? AND user_id = ? AND status = ?", user.TenantId, user.Id, common.TopUpStatusPending).
			Count(&count).Error; err != nil {
			return false, err
		}
		if count > 0 {
			return true, nil
		}
	}
	if tx.Migrator().HasTable(&MerchantPrepaidOrder{}) {
		if err := tx.Model(&MerchantPrepaidOrder{}).
			Where("tenant_id = ? AND owner_user_id = ? AND status = ?", user.TenantId, user.Id, PrepaidOrderStatusPending).
			Count(&count).Error; err != nil {
			return false, err
		}
	}
	return count > 0, nil
}

// ClearAccountFundsTx processes funding lots for an account deletion request.
// Refundable customer-paid balances are refunded through their original top-up
// orders first, reducing the order net collected amount, the original funding
// lot and the users.quota projection together. Customer-paid balances whose
// original order cannot be refunded are never written off; they stay untouched
// and keep the request in clearing for manual handling. Outstanding debt is
// never erased by a deletion either. Only unpaid balances (manual compensation
// and redeemed merchant-prepaid quota) are written off, per original lot, and
// only after the user explicitly confirmed abandoning them. The user quota
// projection is reduced by the exact written-off amount so the P0 invariant
// still holds.
func ClearAccountFundsTx(tx *gorm.DB, requestID int64, operatorID int, forfeitUnpaid bool) error {
	if tx == nil || requestID <= 0 {
		return ErrAccountDeletionNotFound
	}
	var req AccountDeletionRequest
	if err := tx.First(&req, requestID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrAccountDeletionNotFound
		}
		return err
	}
	if _, _, err := VerifyWalletProjectionTx(tx, req.TenantId, req.UserId); err != nil {
		return err
	}
	frozen, _, err := IsUserWalletFrozenTx(tx, req.TenantId, req.UserId)
	if err != nil {
		return err
	}
	if frozen {
		return ErrWalletFrozen
	}
	var pendingEvents int64
	if err := tx.Model(&WalletPendingEvent{}).
		Where("tenant_id = ? AND user_id = ? AND status = ?", req.TenantId, req.UserId, WalletPendingStatusPending).
		Count(&pendingEvents).Error; err != nil {
		return err
	}
	if pendingEvents > 0 {
		return ErrWalletPendingEventInvalid
	}

	// All writes happen inside a savepoint so a mid-flight failure rolls back
	// cleanly before the caller persists the clearing state.
	return tx.Transaction(func(sub *gorm.DB) error {
		now := time.Now().Unix()
		var lots []WalletFundingLot
		if err := lockForUpdate(sub).
			Where("tenant_id = ? AND user_id = ? AND remaining_quota > 0", req.TenantId, req.UserId).
			Order("id asc").Find(&lots).Error; err != nil {
			return err
		}
		for i := range lots {
			lot := &lots[i]
			if lot.SourceType != WalletLotSourceCustomerPaid {
				continue
			}
			if !sub.Migrator().HasTable(&TopUp{}) {
				continue
			}
			var order TopUp
			err := sub.Select("id", "tenant_id", "trade_no").
				Where("id = ? AND tenant_id = ?", lot.RefId, req.TenantId).
				First(&order).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				// No original order can be located for this lot (for example
				// an imported or synthetic balance). Leave it untouched for
				// manual follow-up; the request stays in clearing.
				continue
			}
			if err != nil {
				return err
			}
			if _, err := RefundPaidTopUpOrderTx(sub, PaidTopUpRefundRequest{
				TenantID:   req.TenantId,
				TradeNo:    order.TradeNo,
				Reason:     "account deletion",
				OperatorID: operatorID,
			}); err != nil {
				return err
			}
		}
		var writtenOff int64
		if forfeitUnpaid {
			for i := range lots {
				lot := &lots[i]
				switch lot.SourceType {
				case WalletLotSourceManualCompensation, WalletLotSourceMerchantPrepaid:
				default:
					// Customer-paid quota requires an original-order refund and must
					// never be confiscated by a write-off.
					continue
				}
				seq := 1
				var existing int64
				if err := sub.Model(&AccountDeletionWriteoff{}).
					Where("user_id = ? AND funding_lot_id = ?", req.UserId, lot.Id).
					Count(&existing).Error; err != nil {
					return err
				}
				seq += int(existing)
				if lot.SourceType == WalletLotSourceMerchantPrepaid {
					seq = int(existing) + 1
				}
				compensationRef := lot.SourceKey
				if lot.SourceType == WalletLotSourceManualCompensation && lot.RefType == "compensation" && lot.RefId > 0 {
					compensationRef = fmt.Sprintf("compensation:%d", lot.RefId)
				}
				writeoff := &AccountDeletionWriteoff{
					TenantId:        req.TenantId,
					UserId:          req.UserId,
					FundingLotId:    lot.Id,
					ActionSeq:       seq,
					Quota:           lot.RemainingQuota,
					CompensationRef: compensationRef,
					OperatorId:      operatorID,
					CreatedAt:       now,
				}
				if err := sub.Create(writeoff).Error; err != nil {
					return err
				}
				updates := map[string]any{
					"remaining_quota":          0,
					"commissionable_remaining": 0,
					"status":                   WalletLotStatusWrittenOff,
					"version":                  lot.Version + 1,
					"updated_at":               now,
				}
				res := sub.Model(&WalletFundingLot{}).
					Where("id = ? AND version = ?", lot.Id, lot.Version).Updates(updates)
				if res.Error != nil {
					return res.Error
				}
				if res.RowsAffected != 1 {
					return ErrWalletProjectionMismatch
				}
				actionKey := fmt.Sprintf("account_deletion:%d:lot:%d:seq:%d", req.Id, lot.Id, seq)
				action := &WalletFundingAction{
					TenantId:            req.TenantId,
					UserId:              req.UserId,
					FundingLotId:        lot.Id,
					ActionType:          WalletActionWriteoff,
					ActionKey:           &actionKey,
					SourceType:          lot.SourceType,
					QuotaDelta:          -lot.RemainingQuota,
					CommissionableDelta: -lot.CommissionableRemaining,
					RefType:             "account_deletion",
					RefId:               req.Id,
					Note:                "account deletion write-off",
					CreatedAt:           now,
				}
				if err := sub.Create(action).Error; err != nil {
					return err
				}
				writtenOff += lot.RemainingQuota
			}

			userUpdates := map[string]any{
				"aff_quota":   0,
				"aff_history": 0,
			}
			if writtenOff > 0 {
				userUpdates["quota"] = gorm.Expr("quota - ?", writtenOff)
			}
			if err := sub.Model(&User{}).Where("id = ?", req.UserId).Updates(userUpdates).Error; err != nil {
				return err
			}
		}
		if _, _, err := VerifyWalletProjectionTx(sub, req.TenantId, req.UserId); err != nil {
			return err
		}
		return nil
	})
}

// FinalizeAccountDeletionTx locks and consumes a deletion request. Clean
// accounts are anonymized immediately; accounts with billing history stop in
// clearing and return ErrAccountDeletionHasFunds. Finalization verifies every
// precondition itself rather than trusting request creation.
func FinalizeAccountDeletionTx(tx *gorm.DB, requestID int64, caller AccountDeletionCaller) (*AccountDeletionRequest, error) {
	if tx == nil || requestID <= 0 {
		return nil, ErrAccountDeletionNotFound
	}
	now := time.Now().Unix()
	var req AccountDeletionRequest
	if err := lockForUpdate(tx).First(&req, requestID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrAccountDeletionNotFound
		}
		return nil, err
	}
	if req.Status == AccountDeletionStatusAnonymized {
		return &req, nil
	}
	if req.AuthProofExpiresAt <= now {
		return &req, ErrAccountDeletionProofStale
	}
	if !caller.authorizedFor(&req) {
		return &req, ErrAccountDeletionForbidden
	}
	var user User
	if err := lockForUpdate(tx).Unscoped().First(&user, req.UserId).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return &req, ErrAccountDeletionNotFound
		}
		return &req, err
	}
	if user.TenantId != req.TenantId {
		return &req, ErrAccountDeletionForbidden
	}
	if user.Role >= common.RoleRootUser {
		return &req, ErrAccountDeletionForbidden
	}
	if user.DeletedAt.Valid && req.Status == AccountDeletionStatusAnonymized {
		return &req, nil
	}
	hasHistory, err := hasBillingHistory(tx, &user)
	if err != nil {
		return &req, err
	}
	if hasHistory {
		clearErr := ClearAccountFundsTx(tx, req.Id, caller.OperatorID, caller.ForfeitUnpaidBalance)
		if clearErr != nil {
			req.Status = AccountDeletionStatusClearing
			req.FailureReason = clearErr.Error()
			req.UpdatedAt = now
			if err := tx.Model(&AccountDeletionRequest{}).Where("id = ?", req.Id).Updates(map[string]any{
				"status":         AccountDeletionStatusClearing,
				"failure_reason": clearErr.Error(),
				"updated_at":     now,
			}).Error; err != nil {
				return &req, err
			}
			_ = invalidateUserCache(req.UserId)
			return &req, ErrAccountDeletionHasFunds
		}
		if err := lockForUpdate(tx).Unscoped().First(&user, req.UserId).Error; err != nil {
			return &req, err
		}
		remaining, err := hasBillingHistory(tx, &user)
		if err != nil {
			return &req, err
		}
		if remaining {
			req.Status = AccountDeletionStatusClearing
			req.UpdatedAt = now
			if err := tx.Model(&AccountDeletionRequest{}).Where("id = ?", req.Id).Updates(map[string]any{
				"status":     AccountDeletionStatusClearing,
				"updated_at": now,
			}).Error; err != nil {
				return &req, err
			}
			_ = invalidateUserCache(req.UserId)
			return &req, ErrAccountDeletionHasFunds
		}
		clearedAt := now
		req.FundingClearedAt = &clearedAt
		if err := tx.Model(&AccountDeletionRequest{}).Where("id = ?", req.Id).Update("funding_cleared_at", clearedAt).Error; err != nil {
			return &req, err
		}
	}

	placeholder, err := allocateAnonymizedUsernameTx(tx)
	if err != nil {
		return &req, err
	}
	if err := anonymizeUserTx(tx, &user, placeholder, now); err != nil {
		return &req, err
	}
	if err := tx.Model(&AccountDeletionRequest{}).Where("id = ?", req.Id).Updates(map[string]any{
		"status":              AccountDeletionStatusAnonymized,
		"anonymized_username": placeholder,
		"funding_cleared_at":  now,
		"updated_at":          now,
	}).Error; err != nil {
		return &req, err
	}
	req.Status = AccountDeletionStatusAnonymized
	req.AnonymizedUsername = &placeholder
	req.FundingClearedAt = &now
	req.UpdatedAt = now
	return &req, nil
}

func allocateAnonymizedUsernameTx(tx *gorm.DB) (string, error) {
	for range 8 {
		candidate, err := GenerateAnonymizedUsername()
		if err != nil {
			return "", err
		}
		if len(candidate) != anonymizedUsernameLength {
			continue
		}
		var count int64
		if err := tx.Model(&AccountDeletionRequest{}).Where("anonymized_username = ?", candidate).Count(&count).Error; err != nil {
			return "", err
		}
		if count > 0 {
			continue
		}
		if err := tx.Model(&User{}).Unscoped().Where("LOWER(username) = ?", candidate).Count(&count).Error; err != nil {
			return "", err
		}
		if count == 0 {
			return candidate, nil
		}
	}
	return "", ErrAccountDeletionAnonymousID
}

func anonymizeUserTx(tx *gorm.DB, user *User, placeholder string, now int64) error {
	if err := deleteUserAuthenticationData(tx, user.Id); err != nil {
		return err
	}
	if _, err := DeleteUserAccessTokensWithTx(tx, user.Id); err != nil {
		return err
	}
	authVersion, err := IncrementUserAuthVersionWithTx(tx, user.Id)
	if err != nil {
		return err
	}
	email := anonymizedEmailFor(placeholder)
	updates := map[string]any{
		"username":         placeholder,
		"display_name":     placeholder,
		"email":            email,
		"normalized_email": email,
		"password":         "",
		"github_id":        "",
		"discord_id":       "",
		"oidc_id":          "",
		"wechat_id":        "",
		"telegram_id":      "",
		"linux_do_id":      "",
		"access_token":     nil,
		"stripe_customer":  "",
		"aff_code":         placeholder,
		"status":           common.UserStatusDisabled,
		"auth_version":     authVersion,
		"deleted_at":       time.Unix(now, 0),
	}
	if err := tx.Unscoped().Model(&User{}).Where("id = ?", user.Id).Updates(updates).Error; err != nil {
		return err
	}
	user.Username = placeholder
	user.DisplayName = placeholder
	user.Email = email
	user.NormalizedEmail = &email
	user.Password = ""
	user.AuthVersion = authVersion
	user.Status = common.UserStatusDisabled
	user.DeletedAt = gorm.DeletedAt{Time: time.Unix(now, 0), Valid: true}
	if err := invalidateUserCache(user.Id); err != nil {
		common.SysError(common.LogText("invalidate anonymized user cache failed: %s", err.Error()))
	}
	return nil
}
