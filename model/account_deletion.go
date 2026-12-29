package model

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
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
		var existing AccountDeletionRequest
		err := lockForUpdate(tx).Where("user_id = ?", caller.UserID).Order("id desc").First(&existing).Error
		if err == nil {
			switch existing.Status {
			case AccountDeletionStatusAnonymized, AccountDeletionStatusPending, AccountDeletionStatusClearing:
				result = &existing
				return nil
			}
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		now := time.Now().Unix()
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

// hasBillingHistory reports whether the account has any wallet balance or
// historical billing records. Stage 02 parks such accounts in clearing.
func hasBillingHistory(tx *gorm.DB, user *User) (bool, error) {
	if user == nil {
		return false, nil
	}
	if user.Quota != 0 || user.UsedQuota != 0 || user.AffQuota != 0 || user.AffHistoryQuota != 0 {
		return true, nil
	}
	var count int64
	if err := tx.Model(&TopUp{}).Where("user_id = ?", user.Id).Count(&count).Error; err != nil {
		return false, err
	}
	if count > 0 {
		return true, nil
	}
	return false, nil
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
		req.Status = AccountDeletionStatusClearing
		req.UpdatedAt = now
		if err := tx.Model(&AccountDeletionRequest{}).Where("id = ?", req.Id).Updates(map[string]any{
			"status":     AccountDeletionStatusClearing,
			"updated_at": now,
		}).Error; err != nil {
			return &req, err
		}
		return &req, ErrAccountDeletionHasFunds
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
