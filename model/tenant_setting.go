package model

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrTenantSettingUnknown      = errors.New("tenant setting key is not in the whitelist")
	ErrTenantSettingReadOnly     = errors.New("tenant setting is root-managed and cannot be changed by a tenant")
	ErrTenantSettingGlobalOnly   = errors.New("tenant setting is global-only and cannot be stored per tenant")
	ErrTenantSettingInvalidValue = errors.New("tenant setting value does not match its declared type")
	ErrTenantSettingInvalid      = errors.New("tenant setting request is invalid")
)

func validateTenantSettingValue(definition setting.TenantSettingDefinition, valueJSON string) error {
	valueJSON = strings.TrimSpace(valueJSON)
	if valueJSON == "" {
		return ErrTenantSettingInvalidValue
	}
	switch definition.ValueType {
	case "string":
		var value string
		if err := json.Unmarshal([]byte(valueJSON), &value); err != nil {
			return ErrTenantSettingInvalidValue
		}
	case "bool":
		var value bool
		if err := json.Unmarshal([]byte(valueJSON), &value); err != nil {
			return ErrTenantSettingInvalidValue
		}
	case "json":
		var value any
		if err := json.Unmarshal([]byte(valueJSON), &value); err != nil {
			return ErrTenantSettingInvalidValue
		}
	default:
		return ErrTenantSettingInvalidValue
	}
	return nil
}

// GetTenantSetting returns the stored override for a tenant-overridable key.
// A missing row reports ok=false with a nil error so callers fall back to the
// global option.
func GetTenantSetting(tenantID int64, key string) (valueJSON string, ok bool, err error) {
	if tenantID <= 0 {
		return "", false, ErrTenantSettingInvalid
	}
	definition, known := setting.LookupTenantSetting(key)
	if !known {
		return "", false, ErrTenantSettingUnknown
	}
	if definition.Scope != setting.TenantSettingTenantOverride {
		return "", false, ErrTenantSettingReadOnly
	}
	var row TenantSetting
	err = DB.Where(map[string]any{"tenant_id": tenantID, "key": key}).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return row.ValueJson, true, nil
}

// ListTenantSettings returns every stored override for tenantID.
func ListTenantSettings(tenantID int64) ([]TenantSetting, error) {
	if tenantID <= 0 {
		return nil, ErrTenantSettingInvalid
	}
	var rows []TenantSetting
	if err := DB.Where("tenant_id = ?", tenantID).
		Order(clause.OrderByColumn{Column: clause.Column{Name: "key"}}).
		Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// SetTenantSetting stores a validated tenant-overridable value. Global-only and
// root-managed keys are rejected so their values never leak into tenant rows.
func SetTenantSetting(tenantID int64, key, valueJSON string) error {
	if tenantID <= 0 {
		return ErrTenantSettingInvalid
	}
	definition, known := setting.LookupTenantSetting(key)
	if !known {
		return ErrTenantSettingUnknown
	}
	switch definition.Scope {
	case setting.TenantSettingGlobalUnique:
		return ErrTenantSettingGlobalOnly
	case setting.TenantSettingRootManaged:
		return ErrTenantSettingReadOnly
	case setting.TenantSettingTenantOverride:
	default:
		return ErrTenantSettingUnknown
	}
	valueJSON = strings.TrimSpace(valueJSON)
	if err := validateTenantSettingValue(definition, valueJSON); err != nil {
		return err
	}
	valueJSON = canonicalTenantSettingJSON(definition, valueJSON)
	row := TenantSetting{
		TenantId:  tenantID,
		Key:       key,
		ValueJson: valueJSON,
		Version:   1,
	}
	return DB.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "tenant_id"}, {Name: "key"}},
		DoUpdates: clause.Assignments(map[string]any{
			"value_json": valueJSON,
			"version":    gorm.Expr("tenant_settings.version + 1"),
			"updated_at": common.GetTimestamp(),
		}),
	}).Create(&row).Error
}

// canonicalTenantSettingJSON stores json-typed overrides as their underlying
// object or array so reads and the console editor agree on one wire format.
// Legacy JSON-encoded strings are unwrapped when they contain an object/array.
func canonicalTenantSettingJSON(definition setting.TenantSettingDefinition, valueJSON string) string {
	if definition.ValueType != "json" {
		return valueJSON
	}
	var encoded string
	if err := json.Unmarshal([]byte(valueJSON), &encoded); err != nil {
		return valueJSON
	}
	inner := strings.TrimSpace(encoded)
	if inner == "" || !json.Valid([]byte(inner)) {
		return valueJSON
	}
	var value any
	if err := json.Unmarshal([]byte(inner), &value); err != nil {
		return valueJSON
	}
	switch value.(type) {
	case map[string]any, []any:
		return inner
	default:
		return valueJSON
	}
}

// DeleteTenantSetting removes a stored override so the tenant falls back to the
// global default.
func DeleteTenantSetting(tenantID int64, key string) error {
	if tenantID <= 0 {
		return ErrTenantSettingInvalid
	}
	if _, known := setting.LookupTenantSetting(key); !known {
		return ErrTenantSettingUnknown
	}
	return DB.Where(map[string]any{"tenant_id": tenantID, "key": key}).Delete(&TenantSetting{}).Error
}
