package pgx

import (
	"context"
	"errors"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	pgxdb "github.com/gopernicus/gopernicus/integrations/datastores/pgxdb"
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

// TestLive_SlugMigration runs in its own schema: two types sharing a slug fail
// 0026, which rolls back with no ledger row; after a rename the rerun applies
// it; and StatusCheck fails once the index is dropped.
func TestLive_SlugMigration(t *testing.T) {
	dsn := requireDSN(t)
	ctx := context.Background()
	schema, err := pgxdb.NewSchema("cms_slug_migration")
	if err != nil {
		t.Fatalf("NewSchema: %v", err)
	}
	dropSchema(t, dsn, schema)
	t.Cleanup(func() { dropSchema(t, dsn, schema) })
	db := openDB(t, dsn)

	if err := pgxdb.RunMigrations(ctx, db, migrationsBefore(t, slugMigration), MigrationsDir, pgxdb.WithSchema(schema)); err != nil {
		t.Fatalf("migrate to 0025: %v", err)
	}
	for _, row := range [][2]string{{"a1", "article"}, {"p1", "page"}} {
		if _, err := db.Exec(ctx, `INSERT INTO `+schema.Table(entriesTable)+` (id, type, slug, title, status, created_at, updated_at)
			VALUES ($1, $2, 'shared', 'Shared', 'draft', now(), now())`, row[0], row[1]); err != nil {
			t.Fatalf("seed %s: %v", row[1], err)
		}
	}

	if err := pgxdb.RunMigrations(ctx, db, MigrationsFS, MigrationsDir, pgxdb.WithSchema(schema)); err == nil {
		t.Fatal("0026 applied over two types sharing a slug, want a failure")
	}
	ledger := schema.Table("schema_migrations")
	countLedger := func() int {
		t.Helper()
		var n int
		if err := db.QueryRow(ctx, "SELECT count(*) FROM "+ledger+" WHERE version = $1", slugMigration).Scan(&n); err != nil {
			t.Fatalf("count ledger: %v", err)
		}
		return n
	}
	if n := countLedger(); n != 0 {
		t.Fatalf("ledger rows for %s after the failure = %d, want 0", slugMigration, n)
	}
	if err := StatusCheck(ctx, db, WithSchema(schema)); !errors.Is(err, sdk.ErrNotFound) {
		t.Fatalf("StatusCheck before 0026 = %v, want sdk.ErrNotFound", err)
	}

	if _, err := db.Exec(ctx, `UPDATE `+schema.Table(entriesTable)+` SET slug = 'shared-2' WHERE id = 'p1'`); err != nil {
		t.Fatalf("rename: %v", err)
	}
	if err := pgxdb.RunMigrations(ctx, db, MigrationsFS, MigrationsDir, pgxdb.WithSchema(schema)); err != nil {
		t.Fatalf("rerun after the rename: %v", err)
	}
	if n := countLedger(); n != 1 {
		t.Fatalf("ledger rows for %s after the rerun = %d, want 1", slugMigration, n)
	}
	if err := StatusCheck(ctx, db, WithSchema(schema)); err != nil {
		t.Fatalf("StatusCheck after 0026: %v", err)
	}

	if _, err := db.Exec(ctx, "DROP INDEX "+schema.Table(entriesSlugIndex)); err != nil {
		t.Fatalf("drop index: %v", err)
	}
	err = StatusCheck(ctx, db, WithSchema(schema))
	if !errors.Is(err, sdk.ErrNotFound) || !strings.Contains(err.Error(), entriesSlugIndex) || !strings.Contains(err.Error(), slugMigration) {
		t.Errorf("StatusCheck without the slug index = %v, want sdk.ErrNotFound naming %s and %s", err, entriesSlugIndex, slugMigration)
	}

	// An index of that name that is not unique fails too.
	if _, err := db.Exec(ctx, "CREATE INDEX "+entriesSlugIndex+" ON "+schema.Table(entriesTable)+" (slug)"); err != nil {
		t.Fatalf("create plain index: %v", err)
	}
	if err := StatusCheck(ctx, db, WithSchema(schema)); !errors.Is(err, sdk.ErrInvalidInput) || !strings.Contains(err.Error(), "not unique") {
		t.Errorf("StatusCheck with a plain slug index = %v, want sdk.ErrInvalidInput (not unique)", err)
	}
}
