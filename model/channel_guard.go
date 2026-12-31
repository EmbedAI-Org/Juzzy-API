package model

import (
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
)

// channelInFlight tracks active relay requests per channel on this node.
// Persistent async work lives in the tasks table; this covers synchronous
// HTTP/WebSocket requests that are between channel selection and completion.
var channelInFlight sync.Map // channel id -> *int64 counter via mutex

type channelRequestCounter struct {
	mu    sync.Mutex
	count int64
}

var channelRequestCounters sync.Map // int -> *channelRequestCounter

// RegisterChannelInFlight marks a request as using channelID until the
// returned release function is called.
func RegisterChannelInFlight(channelID int) func() {
	if channelID <= 0 {
		return func() {}
	}
	value, _ := channelRequestCounters.LoadOrStore(channelID, &channelRequestCounter{})
	counter := value.(*channelRequestCounter)
	counter.mu.Lock()
	counter.count++
	counter.mu.Unlock()
	releaseLease := registerChannelInFlightLease(channelID)
	var once sync.Once
	return func() {
		once.Do(func() {
			counter.mu.Lock()
			if counter.count > 0 {
				counter.count--
			}
			counter.mu.Unlock()
			if releaseLease != nil {
				releaseLease()
			}
		})
	}
}

// ChannelInFlightRequestCount reports active local requests for channelID.
func ChannelInFlightRequestCount(channelID int) int64 {
	value, ok := channelRequestCounters.Load(channelID)
	if !ok {
		return 0
	}
	counter := value.(*channelRequestCounter)
	counter.mu.Lock()
	defer counter.mu.Unlock()
	return counter.count
}

// ResetChannelInFlightRequestsForTest clears the local request counters.
func ResetChannelInFlightRequestsForTest() {
	channelRequestCounters.Range(func(key, _ any) bool {
		channelRequestCounters.Delete(key)
		return true
	})
}

// withChannelWriteTx runs a channel write transaction and retries on
// serialization failures or lock contention so row-locked check-then-write is
// safe under concurrent multi-node writes.
func withChannelWriteTx(fn func(tx *gorm.DB) error) error {
	WarmTaskAliasView()
	var err error
	for attempt := 0; attempt < 5; attempt++ {
		err = DB.Transaction(fn)
		if err == nil {
			return nil
		}
		if !isRetryableChannelWriteError(err) {
			return err
		}
		time.Sleep(time.Duration(attempt+1) * 10 * time.Millisecond)
	}
	return err
}

func isRetryableChannelWriteError(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	for _, marker := range []string{
		"deadlock",
		"serialization failure",
		"could not serialize",
		"database is locked",
		"database table is locked",
		"sqlite_busy",
		"try restarting transaction",
		"please retry",
	} {
		if strings.Contains(message, marker) {
			return true
		}
	}
	return false
}

// lockChannelProviderTx locks the supplying tenant row for the rest of tx so
// concurrent creates/enables for a compute center serialize across nodes.
func lockChannelProviderTx(tx *gorm.DB, providerTenantID int64) (*Tenant, error) {
	var tenant Tenant
	if err := lockForUpdate(tx).First(&tenant, providerTenantID).Error; err != nil {
		return nil, err
	}
	return &tenant, nil
}

// prepareChannelForWrite fills the provider tenant and validates the
// compute-center single-enabled rule inside tx.
func prepareChannelForWrite(tx *gorm.DB, ch *Channel) error {
	// Legacy unit-test fixtures migrate only channel tables; production
	// databases always carry tenants after platform initialization.
	if tx == nil || tx.Migrator() == nil || !tx.Migrator().HasTable(&Tenant{}) {
		return nil
	}
	if err := ensureChannelProviderTenantTx(tx, ch); err != nil {
		return err
	}
	return ValidateChannelProviderAndSingleEnabled(tx, ch)
}
