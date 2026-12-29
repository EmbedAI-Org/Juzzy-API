package model

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestSoftDeleteTenantRejectsConcurrentUserInsert(t *testing.T) {
	dsn := filepath.Join(t.TempDir(), "concurrency.db") + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_txlock=immediate"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(
		&Tenant{}, &TenantDomain{}, &TenantMember{}, &TenantOwnerInvitation{}, &TenantSetting{},
		&TenantSettlementScope{}, &TenantSettlementRule{}, &TenantSettlementBeneficiary{},
		&TenantSettlementRuleItem{}, &User{}, &UserSession{}, &UserAccessToken{}, &Token{},
		&AuthFlow{}, &TopUp{}, &SubscriptionOrder{}, &Setup{}, &Option{},
	))
	oldDB, oldLog := DB, LOG_DB
	oldMain, oldLogType := common.MainDatabaseType(), common.LogDatabaseType()
	oldRedis := common.RedisEnabled
	oldTenant := GetPlatformTenantId()
	DB, LOG_DB = db, db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	common.RedisEnabled = false
	platformTenantId.Store(0)
	t.Cleanup(func() {
		DB, LOG_DB = oldDB, oldLog
		common.SetDatabaseTypes(oldMain, oldLogType)
		common.RedisEnabled = oldRedis
		platformTenantId.Store(oldTenant)
	})
	require.NoError(t, InitPlatformData())

	tenant, _, err := CreateTenant(CreateTenantInput{
		Code: "concurrency", Type: TenantTypeComputeCenter, Name: "Concurrency",
		Prefix: "concurrency", RootDomain: "example.test",
	})
	require.NoError(t, err)
	invitation, err := CreateOwnerInvitation(tenant.Id, "owner@example.test", 1)
	require.NoError(t, err)
	_, err = ActivateOwnerInvitation(tenant.Id, invitation.Token, "Str0ngPass!2026", invitation.SiteHost)
	require.NoError(t, err)

	reached := make(chan struct{})
	release := make(chan struct{})
	require.NoError(t, db.Callback().Update().Before("gorm:update").Register("concurrency:barrier", func(tx *gorm.DB) {
		if tx.Statement.Table != "tenants" {
			return
		}
		close(reached)
		<-release
	}))
	t.Cleanup(func() {
		_ = db.Callback().Update().Remove("concurrency:barrier")
	})

	deleteErrCh := make(chan error, 1)
	go func() {
		deleteErrCh <- SoftDeleteTenant(tenant.Id, 1)
	}()
	select {
	case <-reached:
	case <-time.After(5 * time.Second):
		t.Fatal("soft delete did not reach tenant update")
	}

	insertErrCh := make(chan error, 1)
	go func() {
		user := User{
			TenantId: tenant.Id, Username: "concurrent", Email: "concurrent@example.test",
			Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Password: "Str0ngPass!2026",
		}
		insertErrCh <- db.Transaction(func(tx *gorm.DB) error {
			return user.InsertWithTx(tx, 0)
		})
	}()
	time.Sleep(300 * time.Millisecond)
	close(release)
	deleteErr := <-deleteErrCh
	insertErr := <-insertErrCh

	require.NoError(t, deleteErr)
	assert.ErrorIs(t, insertErr, ErrTenantNotFound)
	var live int64
	require.NoError(t, db.Unscoped().Model(&User{}).Where("tenant_id = ? AND username = ? AND deleted_at IS NULL", tenant.Id, "concurrent").Count(&live).Error)
	assert.Zero(t, live)
}
