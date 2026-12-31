package service

import (
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestTrustQuotaRemoved verifies that the legacy trust-quota bypass no longer
// exists: a free operation reserves nothing and writes no zero-amount funding
// movement, while an unlimited token still requires the wallet to cover the
// reservation.
func TestTrustQuotaRemoved(t *testing.T) {
	db, tenant, user := setupBillingOperationTestDB(t)
	creditTestWallet(t, tenant.Id, user.Id, model.WalletLotSourceCustomerPaid, "topup:trust", 1, 5000)

	freeInfo := testRelayInfo(tenant.Id, user.Id, 0)
	freeInfo.OperationId = "relay:free:1"
	op, funding, err := StartBillingOperation(freeInfo, 0)
	require.NoError(t, err)
	assert.EqualValues(t, 0, op.PreConsumedQuota)
	assert.EqualValues(t, 0, funding.consumed)
	var moves int64
	require.NoError(t, db.Model(&model.BillingFundingMovement{}).Where("operation_id = ?", op.OperationId).Count(&moves).Error)
	assert.Zero(t, moves, "free operations must not write zero-amount funding movements")

	// Unlimited token does not bypass wallet admission.
	paidInfo := testRelayInfo(tenant.Id, user.Id, 100000)
	paidInfo.BillingMaxChargeQuota = int64Ptr(100000)
	paidInfo.TokenUnlimited = true
	paidInfo.OperationId = "relay:trust:2"
	_, _, err = StartBillingOperation(paidInfo, 100000)
	require.ErrorIs(t, err, ErrBillingOperationInsufficient)
}
