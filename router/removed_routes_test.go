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
	}
	for _, route := range engine.Routes() {
		for _, path := range removed {
			assert.NotEqual(t, path, route.Path, "%s %s should not be registered", route.Method, route.Path)
		}
		assert.False(t, strings.Contains(route.Path, "/chat2link"))
	}
}
