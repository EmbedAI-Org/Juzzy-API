package model

type TenantSettlementScope struct {
	Id               int64   `json:"id" gorm:"primaryKey"`
	TenantId         int64   `json:"tenant_id" gorm:"not null"`
	ModelName        *string `json:"model_name" gorm:"type:varchar(128)"`
	ProviderTenantId *int64  `json:"provider_tenant_id"`
	RuleType         string  `json:"rule_type" gorm:"type:varchar(32);not null"`
	Specificity      int     `json:"specificity" gorm:"not null"`
	Status           string  `json:"status" gorm:"type:varchar(16);not null"`
	ScopeKey         string  `json:"scope_key" gorm:"type:varchar(512);not null;uniqueIndex"`
	CreatedAt        int64   `json:"created_at" gorm:"autoCreateTime"`
}

type TenantSettlementRule struct {
	Id        int64  `json:"id" gorm:"primaryKey"`
	ScopeId   int64  `json:"scope_id" gorm:"not null;index;uniqueIndex:ux_rule_scope_validfrom,priority:1"`
	ValidFrom int64  `json:"valid_from" gorm:"not null;uniqueIndex:ux_rule_scope_validfrom,priority:2"`
	ValidTo   *int64 `json:"valid_to"`
	Version   int64  `json:"version" gorm:"not null;default:1"`
	Status    string `json:"status" gorm:"type:varchar(16);not null"`
	CreatedAt int64  `json:"created_at" gorm:"autoCreateTime"`
}

type TenantSettlementBeneficiary struct {
	Id          int64  `json:"id" gorm:"primaryKey"`
	Type        string `json:"type" gorm:"type:varchar(32);not null"`
	Code        string `json:"code" gorm:"type:varchar(128);not null;uniqueIndex"`
	TenantId    *int64 `json:"tenant_id"`
	InvestorRef string `json:"investor_ref" gorm:"type:varchar(128)"`
	Status      string `json:"status" gorm:"type:varchar(16);not null"`
	CreatedAt   int64  `json:"created_at" gorm:"autoCreateTime"`
}

type TenantSettlementRuleItem struct {
	Id            int64 `json:"id" gorm:"primaryKey"`
	RuleId        int64 `json:"rule_id" gorm:"not null;uniqueIndex:ux_rule_beneficiary,priority:1"`
	BeneficiaryId int64 `json:"beneficiary_id" gorm:"not null;uniqueIndex:ux_rule_beneficiary,priority:2"`
	RatioBps      int   `json:"ratio_bps" gorm:"not null"`
	SortOrder     int   `json:"sort_order" gorm:"not null;default:0"`
	CreatedAt     int64 `json:"created_at" gorm:"autoCreateTime"`
}
