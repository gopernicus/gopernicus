//go:build integration

// Integration tests hit a live Turso / libSQL database. Run with:
//
//	go test -tags=integration ./stores/turso/...
//
// They require TURSO_DATABASE_URL and TURSO_AUTH_TOKEN in the environment (or a
// .env loaded by the caller). Absent those, the tests skip loudly — a silent
// green here would claim dialect conformance nothing verified.
package turso

import (
	"context"
	"os"
	"testing"
	"time"

	tursodb "github.com/gopernicus/gopernicus/integrations/datastores/turso"
	"github.com/gopernicus/gopernicus/pockets/cms"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/pockets/cms/storetest"
	"github.com/gopernicus/gopernicus/sdk"
)

// cmsTables are the pocket's tables in child-before-parent order, so a
// truncation pass respects the foreign keys.
var cmsTables = []string{
	"entry_terms",
	"entry_fields",
	"entry_drafts",
	"entry_revisions",
	"entries",
	"menu_items",
	"menus",
	"terms",
	"assets",
	"inquiries",
}

// TestConformance_Turso runs the shared cms storetest suite against a live
// Turso/libSQL database. Each newRepos call opens a connection, applies the
// canonical migrations, and truncates the pocket's tables so every leaf subtest
// starts from a clean, isolated Repositories (the SQL harness half of the
// newRepos contract).
func TestConformance_Turso(t *testing.T) {
	url := os.Getenv("TURSO_DATABASE_URL")
	token := os.Getenv("TURSO_AUTH_TOKEN")
	if url == "" || token == "" {
		t.Skip("TURSO_DATABASE_URL/TURSO_AUTH_TOKEN not set — turso conformance NOT verified")
	}

	storetest.Run(t, func(t *testing.T) cms.Repositories {
		db, err := tursodb.Open(context.Background(), tursodb.Config{URL: sdk.Secret(url), AuthToken: sdk.Secret(token)})
		if err != nil {
			t.Fatalf("connect: %v", err)
		}
		t.Cleanup(func() { db.Close() })

		if err := tursodb.RunMigrations(context.Background(), db, MigrationsFS, MigrationsDir); err != nil {
			t.Fatalf("migrate: %v", err)
		}
		truncate(t, db)
		t.Cleanup(func() { truncate(t, db) })

		return Repositories(db)
	})
}

// truncate clears every cms table so a Repositories starts empty.
func truncate(t *testing.T, db *tursodb.DB) {
	t.Helper()
	ctx := context.Background()
	for _, tbl := range cmsTables {
		if _, err := db.Exec(ctx, "DELETE FROM "+tbl); err != nil {
			t.Fatalf("truncate %s: %v", tbl, err)
		}
	}
}

// TestDraftNanosecondToken_Turso: turso stores the full nanosecond timestamp
// as text, so a draft written before the entry service truncated its clock
// (…123456789) still matches a conditional write expecting exactly that
// token. A store that truncated on compare would leave such a draft stale
// forever.
func TestDraftNanosecondToken_Turso(t *testing.T) {
	url := os.Getenv("TURSO_DATABASE_URL")
	token := os.Getenv("TURSO_AUTH_TOKEN")
	if url == "" || token == "" {
		t.Skip("TURSO_DATABASE_URL/TURSO_AUTH_TOKEN not set — turso nanosecond token NOT verified")
	}
	ctx := context.Background()
	db, err := tursodb.Open(ctx, tursodb.Config{URL: sdk.Secret(url), AuthToken: sdk.Secret(token)})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := tursodb.RunMigrations(ctx, db, MigrationsFS, MigrationsDir); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	truncate(t, db)
	t.Cleanup(func() { truncate(t, db) })

	repos := Repositories(db)
	at := time.Date(2026, 6, 1, 12, 0, 0, 123456789, time.UTC)
	e, err := content.NewEntry(sdk.IDGenerator{}, "article", "Nanos", "", "", "", content.StatusDraft, "", at)
	if err != nil {
		t.Fatal(err)
	}
	if e, err = repos.Entries.Create(ctx, e); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := repos.Drafts.PutDraft(ctx, content.Draft{EntryID: e.ID, Snapshot: "old", UpdatedAt: at}, time.Time{}); err != nil {
		t.Fatalf("PutDraft: %v", err)
	}
	if _, err := repos.Drafts.PutDraft(ctx, content.Draft{EntryID: e.ID, Snapshot: "new", UpdatedAt: at.Add(time.Second)}, at); err != nil {
		t.Fatalf("PutDraft expecting the exact nanosecond token: %v", err)
	}
	if got, err := repos.Drafts.GetDraft(ctx, e.ID); err != nil || got.Snapshot != "new" {
		t.Errorf("GetDraft = %q (err %v), want new", got.Snapshot, err)
	}
}
