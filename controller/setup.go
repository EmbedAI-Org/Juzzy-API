package controller

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

type Setup struct {
	Status       bool   `json:"status"`
	RootInit     bool   `json:"root_init"`
	DatabaseType string `json:"database_type"`
}

func GetSetup(c *gin.Context) {
	state, err := model.ReadSetupState()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	setup := Setup{
		Status:       state.Status,
		RootInit:     state.RootInit,
		DatabaseType: string(common.MainDatabaseType()),
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": setup})
}

func PostSetup(c *gin.Context) {
	if c.ContentType() != "application/json" || c.GetHeader("Sec-Fetch-Site") == "cross-site" {
		c.AbortWithStatus(http.StatusForbidden)
		return
	}
	if origins := c.Request.Header.Values("Origin"); len(origins) > 0 {
		origin, err := url.Parse(origins[0])
		if len(origins) != 1 || err != nil || (origin.Scheme != "http" && origin.Scheme != "https") || !strings.EqualFold(origin.Host, c.Request.Host) {
			c.AbortWithStatus(http.StatusForbidden)
			return
		}
	}
	var req struct {
		Username           string `json:"username"`
		Password           string `json:"password"`
		ConfirmPassword    string `json:"confirmPassword"`
		SelfUseModeEnabled bool
		DemoSiteEnabled    bool
	}
	if c.ShouldBindJSON(&req) != nil || strings.TrimSpace(req.Username) == "" || len(req.Username) > 12 || (req.SelfUseModeEnabled && req.DemoSiteEnabled) {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if req.Password != req.ConfirmPassword {
		common.ApiErrorT(c, "Passwords do not match")
		return
	}
	if err := common.ValidateNewAccountPassword(req.Password); err != nil {
		common.ApiErrorT(c, "Password must contain between 8 and 128 characters.")
		return
	}
	state, err := model.ReadSetupState()
	if err != nil {
		common.ApiErrorT(c, "Database error, please contact the administrator")
		return
	}
	if state.Status {
		common.ApiErrorT(c, "The system is already initialized")
		return
	}
	err = model.CompleteSetup(strings.TrimSpace(req.Username), req.Password, req.SelfUseModeEnabled, req.DemoSiteEnabled)
	if errors.Is(err, model.ErrSetupComplete) {
		common.ApiErrorT(c, "The system is already initialized")
		return
	}
	if err != nil {
		common.ApiErrorT(c, "Database error, please contact the administrator")
		return
	}
	common.ApiSuccessT(c, "System initialized successfully", nil)
}
