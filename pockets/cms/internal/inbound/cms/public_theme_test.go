package cms

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/media"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/messaging"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/taxonomy"
	"github.com/gopernicus/gopernicus/sdk"
	"github.com/gopernicus/gopernicus/sdk/pkg/list"
	"github.com/gopernicus/gopernicus/sdk/pkg/web"
)

// WithTheme renders the public site through t — the test stand-in for
// cms.Config.Theme (and its site fields).
func WithTheme(t Theme, site SiteConfig) RouterOption {
	return func(c *routerConfig) { c.theme, c.site = t, site }
}

// recordingTheme records the last Page rendered and writes its kind and title.
type recordingTheme struct{ last *Page }

func (recordingTheme) Check(ThemeSchema) error { return nil }
func (t recordingTheme) Render(p Page) web.Renderer {
	*t.last = p
	return stringRenderer(string(p.Kind) + ":" + p.Entry.Title)
}

func themeRouter(entries entryService, menusvc menuService, mediasvc mediaService, contact messagingService, site SiteConfig) (http.Handler, *Page) {
	last := &Page{}
	r := BuildRouter(newTestRegistry(), entries, &fakeTaxo{}, menusvc, mediasvc, contact, nil, slog.New(slog.DiscardHandler), WithTheme(recordingTheme{last}, site))
	return r, last
}

func get(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

// TestTheme_SingleCarriesSEOAndSettings pins the Page a theme receives for an
// entry: the entry and its type, SEO derived from the body when there is no
// excerpt, an absolute canonical URL, and the settings singleton.
func TestTheme_SingleCarriesSEOAndSettings(t *testing.T) {
	entries := &fakeEntrySvc{getSlugFn: func(_ context.Context, typ, slug string) (content.Entry, error) {
		if typ == "settings" {
			return content.Entry{Type: "settings", Slug: "settings", Title: "Site settings", Status: content.StatusPublished}, nil
		}
		if slug != "about" {
			return content.Entry{}, sdk.ErrNotFound
		}
		return content.Entry{Type: "page", Slug: "about", Title: "About", Status: content.StatusPublished,
			Body: `{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"We   serve\nmembers."}]}]}`}, nil
	}}
	r, last := themeRouter(entries, &fakeMenuSvc{}, &fakeMediaSvc{}, &fakeContactSvc{}, SiteConfig{Name: "Example Co", URL: "https://example.com/", SettingsType: "settings"})

	rec := get(t, r, "/about")
	if rec.Code != http.StatusOK || rec.Body.String() != "single:About" {
		t.Fatalf("GET /about = %d %q", rec.Code, rec.Body.String())
	}
	p := *last
	if p.Type.Slug != "page" || p.Entry.Slug != "about" || p.Status != http.StatusOK {
		t.Errorf("page = type %q entry %q status %d", p.Type.Slug, p.Entry.Slug, p.Status)
	}
	if p.SEO.Title != "About | Example Co" || p.SEO.Description != "We serve members." || p.SEO.Canonical != "https://example.com/about" {
		t.Errorf("SEO = %+v", p.SEO)
	}
	if p.Settings.Title != "Site settings" {
		t.Errorf("Settings = %+v, want the settings singleton", p.Settings)
	}
	if p.Site != (Site{Name: "Example Co", URL: "https://example.com"}) {
		t.Errorf("Site = %+v", p.Site)
	}
}

// TestTheme_DraftAndMissingAre404Pages: unpublished and missing entries render
// the theme's error page, 404, noindex.
func TestTheme_DraftAndMissingAre404Pages(t *testing.T) {
	entries := &fakeEntrySvc{getSlugFn: func(_ context.Context, _, slug string) (content.Entry, error) {
		if slug == "draft" {
			return content.Entry{Type: "page", Slug: "draft", Title: "Draft", Status: content.StatusDraft}, nil
		}
		return content.Entry{}, sdk.ErrNotFound
	}}
	r, last := themeRouter(entries, &fakeMenuSvc{}, &fakeMediaSvc{}, &fakeContactSvc{}, SiteConfig{})
	for _, path := range []string{"/draft", "/missing"} {
		rec := get(t, r, path)
		if rec.Code != http.StatusNotFound || last.Kind != PageError || last.Status != http.StatusNotFound || !last.SEO.NoIndex {
			t.Errorf("GET %s = %d, page kind %q status %d noindex %t", path, rec.Code, last.Kind, last.Status, last.SEO.NoIndex)
		}
		if last.Entry.Title != "" {
			t.Errorf("GET %s leaked the entry %q into the error page", path, last.Entry.Title)
		}
	}
}

// TestTheme_LookupResolvesPublishedOnlyAndMemoizes: a theme's Lookup resolves
// published entries, hides drafts, and loads each ID once per request.
func TestTheme_LookupResolvesPublishedOnlyAndMemoizes(t *testing.T) {
	gets := map[string]int{}
	entries := &fakeEntrySvc{
		getSlugFn: func(context.Context, string, string) (content.Entry, error) {
			return content.Entry{Type: "page", Slug: "about", Title: "About", Status: content.StatusPublished}, nil
		},
		getFn: func(_ context.Context, id string) (content.Entry, error) {
			gets[id]++
			status := content.StatusPublished
			if id == "draft" {
				status = content.StatusDraft
			}
			return content.Entry{ID: id, Type: "article", Slug: id, Status: status}, nil
		},
	}
	menusvc := &fakeMenuSvc{}
	r, last := themeRouter(entries, menusvc, altMediaSvc{&fakeMediaSvc{}}, &fakeContactSvc{}, SiteConfig{})
	get(t, r, "/about")
	lk := last.Lookup
	for i := 0; i < 3; i++ {
		if u, ok := lk.EntryURL("pub"); !ok || u != "/articles/pub" {
			t.Fatalf("EntryURL(pub) = %q %t", u, ok)
		}
	}
	if _, ok := lk.Entry("draft"); ok {
		t.Error("Lookup resolved a draft")
	}
	if gets["pub"] != 1 {
		t.Errorf("entry loaded %d times, want 1 (memoized)", gets["pub"])
	}
	if a, ok := lk.Asset("img"); !ok || a.Alt != "alt" || lk.AssetURL("img") != "/media/img/file" {
		t.Errorf("Asset = %+v %t, URL %q", a, ok, lk.AssetURL("img"))
	}
}

// TestTheme_ContactRendersThroughTheme: the public contact form, its
// validation error (400, values kept) and the thanks page all render through
// the theme.
func TestTheme_ContactRendersThroughTheme(t *testing.T) {
	contact := &fakeContactSvc{submitFn: func(_ context.Context, name, email, msg string) (messaging.Inquiry, error) {
		if msg == "" {
			return messaging.Inquiry{}, fmt.Errorf("message is required: %w", sdk.ErrInvalidInput)
		}
		return messaging.Inquiry{}, nil
	}}
	r, last := themeRouter(&fakeEntrySvc{}, &fakeMenuSvc{}, &fakeMediaSvc{}, contact, SiteConfig{})
	if rec := get(t, r, "/contact"); rec.Code != 200 || last.Kind != PageContact {
		t.Fatalf("GET /contact = %d kind %q", rec.Code, last.Kind)
	}
	post := func(body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/contact", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.ServeHTTP(rec, req)
		return rec
	}
	if rec := post("name=Ada&email=ada%40example.com&message="); rec.Code != http.StatusBadRequest || last.Kind != PageContact || last.Contact.Name != "Ada" || last.Contact.FormError == "" {
		t.Errorf("invalid POST = %d kind %q contact %+v", rec.Code, last.Kind, last.Contact)
	}
	if rec := post("name=Ada&email=ada%40example.com&message=hi"); rec.Code != 200 || last.Kind != PageContactThanks {
		t.Errorf("valid POST = %d kind %q", rec.Code, last.Kind)
	}
}

// TestTheme_NoViewsMountsNoAdmin: a theme without views serves the public site
// and mounts no admin route, even when the admin is otherwise enabled.
func TestTheme_NoViewsMountsNoAdmin(t *testing.T) {
	last := &Page{}
	r := BuildRouter(newTestRegistry(), &fakeEntrySvc{}, &fakeTaxo{}, &fakeMenuSvc{}, &fakeMediaSvc{}, &fakeContactSvc{}, nil, slog.New(slog.DiscardHandler),
		WithTheme(recordingTheme{last}, SiteConfig{}), WithAdminUngated())
	if rec := get(t, r, "/"); rec.Code != 200 || last.Kind != PageHome {
		t.Fatalf("GET / = %d kind %q", rec.Code, last.Kind)
	}
	for _, path := range []string{"/pages", "/pages/new", "/media", "/inquiries", "/menu/main"} {
		if rec := get(t, r, path); rec.Code == http.StatusOK {
			t.Errorf("GET %s = 200 with no admin views", path)
		}
	}
}

// TestTheme_TagArchiveListsEveryRoutableType: a tag archive asks the store for
// every routable type (an unroutable one never reaches a public page), and each
// row links by its own type. With no routable type the archive is empty and
// the store is not asked.
func TestTheme_TagArchiveListsEveryRoutableType(t *testing.T) {
	reg := newTestRegistry()
	_ = reg.Register(content.ContentType{Slug: "snippet", Singular: "Snippet", Plural: "Snippets", Templates: []string{"default"}})
	taxo := &fakeTaxo{getSlugFn: func(_ context.Context, kind taxonomy.Kind, slug string) (taxonomy.Term, error) {
		return taxonomy.Term{ID: "t1", Kind: kind, Slug: slug, Name: "Go"}, nil
	}}
	var got []content.EntryQuery
	entries := &fakeEntrySvc{byTermFn: func(_ context.Context, termID string, q content.EntryQuery) (list.Page[content.Entry], error) {
		got = append(got, q)
		return list.Page[content.Entry]{Items: []content.Entry{
			{ID: "a", Type: "article", Slug: "hello", Title: "Hello", Status: content.StatusPublished},
			{ID: "p", Type: "page", Slug: "about", Title: "About", Status: content.StatusPublished},
		}}, nil
	}}
	last := &Page{}
	r := BuildRouter(reg, entries, taxo, &fakeMenuSvc{}, &fakeMediaSvc{}, &fakeContactSvc{}, nil, slog.New(slog.DiscardHandler), WithTheme(recordingTheme{last}, SiteConfig{}))
	if rec := get(t, r, "/tag/go"); rec.Code != http.StatusOK || last.Kind != PageTaxonomy {
		t.Fatalf("GET /tag/go = %d kind %q", rec.Code, last.Kind)
	}
	if len(got) != 1 || got[0].Type != "" || !slices.Equal(got[0].Types, []string{"article", "page"}) || got[0].Status != content.StatusPublished {
		t.Fatalf("ListByTerm queries = %+v, want one with Types [article page], published", got)
	}
	var hrefs []string
	for _, e := range last.Items {
		hrefs = append(hrefs, last.Lookup.URL(e))
	}
	if !slices.Equal(hrefs, []string{"/articles/hello", "/about"}) {
		t.Errorf("row hrefs = %v, want each by its own type", hrefs)
	}

	unroutable := content.NewRegistry()
	_ = unroutable.Register(content.ContentType{Slug: "snippet", Singular: "Snippet", Plural: "Snippets", Templates: []string{"default"}})
	got = nil
	r = BuildRouter(unroutable, entries, taxo, &fakeMenuSvc{}, &fakeMediaSvc{}, &fakeContactSvc{}, nil, slog.New(slog.DiscardHandler), WithTheme(recordingTheme{last}, SiteConfig{}))
	if rec := get(t, r, "/tag/go"); rec.Code != http.StatusOK || last.Kind != PageTaxonomy || len(last.Items) != 0 {
		t.Fatalf("GET /tag/go with no routable type = %d kind %q items %d, want an empty archive", rec.Code, last.Kind, len(last.Items))
	}
	if len(got) != 0 {
		t.Errorf("ListByTerm called %d times with no routable type, want 0", len(got))
	}
}

// altMediaSvc resolves every asset ID with alt text "alt".
type altMediaSvc struct{ *fakeMediaSvc }

func (altMediaSvc) GetAsset(_ context.Context, id string) (media.Asset, error) {
	return media.Asset{ID: id, Alt: "alt"}, nil
}
