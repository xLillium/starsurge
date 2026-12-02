// Package store persists repository snapshots and reporting state in SQLite.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite" // Register the pure-Go SQLite driver.
)

// Store holds the database connection pool.
type Store struct {
	db *sql.DB
}

// Snapshot records a repository's counts for a UTC calendar day.
type Snapshot struct {
	FullName string
	Day      time.Time
	TakenAt  time.Time
	Stars    int
	Forks    int
}

// ReleaseKey identifies a release by repository and tag.
type ReleaseKey struct {
	FullName string
	Tag      string
}

// Open initializes a store and applies any pending schema migrations.
func Open(ctx context.Context, path string) (*Store, error) {
	if path == "" {
		return nil, errors.New("empty SQLite path")
	}
	name, _, _ := strings.Cut(path, "?")
	memory := path == ":memory:" || name == "file::memory:"
	if !memory {
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			return nil, err
		}
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	pragmas := []string{"PRAGMA busy_timeout = 5000", "PRAGMA foreign_keys = ON"}
	if !memory {
		pragmas = append(pragmas, "PRAGMA journal_mode = WAL", "PRAGMA synchronous = NORMAL")
	}
	for _, pragma := range pragmas {
		if _, err := db.ExecContext(ctx, pragma); err != nil {
			return nil, errors.Join(fmt.Errorf("%s: %w", pragma, err), db.Close())
		}
	}
	if err := s.migrate(ctx); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return s, nil
}

// Close releases the store's database resources.
func (s *Store) Close() error { return s.db.Close() }

// Ping checks whether the database is reachable.
func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

// SchemaVersion returns the last applied migration version.
func (s *Store) SchemaVersion(ctx context.Context) (int, error) {
	var version int
	err := s.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version)
	return version, err
}

func (s *Store) transaction(ctx context.Context, run func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := run(tx); err != nil {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
			return errors.Join(err, rollbackErr)
		}
		return err
	}
	return tx.Commit()
}

const migrationV1 = `CREATE TABLE IF NOT EXISTS snapshots (
	full_name TEXT NOT NULL, day TEXT NOT NULL, taken_at TEXT NOT NULL,
	stars INTEGER NOT NULL, forks INTEGER NOT NULL, PRIMARY KEY (full_name, day)
);
CREATE INDEX IF NOT EXISTS idx_snapshots_name_day ON snapshots(full_name, day DESC);
CREATE TABLE IF NOT EXISTS reported (
	full_name TEXT PRIMARY KEY, first_reported TEXT NOT NULL, last_reported TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_reported_last ON reported(last_reported);
CREATE TABLE IF NOT EXISTS releases_seen (
	full_name TEXT NOT NULL, tag TEXT NOT NULL, PRIMARY KEY (full_name, tag)
);
CREATE TABLE IF NOT EXISTS meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
PRAGMA user_version = 1;`

func (s *Store) migrate(ctx context.Context) error {
	version, err := s.SchemaVersion(ctx)
	if err != nil {
		return err
	}
	switch version {
	case 0:
		return s.transaction(ctx, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, migrationV1)
			return err
		})
	case 1:
		return nil
	default:
		return fmt.Errorf("unsupported SQLite schema version %d", version)
	}
}

func utcDay(t time.Time) string { return t.UTC().Format(time.DateOnly) }

const saveSnapshotSQL = `INSERT INTO snapshots(full_name, day, taken_at, stars, forks)
	VALUES (?, ?, ?, ?, ?) ON CONFLICT(full_name, day) DO UPDATE SET
	taken_at = excluded.taken_at, stars = excluded.stars, forks = excluded.forks`

// SaveSnapshot inserts or updates a repository's snapshot for its UTC day.
func (s *Store) SaveSnapshot(ctx context.Context, snap Snapshot) error {
	return s.SaveSnapshots(ctx, []Snapshot{snap})
}

// SaveSnapshots writes all snapshots in one transaction.
func (s *Store) SaveSnapshots(ctx context.Context, snaps []Snapshot) error {
	if len(snaps) == 0 {
		return nil
	}
	return s.transaction(ctx, func(tx *sql.Tx) error {
		for _, snap := range snaps {
			_, err := tx.ExecContext(ctx, saveSnapshotSQL, snap.FullName, utcDay(snap.Day),
				snap.TakenAt.UTC().Format(time.RFC3339Nano), snap.Stars, snap.Forks)
			if err != nil {
				return err
			}
		}
		return nil
	})
}

// PreviousSnapshot returns the latest snapshot strictly before the given UTC day.
func (s *Store) PreviousSnapshot(ctx context.Context, fullName string, beforeDay time.Time) (*Snapshot, bool, error) {
	const query = `SELECT full_name, day, taken_at, stars, forks FROM snapshots
		WHERE full_name = ? AND day < ? ORDER BY day DESC LIMIT 1`
	var snap Snapshot
	var day, takenAt string
	err := s.db.QueryRowContext(ctx, query, fullName, utcDay(beforeDay)).
		Scan(&snap.FullName, &day, &takenAt, &snap.Stars, &snap.Forks)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if snap.Day, err = time.Parse(time.DateOnly, day); err != nil {
		return nil, false, err
	}
	if snap.TakenAt, err = time.Parse(time.RFC3339Nano, takenAt); err != nil {
		return nil, false, err
	}
	return &snap, true, nil
}

// ReportedSince returns repositories last reported on or after the given UTC day.
func (s *Store) ReportedSince(ctx context.Context, sinceDay time.Time) (map[string]struct{}, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT full_name FROM reported WHERE last_reported >= ?", utcDay(sinceDay))
	if err != nil {
		return nil, err
	}
	names := make(map[string]struct{})
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, errors.Join(err, rows.Close())
		}
		names[name] = struct{}{}
	}
	// Next closes rows on exhaustion and makes any iteration or close error available via Err.
	return names, rows.Err()
}

// MarkReported records a reporting day while preserving the original report date.
func (s *Store) MarkReported(ctx context.Context, fullNames []string, day time.Time) error {
	if len(fullNames) == 0 {
		return nil
	}
	const query = `INSERT INTO reported(full_name, first_reported, last_reported)
		VALUES (?, ?, ?) ON CONFLICT(full_name) DO UPDATE SET last_reported = excluded.last_reported`
	date := utcDay(day)
	return s.transaction(ctx, func(tx *sql.Tx) error {
		for _, name := range fullNames {
			if _, err := tx.ExecContext(ctx, query, name, date, date); err != nil {
				return err
			}
		}
		return nil
	})
}

// ReleaseSeen reports whether the given repository tag has been recorded.
func (s *Store) ReleaseSeen(ctx context.Context, fullName, tag string) (bool, error) {
	var seen bool
	err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM releases_seen WHERE full_name = ? AND tag = ?)",
		fullName, tag).Scan(&seen)
	return seen, err
}

// MarkReleasesSeen records a batch of release keys, ignoring duplicates.
func (s *Store) MarkReleasesSeen(ctx context.Context, keys []ReleaseKey) error {
	if len(keys) == 0 {
		return nil
	}
	return s.transaction(ctx, func(tx *sql.Tx) error {
		for _, key := range keys {
			if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO releases_seen(full_name, tag) VALUES (?, ?)",
				key.FullName, key.Tag); err != nil {
				return err
			}
		}
		return nil
	})
}

// GetMeta returns a metadata value and whether the key exists.
func (s *Store) GetMeta(ctx context.Context, key string) (string, bool, error) {
	var value string
	err := s.db.QueryRowContext(ctx, "SELECT value FROM meta WHERE key = ?", key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return value, err == nil, err
}

// SetMeta inserts or replaces the value for a metadata key.
func (s *Store) SetMeta(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO meta(key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}
