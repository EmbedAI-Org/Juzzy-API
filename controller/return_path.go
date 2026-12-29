package controller

import (
	"strings"

	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
)

func paymentReturnPath(suffix string) string {
	return paymentReturnPathForOrigin(system_setting.ServerAddress, suffix)
}

// paymentReturnPathForContext uses the current tenant's verified public origin
// so payment redirects stay on the tenant's own site.
func paymentReturnPathForContext(c *gin.Context, suffix string) string {
	return paymentReturnPathForOrigin(tenantPublicOrigin(c), suffix)
}

func paymentReturnPathForOrigin(origin string, suffix string) string {
	base := strings.TrimRight(strings.TrimSpace(origin), "/")
	if base == "" {
		base = strings.TrimRight(system_setting.ServerAddress, "/")
	}
	return base + suffix
}
