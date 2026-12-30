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

// SyncTokenQuotaCacheDelta mirrors a committed token quota change into the
// read cache. Cache misses and Redis failures are harmless: the next read
// rebuilds the counters from the authoritative database row.
func SyncTokenQuotaCacheDelta(id int, key string, delta int64, operation string) {
	if !common.RedisEnabled || id <= 0 || key == "" || delta == 0 {
		return
	}
	if _, err := cacheApplyTokenQuotaDelta(id, key, delta); err != nil {
		common.SysLog(common.LogText("failed to sync %s delta to token quota cache: %s", operation, err.Error()))
	}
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
	if result.Error != nil || result.RowsAffected == 1 {
		return result.RowsAffected == 1, result.Error
	}
	var count int64
	if err := DB.Model(&User{}).Where("id = ?", id).Count(&count).Error; err != nil {
		return false, err
	}
	if count == 0 {
		return false, gorm.ErrRecordNotFound
	}
	return false, nil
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
// The database is the single funding authority: Redis never decides whether a
// reservation succeeds and batch updates never carry wallet quota.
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
	return reserveUserQuotaDB(id, quota)
}

// TryReserveUserQuotaForTenant scopes the conditional update to the user's
// tenant as well so cross-tenant ids can never reserve wallet quota.
func TryReserveUserQuotaForTenant(tenantID int64, id int, quota int64) (bool, error) {
	if tenantID <= 0 {
		return TryReserveUserQuota(id, quota)
	}
	if quota < 0 {
		return false, errors.New("quota cannot be negative")
	}
	if quota > common.MaxQuota {
		return false, ErrWalletQuotaLimitExceeded
	}
	if quota == 0 {
		return true, nil
	}
	result := DB.Model(&User{}).
		Where("id = ? AND tenant_id = ? AND quota >= ?", id, tenantID, quota).
		Update("quota", gorm.Expr("quota - ?", quota))
	if result.Error != nil || result.RowsAffected == 1 {
		return result.RowsAffected == 1, result.Error
	}
	var count int64
	if err := DB.Model(&User{}).Where("id = ? AND tenant_id = ?", id, tenantID).Count(&count).Error; err != nil {
		return false, err
	}
	if count == 0 {
		return false, gorm.ErrRecordNotFound
	}
	return false, nil
}

// TryReserveTokenQuota atomically checks and deducts a token quota from the
// database. Unlimited tokens skip the balance check but still update
// remain/used accounting.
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
		if err := DecreaseTokenQuota(id, key, quota); err != nil {
			return false, err
		}
		return true, nil
	}
	return reserveTokenQuotaDB(id, quota)
}

func reserveTokenQuotaTx(tx *gorm.DB, id int, tenantID int64, quota int64, unlimited bool) (bool, error) {
	if quota < 0 || quota > common.MaxQuota {
		return false, ErrWalletQuotaLimitExceeded
	}
	if quota == 0 {
		return true, nil
	}
	if unlimited {
		query := tx.Model(&Token{}).
			Where("id = ? AND remain_quota >= ? AND used_quota <= ?", id, common.MinQuota+quota, common.MaxQuota-quota)
		if tenantID > 0 {
			query = query.Where("tenant_id = ?", tenantID)
		}
		res := query.Updates(map[string]any{
			"remain_quota":  gorm.Expr("remain_quota - ?", quota),
			"used_quota":    gorm.Expr("used_quota + ?", quota),
			"accessed_time": common.GetTimestamp(),
		})
		if res.Error != nil {
			return false, res.Error
		}
		if res.RowsAffected == 1 {
			return true, nil
		}
		var count int64
		countQuery := tx.Model(&Token{}).Where("id = ?", id)
		if tenantID > 0 {
			countQuery = countQuery.Where("tenant_id = ?", tenantID)
		}
		if err := countQuery.Count(&count).Error; err != nil {
			return false, err
		}
		if count == 0 {
			return false, gorm.ErrRecordNotFound
		}
		return false, ErrWalletQuotaLimitExceeded
	}
	query := tx.Model(&Token{}).Where("id = ? AND remain_quota >= ? AND used_quota <= ?", id, quota, common.MaxQuota-quota)
	if tenantID > 0 {
		query = query.Where("tenant_id = ?", tenantID)
	}
	result := query.Updates(map[string]any{
		"remain_quota":  gorm.Expr("remain_quota - ?", quota),
		"used_quota":    gorm.Expr("used_quota + ?", quota),
		"accessed_time": common.GetTimestamp(),
	})
	if result.Error != nil || result.RowsAffected == 1 {
		return result.RowsAffected == 1, result.Error
	}
	var token Token
	if err := tx.Select("remain_quota", "used_quota").First(&token, id).Error; err != nil {
		return false, err
	}
	if token.RemainQuota >= quota {
		return false, ErrWalletQuotaLimitExceeded
	}
	return false, nil
}

// TryReserveTokenQuotaTx is the transaction-aware form used by the billing
// operation state machine so token, wallet lots and operation creation commit
// atomically.
func TryReserveTokenQuotaTx(tx *gorm.DB, id int, tenantID int64, quota int64, unlimited bool) (bool, error) {
	if tx == nil {
		return false, errors.New("transaction is required")
	}
	return reserveTokenQuotaTx(tx, id, tenantID, quota, unlimited)
}

// ApplyTokenQuotaDeltaTx applies a signed token quota delta inside tx, keeping
// remain_quota and used_quota in sync.
func ApplyTokenQuotaDeltaTx(tx *gorm.DB, id int, tenantID int64, delta int64) error {
	if tx == nil {
		return errors.New("transaction is required")
	}
	if delta == 0 {
		return nil
	}
	if delta > 0 {
		ok, err := reserveTokenQuotaTx(tx, id, tenantID, delta, true)
		if err != nil {
			return err
		}
		if !ok {
			return ErrWalletQuotaLimitExceeded
		}
		return nil
	}
	restore := -delta
	query := tx.Model(&Token{}).
		Where("id = ? AND remain_quota <= ? AND used_quota >= ?", id, common.MaxQuota-restore, restore)
	if tenantID > 0 {
		query = query.Where("tenant_id = ?", tenantID)
	}
	res := query.Updates(map[string]any{
		"remain_quota":  gorm.Expr("remain_quota + ?", restore),
		"used_quota":    gorm.Expr("used_quota - ?", restore),
		"accessed_time": common.GetTimestamp(),
	})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected != 1 {
		return ErrWalletQuotaLimitExceeded
	}
	return nil
}
