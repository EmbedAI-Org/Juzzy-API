package model

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"
)

var (
	ErrSettlementRuleScopeNotFound       = errors.New("settlement rule scope not found")
	ErrSettlementRuleScopeIdentityLocked = errors.New("settlement rule scope identity cannot be changed; create a new scope instead")
	ErrSettlementRuleProviderInvalid     = errors.New("settlement rule provider tenant must be an enabled tenant")
	ErrSettlementRuleCoverageBroken      = errors.New("disabling settlement rule would leave active model sources without rule coverage")
)

type SettlementRuleCoverageError struct {
	AffectedModels []string `json:"affected_models"`
}

func (e *SettlementRuleCoverageError) Error() string {
	return fmt.Sprintf("%s: affected models: %s", ErrSettlementRuleCoverageBroken.Error(), strings.Join(e.AffectedModels, ", "))
}

func (e *SettlementRuleCoverageError) Unwrap() error {
	return ErrSettlementRuleCoverageBroken
}

type SettlementRuleProviderOption struct {
	Id   int64  `json:"id"`
	Code string `json:"code"`
	Name string `json:"name"`
	Type string `json:"type"`
}

type SettlementRuleOptions struct {
	Providers     []SettlementRuleProviderOption `json:"providers"`
	Models        []string                       `json:"models"`
	Beneficiaries []TenantSettlementBeneficiary  `json:"beneficiaries"`
}

type SettlementRuleVersionDetail struct {
	Rule          TenantSettlementRule          `json:"rule"`
	Items         []TenantSettlementRuleItem    `json:"items"`
	Beneficiaries []TenantSettlementBeneficiary `json:"beneficiaries"`
}

type ExclusiveSettlementRuleView struct {
	Scope        TenantSettlementScope         `json:"scope"`
	ProviderCode string                        `json:"provider_code,omitempty"`
	ProviderName string                        `json:"provider_name,omitempty"`
	ProviderType string                        `json:"provider_type,omitempty"`
	CurrentRule  *SettlementRuleVersionDetail  `json:"current_rule,omitempty"`
	History      []SettlementRuleVersionDetail `json:"history"`
}

type DefaultSettlementRuleAdminView struct {
	Scope       *TenantSettlementScope        `json:"scope,omitempty"`
	CurrentRule *SettlementRuleVersionDetail  `json:"current_rule,omitempty"`
	History     []SettlementRuleVersionDetail `json:"history"`
}

type TenantSettlementRulesResponse struct {
	TenantId       int64                           `json:"tenant_id"`
	DefaultRule    *DefaultSettlementRuleAdminView `json:"default_rule,omitempty"`
	ExclusiveRules []ExclusiveSettlementRuleView   `json:"exclusive_rules"`
	Options        SettlementRuleOptions           `json:"options"`
}

type ExclusiveSettlementRuleItemInput struct {
	BeneficiaryID int64 `json:"beneficiary_id"`
	RatioBps      int   `json:"ratio_bps"`
}

type PublishExclusiveSettlementRuleInput struct {
	ScopeID          int64                              `json:"scope_id,omitempty"`
	ProviderTenantID int64                              `json:"provider_tenant_id"`
	ModelName        string                             `json:"model_name"`
	Items            []ExclusiveSettlementRuleItemInput `json:"items"`
}

func exclusiveSettlementScopeKey(tenantID int64, modelName string, providerTenantID int64) (string, string, int) {
	modelName = strings.TrimSpace(modelName)
	if modelName == "" {
		return fmt.Sprintf("tenant:%d:provider:%d", tenantID, providerTenantID), TenantSettlementScopeModelProvider, 1
	}
	return fmt.Sprintf("tenant:%d:model:%s:provider:%d", tenantID, modelName, providerTenantID), TenantSettlementScopeModelProvider, 2
}

// settlementRuleModelAvailableTx reports whether modelName is currently in the
// catalog available to tenantID: an active public model or one of the tenant's
// own models (matching the model options returned to the admin UI).
func settlementRuleModelAvailableTx(tx *gorm.DB, tenantID int64, modelName string) (bool, error) {
	if tx.Migrator().HasTable(&Model{}) {
		var count int64
		if err := tx.Model(&Model{}).Where("model_name = ? AND status = ?", modelName, 1).Count(&count).Error; err != nil {
			return false, err
		}
		if count > 0 {
			return true, nil
		}
	}
	if tx.Migrator().HasTable(&TenantModel{}) {
		var count int64
		if err := tx.Model(&TenantModel{}).Where("tenant_id = ? AND model_name = ?", tenantID, modelName).Count(&count).Error; err != nil {
			return false, err
		}
		if count > 0 {
			return true, nil
		}
	}
	return false, nil
}

func ensureTenantBeneficiariesTx(tx *gorm.DB) error {
	var tenants []Tenant
	if err := tx.Where("status = ?", TenantStatusEnabled).Order("id asc").Find(&tenants).Error; err != nil {
		return err
	}
	for _, t := range tenants {
		bType := t.Type
		code := t.Code
		if t.Type == TenantTypePlatform {
			bType = TenantSettlementBeneficiaryPlatform
			code = "platform"
		}
		var existing TenantSettlementBeneficiary
		err := tx.Where("code = ?", code).First(&existing).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			tid := t.Id
			b := TenantSettlementBeneficiary{
				Type:     bType,
				Code:     code,
				TenantId: &tid,
				Status:   TenantSettlementBeneficiaryActive,
			}
			if createErr := tx.Create(&b).Error; createErr != nil {
				return createErr
			}
		} else if err != nil {
			return err
		} else if existing.TenantId == nil {
			if updateErr := tx.Model(&TenantSettlementBeneficiary{}).
				Where("id = ? AND tenant_id IS NULL", existing.Id).
				Update("tenant_id", t.Id).Error; updateErr != nil {
				return updateErr
			}
		}
	}
	return nil
}

// EnsureTenantBeneficiaries ensures active beneficiary records exist for all
// enabled tenants. Intended for tenant initialization / migration paths rather
// than read-only query endpoints.
func EnsureTenantBeneficiaries() error {
	if DB == nil {
		return errors.New("database not initialized")
	}
	return ensureTenantBeneficiariesTx(DB)
}

func GetSettlementRuleOptions(tenantID int64) (*SettlementRuleOptions, error) {
	if DB == nil {
		return nil, errors.New("database not initialized")
	}

	var tenants []Tenant
	if err := DB.Where("status = ?", TenantStatusEnabled).Order("id asc").Find(&tenants).Error; err != nil {
		return nil, err
	}
	providers := make([]SettlementRuleProviderOption, 0, len(tenants))
	for _, t := range tenants {
		providers = append(providers, SettlementRuleProviderOption{
			Id:   t.Id,
			Code: t.Code,
			Name: t.Name,
			Type: t.Type,
		})
	}

	modelSet := make(map[string]struct{})
	var publicModels []Model
	if DB.Migrator().HasTable(&Model{}) {
		if err := DB.Select("model_name").Where("status = ?", 1).Find(&publicModels).Error; err == nil {
			for _, m := range publicModels {
				if name := strings.TrimSpace(m.ModelName); name != "" {
					modelSet[name] = struct{}{}
				}
			}
		}
	}
	if tenantID > 0 && DB.Migrator().HasTable(&TenantModel{}) {
		var tms []TenantModel
		if err := DB.Select("model_name").Where("tenant_id = ?", tenantID).Find(&tms).Error; err == nil {
			for _, tm := range tms {
				if name := strings.TrimSpace(tm.ModelName); name != "" {
					modelSet[name] = struct{}{}
				}
			}
		}
	}
	models := make([]string, 0, len(modelSet))
	for name := range modelSet {
		models = append(models, name)
	}
	sort.Strings(models)

	var beneficiaries []TenantSettlementBeneficiary
	if err := DB.Where("status = ?", TenantSettlementBeneficiaryActive).Order("id asc").Find(&beneficiaries).Error; err != nil {
		return nil, err
	}
	return &SettlementRuleOptions{
		Providers:     providers,
		Models:        models,
		Beneficiaries: beneficiaries,
	}, nil
}

func loadRuleVersionDetailsTx(tx *gorm.DB, scopeID int64) (*SettlementRuleVersionDetail, []SettlementRuleVersionDetail, error) {
	var rules []TenantSettlementRule
	if err := tx.Where("scope_id = ?", scopeID).Order("valid_from desc, version desc, id desc").Find(&rules).Error; err != nil {
		return nil, nil, err
	}
	if len(rules) == 0 {
		return nil, []SettlementRuleVersionDetail{}, nil
	}
	ruleIDs := make([]int64, 0, len(rules))
	for _, r := range rules {
		ruleIDs = append(ruleIDs, r.Id)
	}
	var allItems []TenantSettlementRuleItem
	if err := tx.Where("rule_id IN ?", ruleIDs).Order("sort_order asc, id asc").Find(&allItems).Error; err != nil {
		return nil, nil, err
	}
	itemsByRule := make(map[int64][]TenantSettlementRuleItem, len(rules))
	beneficiaryIDSet := make(map[int64]struct{}, len(allItems))
	for _, item := range allItems {
		itemsByRule[item.RuleId] = append(itemsByRule[item.RuleId], item)
		beneficiaryIDSet[item.BeneficiaryId] = struct{}{}
	}
	beneficiaryMap := make(map[int64]TenantSettlementBeneficiary, len(beneficiaryIDSet))
	if len(beneficiaryIDSet) > 0 {
		ids := make([]int64, 0, len(beneficiaryIDSet))
		for id := range beneficiaryIDSet {
			ids = append(ids, id)
		}
		var bs []TenantSettlementBeneficiary
		if err := tx.Where("id IN ?", ids).Find(&bs).Error; err != nil {
			return nil, nil, err
		}
		for _, b := range bs {
			beneficiaryMap[b.Id] = b
		}
	}

	// Consecutive immediate saves within the same second advance the
	// server-assigned valid_from by one second per version to keep intervals
	// non-overlapping. Resolve the current version at the latest active
	// valid_from so save responses and admin reads select it deterministically.
	effectiveAt := time.Now().Unix()
	for _, r := range rules {
		if r.Status == TenantSettlementRuleStatusActive && r.ValidFrom > effectiveAt {
			effectiveAt = r.ValidFrom
		}
	}
	var current *SettlementRuleVersionDetail
	history := make([]SettlementRuleVersionDetail, 0, len(rules))
	for _, r := range rules {
		rItems := itemsByRule[r.Id]
		if rItems == nil {
			rItems = []TenantSettlementRuleItem{}
		}
		bs := make([]TenantSettlementBeneficiary, 0, len(rItems))
		for _, it := range rItems {
			if b, ok := beneficiaryMap[it.BeneficiaryId]; ok {
				bs = append(bs, b)
			}
		}
		detail := SettlementRuleVersionDetail{
			Rule:          r,
			Items:         rItems,
			Beneficiaries: bs,
		}
		history = append(history, detail)
		if current == nil && r.Status == TenantSettlementRuleStatusActive && r.ValidFrom <= effectiveAt && (r.ValidTo == nil || *r.ValidTo > effectiveAt) {
			copyDetail := detail
			current = &copyDetail
		}
	}
	return current, history, nil
}

func ListTenantSettlementRules(tenantID int64) (*TenantSettlementRulesResponse, error) {
	if DB == nil {
		return nil, errors.New("database not initialized")
	}
	var tenant Tenant
	if err := DB.First(&tenant, tenantID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrTenantNotFound
		}
		return nil, err
	}
	options, err := GetSettlementRuleOptions(tenantID)
	if err != nil {
		return nil, err
	}
	providerByID := make(map[int64]SettlementRuleProviderOption, len(options.Providers))
	for _, p := range options.Providers {
		providerByID[p.Id] = p
	}

	var scopes []TenantSettlementScope
	if err := DB.Where("tenant_id = ?", tenantID).Order("specificity desc, id asc").Find(&scopes).Error; err != nil {
		return nil, err
	}

	resp := &TenantSettlementRulesResponse{
		TenantId:       tenantID,
		ExclusiveRules: []ExclusiveSettlementRuleView{},
		Options:        *options,
	}

	for _, sc := range scopes {
		current, history, err := loadRuleVersionDetailsTx(DB, sc.Id)
		if err != nil {
			return nil, err
		}
		if sc.RuleType == TenantSettlementScopeDefault {
			scCopy := sc
			resp.DefaultRule = &DefaultSettlementRuleAdminView{
				Scope:       &scCopy,
				CurrentRule: current,
				History:     history,
			}
			continue
		}
		view := ExclusiveSettlementRuleView{
			Scope:       sc,
			CurrentRule: current,
			History:     history,
		}
		if sc.ProviderTenantId != nil {
			if p, ok := providerByID[*sc.ProviderTenantId]; ok {
				view.ProviderCode = p.Code
				view.ProviderName = p.Name
				view.ProviderType = p.Type
			}
		}
		resp.ExclusiveRules = append(resp.ExclusiveRules, view)
	}
	return resp, nil
}

// PublishExclusiveSettlementRule atomically creates or publishes a new
// immediately-effective version of an exclusive settlement rule for
// (tenantID, modelName?, providerTenantID). ValidFrom is always set by the
// server; previous open versions are closed at validFrom in the same tx.
func PublishExclusiveSettlementRule(tenantID int64, input PublishExclusiveSettlementRuleInput) (*ExclusiveSettlementRuleView, error) {
	if DB == nil {
		return nil, errors.New("database not initialized")
	}
	if tenantID <= 0 || input.ProviderTenantID <= 0 || len(input.Items) == 0 {
		return nil, ErrSettlementRuleInvalid
	}
	modelName := strings.TrimSpace(input.ModelName)
	if len(modelName) > 128 {
		return nil, ErrSettlementRuleInvalid
	}

	totalBps := 0
	seenBeneficiaries := make(map[int64]struct{}, len(input.Items))
	for _, item := range input.Items {
		if item.BeneficiaryID <= 0 || item.RatioBps <= 0 {
			return nil, ErrSettlementRuleInvalid
		}
		if _, dup := seenBeneficiaries[item.BeneficiaryID]; dup {
			return nil, ErrSettlementRuleInvalid
		}
		seenBeneficiaries[item.BeneficiaryID] = struct{}{}
		totalBps += item.RatioBps
	}
	if totalBps != 10000 {
		return nil, ErrSettlementRuleInvalid
	}

	scopeKey, ruleType, specificity := exclusiveSettlementScopeKey(tenantID, modelName, input.ProviderTenantID)

	var result ExclusiveSettlementRuleView
	err := DB.Transaction(func(tx *gorm.DB) error {
		var tenant Tenant
		if err := lockForUpdate(tx).First(&tenant, tenantID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrTenantNotFound
			}
			return err
		}
		var provider Tenant
		if err := tx.Where("id = ? AND status = ?", input.ProviderTenantID, TenantStatusEnabled).First(&provider).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrSettlementRuleProviderInvalid
			}
			return err
		}
		if modelName != "" {
			available, err := settlementRuleModelAvailableTx(tx, tenantID, modelName)
			if err != nil {
				return err
			}
			if !available {
				return ErrSettlementRuleInvalid
			}
		}

		// Validate every beneficiary exists and is active.
		bIDs := make([]int64, 0, len(input.Items))
		for _, it := range input.Items {
			bIDs = append(bIDs, it.BeneficiaryID)
		}
		var beneficiaries []TenantSettlementBeneficiary
		if err := tx.Where("id IN ? AND status = ?", bIDs, TenantSettlementBeneficiaryActive).Find(&beneficiaries).Error; err != nil {
			return err
		}
		if len(beneficiaries) != len(bIDs) {
			return ErrSettlementRuleInvalid
		}

		now := time.Now().Unix()
		var scope TenantSettlementScope
		if input.ScopeID > 0 {
			if err := lockForUpdate(tx).Where("id = ? AND tenant_id = ?", input.ScopeID, tenantID).First(&scope).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return ErrSettlementRuleScopeNotFound
				}
				return err
			}
			if scope.RuleType == TenantSettlementScopeDefault {
				return ErrSettlementRuleInvalid
			}
			scopeProviderID := int64(0)
			if scope.ProviderTenantId != nil {
				scopeProviderID = *scope.ProviderTenantId
			}
			scopeModelName := ""
			if scope.ModelName != nil {
				scopeModelName = strings.TrimSpace(*scope.ModelName)
			}
			if scopeProviderID != input.ProviderTenantID || scopeModelName != modelName {
				return ErrSettlementRuleScopeIdentityLocked
			}
			if scope.Status != TenantSettlementScopeStatusActive {
				if err := tx.Model(&TenantSettlementScope{}).Where("id = ?", scope.Id).Update("status", TenantSettlementScopeStatusActive).Error; err != nil {
					return err
				}
				scope.Status = TenantSettlementScopeStatusActive
			}
		} else {
			findErr := lockForUpdate(tx).Where("scope_key = ?", scopeKey).First(&scope).Error
			if errors.Is(findErr, gorm.ErrRecordNotFound) {
				var modelPtr *string
				if modelName != "" {
					m := modelName
					modelPtr = &m
				}
				pid := input.ProviderTenantID
				scope = TenantSettlementScope{
					TenantId:         tenantID,
					ModelName:        modelPtr,
					ProviderTenantId: &pid,
					RuleType:         ruleType,
					Specificity:      specificity,
					Status:           TenantSettlementScopeStatusActive,
					ScopeKey:         scopeKey,
					CreatedAt:        now,
				}
				if err := tx.Create(&scope).Error; err != nil {
					return err
				}
			} else if findErr != nil {
				return findErr
			} else {
				if scope.RuleType == TenantSettlementScopeDefault {
					return ErrSettlementRuleInvalid
				}
				if scope.Status != TenantSettlementScopeStatusActive {
					if err := tx.Model(&TenantSettlementScope{}).Where("id = ?", scope.Id).Update("status", TenantSettlementScopeStatusActive).Error; err != nil {
						return err
					}
					scope.Status = TenantSettlementScopeStatusActive
				}
			}
		}

		var latest TenantSettlementRule
		nextVersion := int64(1)
		validFrom := now
		latestErr := lockForUpdate(tx).Where("scope_id = ?", scope.Id).Order("valid_from desc, version desc, id desc").First(&latest).Error
		if latestErr == nil {
			nextVersion = latest.Version + 1
			if validFrom <= latest.ValidFrom {
				validFrom = latest.ValidFrom + 1
			}
		} else if !errors.Is(latestErr, gorm.ErrRecordNotFound) {
			return latestErr
		}

		// Close any open active rules at validFrom.
		var openRules []TenantSettlementRule
		if err := lockForUpdate(tx).Where("scope_id = ? AND status = ? AND (valid_to IS NULL OR valid_to > ?)", scope.Id, TenantSettlementRuleStatusActive, validFrom).Find(&openRules).Error; err != nil {
			return err
		}
		for _, open := range openRules {
			if open.ValidFrom >= validFrom {
				return ErrSettlementRuleContinuity
			}
			if err := tx.Model(&TenantSettlementRule{}).Where("id = ?", open.Id).Update("valid_to", validFrom).Error; err != nil {
				return err
			}
		}

		rule := TenantSettlementRule{
			ScopeId:   scope.Id,
			ValidFrom: validFrom,
			ValidTo:   nil,
			Version:   nextVersion,
			Status:    TenantSettlementRuleStatusActive,
			CreatedAt: now,
		}
		if err := tx.Create(&rule).Error; err != nil {
			return err
		}

		for idx, it := range input.Items {
			row := TenantSettlementRuleItem{
				RuleId:        rule.Id,
				BeneficiaryId: it.BeneficiaryID,
				RatioBps:      it.RatioBps,
				SortOrder:     idx,
				CreatedAt:     now,
			}
			if err := tx.Create(&row).Error; err != nil {
				return err
			}
		}

		if err := ValidateSettlementRuleItems(tx, rule.Id, true); err != nil {
			return err
		}

		current, history, err := loadRuleVersionDetailsTx(tx, scope.Id)
		if err != nil {
			return err
		}
		result = ExclusiveSettlementRuleView{
			Scope:        scope,
			ProviderCode: provider.Code,
			ProviderName: provider.Name,
			ProviderType: provider.Type,
			CurrentRule:  current,
			History:      history,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}

// DisableExclusiveSettlementRule atomically closes all active rule versions for
// scopeID and marks the scope disabled. If disabling the scope would leave any
// active external provider model source without valid settlement rule coverage,
// the transaction rolls back and returns *SettlementRuleCoverageError listing
// the affected models.
func DisableExclusiveSettlementRule(tenantID int64, scopeID int64) (*ExclusiveSettlementRuleView, error) {
	if DB == nil {
		return nil, errors.New("database not initialized")
	}
	if tenantID <= 0 || scopeID <= 0 {
		return nil, ErrSettlementRuleScopeNotFound
	}
	hasSourcesTable := DB.Migrator().HasTable(&TenantModelSource{})
	var result ExclusiveSettlementRuleView
	err := DB.Transaction(func(tx *gorm.DB) error {
		var tenant Tenant
		if err := lockForUpdate(tx).First(&tenant, tenantID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrTenantNotFound
			}
			return err
		}
		var scope TenantSettlementScope
		if err := lockForUpdate(tx).Where("id = ? AND tenant_id = ?", scopeID, tenantID).First(&scope).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrSettlementRuleScopeNotFound
			}
			return err
		}
		if scope.RuleType == TenantSettlementScopeDefault {
			return ErrSettlementRuleInvalid
		}

		now := time.Now().Unix()
		if err := tx.Model(&TenantSettlementScope{}).Where("id = ?", scope.Id).Update("status", "disabled").Error; err != nil {
			return err
		}
		scope.Status = "disabled"

		var openRules []TenantSettlementRule
		if err := lockForUpdate(tx).Where("scope_id = ? AND status = ? AND (valid_to IS NULL OR valid_to > ?)", scope.Id, TenantSettlementRuleStatusActive, now).Find(&openRules).Error; err != nil {
			return err
		}
		for _, open := range openRules {
			validTo := now
			if validTo < open.ValidFrom {
				validTo = open.ValidFrom
			}
			if err := tx.Model(&TenantSettlementRule{}).Where("id = ?", open.Id).Updates(map[string]any{
				"valid_to": validTo,
				"status":   "disabled",
			}).Error; err != nil {
				return err
			}
		}

		// Revalidate coverage for every active model source under this tenant/provider.
		if scope.ProviderTenantId != nil && hasSourcesTable {
			var sources []TenantModelSource
			q := tx.Where("tenant_id = ? AND provider_tenant_id = ? AND status = ?", tenantID, *scope.ProviderTenantId, "active")
			if scope.ModelName != nil && strings.TrimSpace(*scope.ModelName) != "" {
				q = q.Where("model_name = ?", strings.TrimSpace(*scope.ModelName))
			}
			if err := q.Find(&sources).Error; err != nil {
				return err
			}
			affected := make([]string, 0)
			for _, src := range sources {
				if bm, selErr := SelectSettlementRuleBookmarkTx(tx, tenantID, src.ModelName, src.ProviderTenantId, now); selErr != nil || bm == nil {
					affected = append(affected, src.ModelName)
				}
			}
			if len(affected) > 0 {
				sort.Strings(affected)
				return &SettlementRuleCoverageError{AffectedModels: affected}
			}
		}

		current, history, err := loadRuleVersionDetailsTx(tx, scope.Id)
		if err != nil {
			return err
		}
		result = ExclusiveSettlementRuleView{
			Scope:       scope,
			CurrentRule: current,
			History:     history,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}
