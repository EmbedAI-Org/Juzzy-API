package router

import (
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func TestRemovedFeatureRoutesAreNotRegistered(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	SetApiRouter(engine)

	removed := []string{
		"/api/uptime/status",
		"/api/user/checkin",
		"/api/user/aff_transfer",
		"/api/user/epay/notify/prepaid",
		"/api/redemption/",
		"/api/redemption/search",
		"/api/redemption/:id",
		"/api/redemption/batch",
		"/api/redemption/invalid",
		"/api/tenant/redemptions",
		"/api/tenant/redemptions/prepaid-order",
		"/api/tenant/redemptions/prepaid-orders",
		"/api/tenant/redemptions/prepaid-orders/:id/refund",
		"/api/tenant/redemptions/:id/invalidate",
	}
	for _, route := range engine.Routes() {
		for _, path := range removed {
			assert.NotEqual(t, path, route.Path, "%s %s should not be registered", route.Method, route.Path)
		}
		assert.False(t, route.Method == "POST" && route.Path == "/api/user/topup", "POST /api/user/topup should not be registered")
		assert.False(t, strings.HasPrefix(route.Path, "/api/redemption"), "%s %s should not be registered", route.Method, route.Path)
		assert.False(t, strings.Contains(route.Path, "/redemptions"), "%s %s should not be registered", route.Method, route.Path)
		assert.False(t, strings.Contains(route.Path, "/chat2link"))
	}
}
