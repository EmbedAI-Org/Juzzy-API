package router

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReservedTenantCodesCoverRegisteredRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	outer := gin.New()
	registerHealthRoutes(outer)
	SetApiRouter(outer)
	SetDashboardRouter(outer)
	SetRelayRouter(outer)
	SetTaskPluginProtocolRouter(outer)
	SetVideoRouter(outer)
	SetTaskRouter(outer)

	reserved := map[string]struct{}{}
	for _, code := range model.ReservedTenantCodes() {
		reserved[code] = struct{}{}
	}
	for _, route := range outer.Routes() {
		first, _, _ := strings.Cut(strings.TrimPrefix(route.Path, "/"), "/")
		if first == "" || strings.HasPrefix(first, ":") || strings.HasPrefix(first, "*") {
			continue
		}
		_, ok := reserved[first]
		assert.True(t, ok, "registered route %s %s starts with unreserved segment %q", route.Method, route.Path, first)
	}
	for _, mode := range []string{"fast", "relax", "turbo", "stealth", "niji"} {
		assert.True(t, model.IsReservedTenantCode(mode), "midjourney mode %q must be reserved", mode)
	}
	for _, link := range []string{"docs", "about", "pricing", "rankings", "dashboard", "keys", "wallet"} {
		assert.True(t, model.IsReservedTenantCode(link), "top-level navigation path %q must be reserved", link)
	}
}

func TestReservedTenantCodesCoverWebRoutes(t *testing.T) {
	root := filepath.Join("..", "web", "src", "routes")
	segments := map[string]struct{}{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		if filepath.Ext(entry.Name()) != ".tsx" {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		if len(parts) == 1 && (parts[0] == "__root.tsx" || parts[0] == "route.tsx") {
			return nil
		}
		for index, part := range parts {
			if part == "route.tsx" || (index == len(parts)-1 && part == "index.tsx") {
				continue
			}
			part = strings.TrimSuffix(part, ".tsx")
			if strings.HasPrefix(part, "(") && strings.HasSuffix(part, ")") {
				continue
			}
			if strings.HasPrefix(part, "_") || strings.HasPrefix(part, "$") || part == "" {
				continue
			}
			segments[part] = struct{}{}
			break
		}
		return nil
	})
	require.NoError(t, err)
	require.NotEmpty(t, segments)
	for segment := range segments {
		assert.True(t, model.IsReservedTenantCode(segment), "web route /%s must be reserved", segment)
	}
}

func TestRemovedOwnerInvitationRoutesAreNotRegistered(t *testing.T) {
	gin.SetMode(gin.TestMode)
	outer := gin.New()
	SetApiRouter(outer)

	registered := map[string]bool{}
	for _, route := range outer.Routes() {
		registered[route.Method+" "+route.Path] = true
	}
	for _, removed := range []string{
		"POST /api/admin/tenants/:id/owner-invitation",
		"POST /api/admin/tenants/:id/owner-invitation/revoke",
		"POST /api/admin/tenants/:id/owner-invitation/reissue",
		"POST /api/admin/tenants/:id/members",
		"POST /api/tenant/invitation/verify",
		"POST /api/tenant/invitation/activate",
	} {
		assert.False(t, registered[removed], removed)
	}
	for _, kept := range []string{
		"POST /api/admin/tenants/:id/owners",
		"DELETE /api/admin/tenants/:id/members/:userId",
	} {
		assert.True(t, registered[kept], kept)
	}
}

func TestIndexPageForTenantInjectsPathModeCode(t *testing.T) {
	gin.SetMode(gin.TestMode)
	indexPage := []byte("<html><head><title>Juzzy</title></head><body></body></html>")
	context, _ := gin.CreateTestContext(httptest.NewRecorder())
	context.Request = httptest.NewRequest(http.MethodGet, "/acme", nil)

	assert.Equal(t, string(indexPage), string(indexPageForTenant(context, indexPage)))

	middleware.SetTenantContext(context, middleware.TenantContext{PathMode: true, TenantCode: "acme"})
	injected := string(indexPageForTenant(context, indexPage))
	assert.Contains(t, injected, `<head><script>window.__TENANT_CODE__="acme";</script><title>`)

	// Host/domain mode pages keep the original index without a tenant code.
	middleware.SetTenantContext(context, middleware.TenantContext{TenantID: 2, PathMode: false})
	assert.Equal(t, string(indexPage), string(indexPageForTenant(context, indexPage)))
}
