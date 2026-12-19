//go:build integration

package turso

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tursodb "github.com/gopernicus/gopernicus/integrations/datastores/turso"
	"github.com/gopernicus/gopernicus/sdk"
)

// convertScript returns the README's convert-categories SQL block.
func convertScript(t *testing.T) string {
	t.Helper()
	readme, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(readme), "<!-- convert-categories -->\n```sql\n")
	if !ok {
		t.Fatal("README.md has no convert-categories sql block")
	}
	script, _, ok := strings.Cut(rest, "```")
	if !ok {
		t.Fatal("README.md convert-categories block is not closed")
	}
	return script
}

// TestConvertCategories runs the README's convert script on its own local
// file database over a tag "news", a category "news" (the clash) and a
// category "events" with a parent: the clash's links move to the tag, a link
// the tag already has is not a conflict, and "events" becomes a flat tag.
func TestConvertCategories(t *testing.T) {
	ctx := context.Background()
	db, err := tursodb.Open(ctx, tursodb.Config{URL: sdk.Secret("file:" + filepath.Join(t.TempDir(), "convert.db"))})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := tursodb.RunMigrations(ctx, db, MigrationsFS, MigrationsDir); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	const now = "'2026-12-18T00:00:00Z'"
	seed := []string{
		`INSERT INTO terms (id, kind, slug, name, parent_id, created_at, updated_at) VALUES
			('t-news', 'tag', 'news', 'News', '', ` + now + `, ` + now + `),
			('c-news', 'category', 'news', 'News', '', ` + now + `, ` + now + `),
			('c-events', 'category', 'events', 'Events', 'c-news', ` + now + `, ` + now + `)`,
		`INSERT INTO entries (id, type, slug, title, status, created_at, updated_at) VALUES
			('e1', 'article', 'one', 'One', 'draft', ` + now + `, ` + now + `),
			('e2', 'article', 'two', 'Two', 'draft', ` + now + `, ` + now + `),
			('e3', 'article', 'three', 'Three', 'draft', ` + now + `, ` + now + `)`,
		`INSERT INTO entry_terms (entry_id, term_id) VALUES
			('e1', 'c-news'), ('e2', 'c-news'), ('e2', 't-news'), ('e3', 'c-events')`,
	}
	for _, q := range seed {
		if _, err := db.Exec(ctx, q); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	if _, err := db.Exec(ctx, convertScript(t)); err != nil {
		t.Fatalf("convert: %v", err)
	}

	read := func(q string) []string {
		t.Helper()
		rows, err := db.Query(ctx, q)
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				t.Fatal(err)
			}
			out = append(out, s)
		}
		return out
	}
	if got, want := read(`SELECT id || ':' || kind || ':' || slug || ':' || parent_id FROM terms ORDER BY id`), []string{"c-events:tag:events:", "t-news:tag:news:"}; !slices.Equal(got, want) {
		t.Errorf("terms = %v, want %v", got, want)
	}
	if got, want := read(`SELECT entry_id || ':' || term_id FROM entry_terms ORDER BY entry_id, term_id`), []string{"e1:t-news", "e2:t-news", "e3:c-events"}; !slices.Equal(got, want) {
		t.Errorf("entry_terms = %v, want %v", got, want)
	}
}
