package model

import (
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const (
	TenantModelStatusListed   = "listed"
	TenantModelStatusHidden   = "hidden"
	TenantModelStatusDelisted = "delisted"

	TenantModelSourceActive   = "active"
	TenantModelSourceDisabled = "disabled"

	ModelAccessReasonNotListed         = "model_not_listed"
	ModelAccessReasonModelNotAvailable = "model_not_available"
	ModelAccessReasonNoSource          = "model_no_authorized_source"
	ModelAccessReasonNoChannel         = "model_no_available_channel"
	ModelAccessReasonPublicDisabled    = "model_public_disabled"
)

var (
	ErrTenantModelInvalid         = errors.New("tenant model configuration is invalid")
	ErrTenantModelRootLocked      = errors.New("tenant model is locked by root")
	ErrTenantModelSourceInvalid   = errors.New("tenant model source is invalid")
	ErrTenantModelRuleNotCovered  = errors.New("settlement rule does not cover the provider")
	ErrTenantModelVersionConflict = errors.New("tenant model was updated concurrently")
	ErrChannelProviderInvalid     = errors.New("channel provider tenant is invalid")
	ErrChannelSingleEnabled       = errors.New("compute center already has an enabled channel")
	ErrChannelInFlight            = errors.New("channel still has in-flight requests or tasks")
	ErrChannelHardDeleteDisabled  = errors.New("channel must be disabled before hard delete")
)

type TenantModel struct {
	Id           int64  `json:"id" gorm:"primaryKey"`
	TenantId     int64  `json:"tenant_id" gorm:"not null;uniqueIndex:ux_tenant_model,priority:1"`
	ModelName    string `json:"model_name" gorm:"type:varchar(128);not null;uniqueIndex:ux_tenant_model,priority:2"`
	Status       string `json:"status" gorm:"type:varchar(16);not null"`
	RootLocked   bool   `json:"root_locked" gorm:"not null;default:false"`
	StatusReason string `json:"status_reason" gorm:"type:text"`
	SortOrder    int    `json:"sort_order" gorm:"not null;default:0"`
	DisplayText  string `json:"display_text" gorm:"type:text"`
	SourcePolicy string `json:"source_policy" gorm:"type:varchar(32)"`
	Version      int64  `json:"version" gorm:"not null;default:1"`
	CreatedAt    int64  `json:"created_at" gorm:"autoCreateTime;column:created_at"`
	UpdatedAt    int64  `json:"updated_at" gorm:"autoUpdateTime;column:updated_at"`
}

func (TenantModel) TableName() string { return "tenant_models" }

type TenantModelSource struct {
	Id                   int64  `json:"id" gorm:"primaryKey"`
	TenantId             int64  `json:"tenant_id" gorm:"not null;uniqueIndex:ux_tenant_model_source,priority:1"`
	ModelName            string `json:"model_name" gorm:"type:varchar(128);not null;uniqueIndex:ux_tenant_model_source,priority:2"`
	ProviderTenantId     int64  `json:"provider_tenant_id" gorm:"not null;uniqueIndex:ux_tenant_model_source,priority:3"`
	Status               string `json:"status" gorm:"type:varchar(16);not null"`
	PlatformAutoDispatch bool   `json:"platform_auto_dispatch" gorm:"not null;default:false"`
	AcceptConfirmRef     string `json:"accept_confirm_ref" gorm:"type:varchar(256)"`
	ConfirmBy            int    `json:"confirm_by"`
	ConfirmedAt          *int64 `json:"confirmed_at"`
	CreatedAt            int64  `json:"created_at" gorm:"autoCreateTime;column:created_at"`
	UpdatedAt            int64  `json:"updated_at" gorm:"autoUpdateTime;column:updated_at"`
}

func (TenantModelSource) TableName() string { return "tenant_model_sources" }

// TenantModelPricing is reserved for stage 06; the table is created now so
// access-decision version fences can carry a pricing version later.
type TenantModelPricing struct {
	Id            int64  `json:"id" gorm:"primaryKey"`
	TenantId      int64  `json:"tenant_id" gorm:"not null;uniqueIndex:ux_tenant_model_pricing,priority:1"`
	ModelName     string `json:"model_name" gorm:"type:varchar(128);not null;uniqueIndex:ux_tenant_model_pricing,priority:2"`
	Version       int64  `json:"version" gorm:"not null;default:1"`
	PriceSnapshot string `json:"price_snapshot" gorm:"type:text"`
	PublishedAt   *int64 `json:"published_at"`
	CreatedAt     int64  `json:"created_at" gorm:"autoCreateTime;column:created_at"`
	UpdatedAt     int64  `json:"updated_at" gorm:"autoUpdateTime;column:updated_at"`
}

func (TenantModelPricing) TableName() string { return "tenant_model_pricing" }

type ModelAccessDecision struct {
	Allowed           bool    `json:"allowed"`
	Displayable       bool    `json:"displayable"`
	Reason            string  `json:"reason"`
	Status            string  `json:"status"`
	RootLocked        bool    `json:"root_locked"`
	StatusVersion     int64   `json:"status_version"`
	PricingVersion    int64   `json:"pricing_version"`
	ProviderTenantIds []int64 `json:"provider_tenant_ids"`
}

func IsValidTenantModelStatus(status string) bool {
	return status == TenantModelStatusListed || status == TenantModelStatusHidden || status == TenantModelStatusDelisted
}

func normalizeTenantModelStatus(status string) string {
	status = strings.TrimSpace(strings.ToLower(status))
	if status == "" {
		return TenantModelStatusListed
	}
	return status
}

// GetGlobalModelMeta returns the public model metadata row for a model name.
func GetGlobalModelMeta(modelName string) (*Model, error) {
	var meta Model
	if err := DB.Where("model_name = ?", modelName).First(&meta).Error; err != nil {
		return nil, err
	}
	return &meta, nil
}

func getGlobalModelMetaTx(tx *gorm.DB, modelName string) (*Model, error) {
	var meta Model
	if err := tx.Where("model_name = ?", modelName).First(&meta).Error; err != nil {
		return nil, err
	}
	return &meta, nil
}

func GetTenantModel(tenantID int64, modelName string) (*TenantModel, error) {
	var tm TenantModel
	if err := DB.Where("tenant_id = ? AND model_name = ?", tenantID, modelName).First(&tm).Error; err != nil {
		return nil, err
	}
	return &tm, nil
}

func ListTenantModels(tenantID int64) ([]TenantModel, error) {
	var rows []TenantModel
	err := DB.Where("tenant_id = ?", tenantID).Order("sort_order ASC, model_name ASC").Find(&rows).Error
	return rows, err
}

func ListTenantModelSources(tenantID int64, modelName string) ([]TenantModelSource, error) {
	var rows []TenantModelSource
	query := DB.Where("tenant_id = ?", tenantID)
	if modelName != "" {
		query = query.Where("model_name = ?", modelName)
	}
	err := query.Order("id ASC").Find(&rows).Error
	return rows, err
}

// scopeHasValidRuleTx reports whether an active settlement scope has a valid
// rule covering now.
func scopeHasValidRuleTx(tx *gorm.DB, scopeID int64, now int64) (bool, error) {
	var count int64
	err := tx.Model(&TenantSettlementRule{}).
		Where("scope_id = ? AND status = ? AND valid_from <= ? AND (valid_to IS NULL OR valid_to > ?)", scopeID, "active", now, now).
		Count(&count).Error
	if err != nil {
		return false, err
	}
	if count == 0 {
		return false, nil
	}
	var validItems int64
	err = tx.Table("tenant_settlement_rule_items AS i").
		Joins("JOIN tenant_settlement_beneficiaries AS b ON b.id = i.beneficiary_id").
		Joins("JOIN tenant_settlement_rules AS r ON r.id = i.rule_id").
		Where("r.scope_id = ? AND r.status = ? AND r.valid_from <= ? AND (r.valid_to IS NULL OR r.valid_to > ?) AND b.status = ?", scopeID, "active", now, now, "active").
		Count(&validItems).Error
	return validItems > 0, err
}

// settlementRuleCoversProviderTx verifies that the tenant has an active rule
// covering the model and provider. A provider other than the tenant itself
// requires a scope explicitly naming that provider; a tenant's default rule
// must never silently cover an external compute center.
func settlementRuleCoversProviderTx(tx *gorm.DB, tenantID int64, modelName string, providerTenantID int64) (bool, error) {
	now := time.Now().Unix()
	var scopes []TenantSettlementScope
	if err := tx.Where("tenant_id = ? AND status = ?", tenantID, "active").Find(&scopes).Error; err != nil {
		return false, err
	}
	requireSpecificProvider := providerTenantID != tenantID
	for _, scope := range scopes {
		if scope.ModelName != nil && *scope.ModelName != modelName {
			continue
		}
		if requireSpecificProvider {
			if scope.ProviderTenantId == nil || *scope.ProviderTenantId != providerTenantID {
				continue
			}
		} else if scope.ProviderTenantId != nil && *scope.ProviderTenantId != providerTenantID {
			continue
		}
		ok, err := scopeHasValidRuleTx(tx, scope.Id, now)
		if err != nil {
			return false, err
		}
		if ok {
			return true, nil
		}
	}
	return false, nil
}

// CheckSettlementRuleCoverage verifies provider settlement coverage for a
// tenant model source.
func CheckSettlementRuleCoverage(tenantID int64, modelName string, providerTenantID int64) (bool, error) {
	return settlementRuleCoversProviderTx(DB, tenantID, modelName, providerTenantID)
}

// computeCenterSourceTenantId returns the implicit provider tenant for a
// compute center: itself.
func tenantImplicitSources(tx *gorm.DB, tenantID int64, modelName string) ([]int64, error) {
	tenant, err := GetTenantById(tenantID)
	if err != nil {
		return nil, err
	}
	switch tenant.Type {
	case TenantTypeComputeCenter:
		return []int64{tenantID}, nil
	case TenantTypePlatform:
		ids := []int64{tenantID}
		var rows []TenantModelSource
		if err := tx.Where("tenant_id = ? AND model_name = ? AND status = ? AND platform_auto_dispatch = ?", tenantID, modelName, TenantModelSourceActive, true).Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, row := range rows {
			if row.ProviderTenantId != tenantID {
				ids = append(ids, row.ProviderTenantId)
			}
		}
		return uniqueInt64s(ids), nil
	default:
		var rows []TenantModelSource
		if err := tx.Where("tenant_id = ? AND model_name = ? AND status = ?", tenantID, modelName, TenantModelSourceActive).Find(&rows).Error; err != nil {
			return nil, err
		}
		ids := make([]int64, 0, len(rows))
		for _, row := range rows {
			ids = append(ids, row.ProviderTenantId)
		}
		return uniqueInt64s(ids), nil
	}
}

func uniqueInt64s(values []int64) []int64 {
	seen := make(map[int64]struct{}, len(values))
	out := make([]int64, 0, len(values))
	for _, v := range values {
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func tenantHasAvailableChannelTx(tx *gorm.DB, tenantID int64, modelName string, providers []int64) (bool, error) {
	if len(providers) == 0 {
		return false, nil
	}
	var count int64
	query := tx.Table("abilities").
		Joins("JOIN channels ON channels.id = abilities.channel_id").
		Where("abilities.model = ? AND abilities.enabled = ? AND channels.status = ? AND channels.provider_tenant_id IN ?", modelName, true, common.ChannelStatusEnabled, providers)
	if err := query.Distinct("channels.id").Count(&count).Error; err != nil {
		return false, err
	}
	if count > 0 {
		return true, nil
	}
	// Channels may be registered before abilities are rebuilt; fall back to the
	// channel's model list.
	var channels []Channel
	if err := tx.Where("status = ? AND provider_tenant_id IN ?", common.ChannelStatusEnabled, providers).Find(&channels).Error; err != nil {
		return false, err
	}
	for _, ch := range channels {
		for _, m := range ch.GetModels() {
			if m == modelName {
				return true, nil
			}
		}
	}
	return false, nil
}

// ResolveModelAccess is the unified access decision fence. Displayable
// controls discovery (listed only); Allowed controls new calls (listed or
// hidden). delisted blocks new calls regardless of caches, pins or affinity.
func ResolveModelAccess(tenantID int64, modelName string) (*ModelAccessDecision, error) {
	return resolveModelAccessWithDB(DB, tenantID, modelName)
}

func resolveModelAccessWithDB(db *gorm.DB, tenantID int64, modelName string) (*ModelAccessDecision, error) {
	decision := &ModelAccessDecision{
		Status: TenantModelStatusDelisted,
		Reason: ModelAccessReasonNotListed,
	}
	if tenantID <= 0 || strings.TrimSpace(modelName) == "" {
		return decision, nil
	}
	tenant, err := GetTenantById(tenantID)
	if err != nil {
		return decision, err
	}
	var tm TenantModel
	tmErr := db.Where("tenant_id = ? AND model_name = ?", tenantID, modelName).First(&tm).Error
	if tmErr != nil && !errors.Is(tmErr, gorm.ErrRecordNotFound) {
		return decision, tmErr
	}
	hasRow := tmErr == nil
	if hasRow {
		decision.Status = tm.Status
		decision.RootLocked = tm.RootLocked
		decision.StatusVersion = tm.Version
	} else if tenant.Type == TenantTypeDistributor {
		// Distributors must explicitly list models they resell.
		decision.Status = TenantModelStatusDelisted
		decision.Reason = ModelAccessReasonNotListed
	} else {
		// Platform and compute centers default to listed when an eligible
		// public model exists; an explicit row can hide or delist it.
		decision.Status = TenantModelStatusListed
	}
	var pricing TenantModelPricing
	if err := db.Where("tenant_id = ? AND model_name = ?", tenantID, modelName).First(&pricing).Error; err == nil {
		decision.PricingVersion = pricing.Version
	}

	meta, metaErr := getGlobalModelMetaTx(db, modelName)
	if metaErr != nil && !errors.Is(metaErr, gorm.ErrRecordNotFound) {
		return decision, metaErr
	}
	if metaErr != nil || meta.Status == 0 {
		decision.Status = TenantModelStatusDelisted
		decision.Reason = ModelAccessReasonPublicDisabled
		return decision, nil
	}

	providers, err := tenantImplicitSources(db, tenantID, modelName)
	if err != nil {
		return decision, err
	}
	decision.ProviderTenantIds = providers
	if len(providers) == 0 {
		decision.Status = TenantModelStatusDelisted
		decision.Reason = ModelAccessReasonNoSource
		return decision, nil
	}
	// Rule coverage gate: no listing/call without settlement coverage for at
	// least one authorized provider.
	covered := false
	for _, providerID := range providers {
		ok, ruleErr := settlementRuleCoversProviderTx(db, tenantID, modelName, providerID)
		if ruleErr != nil {
			return decision, ruleErr
		}
		if ok {
			covered = true
			break
		}
	}
	if !covered {
		decision.Status = TenantModelStatusDelisted
		decision.Reason = ErrTenantModelRuleNotCovered.Error()
		return decision, nil
	}
	available, err := tenantHasAvailableChannelTx(db, tenantID, modelName, providers)
	if err != nil {
		return decision, err
	}
	if !available {
		decision.Status = TenantModelStatusDelisted
		decision.Reason = ModelAccessReasonNoChannel
		return decision, nil
	}
	if decision.Status == TenantModelStatusDelisted {
		decision.Reason = ModelAccessReasonModelNotAvailable
		return decision, nil
	}
	decision.Allowed = decision.Status == TenantModelStatusListed || decision.Status == TenantModelStatusHidden
	decision.Displayable = decision.Status == TenantModelStatusListed
	if decision.Allowed {
		decision.Reason = ""
	} else {
		decision.Reason = ModelAccessReasonModelNotAvailable
	}
	return decision, nil
}

// TenantModelInput is the administrative update payload for one tenant model.
type TenantModelInput struct {
	Status       string `json:"status"`
	StatusReason string `json:"status_reason"`
	SortOrder    int    `json:"sort_order"`
	DisplayText  string `json:"display_text"`
	SourcePolicy string `json:"source_policy"`
	Version      *int64 `json:"version"`
	RootLocked   *bool  `json:"root_locked"`
}

func UpsertTenantModel(tenantID int64, modelName string, input TenantModelInput, rootOperator bool) (*TenantModel, error) {
	if tenantID <= 0 || strings.TrimSpace(modelName) == "" {
		return nil, ErrTenantModelInvalid
	}
	status := normalizeTenantModelStatus(input.Status)
	if !IsValidTenantModelStatus(status) {
		return nil, ErrTenantModelInvalid
	}
	var result *TenantModel
	err := DB.Transaction(func(tx *gorm.DB) error {
		tenant, err := GetTenantById(tenantID)
		if err != nil {
			return err
		}
		var existing TenantModel
		findErr := lockForUpdate(tx).Where("tenant_id = ? AND model_name = ?", tenantID, modelName).First(&existing).Error
		if findErr != nil && !errors.Is(findErr, gorm.ErrRecordNotFound) {
			return findErr
		}
		if findErr == nil {
			if existing.RootLocked && !rootOperator {
				return ErrTenantModelRootLocked
			}
			if input.Version != nil && *input.Version != existing.Version {
				return ErrTenantModelVersionConflict
			}
			updates := map[string]any{
				"status":        status,
				"status_reason": input.StatusReason,
				"sort_order":    input.SortOrder,
				"display_text":  input.DisplayText,
				"source_policy": input.SourcePolicy,
				"version":       gorm.Expr("version + 1"),
				"updated_at":    time.Now().Unix(),
			}
			if rootOperator && input.RootLocked != nil {
				updates["root_locked"] = *input.RootLocked
			}
			if err := tx.Model(&TenantModel{}).Where("id = ?", existing.Id).Updates(updates).Error; err != nil {
				return err
			}
			if err := tx.First(&existing, existing.Id).Error; err != nil {
				return err
			}
			result = &existing
			return nil
		}
		if !rootOperator && tenant.Type != TenantTypeComputeCenter && tenant.Type != TenantTypeDistributor {
			return ErrTenantModelInvalid
		}
		// Rule coverage gate: enabling/listing requires settlement coverage.
		if status == TenantModelStatusListed || status == TenantModelStatusHidden {
			if _, err := getGlobalModelMetaTx(tx, modelName); err != nil {
				return ErrTenantModelInvalid
			}
			providers, err := tenantImplicitSources(tx, tenantID, modelName)
			if err != nil {
				return err
			}
			if len(providers) == 0 {
				return ErrTenantModelRuleNotCovered
			}
			covered := false
			for _, providerID := range providers {
				ok, ruleErr := settlementRuleCoversProviderTx(tx, tenantID, modelName, providerID)
				if ruleErr != nil {
					return ruleErr
				}
				if ok {
					covered = true
					break
				}
			}
			if !covered {
				return ErrTenantModelRuleNotCovered
			}
		}
		locked := rootOperator && input.RootLocked != nil && *input.RootLocked
		row := &TenantModel{
			TenantId:     tenantID,
			ModelName:    modelName,
			Status:       status,
			RootLocked:   locked,
			StatusReason: input.StatusReason,
			SortOrder:    input.SortOrder,
			DisplayText:  input.DisplayText,
			SourcePolicy: input.SourcePolicy,
			Version:      1,
			CreatedAt:    time.Now().Unix(),
			UpdatedAt:    time.Now().Unix(),
		}
		if err := tx.Create(row).Error; err != nil {
			return err
		}
		result = row
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// UpsertTenantModelSource adds or updates an authorized source for a tenant
// model. Platform auto-dispatch is only allowed for the platform tenant and
// requires an explicit confirmation reference.
type TenantModelSourceInput struct {
	Status               string `json:"status"`
	PlatformAutoDispatch bool   `json:"platform_auto_dispatch"`
	AcceptConfirmRef     string `json:"accept_confirm_ref"`
	ConfirmBy            int    `json:"confirm_by"`
}

func UpsertTenantModelSource(tenantID int64, modelName string, providerTenantID int64, input TenantModelSourceInput) (*TenantModelSource, error) {
	if tenantID <= 0 || providerTenantID <= 0 || strings.TrimSpace(modelName) == "" {
		return nil, ErrTenantModelSourceInvalid
	}
	tenant, err := GetTenantById(tenantID)
	if err != nil {
		return nil, err
	}
	provider, err := GetTenantById(providerTenantID)
	if err != nil || provider.Status != TenantStatusEnabled {
		return nil, ErrTenantModelSourceInvalid
	}
	if tenant.Type == TenantTypeComputeCenter && providerTenantID != tenantID {
		return nil, ErrTenantModelSourceInvalid
	}
	status := strings.TrimSpace(strings.ToLower(input.Status))
	if status == "" {
		status = TenantModelSourceActive
	}
	if status != TenantModelSourceActive && status != TenantModelSourceDisabled {
		return nil, ErrTenantModelSourceInvalid
	}
	if input.PlatformAutoDispatch {
		if tenant.Type != TenantTypePlatform {
			return nil, ErrTenantModelSourceInvalid
		}
		if strings.TrimSpace(input.AcceptConfirmRef) == "" && providerTenantID != tenantID {
			return nil, ErrTenantModelSourceInvalid
		}
	}
	if status == TenantModelSourceActive {
		covered, err := settlementRuleCoversProviderTx(DB, tenantID, modelName, providerTenantID)
		if err != nil {
			return nil, err
		}
		if !covered {
			return nil, ErrTenantModelRuleNotCovered
		}
	}
	var result TenantModelSource
	err = DB.Transaction(func(tx *gorm.DB) error {
		var existing TenantModelSource
		findErr := lockForUpdate(tx).Where("tenant_id = ? AND model_name = ? AND provider_tenant_id = ?", tenantID, modelName, providerTenantID).First(&existing).Error
		now := time.Now().Unix()
		if findErr == nil {
			updates := map[string]any{
				"status":                 status,
				"platform_auto_dispatch": input.PlatformAutoDispatch,
				"accept_confirm_ref":     input.AcceptConfirmRef,
				"confirm_by":             input.ConfirmBy,
				"updated_at":             now,
			}
			if input.PlatformAutoDispatch && input.AcceptConfirmRef != "" {
				updates["confirmed_at"] = now
			}
			if err := tx.Model(&TenantModelSource{}).Where("id = ?", existing.Id).Updates(updates).Error; err != nil {
				return err
			}
			return tx.First(&result, existing.Id).Error
		}
		if !errors.Is(findErr, gorm.ErrRecordNotFound) {
			return findErr
		}
		row := &TenantModelSource{
			TenantId:             tenantID,
			ModelName:            modelName,
			ProviderTenantId:     providerTenantID,
			Status:               status,
			PlatformAutoDispatch: input.PlatformAutoDispatch,
			AcceptConfirmRef:     input.AcceptConfirmRef,
			ConfirmBy:            input.ConfirmBy,
			CreatedAt:            now,
			UpdatedAt:            now,
		}
		if input.PlatformAutoDispatch && input.AcceptConfirmRef != "" {
			row.ConfirmedAt = &now
		}
		if err := tx.Create(row).Error; err != nil {
			return err
		}
		result = *row
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}

// AllowedProviderTenantIdsForModel returns the provider tenants a tenant may
// route a model through. An empty result means no authorized source.
func AllowedProviderTenantIdsForModel(tenantID int64, modelName string) ([]int64, error) {
	return tenantImplicitSources(DB, tenantID, modelName)
}

// ListDiscoverableModelsForTenant returns model names that are displayable
// (listed) for the tenant and available in the supplied groups. When group is
// empty, all groups are considered.
func ListDiscoverableModelsForTenant(tenantID int64, groups []string) ([]string, error) {
	tenant, err := GetTenantById(tenantID)
	if err != nil {
		return nil, err
	}
	if tenant.Status != TenantStatusEnabled {
		return []string{}, nil
	}
	var names []string
	if len(groups) > 0 {
		if err := DB.Table("abilities").Where("`group` IN ? AND enabled = ?", groups, true).Distinct("model").Pluck("model", &names).Error; err != nil {
			// Backticks are MySQL-only; retry portable.
			names = nil
			if err2 := DB.Table("abilities").Where("abilities.group IN ? AND enabled = ?", groups, true).Distinct("model").Pluck("model", &names).Error; err2 != nil {
				return nil, err2
			}
		}
	} else {
		if err := DB.Table("abilities").Where("enabled = ?", true).Distinct("model").Pluck("model", &names).Error; err != nil {
			return nil, err
		}
	}
	var rows []TenantModel
	if err := DB.Where("tenant_id = ?", tenantID).Find(&rows).Error; err != nil {
		return nil, err
	}
	rowByModel := make(map[string]TenantModel, len(rows))
	for _, row := range rows {
		rowByModel[row.ModelName] = row
	}
	out := make([]string, 0, len(names))
	for _, name := range names {
		if row, ok := rowByModel[name]; ok {
			if row.Status != TenantModelStatusListed {
				continue
			}
		} else if tenant.Type == TenantTypeDistributor {
			continue
		}
		decision, err := resolveModelAccessWithDB(DB, tenantID, name)
		if err != nil {
			continue
		}
		if decision.Displayable {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out, nil
}

// EnsureChannelProviderTenant fills a channel's provider tenant on creation.
// Existing rows with 0 are never backfilled; access decisions reject them.
func EnsureChannelProviderTenant(ch *Channel) error {
	if ch == nil {
		return ErrChannelProviderInvalid
	}
	if ch.ProviderTenantId == 0 {
		platformID := ResolvePlatformTenantId()
		if platformID <= 0 {
			platformID = resolvePlatformTenantIdWithTx(DB)
		}
		if platformID <= 0 {
			return ErrChannelProviderInvalid
		}
		ch.ProviderTenantId = platformID
	}
	if ch.ProviderTenantId <= 0 {
		return ErrChannelProviderInvalid
	}
	tenant, err := GetTenantById(ch.ProviderTenantId)
	if err != nil || tenant.DeletedAt.Valid {
		return ErrChannelProviderInvalid
	}
	return nil
}

// ValidateChannelProviderAndSingleEnabled enforces the compute-center single
// enabled channel rule using a tenant row lock to serialize cluster nodes.
func ValidateChannelProviderAndSingleEnabled(tx *gorm.DB, ch *Channel) error {
	if ch == nil {
		return ErrChannelProviderInvalid
	}
	if ch.ProviderTenantId <= 0 {
		return ErrChannelProviderInvalid
	}
	var tenant Tenant
	if err := lockForUpdate(tx).First(&tenant, ch.ProviderTenantId).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrChannelProviderInvalid
		}
		return err
	}
	if tenant.Type != TenantTypeComputeCenter {
		return nil
	}
	if ch.Status != common.ChannelStatusEnabled {
		return nil
	}
	var count int64
	query := tx.Model(&Channel{}).Where("provider_tenant_id = ? AND status = ?", ch.ProviderTenantId, common.ChannelStatusEnabled)
	if ch.Id > 0 {
		query = query.Where("id <> ?", ch.Id)
	}
	if err := query.Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return ErrChannelSingleEnabled
	}
	return nil
}

func channelInFlightCountTx(tx *gorm.DB, channelID int) (int64, error) {
	var count int64
	if err := tx.Model(&Task{}).Where("channel_id = ? AND status IN ?", channelID, []TaskStatus{TaskStatusNotStart, TaskStatusQueued, TaskStatusSubmitted, TaskStatusInProgress}).Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

// GuardChannelHardDelete verifies a channel is disabled and has no in-flight
// tasks before a Root hard delete.
func GuardChannelHardDelete(channelID int) (*Channel, error) {
	var ch Channel
	if err := DB.First(&ch, channelID).Error; err != nil {
		return nil, err
	}
	if ch.Status == common.ChannelStatusEnabled {
		return &ch, ErrChannelHardDeleteDisabled
	}
	count, err := channelInFlightCountTx(DB, channelID)
	if err != nil {
		return &ch, err
	}
	if count > 0 {
		return &ch, ErrChannelInFlight
	}
	return &ch, nil
}

// HardDeleteChannel removes a disabled channel with no in-flight work while
// leaving historical logs untouched (they keep snapshot columns).
func HardDeleteChannel(channelID int) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		var ch Channel
		if err := lockForUpdate(tx).First(&ch, channelID).Error; err != nil {
			return err
		}
		if ch.Status == common.ChannelStatusEnabled {
			return ErrChannelHardDeleteDisabled
		}
		count, err := channelInFlightCountTx(tx, channelID)
		if err != nil {
			return err
		}
		if count > 0 {
			return ErrChannelInFlight
		}
		if err := tx.Where("channel_id = ?", channelID).Delete(&Ability{}).Error; err != nil {
			return err
		}
		return tx.Delete(&Channel{}, channelID).Error
	})
}
