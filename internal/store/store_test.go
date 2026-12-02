package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func requireOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func openStore(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(t.Context(), path)
	requireOK(t, err)
	t.Cleanup(func() { requireOK(t, s.Close()) })
	return s
}

func TestFileStore(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "nested", "stars.db")
	s := openStore(t, path)
	requireOK(t, s.Ping(ctx))
	for pragma, want := range map[string]string{
		"journal_mode": "wal", "busy_timeout": "5000", "foreign_keys": "1", "synchronous": "1",
	} {
		var got string
		requireOK(t, s.db.QueryRowContext(ctx, "PRAGMA "+pragma).Scan(&got))
		if got != want {
			t.Errorf("%s = %s, want %s", pragma, got, want)
		}
	}
	// Local midnight falls on the previous UTC day.
	day := time.Date(2026, 12, 2, 0, 30, 0, 123456789, time.FixedZone("UTC+2", 2*60*60))
	next := day.AddDate(0, 0, 1)
	const repo = "org/stars"
	old := Snapshot{FullName: repo, Day: day, TakenAt: day, Stars: 10, Forks: 2}
	newer := Snapshot{FullName: repo, Day: next, TakenAt: next, Stars: 12, Forks: 3}
	requireOK(t, s.SaveSnapshots(ctx, []Snapshot{old, newer}))
	old.Stars++
	old.TakenAt = old.TakenAt.Add(time.Minute)
	requireOK(t, s.SaveSnapshot(ctx, old))
	requireOK(t, s.MarkReported(ctx, []string{repo, "org/other"}, day))
	requireOK(t, s.MarkReported(ctx, []string{repo}, next))
	key := ReleaseKey{FullName: repo, Tag: "v1"}
	requireOK(t, s.MarkReleasesSeen(ctx, []ReleaseKey{key, key, {FullName: repo, Tag: "v2"}}))
	requireOK(t, s.SetMeta(ctx, "cursor", "first"))
	requireOK(t, s.SetMeta(ctx, "cursor", "second"))
	requireOK(t, s.Close())

	s = openStore(t, path)
	version, err := s.SchemaVersion(ctx)
	requireOK(t, err)
	if version != 1 {
		t.Fatalf("schema version = %d", version)
	}
	for _, snap := range []Snapshot{old, newer} {
		want := snap
		want.Day = snap.Day.UTC().Truncate(24 * time.Hour)
		want.TakenAt = snap.TakenAt.UTC()
		got, ok, err := s.PreviousSnapshot(ctx, repo, snap.Day.AddDate(0, 0, 1))
		requireOK(t, err)
		if !ok || got == nil || *got != want {
			t.Fatalf("previous snapshot = %+v, %v, want %+v", got, ok, want)
		}
	}
	if got, ok, err := s.PreviousSnapshot(ctx, repo, day); err != nil || ok || got != nil {
		t.Fatalf("snapshot before first day = %+v, %v, %v", got, ok, err)
	}
	var first, last string
	requireOK(t, s.db.QueryRowContext(ctx, "SELECT first_reported, last_reported FROM reported WHERE full_name = ?", repo).
		Scan(&first, &last))
	if first != "2026-12-01" || last != "2026-12-02" {
		t.Fatalf("report dates = %s, %s", first, last)
	}
	for since, want := range map[time.Time]map[string]struct{}{
		day: {repo: {}, "org/other": {}}, next: {repo: {}}, next.AddDate(0, 0, 1): {},
	} {
		names, err := s.ReportedSince(ctx, since)
		requireOK(t, err)
		if !maps.Equal(names, want) {
			t.Fatalf("reported since %s = %v, want %v", since, names, want)
		}
	}
	for tag, want := range map[string]bool{"v1": true, "v2": true, "v3": false} {
		seen, err := s.ReleaseSeen(ctx, repo, tag)
		requireOK(t, err)
		if seen != want {
			t.Fatalf("seen %s = %v, want %v", tag, seen, want)
		}
	}
	if value, ok, err := s.GetMeta(ctx, "cursor"); err != nil || !ok || value != "second" {
		t.Fatalf("cursor = %q, %v, %v", value, ok, err)
	}
	if value, ok, err := s.GetMeta(ctx, "missing"); err != nil || ok || value != "" {
		t.Fatalf("missing key = %q, %v, %v", value, ok, err)
	}
}

func TestConcurrentWrites(t *testing.T) {
	ctx := t.Context()
	s := openStore(t, filepath.Join(t.TempDir(), "concurrent.db"))
	date := time.Now()
	const count = 32
	var wg sync.WaitGroup
	for i := range count {
		wg.Go(func() {
			name := fmt.Sprintf("org/repo-%d", i)
			if err := s.MarkReported(ctx, []string{name}, date); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	names, err := s.ReportedSince(ctx, date)
	requireOK(t, err)
	if len(names) != count {
		t.Fatalf("got %d of %d writes", len(names), count)
	}
}

func TestAtomicBatches(t *testing.T) {
	ctx := t.Context()
	s := openStore(t, "file::memory:?cache=shared")
	requireOK(t, s.SaveSnapshots(ctx, nil))
	requireOK(t, s.MarkReported(ctx, nil, time.Time{}))
	requireOK(t, s.MarkReleasesSeen(ctx, nil))
	for _, tc := range []struct {
		table string
		write func() error
	}{
		{"snapshots", func() error {
			return s.SaveSnapshots(ctx, []Snapshot{{FullName: "good"}, {FullName: "bad"}})
		}},
		{"reported", func() error { return s.MarkReported(ctx, []string{"good", "bad"}, time.Now()) }},
		{"releases_seen", func() error {
			return s.MarkReleasesSeen(ctx, []ReleaseKey{{FullName: "good"}, {FullName: "bad"}})
		}},
	} {
		t.Run(tc.table, func(t *testing.T) {
			_, err := s.db.ExecContext(ctx, "CREATE TRIGGER reject_"+tc.table+" BEFORE INSERT ON "+tc.table+
				" WHEN NEW.full_name = 'bad' BEGIN SELECT RAISE(ABORT, 'rejected'); END")
			requireOK(t, err)
			if err := tc.write(); err == nil {
				t.Fatal("expected second insert to fail")
			}
			var count int
			requireOK(t, s.db.QueryRowContext(ctx, "SELECT count(*) FROM "+tc.table).Scan(&count))
			if count != 0 {
				t.Fatalf("%d rows survived rollback", count)
			}
		})
	}
}

func TestCanceledContext(t *testing.T) {
	s := openStore(t, ":memory:")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, _, readErr := s.PreviousSnapshot(ctx, "repo", time.Now())
	_, listErr := s.ReportedSince(ctx, time.Now())
	for _, err := range []error{s.Ping(ctx), readErr, listErr, s.SaveSnapshot(ctx, Snapshot{})} {
		if !errors.Is(err, context.Canceled) {
			t.Errorf("got %v, want cancellation", err)
		}
	}
	if _, err := Open(ctx, ":memory:"); !errors.Is(err, context.Canceled) {
		t.Fatalf("open with canceled context: %v", err)
	}
}

func TestFailedMigration(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "migration.db")
	db, err := sql.Open("sqlite", path)
	requireOK(t, err)
	t.Cleanup(func() { requireOK(t, db.Close()) })
	// An existing incompatible table causes index creation to fail after snapshots DDL.
	_, err = db.ExecContext(ctx, "CREATE TABLE reported (full_name TEXT)")
	requireOK(t, err)
	if _, err = Open(ctx, path); err == nil {
		t.Fatal("expected migration failure")
	}
	var version, count int
	requireOK(t, db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version))
	requireOK(t, db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema WHERE name = 'snapshots'").Scan(&count))
	if version != 0 || count != 0 {
		t.Fatalf("partial migration: version %d, snapshots tables %d", version, count)
	}
	_, err = db.ExecContext(ctx, "PRAGMA user_version = 2")
	requireOK(t, err)
	if _, err = Open(ctx, path); err == nil {
		t.Fatal("expected unsupported schema error")
	}
	if _, err = Open(ctx, ""); err == nil {
		t.Fatal("expected empty path error")
	}
	if _, err = Open(ctx, filepath.Join(path, "child.db")); err == nil {
		t.Fatal("expected parent directory error")
	}
}
