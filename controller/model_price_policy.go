package controller

import (
	"errors"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
)

type modelPricePolicyPayload struct {
	ModelName string `json:"model_name"`
	PriceItem string `json:"price_item"`
	MinPrice  string `json:"min_price"`
	MaxPrice  string `json:"max_price"`
	Status    string `json:"status"`
}

func writeModelPricePolicyError(c *gin.Context, err error) {
	var violation model.PriceBoundViolation
	switch {
	case errors.As(err, &violation):
		common.ApiErrorStatus(c, http.StatusBadRequest, &violation)
	case errors.Is(err, model.ErrModelPricePolicyInvalid), errors.Is(err, model.ErrModelPricePolicyOutOfBounds):
		common.ApiErrorStatus(c, http.StatusBadRequest, err)
	case errors.Is(err, model.ErrModelPricePolicyNotFound):
		common.ApiErrorStatus(c, http.StatusNotFound, err)
	default:
		common.ApiError(c, err)
	}
}

func GetModelPricePolicies(c *gin.Context) {
	modelName := strings.TrimSpace(c.Query("model_name"))
	rows, err := model.ListModelTokenPricePolicies(modelName)
	if err != nil {
		writeModelPricePolicyError(c, err)
		return
	}
	version := ""
	if modelName != "" {
		if computed, versionErr := model.ModelTokenPricePolicyVersion(modelName); versionErr == nil {
			version = computed
		}
	}
	common.ApiSuccess(c, gin.H{"items": rows, "token_price_policy_version": version})
}

func UpsertModelPricePolicy(c *gin.Context) {
	var payload modelPricePolicyPayload
	if err := common.DecodeJson(c.Request.Body, &payload); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage(model.ErrModelPricePolicyInvalid.Error()))
		return
	}
	row, err := model.UpsertModelTokenPricePolicy(payload.ModelName, payload.PriceItem, payload.MinPrice, payload.MaxPrice, payload.Status)
	if err != nil {
		writeModelPricePolicyError(c, err)
		return
	}
	version, _ := model.ModelTokenPricePolicyVersion(row.ModelName)
	common.ApiSuccess(c, gin.H{"item": row, "token_price_policy_version": version})
}

func ReplaceModelPricePolicies(c *gin.Context) {
	var payload struct {
		ModelName string                             `json:"model_name"`
		Items     []model.ModelTokenPricePolicyInput `json:"items"`
	}
	if err := common.DecodeJson(c.Request.Body, &payload); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage(model.ErrModelPricePolicyInvalid.Error()))
		return
	}
	rows, err := model.ReplaceModelTokenPricePolicies(payload.ModelName, payload.Items)
	if err != nil {
		writeModelPricePolicyError(c, err)
		return
	}
	version := model.ModelTokenPricePolicyVersionFromRows(strings.TrimSpace(payload.ModelName), rows)
	common.ApiSuccess(c, gin.H{"items": rows, "token_price_policy_version": version})
}

func DeleteModelPricePolicy(c *gin.Context) {
	modelName := strings.TrimSpace(c.Query("model_name"))
	priceItem := strings.TrimSpace(c.Query("price_item"))
	if modelName == "" || priceItem == "" {
		var payload modelPricePolicyPayload
		if err := common.DecodeJson(c.Request.Body, &payload); err == nil {
			if modelName == "" {
				modelName = strings.TrimSpace(payload.ModelName)
			}
			if priceItem == "" {
				priceItem = strings.TrimSpace(payload.PriceItem)
			}
		}
	}
	if modelName == "" || priceItem == "" {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage(model.ErrModelPricePolicyInvalid.Error()))
		return
	}
	if err := model.DeleteModelTokenPricePolicy(modelName, priceItem); err != nil {
		writeModelPricePolicyError(c, err)
		return
	}
	version, _ := model.ModelTokenPricePolicyVersion(modelName)
	common.ApiSuccess(c, gin.H{"token_price_policy_version": version})
}
