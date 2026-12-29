package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func setupStatusControllerTestDB(t *testing.T) {
	t.Helper()
	db := openTokenControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Setup{}, &model.User{}))
}

func TestSetupRejectsCrossOriginAndObservesOtherNode(t *testing.T) {
	setupStatusControllerTestDB(t)
	r := gin.New()
	r.GET("/api/setup", GetSetup)
	r.POST("/api/setup", PostSetup)
	check := func(done bool) {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/setup", nil))
		var result struct {
			Data Setup `json:"data"`
		}
		require.NoError(t, common.Unmarshal(w.Body.Bytes(), &result))
		require.Equal(t, done, result.Data.Status)
	}
	check(false)
	req := httptest.NewRequest(http.MethodPost, "/api/setup", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://other.invalid")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusForbidden, w.Code)
	require.NoError(t, model.DB.Create(&model.Setup{ID: 1}).Error)
	check(true)
}
