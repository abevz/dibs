// Package sqlite implements SQLite-backed persistence for the coordinator.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const sqliteBusyTimeoutMillis = 5000

// Open opens (or creates) a SQLite database with one physical connection.
// The daemon's single sql.DB is therefore its serialized mutation boundary.
// Correctness-affecting PRAGMAs live in the DSN so the driver applies them to
// every physical connection, including any future pool-size increase.
func Open(dbPath string) (_ *sql.DB, retErr error) {
	defer classifyError(&retErr)
	dsn, err := connectionDSN(dbPath)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("connect sqlite: %w", err)
	}
	if err := verifyConnectionSettings(context.Background(), db); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := VerifyIntegrity(context.Background(), db); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := restrictSQLiteFileModes(dbPath); err != nil {
		_ = db.Close()
		return nil, err
	}

	return db, nil
}

// VerifyIntegrity fails startup when SQLite reports structural corruption.
func VerifyIntegrity(ctx context.Context, db *sql.DB) (retErr error) {
	defer classifyError(&retErr)
	var result string
	if err := db.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&result); err != nil {
		return fmt.Errorf("SQLite integrity check failed: %w", err)
	}
	if result != "ok" {
		return fmt.Errorf("SQLite integrity check failed: %s", result)
	}
	return nil
}

// VerifyKnownMigrations rejects a database written by a newer or different
// migration set before this binary can serve or alter it.
func VerifyKnownMigrations(ctx context.Context, db *sql.DB, migrationsFS fs.FS) (retErr error) {
	defer classifyError(&retErr)
	entries, err := fs.Glob(migrationsFS, "*.sql")
	if err != nil {
		return fmt.Errorf("list migration files: %w", err)
	}
	known := make(map[string]bool, len(entries))
	for _, entry := range entries {
		known[entry] = true
	}
	var tableCount int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type='table' AND name='_migrations'`).Scan(&tableCount); err != nil {
		return fmt.Errorf("check migration ledger: %w", err)
	}
	if tableCount == 0 {
		return nil
	}
	rows, err := db.QueryContext(ctx, `SELECT name FROM _migrations`)
	if err != nil {
		return fmt.Errorf("read migration ledger: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return fmt.Errorf("read migration ledger: %w", err)
		}
		if !known[name] {
			return fmt.Errorf("unknown applied migration %q; use a compatible dibsd binary or restore a verified backup", name)
		}
	}
	return rows.Err()
}

func restrictSQLiteFileModes(dbPath string) error {
	for _, path := range []string{dbPath, dbPath + "-wal", dbPath + "-shm"} {
		if err := os.Chmod(path, 0o600); err != nil {
			if os.IsNotExist(err) && path != dbPath {
				continue
			}
			return fmt.Errorf("chmod sqlite runtime file %s: %w", path, err)
		}
	}
	return nil
}

func connectionDSN(dbPath string) (string, error) {
	if dbPath == "" {
		return "", fmt.Errorf("sqlite database path is required")
	}
	if dbPath == ":memory:" {
		return "", fmt.Errorf("sqlite WAL contract requires a file-backed database")
	}
	absPath, err := filepath.Abs(dbPath)
	if err != nil {
		return "", fmt.Errorf("resolve sqlite path: %w", err)
	}
	u := url.URL{Scheme: "file", Path: absPath}
	query := u.Query()
	query.Add("_pragma", "journal_mode(WAL)")
	query.Add("_pragma", "foreign_keys(ON)")
	query.Add("_pragma", fmt.Sprintf("busy_timeout(%d)", sqliteBusyTimeoutMillis))
	query.Add("_pragma", "synchronous(NORMAL)")
	query.Set("_txlock", "immediate")
	u.RawQuery = query.Encode()
	return u.String(), nil
}

func verifyConnectionSettings(ctx context.Context, db *sql.DB) error {
	var journalMode string
	var foreignKeys, busyTimeout, synchronous int
	if err := db.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&journalMode); err != nil {
		return fmt.Errorf("read journal_mode: %w", err)
	}
	if err := db.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&foreignKeys); err != nil {
		return fmt.Errorf("read foreign_keys: %w", err)
	}
	if err := db.QueryRowContext(ctx, `PRAGMA busy_timeout`).Scan(&busyTimeout); err != nil {
		return fmt.Errorf("read busy_timeout: %w", err)
	}
	if err := db.QueryRowContext(ctx, `PRAGMA synchronous`).Scan(&synchronous); err != nil {
		return fmt.Errorf("read synchronous: %w", err)
	}
	if journalMode != "wal" || foreignKeys != 1 || busyTimeout != sqliteBusyTimeoutMillis || synchronous != 1 {
		return fmt.Errorf("unexpected sqlite settings: journal_mode=%s foreign_keys=%d busy_timeout=%d synchronous=%d",
			journalMode, foreignKeys, busyTimeout, synchronous)
	}
	return nil
}

// Migrate applies embedded SQL migration files that have not yet been applied.
// Migrations are sorted lexicographically and applied in a single transaction
// each. Applied migrations are tracked in the _migrations table.
func Migrate(ctx context.Context, db *sql.DB, migrationsFS fs.FS) (retErr error) {
	defer classifyError(&retErr)
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS _migrations (
		name       text primary key,
		applied_at text not null
	)`); err != nil {
		return fmt.Errorf("create _migrations table: %w", err)
	}

	entries, err := fs.Glob(migrationsFS, "*.sql")
	if err != nil {
		return fmt.Errorf("list migration files: %w", err)
	}
	sort.Strings(entries)

	for _, name := range entries {
		var already int
		if err := db.QueryRowContext(ctx, "SELECT count(*) FROM _migrations WHERE name = ?", name).Scan(&already); err != nil {
			return fmt.Errorf("check migration %s: %w", name, err)
		}
		if already > 0 {
			continue
		}

		data, err := fs.ReadFile(migrationsFS, name)
		if err != nil {
			return fmt.Errorf("read migration %s: %w", name, err)
		}

		if err := applyMigration(ctx, db, name, string(data)); err != nil {
			return fmt.Errorf("migration %s: %w", name, err)
		}
	}
	return nil
}

func applyMigration(ctx context.Context, db *sql.DB, name, script string) (result error) {
	begin := db.BeginTx
	header, _, _ := strings.Cut(script, "\n")
	rebuild := strings.TrimSpace(header) == "-- dibs:migration:rebuild_with_fk_off"
	if rebuild {
		// Pin the connection: foreign_keys is connection-local and cannot be
		// changed after the transaction starts.
		conn, err := db.Conn(ctx)
		if err != nil {
			return err
		}
		defer conn.Close()
		if err := checkMigrationForeignKeys(ctx, conn, 1); err != nil {
			return err
		}
		defer func() {
			restoreCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			if _, err := conn.ExecContext(restoreCtx, "PRAGMA foreign_keys = ON"); err != nil {
				result = errors.Join(result, fmt.Errorf("restore foreign keys: %w", err))
			}
			result = errors.Join(result, checkMigrationForeignKeys(restoreCtx, conn, 1))
		}()
		if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys = OFF"); err != nil {
			return fmt.Errorf("disable foreign keys: %w", err)
		}
		if err := checkMigrationForeignKeys(ctx, conn, 0); err != nil {
			return err
		}
		begin = conn.BeginTx
	}

	tx, err := begin(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, script); err != nil {
		return fmt.Errorf("apply: %w", err)
	}
	if rebuild {
		if err := checkMigrationReferences(ctx, tx); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO _migrations (name, applied_at) VALUES (?, ?)", name, time.Now().UTC().Format(time.RFC3339)); err != nil {
		return fmt.Errorf("record: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

func checkMigrationForeignKeys(ctx context.Context, conn *sql.Conn, want int) error {
	var enabled int
	if err := conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&enabled); err != nil {
		return fmt.Errorf("read foreign keys: %w", err)
	}
	if enabled != want {
		return fmt.Errorf("foreign_keys is %d, want %d", enabled, want)
	}
	return nil
}

func checkMigrationReferences(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return fmt.Errorf("check foreign keys: %w", err)
	}
	defer rows.Close()
	if rows.Next() {
		return fmt.Errorf("foreign_key_check found a violation")
	}
	return rows.Err()
}
