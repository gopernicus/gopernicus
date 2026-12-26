package adminapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/pockets/cms/internal/logic/entrysvc"
	"github.com/gopernicus/gopernicus/sdk"
	"github.com/gopernicus/gopernicus/sdk/capabilities/cacher"
	"github.com/gopernicus/gopernicus/sdk/pkg/list"
	"github.com/gopernicus/gopernicus/sdk/pkg/web"
)

// landing is a host type exercising every codec path.
var landing = content.ContentType{
	Slug: "landing", Singular: "Landing", Plural: "Landings", Routable: true,
	Templates: []string{"default"},
	Fields: []content.FieldDef{
		{Key: "subtitle", Kind: content.KindText},
		{Key: "count", Kind: content.KindNumber},
		{Key: "featured", Kind: content.KindBool},
		{Key: "intro", Kind: content.KindRichText},
		{Key: "cta", Kind: content.KindLink},
		{Key: "layout", Kind: content.KindBlocks},
		{Key: "pin", Kind: "map/location"},
	},
}

// settings is a singleton type.
var settings = content.ContentType{Slug: "settings", Singular: "Settings", Plural: "Settings", Singleton: true,
	Fields: []content.FieldDef{{Key: "tagline", Kind: content.KindText}}}

// hero is a registered block.
var hero = content.BlockDef{Type: "hero", Label: "Hero", Fields: []content.FieldDef{
	{Key: "heading", Kind: content.KindText, Required: true},
}}

// memEntries is a minimal in-memory content.EntryRepository.
type memEntries struct {
	mu    sync.Mutex
	byID  map[string]content.Entry
	terms map[string][]string
}

func (m *memEntries) Create(_ context.Context, e content.Entry) (content.Entry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, x := range m.byID {
		if x.Slug == e.Slug {
			return content.Entry{}, sdk.ErrAlreadyExists
		}
	}
	m.byID[e.ID] = e
	return e, nil
}

func (m *memEntries) Update(_ context.Context, id string, e content.Entry) (content.Entry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.byID[id]; !ok {
		return content.Entry{}, sdk.ErrNotFound
	}
	for xid, x := range m.byID {
		if xid != id && x.Slug == e.Slug {
			return content.Entry{}, sdk.ErrAlreadyExists
		}
	}
	m.byID[id] = e
	return e, nil
}

func (m *memEntries) Get(_ context.Context, id string) (content.Entry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.byID[id]
	if !ok {
		return content.Entry{}, fmt.Errorf("entry %s: %w", id, sdk.ErrNotFound)
	}
	e.TermIDs = slices.Clone(m.terms[id])
	return e, nil
}

func (m *memEntries) GetMany(_ context.Context, ids []string) (map[string]content.Entry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]content.Entry{}
	for _, id := range ids {
		if e, ok := m.byID[id]; ok {
			out[id] = e
		}
	}
	return out, nil
}

func (m *memEntries) GetBySlug(_ context.Context, slug string) (content.Entry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range m.byID {
		if e.Slug == slug {
			return e, nil
		}
	}
	return content.Entry{}, sdk.ErrNotFound
}

func (m *memEntries) Delete(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.byID[id]; !ok {
		return sdk.ErrNotFound
	}
	delete(m.byID, id)
	return nil
}

func (m *memEntries) List(_ context.Context, q content.EntryQuery) (list.Page[content.Entry], error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []content.Entry
	for _, e := range m.byID {
		if e.Type == q.Type && (q.Status == "" || e.Status == q.Status) && list.MatchesSearch(e.Title, q.Search) {
			out = append(out, e)
		}
	}
	return list.MapItems(out, func(e content.Entry) content.Entry { return e }), nil
}

func (m *memEntries) ListByTerm(context.Context, string, content.EntryQuery) (list.Page[content.Entry], error) {
	return list.Page[content.Entry]{}, errors.New("not used")
}

func (m *memEntries) SetTerms(_ context.Context, id string, termIDs []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.terms[id] = slices.Clone(termIDs)
	return nil
}

// newAPI mounts the admin API over a real entry service and memory store.
func newAPI(t *testing.T, adminMW ...web.Middleware) http.Handler {
	t.Helper()
	h, _ := buildAPI(t, nil, adminMW)
	return h
}

// buildAPI is newAPI with a page cache, returning the fakes behind the
// non-entry services.
func buildAPI(t *testing.T, cache cacher.Storer, adminMW []web.Middleware) (http.Handler, *fakes) {
	t.Helper()
	reg := content.NewRegistry()
	if err := reg.RegisterKind(content.FieldKindDef{Name: "map/location", Validate: func(_ content.FieldDef, v json.RawMessage) (json.RawMessage, error) { return v, nil }}); err != nil {
		t.Fatal(err)
	}
	for _, ct := range []content.ContentType{
		{Slug: "article", Singular: "Article", Plural: "Articles", Routable: true},
		landing,
		settings,
	} {
		if err := reg.Register(ct); err != nil {
			t.Fatal(err)
		}
	}
	if err := reg.RegisterBlock(hero); err != nil {
		t.Fatal(err)
	}
	if err := reg.Check(); err != nil {
		t.Fatal(err)
	}
	store := &memEntries{byID: map[string]content.Entry{}, terms: map[string][]string{}}
	svc := entrysvc.NewService(store, reg, sdk.NewIDGenerator(sdk.UUIDv7()), nil)
	svc.SetWorkingCopy(&memDrafts{store: store, byEntry: map[string]content.Draft{}}, &memRevisions{store: store})
	f := newFakes()
	h := web.NewWebHandler()
	Mount(h, Deps{Registry: reg, Entries: svc, Terms: f, Menus: f, Media: f, Inquiries: f, PageCache: cache, PublicRoutes: true}, adminMW)
	return h, f
}

// call sends a same-origin JSON request and decodes the response into out.
func call(t *testing.T, h http.Handler, method, path, body string, out any) int {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	if method != http.MethodGet {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if out != nil && rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatalf("%s %s: decode %q: %v", method, path, rec.Body.String(), err)
		}
	}
	return rec.Code
}

func TestGuard(t *testing.T) {
	deny := func(http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) })
	}
	for _, tc := range []struct {
		name    string
		method  string
		site    string
		ctype   string
		body    string
		gate    bool
		want    int
		wantErr string
	}{
		{"cross-site POST refused before the gate", "POST", "cross-site", "application/json", `{}`, true, http.StatusForbidden, "cross-origin"},
		{"form POST refused", "POST", "same-origin", "application/x-www-form-urlencoded", `{}`, false, http.StatusUnsupportedMediaType, "application/json"},
		{"empty form POST refused", "POST", "same-origin", "application/x-www-form-urlencoded", "", false, http.StatusUnsupportedMediaType, "application/json"},
		{"text/plain body refused", "POST", "same-origin", "text/plain", `{}`, false, http.StatusUnsupportedMediaType, "application/json"},
		{"untyped POST with a body still needs JSON", "POST", "same-origin", "", `{}`, false, http.StatusUnsupportedMediaType, "application/json"},
		{"bodiless untyped DELETE reaches the gate", "DELETE", "same-origin", "", "", true, http.StatusUnauthorized, ""},
		{"bodiless untyped cross-site DELETE refused", "DELETE", "cross-site", "", "", true, http.StatusForbidden, "cross-origin"},
		{"same-origin JSON reaches the gate", "POST", "same-origin", "application/json; charset=utf-8", `{}`, true, http.StatusUnauthorized, ""},
		{"cross-site GET is a safe read", "GET", "cross-site", "", "", false, http.StatusOK, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mw []web.Middleware
			if tc.gate {
				mw = []web.Middleware{deny}
			}
			h := newAPI(t, mw...)
			path := Prefix + "/schema"
			switch tc.method {
			case "POST":
				path = Prefix + "/entries"
			case "DELETE":
				path = Prefix + "/entries/missing"
			}
			var body io.Reader // nil: a bodiless request, as the server builds one
			if tc.body != "" {
				body = strings.NewReader(tc.body)
			}
			req := httptest.NewRequest(tc.method, path, body)
			req.Header.Set("Sec-Fetch-Site", tc.site)
			if tc.ctype != "" {
				req.Header.Set("Content-Type", tc.ctype)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d (%s)", rec.Code, tc.want, rec.Body.String())
			}
			if tc.wantErr != "" {
				if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
					t.Errorf("refusal content type = %q, want JSON", ct)
				}
				if !strings.Contains(rec.Body.String(), tc.wantErr) {
					t.Errorf("body = %q, want it to mention %q", rec.Body.String(), tc.wantErr)
				}
			}
		})
	}
}

func TestGuardEmptyContentTypeHeaderIsRefused(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, Prefix+"/entries", nil)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header["Content-Type"] = []string{""}
	rec := httptest.NewRecorder()
	newAPI(t).ServeHTTP(rec, req)
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("status = %d, want 415 (%s)", rec.Code, rec.Body.String())
	}
}

// TestGuardOverARealServer runs requests through net/http's server, which is
// what sets a request's Body and ContentLength; httptest.NewRequest does not.
func TestGuardOverARealServer(t *testing.T) {
	h := newAPI(t)
	var e entryJSON
	if code := call(t, h, "POST", Prefix+"/entries", `{"type":"landing","title":"Spring"}`, &e); code != http.StatusCreated {
		t.Fatalf("create = %d", code)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	post := func(path string, body io.Reader) *http.Response {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, srv.URL+path, body)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		res, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { res.Body.Close() })
		return res
	}

	// A reader of unknown length goes out chunked, with no Content-Type.
	chunked := struct{ io.Reader }{strings.NewReader(`{"type":"landing","title":"x"}`)}
	if res := post(Prefix+"/entries", chunked); res.StatusCode != http.StatusUnsupportedMediaType {
		t.Errorf("chunked untyped POST = %d, want 415", res.StatusCode)
	}

	// A bodiless, untyped publish passes the guard and publishes.
	res := post(Prefix+"/entries/"+e.ID+"/publish", nil)
	var p entryJSON
	if err := json.NewDecoder(res.Body).Decode(&p); err != nil || res.StatusCode != http.StatusOK || p.Status != string(content.StatusPublished) {
		t.Fatalf("bodiless publish = %d %+v (%v)", res.StatusCode, p, err)
	}
}

func TestSchemaCapabilities(t *testing.T) {
	reg := content.NewRegistry()
	plain := entrysvc.NewService(&memEntries{byID: map[string]content.Entry{}, terms: map[string][]string{}}, reg, sdk.IDGenerator{}, nil)
	themed := web.NewWebHandler()
	f := newFakes()
	Mount(themed, Deps{Registry: reg, Entries: plain, Terms: f, Menus: f, Media: f, Inquiries: f, PreviewPath: "/admin/preview", MaxUploadBytes: 1 << 20}, nil)
	for _, tc := range []struct {
		name string
		h    http.Handler
		want string
	}{
		{"working copy, no theme, default upload cap", newAPI(t), `{"working_copy":true,"preview":false,"upload":{"max_bytes":33554432,"allowed_types":["image/png"]}}`},
		{"theme, no working copy, host upload cap", themed, `{"working_copy":false,"preview":true,"preview_path":"/admin/preview","upload":{"max_bytes":1048576,"allowed_types":["image/png"]}}`},
	} {
		var out struct {
			Capabilities json.RawMessage `json:"capabilities"`
		}
		if code := call(t, tc.h, "GET", Prefix+"/schema", "", &out); code != http.StatusOK {
			t.Fatalf("%s: status = %d", tc.name, code)
		}
		if string(out.Capabilities) != tc.want {
			t.Errorf("%s: capabilities = %s, want %s", tc.name, out.Capabilities, tc.want)
		}
	}
}

func TestSchema(t *testing.T) {
	var s schemaJSON
	if code := call(t, newAPI(t), "GET", Prefix+"/schema", "", &s); code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	if s.Contract != ContractVersion {
		t.Errorf("contract = %q", s.Contract)
	}
	var slugs []string
	for _, ty := range s.Types {
		slugs = append(slugs, ty.Slug)
	}
	if !slices.Equal(slugs, []string{"article", "landing", "settings"}) {
		t.Errorf("types = %v", slugs)
	}
	if len(s.Blocks) != 1 || s.Blocks[0].Type != "hero" || len(s.Blocks[0].Fields) != 1 || !s.Blocks[0].Fields[0].Required {
		t.Errorf("blocks = %+v", s.Blocks)
	}
	last := s.Kinds[len(s.Kinds)-1]
	if len(s.Kinds) != len(coreKinds)+1 || last != (kindJSON{Name: "map/location", Plugin: true}) {
		t.Errorf("kinds = %+v", s.Kinds)
	}
	for _, k := range coreKinds {
		if !k.Valid() {
			t.Errorf("core kind %q is not Valid", k)
		}
	}
	for _, ty := range s.Types {
		if !slices.Equal(ty.Orders, entryOrders) {
			t.Errorf("type %s orders = %+v", ty.Slug, ty.Orders)
		}
	}
}

// TestEntryOrders: every advertised order is one GET entries accepts, and the
// first is the server's default.
func TestEntryOrders(t *testing.T) {
	for i, o := range entryOrders {
		got, err := list.ParseOrder(content.OrderFields, o.Value, list.Order{})
		if err != nil || o.Label == "" {
			t.Errorf("order %q (%q): %v", o.Value, o.Label, err)
		}
		if i == 0 && got != content.DefaultOrder {
			t.Errorf("first order %q = %+v, want the default %+v", o.Value, got, content.DefaultOrder)
		}
	}
	for field := range content.OrderFields {
		if !slices.ContainsFunc(entryOrders, func(o orderJSON) bool { f, _, _ := strings.Cut(o.Value, ":"); return f == field }) {
			t.Errorf("order field %q is in no advertised order", field)
		}
	}
}

// urlAPI mounts the admin API over landing (/landings/{slug}), a root
// type, a hierarchical page with no prefix and the settings singleton.
func urlAPI(t *testing.T, publicRoutes bool) http.Handler {
	t.Helper()
	reg := content.NewRegistry()
	if err := reg.RegisterKind(content.FieldKindDef{Name: "map/location", Validate: func(_ content.FieldDef, v json.RawMessage) (json.RawMessage, error) { return v, nil }}); err != nil {
		t.Fatal(err)
	}
	if err := reg.RegisterBlock(hero); err != nil {
		t.Fatal(err)
	}
	for _, ct := range []content.ContentType{
		landing,
		{Slug: "post", Singular: "Post", Plural: "Posts", Routable: true, RoutePrefix: content.RootPrefix},
		{Slug: "page", Singular: "Page", Plural: "Pages", Routable: true, Hierarchical: true},
		settings,
	} {
		if err := reg.Register(ct); err != nil {
			t.Fatal(err)
		}
	}
	if err := reg.Check(); err != nil {
		t.Fatal(err)
	}
	store := &memEntries{byID: map[string]content.Entry{}, terms: map[string][]string{}}
	svc := entrysvc.NewService(store, reg, sdk.NewIDGenerator(sdk.UUIDv7()), nil)
	svc.SetWorkingCopy(&memDrafts{store: store, byEntry: map[string]content.Draft{}}, &memRevisions{store: store})
	f := newFakes()
	h := web.NewWebHandler()
	Mount(h, Deps{Registry: reg, Entries: svc, Terms: f, Menus: f, Media: f, Inquiries: f, PublicRoutes: publicRoutes}, nil)
	return h
}

// TestEntryURL: url is the public path at the live slug on an entry and a
// list row, kept while a draft renames it, at the root for a root type and a
// hierarchical type with no prefix, and absent for a type with no route or
// when no public routes are mounted.
func TestEntryURL(t *testing.T) {
	h := urlAPI(t, true)
	var e entryJSON
	if code := call(t, h, "POST", Prefix+"/entries", `{"type":"landing","title":"Spring Drive"}`, &e); code != http.StatusCreated {
		t.Fatalf("create status = %d", code)
	}
	if e.URL != "/landings/spring-drive" {
		t.Errorf("created url = %q", e.URL)
	}
	if code := call(t, h, "PUT", Prefix+"/entries/"+e.ID+"/draft", `{"title":"Spring Drive","slug":"autumn-drive"}`, nil); code != http.StatusOK {
		t.Fatalf("draft status = %d", code)
	}
	var got entryJSON
	if code := call(t, h, "GET", Prefix+"/entries/"+e.ID, "", &got); code != http.StatusOK || got.URL != "/landings/spring-drive" || !got.HasDraft {
		t.Errorf("with a renaming draft = %d url %q has_draft %v", code, got.URL, got.HasDraft)
	}
	var page struct {
		Items []entrySummaryJSON `json:"items"`
	}
	if code := call(t, h, "GET", Prefix+"/entries?type=landing", "", &page); code != http.StatusOK || len(page.Items) != 1 || page.Items[0].URL != "/landings/spring-drive" {
		t.Errorf("list = %d %+v", code, page.Items)
	}
	for _, tc := range []struct{ typ, title, want string }{
		{"post", "Root Post", "/root-post"},
		{"page", "About Us", "/about-us"},
	} {
		var r entryJSON
		if code := call(t, h, "POST", Prefix+"/entries", `{"type":"`+tc.typ+`","title":"`+tc.title+`"}`, &r); code != http.StatusCreated || r.URL != tc.want {
			t.Errorf("%s: create = %d url %q, want %q", tc.typ, code, r.URL, tc.want)
		}
	}
	var single map[string]json.RawMessage
	if code := call(t, h, "PUT", Prefix+"/singletons/settings", `{"fields":{"tagline":"x"}}`, &single); code != http.StatusCreated {
		t.Fatalf("singleton status = %d", code)
	}
	if u, ok := single["url"]; ok {
		t.Errorf("singleton url = %s, want absent", u)
	}

	// No Theme and no Views: no public route serves an entry, so no url.
	bare := urlAPI(t, false)
	var raw map[string]json.RawMessage
	if code := call(t, bare, "POST", Prefix+"/entries", `{"type":"landing","title":"Spring Drive"}`, &raw); code != http.StatusCreated {
		t.Fatalf("bare create status = %d", code)
	}
	if u, ok := raw["url"]; ok {
		t.Errorf("url without public routes = %s, want absent", u)
	}
	var rows struct {
		Items []map[string]json.RawMessage `json:"items"`
	}
	if code := call(t, bare, "GET", Prefix+"/entries?type=landing", "", &rows); code != http.StatusOK || len(rows.Items) != 1 {
		t.Fatalf("bare list = %d %+v", code, rows.Items)
	}
	if u, ok := rows.Items[0]["url"]; ok {
		t.Errorf("list url without public routes = %s, want absent", u)
	}
}

func TestEntryRoundTrip(t *testing.T) {
	h := newAPI(t)
	doc := `{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Hello","marks":[{"type":"bold"}]}]}]}`
	create := `{"type":"landing","title":"Spring Drive","template":"default","body":` + doc + `,
		"fields":{"subtitle":"Give today","count":42,"featured":true,"intro":` + doc + `,
		"cta":{"href":"https://example.org/give","label":"Give"},
		"layout":[{"id":"b1","type":"hero","data":{"heading":"Welcome"}}],
		"pin":{"lat":1.5,"lng":2.5}},
		"term_ids":["t1","t2"]}`

	var e entryJSON
	if code := call(t, h, "POST", Prefix+"/entries", create, &e); code != http.StatusCreated {
		t.Fatalf("create status = %d (%+v)", code, e)
	}
	if e.ID == "" || e.Slug != "spring-drive" || e.Status != string(content.StatusDraft) {
		t.Errorf("created = %+v", e)
	}
	if string(e.Body) != doc {
		t.Errorf("body = %s", e.Body)
	}
	want := map[string]string{
		"subtitle": `"Give today"`, "count": `42`, "featured": `true`, "intro": doc,
		"cta":    `{"href":"https://example.org/give","label":"Give"}`,
		"layout": `[{"id":"b1","type":"hero","data":{"heading":"Welcome"}}]`,
		"pin":    `{"lat":1.5,"lng":2.5}`,
	}
	for k, v := range want {
		if got := string(e.Fields[k]); got != v {
			t.Errorf("field %s = %s, want %s", k, got, v)
		}
	}
	if !slices.Equal(e.TermIDs, []string{"t1", "t2"}) {
		t.Errorf("term_ids = %v", e.TermIDs)
	}

	// PUT replaces: omitted fields clear, terms replace.
	var u entryJSON
	if code := call(t, h, "PUT", Prefix+"/entries/"+e.ID, `{"title":"Spring Drive","template":"default","fields":{"count":7,"featured":false},"term_ids":[]}`, &u); code != http.StatusOK {
		t.Fatalf("update status = %d (%+v)", code, u)
	}
	if len(u.Fields) != 2 || string(u.Fields["count"]) != "7" || string(u.Fields["featured"]) != "false" || len(u.TermIDs) != 0 {
		t.Errorf("updated = fields %v terms %v", u.Fields, u.TermIDs)
	}
	if string(u.Body) != `{"type":"doc"}` {
		t.Errorf("cleared body = %s", u.Body)
	}

	var p entryJSON
	if code := call(t, h, "POST", Prefix+"/entries/"+e.ID+"/publish", "", &p); code != http.StatusOK || p.Status != string(content.StatusPublished) || p.PublishedAt == nil {
		t.Fatalf("publish = %d %+v", code, p)
	}

	var page struct {
		Items []entrySummaryJSON `json:"items"`
	}
	if code := call(t, h, "GET", Prefix+"/entries?type=landing&status=published", "", &page); code != http.StatusOK || len(page.Items) != 1 || page.Items[0].ID != e.ID {
		t.Fatalf("list = %d %+v", code, page)
	}
	if code := call(t, h, "GET", Prefix+"/entries?type=article", "", &page); code != http.StatusOK || len(page.Items) != 0 {
		t.Fatalf("other-type list = %d %+v", code, page)
	}

	if code := call(t, h, "POST", Prefix+"/entries/"+e.ID+"/unpublish", "", &p); code != http.StatusOK || p.Status != string(content.StatusDraft) {
		t.Fatalf("unpublish = %d %+v", code, p)
	}
	if code := call(t, h, "DELETE", Prefix+"/entries/"+e.ID, "", nil); code != http.StatusNoContent {
		t.Fatalf("delete status = %d", code)
	}
	if code := call(t, h, "GET", Prefix+"/entries/"+e.ID, "", nil); code != http.StatusNotFound {
		t.Fatalf("get after delete = %d", code)
	}
}

func TestEntrySlug(t *testing.T) {
	h := newAPI(t)
	var a, b entryJSON
	if code := call(t, h, "POST", Prefix+"/entries", `{"type":"landing","title":"Spring Drive","template":"default"}`, &a); code != http.StatusCreated {
		t.Fatalf("create = %d", code)
	}
	if code := call(t, h, "POST", Prefix+"/entries", `{"type":"landing","title":"Other","slug":"Taken Slug","template":"default"}`, &b); code != http.StatusCreated || b.Slug != "taken-slug" {
		t.Fatalf("create with slug = %d %q", code, b.Slug)
	}
	var e entryJSON
	if code := call(t, h, "PUT", Prefix+"/entries/"+a.ID, `{"title":"Spring Drive 2027","template":"default"}`, &e); code != http.StatusOK || e.Slug != "spring-drive" {
		t.Errorf("retitle: %d slug=%q, want the slug kept", code, e.Slug)
	}
	if code := call(t, h, "PUT", Prefix+"/entries/"+a.ID, `{"title":"Spring Drive 2027","slug":"spring-2027","template":"default"}`, &e); code != http.StatusOK || e.Slug != "spring-2027" {
		t.Errorf("explicit slug: %d slug=%q", code, e.Slug)
	}
	var out map[string]any
	if code := call(t, h, "PUT", Prefix+"/entries/"+a.ID, `{"title":"x","slug":"!!!","template":"default"}`, &out); code != http.StatusBadRequest {
		t.Errorf("unsluggable slug: %d, want 400 (%v)", code, out)
	}
	if code := call(t, h, "PUT", Prefix+"/entries/"+a.ID, `{"title":"x","slug":"taken-slug","template":"default"}`, &out); code != http.StatusBadRequest || !hasFieldCode(out, "slug", content.CodeSlugInUse) {
		t.Errorf("taken slug: %d, want 400 with slug %s (%v)", code, content.CodeSlugInUse, out)
	}
}

func TestEntryUnicodeTitle(t *testing.T) {
	h := newAPI(t)
	var e entryJSON
	if code := call(t, h, "POST", Prefix+"/entries", `{"type":"landing","title":"العربية"}`, &e); code != http.StatusCreated || e.Title != "العربية" || e.Slug != "landing" {
		t.Fatalf("create: %d title=%q slug=%q", code, e.Title, e.Slug)
	}
	path := Prefix + "/entries/" + e.ID
	var edited entryJSON
	if code := call(t, h, "PUT", path, `{"title":"日本語"}`, &edited); code != http.StatusOK || edited.Title != "日本語" || edited.Slug != e.Slug {
		t.Fatalf("edit: %d title=%q slug=%q", code, edited.Title, edited.Slug)
	}
	var saved entryJSON
	if code := call(t, h, "GET", path, "", &saved); code != http.StatusOK || saved.Title != edited.Title || saved.Slug != e.Slug {
		t.Fatalf("reload: %d title=%q slug=%q", code, saved.Title, saved.Slug)
	}
}

// hasFieldCode reports whether an error body refuses field with code.
func hasFieldCode(body map[string]any, field, code string) bool {
	fields, _ := body["fields"].([]any)
	for _, f := range fields {
		m, _ := f.(map[string]any)
		if m["field"] == field && m["code"] == code {
			return true
		}
	}
	return false
}

func TestEntryRefusals(t *testing.T) {
	h := newAPI(t)
	var e entryJSON
	if code := call(t, h, "POST", Prefix+"/entries", `{"type":"landing","title":"Base","template":"default"}`, &e); code != http.StatusCreated {
		t.Fatalf("seed create = %d", code)
	}
	for _, tc := range []struct {
		name, method, path, body string
		want                     int
	}{
		{"unknown type", "POST", "/entries", `{"type":"nope","title":"x"}`, http.StatusBadRequest},
		{"unknown field", "POST", "/entries", `{"type":"landing","title":"x","fields":{"bogus":"1"}}`, http.StatusBadRequest},
		{"number as string", "POST", "/entries", `{"type":"landing","title":"x","fields":{"count":"42"}}`, http.StatusBadRequest},
		{"bool as string", "POST", "/entries", `{"type":"landing","title":"x","fields":{"featured":"yes"}}`, http.StatusBadRequest},
		{"body as a string", "POST", "/entries", `{"type":"landing","title":"x","body":"hello"}`, http.StatusBadRequest},
		{"unregistered block", "POST", "/entries", `{"type":"landing","title":"x","fields":{"layout":[{"id":"b1","type":"nope"}]}}`, http.StatusBadRequest},
		{"block missing a required field", "POST", "/entries", `{"type":"landing","title":"x","fields":{"layout":[{"id":"b1","type":"hero"}]}}`, http.StatusBadRequest},
		{"unsafe rich-text link", "POST", "/entries", `{"type":"landing","title":"x","body":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"x","marks":[{"type":"link","attrs":{"href":"javascript:alert(1)"}}]}]}]}}`, http.StatusBadRequest},
		{"not JSON", "POST", "/entries", `{`, http.StatusBadRequest},
		{"type change", "PUT", "/entries/" + e.ID, `{"type":"article","title":"x"}`, http.StatusBadRequest},
		{"update missing entry", "PUT", "/entries/missing", `{"title":"x"}`, http.StatusNotFound},
		{"list without type", "GET", "/entries", ``, http.StatusBadRequest},
		{"list bad status", "GET", "/entries?type=landing&status=gone", ``, http.StatusBadRequest},
		{"list bad limit", "GET", "/entries?type=landing&limit=-1", ``, http.StatusBadRequest},
		{"list bad order", "GET", "/entries?type=landing&order=nope", ``, http.StatusBadRequest},
	} {
		var out map[string]any
		if code := call(t, h, tc.method, Prefix+tc.path, tc.body, &out); code != tc.want {
			t.Errorf("%s: status = %d, want %d (%v)", tc.name, code, tc.want, out)
		}
	}
}

func TestEncodeValueKeepsUnparseableAsString(t *testing.T) {
	for _, tc := range []struct {
		v    content.Value
		want string
	}{
		{content.Value{Kind: content.KindNumber, Raw: "abc"}, `"abc"`},
		{content.Value{Kind: content.KindBool, Raw: "yes"}, `"yes"`},
		{content.Value{Kind: content.KindRichText, Raw: "legacy text"}, `{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"legacy text"}]}]}`},
		{content.Value{Kind: content.KindDate, Raw: "2026-12-15T00:00:00Z"}, `"2026-12-15T00:00:00Z"`},
	} {
		if got := string(encodeValue(tc.v)); got != tc.want {
			t.Errorf("encodeValue(%+v) = %s, want %s", tc.v, got, tc.want)
		}
	}
}

func TestValidationErrorsNameTheField(t *testing.T) {
	h := newAPI(t)
	for _, tc := range []struct {
		body, field, code, message string
	}{
		{`{"type":"landing","title":"x","fields":{"bogus":"1"}}`, "fields.bogus", sdk.CodeUnknownField, `is not a field of content type "landing"`},
		{`{"type":"landing","title":"x","fields":{"count":"42"}}`, "fields.count", sdk.CodeInvalidType, "must be a JSON number"},
		{`{"type":"landing","title":"x","fields":{"layout":[{"id":"b1","type":"hero"}]}}`, "fields.layout.b1.heading", sdk.CodeRequired, "is required"},
		{`{"type":"landing","title":""}`, "title", sdk.CodeRequired, "is required"},
	} {
		var out struct {
			Message string `json:"message"`
			Code    string `json:"code"`
			Fields  []struct {
				Field   string `json:"field"`
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"fields"`
		}
		if code := call(t, h, "POST", Prefix+"/entries", tc.body, &out); code != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400", tc.body, code)
		}
		if out.Code != "validation_failed" || len(out.Fields) != 1 {
			t.Fatalf("%s: body = %+v, want code validation_failed and one field", tc.body, out)
		}
		if f := out.Fields[0]; f.Field != tc.field || f.Code != tc.code || f.Message != tc.message {
			t.Errorf("%s: fields[0] = %+v, want {%s %s %q}", tc.body, f, tc.field, tc.code, tc.message)
		}
	}
}

func TestEntrySearch(t *testing.T) {
	h := newAPI(t)
	for _, title := range []string{"Spring Drive", "Food Bank Hours", "spring cleaning"} {
		if code := call(t, h, "POST", Prefix+"/entries", `{"type":"landing","template":"default","title":"`+title+`"}`, nil); code != http.StatusCreated {
			t.Fatalf("create %s = %d", title, code)
		}
	}
	var page struct {
		Items []entrySummaryJSON `json:"items"`
	}
	if code := call(t, h, "GET", Prefix+"/entries?type=landing&q=SPRING", "", &page); code != http.StatusOK || len(page.Items) != 2 {
		t.Fatalf("q=SPRING = %d %+v, want 2 items", code, page)
	}
}
