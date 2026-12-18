//go:build integration

package turso

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"testing"
	"testing/fstest"

	tursodb "github.com/gopernicus/gopernicus/integrations/datastores/turso"
	"github.com/gopernicus/gopernicus/sdk"
)

// slugMigration is the migration that makes slugs unique across every type.
const slugMigration = "0026_entries_slug_unique.sql"

// migrationsBefore returns the canonical migrations that sort before name.
func migrationsBefore(t *testing.T, name string) fstest.MapFS {
	t.Helper()
	out := fstest.MapFS{}
	entries, err := fs.ReadDir(MigrationsFS, MigrationsDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() || e.Name() >= name {
			continue
		}
		data, err := fs.ReadFile(MigrationsFS, MigrationsDir+"/"+e.Name())
		if err != nil {
			t.Fatal(err)
		}
		out[MigrationsDir+"/"+e.Name()] = &fstest.MapFile{Data: data}
	}
	return out
}

// TestSlugMigration_DuplicateFailsAndRerunSucceeds runs on its own local
// file database, never the shared one: two types sharing a slug fail 0026,
// which rolls back with no ledger row; after a rename the rerun applies it.
func TestSlugMigration_DuplicateFailsAndRerunSucceeds(t *testing.T) {
	ctx := context.Background()
	db, err := tursodb.Open(ctx, tursodb.Config{URL: sdk.Secret("file:" + filepath.Join(t.TempDir(), "slugs.db"))})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	if err := tursodb.RunMigrations(ctx, db, migrationsBefore(t, slugMigration), MigrationsDir); err != nil {
		t.Fatalf("migrate to 0025: %v", err)
	}
	for _, row := range [][2]string{{"a1", "article"}, {"p1", "page"}} {
		if _, err := db.Exec(ctx, `INSERT INTO entries (id, type, slug, title, status, created_at, updated_at)
			VALUES (?, ?, 'shared', 'Shared', 'draft', '2026-12-18T00:00:00Z', '2026-12-18T00:00:00Z')`, row[0], row[1]); err != nil {
			t.Fatalf("seed %s: %v", row[1], err)
		}
	}

	if err := tursodb.RunMigrations(ctx, db, MigrationsFS, MigrationsDir); err == nil {
		t.Fatal("0026 applied over two types sharing a slug, want a failure")
	}
	if n := ledgerRows(t, db, slugMigration); n != 0 {
		t.Fatalf("ledger rows for %s after the failure = %d, want 0", slugMigration, n)
	}
	if indexExists(t, db) {
		t.Fatal("idx_entries_slug exists after the failed migration")
	}

	if _, err := db.Exec(ctx, `UPDATE entries SET slug = 'shared-2' WHERE id = 'p1'`); err != nil {
		t.Fatalf("rename: %v", err)
	}
	if err := tursodb.RunMigrations(ctx, db, MigrationsFS, MigrationsDir); err != nil {
		t.Fatalf("rerun after the rename: %v", err)
	}
	if n := ledgerRows(t, db, slugMigration); n != 1 {
		t.Fatalf("ledger rows for %s after the rerun = %d, want 1", slugMigration, n)
	}
	if !indexExists(t, db) {
		t.Fatal("idx_entries_slug missing after the rerun")
	}
	_, err = db.Exec(ctx, `INSERT INTO entries (id, type, slug, title, status, created_at, updated_at)
		VALUES ('x1', 'post', 'shared', 'Shared', 'draft', '2026-12-18T00:00:00Z', '2026-12-18T00:00:00Z')`)
	if !errors.Is(err, sdk.ErrAlreadyExists) {
		t.Errorf("insert of a third type on a taken slug: err=%v, want sdk.ErrAlreadyExists", err)
	}
}

func ledgerRows(t *testing.T, db *tursodb.DB, version string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(context.Background(), "SELECT count(*) FROM schema_migrations WHERE version = ?", version).Scan(&n); err != nil {
		t.Fatalf("count ledger: %v", err)
	}
	return n
}

func indexExists(t *testing.T, db *tursodb.DB) bool {
	t.Helper()
	var n int
	if err := db.QueryRow(context.Background(), "SELECT count(*) FROM sqlite_master WHERE type = 'index' AND name = 'idx_entries_slug'").Scan(&n); err != nil {
		t.Fatalf("probe index: %v", err)
	}
	return n == 1
}
