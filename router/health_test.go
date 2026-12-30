package router

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func TestHealthRoutesServeJSONForAnyHost(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	registerHealthRoutes(engine)
	for _, path := range []string{"/health", "/healthz", "/ready", "/readyz"} {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, "http://localhost:3000"+path, nil)
		request.Host = "unknown.example.test"
		engine.ServeHTTP(recorder, request)
		assert.Equal(t, http.StatusOK, recorder.Code, path)
		assert.JSONEq(t, `{"success":true,"status":"ok"}`, recorder.Body.String(), path)
	}
}
