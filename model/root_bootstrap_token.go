package model

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const (
	RootBootstrapStatusPending   = "pending"
	RootBootstrapStatusClaimed   = "claimed"
	RootBootstrapStatusActivated = "activated"
	RootBootstrapStatusRevoked   = "revoked"
)

var (
	ErrRootBootstrapInvalid     = errors.New("Root activation is invalid or expired.")
	ErrRootBootstrapCodeInvalid = errors.New("The authenticator code is incorrect.")
)

// RootBootstrapToken stores only a SHA-256 digest of the operator-provided
// 32-byte activation token. The plaintext is never persisted or logged.
type RootBootstrapToken struct {
	Id          int64  `json:"id" gorm:"primaryKey"`
	TenantId    int64  `json:"tenant_id" gorm:"type:bigint;not null;uniqueIndex:ux_root_bootstrap_account,priority:1"`
	UserId      int64  `json:"user_id" gorm:"type:bigint;not null;uniqueIndex:ux_root_bootstrap_account,priority:2"`
	TokenHash   string `json:"-" gorm:"type:char(64);not null;uniqueIndex"`
	Status      string `json:"status" gorm:"type:varchar(16);not null;index"`
	Version     int64  `json:"version" gorm:"not null;default:1"`
	CreatedAt   int64  `json:"created_at" gorm:"type:bigint;not null"`
	ExpiresAt   int64  `json:"expires_at" gorm:"type:bigint;not null"`
	ClaimedAt   *int64 `json:"claimed_at"`
	ActivatedAt *int64 `json:"activated_at"`
}

type RootBootstrapClaim struct {
	SessionToken string `json:"-"`
	CSRFToken    string `json:"csrf_token"`
	ExpiresAt    int64  `json:"expires_at"`
}

type RootBootstrapEnrollment struct {
	FlowToken   string   `json:"flow_token"`
	Secret      string   `json:"secret"`
	QRCodeData  string   `json:"qr_code_data"`
	BackupCodes []string `json:"backup_codes"`
	ExpiresAt   int64    `json:"expires_at"`
}

type rootBootstrapSessionPayload struct {
	CSRFHash string `json:"csrf_hash"`
	Version  int64  `json:"version"`
}

type rootBootstrapEnrollmentPayload struct {
	TwoFAID       int    `json:"twofa_id"`
	PasswordHash  string `json:"password_hash"`
	SecretHash    string `json:"secret_hash"`
	BootstrapID   int64  `json:"bootstrap_id"`
	SessionFlowID int64  `json:"session_flow_id"`
}

func decodeRootBootstrapToken(encoded string) ([]byte, error) {
	if decoded, err := hex.DecodeString(encoded); err == nil && len(decoded) == 32 {
		return decoded, nil
	}
	for _, encoding := range []*base64.Encoding{base64.RawURLEncoding, base64.URLEncoding, base64.RawStdEncoding, base64.StdEncoding} {
		if decoded, err := encoding.DecodeString(encoded); err == nil && len(decoded) == 32 {
			return decoded, nil
		}
	}
	return nil, ErrRootBootstrapInvalid
}

func rootBootstrapTokenDigest(token []byte) string {
	digest := sha256.Sum256(token)
	return hex.EncodeToString(digest[:])
}

func rootBootstrapCSRFHash(token string) string {
	return common.GenerateHMACWithKey([]byte("root-bootstrap-csrf:"+common.SessionSecret), token)
}

func randomRootBootstrapCSRF() (string, error) {
	random := make([]byte, 32)
	if _, err := rand.Read(random); err != nil {
		return "", fmt.Errorf("generate root bootstrap CSRF token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(random), nil
}

// ReissueRootBootstrapFromFile rotates an unactivated platform Root bootstrap
// from an operator-provided local secret file. The plaintext is never returned
// or logged. Rotating the digest and version invalidates the old token and all
// outstanding bootstrap/enrollment sessions.
func ReissueRootBootstrapFromFile() error {
	token, err := readRootBootstrapToken(os.Getenv(rootBootstrapTokenFileEnv))
	if err != nil {
		return err
	}
	digest := rootBootstrapTokenDigest(token)
	now := time.Now()
	return DB.Transaction(func(tx *gorm.DB) error {
		var bootstrap RootBootstrapToken
		if err := lockForUpdate(tx).First(&bootstrap).Error; err != nil {
			return err
		}
		var root User
		if err := lockForUpdate(tx).First(&root, bootstrap.UserId).Error; err != nil {
			return err
		}
		if root.TenantId != bootstrap.TenantId || root.TenantId != GetPlatformTenantId() || root.Role != common.RoleRootUser {
			return errors.New("root bootstrap reissue is restricted to the pending platform root")
		}
		if root.Status != common.UserStatusDisabled || bootstrap.Status == RootBootstrapStatusActivated {
			return errors.New("activated platform root cannot reissue its bootstrap token")
		}
		if subtle.ConstantTimeCompare([]byte(bootstrap.TokenHash), []byte(digest)) == 1 {
			return errors.New("root bootstrap reissue requires a new token")
		}
		result := tx.Model(&RootBootstrapToken{}).
			Where("id = ? AND version = ? AND status <> ?", bootstrap.Id, bootstrap.Version, RootBootstrapStatusActivated).
			Updates(map[string]any{
				"token_hash": digest, "status": RootBootstrapStatusPending,
				"version": gorm.Expr("version + 1"), "created_at": now.Unix(),
				"expires_at": now.Add(15 * time.Minute).Unix(), "claimed_at": nil, "activated_at": nil,
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrRootBootstrapInvalid
		}
		if err := tx.Model(&AuthFlow{}).
			Where("user_id = ? AND purpose IN ? AND consumed_at IS NULL", root.Id, []string{AuthFlowPurposeRootBootstrap, AuthFlowPurposeRootEnrollment}).
			Update("consumed_at", now).Error; err != nil {
			return err
		}
		if err := tx.Unscoped().Where("user_id = ? AND is_enabled = ?", root.Id, false).Delete(&TwoFA{}).Error; err != nil {
			return err
		}
		return tx.Unscoped().Where("user_id = ?", root.Id).Delete(&TwoFABackupCode{}).Error
	})
}

func ClaimRootBootstrap(encodedToken string) (*RootBootstrapClaim, error) {
	token, err := decodeRootBootstrapToken(encodedToken)
	if err != nil {
		return nil, ErrRootBootstrapInvalid
	}
	csrf, err := randomRootBootstrapCSRF()
	if err != nil {
		return nil, err
	}
	claim := &RootBootstrapClaim{CSRFToken: csrf}
	err = DB.Transaction(func(tx *gorm.DB) error {
		var bootstrap RootBootstrapToken
		if err := tx.Where("token_hash = ?", rootBootstrapTokenDigest(token)).First(&bootstrap).Error; err != nil {
			return ErrRootBootstrapInvalid
		}
		now := time.Now()
		result := tx.Model(&RootBootstrapToken{}).
			Where("id = ? AND status = ? AND expires_at > ?", bootstrap.Id, RootBootstrapStatusPending, now.Unix()).
			Updates(map[string]any{"status": RootBootstrapStatusClaimed, "claimed_at": now.Unix(), "version": gorm.Expr("version + 1")})
		if result.Error != nil || result.RowsAffected != 1 {
			return ErrRootBootstrapInvalid
		}
		if err := tx.First(&bootstrap, bootstrap.Id).Error; err != nil {
			return err
		}
		var root User
		if err := tx.First(&root, bootstrap.UserId).Error; err != nil {
			return err
		}
		if root.TenantId != bootstrap.TenantId || root.Role != common.RoleRootUser || root.Status != common.UserStatusDisabled || root.TenantId != GetPlatformTenantId() {
			return ErrRootBootstrapInvalid
		}
		expiresAt := now.Add(10 * time.Minute)
		if configured := time.Unix(bootstrap.ExpiresAt, 0); configured.Before(expiresAt) {
			expiresAt = configured
		}
		if !expiresAt.After(now) {
			return ErrRootBootstrapInvalid
		}
		payload, err := common.Marshal(rootBootstrapSessionPayload{CSRFHash: rootBootstrapCSRFHash(csrf), Version: bootstrap.Version})
		if err != nil {
			return err
		}
		sessionToken, _, err := createAuthFlowWithTx(tx, AuthFlowCreate{
			Purpose: AuthFlowPurposeRootBootstrap, UserId: root.Id, SessionId: strconv.FormatInt(bootstrap.Id, 10),
			Payload: string(payload), ExpiresAt: expiresAt,
		})
		if err != nil {
			return err
		}
		claim.SessionToken = sessionToken
		claim.ExpiresAt = expiresAt.Unix()
		return nil
	})
	if err != nil {
		return nil, err
	}
	return claim, nil
}

func validateRootBootstrapSession(tx *gorm.DB, sessionToken, csrf string, consume bool) (*AuthFlow, *RootBootstrapToken, *rootBootstrapSessionPayload, error) {
	var flow AuthFlow
	query := applyAuthFlowMatch(tx, sessionToken, AuthFlowMatch{Purpose: AuthFlowPurposeRootBootstrap})
	if err := query.First(&flow).Error; err != nil || flow.ConsumedAt != nil || !flow.ExpiresAt.After(time.Now()) {
		return nil, nil, nil, ErrRootBootstrapInvalid
	}
	var payload rootBootstrapSessionPayload
	if err := common.UnmarshalJsonStr(flow.Payload, &payload); err != nil {
		return nil, nil, nil, err
	}
	if subtle.ConstantTimeCompare([]byte(payload.CSRFHash), []byte(rootBootstrapCSRFHash(csrf))) != 1 {
		return nil, nil, nil, ErrRootBootstrapInvalid
	}
	var bootstrap RootBootstrapToken
	if err := lockForUpdate(tx).Where("user_id = ? AND status = ? AND version = ? AND expires_at > ?", flow.UserId, RootBootstrapStatusClaimed, payload.Version, time.Now().Unix()).First(&bootstrap).Error; err != nil {
		return nil, nil, nil, ErrRootBootstrapInvalid
	}
	if flow.SessionId != strconv.FormatInt(bootstrap.Id, 10) {
		return nil, nil, nil, ErrRootBootstrapInvalid
	}
	if consume {
		now := time.Now()
		result := tx.Model(&AuthFlow{}).Where("id = ? AND consumed_at IS NULL AND expires_at > ?", flow.Id, now).Update("consumed_at", now)
		if result.Error != nil || result.RowsAffected != 1 {
			return nil, nil, nil, ErrRootBootstrapInvalid
		}
	}
	return &flow, &bootstrap, &payload, nil
}

func EnrollRootBootstrap(sessionToken, csrf, password string) (*RootBootstrapEnrollment, error) {
	passwordHash, err := common.HashAccountPassword(password)
	if err != nil {
		return nil, err
	}
	enrollment := &RootBootstrapEnrollment{}
	err = DB.Transaction(func(tx *gorm.DB) error {
		session, bootstrap, _, err := validateRootBootstrapSession(tx, sessionToken, csrf, false)
		if err != nil {
			return err
		}
		var root User
		if err := tx.First(&root, bootstrap.UserId).Error; err != nil {
			return err
		}
		key, err := common.GenerateTOTPSecret(root.Username)
		if err != nil {
			return err
		}
		codes, err := common.GenerateBackupCodes()
		if err != nil {
			return err
		}
		var existing TwoFA
		err = lockForUpdate(tx).Where("user_id = ?", root.Id).First(&existing).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err == nil {
			if existing.IsEnabled {
				return ErrRootBootstrapInvalid
			}
			if err := tx.Unscoped().Delete(&existing).Error; err != nil {
				return err
			}
		}
		pending := &TwoFA{UserId: root.Id, Secret: key.Secret(), IsEnabled: false}
		if err := tx.Create(pending).Error; err != nil {
			return err
		}
		if err := replaceBackupCodesWithTx(tx, root.Id, codes); err != nil {
			return err
		}
		expiresAt := session.ExpiresAt
		flowPayload, err := common.Marshal(rootBootstrapEnrollmentPayload{
			TwoFAID: pending.Id, PasswordHash: passwordHash,
			SecretHash:  common.GenerateHMACWithKey([]byte("root-bootstrap-enrollment:"+common.SessionSecret), pending.Secret),
			BootstrapID: bootstrap.Id, SessionFlowID: session.Id,
		})
		if err != nil {
			return err
		}
		flowToken, _, err := createAuthFlowWithTx(tx, AuthFlowCreate{
			Purpose: AuthFlowPurposeRootEnrollment, UserId: root.Id, SessionId: strconv.FormatInt(session.Id, 10),
			Payload: string(flowPayload), ExpiresAt: expiresAt,
		})
		if err != nil {
			return err
		}
		enrollment.FlowToken = flowToken
		enrollment.Secret = pending.Secret
		enrollment.QRCodeData = common.GenerateQRCodeData(pending.Secret, root.Username)
		enrollment.BackupCodes = codes
		enrollment.ExpiresAt = expiresAt.Unix()
		return nil
	})
	if err != nil {
		return nil, err
	}
	return enrollment, nil
}

func ActivateRootBootstrap(sessionToken, csrf, flowToken, code string) error {
	cleanCode, err := common.ValidateNumericCode(code)
	if err != nil {
		return ErrRootBootstrapCodeInvalid
	}
	var activatedUserID int
	_, err = ConsumeAuthFlowWithAction(flowToken, AuthFlowMatch{Purpose: AuthFlowPurposeRootEnrollment}, func(tx *gorm.DB, flow *AuthFlow) error {
		var enrollment rootBootstrapEnrollmentPayload
		if err := common.UnmarshalJsonStr(flow.Payload, &enrollment); err != nil {
			return err
		}
		session, bootstrap, _, err := validateRootBootstrapSession(tx, sessionToken, csrf, true)
		if err != nil {
			return err
		}
		if enrollment.BootstrapID != bootstrap.Id || enrollment.SessionFlowID != session.Id || flow.SessionId != strconv.FormatInt(session.Id, 10) || flow.UserId != int(bootstrap.UserId) {
			return ErrRootBootstrapInvalid
		}
		var pending TwoFA
		if err := lockForUpdate(tx).Where("id = ? AND user_id = ? AND is_enabled = ?", enrollment.TwoFAID, bootstrap.UserId, false).First(&pending).Error; err != nil {
			return ErrRootBootstrapInvalid
		}
		secretHash := common.GenerateHMACWithKey([]byte("root-bootstrap-enrollment:"+common.SessionSecret), pending.Secret)
		if !hmac.Equal([]byte(enrollment.SecretHash), []byte(secretHash)) {
			return ErrRootBootstrapInvalid
		}
		if !common.ValidateTOTPCode(pending.Secret, cleanCode) {
			return ErrRootBootstrapCodeInvalid
		}
		var root User
		if err := lockForUpdate(tx).First(&root, bootstrap.UserId).Error; err != nil {
			return err
		}
		if root.Status != common.UserStatusDisabled || root.Role != common.RoleRootUser || root.TenantId != bootstrap.TenantId {
			return ErrRootBootstrapInvalid
		}
		if _, err := IncrementUserAuthVersionWithTx(tx, root.Id); err != nil {
			return err
		}
		if err := tx.Model(&User{}).Where("id = ? AND status = ?", root.Id, common.UserStatusDisabled).Updates(map[string]any{
			"password": enrollment.PasswordHash, "status": common.UserStatusEnabled,
		}).Error; err != nil {
			return err
		}
		if err := tx.Model(&TwoFA{}).Where("id = ? AND is_enabled = ?", pending.Id, false).Updates(map[string]any{
			"is_enabled": true, "failed_attempts": 0, "locked_until": nil,
		}).Error; err != nil {
			return err
		}
		now := time.Now().Unix()
		if err := tx.Model(&RootBootstrapToken{}).Where("id = ? AND status = ? AND version = ?", bootstrap.Id, RootBootstrapStatusClaimed, bootstrap.Version).Updates(map[string]any{
			"status": RootBootstrapStatusActivated, "activated_at": now,
		}).Error; err != nil {
			return err
		}
		var setupCount int64
		if err := tx.Model(&Setup{}).Count(&setupCount).Error; err != nil {
			return err
		}
		if setupCount == 0 {
			if err := tx.Create(&Setup{Version: common.Version, InitializedAt: now}).Error; err != nil {
				return err
			}
		}
		activatedUserID = root.Id
		return nil
	})
	if errors.Is(err, ErrAuthFlowInvalid) || errors.Is(err, ErrAuthFlowExpired) || errors.Is(err, ErrAuthFlowConsumed) {
		return ErrRootBootstrapInvalid
	}
	if err != nil {
		return err
	}
	return PublishUserAuthCache(activatedUserID)
}
