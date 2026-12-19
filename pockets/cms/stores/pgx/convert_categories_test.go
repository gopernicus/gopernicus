package pgx

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"

	pgxdb "github.com/gopernicus/gopernicus/integrations/datastores/pgxdb"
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

// TestLive_ConvertCategories runs the README's convert script in its own
// schema over a tag "news", a category "news" (the clash) and a category
// "events" with a parent: the clash's links move to the tag, a link the tag
// already has is not a conflict, and "events" becomes a flat tag.
func TestLive_ConvertCategories(t *testing.T) {
	dsn := requireDSN(t)
	ctx := context.Background()
	schema, err := pgxdb.NewSchema("cms_convert_categories")
	if err != nil {
		t.Fatalf("NewSchema: %v", err)
	}
	dropSchema(t, dsn, schema)
	t.Cleanup(func() { dropSchema(t, dsn, schema) })
	db := openDB(t, dsn)
	if err := pgxdb.RunMigrations(ctx, db, MigrationsFS, MigrationsDir, pgxdb.WithSchema(schema)); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	seed := []string{
		`INSERT INTO terms (id, kind, slug, name, parent_id, created_at, updated_at) VALUES
			('t-news', 'tag', 'news', 'News', '', now(), now()),
			('c-news', 'category', 'news', 'News', '', now(), now()),
			('c-events', 'category', 'events', 'Events', 'c-news', now(), now())`,
		`INSERT INTO entries (id, type, slug, title, status, created_at, updated_at) VALUES
			('e1', 'article', 'one', 'One', 'draft', now(), now()),
			('e2', 'article', 'two', 'Two', 'draft', now(), now()),
			('e3', 'article', 'three', 'Three', 'draft', now(), now())`,
		`INSERT INTO entry_terms (entry_id, term_id) VALUES
			('e1', 'c-news'), ('e2', 'c-news'), ('e2', 't-news'), ('e3', 'c-events')`,
	}
	for _, q := range seed {
		if _, err := db.Exec(ctx, `SET search_path TO "`+schema.String()+`"; `+q); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	script := strings.Replace(convertScript(t), "BEGIN;", `BEGIN; SET LOCAL search_path TO "`+schema.String()+`";`, 1)
	if _, err := db.Exec(ctx, script); err != nil {
		t.Fatalf("convert: %v", err)
	}

	rows, err := db.Query(ctx, `SELECT id || ':' || kind || ':' || slug || ':' || parent_id FROM `+schema.Table(termsTable)+` ORDER BY id`)
	if err != nil {
		t.Fatalf("read terms: %v", err)
	}
	var terms []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		terms = append(terms, s)
	}
	if want := []string{"c-events:tag:events:", "t-news:tag:news:"}; !slices.Equal(terms, want) {
		t.Errorf("terms = %v, want %v", terms, want)
	}

	rows, err = db.Query(ctx, `SELECT entry_id || ':' || term_id FROM `+schema.Table(entryTermsTable)+` ORDER BY entry_id, term_id`)
	if err != nil {
		t.Fatalf("read links: %v", err)
	}
	var links []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		links = append(links, s)
	}
	if want := []string{"e1:t-news", "e2:t-news", "e3:c-events"}; !slices.Equal(links, want) {
		t.Errorf("entry_terms = %v, want %v", links, want)
	}
}
