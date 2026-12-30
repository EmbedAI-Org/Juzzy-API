package model

import (
	"errors"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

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

const (
	TenantSettlementScopeStatusActive = "active"
	TenantSettlementRuleStatusActive  = "active"
	TenantSettlementBeneficiaryActive = "active"

	TenantSettlementScopeDefault       = "default"
	TenantSettlementScopeModel         = "model"
	TenantSettlementScopeModelProvider = "model_provider"

	TenantSettlementBeneficiaryDistributor   = "distributor"
	TenantSettlementBeneficiaryInvestor      = "investor"
	TenantSettlementBeneficiaryPlatform      = "platform"
	TenantSettlementBeneficiaryComputeCenter = "compute_center"
)

type SettlementRuleBookmark struct {
	TenantId         int64  `json:"tenant_id"`
	RuleId           int64  `json:"rule_id"`
	Version          int64  `json:"version"`
	ScopeId          int64  `json:"scope_id"`
	ScopeKey         string `json:"scope_key"`
	RuleType         string `json:"rule_type"`
	ModelName        string `json:"model_name,omitempty"`
	ProviderTenantId int64  `json:"provider_tenant_id,omitempty"`
	Specificity      int    `json:"specificity"`
}

type SettlementRuleSnapshotItem struct {
	RuleItemId      int64  `json:"rule_item_id"`
	BeneficiaryId   int64  `json:"beneficiary_id"`
	BeneficiaryType string `json:"beneficiary_type"`
	BeneficiaryCode string `json:"beneficiary_code"`
	TenantId        *int64 `json:"tenant_id,omitempty"`
	InvestorRef     string `json:"investor_ref,omitempty"`
	RatioBps        int    `json:"ratio_bps"`
	SortOrder       int    `json:"sort_order"`
}

type SettlementRuleSnapshot struct {
	TenantId         int64                        `json:"tenant_id"`
	RuleId           int64                        `json:"rule_id"`
	Version          int64                        `json:"version"`
	ScopeId          int64                        `json:"scope_id"`
	ScopeKey         string                       `json:"scope_key"`
	RuleType         string                       `json:"rule_type"`
	ModelName        string                       `json:"model_name,omitempty"`
	ProviderTenantId int64                        `json:"provider_tenant_id,omitempty"`
	FrozenAt         int64                        `json:"frozen_at"`
	Items            []SettlementRuleSnapshotItem `json:"items"`
}

func EncodeCandidateRuleBookmarks(bookmarks []SettlementRuleBookmark) string {
	encoded, err := common.Marshal(bookmarks)
	if err != nil {
		return "[]"
	}
	return string(encoded)
}

func DecodeCandidateRuleBookmarks(raw string) ([]SettlementRuleBookmark, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	var bookmarks []SettlementRuleBookmark
	if err := common.Unmarshal([]byte(trimmed), &bookmarks); err != nil {
		return nil, err
	}
	return bookmarks, nil
}

func FindCandidateRuleBookmark(raw string, providerTenantID int64) (*SettlementRuleBookmark, error) {
	bookmarks, err := DecodeCandidateRuleBookmarks(raw)
	if err != nil {
		return nil, err
	}
	for i := range bookmarks {
		if bookmarks[i].ProviderTenantId == providerTenantID {
			return &bookmarks[i], nil
		}
	}
	return nil, nil
}

func EncodeSettlementRuleSnapshot(snapshot *SettlementRuleSnapshot) string {
	encoded, err := common.Marshal(snapshot)
	if err != nil {
		return "{}"
	}
	return string(encoded)
}

func DecodeSettlementRuleSnapshot(raw string) (*SettlementRuleSnapshot, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	var snapshot SettlementRuleSnapshot
	if err := common.Unmarshal([]byte(trimmed), &snapshot); err != nil {
		return nil, err
	}
	if snapshot.RuleId <= 0 || len(snapshot.Items) == 0 {
		return nil, ErrSettlementRuleInvalid
	}
	return &snapshot, nil
}

// ValidateSettlementRuleItems ensures a rule has at least one active
// beneficiary and ratios summing to exactly 10000 bps.
func ValidateSettlementRuleItems(tx *gorm.DB, ruleID int64, requireActive bool) error {
	var items []TenantSettlementRuleItem
	if err := tx.Where("rule_id = ?", ruleID).Order("sort_order asc, id asc").Find(&items).Error; err != nil {
		return err
	}
	if len(items) == 0 {
		return ErrSettlementRuleInvalid
	}
	total := 0
	for _, item := range items {
		if item.RatioBps <= 0 || item.BeneficiaryId <= 0 {
			return ErrSettlementRuleInvalid
		}
		total += item.RatioBps
		if requireActive {
			var beneficiary TenantSettlementBeneficiary
			if err := tx.First(&beneficiary, item.BeneficiaryId).Error; err != nil {
				return ErrSettlementRuleInvalid
			}
			if beneficiary.Status != TenantSettlementBeneficiaryActive {
				return ErrSettlementRuleInvalid
			}
		}
	}
	if total != 10000 {
		return ErrSettlementRuleInvalid
	}
	return nil
}

func fetchEffectiveRuleForScopeTx(tx *gorm.DB, scopeID, at int64) (*TenantSettlementRule, error) {
	var rules []TenantSettlementRule
	if err := tx.Where("scope_id = ? AND status = ? AND valid_from <= ? AND (valid_to IS NULL OR valid_to > ?)",
		scopeID, TenantSettlementRuleStatusActive, at, at).
		Order("valid_from asc").Find(&rules).Error; err != nil {
		return nil, err
	}
	if len(rules) == 0 {
		return nil, nil
	}
	if len(rules) > 1 {
		return nil, ErrSettlementRuleOverlap
	}
	return &rules[0], nil
}

// SelectSettlementRuleBookmarkTx selects the most specific active scope/rule
// valid at `at` for the tenant, model and provider, and returns a bookmark.
//
// Specificity: model+provider > provider > model-only > tenant default.
// External providers never fall back to a tenant default or a model-only rule:
// they require a scope naming the actual compute center.
func SelectSettlementRuleBookmarkTx(tx *gorm.DB, tenantID int64, modelName string, providerTenantID int64, at int64) (*SettlementRuleBookmark, error) {
	if tx == nil || tenantID <= 0 || modelName == "" || providerTenantID <= 0 {
		return nil, ErrSettlementRuleInvalid
	}
	var scopes []TenantSettlementScope
	if err := lockForUpdate(tx).Where("tenant_id = ? AND status = ?", tenantID, TenantSettlementScopeStatusActive).
		Order("id asc").Find(&scopes).Error; err != nil {
		return nil, err
	}
	external := providerTenantID != tenantID
	var best *TenantSettlementScope
	bestSpecificity := -1
	bestRule := (*TenantSettlementRule)(nil)
	for i := range scopes {
		scope := &scopes[i]
		if scope.ModelName != nil && *scope.ModelName != modelName {
			continue
		}
		modelSpecific := scope.ModelName != nil && *scope.ModelName != ""
		if external {
			if scope.ProviderTenantId == nil || *scope.ProviderTenantId != providerTenantID {
				continue
			}
			if scope.RuleType == TenantSettlementScopeDefault {
				continue
			}
		} else {
			if scope.ProviderTenantId != nil && *scope.ProviderTenantId != providerTenantID {
				continue
			}
		}
		specificity := 0
		switch {
		case modelSpecific && scope.ProviderTenantId != nil && *scope.ProviderTenantId == providerTenantID && scope.RuleType != TenantSettlementScopeDefault:
			specificity = 3
		case !modelSpecific && scope.ProviderTenantId != nil && *scope.ProviderTenantId == providerTenantID && scope.RuleType != TenantSettlementScopeDefault:
			specificity = 2
		case modelSpecific && scope.ProviderTenantId == nil:
			specificity = 1
		case scope.RuleType == TenantSettlementScopeDefault:
			specificity = 0
		default:
			continue
		}
		if !external && scope.RuleType == TenantSettlementScopeDefault && modelSpecific {
			continue
		}
		rule, err := fetchEffectiveRuleForScopeTx(tx, scope.Id, at)
		if err != nil {
			return nil, err
		}
		if rule == nil {
			continue
		}
		if err := ValidateSettlementRuleItems(tx, rule.Id, true); err != nil {
			continue
		}
		if specificity > bestSpecificity || (specificity == bestSpecificity && best != nil && scope.Id < best.Id) {
			best = scope
			bestSpecificity = specificity
			bestRule = rule
		}
	}
	if best == nil || bestRule == nil {
		return nil, nil
	}
	bookmark := &SettlementRuleBookmark{
		TenantId:         tenantID,
		RuleId:           bestRule.Id,
		Version:          bestRule.Version,
		ScopeId:          best.Id,
		ScopeKey:         best.ScopeKey,
		RuleType:         best.RuleType,
		ProviderTenantId: providerTenantID,
		Specificity:      bestSpecificity,
	}
	if best.ModelName != nil {
		bookmark.ModelName = *best.ModelName
	}
	return bookmark, nil
}

// LoadSettlementRuleSnapshotTx freezes a historical rule version and its items
// without re-querying current configuration or requiring the beneficiary to
// still be active. Missing rule/version/items is a P0 freeze error.
func LoadSettlementRuleSnapshotTx(tx *gorm.DB, bookmark *SettlementRuleBookmark, frozenAt int64) (*SettlementRuleSnapshot, error) {
	if tx == nil || bookmark == nil || bookmark.RuleId <= 0 || bookmark.Version <= 0 || bookmark.ScopeId <= 0 {
		return nil, ErrSettlementRuleFreezeMissing
	}
	var rule TenantSettlementRule
	if err := tx.Where("id = ? AND scope_id = ? AND version = ?", bookmark.RuleId, bookmark.ScopeId, bookmark.Version).First(&rule).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrSettlementRuleFreezeMissing
		}
		return nil, err
	}
	var scope TenantSettlementScope
	if err := tx.First(&scope, bookmark.ScopeId).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrSettlementRuleFreezeMissing
		}
		return nil, err
	}
	var rows []struct {
		TenantSettlementRuleItem
		BeneficiaryType     string
		BeneficiaryCode     string
		BeneficiaryTenantId *int64
		InvestorRef         string
		BeneficiaryStatus   string
	}
	if err := tx.Table("tenant_settlement_rule_items AS i").
		Select("i.*, b.type AS beneficiary_type, b.code AS beneficiary_code, b.tenant_id AS beneficiary_tenant_id, b.investor_ref AS investor_ref, b.status AS beneficiary_status").
		Joins("JOIN tenant_settlement_beneficiaries AS b ON b.id = i.beneficiary_id").
		Where("i.rule_id = ?", rule.Id).
		Order("i.sort_order asc, i.id asc").Scan(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrSettlementRuleFreezeMissing
	}
	snapshot := &SettlementRuleSnapshot{
		TenantId:         bookmark.TenantId,
		RuleId:           rule.Id,
		Version:          rule.Version,
		ScopeId:          scope.Id,
		ScopeKey:         scope.ScopeKey,
		RuleType:         scope.RuleType,
		ProviderTenantId: bookmark.ProviderTenantId,
		FrozenAt:         frozenAt,
		Items:            make([]SettlementRuleSnapshotItem, 0, len(rows)),
	}
	if scope.ModelName != nil {
		snapshot.ModelName = *scope.ModelName
	}
	total := 0
	for _, row := range rows {
		if row.RatioBps <= 0 {
			return nil, ErrSettlementRuleFreezeMissing
		}
		total += row.RatioBps
		snapshot.Items = append(snapshot.Items, SettlementRuleSnapshotItem{
			RuleItemId:      row.Id,
			BeneficiaryId:   row.BeneficiaryId,
			BeneficiaryType: row.BeneficiaryType,
			BeneficiaryCode: row.BeneficiaryCode,
			TenantId:        row.BeneficiaryTenantId,
			InvestorRef:     row.InvestorRef,
			RatioBps:        row.RatioBps,
			SortOrder:       row.SortOrder,
		})
	}
	if total != 10000 {
		return nil, ErrSettlementRuleFreezeMissing
	}
	return snapshot, nil
}

// FindCenterBeneficiary returns the frozen center beneficiary for the provider
// tenant. For platform self-supply the platform beneficiary matches.
func (snapshot *SettlementRuleSnapshot) FindCenterBeneficiary(providerTenantID int64) (*SettlementRuleSnapshotItem, bool) {
	if snapshot == nil {
		return nil, false
	}
	for i := range snapshot.Items {
		item := &snapshot.Items[i]
		if item.TenantId == nil || *item.TenantId != providerTenantID {
			continue
		}
		if item.BeneficiaryType == TenantSettlementBeneficiaryComputeCenter || item.BeneficiaryType == TenantSettlementBeneficiaryPlatform {
			return item, true
		}
	}
	return nil, false
}

// SettlementRuleVersionReferencedTx reports whether any operation bookmark or
// frozen snapshot still references the rule version.
func SettlementRuleVersionReferencedTx(tx *gorm.DB, ruleID int64) (bool, error) {
	if tx == nil || ruleID <= 0 {
		return false, nil
	}
	var rows []struct {
		CandidateRuleBookmarks string
		RuleSnapshot           string
	}
	if err := tx.Model(&BillingOperation{}).
		Select("candidate_rule_bookmarks, rule_snapshot").
		Where("candidate_rule_bookmarks <> '' OR rule_snapshot <> ''").
		Find(&rows).Error; err != nil {
		return false, err
	}
	for _, row := range rows {
		if bookmarks, err := DecodeCandidateRuleBookmarks(row.CandidateRuleBookmarks); err == nil {
			for _, bookmark := range bookmarks {
				if bookmark.RuleId == ruleID {
					return true, nil
				}
			}
		}
		if snapshot, err := DecodeSettlementRuleSnapshot(row.RuleSnapshot); err == nil && snapshot != nil {
			if snapshot.RuleId == ruleID {
				return true, nil
			}
		}
	}
	return false, nil
}

// DeleteTenantSettlementRule removes an unreferenced rule version. Rules that
// are bookmarked by an operation or frozen into a snapshot are immutable and
// must never be deleted.
func DeleteTenantSettlementRule(ruleID int64) error {
	if DB == nil || ruleID <= 0 {
		return ErrSettlementRuleInvalid
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var scopeID struct {
			ScopeId int64
		}
		if err := tx.Model(&TenantSettlementRule{}).Select("scope_id").Where("id = ?", ruleID).Scan(&scopeID).Error; err != nil {
			return err
		}
		if scopeID.ScopeId <= 0 {
			return ErrSettlementRuleInvalid
		}
		var scope TenantSettlementScope
		if err := lockForUpdate(tx).First(&scope, scopeID.ScopeId).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrSettlementRuleInvalid
			}
			return err
		}
		var rule TenantSettlementRule
		if err := lockForUpdate(tx).First(&rule, ruleID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrSettlementRuleInvalid
			}
			return err
		}
		referenced, err := SettlementRuleVersionReferencedTx(tx, ruleID)
		if err != nil {
			return err
		}
		if referenced {
			return ErrSettlementRuleReferenced
		}
		if err := tx.Where("rule_id = ?", ruleID).Delete(&TenantSettlementRuleItem{}).Error; err != nil {
			return err
		}
		return tx.Delete(&TenantSettlementRule{}, ruleID).Error
	})
}

// CreateSettlementRuleVersionTx creates a new rule version for a scope after
// rejecting overlapping intervals and invalid ratios.
func CreateSettlementRuleVersionTx(tx *gorm.DB, scopeID, validFrom int64, validTo *int64, items []TenantSettlementRuleItem) (*TenantSettlementRule, error) {
	if tx == nil || scopeID <= 0 || validFrom < 0 || len(items) == 0 {
		return nil, ErrSettlementRuleInvalid
	}
	if validTo != nil && *validTo <= validFrom {
		return nil, ErrSettlementRuleInvalid
	}
	var scope TenantSettlementScope
	if err := lockForUpdate(tx).First(&scope, scopeID).Error; err != nil {
		return nil, ErrSettlementRuleInvalid
	}
	var existing []TenantSettlementRule
	if err := tx.Where("scope_id = ? AND status = ?", scopeID, TenantSettlementRuleStatusActive).Find(&existing).Error; err != nil {
		return nil, err
	}
	for _, other := range existing {
		if validTo != nil && *validTo <= other.ValidFrom {
			continue
		}
		if other.ValidTo != nil && *other.ValidTo <= validFrom {
			continue
		}
		return nil, ErrSettlementRuleOverlap
	}
	var version int64 = 1
	if len(existing) > 0 {
		for _, other := range existing {
			if other.Version >= version {
				version = other.Version + 1
			}
		}
	}
	total := 0
	seen := map[int64]bool{}
	for _, item := range items {
		if item.BeneficiaryId <= 0 || item.RatioBps <= 0 || seen[item.BeneficiaryId] {
			return nil, ErrSettlementRuleInvalid
		}
		seen[item.BeneficiaryId] = true
		var beneficiary TenantSettlementBeneficiary
		if err := tx.First(&beneficiary, item.BeneficiaryId).Error; err != nil || beneficiary.Status != TenantSettlementBeneficiaryActive {
			return nil, ErrSettlementRuleInvalid
		}
		total += item.RatioBps
	}
	if total != 10000 {
		return nil, ErrSettlementRuleInvalid
	}
	now := unixNow()
	rule := TenantSettlementRule{
		ScopeId:   scopeID,
		ValidFrom: validFrom,
		ValidTo:   validTo,
		Version:   version,
		Status:    TenantSettlementRuleStatusActive,
		CreatedAt: now,
	}
	if err := tx.Create(&rule).Error; err != nil {
		if isUniqueConstraintViolation(err) {
			return nil, ErrSettlementRuleOverlap
		}
		return nil, err
	}
	for i, item := range items {
		item.Id = 0
		item.RuleId = rule.Id
		item.SortOrder = i
		if item.CreatedAt == 0 {
			item.CreatedAt = now
		}
		if err := tx.Create(&item).Error; err != nil {
			return nil, err
		}
	}
	return &rule, nil
}
