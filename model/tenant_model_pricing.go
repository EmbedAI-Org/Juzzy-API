package model

import (
	"errors"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

var ErrTenantModelPricingNotFound = errors.New("tenant model pricing not found")

// ParseTenantPriceConfig accepts either the direct PricingValues object or a
// wrapper object containing a "pricing" field.
func ParseTenantPriceConfig(raw string) (PricingValues, error) {
	values := make(PricingValues)
	text := strings.TrimSpace(raw)
	if text == "" || text == "null" {
		return values, nil
	}
	var direct map[string]any
	if err := common.UnmarshalJsonStr(text, &direct); err != nil {
		return nil, fmt.Errorf("invalid tenant price config: %w", err)
	}
	if nested, ok := direct["pricing"].(map[string]any); ok {
		direct = nested
	}
	for key, value := range direct {
		values[key] = value
	}
	return values, nil
}

func MarshalTenantPriceConfig(values PricingValues) (string, error) {
	if values == nil {
		values = PricingValues{}
	}
	encoded, err := common.Marshal(values)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

// EffectiveModelPricingValues resolves the platform (root) effective pricing
// for a model directly from the database option rows.
func EffectiveModelPricingValues(modelName string) (PricingValues, error) {
	if DB == nil {
		return PricingValues{}, errors.New("database is not initialised")
	}
	values, _, _, err := readModelPricingMaps(DB)
	if err != nil {
		return nil, err
	}
	return effectiveModelPricing(values, modelName), nil
}

func GetTenantModelPricing(tenantID int64, modelName string) (*TenantModelPricing, error) {
	if tenantID <= 0 || strings.TrimSpace(modelName) == "" {
		return nil, ErrTenantModelPricingNotFound
	}
	var row TenantModelPricing
	err := DB.Where("tenant_id = ? AND model_name = ?", tenantID, modelName).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrTenantModelPricingNotFound
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// ResolveTenantPricingValues returns the effective pricing values for a
// selling tenant plus the version of the tenant pricing row (0 when inherited).
func ResolveTenantPricingValues(tenantID int64, modelName string) (PricingValues, int64, error) {
	base, err := EffectiveModelPricingValues(modelName)
	if err != nil {
		return nil, 0, err
	}
	if tenantID <= 0 {
		return base, 0, nil
	}
	row, err := GetTenantModelPricing(tenantID, modelName)
	if errors.Is(err, ErrTenantModelPricingNotFound) {
		return base, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	config, err := ParseTenantPriceConfig(row.PriceConfig)
	if err != nil {
		return nil, row.Version, err
	}
	if len(config) == 0 {
		return base, row.Version, nil
	}
	merged := make(PricingValues, len(base)+len(config))
	for key, value := range base {
		merged[key] = value
	}
	for key, value := range config {
		merged[key] = value
	}
	// A tenant override choosing a per-call price replaces a legacy ratio or
	// expression, and vice versa. Leaving the old mode alongside would let an
	// ambiguous branch win later.
	if _, ok := config["ModelPrice"]; ok {
		delete(merged, "ModelRatio")
		delete(merged, "billing_setting.billing_mode")
		delete(merged, "billing_setting.billing_expr")
	}
	if _, ok := config["ModelRatio"]; ok {
		delete(merged, "ModelPrice")
		delete(merged, "billing_setting.billing_mode")
		delete(merged, "billing_setting.billing_expr")
	}
	if _, ok := config["billing_setting.billing_expr"]; ok {
		delete(merged, "ModelPrice")
		delete(merged, "ModelRatio")
		merged["billing_setting.billing_mode"] = "tiered_expr"
	}
	return merged, row.Version, nil
}

func UpsertTenantModelPricing(tenantID int64, modelName, priceConfig, priceSnapshot, constraintVersion string) (*TenantModelPricing, error) {
	if tenantID <= 0 || strings.TrimSpace(modelName) == "" {
		return nil, ErrTenantModelPricingNotFound
	}
	config, err := ParseTenantPriceConfig(priceConfig)
	if err != nil {
		return nil, err
	}
	modelName = strings.TrimSpace(modelName)
	var result TenantModelPricing
	WarmTaskAliasView()
	err = DB.Transaction(func(tx *gorm.DB) error {
		if err := lockModelPricingMutationRowsTx(tx, modelName); err != nil {
			return err
		}
		pricingMaps, _, _, err := readModelPricingMaps(lockForUpdate(tx))
		if err != nil {
			return err
		}
		effective := applyPricingOverrideForBounds(effectiveModelPricing(pricingMaps, modelName), config)
		computedConstraint, boundsErr := ValidatePricingValuesAgainstTokenPoliciesTx(tx, modelName, effective, modelUsageSchemaForPricing(modelName))
		if boundsErr != nil && !errors.Is(boundsErr, ErrModelPricePolicyOutOfBounds) && !errors.Is(boundsErr, ErrModelPricePolicyInvalid) {
			return boundsErr
		}
		// The stored fingerprint must describe the boundaries validated by this
		// transaction, never a stale value supplied by the caller.
		constraintVersion = computedConstraint
		if strings.TrimSpace(priceSnapshot) == "" {
			encoded, marshalErr := MarshalTenantPriceConfig(effective)
			if marshalErr != nil {
				return marshalErr
			}
			priceSnapshot = encoded
		}
		var existing TenantModelPricing
		findErr := lockForUpdate(tx).Where("tenant_id = ? AND model_name = ?", tenantID, modelName).First(&existing).Error
		if errors.Is(findErr, gorm.ErrRecordNotFound) {
			result = TenantModelPricing{
				TenantId: tenantID, ModelName: modelName,
				PriceConfig: priceConfig, PriceSnapshot: priceSnapshot,
				ConstraintVersion: constraintVersion, Version: 1,
			}
			if err := tx.Create(&result).Error; err != nil {
				return err
			}
			if err := RevalidateDistributorUnifiedSalePriceTx(tx, modelName); err != nil {
				return err
			}
			if boundsErr != nil {
				return boundsErr
			}
			return bumpSyncTopic(tx, SyncTopicTenantPricing)
		}
		if findErr != nil {
			return findErr
		}
		result = existing
		result.PriceConfig = priceConfig
		result.PriceSnapshot = priceSnapshot
		result.ConstraintVersion = constraintVersion
		result.Version++
		if err := tx.Model(&TenantModelPricing{}).Where("id = ?", existing.Id).Updates(map[string]any{
			"price_config":       result.PriceConfig,
			"price_snapshot":     result.PriceSnapshot,
			"constraint_version": result.ConstraintVersion,
			"version":            result.Version,
		}).Error; err != nil {
			return err
		}
		if err := RevalidateDistributorUnifiedSalePriceTx(tx, modelName); err != nil {
			return err
		}
		if boundsErr != nil {
			return boundsErr
		}
		return bumpSyncTopic(tx, SyncTopicTenantPricing)
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}

// ListTenantModelPricing returns all tenant-level price rows for a tenant.
func ListTenantModelPricing(tenantID int64) ([]TenantModelPricing, error) {
	var rows []TenantModelPricing
	err := DB.Where("tenant_id = ?", tenantID).Order("model_name ASC").Find(&rows).Error
	return rows, err
}

// IsProviderAuthorizedForTenant reports whether providerID is an authorized
// source for the tenant and model. Used by the designated-center price path.
func IsProviderAuthorizedForTenant(tenantID int64, modelName string, providerID int64) (bool, error) {
	if tenantID <= 0 || providerID <= 0 {
		return false, nil
	}
	ids, err := tenantAuthorizedSources(DB, tenantID, modelName)
	if err != nil {
		return false, err
	}
	for _, id := range ids {
		if id == providerID {
			return true, nil
		}
	}
	return false, nil
}

// ReadPlatformModelPricing reads the effective platform pricing values for a
// model from the database. hasRows reports whether any pricing option rows
// exist; when false the caller may fall back to the process-local legacy
// configuration.
func ReadPlatformModelPricing(modelName string) (PricingValues, bool, error) {
	if DB == nil {
		return nil, false, nil
	}
	return readPlatformModelPricingWithDB(DB, modelName)
}

// ReadPlatformModelPricingTx is the transaction-aware variant used while a
// policy write holds row locks.
func ReadPlatformModelPricingTx(tx *gorm.DB, modelName string) (PricingValues, bool, error) {
	if tx == nil {
		return ReadPlatformModelPricing(modelName)
	}
	return readPlatformModelPricingWithDB(lockForUpdate(tx), modelName)
}

func readPlatformModelPricingWithDB(db *gorm.DB, modelName string) (PricingValues, bool, error) {
	values, existing, _, err := readModelPricingMaps(db)
	if err != nil {
		return nil, false, err
	}
	hasRows := false
	for _, ok := range existing {
		if ok {
			hasRows = true
			break
		}
	}
	if !hasRows {
		return nil, false, nil
	}
	return effectiveModelPricing(values, modelName), true, nil
}
