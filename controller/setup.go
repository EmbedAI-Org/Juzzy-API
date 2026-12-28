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
	var setupRecords, activatedRoots int64
	if err := model.DB.Model(&model.Setup{}).Count(&setupRecords).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	if err := model.DB.Model(&model.User{}).Where("role = ? AND status = ?", common.RoleRootUser, common.UserStatusEnabled).Count(&activatedRoots).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	setup := Setup{
		Status:       setupRecords > 0 && activatedRoots == 1,
		RootInit:     model.RootUserExists(),
		DatabaseType: string(common.MainDatabaseType()),
	}
	if !setup.Status {
		var pending int64
		if err := model.DB.Model(&model.RootBootstrapToken{}).
			Where("status IN ?", []string{model.RootBootstrapStatusPending, model.RootBootstrapStatusClaimed}).Count(&pending).Error; err != nil {
			common.ApiError(c, err)
			return
		}
		setup.RootBootstrapPending = pending == 1
	}
	// Keep the legacy in-process flag in sync for other callers, but never use
	// it as the source of truth: another node may have completed activation.
	constant.Setup = setup.Status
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
