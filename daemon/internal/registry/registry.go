package registry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"sync"

	"github.com/sleepycroc/name14/daemon/internal/clock"
	_ "modernc.org/sqlite"
)

const schema = `CREATE TABLE devices(
id TEXT PRIMARY KEY, name TEXT NOT NULL,platform TEXT NOT NULL CHECK(platform IN ('ios','android','other')),public_key BLOB NOT NULL,
created_at INTEGER NOT NULL,last_seen_at INTEGER NOT NULL,retention_kind TEXT NOT NULL CHECK(retention_kind IN ('idle','forever')),retention_seconds INTEGER NOT NULL, revoked_at INTEGER, revoked_by TEXT);
CREATE TABLE pairing_codes(code_hash BLOB PRIMARY KEY,expires_at INTEGER NOT NULL,used_at INTEGER,device_id TEXT);
CREATE TABLE push_tokens(device_id TEXT NOT NULL REFERENCES devices(id), provider TEXT NOT NULL CHECK(provider IN ('apns','fcm')),token TEXT NOT NULL,updated_at INTEGER NOT NULL, PRIMARY KEY(device_id,provider), UNIQUE(provider,token));
CREATE TABLE events(seq INTEGER PRIMARY KEY AUTOINCREMENT,created_at INTEGER NOT NULL,type TEXT NOT NULL,app TEXT,space TEXT,payload JSON NOT NULL);
CREATE TABLE session_nonces(digest BLOB PRIMARY KEY,expires_at INTEGER NOT NULL);`

// Devices paired before this migration get a value their phone never received,
// so those phones drop every push until they pair again.
const pairingSchema = `ALTER TABLE devices ADD COLUMN pairing TEXT NOT NULL DEFAULT '';
UPDATE devices SET pairing=lower(hex(randomblob(16)));`

// NULL for a phone that paired without a push key.
const pushKeySchema = `ALTER TABLE devices ADD COLUMN push_key BLOB;`

type migration struct{ name, sql string }

var migrations = []migration{{"core-v1", schema}, {"device-pairing-v1", pairingSchema}, {"device-push-key-v1", pushKeySchema}}

// RegisterMigration adds a named, once-only migration at package initialization.
func RegisterMigration(name, sql string) { migrations = append(migrations, migration{name, sql}) }

type Registry struct {
	db      *sql.DB
	clock   clock.Clock
	mu      sync.Mutex
	changed chan struct{}
}

func (r *Registry) DB() *sql.DB { return r.db }
func Home() (string, error) {
	if h := os.Getenv("NAME14_HOME"); h != "" {
		return h, nil
	}
	h, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(h, "Library", "Application Support", "name14"), nil
}

func Open(ctx context.Context, home string, c clock.Clock) (*Registry, error) {
	path, err := filepath.Abs(home)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(path, 0o700); err != nil {
		return nil, err
	}
	if err = os.Chmod(path, 0o700); err != nil {
		return nil, err
	}
	// SQLite derives new WAL and shared-memory modes from the database.
	// Secure it before the first connection, including upgrades from older homes.
	database := filepath.Join(path, "registry.db")
	file, err := os.OpenFile(database, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := errors.Join(file.Chmod(0o600), file.Close()); err != nil {
		return nil, err
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if err := os.Chmod(database+suffix, 0o600); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	u := url.URL{Scheme: "file", Path: database, RawQuery: "_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_txlock=immediate"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	r := &Registry{db: db, clock: c, changed: make(chan struct{})}
	if err = r.Transaction(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS schema_version(name TEXT PRIMARY KEY)"); err != nil {
			return err
		}
		for _, m := range migrations {
			res, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO schema_version VALUES (?)", m.name)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if n == 1 {
				if _, err := tx.ExecContext(ctx, m.sql); err != nil {
					return fmt.Errorf("migration %s: %w", m.name, err)
				}
			}
		}
		return nil
	}); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return r, nil
}

func closeRows(rows *sql.Rows) {
	if err := rows.Close(); err != nil {
		slog.Error("registry.rows.close", "error", err)
	}
}

// Commit runs a transaction and wakes everyone waiting on Changes.
func (r *Registry) Commit(ctx context.Context, fn func(*sql.Tx) error) error {
	if err := r.Transaction(ctx, fn); err != nil {
		return err
	}
	r.signal()
	return nil
}

func (r *Registry) Transaction(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
			slog.Error("registry.rollback", "error", err)
		}
	}()
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}
