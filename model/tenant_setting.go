package model

import (
	"encoding/json"
	"errors"
	"regexp"
	"sort"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrTenantSettingUnknown              = errors.New("tenant setting key is not in the whitelist")
	ErrTenantSettingReadOnly             = errors.New("tenant setting is root-managed and cannot be changed by a tenant")
	ErrTenantSettingGlobalOnly           = errors.New("tenant setting is global-only and cannot be stored per tenant")
	ErrTenantSettingInvalidValue         = errors.New("tenant setting value does not match its declared type")
	ErrTenantSettingInvalid              = errors.New("tenant setting request is invalid")
	ErrTenantSettingUnsafeContent        = errors.New("tenant content must be filtered Markdown without raw HTML or embedded pages")
	ErrTenantSettingPlatformNameRequired = errors.New("platform name is required")
)

var (
	tenantRawHTMLStartPattern = regexp.MustCompile(`(?i)<\s*/?\s*[a-z]`)
	tenantDeclPattern         = regexp.MustCompile(`(?i)<\s*[!?]`)
	tenantSafeAutolinkPattern = regexp.MustCompile(`(?i)<(?:https?://|mailto:)[^<>\s]+>|<[a-z0-9._%+-]+@[a-z0-9.-]+\.[a-z]{2,}>`)
	tenantDangerousURLPattern = regexp.MustCompile(`(?i)\b(javascript|vbscript)\s*:|data\s*:\s*text/html`)
	tenantExternalURLPattern  = regexp.MustCompile(`(?i)^(https?:)?//\S+$`)
)

func containsUnsafeTenantMarkup(value string) bool {
	withoutAutolinks := tenantSafeAutolinkPattern.ReplaceAllString(value, "")
	if tenantRawHTMLStartPattern.MatchString(withoutAutolinks) ||
		tenantDeclPattern.MatchString(withoutAutolinks) ||
		tenantDangerousURLPattern.MatchString(value) {
		return true
	}
	return false
}

func validateTenantMarkdownValue(value string, allowExternalURLOnly bool) error {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return nil
	}
	if containsUnsafeTenantMarkup(trimmed) {
		return ErrTenantSettingUnsafeContent
	}
	if !allowExternalURLOnly && tenantExternalURLPattern.MatchString(trimmed) {
		return ErrTenantSettingUnsafeContent
	}
	return nil
}

func validateTenantSettingContent(key, valueJSON string) error {
	switch key {
	case "brand.home_page_content":
		var value string
		if err := json.Unmarshal([]byte(valueJSON), &value); err != nil {
			return ErrTenantSettingInvalidValue
		}
		return validateTenantMarkdownValue(value, false)
	case "brand.footer_html", "brand.about", "brand.user_agreement", "brand.privacy_policy":
		var value string
		if err := json.Unmarshal([]byte(valueJSON), &value); err != nil {
			return ErrTenantSettingInvalidValue
		}
		return validateTenantMarkdownValue(value, true)
	case "console.announcements":
		raw := []byte(valueJSON)
		var encoded string
		if err := json.Unmarshal(raw, &encoded); err == nil {
			raw = []byte(encoded)
		}
		var list []map[string]any
		if err := json.Unmarshal(raw, &list); err != nil {
			return ErrTenantSettingInvalidValue
		}
		for _, item := range list {
			for _, field := range []string{"content", "extra"} {
				if value, ok := item[field].(string); ok {
					if err := validateTenantMarkdownValue(value, true); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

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

func tenantTypeForSetting(tenantID int64) (string, error) {
	if DB == nil {
		return "", ErrTenantSettingInvalid
	}
	var tenant Tenant
	if err := DB.Select("id", "type").First(&tenant, tenantID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", ErrTenantNotFound
		}
		return "", err
	}
	return tenant.Type, nil
}

// SetTenantSetting stores a validated tenant-overridable value. Global-only and
// root-managed keys are rejected so their values never leak into tenant rows.
func SetTenantSetting(tenantID int64, key, valueJSON string) error {
	return SetTenantSettings(tenantID, map[string]string{key: valueJSON})
}

// SetTenantSettings validates every value before writing them in one
// transaction. Platform tenants keep the original HTML/iframe/URL capabilities,
// while other tenants still store only filtered Markdown.
func SetTenantSettings(tenantID int64, values map[string]string) error {
	if tenantID <= 0 || len(values) == 0 {
		return ErrTenantSettingInvalid
	}
	tenantType, err := tenantTypeForSetting(tenantID)
	if err != nil {
		return err
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	type pendingSetting struct {
		key       string
		valueJSON string
	}
	pending := make([]pendingSetting, 0, len(keys))
	for _, key := range keys {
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
		valueJSON := strings.TrimSpace(values[key])
		if err := validateTenantSettingValue(definition, valueJSON); err != nil {
			return err
		}
		switch key {
		case "brand.platform_name":
			var value string
			if err := json.Unmarshal([]byte(valueJSON), &value); err != nil {
				return ErrTenantSettingInvalidValue
			}
			value = strings.TrimSpace(value)
			if value == "" {
				return ErrTenantSettingPlatformNameRequired
			}
			encoded, err := json.Marshal(value)
			if err != nil {
				return ErrTenantSettingInvalidValue
			}
			valueJSON = string(encoded)
		case "brand.logo_url", "brand.docs_link":
			var value string
			if err := json.Unmarshal([]byte(valueJSON), &value); err == nil {
				encoded, err := json.Marshal(strings.TrimSpace(value))
				if err != nil {
					return ErrTenantSettingInvalidValue
				}
				valueJSON = string(encoded)
			}
		}
		if tenantType != TenantTypePlatform {
			if err := validateTenantSettingContent(key, valueJSON); err != nil {
				return err
			}
		}
		pending = append(pending, pendingSetting{
			key:       key,
			valueJSON: canonicalTenantSettingJSON(definition, valueJSON),
		})
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		for _, item := range pending {
			row := TenantSetting{
				TenantId:  tenantID,
				Key:       item.key,
				ValueJson: item.valueJSON,
				Version:   1,
			}
			if err := tx.Clauses(clause.OnConflict{
				Columns: []clause.Column{{Name: "tenant_id"}, {Name: "key"}},
				DoUpdates: clause.Assignments(map[string]any{
					"value_json": item.valueJSON,
					"version":    gorm.Expr("tenant_settings.version + 1"),
					"updated_at": common.GetTimestamp(),
				}),
			}).Create(&row).Error; err != nil {
				return err
			}
		}
		return nil
	})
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
