package model

import (
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/pquerna/otp/totp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestTOTPSameStepConcurrentConsumptionOnlyOnce(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "twofa.db")+"?_txlock=immediate&_pragma=busy_timeout(5000)"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&TwoFA{}))
	oldDB, oldLog := DB, LOG_DB
	DB, LOG_DB = db, db
	t.Cleanup(func() { DB, LOG_DB = oldDB, oldLog })

	secret := "JBSWY3DPEHPK3PXP"
	record := &TwoFA{UserId: 42, Secret: secret, IsEnabled: true}
	require.NoError(t, db.Create(record).Error)

	now := time.Now()
	stepStart := time.Unix((now.Unix()/30)*30, 0)
	code, err := totp.GenerateCode(secret, stepStart)
	require.NoError(t, err)

	var wg sync.WaitGroup
	results := make(chan bool, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			candidate := TwoFA{Id: record.Id, UserId: record.UserId, Secret: record.Secret, IsEnabled: true}
			ok, err := candidate.ValidateTOTPAndUpdateUsage(code)
			if err != nil {
				results <- false
				return
			}
			results <- ok
		}()
	}
	wg.Wait()
	close(results)
	successes := 0
	for ok := range results {
		if ok {
			successes++
		}
	}
	assert.Equal(t, 1, successes, "the same TOTP time step may only be accepted once")

	// Replaying the same code fails.
	replay := TwoFA{Id: record.Id, UserId: record.UserId, Secret: secret, IsEnabled: true}
	ok, err := replay.ValidateTOTPAndUpdateUsage(code)
	require.NoError(t, err)
	assert.False(t, ok)

	// A code from a later step is still accepted.
	nextCode, err := totp.GenerateCode(secret, stepStart.Add(30*time.Second))
	require.NoError(t, err)
	var stored TwoFA
	require.NoError(t, db.First(&stored, record.Id).Error)
	ok, err = stored.ValidateTOTPAndUpdateUsage(nextCode)
	require.NoError(t, err)
	assert.True(t, ok)
	_ = common.RedisEnabled
}
