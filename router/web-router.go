package router

import (
	"bytes"
	"embed"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/gin-contrib/gzip"
	"github.com/gin-gonic/gin"
)

// WebAssets holds the embedded dashboard frontend assets.
type WebAssets struct {
	BuildFS   embed.FS
	IndexPage []byte
}

func SetWebRouter(router *gin.Engine, assets WebAssets, pluginDispatcher gin.HandlerFunc) {
	frontendFS := common.EmbedFolder(assets.BuildFS, "web/dist")
	compress := gzip.Gzip(gzip.DefaultCompression)

	router.NoRoute(
		pluginDispatcher,
		middleware.RouteTag("web"),
		func(c *gin.Context) {
			// ServeFrontendFiles sends build files already compressed.
			if !frontendFS.Exists("/", c.Request.URL.Path) {
				compress(c)
			}
		},
		middleware.AccessTokenAudit(),
		middleware.GlobalWebRateLimit(frontendFS),
		middleware.Cache(),
		middleware.ServeFrontendFiles(frontendFS),
		func(c *gin.Context) {
			if strings.HasPrefix(c.Request.RequestURI, "/v1") || strings.HasPrefix(c.Request.RequestURI, "/api") || strings.HasPrefix(c.Request.RequestURI, "/assets") {
				controller.RelayNotFound(c)
				return
			}
			c.Header("Cache-Control", "no-cache")
			c.Data(http.StatusOK, "text/html; charset=utf-8", indexPageForTenant(c, assets.IndexPage))
		},
	)
}

// indexPageForTenant injects the resolved path-mode tenant code before the SPA
// boots so the frontend can configure its router basepath, API prefix and
// tenant-scoped storage keys.
func indexPageForTenant(c *gin.Context, indexPage []byte) []byte {
	ctx, ok := middleware.GetTenantContext(c)
	if !ok || !ctx.PathMode || ctx.TenantCode == "" {
		return indexPage
	}
	script := []byte(`<script>window.__TENANT_CODE__="` + ctx.TenantCode + `";</script>`)
	lower := bytes.ToLower(indexPage)
	headIndex := bytes.Index(lower, []byte("<head"))
	if headIndex >= 0 {
		if relativeEnd := bytes.IndexByte(indexPage[headIndex:], '>'); relativeEnd >= 0 {
			insertAt := headIndex + relativeEnd + 1
			result := make([]byte, 0, len(indexPage)+len(script))
			result = append(result, indexPage[:insertAt]...)
			result = append(result, script...)
			result = append(result, indexPage[insertAt:]...)
			return result
		}
	}
	result := make([]byte, 0, len(script)+len(indexPage))
	result = append(result, script...)
	result = append(result, indexPage...)
	return result
}
