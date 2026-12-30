package model

import (
	"errors"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func finalizeDeletion(t *testing.T, requestID int64, caller AccountDeletionCaller) error {
	t.Helper()
	var result error
	err := DB.Transaction(func(tx *gorm.DB) error {
		_, result = FinalizeAccountDeletionTx(tx, requestID, caller)
		if errors.Is(result, ErrAccountDeletionHasFunds) {
			return nil
		}
		return result
	})
	if err != nil {
		return err
	}
	return result
}

func TestAccountDeletionBlocksPendingTopUpOrder(t *testing.T) {
	f := setupAccountIsolation(t)
	user := &User{Username: "pending-user", Password: "offlineQA", Status: common.UserStatusEnabled, TenantId: f.tenantA.Id, AffCode: "pu"}
	require.NoError(t, f.db.Create(user).Error)
	order, err := CreatePaidTopUpOrder(PaidTopUpInput{TenantId: user.TenantId, UserId: user.Id, TradeNo: "pending-topup-1", PaymentProvider: "offline", PaymentMethod: "offline", PaidMinor: 10000})
	require.NoError(t, err)
	require.Equal(t, common.TopUpStatusPending, order.Status)

	caller := AccountDeletionCaller{
		TenantID: user.TenantId, UserID: user.Id, OperatorID: user.Id,
		RecentlyReauthenticated: true, AuthProofRef: "proof-1", AuthProofExpiresAt: time.Now().Unix() + 600,
	}
	request, err := RequestAccountDeletion(caller)
	if err == nil {
		require.ErrorIs(t, finalizeDeletion(t, request.Id, caller), ErrAccountDeletionHasFunds)
	}
	var stored User
	require.NoError(t, f.db.First(&stored, user.Id).Error)
	require.Equal(t, "pending-user", stored.Username)
	require.False(t, stored.DeletedAt.Valid)

	// Once the order reaches a terminal state the clean account may be deleted.
	require.NoError(t, f.db.Model(&TopUp{}).Where("id = ?", order.Id).Update("status", common.TopUpStatusExpired).Error)
	request, err = RequestAccountDeletion(caller)
	require.NoError(t, err)
	require.NoError(t, finalizeDeletion(t, request.Id, caller))
	require.NoError(t, f.db.Unscoped().First(&stored, user.Id).Error)
	require.True(t, stored.DeletedAt.Valid)
}

func TestAccountDeletionBlocksPendingPrepaidOrder(t *testing.T) {
	f := setupAccountIsolation(t)
	user := &User{Username: "pending-owner", Password: "offlineQA", Status: common.UserStatusEnabled, TenantId: f.tenantA.Id, AffCode: "po"}
	require.NoError(t, f.db.Create(user).Error)
	require.NoError(t, f.db.Exec(`CREATE TABLE merchant_prepaid_orders (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		tenant_id INTEGER NOT NULL,
		owner_user_id INTEGER NOT NULL DEFAULT 0,
		status TEXT NOT NULL
	)`).Error)
	require.NoError(t, f.db.Exec(`INSERT INTO merchant_prepaid_orders (tenant_id, owner_user_id, status) VALUES (?, ?, ?)`,
		f.tenantA.Id, user.Id, "pending").Error)

	caller := AccountDeletionCaller{
		TenantID: user.TenantId, UserID: user.Id, OperatorID: user.Id,
		RecentlyReauthenticated: true, AuthProofRef: "proof-2", AuthProofExpiresAt: time.Now().Unix() + 600,
	}
	request, err := RequestAccountDeletion(caller)
	if err == nil {
		require.ErrorIs(t, finalizeDeletion(t, request.Id, caller), ErrAccountDeletionHasFunds)
	}
	var stored User
	require.NoError(t, f.db.First(&stored, user.Id).Error)
	require.False(t, stored.DeletedAt.Valid)
}

func TestAccountDeletionRefreshesExpiredProofAfterClearing(t *testing.T) {
	f := setupAccountIsolation(t)
	user := &User{Username: "clearing-user", Password: "offlineQA", Status: common.UserStatusEnabled, TenantId: f.tenantA.Id, AffCode: "cu"}
	require.NoError(t, f.db.Create(user).Error)
	_, err := CreditWalletWithLotTx(f.db, CreditWalletLotRequest{
		TenantId: user.TenantId, UserId: user.Id, SourceType: WalletLotSourceManualCompensation,
		SourceKey: "comp:clearing", RefType: "comp", RefId: 7, IssuedQuota: 5000,
	})
	require.NoError(t, err)

	caller := AccountDeletionCaller{
		TenantID: user.TenantId, UserID: user.Id, OperatorID: user.Id,
		RecentlyReauthenticated: true, AuthProofRef: "proof-old", AuthProofExpiresAt: time.Now().Unix() + 600,
	}
	request, err := RequestAccountDeletion(caller)
	require.NoError(t, err)
	require.ErrorIs(t, finalizeDeletion(t, request.Id, caller), ErrAccountDeletionHasFunds)
	require.NoError(t, f.db.Model(&AccountDeletionRequest{}).Where("id = ?", request.Id).Updates(map[string]any{
		"status":                AccountDeletionStatusClearing,
		"auth_proof_expires_at": time.Now().Unix() - 10,
	}).Error)

	fresh := caller
	fresh.AuthProofRef = "proof-new"
	fresh.AuthProofExpiresAt = time.Now().Unix() + 900
	fresh.ForfeitUnpaidBalance = true
	refreshed, err := RequestAccountDeletion(fresh)
	require.NoError(t, err)
	require.Equal(t, request.Id, refreshed.Id)
	require.Equal(t, "proof-new", refreshed.AuthProofRef)
	require.EqualValues(t, fresh.AuthProofExpiresAt, refreshed.AuthProofExpiresAt)

	require.NoError(t, finalizeDeletion(t, request.Id, fresh))
	var stored User
	require.NoError(t, f.db.Unscoped().First(&stored, user.Id).Error)
	require.True(t, stored.DeletedAt.Valid)
	var writeoffSum int64
	require.NoError(t, f.db.Model(&AccountDeletionWriteoff{}).Select("coalesce(sum(quota),0)").Scan(&writeoffSum).Error)
	require.EqualValues(t, 5000, writeoffSum)
}
