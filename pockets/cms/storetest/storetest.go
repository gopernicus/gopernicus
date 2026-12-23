// Package storetest is the conformance suite for the CMS pocket's repository
// ports: every store that fills a cms.Repositories — the in-package reference
// implementation, a host memstore (examples/minimal), and each dialect adapter
// (pockets/cms/stores/turso, .../postgres) — should pass Run against a freshly
// wired, isolated Repositories. Modeled on sdk/capabilities/cacher/cachertest's
// Run(t, newImpl) pattern, scaled to a repository set so cross-table behavior
// (entry↔term association, cascade on entry delete) is exercised, not ports in
// isolation.
//
// The port doc comments are the spec; this suite is their executable form. It
// imports stdlib + sdk + the cms pocket's own packages only (guard G2 forbids
// a driver import here), so pockets/cms's own `go test ./...` runs it against
// the reference implementation (see reference_test.go).
package storetest

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/gopernicus/gopernicus/pockets/cms"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/media"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/menus"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/messaging"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/taxonomy"
	"github.com/gopernicus/gopernicus/sdk"

	listing "github.com/gopernicus/gopernicus/sdk/pkg/list"
)

// ids is the suite's entity-ID generator: the default nanoid strategy (the
// zero IDGenerator; the pocket itself resolves a zero Config.IDs to UUIDv7).
var ids = sdk.IDGenerator{}

// dbIDs is the sdk.DatabaseID strategy: entities reach Create with an empty
// ID and the store must assign the database-generated key (amended D10).
var dbIDs = sdk.NewIDGenerator(sdk.DatabaseID)

// suiteBase is the reference instant the suite stamps its rows from. Kept
// microsecond-aligned so the precision case (below) controls the sub-microsecond
// digits explicitly rather than inheriting them from the wall clock.
var suiteBase = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

// orderField is the keyset order column entries are paginated by; it must match
// the cursor's order field so a stale cursor from a different sort is ignored.
const orderField = "created_at"

// Run exercises the cms.Repositories contract against a clean, isolated set
// obtained from newRepos for each leaf subtest. newRepos MUST return a CLEAN,
// isolated Repositories per call: SQL-backed harnesses truncate their tables
// (via t.Cleanup and/or up front); memory harnesses return a fresh instance.
func Run(t *testing.T, newRepos func(t *testing.T) cms.Repositories) {
	t.Helper()

	t.Run("Entries", func(t *testing.T) {
		t.Run("CRUDRoundTrip", func(t *testing.T) { testEntriesCRUD(t, newRepos(t)) })
		t.Run("AbsentNotFound", func(t *testing.T) { testEntriesAbsent(t, newRepos(t)) })
		t.Run("SlugUniqueness", func(t *testing.T) { testEntriesUniqueness(t, newRepos(t)) })
		t.Run("DBGeneratedIDOnEmpty", func(t *testing.T) { testEntriesDBGeneratedID(t, newRepos(t)) })
		t.Run("TermAssociationAndCascade", func(t *testing.T) { testEntriesTerms(t, newRepos(t)) })
		t.Run("CursorPagination", func(t *testing.T) { testEntriesPagination(t, newRepos(t)) })
		t.Run("StaleAndEmptyCursor", func(t *testing.T) { testEntriesCursorEdges(t, newRepos(t)) })
		t.Run("TimestampPrecision", func(t *testing.T) { testEntriesPrecision(t, newRepos(t)) })
		t.Run("GetMany", func(t *testing.T) { testEntriesGetMany(t, newRepos(t)) })
		t.Run("SearchTitle", func(t *testing.T) { testEntriesSearchTitle(t, newRepos(t)) })
		t.Run("TextByteExact", func(t *testing.T) { testEntriesTextByteExact(t, newRepos(t)) })
		t.Run("List", func(t *testing.T) {
			runEntriesPagedFamily(t, newRepos,
				func(repos cms.Repositories, ctx context.Context, req listing.Request) (listing.Page[content.Entry], error) {
					return repos.Entries.List(ctx, content.EntryQuery{Type: "article", Request: req})
				},
				seedFamilyEntries,
			)
		})
		t.Run("ByTerm", func(t *testing.T) {
			runEntriesPagedFamily(t, newRepos,
				func(repos cms.Repositories, ctx context.Context, req listing.Request) (listing.Page[content.Entry], error) {
					return repos.Entries.ListByTerm(ctx, "term-fam", content.EntryQuery{Type: "article", Request: req})
				},
				seedFamilyEntriesByTerm,
			)
		})
		t.Run("ByTermTypes", func(t *testing.T) {
			runEntriesPagedFamily(t, newRepos,
				func(repos cms.Repositories, ctx context.Context, req listing.Request) (listing.Page[content.Entry], error) {
					return repos.Entries.ListByTerm(ctx, "term-fam", content.EntryQuery{Types: []string{"article", "post"}, Request: req})
				},
				seedFamilyEntriesByTermTypes,
			)
		})
		t.Run("ByTermTypesMixedAndRefusals", func(t *testing.T) { testEntriesByTermTypes(t, newRepos(t)) })
		t.Run("ByTermTypesPublishedCount", func(t *testing.T) { testEntriesByTermTypesPublished(t, newRepos(t)) })
		t.Run("ListRefusesTypes", func(t *testing.T) { testEntriesListRefusesTypes(t, newRepos(t)) })
	})

	t.Run("Terms", func(t *testing.T) {
		t.Run("CRUDRoundTrip", func(t *testing.T) { testTermsCRUD(t, newRepos(t)) })
		t.Run("AbsentNotFound", func(t *testing.T) { testTermsAbsent(t, newRepos(t)) })
		t.Run("KindSlugUniqueness", func(t *testing.T) { testTermsUniqueness(t, newRepos(t)) })
		t.Run("DBGeneratedIDOnEmpty", func(t *testing.T) { testTermsDBGeneratedID(t, newRepos(t)) })
		t.Run("SuppliedIDStoredVerbatim", func(t *testing.T) { testTermsSuppliedID(t, newRepos(t)) })
		t.Run("ListByKindOrdered", func(t *testing.T) { testTermsListByKind(t, newRepos(t)) })
		t.Run("CategoriesInert", func(t *testing.T) { testTermsCategoriesInert(t, newRepos(t)) })
	})

	t.Run("Menus", func(t *testing.T) {
		t.Run("CRUDRoundTrip", func(t *testing.T) { testMenusCRUD(t, newRepos(t)) })
		t.Run("AbsentNotFound", func(t *testing.T) { testMenusAbsent(t, newRepos(t)) })
		t.Run("SlugUniqueness", func(t *testing.T) { testMenusUniqueness(t, newRepos(t)) })
		t.Run("Items", func(t *testing.T) { testMenuItems(t, newRepos(t)) })
		t.Run("DBGeneratedIDOnEmpty", func(t *testing.T) { testMenusDBGeneratedID(t, newRepos(t)) })
		t.Run("SuppliedIDStoredVerbatim", func(t *testing.T) { testMenusSuppliedID(t, newRepos(t)) })
		t.Run("UpdateAndDelete", func(t *testing.T) { testMenusUpdateAndDelete(t, newRepos(t)) })
	})

	t.Run("Media", func(t *testing.T) {
		t.Run("CRUDRoundTrip", func(t *testing.T) { testMediaCRUD(t, newRepos(t)) })
		t.Run("AbsentNotFound", func(t *testing.T) { testMediaAbsent(t, newRepos(t)) })
		t.Run("ListNewestFirst", func(t *testing.T) { testMediaListOrder(t, newRepos(t)) })
		t.Run("ListPagesAcrossEqualCreatedAt", func(t *testing.T) { testMediaListPaging(t, newRepos(t)) })
		t.Run("SearchFilename", func(t *testing.T) { testMediaSearchFilename(t, newRepos(t)) })
		t.Run("SearchPaged", func(t *testing.T) { testMediaSearchPaged(t, newRepos(t)) })
		t.Run("CursorEdges", func(t *testing.T) { testMediaCursorEdges(t, newRepos(t)) })
		t.Run("DBGeneratedIDOnEmpty", func(t *testing.T) { testMediaDBGeneratedID(t, newRepos(t)) })
		t.Run("SuppliedIDStoredVerbatim", func(t *testing.T) { testMediaSuppliedID(t, newRepos(t)) })
		t.Run("DimensionsAltGetMany", func(t *testing.T) { testMediaDimensionsAndAlt(t, newRepos(t)) })
	})

	t.Run("WorkingCopy", func(t *testing.T) {
		t.Run("DraftsRoundTrip", func(t *testing.T) { testDraftsRoundTrip(t, newRepos(t)) })
		t.Run("DraftsConditional", func(t *testing.T) { testDraftsConditional(t, newRepos(t)) })
		t.Run("DraftsStoredToken", func(t *testing.T) { testDraftsStoredToken(t, newRepos(t)) })
		t.Run("DraftsConcurrentWriters", func(t *testing.T) { testDraftsConcurrentWriters(t, newRepos(t)) })
		t.Run("GetDrafts", func(t *testing.T) { testDraftsGetDrafts(t, newRepos(t)) })
		t.Run("ListDraftsNewestFirst", func(t *testing.T) { testDraftsListNewestFirst(t, newRepos(t)) })
		t.Run("ListDraftsTypeScoped", func(t *testing.T) { testDraftsListTypeScoped(t, newRepos(t)) })
		t.Run("RevisionsAppendAndList", func(t *testing.T) { testRevisionsAppendAndList(t, newRepos(t)) })
		t.Run("Cascades", func(t *testing.T) { testWorkingCopyCascades(t, newRepos(t)) })
	})

	t.Run("Inquiries", func(t *testing.T) {
		t.Run("CreateAndListNewestFirst", func(t *testing.T) { testInquiries(t, newRepos(t)) })
		t.Run("DBGeneratedIDOnEmpty", func(t *testing.T) { testInquiriesDBGeneratedID(t, newRepos(t)) })
		t.Run("SuppliedIDStoredVerbatim", func(t *testing.T) { testInquiriesSuppliedID(t, newRepos(t)) })
		t.Run("DeleteAbsentNotFound", func(t *testing.T) { testInquiriesDeleteAbsent(t, newRepos(t)) })
		t.Run("DeleteByEmailCaseInsensitive", func(t *testing.T) { testInquiriesDeleteByEmail(t, newRepos(t)) })
		t.Run("PurgeBeforeBounded", func(t *testing.T) { testInquiriesPurgeBefore(t, newRepos(t)) })
		t.Run("PurgeBeforeLimitZeroRefused", func(t *testing.T) { testInquiriesPurgeLimitRefused(t, newRepos(t)) })
	})
}

// --- helpers ---

// newEntry builds a spine-complete draft entry with the given identity and
// timestamp; callers set Fields/Status/Terms as a case needs. Constructed
// directly (not via content.NewEntry) so the suite controls (id, created_at) —
// the two columns keyset pagination and the precision case turn on.
func newEntry(id, typ, slug, title string, status content.Status, createdAt time.Time) content.Entry {
	if status == "" {
		status = content.StatusDraft
	}
	return content.Entry{
		ID:        id,
		Type:      typ,
		Slug:      slug,
		Title:     title,
		Status:    status,
		Template:  "default",
		Fields:    content.Fields{},
		CreatedAt: createdAt.UTC(),
		UpdatedAt: createdAt.UTC(),
	}
}

// collectEntries walks every page of repo.List(q) with the given limit,
// following NextCursor until HasMore is false. It fails on a duplicate id across
// pages or a page that exceeds the limit, and returns the full traversal in
// order — the raw material for the completeness and ordering assertions.
func collectEntries(t *testing.T, repo content.EntryRepository, q content.EntryQuery, limit int) []content.Entry {
	t.Helper()
	ctx := context.Background()
	q.Limit = limit
	q.Cursor = ""

	var out []content.Entry
	seen := map[string]bool{}
	for i := 0; i < 1000; i++ {
		page, err := repo.List(ctx, q)
		if err != nil {
			t.Fatalf("List(page %d): %v", i, err)
		}
		if len(page.Items) > limit {
			t.Fatalf("page %d returned %d items, exceeds limit %d", i, len(page.Items), limit)
		}
		for _, e := range page.Items {
			if seen[e.ID] {
				t.Errorf("id %q returned on more than one page (skipped/duplicated boundary)", e.ID)
			}
			seen[e.ID] = true
			out = append(out, e)
		}
		if !page.HasMore {
			return out
		}
		if page.NextCursor == "" {
			t.Fatal("List reported HasMore but returned an empty NextCursor")
		}
		q.Cursor = page.NextCursor
	}
	t.Fatal("pagination did not terminate within 1000 pages")
	return nil
}

// assertEntriesDesc verifies items are non-increasing under (created_at, id) —
// the stable order every store promises. It reads the RETURNED created_at values
// (a store may have truncated them to its native precision), so it holds for
// nanosecond stores and microsecond stores alike; it asserts ordering, never
// that a store preserved sub-microsecond fidelity.
func assertEntriesDesc(t *testing.T, items []content.Entry) {
	t.Helper()
	for i := 1; i < len(items); i++ {
		prev, cur := items[i-1], items[i]
		if prev.CreatedAt.Before(cur.CreatedAt) ||
			(prev.CreatedAt.Equal(cur.CreatedAt) && prev.ID < cur.ID) {
			t.Errorf("entries not in (created_at, id) DESC order at index %d: %q@%s then %q@%s",
				i, prev.ID, prev.CreatedAt, cur.ID, cur.CreatedAt)
		}
	}
}

// assertSameIDs checks the returned set equals want exactly (no skips, no dupes).
func assertSameIDs(t *testing.T, got []content.Entry, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("traversal returned %d entries, want %d", len(got), len(want))
	}
	gotSet := map[string]bool{}
	for _, e := range got {
		gotSet[e.ID] = true
	}
	for _, id := range want {
		if !gotSet[id] {
			t.Errorf("entry %q missing from traversal (skipped)", id)
		}
	}
}

// --- Entries ---

func testEntriesCRUD(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	repo := repos.Entries

	e := newEntry("e-crud", "article", "first-post", "First Post", content.StatusPublished, suiteBase)
	e.Excerpt = "the excerpt"
	e.Author = "demo"
	e.Body = "the body"
	e.Fields = content.Fields{
		"subtitle": {Kind: content.KindText, Raw: "sub"},
		"rating":   {Kind: content.KindNumber, Raw: "5"},
	}
	if _, err := repo.Create(ctx, e); err != nil {
		t.Fatalf("Create: %v", err)
	}

	got, err := repo.Get(ctx, "e-crud")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Title != "First Post" || got.Excerpt != "the excerpt" || got.Author != "demo" {
		t.Errorf("Get spine mismatch: %+v", got)
	}
	if got.Fields.String("subtitle") != "sub" || got.Fields.Int("rating") != 5 {
		t.Errorf("Get fields mismatch: %+v", got.Fields)
	}

	bySlug, err := repo.GetBySlug(ctx, "first-post")
	if err != nil || bySlug.ID != "e-crud" {
		t.Fatalf("GetBySlug: id=%q err=%v", bySlug.ID, err)
	}

	// Update replaces both spine and the entire custom-field set.
	upd := got
	upd.Excerpt = "edited excerpt"
	upd.Fields = content.Fields{"subtitle": {Kind: content.KindText, Raw: "sub2"}}
	if _, err := repo.Update(ctx, "e-crud", upd); err != nil {
		t.Fatalf("Update: %v", err)
	}
	reget, err := repo.Get(ctx, "e-crud")
	if err != nil {
		t.Fatalf("Get after Update: %v", err)
	}
	if reget.Excerpt != "edited excerpt" || reget.Fields.String("subtitle") != "sub2" {
		t.Errorf("Update not reflected: %+v", reget)
	}
	if reget.Fields.String("rating") != "" {
		t.Errorf("Update did not replace fields; stale rating=%q remains", reget.Fields.String("rating"))
	}

	if err := repo.Delete(ctx, "e-crud"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := repo.Get(ctx, "e-crud"); !errors.Is(err, sdk.ErrNotFound) {
		t.Errorf("Get after Delete: err=%v, want ErrNotFound", err)
	}
}

func testEntriesAbsent(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	repo := repos.Entries

	if _, err := repo.Get(ctx, "nope"); !errors.Is(err, sdk.ErrNotFound) {
		t.Errorf("Get(absent): err=%v, want ErrNotFound", err)
	}
	if _, err := repo.GetBySlug(ctx, "nope"); !errors.Is(err, sdk.ErrNotFound) {
		t.Errorf("GetBySlug(absent): err=%v, want ErrNotFound", err)
	}
	if _, err := repo.Update(ctx, "nope", newEntry("nope", "article", "nope", "Nope", content.StatusDraft, suiteBase)); !errors.Is(err, sdk.ErrNotFound) {
		t.Errorf("Update(absent): err=%v, want ErrNotFound", err)
	}
	if err := repo.Delete(ctx, "nope"); !errors.Is(err, sdk.ErrNotFound) {
		t.Errorf("Delete(absent): err=%v, want ErrNotFound", err)
	}
}

func testEntriesUniqueness(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	repo := repos.Entries

	a := newEntry("e-uniq-1", "article", "same-slug", "Same Slug", content.StatusDraft, suiteBase)
	if _, err := repo.Create(ctx, a); err != nil {
		t.Fatalf("first Create: %v", err)
	}
	dup := newEntry("e-uniq-2", "article", "same-slug", "Same Slug", content.StatusDraft, suiteBase)
	if _, err := repo.Create(ctx, dup); !errors.Is(err, sdk.ErrAlreadyExists) {
		t.Errorf("Create colliding slug, same type: err=%v, want ErrAlreadyExists", err)
	}
	// Slugs are unique across every type: the same slug under another type
	// collides too.
	other := newEntry("e-uniq-3", "page", "same-slug", "Same Slug", content.StatusDraft, suiteBase)
	if _, err := repo.Create(ctx, other); !errors.Is(err, sdk.ErrAlreadyExists) {
		t.Errorf("Create same slug, different type: err=%v, want ErrAlreadyExists", err)
	}
	// The untyped lookup finds an entry whatever its type.
	page := newEntry("e-uniq-5", "page", "a-page", "A Page", content.StatusDraft, suiteBase)
	if _, err := repo.Create(ctx, page); err != nil {
		t.Fatalf("Create page: %v", err)
	}
	if got, err := repo.GetBySlug(ctx, "a-page"); err != nil || got.ID != page.ID || got.Type != "page" {
		t.Errorf("GetBySlug(a-page): id=%q type=%q err=%v, want %s/page", got.ID, got.Type, err, page.ID)
	}
	// An Update that moves an entry onto a slug held by any type collides, and
	// leaves the entry as it was; keeping its own slug does not collide.
	b := newEntry("e-uniq-4", "article", "other-slug", "Other Slug", content.StatusDraft, suiteBase)
	if _, err := repo.Create(ctx, b); err != nil {
		t.Fatalf("Create second article: %v", err)
	}
	moved := b
	moved.Slug = "same-slug"
	if _, err := repo.Update(ctx, b.ID, moved); !errors.Is(err, sdk.ErrAlreadyExists) {
		t.Errorf("Update onto a taken slug, same type: err=%v, want ErrAlreadyExists", err)
	}
	moved.Slug = "a-page"
	if _, err := repo.Update(ctx, b.ID, moved); !errors.Is(err, sdk.ErrAlreadyExists) {
		t.Errorf("Update onto a slug another type holds: err=%v, want ErrAlreadyExists", err)
	}
	if got, err := repo.Get(ctx, b.ID); err != nil || got.Slug != "other-slug" {
		t.Errorf("after refused Update: slug=%q err=%v, want other-slug", got.Slug, err)
	}
	kept := b
	kept.Title = "Retitled"
	if _, err := repo.Update(ctx, b.ID, kept); err != nil {
		t.Errorf("Update keeping its own slug: err=%v, want nil", err)
	}
}

func testEntriesTerms(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	entries := repos.Entries

	term, err := taxonomy.NewTerm(ids, taxonomy.KindTag, "News", suiteBase)
	if err != nil {
		t.Fatalf("NewTerm: %v", err)
	}
	term, err = repos.Terms.Create(ctx, term)
	if err != nil {
		t.Fatalf("Create term: %v", err)
	}

	e1 := newEntry("e-term-1", "article", "post-one", "Post One", content.StatusPublished, suiteBase.Add(time.Minute))
	e2 := newEntry("e-term-2", "article", "post-two", "Post Two", content.StatusPublished, suiteBase)
	if _, err := entries.Create(ctx, e1); err != nil {
		t.Fatalf("Create e1: %v", err)
	}
	if _, err := entries.Create(ctx, e2); err != nil {
		t.Fatalf("Create e2: %v", err)
	}

	if err := entries.SetTerms(ctx, "e-term-1", []string{term.ID}); err != nil {
		t.Fatalf("SetTerms e1: %v", err)
	}
	if err := entries.SetTerms(ctx, "e-term-2", []string{term.ID}); err != nil {
		t.Fatalf("SetTerms e2: %v", err)
	}

	// Get hydrates the association.
	got, err := entries.Get(ctx, "e-term-1")
	if err != nil {
		t.Fatalf("Get e1: %v", err)
	}
	if len(got.TermIDs) != 1 || got.TermIDs[0] != term.ID {
		t.Errorf("Get e1 TermIDs=%v, want [%s]", got.TermIDs, term.ID)
	}

	// ListByTerm returns both associated entries.
	q := content.EntryQuery{Type: "article", Request: listing.Request{Limit: 10}}
	page, err := entries.ListByTerm(ctx, term.ID, q)
	if err != nil {
		t.Fatalf("ListByTerm: %v", err)
	}
	assertSameIDs(t, page.Items, []string{"e-term-1", "e-term-2"})

	// SetTerms replaces (not appends): clearing e2 drops it from the term.
	if err := entries.SetTerms(ctx, "e-term-2", nil); err != nil {
		t.Fatalf("SetTerms e2 clear: %v", err)
	}
	page, err = entries.ListByTerm(ctx, term.ID, q)
	if err != nil {
		t.Fatalf("ListByTerm after clear: %v", err)
	}
	assertSameIDs(t, page.Items, []string{"e-term-1"})

	// Deleting e1 cascades its association: ListByTerm is now empty.
	if err := entries.Delete(ctx, "e-term-1"); err != nil {
		t.Fatalf("Delete e1: %v", err)
	}
	page, err = entries.ListByTerm(ctx, term.ID, q)
	if err != nil {
		t.Fatalf("ListByTerm after delete: %v", err)
	}
	if len(page.Items) != 0 {
		t.Errorf("ListByTerm after entry delete = %d items, want 0 (association should cascade)", len(page.Items))
	}
}

// testEntriesByTermTypes pins ListByTerm over a type set: entries of every
// listed type, newest first across types; an unlisted type is excluded; and a
// query setting both Type and Types, or neither, is refused.
func testEntriesByTermTypes(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	entries := repos.Entries
	seed := []content.Entry{
		newEntry("mix-a", "article", "mix-a", "Mix A", content.StatusPublished, suiteBase.Add(1*time.Minute)),
		newEntry("mix-p", "post", "mix-p", "Mix P", content.StatusPublished, suiteBase.Add(3*time.Minute)),
		newEntry("mix-g", "page", "mix-g", "Mix G", content.StatusPublished, suiteBase.Add(2*time.Minute)),
		newEntry("mix-s", "snippet", "mix-s", "Mix S", content.StatusPublished, suiteBase.Add(4*time.Minute)),
	}
	for _, e := range seed {
		if _, err := entries.Create(ctx, e); err != nil {
			t.Fatalf("Create %s: %v", e.ID, err)
		}
		if err := entries.SetTerms(ctx, e.ID, []string{"term-mix"}); err != nil {
			t.Fatalf("SetTerms %s: %v", e.ID, err)
		}
	}

	page, err := entries.ListByTerm(ctx, "term-mix", content.EntryQuery{Types: []string{"article", "post", "page"}, Request: listing.Request{Limit: 10}})
	if err != nil {
		t.Fatalf("ListByTerm(Types): %v", err)
	}
	if got, want := entryIDsOf(page.Items), []string{"mix-p", "mix-g", "mix-a"}; !equalStrings(got, want) {
		t.Errorf("ListByTerm(Types) = %v, want %v (newest first across types, snippet excluded)", got, want)
	}

	page, err = entries.ListByTerm(ctx, "term-mix", content.EntryQuery{Type: "post", Request: listing.Request{Limit: 10}})
	if err != nil {
		t.Fatalf("ListByTerm(Type): %v", err)
	}
	if got, want := entryIDsOf(page.Items), []string{"mix-p"}; !equalStrings(got, want) {
		t.Errorf("ListByTerm(Type post) = %v, want %v", got, want)
	}

	for name, q := range map[string]content.EntryQuery{
		"both":    {Type: "article", Types: []string{"post"}},
		"neither": {},
	} {
		if _, err := entries.ListByTerm(ctx, "term-mix", q); !errors.Is(err, sdk.ErrInvalidInput) {
			t.Errorf("ListByTerm(%s Type/Types) err = %v, want sdk.ErrInvalidInput", name, err)
		}
	}
}

// testEntriesByTermTypesPublished pins Types with Status: under one term,
// drafts and published entries of two types list only the published rows,
// and the requested Total counts only them.
func testEntriesByTermTypesPublished(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	entries := repos.Entries
	seed := []content.Entry{
		newEntry("pub-a", "article", "pub-a", "Pub A", content.StatusPublished, suiteBase.Add(1*time.Minute)),
		newEntry("pub-p", "post", "pub-p", "Pub P", content.StatusPublished, suiteBase.Add(2*time.Minute)),
		newEntry("drf-a", "article", "drf-a", "Draft A", content.StatusDraft, suiteBase.Add(3*time.Minute)),
		newEntry("drf-p", "post", "drf-p", "Draft P", content.StatusDraft, suiteBase.Add(4*time.Minute)),
	}
	for _, e := range seed {
		if _, err := entries.Create(ctx, e); err != nil {
			t.Fatalf("Create %s: %v", e.ID, err)
		}
		if err := entries.SetTerms(ctx, e.ID, []string{"term-pub"}); err != nil {
			t.Fatalf("SetTerms %s: %v", e.ID, err)
		}
	}
	page, err := entries.ListByTerm(ctx, "term-pub", content.EntryQuery{
		Types:   []string{"article", "post"},
		Status:  content.StatusPublished,
		Request: listing.Request{Limit: 10, WithCount: true},
	})
	if err != nil {
		t.Fatalf("ListByTerm(Types, published): %v", err)
	}
	if got, want := entryIDsOf(page.Items), []string{"pub-p", "pub-a"}; !equalStrings(got, want) {
		t.Errorf("ListByTerm(Types, published) = %v, want %v", got, want)
	}
	if page.Total == nil || *page.Total != 2 {
		t.Errorf("ListByTerm(Types, published) Total = %v, want 2", page.Total)
	}
}

// testEntriesListRefusesTypes: Types is for ListByTerm only, so a List query
// setting it is refused rather than silently ignored.
func testEntriesListRefusesTypes(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	if _, err := repos.Entries.Create(ctx, newEntry("lt-a", "article", "lt-a", "LT A", content.StatusPublished, suiteBase)); err != nil {
		t.Fatalf("Create: %v", err)
	}
	for name, q := range map[string]content.EntryQuery{
		"types":          {Types: []string{"article"}},
		"type and types": {Type: "article", Types: []string{"article"}},
	} {
		if _, err := repos.Entries.List(ctx, q); !errors.Is(err, sdk.ErrInvalidInput) {
			t.Errorf("List(%s) err = %v, want sdk.ErrInvalidInput", name, err)
		}
	}
}

func testEntriesPagination(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	repo := repos.Entries

	// Five entries with distinct, ascending timestamps → clean (created_at DESC)
	// order and ≥2 page boundaries at limit 2.
	var ids []string
	for i := 0; i < 5; i++ {
		id := entryID("pg", i)
		ids = append(ids, id)
		e := newEntry(id, "article", slugFor("pg", i), "Page Entry", content.StatusDraft, suiteBase.Add(time.Duration(i)*time.Minute))
		if _, err := repo.Create(ctx, e); err != nil {
			t.Fatalf("Create %s: %v", id, err)
		}
	}

	q := content.EntryQuery{Type: "article"}
	got := collectEntries(t, repo, q, 2)
	assertSameIDs(t, got, ids)
	assertEntriesDesc(t, got)

	// The largest timestamp (last created) sorts first under DESC order.
	if len(got) == 5 && got[0].ID != entryID("pg", 4) {
		t.Errorf("first item = %q, want newest %q", got[0].ID, entryID("pg", 4))
	}
}

func testEntriesCursorEdges(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	repo := repos.Entries

	for i := 0; i < 3; i++ {
		e := newEntry(entryID("edge", i), "article", slugFor("edge", i), "Edge", content.StatusDraft, suiteBase.Add(time.Duration(i)*time.Minute))
		if _, err := repo.Create(ctx, e); err != nil {
			t.Fatalf("Create: %v", err)
		}
	}

	// Empty cursor → first page.
	first, err := repo.List(ctx, content.EntryQuery{Type: "article", Request: listing.Request{Limit: 10}})
	if err != nil {
		t.Fatalf("List empty cursor: %v", err)
	}
	if len(first.Items) != 3 {
		t.Fatalf("empty cursor page = %d items, want 3", len(first.Items))
	}

	// A cursor whose order field does not match is stale — DecodeCursor treats it
	// as the first page, so the store must return the same first page, not error
	// or skip.
	stale, err := listing.EncodeCursor("wrong_field", suiteBase, "whatever")
	if err != nil {
		t.Fatalf("EncodeCursor: %v", err)
	}
	stalePage, err := repo.List(ctx, content.EntryQuery{Type: "article", Request: listing.Request{Limit: 10, Cursor: stale}})
	if err != nil {
		t.Fatalf("List stale cursor: %v", err)
	}
	if len(stalePage.Items) != len(first.Items) {
		t.Errorf("stale cursor page = %d items, want %d (same as first page)", len(stalePage.Items), len(first.Items))
	}
}

// testEntriesPrecision is the mandatory timestamp-precision case (design §4.1 /
// §5). Rows are spaced one nanosecond apart from a microsecond-aligned base, so
// a store that truncates created_at to microseconds collapses them into one
// equal-timestamp group straddling a page boundary. Correct pagination then
// hinges on the (created_at, id) tie-break AND on encoding the cursor from the
// STORED (truncated) value, not the in-memory nanosecond value. The suite asserts
// full traversal identity and self-consistent ordering — never that nanosecond
// fidelity survives the round trip.
func testEntriesPrecision(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	repo := repos.Entries

	base := suiteBase.Truncate(time.Microsecond)
	var ids []string
	for i := 0; i < 6; i++ {
		id := entryID("prec", i)
		ids = append(ids, id)
		e := newEntry(id, "article", slugFor("prec", i), "Precision", content.StatusDraft, base.Add(time.Duration(i)*time.Nanosecond))
		if _, err := repo.Create(ctx, e); err != nil {
			t.Fatalf("Create %s: %v", id, err)
		}
	}

	got := collectEntries(t, repo, content.EntryQuery{Type: "article"}, 2)
	assertSameIDs(t, got, ids)
	assertEntriesDesc(t, got)
}

// --- Terms ---

func testTermsCRUD(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	repo := repos.Terms

	term, err := taxonomy.NewTerm(ids, taxonomy.KindTag, "News", suiteBase)
	if err != nil {
		t.Fatalf("NewTerm: %v", err)
	}
	created, err := repo.Create(ctx, term)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	got, err := repo.Get(ctx, created.ID)
	if err != nil || got.Name != "News" {
		t.Fatalf("Get: name=%q err=%v", got.Name, err)
	}
	bySlug, err := repo.GetBySlug(ctx, taxonomy.KindTag, created.Slug)
	if err != nil || bySlug.ID != created.ID {
		t.Fatalf("GetBySlug: id=%q err=%v", bySlug.ID, err)
	}

	if err := got.ApplyEdit("Announcements", suiteBase.Add(time.Minute)); err != nil {
		t.Fatalf("ApplyEdit: %v", err)
	}
	if _, err := repo.Update(ctx, created.ID, got); err != nil {
		t.Fatalf("Update: %v", err)
	}
	reget, err := repo.Get(ctx, created.ID)
	if err != nil || reget.Name != "Announcements" {
		t.Fatalf("Get after Update: name=%q err=%v", reget.Name, err)
	}

	list, err := repo.ListByKind(ctx, taxonomy.KindTag)
	if err != nil || len(list) != 1 || list[0].ID != created.ID {
		t.Fatalf("ListByKind: %v (err=%v)", list, err)
	}

	if err := repo.Delete(ctx, created.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := repo.Get(ctx, created.ID); !errors.Is(err, sdk.ErrNotFound) {
		t.Errorf("Get after Delete: err=%v, want ErrNotFound", err)
	}
}

func testTermsAbsent(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	repo := repos.Terms

	if _, err := repo.Get(ctx, "nope"); !errors.Is(err, sdk.ErrNotFound) {
		t.Errorf("Get(absent): err=%v, want ErrNotFound", err)
	}
	if _, err := repo.GetBySlug(ctx, taxonomy.KindTag, "nope"); !errors.Is(err, sdk.ErrNotFound) {
		t.Errorf("GetBySlug(absent): err=%v, want ErrNotFound", err)
	}
	absent, _ := taxonomy.NewTerm(ids, taxonomy.KindTag, "Ghost", suiteBase)
	if _, err := repo.Update(ctx, "nope", absent); !errors.Is(err, sdk.ErrNotFound) {
		t.Errorf("Update(absent): err=%v, want ErrNotFound", err)
	}
}

func testTermsUniqueness(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	repo := repos.Terms

	t1, _ := taxonomy.NewTerm(ids, taxonomy.KindTag, "Duplicate", suiteBase)
	if _, err := repo.Create(ctx, t1); err != nil {
		t.Fatalf("first Create: %v", err)
	}
	t2, _ := taxonomy.NewTerm(ids, taxonomy.KindTag, "Duplicate", suiteBase)
	if _, err := repo.Create(ctx, t2); !errors.Is(err, sdk.ErrAlreadyExists) {
		t.Errorf("Create colliding (kind,slug): err=%v, want ErrAlreadyExists", err)
	}
	// Same slug under a different kind does not collide — uniqueness is (kind,slug).
	if _, err := repo.Create(ctx, legacyCategory("Duplicate")); err != nil {
		t.Errorf("Create same slug different kind: err=%v, want nil", err)
	}

	// Update onto a taken (kind,slug) collides too, and leaves the term as it was.
	t4, _ := taxonomy.NewTerm(ids, taxonomy.KindTag, "Other", suiteBase)
	other, err := repo.Create(ctx, t4)
	if err != nil {
		t.Fatalf("Create other: %v", err)
	}
	moved := other
	moved.Slug = "duplicate"
	if _, err := repo.Update(ctx, other.ID, moved); !errors.Is(err, sdk.ErrAlreadyExists) {
		t.Errorf("Update onto taken (kind,slug): err=%v, want ErrAlreadyExists", err)
	}
	if got, err := repo.Get(ctx, other.ID); err != nil || got.Slug != "other" {
		t.Errorf("after colliding Update: slug=%q err=%v, want unchanged \"other\"", got.Slug, err)
	}
	// Keeping its own slug is not a collision.
	renamed := other
	renamed.Name = "Other Renamed"
	if _, err := repo.Update(ctx, other.ID, renamed); err != nil {
		t.Errorf("Update keeping own slug: err=%v, want nil", err)
	}
}

func testTermsListByKind(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	repo := repos.Terms

	for _, name := range []string{"Zebra", "Apple", "Mango"} {
		term, _ := taxonomy.NewTerm(ids, taxonomy.KindTag, name, suiteBase)
		if _, err := repo.Create(ctx, term); err != nil {
			t.Fatalf("Create %s: %v", name, err)
		}
	}
	// A category row should not appear in the tag list.
	if _, err := repo.Create(ctx, legacyCategory("Sidebar")); err != nil {
		t.Fatalf("Create category: %v", err)
	}

	list, err := repo.ListByKind(ctx, taxonomy.KindTag)
	if err != nil {
		t.Fatalf("ListByKind: %v", err)
	}
	want := []string{"Apple", "Mango", "Zebra"}
	if len(list) != len(want) {
		t.Fatalf("ListByKind returned %d terms, want %d", len(list), len(want))
	}
	for i, name := range want {
		if list[i].Name != name {
			t.Errorf("ListByKind[%d].Name = %q, want %q (ordered by name)", i, list[i].Name, name)
		}
	}
}

// legacyCategory is a term row of the retired category kind, written straight
// through Create as pre-0.5 data would sit in a store. The domain cannot mint
// one.
func legacyCategory(name string) taxonomy.Term {
	return taxonomy.Term{
		ID: ids.MustGenerate(), Kind: taxonomy.Kind("category"), Slug: sdk.Slugify(name), Name: name,
		CreatedAt: suiteBase, UpdatedAt: suiteBase,
	}
}

// testTermsCategoriesInert: a category row and its entry links survive, but
// no read returns them, and SetTerms replaces tag links only.
func testTermsCategoriesInert(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()

	cat, err := repos.Terms.Create(ctx, legacyCategory("News"))
	if err != nil {
		t.Fatalf("Create category: %v", err)
	}
	tag, _ := taxonomy.NewTerm(ids, taxonomy.KindTag, "Go", suiteBase)
	if tag, err = repos.Terms.Create(ctx, tag); err != nil {
		t.Fatalf("Create tag: %v", err)
	}
	e := newEntry("e-inert", "article", "inert", "Inert", content.StatusPublished, suiteBase)
	if _, err := repos.Entries.Create(ctx, e); err != nil {
		t.Fatalf("Create entry: %v", err)
	}
	// The link a pre-0.5 save left behind.
	if err := repos.Entries.SetTerms(ctx, e.ID, []string{cat.ID}); err != nil {
		t.Fatalf("SetTerms category: %v", err)
	}

	if _, err := repos.Terms.Get(ctx, cat.ID); !errors.Is(err, sdk.ErrNotFound) {
		t.Errorf("Get(category): err=%v, want ErrNotFound", err)
	}
	if list, err := repos.Terms.ListByKind(ctx, taxonomy.Kind("category")); err != nil || len(list) != 0 {
		t.Errorf("ListByKind(category) = %v (err %v), want none", list, err)
	}
	if list, err := repos.Terms.ListByKind(ctx, taxonomy.KindTag); err != nil || len(list) != 1 || list[0].ID != tag.ID {
		t.Errorf("ListByKind(tag) = %v (err %v), want only the tag", list, err)
	}

	// Saving tags keeps the category link and hides it from the entry. A set
	// naming the category again (a restored revision) is not a conflict.
	for _, set := range [][]string{{tag.ID}, {tag.ID, cat.ID}, nil} {
		if err := repos.Entries.SetTerms(ctx, e.ID, set); err != nil {
			t.Fatalf("SetTerms(%v): %v", set, err)
		}
		got, err := repos.Entries.Get(ctx, e.ID)
		if err != nil {
			t.Fatalf("Get entry: %v", err)
		}
		var want []string
		if len(set) > 0 {
			want = []string{tag.ID}
		}
		if !slices.Equal(got.TermIDs, want) {
			t.Errorf("after SetTerms(%v): TermIDs = %v, want %v", set, got.TermIDs, want)
		}
		page, err := repos.Entries.ListByTerm(ctx, cat.ID, content.EntryQuery{Type: "article", Request: listing.Request{Limit: 10}})
		if err != nil {
			t.Fatalf("ListByTerm(category): %v", err)
		}
		assertSameIDs(t, page.Items, []string{e.ID})
	}
	page, err := repos.Entries.List(ctx, content.EntryQuery{Type: "article", Request: listing.Request{Limit: 10}})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("List = %v (err %v)", page.Items, err)
	}
	for _, id := range page.Items[0].TermIDs {
		if id == cat.ID {
			t.Errorf("List hydrated the category link: %v", page.Items[0].TermIDs)
		}
	}
}

// --- Menus ---

func testMenusCRUD(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	repo := repos.Menus

	menu, err := menus.NewMenu(ids, "Main", suiteBase)
	if err != nil {
		t.Fatalf("NewMenu: %v", err)
	}
	created, err := repo.CreateMenu(ctx, menu)
	if err != nil {
		t.Fatalf("CreateMenu: %v", err)
	}

	got, err := repo.GetMenu(ctx, created.ID)
	if err != nil || got.Name != "Main" {
		t.Fatalf("GetMenu: name=%q err=%v", got.Name, err)
	}
	bySlug, err := repo.GetMenuBySlug(ctx, created.Slug)
	if err != nil || bySlug.ID != created.ID {
		t.Fatalf("GetMenuBySlug: id=%q err=%v", bySlug.ID, err)
	}

	list, err := repo.ListMenus(ctx)
	if err != nil || len(list) != 1 || list[0].ID != created.ID {
		t.Fatalf("ListMenus: %v (err=%v)", list, err)
	}
}

func testMenusAbsent(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	repo := repos.Menus

	if _, err := repo.GetMenu(ctx, "nope"); !errors.Is(err, sdk.ErrNotFound) {
		t.Errorf("GetMenu(absent): err=%v, want ErrNotFound", err)
	}
	if _, err := repo.GetMenuBySlug(ctx, "nope"); !errors.Is(err, sdk.ErrNotFound) {
		t.Errorf("GetMenuBySlug(absent): err=%v, want ErrNotFound", err)
	}
	if _, err := repo.GetItem(ctx, "nope"); !errors.Is(err, sdk.ErrNotFound) {
		t.Errorf("GetItem(absent): err=%v, want ErrNotFound", err)
	}
	item, _ := menus.NewMenuItem(ids, "m", "Home", "/", "", 0, suiteBase)
	if _, err := repo.UpdateItem(ctx, "nope", item); !errors.Is(err, sdk.ErrNotFound) {
		t.Errorf("UpdateItem(absent): err=%v, want ErrNotFound", err)
	}
}

func testMenusUniqueness(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	repo := repos.Menus

	m1, _ := menus.NewMenu(ids, "Footer", suiteBase)
	if _, err := repo.CreateMenu(ctx, m1); err != nil {
		t.Fatalf("first CreateMenu: %v", err)
	}
	m2, _ := menus.NewMenu(ids, "Footer", suiteBase)
	if _, err := repo.CreateMenu(ctx, m2); !errors.Is(err, sdk.ErrAlreadyExists) {
		t.Errorf("CreateMenu colliding slug: err=%v, want ErrAlreadyExists", err)
	}
}

func testMenuItems(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	repo := repos.Menus

	menu, _ := menus.NewMenu(ids, "Nav", suiteBase)
	menu, err := repo.CreateMenu(ctx, menu)
	if err != nil {
		t.Fatalf("CreateMenu: %v", err)
	}

	// Two top-level items in reverse position order to verify ordering.
	second, _ := menus.NewMenuItem(ids, menu.ID, "About", "/about", "", 1, suiteBase)
	first, _ := menus.NewMenuItem(ids, menu.ID, "Home", "/", "", 0, suiteBase)
	if _, err := repo.AddItem(ctx, second); err != nil {
		t.Fatalf("AddItem second: %v", err)
	}
	if _, err := repo.AddItem(ctx, first); err != nil {
		t.Fatalf("AddItem first: %v", err)
	}

	got, err := repo.GetItem(ctx, first.ID)
	if err != nil || got.Label != "Home" {
		t.Fatalf("GetItem: label=%q err=%v", got.Label, err)
	}

	items, err := repo.ItemsForMenu(ctx, menu.ID)
	if err != nil {
		t.Fatalf("ItemsForMenu: %v", err)
	}
	if len(items) != 2 || items[0].ID != first.ID || items[1].ID != second.ID {
		t.Errorf("ItemsForMenu order = %v, want [Home, About] by position", items)
	}

	if err := got.ApplyEdit("Homepage", "/", "", 0, suiteBase.Add(time.Minute)); err != nil {
		t.Fatalf("ApplyEdit: %v", err)
	}
	if _, err := repo.UpdateItem(ctx, first.ID, got); err != nil {
		t.Fatalf("UpdateItem: %v", err)
	}
	reget, err := repo.GetItem(ctx, first.ID)
	if err != nil || reget.Label != "Homepage" {
		t.Fatalf("GetItem after Update: label=%q err=%v", reget.Label, err)
	}

	if err := repo.DeleteItem(ctx, first.ID); err != nil {
		t.Fatalf("DeleteItem: %v", err)
	}
	if _, err := repo.GetItem(ctx, first.ID); !errors.Is(err, sdk.ErrNotFound) {
		t.Errorf("GetItem after Delete: err=%v, want ErrNotFound", err)
	}
}

// --- Media ---

func testMediaCRUD(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	repo := repos.Media

	asset, err := media.NewAsset(ids, "photo.jpg", "image/jpeg", 1024, suiteBase)
	if err != nil {
		t.Fatalf("NewAsset: %v", err)
	}
	created, err := repo.Create(ctx, asset)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	got, err := repo.Get(ctx, created.ID)
	if err != nil || got.Filename != "photo.jpg" {
		t.Fatalf("Get: filename=%q err=%v", got.Filename, err)
	}

	page, err := repo.List(ctx, media.AssetQuery{})
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != created.ID {
		t.Fatalf("List: %v (err=%v)", page.Items, err)
	}

	if err := repo.Delete(ctx, created.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := repo.Get(ctx, created.ID); !errors.Is(err, sdk.ErrNotFound) {
		t.Errorf("Get after Delete: err=%v, want ErrNotFound", err)
	}
}

func testMediaAbsent(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	if _, err := repos.Media.Get(ctx, "nope"); !errors.Is(err, sdk.ErrNotFound) {
		t.Errorf("Get(absent): err=%v, want ErrNotFound", err)
	}
}

func testMediaListOrder(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	repo := repos.Media

	older, _ := media.NewAsset(ids, "old.jpg", "image/jpeg", 10, suiteBase)
	newer, _ := media.NewAsset(ids, "new.jpg", "image/jpeg", 20, suiteBase.Add(time.Hour))
	if _, err := repo.Create(ctx, older); err != nil {
		t.Fatalf("Create older: %v", err)
	}
	if _, err := repo.Create(ctx, newer); err != nil {
		t.Fatalf("Create newer: %v", err)
	}

	page, err := repo.List(ctx, media.AssetQuery{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(page.Items) != 2 || page.Items[0].ID != newer.ID || page.Items[1].ID != older.ID {
		t.Errorf("List order = %v, want newest first", page.Items)
	}
	if page.HasMore || page.NextCursor != "" {
		t.Errorf("List of every asset: has_more=%v next_cursor=%q, want the end", page.HasMore, page.NextCursor)
	}
}

// testMediaListPaging pages assets that share one created_at, two at a time:
// the id DESC tiebreak keeps every asset on exactly one page, and the last
// page carries no cursor.
func testMediaListPaging(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	repo := repos.Media

	var want []string
	for i := range 5 {
		// Two pairs share an instant; the fifth is newest.
		at := suiteBase.Add(time.Duration(i/2) * time.Minute)
		a, err := media.NewAsset(ids, "file-"+strconv.Itoa(i)+".png", "image/png", 10, at)
		if err != nil {
			t.Fatalf("NewAsset: %v", err)
		}
		created, err := repo.Create(ctx, a)
		if err != nil {
			t.Fatalf("Create %d: %v", i, err)
		}
		want = append(want, created.ID)
	}

	var got []string
	cursor := ""
	for pages := 0; ; pages++ {
		if pages > 5 {
			t.Fatalf("List did not end after %d pages: %v", pages, got)
		}
		page, err := repo.List(ctx, media.AssetQuery{Request: listing.Request{Limit: 2, Cursor: cursor}})
		if err != nil {
			t.Fatalf("List page %d: %v", pages, err)
		}
		for _, a := range page.Items {
			got = append(got, a.ID)
		}
		if !page.HasMore {
			if page.NextCursor != "" {
				t.Errorf("last page next_cursor = %q, want none", page.NextCursor)
			}
			if pages != 2 || len(page.Items) != 1 {
				t.Errorf("last page = page %d with %d items, want page 2 with 1", pages, len(page.Items))
			}
			break
		}
		if page.NextCursor == "" {
			t.Fatalf("page %d has_more without a cursor", pages)
		}
		cursor = page.NextCursor
	}

	// Newest first, id DESC between equal instants.
	byOrder := slices.Clone(want)
	sort.SliceStable(byOrder, func(i, j int) bool {
		ti, tj := slices.Index(want, byOrder[i])/2, slices.Index(want, byOrder[j])/2
		if ti != tj {
			return ti > tj
		}
		return byOrder[i] > byOrder[j]
	})
	if !slices.Equal(got, byOrder) {
		t.Errorf("paged ids = %v, want %v", got, byOrder)
	}
}

// testMediaSearchFilename matches Request.Search against the filename alone:
// a case-insensitive literal substring, as entry titles are.
func testMediaSearchFilename(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	repo := repos.Media
	for i, name := range []string{"Spring-Drive.png", "spring_menu.pdf", "hours.jpg", "100%.png", "abc.png"} {
		a, err := media.NewAsset(ids, name, "image/png", 10, suiteBase.Add(time.Duration(i)*time.Second))
		if err != nil {
			t.Fatalf("NewAsset: %v", err)
		}
		a.Alt = "spring alt text"
		if _, err := repo.Create(ctx, a); err != nil {
			t.Fatalf("Create %s: %v", name, err)
		}
	}
	for _, tc := range []struct {
		search string
		want   []string
	}{
		{"SPRING", []string{"Spring-Drive.png", "spring_menu.pdf"}},
		{"g_m", []string{"spring_menu.pdf"}},
		{"100%", []string{"100%.png"}},
		{"a_c", nil},
		{" hours ", []string{"hours.jpg"}},
		{"alt text", nil},
	} {
		page, err := repo.List(ctx, media.AssetQuery{Request: listing.Request{Search: tc.search}})
		if err != nil {
			t.Fatalf("List search %q: %v", tc.search, err)
		}
		var got []string
		for _, a := range page.Items {
			got = append(got, a.Filename)
		}
		slices.Sort(got)
		if !slices.Equal(got, tc.want) {
			t.Errorf("List search %q = %q, want %q", tc.search, got, tc.want)
		}
	}
}

// testMediaSearchPaged walks a search's pages two at a time: every page holds
// only matches, the matches are each listed once, and the last page has no
// cursor.
func testMediaSearchPaged(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	repo := repos.Media
	want := map[string]bool{}
	for i, name := range []string{"logo-a.png", "other-1.png", "LOGO-b.png", "other-2.png", "my-logo.jpg", "logo-c.gif", "other-3.png"} {
		a, err := media.NewAsset(ids, name, "image/png", 10, suiteBase.Add(time.Duration(i%3)*time.Minute))
		if err != nil {
			t.Fatalf("NewAsset: %v", err)
		}
		created, err := repo.Create(ctx, a)
		if err != nil {
			t.Fatalf("Create %s: %v", name, err)
		}
		if listing.MatchesSearch(name, "logo") {
			want[created.ID] = true
		}
	}

	seen := map[string]bool{}
	cursor := ""
	for pages := 0; ; pages++ {
		if pages > len(want) {
			t.Fatalf("search did not end after %d pages", pages)
		}
		page, err := repo.List(ctx, media.AssetQuery{Request: listing.Request{Search: "Logo", Limit: 2, Cursor: cursor}})
		if err != nil {
			t.Fatalf("List page %d: %v", pages, err)
		}
		for _, a := range page.Items {
			if !want[a.ID] {
				t.Errorf("page %d lists %q, which does not match", pages, a.Filename)
			}
			if seen[a.ID] {
				t.Errorf("page %d lists %q again", pages, a.Filename)
			}
			seen[a.ID] = true
		}
		if !page.HasMore {
			if page.NextCursor != "" {
				t.Errorf("last page next_cursor = %q, want none", page.NextCursor)
			}
			break
		}
		cursor = page.NextCursor
	}
	if len(seen) != len(want) {
		t.Errorf("search listed %d matches, want %d", len(seen), len(want))
	}
}

// testMediaCursorEdges: a malformed cursor is sdk.ErrInvalidInput; one for
// another order field is stale and reads as the first page.
func testMediaCursorEdges(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	repo := repos.Media
	for i := range 3 {
		a, err := media.NewAsset(ids, "edge-"+strconv.Itoa(i)+".png", "image/png", 10, suiteBase.Add(time.Duration(i)*time.Minute))
		if err != nil {
			t.Fatalf("NewAsset: %v", err)
		}
		if _, err := repo.Create(ctx, a); err != nil {
			t.Fatalf("Create: %v", err)
		}
	}
	if _, err := repo.List(ctx, media.AssetQuery{Request: listing.Request{Limit: 2, Cursor: "not-a-cursor!"}}); !errors.Is(err, sdk.ErrInvalidInput) {
		t.Errorf("List garbage cursor: err = %v, want sdk.ErrInvalidInput", err)
	}
	stale, err := listing.EncodeCursor("wrong_field", suiteBase, "whatever")
	if err != nil {
		t.Fatalf("EncodeCursor: %v", err)
	}
	page, err := repo.List(ctx, media.AssetQuery{Request: listing.Request{Limit: 10, Cursor: stale}})
	if err != nil {
		t.Fatalf("List stale cursor: %v", err)
	}
	if len(page.Items) != 3 {
		t.Errorf("stale cursor page = %d items, want 3 (the first page)", len(page.Items))
	}
}

// --- Inquiries ---

func testInquiries(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	repo := repos.Inquiries

	older, err := messaging.NewInquiry(ids, "Jane", "jane@example.com", "First", suiteBase)
	if err != nil {
		t.Fatalf("NewInquiry older: %v", err)
	}
	newer, err := messaging.NewInquiry(ids, "John", "john@example.com", "Second", suiteBase.Add(time.Hour))
	if err != nil {
		t.Fatalf("NewInquiry newer: %v", err)
	}
	if _, err := repo.Create(ctx, older); err != nil {
		t.Fatalf("Create older: %v", err)
	}
	if _, err := repo.Create(ctx, newer); err != nil {
		t.Fatalf("Create newer: %v", err)
	}

	list, err := repo.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 2 || list[0].ID != newer.ID || list[1].ID != older.ID {
		t.Errorf("List order = %v, want newest first", list)
	}
}

// requireInquiryEraser returns the optional erasure capability or skips loudly:
// a Repositories without it keeps the never-delete behavior and is not wrong,
// but nothing about erasure is then verified.
func requireInquiryEraser(t *testing.T, repos cms.Repositories) messaging.InquiryEraser {
	t.Helper()
	if repos.InquiryMaintenance == nil {
		t.Skip("InquiryMaintenance not wired — inquiry erasure conformance NOT verified for this Repositories")
	}
	return repos.InquiryMaintenance
}

// createInquiry persists one inquiry stamped at createdAt and returns it.
func createInquiry(t *testing.T, repos cms.Repositories, name, email string, createdAt time.Time) messaging.Inquiry {
	t.Helper()
	in, err := messaging.NewInquiry(ids, name, email, "message from "+name, createdAt)
	if err != nil {
		t.Fatalf("NewInquiry %s: %v", name, err)
	}
	created, err := repos.Inquiries.Create(context.Background(), in)
	if err != nil {
		t.Fatalf("Create %s: %v", name, err)
	}
	return created
}

// inquiryIDs lists the stored inquiry ids, sorted, through the read port.
func inquiryIDs(t *testing.T, repos cms.Repositories) []string {
	t.Helper()
	list, err := repos.Inquiries.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	out := make([]string, 0, len(list))
	for _, in := range list {
		out = append(out, in.ID)
	}
	sort.Strings(out)
	return out
}

// sortedIDs returns the inquiries' ids, sorted, for comparison with inquiryIDs.
func sortedIDs(ins ...messaging.Inquiry) []string {
	out := make([]string, 0, len(ins))
	for _, in := range ins {
		out = append(out, in.ID)
	}
	sort.Strings(out)
	return out
}

func testInquiriesDeleteAbsent(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	eraser := requireInquiryEraser(t, repos)
	kept := createInquiry(t, repos, "Jane", "jane@example.com", suiteBase)
	gone := createInquiry(t, repos, "John", "john@example.com", suiteBase.Add(time.Minute))

	if err := eraser.Delete(ctx, "inquiry-absent"); !errors.Is(err, sdk.ErrNotFound) {
		t.Errorf("Delete(absent) = %v, want sdk.ErrNotFound", err)
	}
	if err := eraser.Delete(ctx, gone.ID); err != nil {
		t.Fatalf("Delete(%s): %v", gone.ID, err)
	}
	if got, want := inquiryIDs(t, repos), sortedIDs(kept); !equalStrings(got, want) {
		t.Errorf("after Delete, stored ids = %v, want %v", got, want)
	}
	if err := eraser.Delete(ctx, gone.ID); !errors.Is(err, sdk.ErrNotFound) {
		t.Errorf("repeat Delete(%s) = %v, want sdk.ErrNotFound", gone.ID, err)
	}
}

// testInquiriesDeleteByEmail pins the ASCII case-fold equality: every casing of
// the address goes, a near miss and a superstring stay. Non-ASCII folding is
// store-defined and deliberately not asserted.
func testInquiriesDeleteByEmail(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	eraser := requireInquiryEraser(t, repos)
	createInquiry(t, repos, "Bob", "Bob@Example.com", suiteBase)
	createInquiry(t, repos, "Bob", "bob@example.com", suiteBase.Add(time.Minute))
	createInquiry(t, repos, "Bob", "BOB@EXAMPLE.COM", suiteBase.Add(2*time.Minute))
	nearMiss := createInquiry(t, repos, "Rob", "bob@example.co", suiteBase.Add(3*time.Minute))
	superstring := createInquiry(t, repos, "Robert", "xbob@example.com", suiteBase.Add(4*time.Minute))
	other := createInquiry(t, repos, "Alice", "alice@example.com", suiteBase.Add(5*time.Minute))

	n, err := eraser.DeleteByEmail(ctx, "bOb@eXample.COM")
	if err != nil {
		t.Fatalf("DeleteByEmail: %v", err)
	}
	if n != 3 {
		t.Errorf("DeleteByEmail removed %d, want 3 (every ASCII casing)", n)
	}
	if got, want := inquiryIDs(t, repos), sortedIDs(nearMiss, superstring, other); !equalStrings(got, want) {
		t.Errorf("after DeleteByEmail, stored ids = %v, want %v", got, want)
	}

	n, err = eraser.DeleteByEmail(ctx, "bob@example.com")
	if err != nil || n != 0 {
		t.Errorf("repeat DeleteByEmail = (%d, %v), want (0, nil)", n, err)
	}
}

// testInquiriesPurgeBefore pins the bounded purge: at most limit rows per call,
// oldest first, and the <= boundary — a row exactly AT before goes, one a
// microsecond later stays. Fixtures are microsecond-aligned so every dialect
// stores them exactly.
func testInquiriesPurgeBefore(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	eraser := requireInquiryEraser(t, repos)
	before := suiteBase.Add(time.Hour)
	createInquiry(t, repos, "A", "a@example.com", before.Add(-2*time.Hour))
	createInquiry(t, repos, "B", "b@example.com", before.Add(-time.Hour))
	justBefore := createInquiry(t, repos, "C", "c@example.com", before.Add(-time.Microsecond))
	atBoundary := createInquiry(t, repos, "D", "d@example.com", before)
	justAfter := createInquiry(t, repos, "E", "e@example.com", before.Add(time.Microsecond))
	later := createInquiry(t, repos, "F", "f@example.com", before.Add(time.Hour))

	n, err := eraser.PurgeBefore(ctx, before, 2)
	if err != nil {
		t.Fatalf("PurgeBefore(limit 2): %v", err)
	}
	if n != 2 {
		t.Errorf("PurgeBefore(limit 2) removed %d, want 2 (bounded)", n)
	}
	if got, want := inquiryIDs(t, repos), sortedIDs(justBefore, atBoundary, justAfter, later); !equalStrings(got, want) {
		t.Errorf("after the first batch, stored ids = %v, want %v (the two oldest removed first)", got, want)
	}

	n, err = eraser.PurgeBefore(ctx, before, 10)
	if err != nil {
		t.Fatalf("PurgeBefore(limit 10): %v", err)
	}
	if n != 2 {
		t.Errorf("PurgeBefore(limit 10) removed %d, want 2 (the row AT before is eligible)", n)
	}
	if got, want := inquiryIDs(t, repos), sortedIDs(justAfter, later); !equalStrings(got, want) {
		t.Errorf("after the drain, stored ids = %v, want %v (rows after before survive)", got, want)
	}

	n, err = eraser.PurgeBefore(ctx, before, 10)
	if err != nil || n != 0 {
		t.Errorf("PurgeBefore on a drained window = (%d, %v), want (0, nil)", n, err)
	}
}

func testInquiriesPurgeLimitRefused(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	eraser := requireInquiryEraser(t, repos)
	kept := createInquiry(t, repos, "Jane", "jane@example.com", suiteBase)

	for _, limit := range []int{0, -1} {
		n, err := eraser.PurgeBefore(ctx, suiteBase.Add(time.Hour), limit)
		if !errors.Is(err, sdk.ErrInvalidInput) {
			t.Errorf("PurgeBefore(limit %d) error = %v, want sdk.ErrInvalidInput", limit, err)
		}
		if n != 0 {
			t.Errorf("PurgeBefore(limit %d) reported %d removed, want 0", limit, n)
		}
	}
	if got, want := inquiryIDs(t, repos), sortedIDs(kept); !equalStrings(got, want) {
		t.Errorf("after refused purges, stored ids = %v, want %v", got, want)
	}
}

// --- amended D10: database-generated keys on empty ID ---
//
// The tests below prove the Create side of the sdk.DatabaseID strategy: an
// entity constructed with the Database generator reaches the store with an
// empty ID, and Create must hand back a store-assigned, non-empty key under
// which the row is readable. SQL adapters satisfy this by omitting the id
// column and reading the schema default back with RETURNING (the id DEFAULT
// each entity table's CREATE carries); memory implementations assign at insert.

func testEntriesDBGeneratedID(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	e, err := content.NewEntry(dbIDs, "article", "DB Gen", "", "", "", content.StatusDraft, "", suiteBase)
	if err != nil {
		t.Fatalf("NewEntry: %v", err)
	}
	if e.ID != "" {
		t.Fatalf("Database strategy minted a non-empty ID: %q", e.ID)
	}
	created, err := repos.Entries.Create(ctx, e)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if created.ID == "" {
		t.Fatal("Create returned an empty ID — the store did not assign a database-generated key")
	}
	got, err := repos.Entries.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("Get by generated id: %v", err)
	}
	if got.Title != "DB Gen" {
		t.Errorf("row under generated key has title %q", got.Title)
	}
}

func testTermsDBGeneratedID(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	term, err := taxonomy.NewTerm(dbIDs, taxonomy.KindTag, "DB Gen", suiteBase)
	if err != nil {
		t.Fatalf("NewTerm: %v", err)
	}
	created, err := repos.Terms.Create(ctx, term)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if created.ID == "" {
		t.Fatal("Create returned an empty ID — the store did not assign a database-generated key")
	}
	got, err := repos.Terms.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("Get by generated id: %v", err)
	}
	if got.Name != "DB Gen" {
		t.Errorf("row under generated key has name %q", got.Name)
	}
}

func testMenusDBGeneratedID(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	repo := repos.Menus

	menu, err := menus.NewMenu(dbIDs, "DB Gen", suiteBase)
	if err != nil {
		t.Fatalf("NewMenu: %v", err)
	}
	createdMenu, err := repo.CreateMenu(ctx, menu)
	if err != nil {
		t.Fatalf("CreateMenu: %v", err)
	}
	if createdMenu.ID == "" {
		t.Fatal("CreateMenu returned an empty ID — the store did not assign a database-generated key")
	}
	gotMenu, err := repo.GetMenu(ctx, createdMenu.ID)
	if err != nil {
		t.Fatalf("GetMenu by generated id: %v", err)
	}
	if gotMenu.Name != "DB Gen" {
		t.Errorf("menu under generated key has name %q", gotMenu.Name)
	}

	item, err := menus.NewMenuItem(dbIDs, createdMenu.ID, "Home", "/", "", 0, suiteBase)
	if err != nil {
		t.Fatalf("NewMenuItem: %v", err)
	}
	createdItem, err := repo.AddItem(ctx, item)
	if err != nil {
		t.Fatalf("AddItem: %v", err)
	}
	if createdItem.ID == "" {
		t.Fatal("AddItem returned an empty ID — the store did not assign a database-generated key")
	}
	gotItem, err := repo.GetItem(ctx, createdItem.ID)
	if err != nil {
		t.Fatalf("GetItem by generated id: %v", err)
	}
	if gotItem.Label != "Home" {
		t.Errorf("item under generated key has label %q", gotItem.Label)
	}
}

func testMediaDBGeneratedID(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	asset, err := media.NewAsset(dbIDs, "photo.jpg", "image/jpeg", 1024, suiteBase)
	if err != nil {
		t.Fatalf("NewAsset: %v", err)
	}
	created, err := repos.Media.Create(ctx, asset)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if created.ID == "" {
		t.Fatal("Create returned an empty ID — the store did not assign a database-generated key")
	}
	got, err := repos.Media.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("Get by generated id: %v", err)
	}
	if got.Filename != "photo.jpg" {
		t.Errorf("row under generated key has filename %q", got.Filename)
	}
}

func testInquiriesDBGeneratedID(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	in, err := messaging.NewInquiry(dbIDs, "Jane", "jane@example.com", "DB Gen", suiteBase)
	if err != nil {
		t.Fatalf("NewInquiry: %v", err)
	}
	created, err := repos.Inquiries.Create(ctx, in)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if created.ID == "" {
		t.Fatal("Create returned an empty ID — the store did not assign a database-generated key")
	}
	// Inquiries expose no Get; the row is read back through List by its key.
	list, err := repos.Inquiries.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	var found bool
	for _, got := range list {
		if got.ID == created.ID {
			found = true
			if got.Message != "DB Gen" {
				t.Errorf("row under generated key has message %q", got.Message)
			}
		}
	}
	if !found {
		t.Errorf("inquiry with generated key %q not found in List", created.ID)
	}
}

// The tests below prove the other side of Config.IDs: a key the pocket mints
// (a host generator or the UUIDv7 default) reaches the store and is stored and
// read back verbatim, never replaced by the schema default. Entries carry the
// same proof in CRUDRoundTrip.

// countingIDs mints prefix-1, prefix-2, …: distinct keys, so every row in a
// case gets its own primary key.
func countingIDs(prefix string) sdk.IDGenerator {
	n := 0
	return sdk.NewIDGenerator(func() (string, error) {
		n++
		return prefix + "-" + strconv.Itoa(n), nil
	})
}

func testTermsSuppliedID(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	term, err := taxonomy.NewTerm(countingIDs("verbatim-term"), taxonomy.KindTag, "Supplied", suiteBase)
	if err != nil {
		t.Fatalf("NewTerm: %v", err)
	}
	created, err := repos.Terms.Create(ctx, term)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if created.ID != "verbatim-term-1" {
		t.Fatalf("Create returned id %q, want the supplied verbatim-term-1", created.ID)
	}
	got, err := repos.Terms.Get(ctx, "verbatim-term-1")
	if err != nil {
		t.Fatalf("Get by supplied id: %v", err)
	}
	if got.ID != "verbatim-term-1" || got.Name != "Supplied" {
		t.Errorf("Get by supplied id = %+v", got)
	}
}

func testMenusSuppliedID(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	repo := repos.Menus
	gen := countingIDs("verbatim-menu")

	menu, err := menus.NewMenu(gen, "Supplied", suiteBase)
	if err != nil {
		t.Fatalf("NewMenu: %v", err)
	}
	createdMenu, err := repo.CreateMenu(ctx, menu)
	if err != nil {
		t.Fatalf("CreateMenu: %v", err)
	}
	if createdMenu.ID != "verbatim-menu-1" {
		t.Fatalf("CreateMenu returned id %q, want the supplied verbatim-menu-1", createdMenu.ID)
	}
	gotMenu, err := repo.GetMenu(ctx, "verbatim-menu-1")
	if err != nil || gotMenu.ID != "verbatim-menu-1" || gotMenu.Name != "Supplied" {
		t.Fatalf("GetMenu by supplied id = %+v (err=%v)", gotMenu, err)
	}

	item, err := menus.NewMenuItem(gen, createdMenu.ID, "Home", "/", "", 0, suiteBase)
	if err != nil {
		t.Fatalf("NewMenuItem: %v", err)
	}
	createdItem, err := repo.AddItem(ctx, item)
	if err != nil {
		t.Fatalf("AddItem: %v", err)
	}
	if createdItem.ID != "verbatim-menu-2" {
		t.Fatalf("AddItem returned id %q, want the supplied verbatim-menu-2", createdItem.ID)
	}
	gotItem, err := repo.GetItem(ctx, "verbatim-menu-2")
	if err != nil || gotItem.ID != "verbatim-menu-2" || gotItem.MenuID != "verbatim-menu-1" || gotItem.Label != "Home" {
		t.Fatalf("GetItem by supplied id = %+v (err=%v)", gotItem, err)
	}
}

func testMediaSuppliedID(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	asset, err := media.NewAsset(countingIDs("verbatim-asset"), "photo.jpg", "image/jpeg", 1024, suiteBase)
	if err != nil {
		t.Fatalf("NewAsset: %v", err)
	}
	created, err := repos.Media.Create(ctx, asset)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if created.ID != "verbatim-asset-1" {
		t.Fatalf("Create returned id %q, want the supplied verbatim-asset-1", created.ID)
	}
	got, err := repos.Media.Get(ctx, "verbatim-asset-1")
	if err != nil {
		t.Fatalf("Get by supplied id: %v", err)
	}
	if got.ID != "verbatim-asset-1" || got.StorageKey != asset.StorageKey {
		t.Errorf("Get by supplied id = %+v, want storage key %q", got, asset.StorageKey)
	}
}

func testInquiriesSuppliedID(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	in, err := messaging.NewInquiry(countingIDs("verbatim-inquiry"), "Jane", "jane@example.com", "Supplied", suiteBase)
	if err != nil {
		t.Fatalf("NewInquiry: %v", err)
	}
	created, err := repos.Inquiries.Create(ctx, in)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if created.ID != "verbatim-inquiry-1" {
		t.Fatalf("Create returned id %q, want the supplied verbatim-inquiry-1", created.ID)
	}
	list, err := repos.Inquiries.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 1 || list[0].ID != "verbatim-inquiry-1" || list[0].Message != "Supplied" {
		t.Errorf("List = %+v, want the one inquiry under verbatim-inquiry-1", list)
	}
}

// entryID and slugFor build stable, sortable identities for the pagination
// cases so the (created_at, id) tie-break is deterministic.
func entryID(prefix string, i int) string { return prefix + "-" + string(rune('a'+i)) }
func slugFor(prefix string, i int) string { return prefix + "-slug-" + string(rune('a'+i)) }

// --- the standard paginated-port case family (copied from P3, scoped to entries) ---
//
// Entries' two paginated ports (List, ListByTerm) each run the same six cases —
// Order, PrevPage, OffsetMode, WithCount, StaleCursorOrderChange,
// CursorOffsetExclusive — over a small seeded population. A port supplies a
// scoped list closure and a fresh-population seed returning the in-scope
// population plus its expected count (foreign rows a filter must exclude are not
// counted).

// familyMinutes is the created_at spread each seed uses: six rows with one
// same-created_at pair (indices 2 and 3) so the family exercises three pages of
// two plus the id tiebreak.
var familyMinutes = []int{0, 1, 2, 2, 3, 4}

// entryPagedScope runs a List against an already-scoped query for one paginated
// entry port.
type entryPagedScope func(repos cms.Repositories, ctx context.Context, req listing.Request) (listing.Page[content.Entry], error)

// runEntriesPagedFamily wires the six standard cases for one paginated entry
// port. Each case obtains a clean, isolated Repositories from newRepos and seeds
// its own population, matching the suite's per-leaf isolation contract.
func runEntriesPagedFamily(
	t *testing.T,
	newRepos func(t *testing.T) cms.Repositories,
	scope entryPagedScope,
	seed func(t *testing.T, repos cms.Repositories) (created []content.Entry, wantTotal int),
) {
	t.Helper()

	list := func(repos cms.Repositories) func(context.Context, listing.Request) (listing.Page[content.Entry], error) {
		return func(ctx context.Context, req listing.Request) (listing.Page[content.Entry], error) {
			return scope(repos, ctx, req)
		}
	}

	t.Run("Order", func(t *testing.T) {
		repos := newRepos(t)
		created, _ := seed(t, repos)
		runEntriesOrderCase(t, list(repos), created)
	})
	t.Run("PrevPage", func(t *testing.T) {
		repos := newRepos(t)
		created, _ := seed(t, repos)
		runEntriesPrevPageCase(t, list(repos), created)
	})
	t.Run("OffsetMode", func(t *testing.T) {
		repos := newRepos(t)
		created, _ := seed(t, repos)
		runEntriesOffsetModeCase(t, list(repos), created)
	})
	t.Run("WithCount", func(t *testing.T) {
		repos := newRepos(t)
		_, wantTotal := seed(t, repos)
		runEntriesWithCountCase(t, list(repos), wantTotal)
	})
	t.Run("StaleCursorOrderChange", func(t *testing.T) {
		repos := newRepos(t)
		created, _ := seed(t, repos)
		runEntriesStaleCursorCase(t, list(repos), created)
	})
	t.Run("CursorOffsetExclusive", func(t *testing.T) {
		repos := newRepos(t)
		_, _ = seed(t, repos)
		runEntriesCursorOffsetExclusiveCase(t, list(repos))
	})
}

type entryList func(context.Context, listing.Request) (listing.Page[content.Entry], error)

// runEntriesOrderCase asserts explicit asc + desc ordering on created_at pages
// through the full population in the correct total order (created_at then id
// tiebreak in the same direction), re-asserting the tiebreak under asc via the
// seeded same-created_at pair.
func runEntriesOrderCase(t *testing.T, list entryList, created []content.Entry) {
	t.Helper()
	wantAsc := entrySortedIDs(created, true)
	gotAsc := pageEntriesOrdered(t, list, listing.NewOrder("created_at", listing.ASC), 2)
	if !equalStrings(gotAsc, wantAsc) {
		t.Errorf("asc order = %v, want %v", gotAsc, wantAsc)
	}

	wantDesc := entrySortedIDs(created, false)
	gotDesc := pageEntriesOrdered(t, list, listing.NewOrder("created_at", listing.DESC), 2)
	if !equalStrings(gotDesc, wantDesc) {
		t.Errorf("desc order = %v, want %v", gotDesc, wantDesc)
	}
}

// runEntriesPrevPageCase asserts the reverse-probe semantics: the first page has
// no prev; page 2 has a prev whose (partial) window means "previous is the first
// page" and round-trips to page 1's IDs; page 3 has a full prior window whose
// PreviousCursor round-trips to page 2's IDs.
func runEntriesPrevPageCase(t *testing.T, list entryList, created []content.Entry) {
	t.Helper()
	ctx := context.Background()
	desc := entrySortedIDs(created, false)
	if len(desc) < 6 {
		t.Fatalf("prev-page case needs >= 6 seeded rows, got %d", len(desc))
	}

	page1, err := list(ctx, listing.Request{Limit: 2})
	if err != nil {
		t.Fatalf("page1: %v", err)
	}
	if page1.HasPrev {
		t.Errorf("first page HasPrev = true, want false")
	}
	if got := entryIDsOf(page1.Items); !equalStrings(got, desc[0:2]) {
		t.Errorf("page1 = %v, want %v", got, desc[0:2])
	}

	page2, err := list(ctx, listing.Request{Limit: 2, Cursor: page1.NextCursor})
	if err != nil {
		t.Fatalf("page2: %v", err)
	}
	if !page2.HasPrev {
		t.Errorf("page2 HasPrev = false, want true")
	}
	if got := entryIDsOf(page2.Items); !equalStrings(got, desc[2:4]) {
		t.Errorf("page2 = %v, want %v", got, desc[2:4])
	}
	// Only one row precedes the page-1 cursor, so page 2's prior window is
	// partial ⇒ empty PreviousCursor meaning "the previous page is the first page".
	if page2.PreviousCursor != "" {
		t.Errorf("page2 PreviousCursor = %q, want empty (partial prior window)", page2.PreviousCursor)
	}
	back := backEntries(t, list, page2.PreviousCursor)
	if got := entryIDsOf(back.Items); !equalStrings(got, desc[0:2]) {
		t.Errorf("previous of page2 = %v, want page1 %v", got, desc[0:2])
	}

	page3, err := list(ctx, listing.Request{Limit: 2, Cursor: page2.NextCursor})
	if err != nil {
		t.Fatalf("page3: %v", err)
	}
	if !page3.HasPrev {
		t.Errorf("page3 HasPrev = false, want true")
	}
	if page3.PreviousCursor == "" {
		t.Errorf("page3 PreviousCursor empty, want a full prior window")
	}
	back3 := backEntries(t, list, page3.PreviousCursor)
	if got := entryIDsOf(back3.Items); !equalStrings(got, desc[2:4]) {
		t.Errorf("previous of page3 = %v, want page2 %v", got, desc[2:4])
	}
}

// runEntriesOffsetModeCase asserts offset traversal (explicit StrategyOffset)
// yields the identical ID sequence as cursor traversal, HasPrev iff offset > 0,
// that offset pages emit no cursors at any offset, and that Offset 0 under the
// offset strategy is the first page.
func runEntriesOffsetModeCase(t *testing.T, list entryList, created []content.Entry) {
	t.Helper()
	ctx := context.Background()

	cursorIDs := pageEntriesOrdered(t, list, listing.Order{}, 2)

	var offsetIDs []string
	for off := 0; off < 100; off += 2 {
		page, err := list(ctx, listing.Request{Strategy: listing.StrategyOffset, Limit: 2, Offset: off})
		if err != nil {
			t.Fatalf("offset page at %d: %v", off, err)
		}
		offsetIDs = append(offsetIDs, entryIDsOf(page.Items)...)
		// Offset strategy emits no cursors at any offset — the caller does the
		// offset arithmetic.
		if page.NextCursor != "" || page.PreviousCursor != "" {
			t.Errorf("offset page at %d carried a cursor (next=%q prev=%q)", off, page.NextCursor, page.PreviousCursor)
		}
		if want := off > 0; page.HasPrev != want {
			t.Errorf("offset page at %d HasPrev = %v, want %v", off, page.HasPrev, want)
		}
		if !page.HasMore {
			break
		}
	}
	if !equalStrings(offsetIDs, cursorIDs) {
		t.Errorf("offset traversal = %v, want cursor traversal %v", offsetIDs, cursorIDs)
	}

	// OffsetZero: the offset strategy with Offset 0 is the first page — HasPrev
	// false and no cursors. This is the wart the explicit strategy fixes: Offset 0
	// no longer silently means cursor mode.
	zero, err := list(ctx, listing.Request{Strategy: listing.StrategyOffset, Limit: 2, Offset: 0})
	if err != nil {
		t.Fatalf("offset-zero page: %v", err)
	}
	if zero.HasPrev {
		t.Errorf("offset-zero HasPrev = true, want false")
	}
	if zero.NextCursor != "" || zero.PreviousCursor != "" {
		t.Errorf("offset-zero carried a cursor (next=%q prev=%q)", zero.NextCursor, zero.PreviousCursor)
	}
	if got, want := entryIDsOf(zero.Items), cursorIDs[:len(zero.Items)]; !equalStrings(got, want) {
		t.Errorf("offset-zero page = %v, want first page %v", got, want)
	}
}

// runEntriesWithCountCase asserts Total equals the filtered row count in both
// modes and is nil when unrequested.
func runEntriesWithCountCase(t *testing.T, list entryList, wantTotal int) {
	t.Helper()
	ctx := context.Background()

	cursorPage, err := list(ctx, listing.Request{Limit: 2, WithCount: true})
	if err != nil {
		t.Fatalf("cursor+count: %v", err)
	}
	if cursorPage.Total == nil || *cursorPage.Total != int64(wantTotal) {
		t.Errorf("cursor-mode Total = %v, want %d", cursorPage.Total, wantTotal)
	}

	offsetPage, err := list(ctx, listing.Request{Strategy: listing.StrategyOffset, Limit: 2, Offset: 2, WithCount: true})
	if err != nil {
		t.Fatalf("offset+count: %v", err)
	}
	if offsetPage.Total == nil || *offsetPage.Total != int64(wantTotal) {
		t.Errorf("offset-mode Total = %v, want %d", offsetPage.Total, wantTotal)
	}

	noCount, err := list(ctx, listing.Request{Limit: 2})
	if err != nil {
		t.Fatalf("no-count: %v", err)
	}
	if noCount.Total != nil {
		t.Errorf("Total = %v, want nil when count not requested", *noCount.Total)
	}
}

// runEntriesStaleCursorCase asserts a cursor minted under a different sort field
// is treated as the first page (no error, no skew). The order field is the only
// staleness key the cursor codec carries, so a token authored for a different
// column decodes to nil and the store returns the first page.
func runEntriesStaleCursorCase(t *testing.T, list entryList, created []content.Entry) {
	t.Helper()
	ctx := context.Background()

	first, err := list(ctx, listing.Request{Limit: 2})
	if err != nil {
		t.Fatalf("first page: %v", err)
	}

	stale, err := listing.EncodeCursor("updated_at", created[0].CreatedAt, created[0].ID)
	if err != nil {
		t.Fatalf("EncodeCursor: %v", err)
	}
	got, err := list(ctx, listing.Request{Limit: 2, Cursor: stale})
	if err != nil {
		t.Fatalf("stale cursor: err=%v, want first page", err)
	}
	if g, w := entryIDsOf(got.Items), entryIDsOf(first.Items); !equalStrings(g, w) {
		t.Errorf("stale cursor = %v, want first page %v (treated as first page)", g, w)
	}
	if got.HasPrev {
		t.Errorf("stale-cursor first page HasPrev = true, want false")
	}
}

// runEntriesCursorOffsetExclusiveCase asserts each per-strategy conflict is
// rejected with the invalid-input kind: a cursor strategy carrying a non-zero
// offset, and an offset strategy carrying a cursor.
func runEntriesCursorOffsetExclusiveCase(t *testing.T, list entryList) {
	t.Helper()
	ctx := context.Background()
	if _, err := list(ctx, listing.Request{Strategy: listing.StrategyCursor, Limit: 2, Offset: 2}); !errors.Is(err, sdk.ErrInvalidInput) {
		t.Errorf("cursor strategy + offset: err=%v, want ErrInvalidInput", err)
	}
	if _, err := list(ctx, listing.Request{Strategy: listing.StrategyOffset, Limit: 2, Cursor: "anything"}); !errors.Is(err, sdk.ErrInvalidInput) {
		t.Errorf("offset strategy + cursor: err=%v, want ErrInvalidInput", err)
	}
}

// backEntries requests the previous page: an empty previousCursor means "the
// previous page is the first page", so a first-page request is issued.
func backEntries(t *testing.T, list entryList, previousCursor string) listing.Page[content.Entry] {
	t.Helper()
	page, err := list(context.Background(), listing.Request{Limit: 2, Cursor: previousCursor})
	if err != nil {
		t.Fatalf("previous page: %v", err)
	}
	return page
}

// entrySortedIDs returns the ids of entries sorted by (created_at, id) in the
// given direction — the total order every paginated port must page in.
func entrySortedIDs(items []content.Entry, asc bool) []string {
	sorted := append([]content.Entry(nil), items...)
	sort.Slice(sorted, func(i, j int) bool {
		ti, tj := sorted[i].CreatedAt, sorted[j].CreatedAt
		if !ti.Equal(tj) {
			if asc {
				return ti.Before(tj)
			}
			return ti.After(tj)
		}
		if asc {
			return sorted[i].ID < sorted[j].ID
		}
		return sorted[i].ID > sorted[j].ID
	})
	return entryIDsOf(sorted)
}

// entryIDsOf projects each entry's id.
func entryIDsOf(items []content.Entry) []string {
	out := make([]string, len(items))
	for i, e := range items {
		out[i] = e.ID
	}
	return out
}

// pageEntriesOrdered pages forward through the whole population under order,
// threading order into every request, and returns the collected ids in traversal
// order.
func pageEntriesOrdered(t *testing.T, list entryList, order listing.Order, limit int) []string {
	t.Helper()
	ctx := context.Background()
	var ids []string
	cursor := ""
	for i := 0; i < 100; i++ { // bound against a runaway cursor
		page, err := list(ctx, listing.Request{Limit: limit, Cursor: cursor, Order: order})
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		ids = append(ids, entryIDsOf(page.Items)...)
		if !page.HasMore || page.NextCursor == "" {
			return ids
		}
		cursor = page.NextCursor
	}
	t.Fatalf("pageEntriesOrdered did not terminate")
	return nil
}

// equalStrings reports whether two id slices are equal element-wise.
func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// seedFamilyEntries creates six article entries on the familyMinutes spread for
// the List family. A page-typed entry is added to prove the type filter excludes
// (and does not count) foreign rows.
func seedFamilyEntries(t *testing.T, repos cms.Repositories) ([]content.Entry, int) {
	t.Helper()
	ctx := context.Background()
	repo := repos.Entries
	created := make([]content.Entry, 0, len(familyMinutes))
	for i, m := range familyMinutes {
		e := newEntry(entryID("fam", i), "article", slugFor("fam", i), "Family Entry", content.StatusDraft, suiteBase.Add(time.Duration(m)*time.Minute))
		c, err := repo.Create(ctx, e)
		if err != nil {
			t.Fatalf("Create %s: %v", e.ID, err)
		}
		created = append(created, c)
	}
	// A foreign-type entry must not be listed or counted by an article-scoped list.
	other := newEntry("fam-other", "page", "fam-other-slug", "Other", content.StatusDraft, suiteBase)
	if _, err := repo.Create(ctx, other); err != nil {
		t.Fatalf("Create(foreign): %v", err)
	}
	return created, len(created)
}

// seedFamilyEntriesByTermTypes creates six entries associated with term-fam,
// alternating article and post, for the type-set ListByTerm family: the
// same-created_at pair straddles the two types, so pages cross a type boundary
// on the id tiebreak. A page entry under the same term (an unlisted type) and
// an article under another term must not be listed or counted.
func seedFamilyEntriesByTermTypes(t *testing.T, repos cms.Repositories) ([]content.Entry, int) {
	t.Helper()
	ctx := context.Background()
	repo := repos.Entries
	created := make([]content.Entry, 0, len(familyMinutes))
	for i, m := range familyMinutes {
		typ := "article"
		if i%2 == 1 {
			typ = "post"
		}
		e := newEntry(entryID("famy", i), typ, slugFor("famy", i), "Family Types Entry", content.StatusDraft, suiteBase.Add(time.Duration(m)*time.Minute))
		c, err := repo.Create(ctx, e)
		if err != nil {
			t.Fatalf("Create %s: %v", e.ID, err)
		}
		if err := repo.SetTerms(ctx, e.ID, []string{"term-fam"}); err != nil {
			t.Fatalf("SetTerms %s: %v", e.ID, err)
		}
		created = append(created, c)
	}
	foreign := []struct{ id, typ, term string }{
		{"famy-page", "page", "term-fam"},
		{"famy-other", "article", "term-other"},
	}
	for i, f := range foreign {
		e := newEntry(f.id, f.typ, f.id+"-slug", "Foreign Types Entry", content.StatusDraft, suiteBase.Add(time.Duration(i)*time.Minute))
		if _, err := repo.Create(ctx, e); err != nil {
			t.Fatalf("Create(foreign %s): %v", f.id, err)
		}
		if err := repo.SetTerms(ctx, e.ID, []string{f.term}); err != nil {
			t.Fatalf("SetTerms(foreign %s): %v", f.id, err)
		}
	}
	return created, len(created)
}

// seedFamilyEntriesByTerm creates six article entries associated with term-fam
// for the ListByTerm family. Foreign entries under a different term must not be
// listed or counted. entry_terms has no term FK, so a bare term id suffices.
func seedFamilyEntriesByTerm(t *testing.T, repos cms.Repositories) ([]content.Entry, int) {
	t.Helper()
	ctx := context.Background()
	repo := repos.Entries
	created := make([]content.Entry, 0, len(familyMinutes))
	for i, m := range familyMinutes {
		e := newEntry(entryID("famt", i), "article", slugFor("famt", i), "Family Term Entry", content.StatusDraft, suiteBase.Add(time.Duration(m)*time.Minute))
		c, err := repo.Create(ctx, e)
		if err != nil {
			t.Fatalf("Create %s: %v", e.ID, err)
		}
		if err := repo.SetTerms(ctx, e.ID, []string{"term-fam"}); err != nil {
			t.Fatalf("SetTerms %s: %v", e.ID, err)
		}
		created = append(created, c)
	}
	// Foreign rows under a different term must not be listed or counted.
	for i := 0; i < 2; i++ {
		e := newEntry(entryID("famtf", i), "article", slugFor("famtf", i), "Foreign Term Entry", content.StatusDraft, suiteBase.Add(time.Duration(i)*time.Minute))
		if _, err := repo.Create(ctx, e); err != nil {
			t.Fatalf("Create(foreign): %v", err)
		}
		if err := repo.SetTerms(ctx, e.ID, []string{"term-other"}); err != nil {
			t.Fatalf("SetTerms(foreign): %v", err)
		}
	}
	return created, len(created)
}
