package model

import (
	"path/filepath"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestInitPlatformDataBackfillsLegacyChannelProviderTenant(t *testing.T) {
	dsn := filepath.Join(t.TempDir(), "legacy-channel.db")
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&Tenant{}, &TenantDomain{}, &TenantSettlementScope{}, &TenantSettlementRule{},
		&TenantSettlementBeneficiary{}, &TenantSettlementRuleItem{}, &Option{},
		&Channel{}, &ChannelInFlight{},
	))

	oldDB, oldLogDB := DB, LOG_DB
	oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
	oldTenantID := GetPlatformTenantId()
	DB, LOG_DB = db, db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	platformTenantId.Store(0)
	t.Cleanup(func() {
		DB, LOG_DB = oldDB, oldLogDB
		common.SetDatabaseTypes(oldMain, oldLog)
		platformTenantId.Store(oldTenantID)
		require.NoError(t, sqlDB.Close())
	})

	// Simulate a channel row created before provider ownership existed.
	legacy := &Channel{Name: "legacy", Key: "sk-legacy", Models: "gpt-4", Group: "default", Status: common.ChannelStatusEnabled}
	require.NoError(t, db.Session(&gorm.Session{SkipHooks: true}).Create(legacy).Error)
	require.Zero(t, legacy.ProviderTenantId)

	require.NoError(t, InitPlatformData())
	platformID := GetPlatformTenantId()
	require.NotZero(t, platformID)

	var reloaded Channel
	require.NoError(t, db.First(&reloaded, legacy.Id).Error)
	require.Equal(t, platformID, reloaded.ProviderTenantId)

	// A channel already owned by another provider must never be reassigned.
	center := Tenant{Code: "center1", Type: TenantTypeComputeCenter, Name: "Center", Status: TenantStatusEnabled}
	require.NoError(t, db.Create(&center).Error)
	owned := &Channel{Name: "owned", Key: "sk-owned", Models: "gpt-4", Group: "default", Status: 2, ProviderTenantId: center.Id}
	require.NoError(t, db.Session(&gorm.Session{SkipHooks: true}).Create(owned).Error)

	require.NoError(t, InitPlatformData())
	reloaded = Channel{}
	require.NoError(t, db.First(&reloaded, owned.Id).Error)
	require.Equal(t, center.Id, reloaded.ProviderTenantId)
}
