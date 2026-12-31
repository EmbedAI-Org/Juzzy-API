package model

import (
	"fmt"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupBatchPolicyTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	prevDB := DB
	prevType := common.MainDatabaseType()

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)

	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	DB = db
	require.NoError(t, db.AutoMigrate(
		&ModelTokenPricePolicy{},
		&TenantModelPricing{},
		&SystemTask{},
		&Option{},
	))

	t.Cleanup(func() {
		DB = prevDB
		common.SetMainDatabaseType(prevType)
		_ = sqlDB.Close()
	})
	return db
}

func TestReplaceModelTokenPricePoliciesRequiredOptionalAndAtomicRollback(t *testing.T) {
	setupBatchPolicyTestDB(t)
	const modelName = "Coria3.6"

	// 1. Missing required completion ("c") is rejected.
	_, err := ReplaceModelTokenPricePolicies(modelName, []ModelTokenPricePolicyInput{
		{PriceItem: PriceItemPrompt, MinPrice: "1", MaxPrice: "10", Status: ModelTokenPricePolicyActive},
	})
	require.ErrorIs(t, err, ErrModelPricePolicyInvalid)

	// 2. Required prompt ("p") cannot be disabled.
	_, err = ReplaceModelTokenPricePolicies(modelName, []ModelTokenPricePolicyInput{
		{PriceItem: PriceItemPrompt, MinPrice: "1", MaxPrice: "10", Status: ModelTokenPricePolicyDisabled},
		{PriceItem: PriceItemCompletion, MinPrice: "2", MaxPrice: "20", Status: ModelTokenPricePolicyActive},
	})
	require.ErrorIs(t, err, ErrModelPricePolicyInvalid)

	// 3. Save with required p & c only, optional cr left blank -> succeeds, does NOT fabricate cr row.
	rows, err := ReplaceModelTokenPricePolicies(modelName, []ModelTokenPricePolicyInput{
		{PriceItem: PriceItemPrompt, MinPrice: "1", MaxPrice: "10", Status: ModelTokenPricePolicyActive},
		{PriceItem: PriceItemCompletion, MinPrice: "2", MaxPrice: "20", Status: ModelTokenPricePolicyActive},
		{PriceItem: PriceItemCacheRead, MinPrice: "", MaxPrice: "", Status: ModelTokenPricePolicyActive},
	})
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.Equal(t, PriceItemCompletion, rows[0].PriceItem)
	assert.Equal(t, PriceItemPrompt, rows[1].PriceItem)

	// 4. Ratio pricing with only ModelRatio + CompletionRatio passes with only p & c bounds;
	//    explicit CacheRatio fails with missing price bound for cr.
	baseOnlyRanges, ok := TokenPriceRangesForPricingValues(modelName, PricingValues{
		"ModelRatio":      1.0, // 2.0 CNY/1M
		"CompletionRatio": 2.0, // 4.0 CNY/1M
	}, nil)
	require.True(t, ok)
	assert.Contains(t, baseOnlyRanges, PriceItemPrompt)
	assert.Contains(t, baseOnlyRanges, PriceItemCompletion)
	assert.NotContains(t, baseOnlyRanges, PriceItemCacheRead)
	_, err = ValidateTokenPriceRanges(modelName, baseOnlyRanges, true)
	require.NoError(t, err)

	withCacheRanges, ok := TokenPriceRangesForPricingValues(modelName, PricingValues{
		"ModelRatio":      1.0,
		"CompletionRatio": 2.0,
		"CacheRatio":      0.5,
	}, nil)
	require.True(t, ok)
	assert.Contains(t, withCacheRanges, PriceItemCacheRead)
	_, err = ValidateTokenPriceRanges(modelName, withCacheRanges, true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "price item cr: missing price bound")

	// 5. Partial invalid optional item rolls back entire batch (p/c must remain unchanged).
	_, err = ReplaceModelTokenPricePolicies(modelName, []ModelTokenPricePolicyInput{
		{PriceItem: PriceItemPrompt, MinPrice: "1.5", MaxPrice: "15", Status: ModelTokenPricePolicyActive},
		{PriceItem: PriceItemCompletion, MinPrice: "2.5", MaxPrice: "25", Status: ModelTokenPricePolicyActive},
		{PriceItem: PriceItemCacheRead, MinPrice: "5", MaxPrice: "1", Status: ModelTokenPricePolicyActive}, // invalid min > max
	})
	require.ErrorIs(t, err, ErrModelPricePolicyInvalid)

	afterFailed, err := ListModelTokenPricePolicies(modelName)
	require.NoError(t, err)
	require.Len(t, afterFailed, 2)
	assert.Equal(t, "1.000000", afterFailed[1].MinPrice)
	assert.Equal(t, "10.000000", afterFailed[1].MaxPrice)

	// 6. Optional cr configured then cleared with empty strings removes old row cleanly.
	withCR, err := ReplaceModelTokenPricePolicies(modelName, []ModelTokenPricePolicyInput{
		{PriceItem: PriceItemPrompt, MinPrice: "1", MaxPrice: "10", Status: ModelTokenPricePolicyActive},
		{PriceItem: PriceItemCompletion, MinPrice: "2", MaxPrice: "20", Status: ModelTokenPricePolicyActive},
		{PriceItem: PriceItemCacheRead, MinPrice: "0.1", MaxPrice: "2", Status: ModelTokenPricePolicyActive},
	})
	require.NoError(t, err)
	require.Len(t, withCR, 3)

	clearedCR, err := ReplaceModelTokenPricePolicies(modelName, []ModelTokenPricePolicyInput{
		{PriceItem: PriceItemPrompt, MinPrice: "1", MaxPrice: "10", Status: ModelTokenPricePolicyActive},
		{PriceItem: PriceItemCompletion, MinPrice: "2", MaxPrice: "20", Status: ModelTokenPricePolicyActive},
		{PriceItem: PriceItemCacheRead, MinPrice: "", MaxPrice: "", Status: ModelTokenPricePolicyActive},
	})
	require.NoError(t, err)
	require.Len(t, clearedCR, 2)
	for _, row := range clearedCR {
		assert.NotEqual(t, PriceItemCacheRead, row.PriceItem)
	}

	// 7. Real Option persistence path: Coria3.6 with only ModelRatio + CompletionRatio in Option
	// must NOT inject default CacheRatio/CreateCacheRatio/ImageRatio into bounds validation.
	db := DB
	require.NoError(t, db.Create(&Option{Key: "ModelRatio", Value: `{"Coria3.6":1}`}).Error)
	require.NoError(t, db.Create(&Option{Key: "CompletionRatio", Value: `{"Coria3.6":2}`}).Error)
	platformValues, _, err := ReadPlatformModelPricing(modelName)
	require.NoError(t, err)
	assert.Contains(t, platformValues, "ModelRatio")
	assert.Contains(t, platformValues, "CompletionRatio")
	assert.NotContains(t, platformValues, "CacheRatio")
	assert.NotContains(t, platformValues, "CreateCacheRatio")
	assert.NotContains(t, platformValues, "ImageRatio")

	// Re-saving [p, c] against real Option row succeeds!
	_, err = ReplaceModelTokenPricePolicies(modelName, []ModelTokenPricePolicyInput{
		{PriceItem: PriceItemPrompt, MinPrice: "1", MaxPrice: "10", Status: ModelTokenPricePolicyActive},
		{PriceItem: PriceItemCompletion, MinPrice: "2", MaxPrice: "20", Status: ModelTokenPricePolicyActive},
	})
	require.NoError(t, err)

	// 8. Legacy single-row Upsert/Delete cannot bypass model-level p/c integrity.
	_, err = UpsertModelTokenPricePolicy("HalfOnlyP", PriceItemPrompt, "1", "10", ModelTokenPricePolicyActive)
	require.ErrorIs(t, err, ErrModelPricePolicyInvalid)
	err = DeleteModelTokenPricePolicy(modelName, PriceItemPrompt)
	require.ErrorIs(t, err, ErrModelPricePolicyInvalid)

	// 9. Whole-group disable: allowed when no saved price references the model,
	//    rejected when p/c statuses disagree or when saved price exists.
	_, err = ReplaceModelTokenPricePolicies("DisableGroup", []ModelTokenPricePolicyInput{
		{PriceItem: PriceItemPrompt, MinPrice: "1", MaxPrice: "10", Status: ModelTokenPricePolicyDisabled},
		{PriceItem: PriceItemCompletion, MinPrice: "2", MaxPrice: "20", Status: ModelTokenPricePolicyDisabled},
	})
	require.NoError(t, err)

	// Disabling Coria3.6 while real Option price exists must fail and roll back.
	_, err = ReplaceModelTokenPricePolicies(modelName, []ModelTokenPricePolicyInput{
		{PriceItem: PriceItemPrompt, MinPrice: "1", MaxPrice: "10", Status: ModelTokenPricePolicyDisabled},
		{PriceItem: PriceItemCompletion, MinPrice: "2", MaxPrice: "20", Status: ModelTokenPricePolicyDisabled},
	})
	require.Error(t, err)
}
