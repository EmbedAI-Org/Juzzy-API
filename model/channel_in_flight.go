package model

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	channelInFlightLeaseSeconds    int64 = 90
	channelInFlightRefreshInterval       = 30 * time.Second
)

// ChannelInFlight is a cross-node lease row for one active relay request on a
// channel. Synchronous requests never touch the tasks table, so without a
// shared lease a hard delete on another node could not see them.
type ChannelInFlight struct {
	Token     string `gorm:"primaryKey;size:64"`
	ChannelId int    `gorm:"not null;index:idx_cif_channel_expires,priority:1"`
	ExpiresAt int64  `gorm:"not null;index:idx_cif_channel_expires,priority:2"`
	CreatedAt int64  `gorm:"not null"`
}

func (ChannelInFlight) TableName() string {
	return "channel_in_flights"
}

var channelInFlightCleanupCounter atomic.Uint64

func newChannelInFlightToken() (string, bool) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", false
	}
	return hex.EncodeToString(buf), true
}

// registerChannelInFlightLease inserts a lease row with a bounded lifetime and
// refreshes it while the request is still running. It returns a release
// function, or nil when the lease table is unavailable (legacy test fixtures).
func registerChannelInFlightLease(channelID int) func() {
	if DB == nil || channelID <= 0 {
		return nil
	}
	token, ok := newChannelInFlightToken()
	if !ok {
		return nil
	}
	now := common.GetTimestamp()
	lease := &ChannelInFlight{
		Token:     token,
		ChannelId: channelID,
		ExpiresAt: now + channelInFlightLeaseSeconds,
		CreatedAt: now,
	}
	if err := DB.Create(lease).Error; err != nil {
		if !isMissingTableError(err) {
			common.SysError(common.LogText("register channel in-flight lease failed: channel_id=%d error=%v", channelID, err))
		}
		return nil
	}
	if channelInFlightCleanupCounter.Add(1)%1024 == 0 {
		DB.Where("expires_at <= ?", now).Delete(&ChannelInFlight{})
	}

	var released atomic.Bool
	var timerMu sync.Mutex
	var timer *time.Timer
	var refresh func()
	refresh = func() {
		if released.Load() {
			return
		}
		now := common.GetTimestamp()
		res := DB.Model(&ChannelInFlight{}).Where("token = ? AND expires_at > ?", token, now).
			Update("expires_at", now+channelInFlightLeaseSeconds)
		if res.Error != nil || res.RowsAffected == 0 {
			return
		}
		timerMu.Lock()
		if !released.Load() {
			timer = time.AfterFunc(channelInFlightRefreshInterval, refresh)
		}
		timerMu.Unlock()
	}
	timerMu.Lock()
	timer = time.AfterFunc(channelInFlightRefreshInterval, refresh)
	timerMu.Unlock()

	return func() {
		released.Store(true)
		timerMu.Lock()
		if timer != nil {
			timer.Stop()
		}
		timerMu.Unlock()
		if DB != nil {
			DB.Where("token = ?", token).Delete(&ChannelInFlight{})
		}
	}
}

// channelInFlightLeaseCountTx reports how many unexpired leases exist for the
// channel across all cluster nodes. The lookup is a locking read so MySQL's
// REPEATABLE READ snapshot cannot hide a lease committed before the lock wait.
func channelInFlightLeaseCountTx(tx *gorm.DB, channelID int) (int64, error) {
	if tx == nil || channelID <= 0 {
		return 0, nil
	}
	if !tx.Migrator().HasTable(&ChannelInFlight{}) {
		return 0, nil
	}
	now := common.GetTimestamp()
	var tokens []string
	query := tx.Model(&ChannelInFlight{}).Where("channel_id = ? AND expires_at > ?", channelID, now)
	if !common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	if err := query.Pluck("token", &tokens).Error; err != nil {
		return 0, err
	}
	// The locking read above is a current read (important under MySQL
	// REPEATABLE READ); count the returned rows instead of running a plain
	// COUNT that would reuse the transaction's older snapshot.
	return int64(len(tokens)), nil
}

func isMissingTableError(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	for _, marker := range []string{"no such table", "doesn't exist", "does not exist", "unknown table"} {
		if strings.Contains(message, marker) {
			return true
		}
	}
	return false
}
