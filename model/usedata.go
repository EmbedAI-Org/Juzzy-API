package model

import (
	"fmt"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// QuotaData is an hourly usage aggregate. The aggregation key is
// (customer_tenant_id, provider_tenant_id, user_id, model_name, created_at,
// use_group, token_id, channel_id). Username and node_name are deliberately
// not part of the key: renaming a user or running on another node must not
// split buckets. created_at is the UTC hour bucket start (unix seconds).
type QuotaData struct {
	Id                  int    `json:"id" gorm:"primaryKey"`
	CustomerTenantId    int64  `json:"customer_tenant_id" gorm:"not null;default:0;uniqueIndex:ux_quota_data_bucket,priority:1"`
	ProviderTenantId    int64  `json:"provider_tenant_id" gorm:"not null;default:0;uniqueIndex:ux_quota_data_bucket,priority:2"`
	UserID              int    `json:"user_id" gorm:"not null;default:0;uniqueIndex:ux_quota_data_bucket,priority:3;index"`
	ModelName           string `json:"model_name" gorm:"size:64;not null;default:'';uniqueIndex:ux_quota_data_bucket,priority:4"`
	CreatedAt           int64  `json:"created_at" gorm:"bigint;not null;default:0;uniqueIndex:ux_quota_data_bucket,priority:5;index:idx_qdt_created_at"`
	UseGroup            string `json:"use_group" gorm:"size:64;not null;default:'';uniqueIndex:ux_quota_data_bucket,priority:6;index"`
	TokenID             int    `json:"token_id" gorm:"not null;default:0;uniqueIndex:ux_quota_data_bucket,priority:7;index"`
	ChannelID           int    `json:"channel_id" gorm:"not null;default:0;uniqueIndex:ux_quota_data_bucket,priority:8;index"`
	ChannelNameSnapshot string `json:"channel_name_snapshot" gorm:"size:128;not null;default:''"`
	Username            string `json:"username" gorm:"index:idx_qdt_model_user_name,priority:2;size:64;default:''"`
	NodeName            string `json:"node_name" gorm:"index;size:64;default:''"`
	TokenUsed           int    `json:"token_used" gorm:"default:0"`
	Count               int    `json:"count" gorm:"default:0"`
	Quota               int64  `json:"quota" gorm:"type:bigint;default:0"`
	CacheReadTokens     int64  `json:"cache_read_tokens" gorm:"default:0"`
	CacheCreationTokens int64  `json:"cache_creation_tokens" gorm:"default:0"`
}

type QuotaDataLogParams struct {
	CustomerTenantId    int64
	ProviderTenantId    int64
	UserID              int
	Username            string
	ModelName           string
	Quota               int64
	CreatedAt           int64
	TokenUsed           int
	CacheReadTokens     int64
	CacheCreationTokens int64
	UseGroup            string
	TokenID             int
	ChannelID           int
	ChannelName         string
	NodeName            string
}

var quotaDataBucketColumns = []clause.Column{
	{Name: "customer_tenant_id"},
	{Name: "provider_tenant_id"},
	{Name: "user_id"},
	{Name: "model_name"},
	{Name: "created_at"},
	{Name: "use_group"},
	{Name: "token_id"},
	{Name: "channel_id"},
}

func quotaDataBucketStart(unix int64) int64 {
	if unix <= 0 {
		unix = time.Now().Unix()
	}
	// Go remainder is negative for negative values; timestamps are positive.
	return unix - unix%3600
}

func UpdateQuotaData() {
	for {
		if common.DataExportEnabled {
			common.SysLog(common.LogText("updating dashboard data..."))
			SaveQuotaDataCache()
		}
		time.Sleep(time.Duration(common.DataExportInterval) * time.Minute)
	}
}

var CacheQuotaData = make(map[string]*QuotaData)
var CacheQuotaDataLock = sync.Mutex{}

func quotaDataCacheKey(q *QuotaData) string {
	return fmt.Sprintf("%d\x00%d\x00%d\x00%s\x00%d\x00%s\x00%d\x00%d",
		q.CustomerTenantId,
		q.ProviderTenantId,
		q.UserID,
		q.ModelName,
		q.CreatedAt,
		q.UseGroup,
		q.TokenID,
		q.ChannelID,
	)
}

func mergeQuotaData(target, incoming *QuotaData) {
	target.Count += incoming.Count
	target.Quota += incoming.Quota
	target.TokenUsed += incoming.TokenUsed
	target.CacheReadTokens += incoming.CacheReadTokens
	target.CacheCreationTokens += incoming.CacheCreationTokens
	if target.ChannelNameSnapshot == "" {
		target.ChannelNameSnapshot = incoming.ChannelNameSnapshot
	}
}

func logQuotaDataCache(quotaData *QuotaData) {
	key := quotaDataCacheKey(quotaData)
	if cached, ok := CacheQuotaData[key]; ok {
		mergeQuotaData(cached, quotaData)
		return
	}
	CacheQuotaData[key] = quotaData
}

func resolveQuotaTenantIds(params QuotaDataLogParams) (int64, int64, string) {
	customerTenantID := params.CustomerTenantId
	providerTenantID := params.ProviderTenantId
	channelName := params.ChannelName
	if customerTenantID == 0 && params.UserID > 0 && DB != nil {
		var user User
		if err := DB.Unscoped().Select("tenant_id").First(&user, params.UserID).Error; err == nil {
			customerTenantID = int64(user.TenantId)
		}
	}
	if providerTenantID == 0 && params.ChannelID > 0 && DB != nil {
		var channel Channel
		if err := DB.Unscoped().Select("provider_tenant_id", "name").First(&channel, params.ChannelID).Error; err == nil {
			providerTenantID = channel.ProviderTenantId
			if channelName == "" {
				channelName = channel.Name
			}
		}
	}
	return customerTenantID, providerTenantID, channelName
}

func LogQuotaData(params QuotaDataLogParams) {
	if params.ChannelID < 0 {
		return
	}
	if params.TokenID < 0 {
		params.TokenID = 0
	}
	customerTenantID, providerTenantID, channelName := resolveQuotaTenantIds(params)
	quotaData := &QuotaData{
		CustomerTenantId:    customerTenantID,
		ProviderTenantId:    providerTenantID,
		UserID:              params.UserID,
		Username:            params.Username,
		ModelName:           params.ModelName,
		CreatedAt:           quotaDataBucketStart(params.CreatedAt),
		UseGroup:            params.UseGroup,
		TokenID:             params.TokenID,
		ChannelID:           params.ChannelID,
		ChannelNameSnapshot: channelName,
		NodeName:            params.NodeName,
		Count:               1,
		Quota:               params.Quota,
		TokenUsed:           params.TokenUsed,
		CacheReadTokens:     max(0, params.CacheReadTokens),
		CacheCreationTokens: max(0, params.CacheCreationTokens),
	}

	CacheQuotaDataLock.Lock()
	defer CacheQuotaDataLock.Unlock()
	logQuotaDataCache(quotaData)
}

// quotaDataFlushAfterSwapHook is a test hook invoked after a flush claims its
// batch and before persistence, simulating writes that arrive mid-flush.
var quotaDataFlushAfterSwapHook func()

// FlushQuotaDataCache persists pending aggregates with atomic incremental
// upserts. Successfully persisted buckets are removed; failed buckets are
// merged back so a transient DB failure never loses increments and a retry
// never double counts.
func FlushQuotaDataCache() error {
	CacheQuotaDataLock.Lock()
	batch := CacheQuotaData
	CacheQuotaData = make(map[string]*QuotaData)
	CacheQuotaDataLock.Unlock()

	if len(batch) == 0 {
		return nil
	}
	if hook := quotaDataFlushAfterSwapHook; hook != nil {
		hook()
	}

	failed := make(map[string]*QuotaData)
	var firstErr error
	for key, row := range batch {
		if row == nil {
			continue
		}
		err := DB.Clauses(clause.OnConflict{
			Columns: quotaDataBucketColumns,
			DoUpdates: clause.Assignments(map[string]any{
				"count":                 gorm.Expr("quota_data.count + ?", row.Count),
				"quota":                 gorm.Expr("quota_data.quota + ?", row.Quota),
				"token_used":            gorm.Expr("quota_data.token_used + ?", row.TokenUsed),
				"cache_read_tokens":     gorm.Expr("quota_data.cache_read_tokens + ?", row.CacheReadTokens),
				"cache_creation_tokens": gorm.Expr("quota_data.cache_creation_tokens + ?", row.CacheCreationTokens),
			}),
		}).Create(row).Error
		if err != nil {
			failed[key] = row
			if firstErr == nil {
				firstErr = err
			}
		}
	}

	if len(failed) > 0 {
		CacheQuotaDataLock.Lock()
		for key, row := range failed {
			if _, ok := CacheQuotaData[key]; ok {
				logQuotaDataCache(row)
			} else {
				CacheQuotaData[key] = row
			}
		}
		CacheQuotaDataLock.Unlock()
	}
	if firstErr == nil {
		common.SysLog(common.LogText("saved dashboard data, %d records", len(batch)))
	}
	return firstErr
}

func SaveQuotaDataCache() {
	if err := FlushQuotaDataCache(); err != nil {
		common.SysError(common.LogText("flush quota data failed: %s", err.Error()))
	}
}

func GetQuotaDataByUsername(username string, startTime int64, endTime int64) (quotaData []*QuotaData, err error) {
	var quotaDatas []*QuotaData
	err = DB.Table("quota_data").
		Select("user_id, username, model_name, created_at, sum(count) as count, sum(quota) as quota, sum(token_used) as token_used, sum(cache_read_tokens) as cache_read_tokens, sum(cache_creation_tokens) as cache_creation_tokens").
		Where("username = ? and created_at >= ? and created_at <= ?", username, startTime, endTime).
		Group("user_id, username, model_name, created_at").
		Find(&quotaDatas).Error
	return quotaDatas, err
}

func GetQuotaDataByUserId(userId int, startTime int64, endTime int64) (quotaData []*QuotaData, err error) {
	var quotaDatas []*QuotaData
	err = DB.Table("quota_data").
		Select("customer_tenant_id, provider_tenant_id, user_id, model_name, created_at, sum(count) as count, sum(quota) as quota, sum(token_used) as token_used, sum(cache_read_tokens) as cache_read_tokens, sum(cache_creation_tokens) as cache_creation_tokens").
		Where("user_id = ? and created_at >= ? and created_at <= ?", userId, startTime, endTime).
		Group("customer_tenant_id, provider_tenant_id, user_id, model_name, created_at").
		Find(&quotaDatas).Error
	return quotaDatas, err
}

// GetQuotaDataByCustomerTenant returns hourly aggregates isolated to the
// customer tenant, optionally narrowed to a provider tenant.
func GetQuotaDataByCustomerTenant(customerTenantID int64, providerTenantID int64, startTime int64, endTime int64) ([]*QuotaData, error) {
	var quotaDatas []*QuotaData
	query := DB.Table("quota_data").
		Select("customer_tenant_id, provider_tenant_id, user_id, model_name, created_at, use_group, token_id, channel_id, MAX(channel_name_snapshot) as channel_name_snapshot, sum(count) as count, sum(quota) as quota, sum(token_used) as token_used, sum(cache_read_tokens) as cache_read_tokens, sum(cache_creation_tokens) as cache_creation_tokens").
		Where("customer_tenant_id = ? and created_at >= ? and created_at <= ?", customerTenantID, startTime, endTime)
	if providerTenantID > 0 {
		query = query.Where("provider_tenant_id = ?", providerTenantID)
	}
	err := query.Group("customer_tenant_id, provider_tenant_id, user_id, model_name, created_at, use_group, token_id, channel_id").
		Order("created_at ASC").
		Find(&quotaDatas).Error
	return quotaDatas, err
}

func GetQuotaDataGroupByUser(startTime int64, endTime int64) (quotaData []*QuotaData, err error) {
	var quotaDatas []*QuotaData
	err = DB.Table("quota_data").
		Select("customer_tenant_id, provider_tenant_id, user_id, username, created_at, sum(count) as count, sum(quota) as quota, sum(token_used) as token_used, sum(cache_read_tokens) as cache_read_tokens, sum(cache_creation_tokens) as cache_creation_tokens").
		Where("created_at >= ? and created_at <= ?", startTime, endTime).
		Group("customer_tenant_id, provider_tenant_id, user_id, username, created_at").
		Find(&quotaDatas).Error
	return quotaDatas, err
}

func GetAllQuotaDates(startTime int64, endTime int64, username string) (quotaData []*QuotaData, err error) {
	if username != "" {
		return GetQuotaDataByUsername(username, startTime, endTime)
	}
	var quotaDatas []*QuotaData
	err = DB.Table("quota_data").Select("model_name, sum(count) as count, sum(quota) as quota, sum(token_used) as token_used, sum(cache_read_tokens) as cache_read_tokens, sum(cache_creation_tokens) as cache_creation_tokens, created_at").Where("created_at >= ? and created_at <= ?", startTime, endTime).Group("model_name, created_at").Find(&quotaDatas).Error
	return quotaDatas, err
}

// GetQuotaDataFromLogsByClientSource aggregates consumption logs filtered by
// client_source (e.g. "playground") into UTC hourly QuotaData buckets without
// altering the quota_data table unique key.
func GetQuotaDataFromLogsByClientSource(customerTenantID int64, userID int, username string, clientSource string, startTime int64, endTime int64) ([]*QuotaData, error) {
	logDB := LOG_DB
	if logDB == nil {
		logDB = DB
	}
	if logDB == nil {
		return []*QuotaData{}, nil
	}
	const hourBucket = "created_at - (created_at % 3600)"
	query := logDB.Table("logs").
		Where("type = ? AND client_source = ?", LogTypeConsume, clientSource)
	if customerTenantID > 0 {
		query = query.Where("customer_tenant_id = ?", customerTenantID)
	}
	if userID > 0 {
		query = query.Where("user_id = ?", userID)
	}
	if username != "" {
		query = query.Where("username = ?", username)
	}
	if startTime > 0 {
		query = query.Where("created_at >= ?", startTime)
	}
	if endTime > 0 {
		query = query.Where("created_at <= ?", endTime)
	}

	var quotaDatas []*QuotaData
	var err error
	if userID > 0 || username != "" {
		err = query.
			Select("customer_tenant_id, provider_tenant_id, user_id, username, model_name, " + hourBucket + " AS created_at, COUNT(*) AS count, COALESCE(SUM(quota), 0) AS quota, COALESCE(SUM(prompt_tokens + completion_tokens), 0) AS token_used").
			Group("customer_tenant_id, provider_tenant_id, user_id, username, model_name, " + hourBucket).
			Order("created_at ASC").
			Find(&quotaDatas).Error
	} else {
		err = query.
			Select("customer_tenant_id, provider_tenant_id, model_name, " + hourBucket + " AS created_at, COUNT(*) AS count, COALESCE(SUM(quota), 0) AS quota, COALESCE(SUM(prompt_tokens + completion_tokens), 0) AS token_used").
			Group("customer_tenant_id, provider_tenant_id, model_name, " + hourBucket).
			Order("created_at ASC").
			Find(&quotaDatas).Error
	}
	return quotaDatas, err
}
