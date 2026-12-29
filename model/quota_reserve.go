package model

import (
	"context"
	"errors"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

type cacheQuotaResult int

const (
	cacheQuotaInsufficient cacheQuotaResult = iota
	cacheQuotaOK
	cacheQuotaMiss
	cacheQuotaLimit
)

const userQuotaReserveScript = `
if tonumber(redis.call('HGET', KEYS[1], 'Id') or '0') ~= tonumber(ARGV[2])
  or tonumber(redis.call('HGET', KEYS[1], 'CacheSchema') or '0') ~= tonumber(ARGV[3])
  or redis.call('HEXISTS', KEYS[1], 'Quota') == 0 then
  return -1
end
local function unsignedDecimal(value)
  value = tostring(value)
  if string.sub(value, 1, 1) == '-' then return nil end
  value = string.gsub(value, '^0+', '')
  if value == '' then return '0' end
  return value
end
local function greaterOrEqual(left, right)
  left, right = unsignedDecimal(left), unsignedDecimal(right)
  if left == nil or right == nil then return false end
  if #left ~= #right then return #left > #right end
  return left >= right
end
local quota = redis.call('HGET', KEYS[1], 'Quota') or '0'
if not greaterOrEqual(quota, ARGV[1]) then
  return 0
end
redis.call('HINCRBY', KEYS[1], 'Quota', '-'..ARGV[1])
return 1`

const quotaDecimalCompareScript = `
local function decimalParts(value)
  value = tostring(value)
  local sign = 1
  if string.sub(value, 1, 1) == '-' then
    sign = -1
    value = string.sub(value, 2)
  end
  value = string.gsub(value, '^0+', '')
  if value == '' then value = '0'; sign = 1 end
  return sign, value
end
local function compareDecimal(left, right)
  local leftSign, leftNumber = decimalParts(left)
  local rightSign, rightNumber = decimalParts(right)
  if leftSign ~= rightSign then return leftSign < rightSign and -1 or 1 end
  if #leftNumber ~= #rightNumber then
    local result = #leftNumber < #rightNumber and -1 or 1
    return leftSign > 0 and result or -result
  end
  if leftNumber == rightNumber then return 0 end
  local result = leftNumber < rightNumber and -1 or 1
  return leftSign > 0 and result or -result
end
`

const userQuotaDeltaScript = quotaDecimalCompareScript + `
if tonumber(redis.call('HGET', KEYS[1], 'Id') or '0') ~= tonumber(ARGV[2])
  or tonumber(redis.call('HGET', KEYS[1], 'CacheSchema') or '0') ~= tonumber(ARGV[3])
  or redis.call('HEXISTS', KEYS[1], 'Quota') == 0 then
  return -1
end
local quota = redis.call('HGET', KEYS[1], 'Quota')
if compareDecimal(quota, ARGV[4]) < 0 or compareDecimal(quota, ARGV[5]) > 0 then
  return -2
end
redis.call('HINCRBY', KEYS[1], 'Quota', ARGV[1])
return 1`

const tokenQuotaReserveScript = quotaDecimalCompareScript + `
if tonumber(redis.call('HGET', KEYS[1], 'Id') or '0') ~= tonumber(ARGV[2])
  or redis.call('HEXISTS', KEYS[1], 'RemainQuota') == 0
  or redis.call('HEXISTS', KEYS[1], 'UsedQuota') == 0 then
  return -1
end
local function unsignedDecimal(value)
  value = tostring(value)
  if string.sub(value, 1, 1) == '-' then return nil end
  value = string.gsub(value, '^0+', '')
  if value == '' then return '0' end
  return value
end
local function greaterOrEqual(left, right)
  left, right = unsignedDecimal(left), unsignedDecimal(right)
  if left == nil or right == nil then return false end
  if #left ~= #right then return #left > #right end
  return left >= right
end
local remain = redis.call('HGET', KEYS[1], 'RemainQuota') or '0'
if not greaterOrEqual(remain, ARGV[1]) then
  return 0
end
local used = redis.call('HGET', KEYS[1], 'UsedQuota') or '0'
if compareDecimal(used, ARGV[4]) > 0 or compareDecimal(used, ARGV[5]) < 0 then
  return -2
end
redis.call('HINCRBY', KEYS[1], 'RemainQuota', '-'..ARGV[1])
redis.call('HINCRBY', KEYS[1], 'UsedQuota', ARGV[1])
redis.call('HSET', KEYS[1], 'AccessedTime', ARGV[3])
return 1`

const tokenQuotaDeltaScript = quotaDecimalCompareScript + `
if tonumber(redis.call('HGET', KEYS[1], 'Id') or '0') ~= tonumber(ARGV[2])
  or redis.call('HEXISTS', KEYS[1], 'RemainQuota') == 0
  or redis.call('HEXISTS', KEYS[1], 'UsedQuota') == 0 then
  return -1
end
local remain = redis.call('HGET', KEYS[1], 'RemainQuota')
local used = redis.call('HGET', KEYS[1], 'UsedQuota')
if compareDecimal(remain, ARGV[3]) < 0 or compareDecimal(remain, ARGV[4]) > 0
  or compareDecimal(used, ARGV[5]) < 0 or compareDecimal(used, ARGV[6]) > 0 then
  return -2
end
local delta = ARGV[1]
local inverse = string.sub(delta, 1, 1) == '-' and string.sub(delta, 2) or '-'..delta
redis.call('HINCRBY', KEYS[1], 'RemainQuota', delta)
redis.call('HINCRBY', KEYS[1], 'UsedQuota', inverse)
redis.call('HSET', KEYS[1], 'AccessedTime', ARGV[7])
return 1`

func quotaResultFromLua(result int, err error) (cacheQuotaResult, error) {
	if err != nil {
		return cacheQuotaMiss, err
	}
	switch result {
	case 1:
		return cacheQuotaOK, nil
	case 0:
		return cacheQuotaInsufficient, nil
	case -2:
		return cacheQuotaLimit, nil
	default:
		return cacheQuotaMiss, nil
	}
}

func withQuotaDeltaBounds(query *gorm.DB, column string, delta int64) (*gorm.DB, error) {
	if err := common.ValidateWalletQuota(delta); err != nil {
		return query, err
	}
	return query.Where(column+" >= ? AND "+column+" <= ?", common.MinQuota-delta, common.MaxQuota-delta), nil
}

func validateQuotaDeltaSequence(current int64, deltas ...int64) error {
	if err := common.ValidateWalletQuota(current); err != nil {
		return err
	}
	for _, delta := range deltas {
		if err := common.ValidateWalletQuota(delta); err != nil {
			return err
		}
		if (delta > 0 && current > common.MaxQuota-delta) || (delta < 0 && current < common.MinQuota-delta) {
			return ErrWalletQuotaLimitExceeded
		}
		current += delta
	}
	return nil
}

func pendingBatchDelta(type_ int, id int) int64 {
	batchUpdateLocks[type_].Lock()
	defer batchUpdateLocks[type_].Unlock()
	return batchUpdateStores[type_][id]
}

func enqueueTokenQuotaDelta(id int, delta int64) error {
	if DB == nil {
		return addNewRecord(BatchUpdateTypeTokenQuota, id, delta)
	}
	var token Token
	if err := DB.Select("remain_quota", "used_quota").First(&token, id).Error; err != nil {
		return err
	}
	pending := pendingBatchDelta(BatchUpdateTypeTokenQuota, id)
	if err := validateQuotaDeltaSequence(token.RemainQuota, pending, delta); err != nil {
		return err
	}
	if err := validateQuotaDeltaSequence(token.UsedQuota, -pending, -delta); err != nil {
		return err
	}
	return addNewRecord(BatchUpdateTypeTokenQuota, id, delta)
}

func enqueueUserQuotaDelta(id int, delta int64) error {
	return enqueueUserCounterDelta(id, BatchUpdateTypeUserQuota, "quota", delta)
}

func enqueueUserCounterDelta(id int, type_ int, column string, delta int64) error {
	if DB == nil {
		return addNewRecord(type_, id, delta)
	}
	var current int64
	result := DB.Model(&User{}).Where("id = ?", id).Select(column).Scan(&current)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return gorm.ErrRecordNotFound
	}
	pending := pendingBatchDelta(type_, id)
	if err := validateQuotaDeltaSequence(current, pending, delta); err != nil {
		return err
	}
	return addNewRecord(type_, id, delta)
}

func cacheTryReserveUserQuota(userID int, amount int64) (cacheQuotaResult, error) {
	result, err := common.RDB.Eval(context.Background(), userQuotaReserveScript,
		[]string{getUserCacheKey(userID)}, amount, userID, userCacheSchemaVersion).Int()
	return quotaResultFromLua(result, err)
}

func cacheApplyUserQuotaDelta(userID int, delta int64) (cacheQuotaResult, error) {
	// Administrative overrides can legitimately move from one wallet boundary
	// to the other, so their committed difference may exceed MaxQuota even
	// though both the old and new balances are valid. Only the resulting value
	// needs a bounds check; the one-sided formulas also avoid int64 overflow.
	lower, upper := common.MinQuota, common.MaxQuota
	if delta > 0 {
		upper = common.MaxQuota - delta
	} else if delta < 0 {
		lower = common.MinQuota - delta
	}
	result, err := common.RDB.Eval(context.Background(), userQuotaDeltaScript,
		[]string{getUserCacheKey(userID)}, delta, userID, userCacheSchemaVersion, lower, upper).Int()
	return quotaResultFromLua(result, err)
}

func cacheTryReserveTokenQuota(id int, key string, amount int64) (cacheQuotaResult, error) {
	if amount < 0 || amount > common.MaxQuota {
		return cacheQuotaLimit, ErrWalletQuotaLimitExceeded
	}
	result, err := common.RDB.Eval(context.Background(), tokenQuotaReserveScript,
		[]string{getTokenCacheKey(key)}, amount, id, common.GetTimestamp(), common.MaxQuota-amount, common.MinQuota).Int()
	return quotaResultFromLua(result, err)
}

func cacheApplyTokenQuotaDelta(id int, key string, delta int64) (cacheQuotaResult, error) {
	if err := common.ValidateWalletQuota(delta); err != nil {
		return cacheQuotaLimit, err
	}
	result, err := common.RDB.Eval(context.Background(), tokenQuotaDeltaScript,
		[]string{getTokenCacheKey(key)}, delta, id,
		common.MinQuota-delta, common.MaxQuota-delta,
		common.MinQuota+delta, common.MaxQuota+delta, common.GetTimestamp()).Int()
	return quotaResultFromLua(result, err)
}

// persistUserQuotaDelta 把已在缓存侧预扣成功的增量落库；批量模式下入队，
// 直写模式下要求行存在（用户已删除时报错，交由调用方补偿缓存）。
func persistUserQuotaDelta(id int, delta int64) error {
	if common.BatchUpdateEnabled {
		return enqueueUserQuotaDelta(id, delta)
	}
	query, err := withQuotaDeltaBounds(DB.Model(&User{}).Where("id = ?", id), "quota", delta)
	if err != nil {
		return err
	}
	result := query.Update("quota", gorm.Expr("quota + ?", delta))
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func persistTokenQuotaDelta(id int, delta int64) error {
	if common.BatchUpdateEnabled {
		return enqueueTokenQuotaDelta(id, delta)
	}
	return applyTokenQuotaDeltaDB(id, delta)
}

func applyTokenQuotaDeltaDB(id int, delta int64) error {
	query := DB.Model(&Token{}).Where("id = ?", id)
	var err error
	query, err = withQuotaDeltaBounds(query, "remain_quota", delta)
	if err != nil {
		return err
	}
	query, err = withQuotaDeltaBounds(query, "used_quota", -delta)
	if err != nil {
		return err
	}
	result := query.Updates(map[string]any{
		"remain_quota":  gorm.Expr("remain_quota + ?", delta),
		"used_quota":    gorm.Expr("used_quota - ?", delta),
		"accessed_time": common.GetTimestamp(),
	})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		var count int64
		if err := DB.Model(&Token{}).Where("id = ?", id).Count(&count).Error; err != nil {
			return err
		}
		if count == 0 {
			return gorm.ErrRecordNotFound
		}
		return ErrWalletQuotaLimitExceeded
	}
	return nil
}

func reserveUserQuotaDB(id int, quota int64) (bool, error) {
	result := DB.Model(&User{}).
		Where("id = ? AND quota >= ?", id, quota).
		Update("quota", gorm.Expr("quota - ?", quota))
	return result.RowsAffected == 1, result.Error
}

func reserveTokenQuotaDB(id int, quota int64) (bool, error) {
	if quota < 0 || quota > common.MaxQuota {
		return false, ErrWalletQuotaLimitExceeded
	}
	result := DB.Model(&Token{}).
		Where("id = ? AND remain_quota >= ? AND used_quota <= ?", id, quota, common.MaxQuota-quota).
		Updates(map[string]any{
			"remain_quota":  gorm.Expr("remain_quota - ?", quota),
			"used_quota":    gorm.Expr("used_quota + ?", quota),
			"accessed_time": common.GetTimestamp(),
		})
	if result.Error != nil || result.RowsAffected == 1 {
		return result.RowsAffected == 1, result.Error
	}
	var token Token
	if err := DB.Select("remain_quota", "used_quota").First(&token, id).Error; err != nil {
		return false, err
	}
	if token.RemainQuota >= quota {
		return false, ErrWalletQuotaLimitExceeded
	}
	return false, nil
}

// TryReserveUserQuota atomically checks and deducts a user's wallet quota.
// 缓存命中时以缓存余额为准（避免批量模式下过期的数据库余额放大并发超扣）；
// Redis 异常或水合失败时降级为数据库条件更新，保证服务可用。
func TryReserveUserQuota(id int, quota int64) (bool, error) {
	if quota < 0 {
		return false, errors.New("quota cannot be negative")
	}
	if quota > common.MaxQuota {
		return false, ErrWalletQuotaLimitExceeded
	}
	if quota == 0 {
		return true, nil
	}
	if !common.RedisEnabled {
		return reserveUserQuotaDB(id, quota)
	}

	result, err := cacheTryReserveUserQuota(id, int64(quota))
	if err == nil && result == cacheQuotaMiss {
		if _, hydrateErr := GetUserCache(id); hydrateErr == nil {
			result, err = cacheTryReserveUserQuota(id, int64(quota))
		}
	}
	if err != nil || result == cacheQuotaMiss {
		if err != nil {
			common.SysLog(common.LogText("user quota cache reserve unavailable, falling back to database: %s", err.Error()))
		}
		return reserveUserQuotaDB(id, quota)
	}
	if result == cacheQuotaLimit {
		return false, ErrWalletQuotaLimitExceeded
	}
	if result == cacheQuotaInsufficient {
		return false, nil
	}
	if err = persistUserQuotaDelta(id, -quota); err != nil {
		compensated, compensateErr := cacheApplyUserQuotaDelta(id, int64(quota))
		if compensateErr != nil || compensated != cacheQuotaOK {
			common.SysError(common.LogText("failed to compensate reserved user quota: result=%d error=%v", compensated, compensateErr))
		}
		return false, err
	}
	return true, nil
}

// TryReserveTokenQuota atomically checks and deducts a token quota. Unlimited
// tokens skip the balance check but still update remain/used accounting.
func TryReserveTokenQuota(id int, key string, quota int64, unlimited bool) (bool, error) {
	if quota < 0 {
		return false, errors.New("quota cannot be negative")
	}
	if quota > common.MaxQuota {
		return false, ErrWalletQuotaLimitExceeded
	}
	if quota == 0 {
		return true, nil
	}
	if unlimited {
		return true, DecreaseTokenQuota(id, key, quota)
	}
	if !common.RedisEnabled {
		return reserveTokenQuotaDB(id, quota)
	}

	result, err := cacheTryReserveTokenQuota(id, key, int64(quota))
	if err == nil && result == cacheQuotaMiss {
		if _, hydrateErr := GetTokenByKey(key, true); hydrateErr == nil {
			result, err = cacheTryReserveTokenQuota(id, key, int64(quota))
		}
	}
	if err != nil || result == cacheQuotaMiss {
		if err != nil {
			common.SysLog(common.LogText("token quota cache reserve unavailable, falling back to database: %s", err.Error()))
		}
		return reserveTokenQuotaDB(id, quota)
	}
	if result == cacheQuotaLimit {
		return false, ErrWalletQuotaLimitExceeded
	}
	if result == cacheQuotaInsufficient {
		return false, nil
	}
	if err = persistTokenQuotaDelta(id, -quota); err != nil {
		compensated, compensateErr := cacheApplyTokenQuotaDelta(id, key, int64(quota))
		if compensateErr != nil || compensated != cacheQuotaOK {
			common.SysError(common.LogText("failed to compensate reserved token quota: result=%d error=%v", compensated, compensateErr))
		}
		return false, err
	}
	return true, nil
}
