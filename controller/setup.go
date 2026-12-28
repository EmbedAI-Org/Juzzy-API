package controller

import (
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

type Setup struct {
	Status               bool   `json:"status"`
	RootInit             bool   `json:"root_init"`
	RootBootstrapPending bool   `json:"root_bootstrap_pending"`
	DatabaseType         string `json:"database_type"`
}

func GetSetup(c *gin.Context) {
	state, err := model.ReadSetupState()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	setup := Setup{
		Status:               state.Status,
		RootInit:             state.RootInit,
		RootBootstrapPending: state.RootBootstrapPending,
		DatabaseType:         string(common.MainDatabaseType()),
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": setup})
}

// PostSetup closes the legacy unauthenticated account-creation path. Initial
// Root creation is only possible through the operator-provided bootstrap token.
func PostSetup(c *gin.Context) {
	c.JSON(http.StatusGone, gin.H{
		"success": false,
		"message": "Legacy setup is disabled. Use the secure root activation flow.",
	})
}
