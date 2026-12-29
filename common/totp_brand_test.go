package common

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTOTPBrandUsesTenantIssuer(t *testing.T) {
	key, err := GenerateTOTPSecretForBrand("alice", "Tenant A")
	require.NoError(t, err)
	assert.Equal(t, "Tenant A", key.Issuer())

	uri := GenerateQRCodeDataForBrand(key.Secret(), "alice", "Tenant A")
	assert.True(t, strings.Contains(uri, "issuer=Tenant A"))
	assert.True(t, strings.Contains(uri, "alice (Tenant A)"))

	fallback, err := GenerateTOTPSecretForBrand("alice", "  ")
	require.NoError(t, err)
	assert.Equal(t, Get2FAIssuer(), fallback.Issuer())
}
