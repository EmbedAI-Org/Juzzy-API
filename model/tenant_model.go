package model

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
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
	ErrTenantModelInvalid             = errors.New("tenant model configuration is invalid")
	ErrTenantUnifiedSalePriceRequired = errors.New("distributor model providers have different inherited prices; configure a tenant unified price or restrict sources")
	ErrTenantModelNotFound            = errors.New("tenant model not found")
	ErrTenantModelRootLocked          = errors.New("tenant model is locked by root")
	ErrTenantModelSourceInvalid       = errors.New("tenant model source is invalid")
	ErrTenantModelRuleNotCovered      = errors.New("settlement rule does not cover the provider")
	ErrTenantModelVersionConflict     = errors.New("tenant model was updated concurrently")
	ErrChannelProviderInvalid         = errors.New("channel provider tenant is invalid")
	ErrChannelSingleEnabled           = errors.New("compute center already has an enabled channel")
	ErrChannelInFlight                = errors.New("channel still has in-flight requests or tasks")
	ErrChannelHardDeleteDisabled      = errors.New("channel must be disabled before hard delete")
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

// TenantModelPricing stores the selling tenant's CNY price configuration,
// its published snapshot and the token price constraint version it was
// validated against.
type TenantModelPricing struct {
	Id                int64  `json:"id" gorm:"primaryKey"`
	TenantId          int64  `json:"tenant_id" gorm:"not null;uniqueIndex:ux_tenant_model_price,priority:1"`
	ModelName         string `json:"model_name" gorm:"type:varchar(128);not null;uniqueIndex:ux_tenant_model_price,priority:2"`
	PriceConfig       string `json:"price_config" gorm:"type:text"`
	PriceSnapshot     string `json:"price_snapshot" gorm:"type:text"`
	ConstraintVersion string `json:"constraint_version" gorm:"type:varchar(64)"`
	Version           int64  `json:"version" gorm:"not null;default:1"`
	PublishedAt       *int64 `json:"published_at"`
	CreatedAt         int64  `json:"created_at" gorm:"autoCreateTime;column:created_at"`
	UpdatedAt         int64  `json:"updated_at" gorm:"autoUpdateTime;column:updated_at"`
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

func getTenantByIdTx(tx *gorm.DB, id int64) (*Tenant, error) {
	if id <= 0 {
		return nil, ErrDomainNotFound
	}
	var tenant Tenant
	if err := tx.First(&tenant, id).Error; err != nil {
		return nil, err
	}
	return &tenant, nil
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
// tenantImplicitSources returns the providers a tenant may route to without an
// explicit X-Compute-Center selection: the platform itself plus centers with
// platform_auto_dispatch enabled for the platform, itself for a compute
// center, and every active source for a distributor.
func tenantImplicitSources(tx *gorm.DB, tenantID int64, modelName string) ([]int64, error) {
	tenant, err := getTenantByIdTx(tx, tenantID)
	if err != nil {
		return nil, err
	}
	return tenantSourcesTx(tx, tenant, modelName, tenant.Type == TenantTypePlatform)
}

// tenantAuthorizedSources returns every provider a tenant is authorized to use
// for a model, including platform sources that are only selectable through an
// explicit X-Compute-Center request.
func tenantAuthorizedSources(tx *gorm.DB, tenantID int64, modelName string) ([]int64, error) {
	tenant, err := getTenantByIdTx(tx, tenantID)
	if err != nil {
		return nil, err
	}
	return tenantSourcesTx(tx, tenant, modelName, false)
}

func tenantSourcesTx(tx *gorm.DB, tenant *Tenant, modelName string, autoDispatchOnly bool) ([]int64, error) {
	switch tenant.Type {
	case TenantTypeComputeCenter:
		return []int64{tenant.Id}, nil
	case TenantTypePlatform:
		ids := []int64{tenant.Id}
		query := tx.Where("tenant_id = ? AND model_name = ? AND status = ?", tenant.Id, modelName, TenantModelSourceActive)
		if autoDispatchOnly {
			query = query.Where("platform_auto_dispatch = ?", true)
		}
		var rows []TenantModelSource
		if err := query.Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, row := range rows {
			if row.ProviderTenantId != tenant.Id {
				ids = append(ids, row.ProviderTenantId)
			}
		}
		return filterActiveProviderSources(tx, ids, tenant.Id)
	default:
		var rows []TenantModelSource
		if err := tx.Where("tenant_id = ? AND model_name = ? AND status = ?", tenant.Id, modelName, TenantModelSourceActive).Find(&rows).Error; err != nil {
			return nil, err
		}
		ids := make([]int64, 0, len(rows))
		for _, row := range rows {
			ids = append(ids, row.ProviderTenantId)
		}
		return filterActiveProviderSources(tx, ids, tenant.Id)
	}
}

// filterActiveProviderSources drops external provider tenants that were soft
// deleted, disabled, or are no longer compute centers. A tenant may still
// reference itself so platform self-supply remains available.
func filterActiveProviderSources(tx *gorm.DB, ids []int64, selfID int64) ([]int64, error) {
	ids = uniqueInt64s(ids)
	external := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id != selfID {
			external = append(external, id)
		}
	}
	if len(external) == 0 {
		return ids, nil
	}
	var tenants []Tenant
	if err := tx.Where("id IN ?", external).Find(&tenants).Error; err != nil {
		return nil, err
	}
	active := make(map[int64]struct{}, len(tenants))
	for _, t := range tenants {
		if t.Type == TenantTypeComputeCenter && t.Status == TenantStatusEnabled {
			active[t.Id] = struct{}{}
		}
	}
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id == selfID {
			out = append(out, id)
			continue
		}
		if _, ok := active[id]; ok {
			out = append(out, id)
		}
	}
	return out, nil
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
	tenant, err := getTenantByIdTx(db, tenantID)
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

	authorizedProviders, err := tenantAuthorizedSources(db, tenantID, modelName)
	if err != nil {
		return decision, err
	}
	if len(authorizedProviders) == 0 {
		decision.Status = TenantModelStatusDelisted
		decision.Reason = ModelAccessReasonNoSource
		return decision, nil
	}
	// Rule coverage gate: providers without a settlement rule naming the
	// actual supplying center are excluded from auto dispatch and explicit pin
	// routing; no listing/call is possible without at least one covered
	// provider.
	coveredAuthorized := make([]int64, 0, len(authorizedProviders))
	for _, providerID := range authorizedProviders {
		ok, ruleErr := settlementRuleCoversProviderTx(db, tenantID, modelName, providerID)
		if ruleErr != nil {
			return decision, ruleErr
		}
		if ok {
			coveredAuthorized = append(coveredAuthorized, providerID)
		}
	}
	if len(coveredAuthorized) == 0 {
		decision.Status = TenantModelStatusDelisted
		decision.Reason = ErrTenantModelRuleNotCovered.Error()
		return decision, nil
	}
	available, err := tenantHasAvailableChannelTx(db, tenantID, modelName, coveredAuthorized)
	if err != nil {
		return decision, err
	}
	if !available {
		decision.Status = TenantModelStatusDelisted
		decision.Reason = ModelAccessReasonNoChannel
		return decision, nil
	}
	// ProviderTenantIds is the default routing allowlist (auto dispatch only
	// for the platform); explicit X-Compute-Center requests are checked
	// separately by CheckRequestedProviderAccess.
	routingProviders, err := tenantImplicitSources(db, tenantID, modelName)
	if err != nil {
		return decision, err
	}
	coveredRouting := make([]int64, 0, len(routingProviders))
	for _, providerID := range routingProviders {
		ok, ruleErr := settlementRuleCoversProviderTx(db, tenantID, modelName, providerID)
		if ruleErr != nil {
			return decision, ruleErr
		}
		if ok {
			coveredRouting = append(coveredRouting, providerID)
		}
	}
	decision.ProviderTenantIds = coveredRouting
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

// CheckRequestedProviderAccess validates an explicit X-Compute-Center choice.
// Only the platform main site may pin a provider, and the requested compute
// center must be an active authorized source for that model with a settlement
// rule naming the actual center (an auto-dispatch flag is not required).
func CheckRequestedProviderAccess(tenantID int64, modelName string, providerTenantID int64) (bool, string, error) {
	if tenantID <= 0 || providerTenantID <= 0 {
		return false, "invalid requested provider", nil
	}
	tenant, err := GetTenantById(tenantID)
	if err != nil {
		return false, "", err
	}
	if tenant.Type != TenantTypePlatform {
		return false, "X-Compute-Center is only supported on the platform site", nil
	}
	if providerTenantID == tenantID {
		return true, "", nil
	}
	provider, err := GetTenantById(providerTenantID)
	if err != nil || provider.DeletedAt.Valid {
		return false, "unknown compute center", nil
	}
	if provider.Type != TenantTypeComputeCenter {
		return false, "requested provider is not a compute center", nil
	}
	if provider.Status != TenantStatusEnabled {
		return false, "requested compute center is not active", nil
	}
	var source TenantModelSource
	if err := DB.Where("tenant_id = ? AND model_name = ? AND provider_tenant_id = ? AND status = ?",
		tenantID, modelName, providerTenantID, TenantModelSourceActive).First(&source).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, "requested compute center is not authorized for this model", nil
		}
		return false, "", err
	}
	covered, err := settlementRuleCoversProviderTx(DB, tenantID, modelName, providerTenantID)
	if err != nil {
		return false, "", err
	}
	if !covered {
		return false, "settlement rule does not cover the requested compute center", nil
	}
	return true, "", nil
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

func pluginUsageSchemaSignature(plugin *jsplugin.LoadedPlugin, modelName string) string {
	if plugin == nil {
		return ""
	}
	schema, _ := plugin.Meta.UsageForModel(modelName)
	if len(schema) == 0 {
		return ""
	}
	encoded, err := common.Marshal(schema)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}

// providerSalePriceSignatureFromValues captures the selling price a provider
// would charge for a model from database-visible pricing values, so
// validation can run inside the mutation transaction before in-memory
// configuration caches are refreshed. Plugin signatures include the usage
// schema fingerprint because the same expression can price differently once
// the schema it reads changes.
func providerSalePriceSignatureFromValues(plugin *jsplugin.LoadedPlugin, pluginKey, modelName string, values PricingValues) string {
	if pluginKey != "" {
		schemaSignature := pluginUsageSchemaSignature(plugin, modelName)
		if variants, ok := values[billing_setting.PluginBillingExprOption].(map[string]any); ok {
			if expr, ok := variants[pluginKey].(string); ok && strings.TrimSpace(expr) != "" {
				return "expr:" + strings.TrimSpace(expr) + "|schema:" + schemaSignature
			}
		}
		if expr, ok := billing_setting.GetPluginBillingExpr(pluginKey, modelName); ok && strings.TrimSpace(expr) != "" {
			return "expr:" + strings.TrimSpace(expr) + "|schema:" + schemaSignature
		}
	}
	mode, _ := values["billing_setting.billing_mode"].(string)
	if mode == billing_setting.BillingModeTieredExpr || (mode == "" && billing_setting.GetBillingMode(modelName) == billing_setting.BillingModeTieredExpr) {
		if expr, ok := values["billing_setting.billing_expr"].(string); ok && strings.TrimSpace(expr) != "" {
			return "expr:" + strings.TrimSpace(expr)
		}
		if expr, ok := billing_setting.GetBillingExpr(modelName); ok && strings.TrimSpace(expr) != "" {
			return "expr:" + strings.TrimSpace(expr)
		}
	}
	if _, ok := values["ModelPrice"]; ok {
		return fmt.Sprintf("price:%.6f", pricingValuesFloat(values, "ModelPrice", 0))
	}
	if price, ok := ratio_setting.GetModelPrice(modelName, false); ok {
		return fmt.Sprintf("price:%.6f", price)
	}
	if _, ok := values["ModelRatio"]; ok {
		return fmt.Sprintf("ratio:%.6f", pricingValuesFloat(values, "ModelRatio", 0))
	}
	if ratio, found, _ := ratio_setting.GetModelRatio(modelName); found {
		return fmt.Sprintf("ratio:%.6f", ratio)
	}
	return "none"
}

// distributorUnifiedSalePriceTx enforces one sale price across all providers
// of a distributor's listed model unless the distributor has its own unified
// price configuration.
func distributorUnifiedSalePriceTx(tx *gorm.DB, tenantID int64, modelName string) error {
	pricingMaps, _, _, err := readModelPricingMaps(tx)
	if err != nil {
		return err
	}
	return distributorUnifiedSalePriceWithValuesTx(tx, tenantID, modelName, effectiveModelPricing(pricingMaps, modelName))
}

func distributorUnifiedSalePriceWithValuesTx(tx *gorm.DB, tenantID int64, modelName string, platformValues PricingValues) error {
	tenant, err := getTenantByIdTx(tx, tenantID)
	if err != nil {
		return err
	}
	if tenant.Type != TenantTypeDistributor {
		return nil
	}
	var pricing TenantModelPricing
	err = tx.Where("tenant_id = ? AND model_name = ?", tenantID, modelName).First(&pricing).Error
	if err == nil {
		config, parseErr := ParseTenantPriceConfig(pricing.PriceConfig)
		if parseErr != nil {
			return parseErr
		}
		if len(config) > 0 {
			return nil
		}
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	// Each authorized supplier center contributes the price it would inherit or
	// override; every supplier must resolve to the same sale price.
	providerIDs, err := tenantAuthorizedSources(tx, tenantID, modelName)
	if err != nil {
		return err
	}
	if len(providerIDs) >= 2 {
		signatures := make(map[string]struct{}, len(providerIDs))
		for _, providerID := range providerIDs {
			values := platformValues
			var row TenantModelPricing
			rowErr := tx.Where("tenant_id = ? AND model_name = ?", providerID, modelName).First(&row).Error
			if rowErr == nil {
				override, parseErr := ParseTenantPriceConfig(row.PriceConfig)
				if parseErr != nil {
					return parseErr
				}
				if len(override) > 0 {
					values = applyPricingOverrideForBounds(platformValues, override)
				}
			} else if !errors.Is(rowErr, gorm.ErrRecordNotFound) {
				return rowErr
			}
			signatures[providerSalePriceSignatureFromValues(nil, "", modelName, values)] = struct{}{}
		}
		if len(signatures) > 1 {
			return ErrTenantUnifiedSalePriceRequired
		}
	}
	plugins := jsplugin.DefaultRegistry.Generation().PluginsByModel(modelName)
	if len(plugins) >= 2 {
		signatures := make(map[string]struct{}, len(plugins))
		for _, plugin := range plugins {
			signatures[providerSalePriceSignatureFromValues(plugin, plugin.Meta.Key, modelName, platformValues)] = struct{}{}
		}
		if len(signatures) > 1 {
			return ErrTenantUnifiedSalePriceRequired
		}
	}
	return nil
}

// RevalidateDistributorUnifiedSalePriceTx re-checks every published
// distributor model whose sale-price sources may have changed. Callers run it
// inside the same transaction as the pricing, bound, plugin or source write.
func RevalidateDistributorUnifiedSalePriceTx(tx *gorm.DB, modelNames ...string) error {
	if tx == nil {
		tx = DB
	}
	if tx == nil || !tx.Migrator().HasTable(&TenantModel{}) || !tx.Migrator().HasTable(&Tenant{}) {
		return nil
	}
	var tenantIDs []int64
	if err := tx.Model(&Tenant{}).Where("type = ?", TenantTypeDistributor).Pluck("id", &tenantIDs).Error; err != nil {
		return err
	}
	if len(tenantIDs) == 0 {
		return nil
	}
	query := tx.Where("tenant_id IN ? AND status IN ?", tenantIDs, []string{TenantModelStatusListed, TenantModelStatusHidden})
	if len(modelNames) > 0 {
		query = query.Where("model_name IN ?", modelNames)
	}
	var rows []TenantModel
	if err := query.Order("tenant_id ASC, model_name ASC").Find(&rows).Error; err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	pricingMaps, _, _, err := readModelPricingMaps(tx)
	if err != nil {
		return err
	}
	for _, row := range rows {
		values := effectiveModelPricing(pricingMaps, row.ModelName)
		if err := distributorUnifiedSalePriceWithValuesTx(tx, row.TenantId, row.ModelName, values); err != nil {
			return err
		}
	}
	return nil
}

// ModelUnifiedSalePriceStatus reports the distributor cross-source unified
// sale-price validation result for one model.
type ModelUnifiedSalePriceStatus struct {
	Required  bool   `json:"required"`
	Satisfied bool   `json:"satisfied"`
	Message   string `json:"message,omitempty"`
}

// CheckDistributorUnifiedSalePrice reports whether every published
// distributor model for modelName currently satisfies the unified sale price.
func CheckDistributorUnifiedSalePrice(modelName string) *ModelUnifiedSalePriceStatus {
	status := &ModelUnifiedSalePriceStatus{Required: true, Satisfied: true}
	if DB == nil || !DB.Migrator().HasTable(&TenantModel{}) || !DB.Migrator().HasTable(&Tenant{}) {
		status.Required = false
		return status
	}
	var tenantIDs []int64
	if err := DB.Model(&Tenant{}).Where("type = ?", TenantTypeDistributor).Pluck("id", &tenantIDs).Error; err != nil {
		status.Satisfied = false
		status.Message = err.Error()
		return status
	}
	var rows []TenantModel
	if len(tenantIDs) > 0 {
		if err := DB.Where("tenant_id IN ? AND model_name = ? AND status IN ?", tenantIDs, modelName,
			[]string{TenantModelStatusListed, TenantModelStatusHidden}).Find(&rows).Error; err != nil {
			status.Satisfied = false
			status.Message = err.Error()
			return status
		}
	}
	if len(rows) == 0 {
		status.Required = false
		return status
	}
	for _, row := range rows {
		if err := distributorUnifiedSalePriceTx(DB, row.TenantId, modelName); err != nil {
			status.Satisfied = false
			status.Message = err.Error()
			return status
		}
	}
	return status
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
		if err := lockModelPricingMutationRowsTx(tx, modelName); err != nil {
			return err
		}
		tenant, err := getTenantByIdTx(tx, tenantID)
		if err != nil {
			return err
		}
		var existing TenantModel
		findErr := lockForUpdate(tx).Where("tenant_id = ? AND model_name = ?", tenantID, modelName).First(&existing).Error
		if findErr != nil && !errors.Is(findErr, gorm.ErrRecordNotFound) {
			return findErr
		}
		if _, metaErr := getGlobalModelMetaTx(tx, modelName); metaErr != nil {
			if errors.Is(metaErr, gorm.ErrRecordNotFound) {
				return ErrTenantModelInvalid
			}
			return metaErr
		}
		if findErr == nil {
			if existing.RootLocked && !rootOperator {
				return ErrTenantModelRootLocked
			}
			if input.Version != nil && *input.Version != existing.Version {
				return ErrTenantModelVersionConflict
			}
			if status == TenantModelStatusListed || status == TenantModelStatusHidden {
				ok, covErr := tenantModelRuleCoverageCompleteTx(tx, tenantID, modelName)
				if covErr != nil {
					return covErr
				}
				if !ok {
					return ErrTenantModelRuleNotCovered
				}
				if priceErr := distributorUnifiedSalePriceTx(tx, tenantID, modelName); priceErr != nil {
					return priceErr
				}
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
			return bumpSyncTopic(tx, SyncTopicTenantPricing)
		}
		if !rootOperator && tenant.Type != TenantTypeComputeCenter && tenant.Type != TenantTypeDistributor {
			return ErrTenantModelInvalid
		}
		// Rule coverage gate: enabling/listing requires settlement coverage.
		if status == TenantModelStatusListed || status == TenantModelStatusHidden {
			if _, err := getGlobalModelMetaTx(tx, modelName); err != nil {
				return ErrTenantModelInvalid
			}
			ok, covErr := tenantModelRuleCoverageCompleteTx(tx, tenantID, modelName)
			if covErr != nil {
				return covErr
			}
			if !ok {
				return ErrTenantModelRuleNotCovered
			}
			if priceErr := distributorUnifiedSalePriceTx(tx, tenantID, modelName); priceErr != nil {
				return priceErr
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
		return bumpSyncTopic(tx, SyncTopicTenantPricing)
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// tenantModelRuleCoverageCompleteTx requires settlement rule coverage for
// every authorized provider of a tenant model. A tenant cannot list or enable
// a model whose authorized center has no dedicated rule covering it.
func tenantModelRuleCoverageCompleteTx(tx *gorm.DB, tenantID int64, modelName string) (bool, error) {
	providers, err := tenantAuthorizedSources(tx, tenantID, modelName)
	if err != nil {
		return false, err
	}
	if len(providers) == 0 {
		return false, nil
	}
	for _, providerID := range providers {
		ok, ruleErr := settlementRuleCoversProviderTx(tx, tenantID, modelName, providerID)
		if ruleErr != nil {
			return false, ruleErr
		}
		if !ok {
			return false, nil
		}
	}
	return true, nil
}

// DeleteTenantModelSource removes an explicitly authorized source row.
func DeleteTenantModelSource(tenantID int64, modelName string, providerTenantID int64) error {
	if tenantID <= 0 || providerTenantID <= 0 || strings.TrimSpace(modelName) == "" {
		return ErrTenantModelSourceInvalid
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := lockModelPricingMutationRowsTx(tx, modelName); err != nil {
			return err
		}
		result := tx.Where("tenant_id = ? AND model_name = ? AND provider_tenant_id = ?", tenantID, modelName, providerTenantID).Delete(&TenantModelSource{})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return ErrTenantModelSourceInvalid
		}
		if err := RevalidateDistributorUnifiedSalePriceTx(tx, modelName); err != nil {
			return err
		}
		return bumpSyncTopic(tx, SyncTopicTenantPricing)
	})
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
	if err != nil || provider.Status != TenantStatusEnabled || provider.DeletedAt.Valid {
		return nil, ErrTenantModelSourceInvalid
	}
	if provider.Type != TenantTypeComputeCenter {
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
		if err := lockModelPricingMutationRowsTx(tx, modelName); err != nil {
			return err
		}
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
			if err := tx.First(&result, existing.Id).Error; err != nil {
				return err
			}
			if err := RevalidateDistributorUnifiedSalePriceTx(tx, modelName); err != nil {
				return err
			}
			return bumpSyncTopic(tx, SyncTopicTenantPricing)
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
		if err := RevalidateDistributorUnifiedSalePriceTx(tx, modelName); err != nil {
			return err
		}
		return bumpSyncTopic(tx, SyncTopicTenantPricing)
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

// AllowedProviderTenantIdsForModelTx is the transaction-scoped variant of
// AllowedProviderTenantIdsForModel used while creating a billing operation.
func AllowedProviderTenantIdsForModelTx(tx *gorm.DB, tenantID int64, modelName string) ([]int64, error) {
	return tenantImplicitSources(tx, tenantID, modelName)
}

// AuthorizedProviderTenantIdsForModelTx returns every provider tenant a
// tenant is authorized to route a model to, including explicitly selectable
// platform sources. Billing operations bookmark a rule for each candidate.
func AuthorizedProviderTenantIdsForModelTx(tx *gorm.DB, tenantID int64, modelName string) ([]int64, error) {
	return tenantAuthorizedSources(tx, tenantID, modelName)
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
	query := DB.Table("abilities").Where("enabled = ?", true)
	if len(groups) > 0 {
		query = query.Where(map[string]any{"group": groups})
	}
	if err := query.Distinct("model").Pluck("model", &names).Error; err != nil {
		return nil, err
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
	return ensureChannelProviderTenantTx(DB, ch)
}

// ensureChannelProviderTenantTx performs all reads through tx so callers can
// run it inside a write transaction without opening a second connection.
func ensureChannelProviderTenantTx(tx *gorm.DB, ch *Channel) error {
	if ch == nil {
		return ErrChannelProviderInvalid
	}
	if ch.ProviderTenantId == 0 {
		platformID := resolvePlatformTenantIdWithTx(tx)
		if platformID <= 0 {
			return ErrChannelProviderInvalid
		}
		ch.ProviderTenantId = platformID
	}
	if ch.ProviderTenantId <= 0 {
		return ErrChannelProviderInvalid
	}
	tenant, err := getTenantByIdTx(tx, ch.ProviderTenantId)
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
	tenant, err := lockChannelProviderTx(tx, ch.ProviderTenantId)
	if err != nil {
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
	return ensureNoOtherEnabledChannelTx(tx, ch.ProviderTenantId, ch.Id)
}

// ensureNoOtherEnabledChannelTx checks for another enabled channel of the same
// supplying tenant with a locking read. MySQL's default REPEATABLE READ keeps
// a pre-lock snapshot for plain SELECTs, so a COUNT after waiting on the
// tenant row lock would miss a channel committed by the transaction we waited
// for. A current read (FOR UPDATE) observes the latest committed rows.
func ensureNoOtherEnabledChannelTx(tx *gorm.DB, providerTenantID int64, excludeChannelID int) error {
	query := tx.Model(&Channel{}).Where("provider_tenant_id = ? AND status = ?", providerTenantID, common.ChannelStatusEnabled)
	if excludeChannelID > 0 {
		query = query.Where("id <> ?", excludeChannelID)
	}
	var enabledIDs []int
	if err := lockForUpdate(query).Limit(1).Pluck("id", &enabledIDs).Error; err != nil {
		return err
	}
	if len(enabledIDs) > 0 {
		return ErrChannelSingleEnabled
	}
	return nil
}

func channelInFlightCountTx(tx *gorm.DB, channelID int) (int64, error) {
	var count int64
	if err := tx.Model(&Task{}).Where("channel_id = ? AND status IN ?", channelID, []TaskStatus{TaskStatusNotStart, TaskStatusQueued, TaskStatusSubmitted, TaskStatusInProgress}).Count(&count).Error; err != nil {
		return 0, err
	}
	if tx.Migrator() != nil && tx.Migrator().HasTable(&BillingOperation{}) {
		var billingCount int64
		if err := tx.Model(&BillingOperation{}).
			Where("channel_id = ? AND status IN ?", channelID, []string{
				BillingOperationStatusOpen,
				BillingOperationStatusSettling,
				BillingOperationStatusRefunding,
			}).Count(&billingCount).Error; err != nil {
			return 0, err
		}
		count += billingCount
	}
	if tx.Migrator() == nil || !tx.Migrator().HasTable(&ChannelInFlight{}) {
		return count + ChannelInFlightRequestCount(channelID), nil
	}
	leased, err := channelInFlightLeaseCountTx(tx, channelID)
	if err != nil {
		return 0, err
	}
	return count + leased, nil
}

// guardChannelHardDeleteTx rejects hard deletion of an enabled channel or one
// that still has in-flight requests or asynchronous tasks.
func guardChannelHardDeleteTx(tx *gorm.DB, ch *Channel) error {
	if ch == nil {
		return gorm.ErrRecordNotFound
	}
	if ch.Status == common.ChannelStatusEnabled {
		return ErrChannelHardDeleteDisabled
	}
	count, err := channelInFlightCountTx(tx, ch.Id)
	if err != nil {
		return err
	}
	if count > 0 {
		return ErrChannelInFlight
	}
	return nil
}

// GuardChannelHardDelete verifies a channel is disabled and has no in-flight
// tasks before a Root hard delete.
func GuardChannelHardDelete(channelID int) (*Channel, error) {
	var ch Channel
	if err := DB.First(&ch, channelID).Error; err != nil {
		return nil, err
	}
	if err := guardChannelHardDeleteTx(DB, &ch); err != nil {
		return &ch, err
	}
	return &ch, nil
}

// HardDeleteChannel removes a disabled channel with no in-flight work while
// leaving historical logs untouched (they keep snapshot columns).
func HardDeleteChannel(channelID int) error {
	err := withChannelWriteTx(func(tx *gorm.DB) error {
		var ch Channel
		if err := lockForUpdate(tx).First(&ch, channelID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		if err := guardChannelHardDeleteTx(tx, &ch); err != nil {
			return err
		}
		if err := tx.Where("channel_id = ?", channelID).Delete(&Ability{}).Error; err != nil {
			return err
		}
		return tx.Delete(&Channel{}, channelID).Error
	})
	if err != nil {
		return err
	}
	BumpSyncTopic(SyncTopicChannels)
	return nil
}

// AuthorizedProviderTenantIdsForModel returns every provider tenant a tenant
// may route a model through, including explicitly selectable platform sources.
func AuthorizedProviderTenantIdsForModel(tenantID int64, modelName string) ([]int64, error) {
	return tenantAuthorizedSources(DB, tenantID, modelName)
}
