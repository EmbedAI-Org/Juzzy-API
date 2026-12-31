package model

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

const (
	ModelTokenPricePolicyActive   = "active"
	ModelTokenPricePolicyDisabled = "disabled"

	PriceItemPrompt          = "p"
	PriceItemCompletion      = "c"
	PriceItemCacheRead       = "cr"
	PriceItemCacheCreate     = "cc"
	PriceItemCacheCreate1h   = "cc1h"
	PriceItemCacheCreate12h  = "cc12h"
	PriceItemImage           = "img"
	PriceItemImageOutput     = "img_o"
	PriceItemImageCacheRead  = "img_cr"
	PriceItemAudioInput      = "ai"
	PriceItemAudioOutput     = "ao"
	TaskTokenPriceItemPrefix = "task_token:"
)

var (
	ErrModelPricePolicyInvalid     = errors.New("model token price policy is invalid")
	ErrModelPricePolicyNotFound    = errors.New("model token price policy is missing")
	ErrModelPricePolicyOutOfBounds = errors.New("model token price is out of bounds")
)

var StandardTokenPriceItems = []string{
	PriceItemPrompt, PriceItemCompletion, PriceItemCacheRead, PriceItemCacheCreate,
	PriceItemCacheCreate1h, PriceItemCacheCreate12h, PriceItemImage, PriceItemImageOutput,
	PriceItemImageCacheRead, PriceItemAudioInput, PriceItemAudioOutput,
}

type ModelTokenPricePolicy struct {
	Id         int64  `json:"id" gorm:"primaryKey"`
	ModelName  string `json:"model_name" gorm:"type:varchar(128);not null;uniqueIndex:ux_model_price_item,priority:1"`
	PriceItem  string `json:"price_item" gorm:"type:varchar(160);not null;uniqueIndex:ux_model_price_item,priority:2"`
	MinPrice   string `json:"min_price" gorm:"type:varchar(16);not null"`
	MaxPrice   string `json:"max_price" gorm:"type:varchar(16);not null"`
	Status     string `json:"status" gorm:"type:varchar(16);not null"`
	RowVersion int64  `json:"row_version" gorm:"not null;default:1"`
	CreatedAt  int64  `json:"created_at" gorm:"autoCreateTime;column:created_at"`
	UpdatedAt  int64  `json:"updated_at" gorm:"autoUpdateTime;column:updated_at"`
}

func (ModelTokenPricePolicy) TableName() string { return "model_token_price_policies" }

type PriceItemBounds struct {
	Min string `json:"min"`
	Max string `json:"max"`
}

type PriceBoundViolation struct {
	ModelName  string `json:"model_name"`
	PriceItem  string `json:"price_item"`
	ActualMin  string `json:"actual_min"`
	ActualMax  string `json:"actual_max"`
	AllowedMin string `json:"allowed_min"`
	AllowedMax string `json:"allowed_max"`
	Reason     string `json:"reason"`
}

func (v PriceBoundViolation) Error() string {
	return fmt.Sprintf("model %s price item %s: %s (actual %s..%s, allowed %s..%s)",
		v.ModelName, v.PriceItem, v.Reason, v.ActualMin, v.ActualMax, v.AllowedMin, v.AllowedMax)
}

// Unwrap lets callers match any price bound failure as a policy bounds error.
func (v PriceBoundViolation) Unwrap() error {
	return ErrModelPricePolicyOutOfBounds
}

func NormalizePriceDecimal(raw string) (string, error) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return "", fmt.Errorf("%w: price is required", ErrModelPricePolicyInvalid)
	}
	value, err := decimal.NewFromString(text)
	if err != nil || value.IsNegative() {
		return "", fmt.Errorf("%w: price must be a finite non-negative decimal", ErrModelPricePolicyInvalid)
	}
	// Reject more than six fractional digits instead of silently rounding.
	parts := strings.SplitN(text, ".", 2)
	if len(parts) == 2 {
		frac := strings.TrimRight(parts[1], "0")
		if len(frac) > 6 {
			return "", fmt.Errorf("%w: price supports at most 6 decimal places", ErrModelPricePolicyInvalid)
		}
	}
	normalized := value.StringFixed(6)
	if len(normalized) > 16 {
		return "", fmt.Errorf("%w: price exceeds storage bound", ErrModelPricePolicyInvalid)
	}
	return normalized, nil
}

func ValidatePriceBound(modelName, priceItem, rawMin, rawMax string) (string, string, error) {
	modelName = strings.TrimSpace(modelName)
	priceItem = strings.TrimSpace(priceItem)
	if modelName == "" || priceItem == "" || len(priceItem) > 160 {
		return "", "", fmt.Errorf("%w: model name and price item are required", ErrModelPricePolicyInvalid)
	}
	if len(modelName) > 128 {
		return "", "", fmt.Errorf("%w: model name is too long", ErrModelPricePolicyInvalid)
	}
	minPrice, err := NormalizePriceDecimal(rawMin)
	if err != nil {
		return "", "", err
	}
	maxPrice, err := NormalizePriceDecimal(rawMax)
	if err != nil {
		return "", "", err
	}
	minDecimal, _ := decimal.NewFromString(minPrice)
	maxDecimal, _ := decimal.NewFromString(maxPrice)
	if minDecimal.GreaterThan(maxDecimal) {
		return "", "", fmt.Errorf("%w: min_price must not exceed max_price", ErrModelPricePolicyInvalid)
	}
	return minPrice, maxPrice, nil
}

func normalizePolicyStatus(status string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "", ModelTokenPricePolicyActive:
		return ModelTokenPricePolicyActive, nil
	case ModelTokenPricePolicyDisabled:
		return ModelTokenPricePolicyDisabled, nil
	default:
		return "", fmt.Errorf("%w: unsupported status", ErrModelPricePolicyInvalid)
	}
}

func UpsertModelTokenPricePolicy(modelName, priceItem, minPrice, maxPrice, status string) (*ModelTokenPricePolicy, error) {
	normalizedMin, normalizedMax, err := ValidatePriceBound(modelName, priceItem, minPrice, maxPrice)
	if err != nil {
		return nil, err
	}
	normalizedStatus, err := normalizePolicyStatus(status)
	if err != nil {
		return nil, err
	}
	modelName = strings.TrimSpace(modelName)
	priceItem = strings.TrimSpace(priceItem)
	var result ModelTokenPricePolicy
	WarmTaskAliasView()
	err = DB.Transaction(func(tx *gorm.DB) error {
		if err := lockModelPricingMutationRowsTx(tx, modelName); err != nil {
			return err
		}
		var existing ModelTokenPricePolicy
		findErr := lockForUpdate(tx).Where("model_name = ? AND price_item = ?", modelName, priceItem).First(&existing).Error
		if errors.Is(findErr, gorm.ErrRecordNotFound) {
			result = ModelTokenPricePolicy{
				ModelName:  modelName,
				PriceItem:  priceItem,
				MinPrice:   normalizedMin,
				MaxPrice:   normalizedMax,
				Status:     normalizedStatus,
				RowVersion: 1,
			}
			if err := tx.Create(&result).Error; err != nil {
				return err
			}
			if err := validateModelPolicySetIntegrityTx(tx, modelName); err != nil {
				return err
			}
			if err := ValidateModelTokenPricePoliciesAgainstSavedPrices(tx, modelName); err != nil {
				return err
			}
			return bumpSyncTopic(tx, SyncTopicTenantPricing)
		}
		if findErr != nil {
			return findErr
		}
		result = existing
		result.MinPrice = normalizedMin
		result.MaxPrice = normalizedMax
		result.Status = normalizedStatus
		result.RowVersion++
		if err := tx.Model(&ModelTokenPricePolicy{}).Where("id = ?", existing.Id).Updates(map[string]any{
			"min_price":   result.MinPrice,
			"max_price":   result.MaxPrice,
			"status":      result.Status,
			"row_version": result.RowVersion,
		}).Error; err != nil {
			return err
		}
		if err := validateModelPolicySetIntegrityTx(tx, modelName); err != nil {
			return err
		}
		requireComplete := existing.Status != ModelTokenPricePolicyDisabled && normalizedStatus == ModelTokenPricePolicyDisabled
		if err := validateModelTokenPricePoliciesAgainstSavedPrices(tx, modelName, requireComplete); err != nil {
			return err
		}
		return bumpSyncTopic(tx, SyncTopicTenantPricing)
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}

func validateModelPolicySetIntegrityTx(tx *gorm.DB, modelName string) error {
	var rows []ModelTokenPricePolicy
	if err := tx.Where("model_name = ?", modelName).Find(&rows).Error; err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	var pStatus, cStatus string
	for _, row := range rows {
		st := row.Status
		if st == "" {
			st = ModelTokenPricePolicyActive
		}
		switch row.PriceItem {
		case PriceItemPrompt:
			pStatus = st
		case PriceItemCompletion:
			cStatus = st
		}
	}
	if pStatus == "" || cStatus == "" {
		return fmt.Errorf("%w: model %s must configure both required price items p and c", ErrModelPricePolicyInvalid, modelName)
	}
	if pStatus != cStatus {
		return fmt.Errorf("%w: required price items p and c must share the same status", ErrModelPricePolicyInvalid)
	}
	if pStatus == ModelTokenPricePolicyDisabled {
		for _, row := range rows {
			if row.Status != ModelTokenPricePolicyDisabled {
				return fmt.Errorf("%w: cannot keep active optional item %s when model policy group is disabled", ErrModelPricePolicyInvalid, row.PriceItem)
			}
		}
	}
	return nil
}

func DeleteModelTokenPricePolicy(modelName, priceItem string) error {
	modelName = strings.TrimSpace(modelName)
	priceItem = strings.TrimSpace(priceItem)
	if isRequiredTokenPriceItem(priceItem) {
		return fmt.Errorf("%w: required price item %s cannot be deleted individually", ErrModelPricePolicyInvalid, priceItem)
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := lockModelPricingMutationRowsTx(tx, modelName); err != nil {
			return err
		}
		result := tx.Where("model_name = ? AND price_item = ?", modelName, priceItem).Delete(&ModelTokenPricePolicy{})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return ErrModelPricePolicyNotFound
		}
		if err := validateModelPolicySetIntegrityTx(tx, modelName); err != nil {
			return err
		}
		if err := validateModelTokenPricePoliciesAgainstSavedPrices(tx, modelName, true); err != nil {
			return err
		}
		return bumpSyncTopic(tx, SyncTopicTenantPricing)
	})
}

type ModelTokenPricePolicyInput struct {
	PriceItem string `json:"price_item"`
	MinPrice  string `json:"min_price"`
	MaxPrice  string `json:"max_price"`
	Status    string `json:"status"`
}

func isRequiredTokenPriceItem(priceItem string) bool {
	return priceItem == PriceItemPrompt || priceItem == PriceItemCompletion
}

// ReplaceModelTokenPricePolicies atomically saves all token price bounds for a
// single model in one transaction. Prompt ("p") and completion ("c") are
// required active bounds; optional items left empty are removed (never
// fabricated with default bounds). Any validation or revalidation failure rolls
// back the entire transaction so partial updates never persist.
func ReplaceModelTokenPricePolicies(modelName string, items []ModelTokenPricePolicyInput) ([]ModelTokenPricePolicy, error) {
	modelName = strings.TrimSpace(modelName)
	if modelName == "" || len(modelName) > 128 {
		return nil, fmt.Errorf("%w: model name is invalid", ErrModelPricePolicyInvalid)
	}

	type normalizedItem struct {
		priceItem string
		minPrice  string
		maxPrice  string
		status    string
	}
	seen := make(map[string]struct{}, len(items))
	toSave := make(map[string]normalizedItem, len(items))
	for _, raw := range items {
		priceItem := strings.TrimSpace(raw.PriceItem)
		if priceItem == "" || len(priceItem) > 160 {
			return nil, fmt.Errorf("%w: price item is invalid", ErrModelPricePolicyInvalid)
		}
		if _, dup := seen[priceItem]; dup {
			return nil, fmt.Errorf("%w: duplicate price item %s", ErrModelPricePolicyInvalid, priceItem)
		}
		seen[priceItem] = struct{}{}

		minText := strings.TrimSpace(raw.MinPrice)
		maxText := strings.TrimSpace(raw.MaxPrice)
		if minText == "" && maxText == "" {
			if isRequiredTokenPriceItem(priceItem) {
				return nil, fmt.Errorf("%w: required price item %s must be configured", ErrModelPricePolicyInvalid, priceItem)
			}
			continue
		}
		if minText == "" || maxText == "" {
			return nil, fmt.Errorf("%w: price item %s requires both min_price and max_price", ErrModelPricePolicyInvalid, priceItem)
		}
		normMin, normMax, err := ValidatePriceBound(modelName, priceItem, minText, maxText)
		if err != nil {
			return nil, err
		}
		normStatus, err := normalizePolicyStatus(raw.Status)
		if err != nil {
			return nil, err
		}
		toSave[priceItem] = normalizedItem{
			priceItem: priceItem,
			minPrice:  normMin,
			maxPrice:  normMax,
			status:    normStatus,
		}
	}

	pItem, hasP := toSave[PriceItemPrompt]
	cItem, hasC := toSave[PriceItemCompletion]
	if !hasP || !hasC {
		return nil, fmt.Errorf("%w: required price items p and c must be configured", ErrModelPricePolicyInvalid)
	}
	if pItem.status != cItem.status {
		return nil, fmt.Errorf("%w: required price items p and c must share the same status", ErrModelPricePolicyInvalid)
	}
	if pItem.status == ModelTokenPricePolicyDisabled {
		for _, item := range toSave {
			if item.status != ModelTokenPricePolicyDisabled {
				return nil, fmt.Errorf("%w: cannot keep active optional item %s when model policy group is disabled", ErrModelPricePolicyInvalid, item.priceItem)
			}
		}
	}

	var updatedRows []ModelTokenPricePolicy
	WarmTaskAliasView()
	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := lockModelPricingMutationRowsTx(tx, modelName); err != nil {
			return err
		}
		var existingRows []ModelTokenPricePolicy
		if err := lockForUpdate(tx).Where("model_name = ?", modelName).Find(&existingRows).Error; err != nil {
			return err
		}
		existingByItem := make(map[string]ModelTokenPricePolicy, len(existingRows))
		for _, row := range existingRows {
			existingByItem[row.PriceItem] = row
		}

		// Delete optional rows omitted or cleared.
		for _, row := range existingRows {
			if _, keep := toSave[row.PriceItem]; !keep {
				if err := tx.Delete(&ModelTokenPricePolicy{}, row.Id).Error; err != nil {
					return err
				}
			}
		}

		// Upsert every configured item in deterministic order.
		keys := make([]string, 0, len(toSave))
		for k := range toSave {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			item := toSave[k]
			if existing, ok := existingByItem[k]; ok {
				if existing.MinPrice == item.minPrice && existing.MaxPrice == item.maxPrice && existing.Status == item.status {
					continue
				}
				if err := tx.Model(&ModelTokenPricePolicy{}).Where("id = ?", existing.Id).Updates(map[string]any{
					"min_price":   item.minPrice,
					"max_price":   item.maxPrice,
					"status":      item.status,
					"row_version": existing.RowVersion + 1,
				}).Error; err != nil {
					return err
				}
			} else {
				row := ModelTokenPricePolicy{
					ModelName:  modelName,
					PriceItem:  item.priceItem,
					MinPrice:   item.minPrice,
					MaxPrice:   item.maxPrice,
					Status:     item.status,
					RowVersion: 1,
				}
				if err := tx.Create(&row).Error; err != nil {
					return err
				}
			}
		}

		if err := validateModelTokenPricePoliciesAgainstSavedPrices(tx, modelName, true); err != nil {
			return err
		}
		if err := bumpSyncTopic(tx, SyncTopicTenantPricing); err != nil {
			return err
		}
		return tx.Where("model_name = ?", modelName).Order("price_item ASC").Find(&updatedRows).Error
	})
	if err != nil {
		return nil, err
	}
	return updatedRows, nil
}

func ListModelTokenPricePolicies(modelName string) ([]ModelTokenPricePolicy, error) {
	var rows []ModelTokenPricePolicy
	query := DB.Model(&ModelTokenPricePolicy{})
	if strings.TrimSpace(modelName) != "" {
		query = query.Where("model_name = ?", strings.TrimSpace(modelName))
	}
	err := query.Order("model_name ASC, price_item ASC").Find(&rows).Error
	return rows, err
}

// ModelTokenPricePolicyVersion fingerprints the active policy rows of a model
// in a deterministic order. The empty set keeps a stable fingerprint too.
func ModelTokenPricePolicyVersion(modelName string) (string, error) {
	rows, err := ListModelTokenPricePolicies(modelName)
	if err != nil {
		return "", err
	}
	return ModelTokenPricePolicyVersionFromRows(modelName, rows), nil
}

type pricePolicyFingerprintRow struct {
	ModelName  string `json:"model_name"`
	PriceItem  string `json:"price_item"`
	MinPrice   string `json:"min_price"`
	MaxPrice   string `json:"max_price"`
	Status     string `json:"status"`
	RowVersion int64  `json:"row_version"`
}

// ModelTokenPricePolicyVersionFromRows derives the model level constraint
// fingerprint from the canonical JSON serialization of every policy row sorted
// by price_item. Prices are normalized to exactly six decimals before hashing.
func ModelTokenPricePolicyVersionFromRows(modelName string, rows []ModelTokenPricePolicy) string {
	selected := make([]ModelTokenPricePolicy, 0, len(rows))
	for _, row := range rows {
		if row.ModelName != modelName {
			continue
		}
		selected = append(selected, row)
	}
	sort.Slice(selected, func(i, j int) bool { return selected[i].PriceItem < selected[j].PriceItem })
	canonical := make([]pricePolicyFingerprintRow, 0, len(selected))
	for _, row := range selected {
		minPrice, err := NormalizePriceDecimal(row.MinPrice)
		if err != nil {
			minPrice = strings.TrimSpace(row.MinPrice)
		}
		maxPrice, err := NormalizePriceDecimal(row.MaxPrice)
		if err != nil {
			maxPrice = strings.TrimSpace(row.MaxPrice)
		}
		status := row.Status
		if status == "" {
			status = ModelTokenPricePolicyActive
		}
		canonical = append(canonical, pricePolicyFingerprintRow{
			ModelName:  row.ModelName,
			PriceItem:  row.PriceItem,
			MinPrice:   minPrice,
			MaxPrice:   maxPrice,
			Status:     status,
			RowVersion: row.RowVersion,
		})
	}
	encoded, err := common.Marshal(canonical)
	if err != nil {
		encoded = []byte("[]")
	}
	sum := sha256.Sum256(encoded)
	return fmt.Sprintf("%x", sum[:])
}

// ActiveModelTokenPricePolicies returns the active policy rows of a model.
func ActiveModelTokenPricePolicies(modelName string) ([]ModelTokenPricePolicy, error) {
	rows, err := ListModelTokenPricePolicies(modelName)
	if err != nil {
		return nil, err
	}
	active := make([]ModelTokenPricePolicy, 0, len(rows))
	for _, row := range rows {
		if row.Status == ModelTokenPricePolicyActive {
			active = append(active, row)
		}
	}
	return active, nil
}

// ValidateModelPriceBounds requires an active policy for every reachable
// priced item and proves all branch bounds fit inside it. It returns the model
// level policy fingerprint used to freeze alongside the operation price.
func ValidateModelPriceBounds(modelName string, branches map[string]PriceItemBounds) (string, error) {
	rows, err := ListModelTokenPricePolicies(modelName)
	if err != nil {
		return "", err
	}
	policies := make(map[string]ModelTokenPricePolicy)
	for _, row := range rows {
		if row.Status == ModelTokenPricePolicyActive {
			policies[row.PriceItem] = row
		}
	}
	items := make([]string, 0, len(branches))
	for item := range branches {
		items = append(items, item)
	}
	sort.Strings(items)
	for _, item := range items {
		bound := branches[item]
		actualMin := strings.TrimSpace(bound.Min)
		actualMax := strings.TrimSpace(bound.Max)
		if actualMin == "" {
			actualMin = "0.000000"
		}
		if actualMax == "" {
			actualMax = actualMin
		}
		minDecimal, err := decimal.NewFromString(actualMin)
		if err != nil || minDecimal.IsNegative() {
			return "", PriceBoundViolation{ModelName: modelName, PriceItem: item, ActualMin: actualMin, ActualMax: actualMax, Reason: "invalid computed price bound"}
		}
		maxDecimal, err := decimal.NewFromString(actualMax)
		if err != nil || maxDecimal.IsNegative() {
			return "", PriceBoundViolation{ModelName: modelName, PriceItem: item, ActualMin: actualMin, ActualMax: actualMax, Reason: "invalid computed price bound"}
		}
		policy, exists := policies[item]
		if !exists {
			return "", PriceBoundViolation{ModelName: modelName, PriceItem: item, ActualMin: actualMin, ActualMax: actualMax, Reason: "missing price bound"}
		}
		allowedMin, _ := decimal.NewFromString(policy.MinPrice)
		allowedMax, _ := decimal.NewFromString(policy.MaxPrice)
		if minDecimal.LessThan(allowedMin) || maxDecimal.GreaterThan(allowedMax) {
			return "", PriceBoundViolation{
				ModelName: modelName, PriceItem: item,
				ActualMin: actualMin, ActualMax: actualMax,
				AllowedMin: policy.MinPrice, AllowedMax: policy.MaxPrice,
				Reason: "computed selling price is out of bounds",
			}
		}
		if minDecimal.IsZero() && maxDecimal.IsZero() && allowedMin.GreaterThan(decimal.Zero) {
			return "", PriceBoundViolation{
				ModelName: modelName, PriceItem: item,
				ActualMin: actualMin, ActualMax: actualMax,
				AllowedMin: policy.MinPrice, AllowedMax: policy.MaxPrice,
				Reason: "free price is not allowed when min_price is positive",
			}
		}
	}
	return ModelTokenPricePolicyVersionFromRows(modelName, rows), nil
}

func TaskTokenPriceItem(field string) string {
	return TaskTokenPriceItemPrefix + strings.TrimSpace(field)
}

func IsTaskTokenPriceItem(item string) bool {
	return strings.HasPrefix(item, TaskTokenPriceItemPrefix) && len(item) > len(TaskTokenPriceItemPrefix)
}
