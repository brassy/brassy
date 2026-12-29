// Package store opens the SQLite database and runs migrations.
package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"

	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

//go:embed migrations/*.sql
var migrations embed.FS

// DB holds a single writer connection and a pool of reader connections.
// SQLite allows one writer at a time; funnelling writes through one
// connection avoids SQLITE_BUSY between our own goroutines.
type DB struct {
	W    *sql.DB
	R    *sql.DB
	path string
}

// Open opens (creating if needed) the database at path and applies migrations.
// The special path ":memory:" opens a shared in-memory database for tests.
func Open(ctx context.Context, path string) (*DB, error) { return open(ctx, path, true) }

// ErrSchemaMismatch is returned by OpenTool when the database schema is not the one this binary expects.
var ErrSchemaMismatch = errors.New("store: database schema version does not match this brassyd")

// OpenTool opens the database for a command-line tool that may run next to the server. A database
// that does not exist yet, or exists but has no tables at all (an empty file from touch or a
// failed first start), is migrated, as no server is using it. Any other database is never
// migrated: its schema must match this binary exactly, otherwise ErrSchemaMismatch is returned,
// so that a newer CLI cannot change the schema under an older running server and an older CLI
// cannot write to a schema it does not know.
func OpenTool(ctx context.Context, path string) (*DB, error) {
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return open(ctx, path, true)
	}
	return open(ctx, path, false)
}

func open(ctx context.Context, path string, doMigrate bool) (*DB, error) {
	if path != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, fmt.Errorf("create db dir: %w", err)
		}
	}
	w, err := sql.Open("sqlite", dsn(path, false))
	if err != nil {
		return nil, err
	}
	w.SetMaxOpenConns(1)
	w.SetMaxIdleConns(1)
	w.SetConnMaxLifetime(0)
	if err := w.PingContext(ctx); err != nil {
		_ = w.Close()
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	if doMigrate {
		err = migrate(ctx, w)
	} else {
		err = checkSchema(ctx, w)
	}
	if err != nil {
		_ = w.Close()
		return nil, err
	}
	r, err := sql.Open("sqlite", dsn(path, true))
	if err != nil {
		_ = w.Close()
		return nil, err
	}
	n := max(4, runtime.GOMAXPROCS(0))
	r.SetMaxOpenConns(n)
	r.SetMaxIdleConns(n)
	return &DB{W: w, R: r, path: path}, nil
}

func dsn(path string, readOnly bool) string {
	q := url.Values{}
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "synchronous(NORMAL)")
	if path == ":memory:" {
		// A named shared-cache memory database is visible to both pools.
		return "file:brassy-mem?mode=memory&cache=shared&" + q.Encode()
	}
	q.Add("_pragma", "journal_mode(WAL)")
	if readOnly {
		q.Add("_pragma", "query_only(1)")
	} else {
		q.Set("_txlock", "immediate")
	}
	return "file:" + filepath.ToSlash(path) + "?" + q.Encode()
}

func provider(db *sql.DB) (*goose.Provider, error) {
	sub, err := fs.Sub(migrations, "migrations")
	if err != nil {
		return nil, err
	}
	p, err := goose.NewProvider(goose.DialectSQLite3, db, sub)
	if err != nil {
		return nil, fmt.Errorf("migrations: %w", err)
	}
	return p, nil
}

func migrate(ctx context.Context, db *sql.DB) error {
	p, err := provider(db)
	if err != nil {
		return err
	}
	if _, err := p.Up(ctx); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	return nil
}

func checkSchema(ctx context.Context, db *sql.DB) error {
	var tables int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type = 'table'`).
		Scan(&tables); err != nil {
		return err
	}
	if tables == 0 {
		return migrate(ctx, db)
	}
	p, err := provider(db)
	if err != nil {
		return err
	}
	current, target, err := p.GetVersions(ctx)
	if err != nil {
		return fmt.Errorf("schema version: %w", err)
	}
	if current != target {
		return fmt.Errorf("%w: the database is at version %d, this brassyd expects %d; "+
			"start the matching brassyd server once, or use the brassyd binary of the running server", ErrSchemaMismatch, current, target)
	}
	return nil
}

// Close checkpoints the WAL and closes both pools.
func (db *DB) Close() error {
	_, _ = db.W.Exec("PRAGMA wal_checkpoint(TRUNCATE)")
	return errors.Join(db.R.Close(), db.W.Close())
}

// Querier is implemented by *sql.DB, *sql.Tx and *sql.Conn.
type Querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// KeyLibraryChangedAt is the kv key holding the Unix time the library last changed: a scan
// that wrote or deleted tracks, or a music folder removed or switched on or off.
const KeyLibraryChangedAt = "library_changed_at"

// KeyLibraryRefresh is the kv key a migration sets to have the next scan recompute every album.
const KeyLibraryRefresh = "library_refresh"

// GetKV reads a key from the kv table. A missing key returns "" and no error.
func GetKV(ctx context.Context, q Querier, key string) (string, error) {
	var v string
	err := q.QueryRowContext(ctx, `SELECT value FROM kv WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

// SetKV writes a key to the kv table.
func SetKV(ctx context.Context, q Querier, key, value string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO kv(key, value) VALUES(?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// BumpSystemUpdateID increments and returns kv.system_update_id.
func BumpSystemUpdateID(ctx context.Context, q Querier) (int64, error) {
	var id int64
	err := q.QueryRowContext(ctx, `UPDATE kv SET value = CAST(value AS INTEGER) + 1
		WHERE key = 'system_update_id' RETURNING CAST(value AS INTEGER)`).Scan(&id)
	return id, err
}

// SystemUpdateID returns the current kv.system_update_id.
func SystemUpdateID(ctx context.Context, q Querier) (int64, error) {
	v, err := GetKV(ctx, q, "system_update_id")
	if err != nil || v == "" {
		return 0, err
	}
	return strconv.ParseInt(v, 10, 64)
}

// InTx runs fn in a write transaction.
func (db *DB) InTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := db.W.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}
