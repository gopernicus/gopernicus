package entrysvc

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/sdk"
)

// slugRegistry registers a prefixed article, a root page, a root post and a
// settings singleton.
func slugRegistry(t *testing.T) *content.Registry {
	t.Helper()
	reg := content.NewRegistry()
	for _, ct := range []content.ContentType{
		{Slug: "article", Singular: "Article", Plural: "Articles", Routable: true},
		{Slug: "page", Singular: "Page", Plural: "Pages", Routable: true, Hierarchical: true},
		{Slug: "post", Singular: "Post", Plural: "Posts", Routable: true, RoutePrefix: content.RootPrefix},
		{Slug: "settings", Singular: "Settings", Plural: "Settings", Singleton: true},
	} {
		if err := reg.Register(ct); err != nil {
			t.Fatal(err)
		}
	}
	return reg
}

// slugService returns a service over repo with the reserved set cms.Register
// would build for slugRegistry (abridged).
func slugService(t *testing.T, repo content.EntryRepository) *Service {
	t.Helper()
	svc := NewService(repo, slugRegistry(t), sdk.IDGenerator{}, fixedClock())
	svc.SetReservedSlugs([]string{"admin", "contact", "terms", "settings", "articles", "pages", "posts"})
	return svc
}

func TestSlugs_DerivedSlugMovesToAFreeSuffix(t *testing.T) {
	ctx := context.Background()
	svc := slugService(t, newFakeRepo())

	want := []string{"spring-drive", "spring-drive-2", "spring-drive-3"}
	for i, typ := range []string{"post", "page", "article"} {
		e, err := svc.Create(ctx, typ, Input{Title: "Spring Drive"})
		if err != nil || e.Slug != want[i] {
			t.Fatalf("create %s: slug=%q err=%v, want %q", typ, e.Slug, err, want[i])
		}
	}
	// A reserved derived slug moves too, for every type.
	if e, err := svc.Create(ctx, "article", Input{Title: "Contact"}); err != nil || e.Slug != "contact-2" {
		t.Errorf("derived reserved: slug=%q err=%v, want contact-2", e.Slug, err)
	}
	// Past -50 the suffix is random.
	repo := newFakeRepo()
	svc = slugService(t, repo)
	for i := 1; i <= maxSlugProbe; i++ {
		slug := "busy"
		if i > 1 {
			slug += "-" + strconv.Itoa(i)
		}
		repo.entries[slug] = content.Entry{ID: slug, Type: "page", Slug: slug}
	}
	e, err := svc.Create(ctx, "page", Input{Title: "Busy"})
	if err != nil || len(e.Slug) != len("busy-")+slugSuffixLen || e.Slug[:5] != "busy-" {
		t.Errorf("past the probe: slug=%q err=%v, want busy-<6 random>", e.Slug, err)
	}
}

func TestSlugs_UnicodeTitles(t *testing.T) {
	ctx := context.Background()
	svc := slugService(t, newFakeRepo())
	for _, tc := range []struct{ typ, title, want string }{
		{"post", "日本語", "post"},
		{"page", "Привет", "page"},
		{"post", "العربية", "post-2"},
		{"post", "١٢٣", "post-3"},
		{"post", "日本語 Update 2", "update-2"},
	} {
		t.Run(tc.title, func(t *testing.T) {
			e, err := svc.Create(ctx, tc.typ, Input{Title: tc.title})
			if err != nil || e.Title != tc.title || e.Slug != tc.want {
				t.Fatalf("create %q: title=%q slug=%q err=%v, want slug %q", tc.title, e.Title, e.Slug, err, tc.want)
			}
			if saved, err := svc.GetBySlug(ctx, tc.typ, tc.want); err != nil || saved.Title != tc.title || saved.ID != e.ID {
				t.Errorf("lookup %q: id=%q title=%q err=%v", tc.want, saved.ID, saved.Title, err)
			}
		})
	}

	e, err := svc.Create(ctx, "post", Input{Title: "Keep my URL"})
	if err != nil {
		t.Fatal(err)
	}
	updated, err := svc.Edit(ctx, e.ID, Input{Title: "  次の記事  "})
	if err != nil || updated.Title != "次の記事" || updated.Slug != e.Slug {
		t.Errorf("edit: title=%q slug=%q err=%v, want 次の記事 and keep-my-url", updated.Title, updated.Slug, err)
	}
}

func TestSlugs_TitlesWithoutLettersOrDigitsAreRefused(t *testing.T) {
	ctx := context.Background()
	svc := slugService(t, newFakeRepo())
	for _, title := range []string{"", " \t", "🎉", "—?!", "\u0301"} {
		var ve *sdk.ValidationError
		if _, err := svc.Create(ctx, "post", Input{Title: title}); !errors.As(err, &ve) || ve.Violations[0].Field != "title" {
			t.Errorf("create %q: err=%v, want a title refusal", title, err)
		}
	}
}

func TestSlugs_ExplicitSlugIsRefusedNeverSuffixed(t *testing.T) {
	ctx := context.Background()
	svc := slugService(t, newFakeRepo())
	if _, err := svc.Create(ctx, "post", Input{Title: "Taken", Slug: "taken"}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		typ, slug, code string
	}{
		{"page", "taken", content.CodeSlugInUse},
		{"article", "taken", content.CodeSlugInUse},
		{"page", "contact", content.CodeSlugReserved},
		{"article", "terms", content.CodeSlugReserved},
		// A page slugged as a singleton type is refused.
		{"page", "settings", content.CodeSlugReserved},
		// A prefixed type's public base is refused at the root only.
		{"post", "articles", content.CodeSlugReserved},
	} {
		if _, err := svc.Create(ctx, tc.typ, Input{Title: "x", Slug: tc.slug}); !isSlugRefusal(err, tc.code) {
			t.Errorf("create %s slug %q: err=%v, want slug %s", tc.typ, tc.slug, err, tc.code)
		}
	}
	e, err := svc.Create(ctx, "page", Input{Title: "Mine"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Edit(ctx, e.ID, Input{Title: "Mine", Slug: "contact"}); !isSlugRefusal(err, content.CodeSlugReserved) {
		t.Errorf("edit onto reserved: err=%v, want slug %s", err, content.CodeSlugReserved)
	}
	if _, err := svc.Edit(ctx, e.ID, Input{Title: "Mine", Slug: "taken"}); !isSlugRefusal(err, content.CodeSlugInUse) {
		t.Errorf("edit onto taken: err=%v, want slug %s", err, content.CodeSlugInUse)
	}
}

func TestSlugs_KeptReservedSlugStillSaves(t *testing.T) {
	ctx := context.Background()
	repo := newFakeRepo()
	svc := slugService(t, repo)
	// An entry written before its slug was reserved.
	repo.entries["old"] = content.Entry{ID: "old", Type: "page", Slug: "contact", Title: "Contact", Status: content.StatusDraft}
	if e, err := svc.Edit(ctx, "old", Input{Title: "Contact us", Slug: "contact"}); err != nil || e.Slug != "contact" {
		t.Errorf("edit keeping a reserved slug: slug=%q err=%v", e.Slug, err)
	}
}

func TestSlugs_TypedLookupsIgnoreOtherTypes(t *testing.T) {
	ctx := context.Background()
	repo := newFakeRepo()
	svc := slugService(t, repo)
	// A page holding the singleton's slug, written before 0026 and the
	// reserved set.
	repo.entries["p"] = content.Entry{ID: "p", Type: "page", Slug: "settings", Status: content.StatusPublished}

	if _, err := svc.GetSingleton(ctx, "settings"); !errors.Is(err, sdk.ErrNotFound) {
		t.Errorf("GetSingleton with a page on its slug: err=%v, want ErrNotFound", err)
	}
	if _, err := svc.GetBySlug(ctx, "settings", "settings"); !errors.Is(err, sdk.ErrNotFound) {
		t.Errorf("settings lookup with a page on its slug: err=%v, want ErrNotFound", err)
	}
	if e, err := svc.GetBySlug(ctx, "page", "settings"); err != nil || e.ID != "p" {
		t.Errorf("typed lookup of its own type: id=%q err=%v", e.ID, err)
	}
	if e, err := svc.GetBySlugAnyType(ctx, "settings"); err != nil || e.ID != "p" {
		t.Errorf("untyped lookup: id=%q err=%v", e.ID, err)
	}
}

func TestSlugs_SingletonTakesItsReservedSlug(t *testing.T) {
	ctx := context.Background()
	svc := slugService(t, newFakeRepo())
	e, err := svc.Create(ctx, "settings", Input{Title: "Site"})
	if err != nil || e.Slug != "settings" {
		t.Fatalf("create singleton: slug=%q err=%v", e.Slug, err)
	}
	if got, err := svc.GetSingleton(ctx, "settings"); err != nil || got.ID != e.ID {
		t.Errorf("GetSingleton: id=%q err=%v", got.ID, err)
	}
	if _, err := svc.Edit(ctx, e.ID, Input{Title: "Site 2"}); err != nil {
		t.Errorf("edit singleton: %v", err)
	}
}

// racingRepo lets a concurrent writer take the slug of the next n inserts
// just before they land.
type racingRepo struct {
	*fakeRepo
	races int
}

func (r *racingRepo) Create(ctx context.Context, e content.Entry) (content.Entry, error) {
	if r.races > 0 {
		r.races--
		id := "rival-" + e.Slug
		r.entries[id] = content.Entry{ID: id, Type: "post", Slug: e.Slug}
	}
	return r.fakeRepo.Create(ctx, e)
}

func TestSlugs_ConcurrentInsertRetriesOnce(t *testing.T) {
	ctx := context.Background()
	repo := &racingRepo{fakeRepo: newFakeRepo(), races: 1}
	svc := slugService(t, repo)
	e, err := svc.Create(ctx, "page", Input{Title: "Spring Drive"})
	if err != nil || e.Slug != "spring-drive-2" {
		t.Fatalf("one lost race: slug=%q err=%v, want spring-drive-2", e.Slug, err)
	}
	repo.races = 2
	if _, err := svc.Create(ctx, "page", Input{Title: "Autumn"}); !isSlugRefusal(err, content.CodeSlugInUse) {
		t.Errorf("two lost races: err=%v, want a slug %s refusal", err, content.CodeSlugInUse)
	}
}

func TestSlugs_FailedDraftPublishChangesNothing(t *testing.T) {
	ctx := context.Background()
	repo := newFakeRepo()
	svc := NewService(repo, testRegistry(t), sdk.IDGenerator{}, fixedClock())
	svc.SetReservedSlugs([]string{"contact"})
	drafts, revs := &fakeDrafts{byEntry: map[string]content.Draft{}}, &fakeRevisions{}
	svc.SetWorkingCopy(drafts, revs)
	rating := content.Fields{"rating": {Kind: content.KindNumber, Raw: "4"}}
	other, err := svc.Create(ctx, "article", Input{Title: "Taken", Fields: rating})
	if err != nil {
		t.Fatal(err)
	}
	e, err := svc.Create(ctx, "article", Input{Title: "Live", Status: content.StatusPublished, Fields: rating})
	if err != nil {
		t.Fatal(err)
	}
	for slug, code := range map[string]string{other.Slug: content.CodeSlugInUse, "contact": content.CodeSlugReserved} {
		d, err := svc.SaveDraft(ctx, e.ID, Input{Title: "Moved", Slug: slug, Fields: rating}, nil, time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.PublishIfUnchanged(ctx, e.ID, d.UpdatedAt); !isSlugRefusal(err, code) {
			t.Errorf("publish draft slug %q: err=%v, want slug %s", slug, err, code)
		}
		if live := repo.entries[e.ID]; live.Slug != "live" || live.Title != "Live" {
			t.Errorf("live entry after a refused publish: slug=%q title=%q", live.Slug, live.Title)
		}
		if still, ok := drafts.byEntry[e.ID]; !ok || !still.UpdatedAt.Equal(d.UpdatedAt) {
			t.Errorf("draft after a refused publish: present=%t", ok)
		}
		if err := svc.DiscardDraft(ctx, e.ID, d.UpdatedAt); err != nil {
			t.Fatal(err)
		}
	}
	if len(revs.revs) != 0 {
		t.Errorf("refused publishes appended %d revisions", len(revs.revs))
	}
}
