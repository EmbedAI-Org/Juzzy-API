package operation_setting

import (
	"fmt"

	"github.com/QuantumNous/new-api/setting/config"
)

// 额度展示类型：系统固定以 CNY 记账与展示金额，TOKENS 仅作为用量单位展示。
const (
	QuotaDisplayTypeCNY    = "CNY"
	QuotaDisplayTypeTokens = "TOKENS"
)

type GeneralSetting struct {
	DocsLink            string `json:"docs_link"`
	PingIntervalEnabled bool   `json:"ping_interval_enabled"`
	PingIntervalSeconds int    `json:"ping_interval_seconds"`
	// 当前站点额度展示类型：CNY / TOKENS。历史 USD/CUSTOM 读取时统一归一为 CNY。
	QuotaDisplayType string `json:"quota_display_type"`
}

// 默认配置
var generalSetting = GeneralSetting{
	DocsLink:            "https://docs.newapi.pro",
	PingIntervalEnabled: false,
	PingIntervalSeconds: 60,
	QuotaDisplayType:    QuotaDisplayTypeCNY,
}

func init() {
	// 注册到全局配置管理器
	config.GlobalConfig.Register("general_setting", &generalSetting)
}

func GetGeneralSetting() *GeneralSetting {
	return &generalSetting
}

func NormalizeQuotaDisplayType(value string) string {
	if value == QuotaDisplayTypeTokens {
		return QuotaDisplayTypeTokens
	}
	return QuotaDisplayTypeCNY
}

func ValidateQuotaDisplayType(value string) error {
	if value != QuotaDisplayTypeCNY && value != QuotaDisplayTypeTokens {
		return fmt.Errorf("quota_display_type must be %s or %s", QuotaDisplayTypeCNY, QuotaDisplayTypeTokens)
	}
	return nil
}

// IsCurrencyDisplay 是否以货币金额展示（CNY）
func IsCurrencyDisplay() bool {
	return NormalizeQuotaDisplayType(generalSetting.QuotaDisplayType) != QuotaDisplayTypeTokens
}

// IsCNYDisplay 是否以人民币展示
func IsCNYDisplay() bool {
	return NormalizeQuotaDisplayType(generalSetting.QuotaDisplayType) == QuotaDisplayTypeCNY
}

// GetQuotaDisplayType 返回归一后的额度展示类型
func GetQuotaDisplayType() string {
	return NormalizeQuotaDisplayType(generalSetting.QuotaDisplayType)
}

// GetCurrencySymbol 返回当前展示类型对应符号
func GetCurrencySymbol() string {
	if GetQuotaDisplayType() == QuotaDisplayTypeCNY {
		return "¥"
	}
	return ""
}
