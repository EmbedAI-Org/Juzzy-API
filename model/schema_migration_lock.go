package model

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const mysqlSchemaMigrationLockName = "juzzy-api:schema-migration"

// withSchemaMigrationLock serializes the complete schema migration and initial
// platform write across independent master processes. PostgreSQL and MySQL use
// a lock held by one dedicated connection; SQLite uses an adjacent lock file.
func withSchemaMigrationLock(db *gorm.DB, dbType common.DatabaseType, fn func() error) (err error) {
	if db == nil {
		return errors.New("schema migration lock requires a database")
	}
	if dbType == common.DatabaseTypeSQLite {
		return withSQLiteSchemaMigrationLock(fn)
	}
	// ClickHouse log databases do not expose a session advisory lock. Their
	// schema migration statements are idempotent and the log database is a
	// separate, non-financial store, so run them directly instead of failing
	// startup with an unsupported lock type.
	if dbType == common.DatabaseTypeClickHouse {
		return fn()
	}
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	if sqlDB.Stats().MaxOpenConnections == 1 {
		return errors.New("SQL_MAX_OPEN_CONNS=1 is unsupported for PostgreSQL/MySQL master migration; set it to at least 2")
	}
	conn, err := sqlDB.Conn(context.Background())
	if err != nil {
		return fmt.Errorf("acquire schema migration connection: %w", err)
	}
	defer conn.Close()

	switch dbType {
	case common.DatabaseTypePostgreSQL:
		if _, err = conn.ExecContext(context.Background(), "SELECT pg_advisory_lock($1, $2)", 119149, 1); err != nil {
			return fmt.Errorf("acquire PostgreSQL schema migration lock: %w", err)
		}
		defer func() {
			if _, unlockErr := conn.ExecContext(context.Background(), "SELECT pg_advisory_unlock($1, $2)", 119149, 1); unlockErr != nil {
				err = errors.Join(err, fmt.Errorf("release PostgreSQL schema migration lock: %w", unlockErr))
			}
		}()
	case common.DatabaseTypeMySQL:
		var acquired int
		if err = conn.QueryRowContext(context.Background(), "SELECT GET_LOCK(?, 300)", mysqlSchemaMigrationLockName).Scan(&acquired); err != nil {
			return fmt.Errorf("acquire MySQL schema migration lock: %w", err)
		}
		if acquired != 1 {
			return errors.New("timed out waiting for MySQL schema migration lock")
		}
		defer func() {
			var released int
			if unlockErr := conn.QueryRowContext(context.Background(), "SELECT RELEASE_LOCK(?)", mysqlSchemaMigrationLockName).Scan(&released); unlockErr != nil {
				err = errors.Join(err, fmt.Errorf("release MySQL schema migration lock: %w", unlockErr))
			} else if released != 1 {
				err = errors.Join(err, errors.New("MySQL schema migration lock was not released"))
			}
		}()
	default:
		return fmt.Errorf("unsupported schema migration lock database %q", dbType)
	}
	return fn()
}

func withSQLiteSchemaMigrationLock(fn func() error) (err error) {
	dsn := common.SQLitePath
	if dsn == "" || strings.Contains(dsn, ":memory:") || strings.Contains(dsn, "mode=memory") {
		return fn()
	}
	path := strings.SplitN(dsn, "?", 2)[0]
	lockFile, err := os.OpenFile(path+".migrate.lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("open SQLite schema migration lock: %w", err)
	}
	defer lockFile.Close()
	if err := syscall.Flock(int(lockFile.Fd()), syscall.LOCK_EX); err != nil {
		return fmt.Errorf("acquire SQLite schema migration lock: %w", err)
	}
	defer func() {
		if unlockErr := syscall.Flock(int(lockFile.Fd()), syscall.LOCK_UN); unlockErr != nil {
			err = errors.Join(err, fmt.Errorf("release SQLite schema migration lock: %w", unlockErr))
		}
	}()
	return fn()
}
