package model

import (
	"errors"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

var (
	ErrTenantChannelTypeNotAllowed      = errors.New("tenant type is not allowed to manage channels")
	ErrTenantChannelNotImplemented      = errors.New("tenant channel management is not available yet")
	ErrTenantPricingReadOnly            = errors.New("tenant pricing overrides are not available yet")
	ErrTenantPrepaidOrderNotAvailable   = errors.New("prepaid redemption orders are not available yet")
	ErrTenantRedemptionNotFound         = errors.New("redemption not found")
	ErrTenantRedemptionNotInvalidatable = errors.New("redeemed or already disabled redemption cannot be invalidated")
	ErrTenantSettingsPayloadInvalid     = errors.New("tenant settings payload is invalid")
	ErrTenantBrandPlatformOnly          = errors.New("platform brand settings are only available for the platform tenant")
	ErrTenantBrandRootOnly              = errors.New("only root can modify the platform brand")
)

// ListTenantRedemptions returns redemption codes owned by tenantID.
func ListTenantRedemptions(tenantID int64, startIdx, num int) ([]*Redemption, int64, error) {
	if tenantID <= 0 {
		return nil, 0, ErrTenantSettingInvalid
	}
	if startIdx < 0 {
		startIdx = 0
	}
	if num <= 0 || num > 200 {
		num = 20
	}
	var total int64
	query := DB.Model(&Redemption{}).Where("tenant_id = ?", tenantID)
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []*Redemption
	if err := query.Order("id desc").Limit(num).Offset(startIdx).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}

// InvalidateTenantRedemption disables an unredeemed code owned by tenantID.
func InvalidateTenantRedemption(tenantID int64, id int) error {
	if tenantID <= 0 || id <= 0 {
		return ErrTenantRedemptionNotFound
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var redemption Redemption
		if err := tx.Where("id = ? AND tenant_id = ?", id, tenantID).First(&redemption).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrTenantRedemptionNotFound
			}
			return err
		}
		if redemption.Status != common.RedemptionCodeStatusEnabled || redemption.RedeemedTime != 0 || redemption.UsedUserId != 0 {
			return ErrTenantRedemptionNotInvalidatable
		}
		return tx.Model(&Redemption{}).Where("id = ? AND tenant_id = ?", id, tenantID).
			Updates(map[string]any{"status": common.RedemptionCodeStatusDisabled}).Error
	})
}

// TenantUsageSummary aggregates basic user counters for tenant reports.
func TenantUsageSummary(tenantID int64) (userCount int64, quotaSum int64, usedQuotaSum int64, err error) {
	if tenantID <= 0 {
		return 0, 0, 0, ErrTenantSettingInvalid
	}
	var row struct {
		UserCount    int64
		QuotaSum     int64
		UsedQuotaSum int64
	}
	err = DB.Unscoped().Model(&User{}).
		Where("tenant_id = ? AND deleted_at IS NULL", tenantID).
		Select("COUNT(*) AS user_count, COALESCE(SUM(quota), 0) AS quota_sum, COALESCE(SUM(used_quota), 0) AS used_quota_sum").
		Scan(&row).Error
	if err != nil {
		return 0, 0, 0, err
	}
	return row.UserCount, row.QuotaSum, row.UsedQuotaSum, nil
}

// TenantBrandValue resolves a brand setting with a tenant override falling back
// to the tenant row brand columns and then fallback.
func TenantBrandValue(tenantID int64, key, fallback string) string {
	if tenantID > 0 {
		if value, ok, err := GetTenantSetting(tenantID, key); err == nil && ok {
			var decoded string
			if err := common.UnmarshalJsonStr(value, &decoded); err == nil {
				return strings.TrimSpace(decoded)
			}
		}
		if value := tenantBrandColumnValue(tenantID, key); value != "" {
			return value
		}
	}
	return fallback
}

func tenantBrandColumnValue(tenantID int64, key string) string {
	var column string
	switch key {
	case "brand.platform_name":
		column = "platform_name"
	case "brand.logo_url":
		column = "logo_url"
	default:
		return ""
	}
	var tenant Tenant
	if err := DB.Select(column).First(&tenant, tenantID).Error; err != nil {
		return ""
	}
	if column == "platform_name" {
		return strings.TrimSpace(tenant.PlatformName)
	}
	return strings.TrimSpace(tenant.LogoUrl)
}

// UpdateTenantBrandColumns mirrors tenant-overridden brand fields onto the
// tenant row so middleware/routing resolve the same name and logo.
func UpdateTenantBrandColumns(tenantID int64, updates map[string]any) error {
	if tenantID <= 0 {
		return ErrTenantSettingInvalid
	}
	filtered := make(map[string]any, len(updates))
	for key, value := range updates {
		if key == "platform_name" || key == "logo_url" {
			filtered[key] = value
		}
	}
	if len(filtered) == 0 {
		return nil
	}
	var tenant Tenant
	if err := DB.First(&tenant, tenantID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrTenantNotFound
		}
		return err
	}
	filtered["updated_at"] = common.GetTimestamp()
	return DB.Model(&Tenant{}).Where("id = ?", tenantID).Updates(filtered).Error
}
