package controller

import (
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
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
	setup := Setup{Status: constant.Setup}
	if !constant.Setup {
		setup.RootInit = model.RootUserExists()
		setup.DatabaseType = string(common.MainDatabaseType())
		var pending int64
		model.DB.Model(&model.RootBootstrapToken{}).
			Where("status IN ?", []string{model.RootBootstrapStatusPending, model.RootBootstrapStatusClaimed}).Count(&pending)
		setup.RootBootstrapPending = pending == 1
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
