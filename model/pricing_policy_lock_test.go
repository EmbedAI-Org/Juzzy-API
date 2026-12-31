package model

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func TestDeleteModelTokenPricePolicyRevalidatesSavedPrices(t *testing.T) {
	db := setupPricePolicyTestDB(t)
	const modelName = "policy-delete-model"
	require.NoError(t, db.Create(&Option{Key: "ModelRatio", Value: fmt.Sprintf(`{%q:0.5}`, modelName)}).Error)
	require.NoError(t, db.Create(&Option{Key: "CompletionRatio", Value: fmt.Sprintf(`{%q:2.5}`, modelName)}).Error)
	require.NoError(t, db.Create(&Option{Key: "ModelPrice", Value: `{}`}).Error)

	_, err := ReplaceModelTokenPricePolicies(modelName, []ModelTokenPricePolicyInput{
		{PriceItem: PriceItemPrompt, MinPrice: "0", MaxPrice: "100", Status: ModelTokenPricePolicyActive},
		{PriceItem: PriceItemCompletion, MinPrice: "0", MaxPrice: "100", Status: ModelTokenPricePolicyActive},
		{PriceItem: PriceItemCacheRead, MinPrice: "0", MaxPrice: "100", Status: ModelTokenPricePolicyActive},
		{PriceItem: PriceItemCacheCreate, MinPrice: "0", MaxPrice: "100", Status: ModelTokenPricePolicyActive},
		{PriceItem: PriceItemCacheCreate1h, MinPrice: "0", MaxPrice: "100", Status: ModelTokenPricePolicyActive},
		{PriceItem: PriceItemCacheCreate12h, MinPrice: "0", MaxPrice: "100", Status: ModelTokenPricePolicyActive},
		{PriceItem: PriceItemImage, MinPrice: "0", MaxPrice: "100", Status: ModelTokenPricePolicyActive},
		{PriceItem: PriceItemAudioInput, MinPrice: "0", MaxPrice: "100", Status: ModelTokenPricePolicyActive},
		{PriceItem: PriceItemAudioOutput, MinPrice: "0", MaxPrice: "100", Status: ModelTokenPricePolicyActive},
	})
	require.NoError(t, err)

	// Removing required p individually is always rejected.
	err = DeleteModelTokenPricePolicy(modelName, PriceItemPrompt)
	assert.ErrorIs(t, err, ErrModelPricePolicyInvalid)
	var policyCount int64
	require.NoError(t, db.Model(&ModelTokenPricePolicy{}).Where("model_name = ?", modelName).Count(&policyCount).Error)
	assert.EqualValues(t, 9, policyCount, "failed deletion must roll back")

	// Removing optional cr while a saved tenant override explicitly uses CacheRatio must fail and roll back.
	require.NoError(t, db.Model(&Option{}).Where("key = ?", "ModelRatio").Update("value", `{}`).Error)
	require.NoError(t, db.Model(&Option{}).Where("key = ?", "CompletionRatio").Update("value", `{}`).Error)
	_, err = UpsertTenantModelPricing(11, modelName, `{"ModelRatio":0.5,"CacheRatio":0.5}`, "", "")
	require.NoError(t, err)
	err = DeleteModelTokenPricePolicy(modelName, PriceItemCacheRead)
	assert.ErrorIs(t, err, ErrModelPricePolicyOutOfBounds)

	require.NoError(t, db.Where("tenant_id = ? AND model_name = ?", 11, modelName).Delete(&TenantModelPricing{}).Error)
	require.NoError(t, DeleteModelTokenPricePolicy(modelName, PriceItemCacheRead))
	require.NoError(t, db.Model(&ModelTokenPricePolicy{}).Where("model_name = ?", modelName).Count(&policyCount).Error)
	assert.EqualValues(t, 8, policyCount)
}

func openPricingPolicyMatrixDB(t *testing.T, dialect, dsn string) *gorm.DB {
	t.Helper()
	var driver gorm.Dialector
	switch dialect {
	case "sqlite":
		driver = sqlite.Open(filepath.Join(t.TempDir(), "pricing-lock.db") + "?_pragma=busy_timeout(10000)")
	case "mysql":
		driver = mysql.Open(dsn)
	case "postgres":
		driver = postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true})
	default:
		t.Fatalf("unsupported dialect %s", dialect)
	}
	db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "pricing_lock_test_"}})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	if dialect == "sqlite" {
		sqlDB.SetMaxOpenConns(1)
	} else {
		sqlDB.SetMaxOpenConns(8)
	}
	prevDB := DB
	prevType := common.MainDatabaseType()
	DB = db
	common.SetMainDatabaseType(common.DatabaseType(dialect))
	initCol()
	t.Cleanup(func() {
		DB = prevDB
		common.SetMainDatabaseType(prevType)
		initCol()
		_ = db.Migrator().DropTable(&SystemTask{}, &TenantModelPricing{}, &ModelTokenPricePolicy{}, &Option{})
		_ = sqlDB.Close()
	})
	require.NoError(t, db.AutoMigrate(&Option{}, &ModelTokenPricePolicy{}, &TenantModelPricing{}, &SystemTask{}))
	return db
}

func runPricingMutationRace(t *testing.T, db *gorm.DB) {
	t.Helper()
	const modelName = "pricing-lock-model"
	require.NoError(t, db.Create(&Option{Key: "ModelRatio", Value: fmt.Sprintf(`{%q:0.2}`, modelName)}).Error)
	require.NoError(t, db.Create(&Option{Key: "CompletionRatio", Value: fmt.Sprintf(`{%q:2.0}`, modelName)}).Error)
	require.NoError(t, db.Create(&Option{Key: "ModelPrice", Value: `{}`}).Error)
	_, err := ReplaceModelTokenPricePolicies(modelName, []ModelTokenPricePolicyInput{
		{PriceItem: PriceItemPrompt, MinPrice: "0", MaxPrice: "10", Status: ModelTokenPricePolicyActive},
		{PriceItem: PriceItemCompletion, MinPrice: "0", MaxPrice: "10", Status: ModelTokenPricePolicyActive},
		{PriceItem: PriceItemCacheRead, MinPrice: "0", MaxPrice: "10", Status: ModelTokenPricePolicyActive},
		{PriceItem: PriceItemCacheCreate, MinPrice: "0", MaxPrice: "10", Status: ModelTokenPricePolicyActive},
		{PriceItem: PriceItemCacheCreate1h, MinPrice: "0", MaxPrice: "10", Status: ModelTokenPricePolicyActive},
		{PriceItem: PriceItemCacheCreate12h, MinPrice: "0", MaxPrice: "10", Status: ModelTokenPricePolicyActive},
		{PriceItem: PriceItemImage, MinPrice: "0", MaxPrice: "10", Status: ModelTokenPricePolicyActive},
		{PriceItem: PriceItemAudioInput, MinPrice: "0", MaxPrice: "10", Status: ModelTokenPricePolicyActive},
		{PriceItem: PriceItemAudioOutput, MinPrice: "0", MaxPrice: "10", Status: ModelTokenPricePolicyActive},
	})
	require.NoError(t, err)
	_, err = UpsertTenantModelPricing(1, modelName, `{"ModelRatio":0.2}`, "", "")
	require.NoError(t, err)

	for iteration := 0; iteration < 5; iteration++ {
		_, err := UpsertModelTokenPricePolicy(modelName, PriceItemPrompt, "0", "10", "active")
		require.NoError(t, err)
		_, err = UpsertTenantModelPricing(1, modelName, `{"ModelRatio":0.2}`, "", "")
		require.NoError(t, err)

		start := make(chan struct{})
		var wg sync.WaitGroup
		var boundaryErr, tenantErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			// Tighten the prompt boundary to 0.5 CNY/M.
			_, boundaryErr = UpsertModelTokenPricePolicy(modelName, PriceItemPrompt, "0", "0.5", "active")
		}()
		go func() {
			defer wg.Done()
			<-start
			// Save a tenant price of 0.6 CNY/M, legal under the old bound only.
			_, tenantErr = UpsertTenantModelPricing(1, modelName, `{"ModelRatio":0.3}`, "", "")
		}()
		close(start)
		wg.Wait()

		assert.False(t, boundaryErr == nil && tenantErr == nil,
			"iteration %d: both the tightened boundary and the out-of-bound tenant price succeeded", iteration)
		assert.True(t, boundaryErr == nil || tenantErr == nil,
			"iteration %d: expected one serialized winner, got %v / %v", iteration, boundaryErr, tenantErr)

		var policy ModelTokenPricePolicy
		require.NoError(t, db.Where("model_name = ? AND price_item = ?", modelName, PriceItemPrompt).First(&policy).Error)
		var row TenantModelPricing
		require.NoError(t, db.Where("tenant_id = ? AND model_name = ?", 1, modelName).First(&row).Error)
		config, err := ParseTenantPriceConfig(row.PriceConfig)
		require.NoError(t, err)
		ratio, ok := config["ModelRatio"].(float64)
		require.True(t, ok)
		tenantPrice := ratio * 1_000_000 / float64(common.QuotaPerUnit)
		if boundaryErr == nil {
			assert.Equal(t, "0.500000", policy.MaxPrice)
			assert.LessOrEqual(t, tenantPrice, 0.5+1e-9, "tenant price must not exceed the saved boundary")
		}
		if tenantErr == nil {
			assert.InDelta(t, 0.6, tenantPrice, 1e-9)
			assert.Equal(t, "10.000000", policy.MaxPrice, "boundary tightening must fail against the new tenant price")
		}
	}
}

func TestPricingMutationSerializesBoundaryAndTenantPrice(t *testing.T) {
	for _, dialect := range []struct{ kind, env string }{
		{"sqlite", ""},
		{"mysql", "TEST_MYSQL_DSN"},
		{"postgres", "TEST_POSTGRES_DSN"},
	} {
		t.Run(dialect.kind, func(t *testing.T) {
			dsn := ""
			if dialect.env != "" {
				dsn = os.Getenv(dialect.env)
				if dsn == "" {
					t.Skip("set " + dialect.env + " to run this database")
				}
			}
			db := openPricingPolicyMatrixDB(t, dialect.kind, dsn)
			runPricingMutationRace(t, db)
		})
	}
}
