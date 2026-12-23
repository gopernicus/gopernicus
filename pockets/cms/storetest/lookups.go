package storetest

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/gopernicus/gopernicus/pockets/cms"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/media"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/menus"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/taxonomy"
	"github.com/gopernicus/gopernicus/sdk"
	listing "github.com/gopernicus/gopernicus/sdk/pkg/list"
)

// exactText is stored text every dialect must hand back byte for byte: a
// rich-text document with escapes, non-ASCII, astral and line-separator code
// points, HTML-significant characters, and trailing whitespace.
const exactText = `{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Café — 你好 🍲 <b>&amp;</b> \"q\" \\ back sep\ttab  "}]}]}`

// testEntriesGetMany: GetMany returns spine + fields for present ids only,
// keyed by id, without term IDs; duplicates, blanks and absent ids are
// harmless, and no ids is an empty (non-nil) map.
func testEntriesGetMany(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	term, err := taxonomy.NewTerm(ids, taxonomy.KindTag, "Tagged", suiteBase)
	if err != nil {
		t.Fatal(err)
	}
	if term, err = repos.Terms.Create(ctx, term); err != nil {
		t.Fatalf("Create term: %v", err)
	}
	var made []content.Entry
	for i, title := range []string{"One", "Two", "Three"} {
		e := newEntry(ids.MustGenerate(), "article", "get-many-"+title, title, "", suiteBase.Add(time.Duration(i)*time.Second))
		e.Fields = content.Fields{"subtitle": {Kind: content.KindText, Raw: "sub " + title}}
		created, err := repos.Entries.Create(ctx, e)
		if err != nil {
			t.Fatalf("Create %s: %v", title, err)
		}
		made = append(made, created)
	}
	if err := repos.Entries.SetTerms(ctx, made[0].ID, []string{term.ID}); err != nil {
		t.Fatalf("SetTerms: %v", err)
	}

	got, err := repos.Entries.GetMany(ctx, []string{made[0].ID, made[2].ID, "absent", made[0].ID, ""})
	if err != nil {
		t.Fatalf("GetMany: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("GetMany returned %d entries, want 2: %v", len(got), got)
	}
	for _, want := range []content.Entry{made[0], made[2]} {
		e, ok := got[want.ID]
		if !ok {
			t.Fatalf("GetMany missing %s", want.ID)
		}
		if e.Title != want.Title || e.Slug != want.Slug || e.Fields.String("subtitle") != "sub "+want.Title {
			t.Errorf("GetMany[%s] = %+v", want.ID, e)
		}
		if len(e.TermIDs) != 0 {
			t.Errorf("GetMany[%s] carries term IDs %v; GetMany loads none", want.ID, e.TermIDs)
		}
	}
	empty, err := repos.Entries.GetMany(ctx, nil)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Errorf("GetMany(nil) = %v, %v; want an empty map", empty, err)
	}
}

// testEntriesSearchTitle: Request.Search matches the title as a
// case-insensitive (ASCII) LITERAL substring, combined with the type and
// status filters, in both List and ListByTerm.
func testEntriesSearchTitle(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	term, err := taxonomy.NewTerm(ids, taxonomy.KindTag, "Season", suiteBase)
	if err != nil {
		t.Fatal(err)
	}
	if term, err = repos.Terms.Create(ctx, term); err != nil {
		t.Fatalf("Create term: %v", err)
	}
	seed := []struct {
		slug, title, typ string
		status           content.Status
		tagged           bool
	}{
		{"spring-drive", "Spring Drive", "article", content.StatusPublished, true},
		{"spring-clean", "spring cleaning", "article", content.StatusDraft, true},
		{"hours", "Food Bank Hours", "article", content.StatusPublished, false},
		{"percent", "100% Volunteer", "article", content.StatusPublished, false},
		{"underscore", "a_c", "article", content.StatusPublished, false},
		{"abc", "abc", "article", content.StatusPublished, false},
		{"other-type", "Spring Page", "page", content.StatusPublished, false},
	}
	for i, s := range seed {
		e := newEntry(ids.MustGenerate(), s.typ, s.slug, s.title, s.status, suiteBase.Add(time.Duration(i)*time.Second))
		created, err := repos.Entries.Create(ctx, e)
		if err != nil {
			t.Fatalf("Create %s: %v", s.slug, err)
		}
		if s.tagged {
			if err := repos.Entries.SetTerms(ctx, created.ID, []string{term.ID}); err != nil {
				t.Fatalf("SetTerms: %v", err)
			}
		}
	}
	titles := func(p listing.Page[content.Entry]) []string {
		var out []string
		for _, e := range p.Items {
			out = append(out, e.Title)
		}
		slices.Sort(out)
		return out
	}
	for _, tc := range []struct {
		search string
		status content.Status
		want   []string
	}{
		{"spring", "", []string{"Spring Drive", "spring cleaning"}},
		{"SPRING", content.StatusPublished, []string{"Spring Drive"}},
		{"100%", "", []string{"100% Volunteer"}},
		{"a_c", "", []string{"a_c"}},
		{"  hours ", "", []string{"Food Bank Hours"}},
		{"nothing matches", "", nil},
	} {
		p, err := repos.Entries.List(ctx, content.EntryQuery{Type: "article", Status: tc.status, Request: listing.Request{Search: tc.search}})
		if err != nil {
			t.Fatalf("List search %q: %v", tc.search, err)
		}
		if got := titles(p); !slices.Equal(got, tc.want) {
			t.Errorf("List search %q status %q = %q, want %q", tc.search, tc.status, got, tc.want)
		}
	}
	p, err := repos.Entries.ListByTerm(ctx, term.ID, content.EntryQuery{Type: "article", Request: listing.Request{Search: "drive"}})
	if err != nil {
		t.Fatalf("ListByTerm search: %v", err)
	}
	if got := titles(p); !slices.Equal(got, []string{"Spring Drive"}) {
		t.Errorf("ListByTerm search = %q, want [Spring Drive]", got)
	}
}

// testEntriesTextByteExact: body and JSON field values come back byte for
// byte — no normalization, escaping, or trimming by the store.
func testEntriesTextByteExact(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	e := newEntry(ids.MustGenerate(), "article", "exact", "Exact", "", suiteBase)
	e.Body = exactText
	e.Fields = content.Fields{
		"intro":  {Kind: content.KindRichText, Raw: exactText},
		"layout": {Kind: content.KindBlocks, Raw: `[{"id":"b1","type":"hero","data":{"heading":"Ünïcode ✓  "}}]`},
	}
	created, err := repos.Entries.Create(ctx, e)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	got, err := repos.Entries.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Body != exactText {
		t.Errorf("Body round-trip changed bytes:\n got %q\nwant %q", got.Body, exactText)
	}
	for k, v := range e.Fields {
		if got.Fields[k] != v {
			t.Errorf("field %s round-trip = %+v, want %+v", k, got.Fields[k], v)
		}
	}
	many, err := repos.Entries.GetMany(ctx, []string{created.ID})
	if err != nil || many[created.ID].Body != exactText {
		t.Errorf("GetMany body = %q (err %v), want the exact bytes", many[created.ID].Body, err)
	}
}

// testMediaDimensionsAndAlt: width/height round-trip through every read;
// UpdateAlt changes only alt; GetMany keys present ids.
func testMediaDimensionsAndAlt(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	repo := repos.Media
	a, err := media.NewAsset(ids, "hero.png", "image/png", 2048, suiteBase)
	if err != nil {
		t.Fatal(err)
	}
	a.Width, a.Height = 1600, 900
	created, err := repo.Create(ctx, a)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	plain, _ := media.NewAsset(ids, "doc.pdf", "application/pdf", 10, suiteBase.Add(time.Second))
	plainCreated, err := repo.Create(ctx, plain)
	if err != nil {
		t.Fatalf("Create pdf: %v", err)
	}

	got, err := repo.Get(ctx, created.ID)
	if err != nil || got.Width != 1600 || got.Height != 900 {
		t.Fatalf("Get dims = %dx%d (err %v), want 1600x900", got.Width, got.Height, err)
	}
	listed, err := repo.List(ctx, media.AssetQuery{})
	if err != nil || len(listed.Items) != 2 {
		t.Fatalf("List = %v (err %v)", listed.Items, err)
	}
	for _, l := range listed.Items {
		if l.ID == created.ID && (l.Width != 1600 || l.Height != 900) {
			t.Errorf("List dims = %dx%d", l.Width, l.Height)
		}
	}

	updated, err := repo.UpdateAlt(ctx, created.ID, "A crowd at the spring drive")
	if err != nil || updated.Alt != "A crowd at the spring drive" || updated.Width != 1600 || updated.Filename != "hero.png" {
		t.Fatalf("UpdateAlt = %+v (err %v)", updated, err)
	}
	if got, _ := repo.Get(ctx, created.ID); got.Alt != "A crowd at the spring drive" {
		t.Errorf("Get after UpdateAlt: alt = %q", got.Alt)
	}
	if _, err := repo.UpdateAlt(ctx, "absent", "x"); !errors.Is(err, sdk.ErrNotFound) {
		t.Errorf("UpdateAlt(absent) = %v, want ErrNotFound", err)
	}

	many, err := repo.GetMany(ctx, []string{created.ID, plainCreated.ID, "absent", created.ID})
	if err != nil || len(many) != 2 || many[created.ID].Height != 900 || many[plainCreated.ID].Width != 0 {
		t.Fatalf("GetMany = %v (err %v)", many, err)
	}
	empty, err := repo.GetMany(ctx, []string{})
	if err != nil || empty == nil || len(empty) != 0 {
		t.Errorf("GetMany(empty) = %v, %v; want an empty map", empty, err)
	}
}

// testMenusUpdateAndDelete: UpdateMenu renames without touching the slug;
// DeleteMenu removes the menu and its items and nothing else.
func testMenusUpdateAndDelete(t *testing.T, repos cms.Repositories) {
	ctx := context.Background()
	repo := repos.Menus
	mk := func(name string) menus.Menu {
		m, err := menus.NewMenu(ids, name, suiteBase)
		if err != nil {
			t.Fatal(err)
		}
		if m, err = repo.CreateMenu(ctx, m); err != nil {
			t.Fatalf("CreateMenu %s: %v", name, err)
		}
		return m
	}
	item := func(menuID, label string) menus.MenuItem {
		it, err := menus.NewMenuItem(ids, menuID, label, "/"+label, "", 0, suiteBase)
		if err != nil {
			t.Fatal(err)
		}
		if it, err = repo.AddItem(ctx, it); err != nil {
			t.Fatalf("AddItem %s: %v", label, err)
		}
		return it
	}
	main, footer := mk("Main"), mk("Footer")
	a, b, keep := item(main.ID, "about"), item(main.ID, "visit"), item(footer.ID, "privacy")

	renamed := main
	if err := renamed.Rename("Main navigation", suiteBase.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	got, err := repo.UpdateMenu(ctx, main.ID, renamed)
	if err != nil || got.Name != "Main navigation" || got.Slug != main.Slug || !got.UpdatedAt.Equal(suiteBase.Add(time.Hour)) {
		t.Fatalf("UpdateMenu = %+v (err %v), want the new name, slug %q kept", got, err, main.Slug)
	}
	if bySlug, err := repo.GetMenuBySlug(ctx, main.Slug); err != nil || bySlug.ID != main.ID {
		t.Errorf("GetMenuBySlug(%q) after rename = %+v (err %v)", main.Slug, bySlug, err)
	}
	if _, err := repo.UpdateMenu(ctx, "absent", renamed); !errors.Is(err, sdk.ErrNotFound) {
		t.Errorf("UpdateMenu(absent) = %v, want ErrNotFound", err)
	}

	if err := repo.DeleteMenu(ctx, main.ID); err != nil {
		t.Fatalf("DeleteMenu: %v", err)
	}
	if _, err := repo.GetMenu(ctx, main.ID); !errors.Is(err, sdk.ErrNotFound) {
		t.Errorf("GetMenu after delete = %v, want ErrNotFound", err)
	}
	for _, it := range []menus.MenuItem{a, b} {
		if _, err := repo.GetItem(ctx, it.ID); !errors.Is(err, sdk.ErrNotFound) {
			t.Errorf("item %s survived its menu's delete (err %v)", it.Label, err)
		}
	}
	if _, err := repo.GetItem(ctx, keep.ID); err != nil {
		t.Errorf("another menu's item was deleted: %v", err)
	}
	if _, err := repo.GetMenu(ctx, footer.ID); err != nil {
		t.Errorf("another menu was deleted: %v", err)
	}
	if err := repo.DeleteMenu(ctx, main.ID); !errors.Is(err, sdk.ErrNotFound) {
		t.Errorf("DeleteMenu(absent) = %v, want ErrNotFound", err)
	}
}
