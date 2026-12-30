package model

import (
	"errors"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func createReserveTestUser(t *testing.T, quota int64) User {
	t.Helper()
	user := User{
		Username:    "reserve-user-" + common.GetRandomString(6),
		Password:    "unused-password-hash",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		AuthVersion: 1,
		Quota:       quota,
		AffCode:     "reserve-aff-" + common.GetRandomString(8),
	}
	require.NoError(t, DB.Create(&user).Error)
	return user
}

func createReserveTestToken(t *testing.T, remainQuota int64) Token {
	t.Helper()
	var owner User
	err := DB.Order("id").First(&owner).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		owner = createReserveTestUser(t, 0)
	} else {
		require.NoError(t, err)
	}
	token := Token{
		UserId:      owner.Id,
		TenantId:    owner.TenantId,
		Key:         "reserve-token-" + common.GetRandomString(8),
		Name:        "reserve-test",
		Status:      common.TokenStatusEnabled,
		ExpiredTime: -1,
		RemainQuota: remainQuota,
	}
	require.NoError(t, token.Insert())
	return token
}

func getUserQuotaFromDB(t *testing.T, id int) int64 {
	t.Helper()
	var user User
	require.NoError(t, DB.Select("quota").First(&user, id).Error)
	return user.Quota
}

func getTokenFromDB(t *testing.T, id int) Token {
	t.Helper()
	var token Token
	require.NoError(t, DB.First(&token, id).Error)
	return token
}

func resetBatchUpdateTestState(t *testing.T) {
	t.Helper()
	oldBatchEnabled := common.BatchUpdateEnabled
	common.BatchUpdateEnabled = false
	for i := range BatchUpdateTypeCount {
		batchUpdateLocks[i].Lock()
		batchUpdateStores[i] = make(map[int]int64)
		batchUpdateLocks[i].Unlock()
	}
	t.Cleanup(func() {
		common.BatchUpdateEnabled = oldBatchEnabled
		for i := range BatchUpdateTypeCount {
			batchUpdateLocks[i].Lock()
			batchUpdateStores[i] = make(map[int]int64)
			batchUpdateLocks[i].Unlock()
		}
	})
}

func TestTryReserveQuotaWithoutRedis(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)

	user := createReserveTestUser(t, 100)
	reserved, err := TryReserveUserQuota(user.Id, 60)
	require.NoError(t, err)
	assert.True(t, reserved)
	assert.EqualValues(t, 40, getUserQuotaFromDB(t, user.Id))

	reserved, err = TryReserveUserQuota(user.Id, 41)
	require.NoError(t, err)
	assert.False(t, reserved)
	assert.EqualValues(t, 40, getUserQuotaFromDB(t, user.Id))

	token := createReserveTestToken(t, 80)
	reserved, err = TryReserveTokenQuota(token.Id, token.Key, 25, false)
	require.NoError(t, err)
	assert.True(t, reserved)
	reloaded := getTokenFromDB(t, token.Id)
	assert.EqualValues(t, 55, reloaded.RemainQuota)
	assert.EqualValues(t, 25, reloaded.UsedQuota)

	reserved, err = TryReserveTokenQuota(token.Id, token.Key, 56, false)
	require.NoError(t, err)
	assert.False(t, reserved)
	assert.EqualValues(t, 55, getTokenFromDB(t, token.Id).RemainQuota)
}

func TestDatabaseReserveIgnoresRedisAndBatchQueue(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	useUserCacheMiniRedis(t)
	common.BatchUpdateEnabled = true

	user := createReserveTestUser(t, 10)
	require.NoError(t, populateUserCache(user))
	reserved, err := TryReserveUserQuota(user.Id, 8)
	require.NoError(t, err)
	assert.True(t, reserved)
	assert.EqualValues(t, 2, getUserQuotaFromDB(t, user.Id), "database is the authority even with Redis and batch enabled")

	reserved, err = TryReserveUserQuota(user.Id, 3)
	require.NoError(t, err)
	assert.False(t, reserved)
	assert.EqualValues(t, 2, getUserQuotaFromDB(t, user.Id))

	token := createReserveTestToken(t, 9)
	reserved, err = TryReserveTokenQuota(token.Id, token.Key, 7, false)
	require.NoError(t, err)
	assert.True(t, reserved)
	reserved, err = TryReserveTokenQuota(token.Id, token.Key, 3, false)
	require.NoError(t, err)
	assert.False(t, reserved)
	assert.EqualValues(t, 2, getTokenFromDB(t, token.Id).RemainQuota)

	batchUpdate()
	assert.EqualValues(t, 2, getUserQuotaFromDB(t, user.Id))
	reloadedToken := getTokenFromDB(t, token.Id)
	assert.EqualValues(t, 2, reloadedToken.RemainQuota)
	assert.EqualValues(t, 7, reloadedToken.UsedQuota)
	assert.Zero(t, pendingBatchDelta(BatchUpdateTypeUserQuota, user.Id))
	assert.Zero(t, pendingBatchDelta(BatchUpdateTypeTokenQuota, token.Id))
}

func TestBatchUpdateDoesNotQueueWalletCharges(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	common.BatchUpdateEnabled = true

	charge := common.MaxQuota / 2
	user := createReserveTestUser(t, common.MaxQuota)
	require.NoError(t, DecreaseUserQuota(user.Id, charge, false))
	require.NoError(t, DecreaseUserQuota(user.Id, charge, false))

	batchUpdate()
	assert.EqualValues(t, common.MaxQuota-2*charge, getUserQuotaFromDB(t, user.Id))
}

func TestDirectDecreasePreservesArrearsWithoutCrossingLowerBound(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)

	user := createReserveTestUser(t, 0)
	require.NoError(t, DecreaseUserQuota(user.Id, 10, false))
	assert.EqualValues(t, -10, getUserQuotaFromDB(t, user.Id))

	boundaryUser := createReserveTestUser(t, common.MinQuota+1)
	require.NoError(t, DecreaseUserQuota(boundaryUser.Id, 1, false))
	assert.EqualValues(t, common.MinQuota, getUserQuotaFromDB(t, boundaryUser.Id))
	require.ErrorIs(t, DecreaseUserQuota(boundaryUser.Id, 1, false), ErrWalletQuotaLimitExceeded)
	assert.EqualValues(t, common.MinQuota, getUserQuotaFromDB(t, boundaryUser.Id))
	require.ErrorIs(t, DecreaseUserQuota(boundaryUser.Id+1000, 1, false), gorm.ErrRecordNotFound)
}

func TestReservePreservesJavaScriptSafeBoundary(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	useUserCacheMiniRedis(t)

	user := createReserveTestUser(t, common.MaxQuota)
	reserved, err := TryReserveUserQuota(user.Id, common.MaxQuota-1)
	require.NoError(t, err)
	require.True(t, reserved)
	assert.EqualValues(t, 1, getUserQuotaFromDB(t, user.Id))

	token := createReserveTestToken(t, common.MaxQuota)
	reserved, err = TryReserveTokenQuota(token.Id, token.Key, common.MaxQuota-1, false)
	require.NoError(t, err)
	require.True(t, reserved)
	reloaded := getTokenFromDB(t, token.Id)
	assert.EqualValues(t, 1, reloaded.RemainQuota)
	assert.EqualValues(t, common.MaxQuota-1, reloaded.UsedQuota)

	reserved, err = TryReserveTokenQuota(token.Id, token.Key, 1, false)
	require.NoError(t, err)
	require.True(t, reserved)
	assert.Zero(t, getTokenFromDB(t, token.Id).RemainQuota)
}

func TestQuotaBoundsRejectDirectBatchAndCachedMutations(t *testing.T) {
	for _, mode := range []string{"direct", "batch", "cache"} {
		t.Run(mode, func(t *testing.T) {
			truncateTables(t)
			resetBatchUpdateTestState(t)
			common.BatchUpdateEnabled = mode == "batch"
			if mode == "cache" {
				useUserCacheMiniRedis(t)
			}

			token := createReserveTestToken(t, 1)
			require.NoError(t, DB.Model(&Token{}).Where("id = ?", token.Id).Update("used_quota", common.MaxQuota).Error)
			if mode == "cache" {
				_, err := GetTokenByKey(token.Key, true)
				require.NoError(t, err)
			}
			reserved, err := TryReserveTokenQuota(token.Id, token.Key, 1, false)
			assert.False(t, reserved)
			require.ErrorIs(t, err, ErrWalletQuotaLimitExceeded)
			stored := getTokenFromDB(t, token.Id)
			assert.EqualValues(t, 1, stored.RemainQuota)
			assert.EqualValues(t, common.MaxQuota, stored.UsedQuota)
			if mode == "cache" {
				cached, cacheErr := cacheGetTokenByKey(token.Key)
				require.NoError(t, cacheErr)
				assert.EqualValues(t, 1, cached.RemainQuota)
				assert.EqualValues(t, common.MaxQuota, cached.UsedQuota)
			}

			fullToken := createReserveTestToken(t, common.MaxQuota)
			if mode == "cache" {
				_, err = GetTokenByKey(fullToken.Key, true)
				require.NoError(t, err)
			}
			require.Error(t, IncreaseTokenQuota(fullToken.Id, fullToken.Key, 1))
			stored = getTokenFromDB(t, fullToken.Id)
			assert.EqualValues(t, common.MaxQuota, stored.RemainQuota)
			assert.Zero(t, stored.UsedQuota)
			if mode == "batch" {
				assert.Zero(t, pendingBatchDelta(BatchUpdateTypeTokenQuota, fullToken.Id))
			}

			user := createReserveTestUser(t, 10)
			require.NoError(t, DB.Model(&User{}).Where("id = ?", user.Id).Update("used_quota", common.MaxQuota).Error)
			UpdateUserUsedQuota(user.Id, 1)
			var storedUser User
			require.NoError(t, DB.First(&storedUser, user.Id).Error)
			assert.EqualValues(t, common.MaxQuota, storedUser.UsedQuota)
			if mode == "batch" {
				assert.Zero(t, pendingBatchDelta(BatchUpdateTypeUsedQuota, user.Id))
			}
		})
	}
}

func TestCacheDeltaRejectsWalletBoundaryWithoutChangingHash(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	useUserCacheMiniRedis(t)
	user := createReserveTestUser(t, common.MaxQuota)
	require.NoError(t, populateUserCache(user))
	result, err := cacheApplyUserQuotaDelta(user.Id, 1)
	require.NoError(t, err)
	assert.Equal(t, cacheQuotaLimit, result)
	cached, err := cacheGetUserBase(user.Id)
	require.NoError(t, err)
	assert.EqualValues(t, common.MaxQuota, cached.Quota)

	overrideUser := createReserveTestUser(t, common.MaxQuota-1)
	require.NoError(t, populateUserCache(overrideUser))
	result, err = cacheApplyUserQuotaDelta(overrideUser.Id, -2*common.MaxQuota+1)
	require.NoError(t, err)
	assert.Equal(t, cacheQuotaOK, result)
	overridden, err := cacheGetUserBase(overrideUser.Id)
	require.NoError(t, err)
	assert.EqualValues(t, common.MinQuota, overridden.Quota)

	token := createReserveTestToken(t, common.MaxQuota)
	_, err = GetTokenByKey(token.Key, true)
	require.NoError(t, err)
	result, err = cacheApplyTokenQuotaDelta(token.Id, token.Key, 1)
	require.NoError(t, err)
	assert.Equal(t, cacheQuotaLimit, result)
	cachedToken, err := cacheGetTokenByKey(token.Key)
	require.NoError(t, err)
	assert.EqualValues(t, common.MaxQuota, cachedToken.RemainQuota)
	assert.Zero(t, cachedToken.UsedQuota)
}

func TestBatchUpdateAccumulatorRejectsOverflow(t *testing.T) {
	resetBatchUpdateTestState(t)

	require.NoError(t, addNewRecord(BatchUpdateTypeUserQuota, 1, common.MaxQuota))
	require.ErrorIs(t, addNewRecord(BatchUpdateTypeUserQuota, 1, 1), ErrWalletQuotaLimitExceeded)
	batchUpdateLocks[BatchUpdateTypeUserQuota].Lock()
	assert.EqualValues(t, common.MaxQuota, batchUpdateStores[BatchUpdateTypeUserQuota][1])
	batchUpdateLocks[BatchUpdateTypeUserQuota].Unlock()

	batchUpdateLocks[BatchUpdateTypeUserQuota].Lock()
	batchUpdateStores[BatchUpdateTypeUserQuota] = make(map[int]int64)
	batchUpdateLocks[BatchUpdateTypeUserQuota].Unlock()
	require.NoError(t, addNewRecord(BatchUpdateTypeUserQuota, 1, common.MinQuota))
	require.ErrorIs(t, addNewRecord(BatchUpdateTypeUserQuota, 1, -1), ErrWalletQuotaLimitExceeded)
	batchUpdateLocks[BatchUpdateTypeUserQuota].Lock()
	assert.EqualValues(t, common.MinQuota, batchUpdateStores[BatchUpdateTypeUserQuota][1])
	batchUpdateLocks[BatchUpdateTypeUserQuota].Unlock()
}

func TestReserveFallsBackToDatabaseWhenRedisIsUnavailable(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	server := useUserCacheMiniRedis(t)

	user := createReserveTestUser(t, 20)
	require.NoError(t, populateUserCache(user))
	server.Close()

	// Redis 故障时降级为数据库条件更新：服务保持可用且不会超扣。
	reserved, err := TryReserveUserQuota(user.Id, 5)
	require.NoError(t, err)
	assert.True(t, reserved)
	assert.EqualValues(t, 15, getUserQuotaFromDB(t, user.Id))

	reserved, err = TryReserveUserQuota(user.Id, 16)
	require.NoError(t, err)
	assert.False(t, reserved)
	assert.EqualValues(t, 15, getUserQuotaFromDB(t, user.Id))
}

func TestSynchronousReserveCompensatesCacheWhenPersistenceFails(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	useUserCacheMiniRedis(t)

	user := createReserveTestUser(t, 10)
	require.NoError(t, populateUserCache(user))
	require.NoError(t, DB.Delete(&user).Error)

	reserved, err := TryReserveUserQuota(user.Id, 6)
	assert.False(t, reserved)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	cached, cacheErr := cacheGetUserBase(user.Id)
	require.NoError(t, cacheErr)
	assert.EqualValues(t, 10, cached.Quota)

	token := createReserveTestToken(t, 12)
	_, err = GetTokenByKey(token.Key, true)
	require.NoError(t, err)
	require.NoError(t, DB.Delete(&token).Error)
	reserved, err = TryReserveTokenQuota(token.Id, token.Key, 7, false)
	assert.False(t, reserved)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	cachedToken, cacheErr := cacheGetTokenByKey(token.Key)
	require.NoError(t, cacheErr)
	assert.EqualValues(t, 12, cachedToken.RemainQuota)
	assert.Zero(t, cachedToken.UsedQuota)
}

func TestTokenCacheInitPreservesLiveQuotaAndFenceBlocksStaleSnapshot(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	server := useUserCacheMiniRedis(t)

	token := createReserveTestToken(t, 100)
	loaded, err := GetTokenByKey(token.Key, true)
	require.NoError(t, err)
	stale := *loaded

	result, err := cacheApplyTokenQuotaDelta(token.Id, token.Key, -70)
	require.NoError(t, err)
	require.Equal(t, cacheQuotaOK, result)

	// 已存在的哈希只刷新 TTL：数据库快照不得覆盖已被原子预扣的余额。
	code, err := cacheInitToken(stale)
	require.NoError(t, err)
	assert.EqualValues(t, 2, code)
	cached, err := cacheGetTokenByKey(token.Key)
	require.NoError(t, err)
	assert.EqualValues(t, 30, cached.RemainQuota)

	// 变更期间：fence 删除缓存并拦截并发读者手中的过期快照。
	require.NoError(t, invalidateTokenCacheForMutation(token.Key))
	code, err = cacheInitToken(stale)
	require.NoError(t, err)
	assert.Zero(t, code, "the pre-mutation snapshot must not be published while fenced")
	_, err = cacheGetTokenByKey(token.Key)
	assert.Error(t, err)

	// fence 过期后可重新从数据库水合。
	server.FastForward(time.Duration(tokenCacheFenceSeconds+1) * time.Second)
	fresh, err := GetTokenByKey(token.Key, false)
	require.NoError(t, err)
	assert.EqualValues(t, 100, fresh.RemainQuota)
	cached, err = cacheGetTokenByKey(token.Key)
	require.NoError(t, err)
	assert.EqualValues(t, 100, cached.RemainQuota)
}

func TestReserveTokenQuotaUnlimitedBoundsAndOverflow(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)

	reserve := func(tokenID int, tenantID int64, quota int64) (bool, error) {
		var ok bool
		err := DB.Transaction(func(tx *gorm.DB) error {
			var reserveErr error
			ok, reserveErr = TryReserveTokenQuotaTx(tx, tokenID, tenantID, quota, true)
			return reserveErr
		})
		return ok, err
	}

	// used_quota + quota would exceed MaxQuota.
	token := createReserveTestToken(t, 100)
	require.NoError(t, DB.Model(&Token{}).Where("id = ?", token.Id).Update("used_quota", common.MaxQuota-5).Error)
	ok, err := reserve(token.Id, token.TenantId, 10)
	assert.False(t, ok)
	assert.ErrorIs(t, err, ErrWalletQuotaLimitExceeded)
	ok, err = TryReserveTokenQuota(token.Id, token.Key, 10, true)
	assert.False(t, ok)
	assert.ErrorIs(t, err, ErrWalletQuotaLimitExceeded, "the direct unlimited reservation path must enforce the same bounds")
	stored := getTokenFromDB(t, token.Id)
	assert.EqualValues(t, 100, stored.RemainQuota)
	assert.EqualValues(t, common.MaxQuota-5, stored.UsedQuota)

	// remain_quota would go below MinQuota (unlimited tokens may use the full
	// signed quota range, but cannot overflow past it).
	negative := createReserveTestToken(t, common.MinQuota+5)
	ok, err = reserve(negative.Id, negative.TenantId, 10)
	assert.False(t, ok)
	assert.ErrorIs(t, err, ErrWalletQuotaLimitExceeded)
	ok, err = TryReserveTokenQuota(negative.Id, negative.Key, 10, true)
	assert.False(t, ok)
	assert.ErrorIs(t, err, ErrWalletQuotaLimitExceeded)
	stored = getTokenFromDB(t, negative.Id)
	assert.EqualValues(t, common.MinQuota+5, stored.RemainQuota)

	// Reaching the exact MaxQuota boundary is allowed.
	boundary := createReserveTestToken(t, 100)
	require.NoError(t, DB.Model(&Token{}).Where("id = ?", boundary.Id).Update("used_quota", common.MaxQuota-10).Error)
	ok, err = reserve(boundary.Id, boundary.TenantId, 10)
	require.NoError(t, err)
	assert.True(t, ok)
	stored = getTokenFromDB(t, boundary.Id)
	assert.EqualValues(t, 90, stored.RemainQuota)
	assert.EqualValues(t, common.MaxQuota, stored.UsedQuota)

	// A missing token is still reported as not found rather than overflow.
	ok, err = reserve(987654321, 0, 10)
	assert.False(t, ok)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
}
