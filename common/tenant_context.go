package common

import (
	"github.com/QuantumNous/new-api/constant"
	"github.com/gin-gonic/gin"
)

const tenantContextKey = "tenant_context"

// TenantContext records how a request entered the system. It is the single
// source of truth for the entry tenant; client-supplied tenant headers are
// ignored.
type TenantContext struct {
	TenantID      int64
	TenantType    string
	PlatformName  string
	PublicOrigin  string
	ApiOrigin     string
	Purpose       string
	GraceUntil    *int64
	LocalPlatform bool
	Host          string
	DomainID      int64
	DomainStatus  string
	// PathMode is set when the entry tenant was resolved from the first URL
	// path segment (phase 3 default). PathPrefix is "/<tenant code>" after
	// stripping, TenantCode is the tenant code.
	PathMode   bool
	TenantCode string
	PathPrefix string
}

func GetTenantContext(c *gin.Context) (TenantContext, bool) {
	if c == nil {
		return TenantContext{}, false
	}
	value, ok := c.Get(tenantContextKey)
	if !ok {
		return TenantContext{}, false
	}
	ctx, ok := value.(TenantContext)
	return ctx, ok
}

func SetTenantContext(c *gin.Context, ctx TenantContext) {
	if c == nil {
		return
	}
	c.Set(tenantContextKey, ctx)
	if ctx.TenantID > 0 {
		SetContextKey(c, constant.ContextKeyTenantId, ctx.TenantID)
	}
}

// EntryTenantID returns the resolved request tenant, or 0 when the request has
// no tenant context (for example unit tests that do not mount the resolver).
func EntryTenantID(c *gin.Context) int64 {
	if ctx, ok := GetTenantContext(c); ok {
		return ctx.TenantID
	}
	return 0
}

// RequestTenantID returns the resolved entry tenant and falls back to the
// authenticated user's tenant context for harnesses without a tenant resolver.
// It never falls back to the platform tenant.
func RequestTenantID(c *gin.Context) int64 {
	if c == nil {
		return 0
	}
	if tenantID := EntryTenantID(c); tenantID > 0 {
		return tenantID
	}
	return GetContextKeyInt64(c, constant.ContextKeyTenantId)
}
