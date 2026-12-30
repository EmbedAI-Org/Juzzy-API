package controller

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

func tenantChannelsForCenter(tenantID int64) ([]*model.Channel, error) {
	var channels []*model.Channel
	if err := model.DB.Where("provider_tenant_id = ?", tenantID).Order("id ASC").Omit("key").Find(&channels).Error; err != nil {
		return nil, err
	}
	for _, channel := range channels {
		clearChannelInfo(channel)
	}
	return channels, nil
}

func GetTenantChannels(c *gin.Context) {
	tenantID, ok := requireComputeCenterTenant(c)
	if !ok {
		return
	}
	items, err := tenantChannelsForCenter(tenantID)
	if err != nil {
		writeTenantOwnerError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"items": items, "total": len(items)})
}

func CreateTenantChannel(c *gin.Context) {
	tenantID, ok := requireComputeCenterTenant(c)
	if !ok {
		return
	}
	var channel model.Channel
	if err := c.ShouldBindJSON(&channel); err != nil {
		common.ApiError(c, err)
		return
	}
	if channel.ProviderTenantId != 0 && channel.ProviderTenantId != tenantID {
		writeTenantOwnerError(c, model.ErrChannelProviderInvalid)
		return
	}
	channel.Id = 0
	channel.ProviderTenantId = tenantID
	channel.CreatedTime = common.GetTimestamp()
	channel.UsedQuota = 0
	if channel.Status == 0 {
		channel.Status = common.ChannelStatusManuallyDisabled
	}
	if channel.Status != common.ChannelStatusEnabled && channel.Status != common.ChannelStatusManuallyDisabled {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("invalid channel status"))
		return
	}
	if channel.Group == "" {
		channel.Group = "default"
	}
	if err := validateChannel(&channel, true); err != nil {
		common.ApiError(c, err)
		return
	}
	if err := channel.Insert(); err != nil {
		writeTenantOwnerError(c, err)
		return
	}
	model.InitChannelCache()
	recordManageAudit(c, "tenant.channel_create", map[string]any{
		"tenant_id":  tenantID,
		"channel_id": channel.Id,
		"name":       channel.Name,
		"status":     channel.Status,
	})
	sanitized := channel
	sanitized.Key = ""
	clearChannelInfo(&sanitized)
	common.ApiSuccess(c, gin.H{"channel": sanitized, "id": channel.Id})
}

type tenantChannelUpdateRequest struct {
	Name              *string `json:"name"`
	Type              *int    `json:"type"`
	BaseURL           *string `json:"base_url"`
	Key               *string `json:"key"`
	Models            *string `json:"models"`
	Group             *string `json:"group"`
	Priority          *int64  `json:"priority"`
	Weight            *uint   `json:"weight"`
	ModelMapping      *string `json:"model_mapping"`
	StatusCodeMapping *string `json:"status_code_mapping"`
	Other             *string `json:"other"`
	Setting           *string `json:"setting"`
	OtherSettings     *string `json:"other_settings"`
	ParamOverride     *string `json:"param_override"`
	HeaderOverride    *string `json:"header_override"`
	Tag               *string `json:"tag"`
	Remark            *string `json:"remark"`
	Status            *int    `json:"status"`
}

func loadOwnedCenterChannel(c *gin.Context, tenantID int64) (*model.Channel, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("invalid channel id"))
		return nil, false
	}
	channel, err := model.GetChannelById(id, true)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusNotFound, common.NewMessage("channel not found"))
		return nil, false
	}
	if channel.ProviderTenantId != tenantID {
		common.ApiErrorStatus(c, http.StatusNotFound, common.NewMessage("channel not found"))
		return nil, false
	}
	return channel, true
}

func UpdateTenantChannel(c *gin.Context) {
	tenantID, ok := requireComputeCenterTenant(c)
	if !ok {
		return
	}
	channel, ok := loadOwnedCenterChannel(c, tenantID)
	if !ok {
		return
	}
	var req tenantChannelUpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiError(c, err)
		return
	}
	if req.Name != nil {
		channel.Name = *req.Name
	}
	if req.Type != nil {
		channel.Type = *req.Type
	}
	if req.BaseURL != nil {
		channel.BaseURL = req.BaseURL
	}
	if req.Key != nil && *req.Key != "" {
		channel.Key = *req.Key
	}
	if req.Models != nil {
		channel.Models = *req.Models
	}
	if req.Group != nil {
		channel.Group = *req.Group
	}
	if req.Priority != nil {
		channel.Priority = req.Priority
	}
	if req.Weight != nil {
		channel.Weight = req.Weight
	}
	if req.ModelMapping != nil {
		channel.ModelMapping = req.ModelMapping
	}
	if req.StatusCodeMapping != nil {
		channel.StatusCodeMapping = req.StatusCodeMapping
	}
	if req.Other != nil {
		channel.Other = *req.Other
	}
	if req.Setting != nil {
		channel.Setting = req.Setting
	}
	if req.OtherSettings != nil {
		channel.OtherSettings = *req.OtherSettings
	}
	if req.ParamOverride != nil {
		channel.ParamOverride = req.ParamOverride
	}
	if req.HeaderOverride != nil {
		channel.HeaderOverride = req.HeaderOverride
	}
	if req.Tag != nil {
		channel.Tag = req.Tag
	}
	if req.Remark != nil {
		channel.Remark = req.Remark
	}
	if req.Status != nil {
		if *req.Status != common.ChannelStatusEnabled && *req.Status != common.ChannelStatusManuallyDisabled {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("invalid channel status"))
			return
		}
		channel.Status = *req.Status
	}
	if strings.TrimSpace(channel.Group) == "" {
		channel.Group = "default"
	}
	if err := validateChannel(channel, false); err != nil {
		common.ApiError(c, err)
		return
	}
	if err := channel.Update(); err != nil {
		writeTenantOwnerError(c, err)
		return
	}
	model.InitChannelCache()
	recordManageAudit(c, "tenant.channel_update", map[string]any{
		"tenant_id":  tenantID,
		"channel_id": channel.Id,
		"name":       channel.Name,
	})
	sanitized := *channel
	sanitized.Key = ""
	clearChannelInfo(&sanitized)
	common.ApiSuccess(c, gin.H{"channel": sanitized})
}

func UpdateTenantChannelStatus(c *gin.Context) {
	tenantID, ok := requireComputeCenterTenant(c)
	if !ok {
		return
	}
	channel, ok := loadOwnedCenterChannel(c, tenantID)
	if !ok {
		return
	}
	var req ChannelStatusRequest
	if err := c.ShouldBindJSON(&req); err != nil || !isManageableChannelStatus(req.Status) {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("invalid channel status"))
		return
	}
	changed, err := model.UpdateChannelStatusWithError(channel.Id, "", req.Status, "tenant console operation")
	if err != nil {
		writeTenantOwnerError(c, err)
		return
	}
	if changed {
		model.InitChannelCache()
		if req.Status != common.ChannelStatusEnabled {
			closeActiveChannelWebSockets([]int{channel.Id})
		}
	}
	recordManageAudit(c, "tenant.channel_status_update", map[string]any{
		"tenant_id":  tenantID,
		"channel_id": channel.Id,
		"status":     req.Status,
		"changed":    changed,
	})
	common.ApiSuccess(c, gin.H{"changed": changed})
}
