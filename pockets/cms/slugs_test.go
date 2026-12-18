package cms

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gopernicus/gopernicus/pockets"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/sdk"
	"github.com/gopernicus/gopernicus/sdk/pkg/web"
)

// postType sits at the site root beside the seeded page type; showcaseType
// sits under /showcase.
var (
	postType     = content.ContentType{Slug: "post", Singular: "Post", Plural: "Posts", Routable: true, RoutePrefix: content.RootPrefix}
	showcaseType = content.ContentType{Slug: "showcase", Singular: "Showcase", Plural: "Showcases", Routable: true, RoutePrefix: "showcase"}
)

// slugEntries is a map-backed content.EntryRepository with slug-only
// uniqueness, enough for the admin API's create and the public routes.
type slugEntries struct {
	content.EntryRepository
	mu   sync.Mutex
	byID map[string]content.Entry
}

func (s *slugEntries) Create(_ context.Context, e content.Entry) (content.Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, x := range s.byID {
		if x.Slug == e.Slug {
			return content.Entry{}, sdk.ErrAlreadyExists
		}
	}
	s.byID[e.ID] = e
	return e, nil
}

func (s *slugEntries) Get(_ context.Context, id string) (content.Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.byID[id]
	if !ok {
		return content.Entry{}, sdk.ErrNotFound
	}
	return e, nil
}

func (s *slugEntries) GetBySlug(_ context.Context, slug string) (content.Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.byID {
		if e.Slug == slug {
			return e, nil
		}
	}
	return content.Entry{}, sdk.ErrNotFound
}

func (s *slugEntries) GetMany(context.Context, []string) (map[string]content.Entry, error) {
	return map[string]content.Entry{}, nil
}

func (s *slugEntries) SetTerms(context.Context, string, []string) error { return nil }

// titleTheme renders a single entry as "type:title" and anything else as its
// status line.
type titleTheme struct{}

func (titleTheme) Check(ThemeSchema) error { return nil }
func (titleTheme) Render(p Page) web.Renderer {
	return rendererFunc(func(_ context.Context, w io.Writer) error {
		if p.Kind == PageSingle {
			_, err := io.WriteString(w, p.Entry.Type+":"+p.Entry.Title)
			return err
		}
		_, err := io.WriteString(w, string(p.Kind))
		return err
	})
}

type rendererFunc func(context.Context, io.Writer) error

func (f rendererFunc) Render(ctx context.Context, w io.Writer) error { return f(ctx, w) }

// slugSite registers the pocket over slugEntries with a post type at the root
// and a showcase type under /showcase, on a real router beside a host
// GET /api/{path...}.
func slugSite(t *testing.T) http.Handler {
	t.Helper()
	h := web.NewWebHandler()
	h.Handle(http.MethodGet, "/api/{path...}", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "host api") })
	repos := Repositories{Entries: &slugEntries{byID: map[string]content.Entry{}}}
	err := Register(pockets.Mount{Router: h}, repos, Config{
		Theme:                    titleTheme{},
		Types:                    []content.ContentType{postType, showcaseType, {Slug: "settings", Singular: "Settings", Plural: "Settings", Singleton: true}},
		ReservedSlugs:            []string{"/login/"},
		AdminUngatedAcknowledged: true,
	})
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	return h
}

// createEntry posts body to the admin API and decodes the answer.
func createEntry(t *testing.T, h http.Handler, body string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/admin/api/entries", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func slugRefusalCode(out map[string]any) string {
	fields, _ := out["fields"].([]any)
	for _, f := range fields {
		if m, _ := f.(map[string]any); m["field"] == "slug" {
			code, _ := m["code"].(string)
			return code
		}
	}
	return ""
}

// TestRegister_RootTypesShareTheRoot: two root types and a prefixed type mount
// beside a host GET /api/{path...} without a mux panic; same-titled root
// entries serve at /x and /x-2, and a showcase entry serves under /showcase
// only.
func TestRegister_RootTypesShareTheRoot(t *testing.T) {
	h := slugSite(t)
	for _, body := range []string{
		`{"type":"post","title":"Spring Drive","status":"published"}`,
		`{"type":"page","title":"Spring Drive","status":"published"}`,
		`{"type":"showcase","title":"Gallery","status":"published"}`,
	} {
		if code, out := createEntry(t, h, body); code != http.StatusCreated {
			t.Fatalf("create %s = %d %v", body, code, out)
		}
	}
	for path, want := range map[string]string{
		"/spring-drive":      "post:Spring Drive",
		"/spring-drive-2":    "page:Spring Drive",
		"/showcase/gallery":  "showcase:Gallery",
		"/api/anything/else": "host api",
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK || rec.Body.String() != want {
			t.Errorf("GET %s = %d %q, want 200 %q", path, rec.Code, rec.Body.String(), want)
		}
	}
	for _, path := range []string{"/gallery", "/showcase/spring-drive", "/missing"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, rec.Code)
		}
	}
}

// TestRegister_ReservedRootSlugs: an explicit reserved slug is refused on the
// slug field, for every type; a derived one moves to a free suffix.
func TestRegister_ReservedRootSlugs(t *testing.T) {
	h := slugSite(t)
	for _, tc := range []struct{ typ, slug string }{
		{"page", "contact"},
		{"page", "terms"},
		{"post", "admin"},
		{"post", "login"},
		{"post", "settings"},
		{"post", "showcase"},
		{"page", "articles"},
		{"showcase", "media"},
		{"showcase", "new"},
	} {
		code, out := createEntry(t, h, `{"type":"`+tc.typ+`","title":"x","slug":"`+tc.slug+`"}`)
		if code != http.StatusBadRequest || slugRefusalCode(out) != content.CodeSlugReserved {
			t.Errorf("%s slug %q = %d %v, want 400 slug %s", tc.typ, tc.slug, code, out, content.CodeSlugReserved)
		}
	}
	// A prefixed base is refused only at the root.
	if code, out := createEntry(t, h, `{"type":"showcase","title":"x","slug":"showcase"}`); code != http.StatusCreated {
		t.Errorf("showcase slug showcase = %d %v, want 201", code, out)
	}
	code, out := createEntry(t, h, `{"type":"page","title":"Contact"}`)
	if code != http.StatusCreated || out["slug"] != "contact-2" {
		t.Errorf("derived reserved slug = %d %v, want 201 contact-2", code, out)
	}
	if code, out := createEntry(t, h, `{"type":"page","title":"x","slug":"contact-2"}`); code != http.StatusBadRequest || slugRefusalCode(out) != content.CodeSlugInUse {
		t.Errorf("explicit taken slug = %d %v, want 400 slug %s", code, out, content.CodeSlugInUse)
	}
}

// TestRegister_UnsluggableTitles: a title with no Latin letter or digit is
// refused on the title field, in every type, and takes no slug.
func TestRegister_UnsluggableTitles(t *testing.T) {
	h := slugSite(t)
	for _, typ := range []string{"post", "page"} {
		code, out := createEntry(t, h, `{"type":"`+typ+`","title":"日本語","status":"published"}`)
		fields, _ := out["fields"].([]any)
		var first map[string]any
		if len(fields) > 0 {
			first, _ = fields[0].(map[string]any)
		}
		if code != http.StatusBadRequest || first["field"] != "title" {
			t.Errorf("create %s 日本語 = %d %v, want 400 on title", typ, code, out)
		}
	}
}

// TestRegister_RefusesCollidingPublicBases: two types on one public base, a
// base in the reserved set, and a malformed RoutePrefix or ReservedSlugs entry
// are boot errors.
func TestRegister_RefusesCollidingPublicBases(t *testing.T) {
	other := content.ContentType{Slug: "exhibit", Singular: "Exhibit", Plural: "Exhibits", Routable: true, RoutePrefix: "showcase"}
	for name, cfg := range map[string]Config{
		"duplicate base":      {Types: []content.ContentType{showcaseType, other}},
		"default plural dup":  {Types: []content.ContentType{{Slug: "story", Singular: "Story", Plural: "Stories", Routable: true, RoutePrefix: "articles"}}},
		"pocket route":        {Types: []content.ContentType{{Slug: "pic", Singular: "Pic", Plural: "Pics", Routable: true, RoutePrefix: "media"}}},
		"tag archive":         {Types: []content.ContentType{{Slug: "pic", Singular: "Pic", Plural: "Pics", Routable: true, RoutePrefix: "tag"}}},
		"admin path":          {AdminPath: "studio/x", Types: []content.ContentType{{Slug: "pic", Singular: "Pic", Plural: "Pics", Routable: true, RoutePrefix: "studio"}}},
		"host reserved":       {ReservedSlugs: []string{"login"}, Types: []content.ContentType{{Slug: "pic", Singular: "Pic", Plural: "Pics", Routable: true, RoutePrefix: "login"}}},
		"two segment prefix":  {Types: []content.ContentType{{Slug: "pic", Singular: "Pic", Plural: "Pics", Routable: true, RoutePrefix: "a/b"}}},
		"bad reserved slug":   {ReservedSlugs: []string{"a/b"}},
		"upper reserved slug": {ReservedSlugs: []string{"Login"}},
	} {
		err := Register(pockets.Mount{Router: newRecordingRegistrar()}, Repositories{}, cfg)
		if !errors.Is(err, sdk.ErrInvalidInput) {
			t.Errorf("%s: Register = %v, want ErrInvalidInput", name, err)
		}
	}
	// Several types at the root are fine.
	cfg := Config{Types: []content.ContentType{postType, {Slug: "doc", Singular: "Doc", Plural: "Docs", Routable: true, Hierarchical: true}}}
	if err := Register(pockets.Mount{Router: newRecordingRegistrar()}, Repositories{}, cfg); err != nil {
		t.Errorf("three root types: Register = %v", err)
	}
}
