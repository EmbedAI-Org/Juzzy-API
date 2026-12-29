package service

import (
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestPaymentReturnURLUsesSuppliedDefaultDashboardPath(t *testing.T) {
	previousAddress := system_setting.ServerAddress
	system_setting.ServerAddress = "https://dashboard.example.com/"
	t.Cleanup(func() { system_setting.ServerAddress = previousAddress })

	assert.Equal(t, "https://dashboard.example.com/wallet", PaymentReturnURL("/wallet"))
}

func TestPaymentReturnURLForTenantUsesActiveSiteOrigin(t *testing.T) {
	previousDB := model.DB
	previousAddress := system_setting.ServerAddress
	t.Cleanup(func() {
		model.DB = previousDB
		system_setting.ServerAddress = previousAddress
	})
	system_setting.ServerAddress = "https://platform.example.com/"

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Tenant{}, &model.TenantDomain{}, &model.User{}))
	model.DB = db

	platform := model.Tenant{Code: "platform", Type: model.TenantTypePlatform, Name: "Platform", PlatformName: "Platform Brand", Status: model.TenantStatusEnabled}
	require.NoError(t, db.Create(&platform).Error)
	assert.Equal(t, "https://platform.example.com/wallet", PaymentReturnURLForTenant(platform.Id, "/wallet"))

	tenant := model.Tenant{Code: "tenant-a", Type: model.TenantTypeDistributor, Name: "Tenant A", PlatformName: "Tenant A Brand", Status: model.TenantStatusEnabled}
	require.NoError(t, db.Create(&tenant).Error)
	domain := model.TenantDomain{TenantId: &tenant.Id, Host: "a.example.com", PublicOrigin: "https://a.example.com/", Purpose: model.TenantDomainPurposeSite, Status: model.TenantDomainStatusActive}
	require.NoError(t, db.Create(&domain).Error)
	require.NoError(t, db.Model(&tenant).Update("active_domain_id", domain.Id).Error)

	user := model.User{TenantId: tenant.Id, Username: "alice", Password: "hashed-password", Email: "alice@example.com"}
	require.NoError(t, db.Create(&user).Error)

	assert.Equal(t, "https://a.example.com/wallet", PaymentReturnURLForTenant(tenant.Id, "/wallet"))
	assert.Equal(t, "https://a.example.com/wallet", PaymentReturnURLForUser(user.Id, "/wallet"))
	assert.Equal(t, "Tenant A Brand", TenantBrandNameForUser(user.Id))
}
