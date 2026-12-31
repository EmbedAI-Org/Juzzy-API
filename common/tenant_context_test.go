package common

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRequestTenantIDPrefersEntryTenant(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	SetContextKey(c, constant.ContextKeyTenantId, int64(2))
	SetTenantContext(c, TenantContext{TenantID: 7, TenantType: "distributor"})

	assert.EqualValues(t, 7, EntryTenantID(c))
	assert.EqualValues(t, 7, RequestTenantID(c))
}

func TestRequestTenantIDReadsInt64UserTenantWithoutEntryContext(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	SetContextKey(c, constant.ContextKeyTenantId, int64(2))

	assert.Zero(t, EntryTenantID(c))
	assert.EqualValues(t, 2, RequestTenantID(c))
}

func TestRequestTenantIDDoesNotFallbackToPlatform(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())

	assert.Zero(t, RequestTenantID(c))
	assert.Zero(t, RequestTenantID(nil))
}

func TestSetTenantContextWritesInt64TenantKey(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	SetTenantContext(c, TenantContext{TenantID: 9, TenantType: "compute_center"})

	ctx, ok := GetTenantContext(c)
	require.True(t, ok)
	assert.EqualValues(t, 9, ctx.TenantID)
	assert.EqualValues(t, 9, GetContextKeyInt64(c, constant.ContextKeyTenantId))
}
