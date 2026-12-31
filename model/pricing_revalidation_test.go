package model

import (
	"fmt"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func seedRevalidationPricingOptions(t *testing.T, modelName string, ratio float64, extra map[string]string) {
	t.Helper()
	values := map[string]string{
		"ModelRatio": fmt.Sprintf(`{%q:%v}`, modelName, ratio),
		"ModelPrice": `{}`,
		"GroupRatio": `{"default":1}`,
	}
	for key, value := range extra {
		values[key] = value
	}
	for key, value := range values {
		require.NoError(t, DB.Create(&Option{Key: key, Value: value}).Error)
	}
}

func seedRevalidationPolicies(t *testing.T, modelName, maxPrice string) {
	t.Helper()
	items := []string{
		PriceItemPrompt, PriceItemCompletion, PriceItemCacheRead, PriceItemCacheCreate,
		PriceItemCacheCreate1h, PriceItemCacheCreate12h, PriceItemImage,
		PriceItemAudioInput, PriceItemAudioOutput,
	}
	inputs := make([]ModelTokenPricePolicyInput, 0, len(items))
	for _, item := range items {
		inputs = append(inputs, ModelTokenPricePolicyInput{
			PriceItem: item,
			MinPrice:  "0",
			MaxPrice:  maxPrice,
			Status:    ModelTokenPricePolicyActive,
		})
	}
	_, err := ReplaceModelTokenPricePolicies(modelName, inputs)
	require.NoError(t, err)
}

func initRevalidationOptionMap(t *testing.T) {
	t.Helper()
	old := common.OptionMap
	common.OptionMap = map[string]string{
		"GroupRatio":      `{"default":1}`,
		"GroupGroupRatio": `{}`,
	}
	t.Cleanup(func() { common.OptionMap = old })
}

func TestGroupRatioChangeRevalidatesSavedPricesAndRollsBack(t *testing.T) {
	f := setupPhase05ModelTest(t)
	initRevalidationOptionMap(t)
	require.NoError(t, f.db.AutoMigrate(&ModelTokenPricePolicy{}))
	const modelName = "group-ratio-reval"
	addPhase05PublicModel(t, modelName, 1)
	seedRevalidationPricingOptions(t, modelName, 0.2, nil)
	seedRevalidationPolicies(t, modelName, "2") // 0.2 * 2 = 0.4 CNY/M at group ratio 1

	previousGroupRatios := ratio_setting.GroupRatio2JSONString()
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(previousGroupRatios))
	})
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1}`))

	// Group ratio 10 pushes the saved prompt price to 4 CNY/M, over the 1 max.
	err := UpdateOption("GroupRatio", `{"default":20}`)
	assert.ErrorIs(t, err, ErrModelPricePolicyOutOfBounds)

	var stored Option
	require.NoError(t, f.db.Where("key = ?", "GroupRatio").First(&stored).Error)
	assert.JSONEq(t, `{"default":1}`, stored.Value)
	assert.EqualValues(t, 1, ratio_setting.GetGroupRatio("default"), "failed change must restore in-memory group ratio")

	// A group ratio within the saved bounds commits and is visible to readers.
	require.NoError(t, UpdateOption("GroupRatio", `{"default":1.5}`))
	require.NoError(t, f.db.Where("key = ?", "GroupRatio").First(&stored).Error)
	assert.JSONEq(t, `{"default":1.5}`, stored.Value)
	assert.EqualValues(t, 1.5, ratio_setting.GetGroupRatio("default"))
}

func TestUpdateOptionsBulkRollsBackGroupRatioOnBoundaryConflict(t *testing.T) {
	f := setupPhase05ModelTest(t)
	initRevalidationOptionMap(t)
	require.NoError(t, f.db.AutoMigrate(&ModelTokenPricePolicy{}))
	const modelName = "bulk-group-ratio-reval"
	addPhase05PublicModel(t, modelName, 1)
	seedRevalidationPricingOptions(t, modelName, 0.2, nil)
	seedRevalidationPolicies(t, modelName, "1")

	previousGroupRatios := ratio_setting.GroupRatio2JSONString()
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(previousGroupRatios))
	})
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1}`))

	err := UpdateOptionsBulk(map[string]string{"GroupRatio": `{"default":20}`})
	assert.ErrorIs(t, err, ErrModelPricePolicyOutOfBounds)
	var stored Option
	require.NoError(t, f.db.Where("key = ?", "GroupRatio").First(&stored).Error)
	assert.JSONEq(t, `{"default":1}`, stored.Value)
	assert.EqualValues(t, 1, ratio_setting.GetGroupRatio("default"))
}

func TestModelPricingChangeRevalidatesDistributorUnifiedPrice(t *testing.T) {
	f := setupPhase05ModelTest(t)
	initRevalidationOptionMap(t)
	require.NoError(t, f.db.AutoMigrate(&ModelTokenPricePolicy{}))
	const modelName = "distributor-price-reval"
	modelRef := modelName
	addPhase05PublicModel(t, modelName, 1)
	seedRevalidationPricingOptions(t, modelName, 0.5, nil)
	seedRevalidationPolicies(t, modelName, "100")

	for _, center := range []*Tenant{f.center, f.center2} {
		require.NoError(t, f.db.Create(&TenantModelSource{
			TenantId: f.dist.Id, ModelName: modelName, ProviderTenantId: center.Id, Status: TenantModelSourceActive,
		}).Error)
		addPhase05Rule(t, f.dist.Id, &center.Id, &modelRef)
	}
	_, err := UpsertTenantModelPricing(f.center.Id, modelName, `{"ModelRatio":0.5}`, "", "")
	require.NoError(t, err)
	_, err = UpsertTenantModel(f.dist.Id, modelName, TenantModelInput{Status: TenantModelStatusListed}, true)
	require.NoError(t, err)

	// Raising the platform price makes center2 inherit a new price while
	// center1 keeps its override; the distributor's single sale price breaks.
	err = UpdateModelPricing([]ModelPricingChange{{
		ModelName:       modelName,
		ExpectedVersion: ModelPricingVersion(PricingValues{"ModelRatio": 0.5}),
		Pricing:         PricingValues{"ModelRatio": 0.8},
	}})
	assert.ErrorIs(t, err, ErrTenantUnifiedSalePriceRequired)

	var stored Option
	require.NoError(t, f.db.Where("key = ?", "ModelRatio").First(&stored).Error)
	assert.JSONEq(t, fmt.Sprintf(`{%q:0.5}`, modelName), stored.Value)
}

func TestDistributorUnifiedPriceRejectsConflictingCenterPrice(t *testing.T) {
	f := setupPhase05ModelTest(t)
	initRevalidationOptionMap(t)
	require.NoError(t, f.db.AutoMigrate(&ModelTokenPricePolicy{}))
	const modelName = "distributor-center-reval"
	modelRef := modelName
	addPhase05PublicModel(t, modelName, 1)
	seedRevalidationPricingOptions(t, modelName, 0.2, nil)
	seedRevalidationPolicies(t, modelName, "10")

	for _, center := range []*Tenant{f.center, f.center2} {
		require.NoError(t, f.db.Create(&TenantModelSource{
			TenantId: f.dist.Id, ModelName: modelName, ProviderTenantId: center.Id, Status: TenantModelSourceActive,
		}).Error)
		addPhase05Rule(t, f.dist.Id, &center.Id, &modelRef)
	}
	_, err := UpsertTenantModel(f.dist.Id, modelName, TenantModelInput{Status: TenantModelStatusListed}, true)
	require.NoError(t, err)

	// A center override that breaks the shared price must be rejected while the
	// distributor model is published.
	_, err = UpsertTenantModelPricing(f.center.Id, modelName, `{"ModelRatio":0.3}`, "", "")
	assert.ErrorIs(t, err, ErrTenantUnifiedSalePriceRequired)
}

func pricingRevalPluginSource(key, modelName, version, schema string) string {
	return fmt.Sprintf(`
export const meta = {
  apiVersion: 1, key: %q, name: %q, version: %q, author: {name: "Test"},
  models: [%q], fetchMode: "per_task", usageSchema: %s
};
export function buildSubmitRequest() { return {}; }
export function parseSubmitResponse() { return {}; }
export function buildQueryRequest() { return {}; }
export function parseTaskResult() { return {}; }
`, key, key, version, modelName, schema)
}

func registerRevalidationDistributorSources(t *testing.T, f *phase05Fixture, modelName string) {
	t.Helper()
	for _, center := range []*Tenant{f.center, f.center2} {
		require.NoError(t, f.db.Create(&TenantModelSource{
			TenantId: f.dist.Id, ModelName: modelName, ProviderTenantId: center.Id, Status: TenantModelSourceActive,
		}).Error)
		addPhase05Rule(t, f.dist.Id, &center.Id, &modelName)
	}
}

func TestPluginUsageSchemaChangeRevalidatesDistributorUnifiedPrice(t *testing.T) {
	f := setupPhase05ModelTest(t)
	initRevalidationOptionMap(t)
	require.NoError(t, f.db.AutoMigrate(&ModelTokenPricePolicy{}))
	const modelName = "plugin-schema-reval"
	const pluginA = "reval-a"
	const pluginB = "reval-b"
	addPhase05PublicModel(t, modelName, 1)

	pluginExprs := fmt.Sprintf(`{%q:%q,%q:%q}`,
		billing_setting.PluginBillingExprKey(pluginA, modelName), `u("seconds") * 2`,
		billing_setting.PluginBillingExprKey(pluginB, modelName), `u("seconds") * 2`,
	)
	seedRevalidationPricingOptions(t, modelName, 1, map[string]string{
		billing_setting.PluginBillingExprOption: pluginExprs,
	})
	seedRevalidationPolicies(t, modelName, "100")

	schema := `{seconds: {type: "number", unit: "second"}}`
	_, err := jsplugin.DefaultRegistry.Register(pricingRevalPluginSource(pluginA, modelName, "1.0.0", schema), jsplugin.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = jsplugin.DefaultRegistry.Unregister(pluginA) })
	_, err = jsplugin.DefaultRegistry.Register(pricingRevalPluginSource(pluginB, modelName, "1.0.0", schema), jsplugin.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = jsplugin.DefaultRegistry.Unregister(pluginB) })

	registerRevalidationDistributorSources(t, f, modelName)
	_, err = UpsertTenantModel(f.dist.Id, modelName, TenantModelInput{Status: TenantModelStatusListed}, true)
	require.NoError(t, err)

	// Same expression but a changed usage schema makes the providers price
	// differently; revalidation must reject the distributor listing.
	changedSchema := `{seconds: {type: "number", unit: "second"}, clips: {type: "number", unit: "count"}}`
	_, err = jsplugin.DefaultRegistry.Register(pricingRevalPluginSource(pluginB, modelName, "1.1.0", changedSchema), jsplugin.Options{})
	require.NoError(t, err)
	err = RevalidateAllPricingInputsTx(f.db)
	assert.ErrorIs(t, err, ErrTenantUnifiedSalePriceRequired)
}

func TestPluginRegistryOptionRollsBackOnUnifiedPriceConflict(t *testing.T) {
	f := setupPhase05ModelTest(t)
	initRevalidationOptionMap(t)
	require.NoError(t, f.db.AutoMigrate(&ModelTokenPricePolicy{}))
	const modelName = "plugin-option-reval"
	const factoryKey = "reval-factory"
	const overrideKey = "reval-override"
	addPhase05PublicModel(t, modelName, 1)

	pluginExprs := fmt.Sprintf(`{%q:%q,%q:%q}`,
		billing_setting.PluginBillingExprKey(factoryKey, modelName), `u("seconds") * 2`,
		billing_setting.PluginBillingExprKey(overrideKey, modelName), `u("seconds") * 3`,
	)
	seedRevalidationPricingOptions(t, modelName, 1, map[string]string{
		billing_setting.PluginBillingExprOption:  pluginExprs,
		"TaskPluginEnabled":                      "true",
		setting.TaskPluginDisabledFactoryKeysKey: fmt.Sprintf(`["%s"]`, factoryKey),
	})
	seedRevalidationPolicies(t, modelName, "100")

	schema := `{seconds: {type: "number", unit: "second"}}`
	_, err := jsplugin.DefaultRegistry.RegisterFactory(pricingRevalPluginSource(factoryKey, modelName, "1.0.0", schema), jsplugin.Options{})
	require.NoError(t, err)
	_, err = jsplugin.DefaultRegistry.Register(pricingRevalPluginSource(overrideKey, modelName, "1.0.0", schema), jsplugin.Options{})
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = jsplugin.DefaultRegistry.Unregister(factoryKey)
		_ = jsplugin.DefaultRegistry.Unregister(overrideKey)
		jsplugin.DefaultRegistry.SetDisabledFactoryKeys(nil)
		jsplugin.DefaultRegistry.SetEnabled(true)
	})
	require.NoError(t, updateOptionMap(setting.TaskPluginDisabledFactoryKeysKey, fmt.Sprintf(`["%s"]`, factoryKey)))

	registerRevalidationDistributorSources(t, f, modelName)
	_, err = UpsertTenantModel(f.dist.Id, modelName, TenantModelInput{Status: TenantModelStatusListed}, true)
	require.NoError(t, err)

	// Re-enabling the factory plugin introduces a second, differently priced
	// plugin; the option update and in-memory registry must both roll back.
	err = UpdateOption(setting.TaskPluginDisabledFactoryKeysKey, "[]")
	assert.ErrorIs(t, err, ErrTenantUnifiedSalePriceRequired)

	var stored Option
	require.NoError(t, f.db.Where("key = ?", setting.TaskPluginDisabledFactoryKeysKey).First(&stored).Error)
	assert.JSONEq(t, fmt.Sprintf(`["%s"]`, factoryKey), stored.Value)
	assert.Contains(t, jsplugin.DefaultRegistry.Snapshot().DisabledFactory, factoryKey)
	common.OptionMapRWMutex.RLock()
	assert.Equal(t, fmt.Sprintf(`["%s"]`, factoryKey), common.OptionMap[setting.TaskPluginDisabledFactoryKeysKey])
	common.OptionMapRWMutex.RUnlock()
}

func TestChannelCoversModelsAndMappings(t *testing.T) {
	mapping := `{"alias-a":"source-a","alias-b":"source-b"}`
	models := ChannelPricingRelevantModels("served-a, served-b", &mapping)
	assert.Equal(t, []string{"alias-a", "alias-b", "served-a", "served-b", "source-a", "source-b"}, models)
	assert.Empty(t, ChannelPricingRelevantModels("", nil))
	assert.Equal(t, []string{"single"}, ChannelPricingRelevantModels(" single , single ", nil))
}

func TestChannelModelMappingRevalidatesSavedPrices(t *testing.T) {
	f := setupPhase05ModelTest(t)
	initRevalidationOptionMap(t)
	require.NoError(t, f.db.AutoMigrate(&ModelTokenPricePolicy{}))
	const modelName = "channel-mapping-reval"
	addPhase05PublicModel(t, modelName, 1)
	seedRevalidationPricingOptions(t, modelName, 0.2, nil)
	seedRevalidationPolicies(t, modelName, "1")

	other := &Channel{
		Name: "channel-reval-other", Type: 1, Key: "sk-reval", Status: 1,
		Models: "unrelated-model", Group: "default",
	}
	require.NoError(t, other.Insert())

	// Corrupt the saved platform price outside any validation path, then make
	// the channel map an alias to the now out-of-bounds model.
	require.NoError(t, f.db.Model(&Option{}).Where("key = ?", "ModelRatio").
		Update("value", fmt.Sprintf(`{%q:10}`, modelName)).Error)

	mapping := fmt.Sprintf(`{"alias-reval":%q}`, modelName)
	other.ModelMapping = &mapping
	err := other.Update()
	assert.ErrorIs(t, err, ErrModelPricePolicyOutOfBounds)

	var stored Channel
	require.NoError(t, f.db.First(&stored, other.Id).Error)
	assert.Nil(t, stored.ModelMapping, "failed mapping change must roll back")

	// Listing the model directly in Models must also revalidate it.
	other.ModelMapping = nil
	other.Models = "unrelated-model," + modelName
	err = other.Update()
	assert.ErrorIs(t, err, ErrModelPricePolicyOutOfBounds)
	require.NoError(t, f.db.First(&stored, other.Id).Error)
	assert.Equal(t, "unrelated-model", stored.Models)
}

func TestChannelInsertRejectsOutOfBoundsModels(t *testing.T) {
	f := setupPhase05ModelTest(t)
	initRevalidationOptionMap(t)
	require.NoError(t, f.db.AutoMigrate(&ModelTokenPricePolicy{}))
	const modelName = "channel-insert-reval"
	addPhase05PublicModel(t, modelName, 1)
	seedRevalidationPricingOptions(t, modelName, 0.2, nil)
	seedRevalidationPolicies(t, modelName, "1")
	require.NoError(t, f.db.Model(&Option{}).Where("key = ?", "ModelRatio").
		Update("value", fmt.Sprintf(`{%q:10}`, modelName)).Error)

	ch := &Channel{
		Name: "channel-reval-insert", Type: 1, Key: "sk-reval-insert", Status: 1,
		Models: strings.Join([]string{modelName}, ","), Group: "default",
	}
	err := ch.Insert()
	assert.ErrorIs(t, err, ErrModelPricePolicyOutOfBounds)
}

func TestBatchInsertChannelsRejectsOutOfBoundsModels(t *testing.T) {
	f := setupPhase05ModelTest(t)
	initRevalidationOptionMap(t)
	require.NoError(t, f.db.AutoMigrate(&ModelTokenPricePolicy{}))
	const modelName = "channel-batch-insert-reval"
	addPhase05PublicModel(t, modelName, 1)
	seedRevalidationPricingOptions(t, modelName, 0.2, nil)
	seedRevalidationPolicies(t, modelName, "1")
	require.NoError(t, f.db.Model(&Option{}).Where("key = ?", "ModelRatio").
		Update("value", fmt.Sprintf(`{%q:10}`, modelName)).Error)

	ch := &Channel{
		Name: "channel-batch-reval-insert", Type: 1, Key: "sk-batch-reval-insert", Status: 1,
		Models: modelName, Group: "default",
	}
	err := BatchInsertChannels([]Channel{*ch})
	assert.ErrorIs(t, err, ErrModelPricePolicyOutOfBounds)

	var count int64
	require.NoError(t, f.db.Model(&Channel{}).Where("name = ?", ch.Name).Count(&count).Error)
	assert.Zero(t, count, "failed batch insert must roll back")
}

func TestTokenPriceSaveRequiresCompleteActiveBounds(t *testing.T) {
	f := setupPhase05ModelTest(t)
	initRevalidationOptionMap(t)
	require.NoError(t, f.db.AutoMigrate(&ModelTokenPricePolicy{}))
	const modelName = "missing-bounds-reval"
	addPhase05PublicModel(t, modelName, 1)
	seedRevalidationPricingOptions(t, modelName, 1, nil)

	snapshot, err := GetModelPricingSnapshot([]string{modelName})
	require.NoError(t, err)
	err = UpdateModelPricing([]ModelPricingChange{{
		ModelName:       modelName,
		ExpectedVersion: snapshot.Entries[0].Version,
		Pricing:         PricingValues{"ModelRatio": float64(2)},
	}})
	assert.ErrorIs(t, err, ErrModelPricePolicyOutOfBounds, "platform price without any bound must be rejected")

	var stored Option
	require.NoError(t, f.db.Where("key = ?", "ModelRatio").First(&stored).Error)
	assert.JSONEq(t, fmt.Sprintf(`{%q:1}`, modelName), stored.Value)

	_, err = UpsertTenantModelPricing(f.dist.Id, modelName, `{"ModelRatio":2}`, "", "")
	assert.ErrorIs(t, err, ErrModelPricePolicyOutOfBounds, "tenant token price without any bound must be rejected")
	var tenantRow TenantModelPricing
	assert.Error(t, f.db.Where("tenant_id = ? AND model_name = ?", f.dist.Id, modelName).First(&tenantRow).Error)

	// Per-call pricing has no Token unit price and remains exempt.
	_, err = UpsertTenantModelPricing(f.dist.Id, modelName, `{"ModelPrice":0.5}`, "", "")
	require.NoError(t, err)

	// Once every reachable Token item has an active bound the save succeeds.
	seedRevalidationPolicies(t, modelName, "100")
	_, err = UpsertTenantModelPricing(f.dist.Id, modelName, `{"ModelRatio":1.5}`, "", "")
	require.NoError(t, err)
}

func TestDisablingTokenPricePolicyRejectsReferencedSavedPrices(t *testing.T) {
	f := setupPhase05ModelTest(t)
	initRevalidationOptionMap(t)
	require.NoError(t, f.db.AutoMigrate(&ModelTokenPricePolicy{}))
	const modelName = "disable-bound-reval"
	addPhase05PublicModel(t, modelName, 1)
	seedRevalidationPricingOptions(t, modelName, 1, nil)
	seedRevalidationPolicies(t, modelName, "100")

	_, err := ReplaceModelTokenPricePolicies(modelName, []ModelTokenPricePolicyInput{
		{PriceItem: PriceItemPrompt, MinPrice: "0", MaxPrice: "100", Status: ModelTokenPricePolicyDisabled},
		{PriceItem: PriceItemCompletion, MinPrice: "0", MaxPrice: "100", Status: ModelTokenPricePolicyDisabled},
	})
	assert.ErrorIs(t, err, ErrModelPricePolicyOutOfBounds)

	rows, err := ListModelTokenPricePolicies(modelName)
	require.NoError(t, err)
	foundActive := false
	for _, row := range rows {
		if row.PriceItem == PriceItemPrompt {
			foundActive = row.Status == ModelTokenPricePolicyActive
		}
	}
	assert.True(t, foundActive, "failed disable must keep the bound active")
}

func TestRegisteredGroupRatioSettingOptionRevalidatesAndRollsBack(t *testing.T) {
	f := setupPhase05ModelTest(t)
	initRevalidationOptionMap(t)
	require.NoError(t, f.db.AutoMigrate(&ModelTokenPricePolicy{}))
	const modelName = "group-ratio-setting-reval"
	addPhase05PublicModel(t, modelName, 1)
	seedRevalidationPricingOptions(t, modelName, 0.2, nil)
	seedRevalidationPolicies(t, modelName, "2")

	previousGroupRatios := ratio_setting.GroupRatio2JSONString()
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(previousGroupRatios))
	})
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1}`))
	require.NoError(t, f.db.Create(&Option{Key: "group_ratio_setting.group_ratio", Value: `{"default":1}`}).Error)

	err := UpdateOption("group_ratio_setting.group_ratio", `{"default":20}`)
	assert.ErrorIs(t, err, ErrModelPricePolicyOutOfBounds)

	var stored Option
	require.NoError(t, f.db.Where("key = ?", "group_ratio_setting.group_ratio").First(&stored).Error)
	assert.JSONEq(t, `{"default":1}`, stored.Value)
	assert.EqualValues(t, 1, ratio_setting.GetGroupRatio("default"))

	require.NoError(t, UpdateOption("group_ratio_setting.group_ratio", `{"default":1.5}`))
	require.NoError(t, f.db.Where("key = ?", "group_ratio_setting.group_ratio").First(&stored).Error)
	assert.JSONEq(t, `{"default":1.5}`, stored.Value)
	assert.EqualValues(t, 1.5, ratio_setting.GetGroupRatio("default"))
}

func TestTenantPricingStoresValidatedConstraintVersion(t *testing.T) {
	f := setupPhase05ModelTest(t)
	initRevalidationOptionMap(t)
	require.NoError(t, f.db.AutoMigrate(&ModelTokenPricePolicy{}))
	const modelName = "constraint-version-reval"
	addPhase05PublicModel(t, modelName, 1)
	seedRevalidationPricingOptions(t, modelName, 0.2, nil)
	seedRevalidationPolicies(t, modelName, "10")

	first, err := UpsertTenantModelPricing(f.dist.Id, modelName, `{"ModelRatio":0.3}`, "", "stale-fingerprint")
	require.NoError(t, err)
	firstVersion, err := ModelTokenPricePolicyVersion(modelName)
	require.NoError(t, err)
	assert.Equal(t, firstVersion, first.ConstraintVersion)

	_, err = UpsertModelTokenPricePolicy(modelName, PriceItemPrompt, "0", "5", ModelTokenPricePolicyActive)
	require.NoError(t, err)
	updatedVersion, err := ModelTokenPricePolicyVersion(modelName)
	require.NoError(t, err)
	require.NotEqual(t, firstVersion, updatedVersion)

	second, err := UpsertTenantModelPricing(f.dist.Id, modelName, `{"ModelRatio":0.3}`, "", first.ConstraintVersion)
	require.NoError(t, err)
	assert.Equal(t, updatedVersion, second.ConstraintVersion, "stored fingerprint must come from this validation")
	var stored TenantModelPricing
	require.NoError(t, f.db.Where("tenant_id = ? AND model_name = ?", f.dist.Id, modelName).First(&stored).Error)
	assert.Equal(t, updatedVersion, stored.ConstraintVersion)
}
