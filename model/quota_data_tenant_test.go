package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func resetQuotaDataState() {
	CacheQuotaDataLock.Lock()
	CacheQuotaData = make(map[string]*QuotaData)
	CacheQuotaDataLock.Unlock()
	quotaDataFlushAfterSwapHook = nil
}

func TestQuotaDataAtomicUpsert(t *testing.T) {
	_ = setupPhase05ModelTest(t)
	resetQuotaDataState()
	t.Cleanup(resetQuotaDataState)

	base := int64(1700000000) // arbitrary hour boundary? floor below
	hourStart := quotaDataBucketStart(base)
	assert.Equal(t, int64(0), hourStart%3600)

	// Two nodes flush the same hour bucket: increments accumulate in one row.
	LogQuotaData(QuotaDataLogParams{CustomerTenantId: 11, ProviderTenantId: 22, UserID: 7, Username: "alice", ModelName: "m", Quota: 100, CreatedAt: hourStart + 10})
	LogQuotaData(QuotaDataLogParams{CustomerTenantId: 11, ProviderTenantId: 22, UserID: 7, Username: "alice", ModelName: "m", Quota: 50, CreatedAt: hourStart + 3500})
	require.NoError(t, FlushQuotaDataCache())
	LogQuotaData(QuotaDataLogParams{CustomerTenantId: 11, ProviderTenantId: 22, UserID: 7, Username: "alice", ModelName: "m", Quota: 25, CreatedAt: hourStart + 100})
	require.NoError(t, FlushQuotaDataCache())

	var rows []QuotaData
	require.NoError(t, DB.Where("customer_tenant_id = ?", 11).Find(&rows).Error)
	require.Len(t, rows, 1)
	assert.EqualValues(t, 3, rows[0].Count)
	assert.EqualValues(t, 175, rows[0].Quota)
	assert.Equal(t, hourStart, rows[0].CreatedAt)

	// Another hour and another tenant stay in separate buckets.
	LogQuotaData(QuotaDataLogParams{CustomerTenantId: 11, ProviderTenantId: 22, UserID: 7, ModelName: "m", Quota: 10, CreatedAt: hourStart + 3600})
	LogQuotaData(QuotaDataLogParams{CustomerTenantId: 12, ProviderTenantId: 22, UserID: 7, ModelName: "m", Quota: 20, CreatedAt: hourStart + 10})
	require.NoError(t, FlushQuotaDataCache())
	require.NoError(t, DB.Where("customer_tenant_id = ?", 11).Find(&rows).Error)
	assert.Len(t, rows, 2)
	require.NoError(t, DB.Where("customer_tenant_id = ?", 12).Find(&rows).Error)
	require.Len(t, rows, 1)
	assert.EqualValues(t, 20, rows[0].Quota)
}

func TestQuotaDataFlushFailure(t *testing.T) {
	_ = setupPhase05ModelTest(t)
	resetQuotaDataState()
	t.Cleanup(resetQuotaDataState)

	LogQuotaData(QuotaDataLogParams{CustomerTenantId: 1, ProviderTenantId: 2, UserID: 3, ModelName: "m", Quota: 40, CreatedAt: 1700000000})
	// Make persistence fail once; the batch must stay pending.
	require.NoError(t, DB.Migrator().DropTable(&QuotaData{}))
	assert.Error(t, FlushQuotaDataCache())

	// Writes arriving after the failed flush merge into the same pending bucket.
	LogQuotaData(QuotaDataLogParams{CustomerTenantId: 1, ProviderTenantId: 2, UserID: 3, ModelName: "m", Quota: 60, CreatedAt: 1700000100})
	require.NoError(t, DB.AutoMigrate(&QuotaData{}))
	require.NoError(t, FlushQuotaDataCache())

	var rows []QuotaData
	require.NoError(t, DB.Find(&rows).Error)
	require.Len(t, rows, 1)
	assert.EqualValues(t, 2, rows[0].Count)
	assert.EqualValues(t, 100, rows[0].Quota)

	// A flush that succeeds while a new increment arrives mid-flush must not
	// delete the new increment nor count it twice.
	quotaDataFlushAfterSwapHook = func() {
		LogQuotaData(QuotaDataLogParams{CustomerTenantId: 1, ProviderTenantId: 2, UserID: 3, ModelName: "m", Quota: 5, CreatedAt: 1700000100})
	}
	LogQuotaData(QuotaDataLogParams{CustomerTenantId: 1, ProviderTenantId: 2, UserID: 3, ModelName: "m", Quota: 10, CreatedAt: 1700000100})
	require.NoError(t, FlushQuotaDataCache())
	quotaDataFlushAfterSwapHook = nil
	require.NoError(t, FlushQuotaDataCache())

	require.NoError(t, DB.Find(&rows).Error)
	require.Len(t, rows, 1)
	assert.EqualValues(t, 4, rows[0].Count)
	assert.EqualValues(t, 115, rows[0].Quota)
}

func TestQuotaDataNoUsernameSplitAndSnapshot(t *testing.T) {
	_ = setupPhase05ModelTest(t)
	resetQuotaDataState()
	t.Cleanup(resetQuotaDataState)

	// Renaming the user or channel must not split the bucket; the first
	// channel name snapshot is preserved on later conflicts.
	LogQuotaData(QuotaDataLogParams{CustomerTenantId: 1, ProviderTenantId: 2, UserID: 9, Username: "old-name", ModelName: "m", Quota: 1, CreatedAt: 1700000000, ChannelID: 5, ChannelName: "first-channel"})
	require.NoError(t, FlushQuotaDataCache())
	LogQuotaData(QuotaDataLogParams{CustomerTenantId: 1, ProviderTenantId: 2, UserID: 9, Username: "new-name", ModelName: "m", Quota: 2, CreatedAt: 1700000010, ChannelID: 5, ChannelName: "renamed-channel"})
	require.NoError(t, FlushQuotaDataCache())

	var rows []QuotaData
	require.NoError(t, DB.Find(&rows).Error)
	require.Len(t, rows, 1)
	assert.EqualValues(t, 3, rows[0].Quota)
	assert.Equal(t, "first-channel", rows[0].ChannelNameSnapshot)

	// No channel uses channel_id 0, never NULL; negative input is rejected.
	LogQuotaData(QuotaDataLogParams{CustomerTenantId: 1, ProviderTenantId: 2, UserID: 9, ModelName: "m", Quota: 4, CreatedAt: 1700000000, ChannelID: 0})
	LogQuotaData(QuotaDataLogParams{CustomerTenantId: 1, ProviderTenantId: 2, UserID: 9, ModelName: "m", Quota: 99, CreatedAt: 1700000000, ChannelID: -1})
	require.NoError(t, FlushQuotaDataCache())
	require.NoError(t, DB.Find(&rows).Error)
	require.Len(t, rows, 2)
	var zeroChannel QuotaData
	require.NoError(t, DB.Where("channel_id = ?", 0).First(&zeroChannel).Error)
	assert.EqualValues(t, 4, zeroChannel.Quota)

	// Raw SQL NULL for channel_id is refused by the NOT NULL schema.
	err := DB.Exec(`INSERT INTO quota_data (customer_tenant_id, provider_tenant_id, user_id, model_name, created_at, use_group, token_id, channel_id, channel_name_snapshot, username, node_name, token_used, count, quota, cache_read_tokens, cache_creation_tokens) VALUES (1,2,3,'m',1700000000,'default',0,NULL,'','','',0,1,0,0,0)`).Error
	assert.Error(t, err)
}

func TestPerfMetricTenantUpsert(t *testing.T) {
	_ = setupPhase05ModelTest(t)
	resetQuotaDataState()

	bucket := int64(1700000000)
	require.NoError(t, UpsertPerfMetric(&PerfMetric{CustomerTenantId: 1, ProviderTenantId: 2, ModelName: "m", Group: "default", BucketTs: bucket, RequestCount: 2, SuccessCount: 1}))
	require.NoError(t, UpsertPerfMetric(&PerfMetric{CustomerTenantId: 1, ProviderTenantId: 2, ModelName: "m", Group: "default", BucketTs: bucket + 120, RequestCount: 3, SuccessCount: 2}))
	require.NoError(t, UpsertPerfMetric(&PerfMetric{CustomerTenantId: 9, ProviderTenantId: 2, ModelName: "m", Group: "default", BucketTs: bucket, RequestCount: 1}))

	var rows []PerfMetric
	require.NoError(t, DB.Find(&rows).Error)
	require.Len(t, rows, 2)
	var tenantOne PerfMetric
	require.NoError(t, DB.Where("customer_tenant_id = ?", 1).First(&tenantOne).Error)
	assert.EqualValues(t, 5, tenantOne.RequestCount)
	assert.EqualValues(t, 3, tenantOne.SuccessCount)
	assert.Equal(t, bucket-bucket%3600, tenantOne.BucketTs)

	oldExport := common.DataExportEnabled
	common.DataExportEnabled = false
	t.Cleanup(func() { common.DataExportEnabled = oldExport })
}
