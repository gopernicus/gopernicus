package adminapi

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/media"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/menus"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/messaging"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/taxonomy"
	"github.com/gopernicus/gopernicus/pockets/cms/internal/logic/entrysvc"
	"github.com/gopernicus/gopernicus/pockets/cms/internal/logic/taxonomysvc"
	"github.com/gopernicus/gopernicus/sdk"
	"github.com/gopernicus/gopernicus/sdk/capabilities/cacher"
	"github.com/gopernicus/gopernicus/sdk/pkg/list"
	"github.com/gopernicus/gopernicus/sdk/pkg/web"
)

// pngBytes is the start of a PNG file: enough for content sniffing.
var pngBytes = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00")

// fakes implements the term, menu, media and inquiry services in memory.
type fakes struct {
	mu        sync.Mutex
	n         int
	terms     map[string]taxonomy.Term
	menus     map[string]menus.Menu
	items     map[string]menus.MenuItem
	assets    map[string]media.Asset
	uploaded  string // the content type the last Upload received
	listed    media.AssetQuery
	inquiries []messaging.Inquiry
}

func newFakes() *fakes {
	return &fakes{
		terms: map[string]taxonomy.Term{}, menus: map[string]menus.Menu{},
		items: map[string]menus.MenuItem{}, assets: map[string]media.Asset{},
		inquiries: []messaging.Inquiry{{ID: "q1", Name: "Ada", Email: "ada@example.org", Message: "Hello"}},
	}
}

func (f *fakes) id(prefix string) string { f.n++; return fmt.Sprintf("%s%d", prefix, f.n) }

func (f *fakes) CreateTerm(_ context.Context, kind taxonomy.Kind, in taxonomysvc.TermInput) (taxonomy.Term, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if in.Name == "" {
		return taxonomy.Term{}, fmt.Errorf("term name is required: %w", sdk.ErrInvalidInput)
	}
	slug := strings.ToLower(in.Name)
	if in.Slug != "" {
		slug = in.Slug
	}
	t := taxonomy.Term{ID: f.id("t"), Kind: kind, Name: in.Name, Slug: slug}
	f.terms[t.ID] = t
	return t, nil
}

func (f *fakes) GetTerm(_ context.Context, id string) (taxonomy.Term, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.terms[id]
	if !ok {
		return taxonomy.Term{}, sdk.ErrNotFound
	}
	return t, nil
}

func (f *fakes) ListTerms(_ context.Context, kind taxonomy.Kind) ([]taxonomy.Term, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []taxonomy.Term
	for _, t := range f.terms {
		if t.Kind == kind {
			out = append(out, t)
		}
	}
	return out, nil
}

func (f *fakes) EditTerm(_ context.Context, id string, in taxonomysvc.TermInput) (taxonomy.Term, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.terms[id]
	if !ok {
		return taxonomy.Term{}, sdk.ErrNotFound
	}
	t.Name = in.Name
	if in.Slug != "" {
		t.Slug = in.Slug
	}
	f.terms[id] = t
	return t, nil
}

func (f *fakes) DeleteTerm(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.terms[id]; !ok {
		return sdk.ErrNotFound
	}
	delete(f.terms, id)
	return nil
}

func (f *fakes) CreateMenu(_ context.Context, name string) (menus.Menu, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m := menus.Menu{ID: f.id("m"), Name: name, Slug: strings.ToLower(name)}
	f.menus[m.ID] = m
	return m, nil
}

func (f *fakes) GetMenu(_ context.Context, id string) (menus.Menu, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m, ok := f.menus[id]
	if !ok {
		return menus.Menu{}, sdk.ErrNotFound
	}
	return m, nil
}

func (f *fakes) ListMenus(context.Context) ([]menus.Menu, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []menus.Menu
	for _, m := range f.menus {
		out = append(out, m)
	}
	return out, nil
}

func (f *fakes) RenameMenu(_ context.Context, id, name string) (menus.Menu, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m, ok := f.menus[id]
	if !ok {
		return menus.Menu{}, sdk.ErrNotFound
	}
	if strings.TrimSpace(name) == "" {
		return menus.Menu{}, fmt.Errorf("menu name is required: %w", sdk.ErrInvalidInput)
	}
	m.Name = name
	f.menus[id] = m
	return m, nil
}

func (f *fakes) DeleteMenu(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.menus[id]; !ok {
		return sdk.ErrNotFound
	}
	delete(f.menus, id)
	return nil
}

func (f *fakes) Items(_ context.Context, menuID string) ([]menus.MenuItem, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []menus.MenuItem
	for _, it := range f.items {
		if it.MenuID == menuID {
			out = append(out, it)
		}
	}
	return out, nil
}

func (f *fakes) AddMenuItem(_ context.Context, menuID, label, url, parentID string, position int) (menus.MenuItem, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.menus[menuID]; !ok {
		return menus.MenuItem{}, sdk.ErrNotFound
	}
	it := menus.MenuItem{ID: f.id("i"), MenuID: menuID, Label: label, URL: url, ParentID: parentID, Position: position}
	f.items[it.ID] = it
	return it, nil
}

func (f *fakes) GetMenuItem(_ context.Context, id string) (menus.MenuItem, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	it, ok := f.items[id]
	if !ok {
		return menus.MenuItem{}, sdk.ErrNotFound
	}
	return it, nil
}

func (f *fakes) EditMenuItem(_ context.Context, id, label, url, parentID string, position int) (menus.MenuItem, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	it, ok := f.items[id]
	if !ok {
		return menus.MenuItem{}, sdk.ErrNotFound
	}
	it.Label, it.URL, it.ParentID, it.Position = label, url, parentID, position
	f.items[id] = it
	return it, nil
}

func (f *fakes) RemoveMenuItem(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.items[id]; !ok {
		return sdk.ErrNotFound
	}
	delete(f.items, id)
	return nil
}

func (f *fakes) Upload(_ context.Context, filename, contentType string, size int64, r io.Reader) (media.Asset, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return media.Asset{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.uploaded = contentType
	if contentType != "image/png" {
		return media.Asset{}, fmt.Errorf("media type %q is not allowed: %w", contentType, sdk.ErrInvalidInput)
	}
	a := media.Asset{ID: f.id("a"), Filename: filename, ContentType: contentType, Size: int64(len(data)), CreatedAt: time.Now()}
	f.assets[a.ID] = a
	return a, nil
}

func (f *fakes) GetAsset(_ context.Context, id string) (media.Asset, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	a, ok := f.assets[id]
	if !ok {
		return media.Asset{}, sdk.ErrNotFound
	}
	return a, nil
}

// ListAssets records q and answers every asset whose filename matches q's
// search; a limit below the count answers the first limit with a cursor.
func (f *fakes) ListAssets(_ context.Context, q media.AssetQuery) (list.Page[media.Asset], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.listed = q
	var out []media.Asset
	for _, a := range f.assets {
		if list.MatchesSearch(a.Filename, q.Search) {
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	if q.Limit > 0 && len(out) > q.Limit {
		return list.Page[media.Asset]{Items: out[:q.Limit], NextCursor: "next", HasMore: true}, nil
	}
	return list.Items(out), nil
}

func (f *fakes) AllowedMediaTypes() []string { return []string{"image/png"} }

func (f *fakes) UpdateAlt(_ context.Context, id, alt string) (media.Asset, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	a, ok := f.assets[id]
	if !ok {
		return media.Asset{}, sdk.ErrNotFound
	}
	a.Alt = alt
	f.assets[id] = a
	return a, nil
}

func (f *fakes) DeleteAsset(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.assets[id]; !ok {
		return sdk.ErrNotFound
	}
	delete(f.assets, id)
	return nil
}

func (f *fakes) ListInquiries(context.Context) ([]messaging.Inquiry, error) {
	return f.inquiries, nil
}

// upload posts a multipart upload of data, declaring clientType for the part.
func upload(t *testing.T, h http.Handler, filename, clientType string, data []byte) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	hdr := make(map[string][]string)
	hdr["Content-Disposition"] = []string{fmt.Sprintf(`form-data; name="file"; filename=%q`, filename)}
	hdr["Content-Type"] = []string{clientType}
	part, err := mw.CreatePart(hdr)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write(data)
	_ = mw.Close()
	req := httptest.NewRequest("POST", Prefix+"/media", &body)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestSingletons(t *testing.T) {
	h := newAPI(t)
	if code := call(t, h, "GET", Prefix+"/singletons/settings", "", nil); code != http.StatusNotFound {
		t.Fatalf("GET before first save = %d, want 404", code)
	}
	var first, got entryJSON
	if code := call(t, h, "PUT", Prefix+"/singletons/settings", `{"status":"published","fields":{"tagline":"Neighbours first"}}`, &first); code != http.StatusCreated {
		t.Fatalf("first PUT = %d (%+v)", code, first)
	}
	if first.Title != "Settings" || first.Slug != "settings" || first.Status != "published" || string(first.Fields["tagline"]) != `"Neighbours first"` {
		t.Errorf("first = %+v", first)
	}
	for _, path := range []string{"/singletons/article", "/singletons/nope"} {
		if code := call(t, h, "PUT", Prefix+path, `{}`, nil); code != http.StatusNotFound {
			t.Errorf("PUT %s = %d, want 404", path, code)
		}
	}
	if code := call(t, h, "PUT", Prefix+"/singletons/settings", `{"type":"article"}`, nil); code != http.StatusBadRequest {
		t.Errorf("PUT with a mismatched type = %d, want 400", code)
	}

	// With a working copy the PUT is create-only: a live edit carries no
	// draft token, so the next draft publish would overwrite it.
	var refusal web.Error
	if code := call(t, h, "PUT", Prefix+"/singletons/settings", `{"fields":{"tagline":"Everyone eats"}}`, &refusal); code != http.StatusConflict || refusal.Code != "already_exists" {
		t.Fatalf("second PUT with a working copy = %d %+v, want 409 already_exists", code, refusal)
	}
	if code := call(t, h, "GET", Prefix+"/singletons/settings", "", &got); code != http.StatusOK || string(got.Fields["tagline"]) != `"Neighbours first"` {
		t.Fatalf("refused PUT changed the entry: %d %+v", code, got)
	}
	// The body is checked first: a bad one is 400, not the 409.
	if code := call(t, h, "PUT", Prefix+"/singletons/settings", `{"fields":{"nope":"x"}}`, nil); code != http.StatusBadRequest {
		t.Errorf("bad body to the existing singleton = %d, want 400", code)
	}
	var d draftJSON
	if code := call(t, h, "PUT", Prefix+"/entries/"+first.ID+"/draft", `{"title":"Settings","fields":{"tagline":"Everyone eats"}}`, &d); code != http.StatusOK {
		t.Fatalf("PUT draft = %d", code)
	}
	if code := call(t, h, "POST", Prefix+"/entries/"+first.ID+"/publish", token(d.UpdatedAt), &got); code != http.StatusOK || string(got.Fields["tagline"]) != `"Everyone eats"` || got.Title != "Settings" {
		t.Fatalf("publish draft = %d %+v", code, got)
	}

	if code := call(t, h, "POST", Prefix+"/entries/"+first.ID+"/unpublish", "", &refusal); code != http.StatusBadRequest || refusal.Code != "bad_request" {
		t.Errorf("unpublish a singleton = %d %+v, want 400", code, refusal)
	}
	if call(t, h, "GET", Prefix+"/singletons/settings", "", &got); got.Status != "published" {
		t.Errorf("refused unpublish changed the status to %q", got.Status)
	}
}

// unseenSingleton is an entry store whose slug lookups miss, so two first
// PUTs both reach Create, as two racing tabs do: the store's unique slug (the
// idx_entries_slug index on the real stores) refuses the loser.
type unseenSingleton struct{ *memEntries }

func (unseenSingleton) GetBySlug(context.Context, string) (content.Entry, error) {
	return content.Entry{}, sdk.ErrNotFound
}

// TestSingletonFirstPutRace: the loser of two concurrent first PUTs answers
// 409 already_exists, the code the settings screen reads as "created
// elsewhere".
func TestSingletonFirstPutRace(t *testing.T) {
	reg := content.NewRegistry()
	if err := reg.Register(settings); err != nil {
		t.Fatal(err)
	}
	store := unseenSingleton{&memEntries{byID: map[string]content.Entry{}, terms: map[string][]string{}}}
	svc := entrysvc.NewService(store, reg, sdk.NewIDGenerator(sdk.UUIDv7()), nil)
	f := newFakes()
	h := web.NewWebHandler()
	Mount(h, Deps{Registry: reg, Entries: svc, Terms: f, Menus: f, Media: f, Inquiries: f}, nil)
	if code := call(t, h, "PUT", Prefix+"/singletons/settings", `{"status":"published"}`, nil); code != http.StatusCreated {
		t.Fatalf("winner = %d, want 201", code)
	}
	var lost web.Error
	if code := call(t, h, "PUT", Prefix+"/singletons/settings", `{"status":"published"}`, &lost); code != http.StatusConflict || lost.Code != "already_exists" {
		t.Errorf("loser = %d %+v, want 409 already_exists", code, lost)
	}
}

// TestSingletonsWithoutAWorkingCopy: with no drafts wired, a PUT on the
// existing singleton is the plain live save.
func TestSingletonsWithoutAWorkingCopy(t *testing.T) {
	reg := content.NewRegistry()
	if err := reg.Register(settings); err != nil {
		t.Fatal(err)
	}
	store := &memEntries{byID: map[string]content.Entry{}, terms: map[string][]string{}}
	svc := entrysvc.NewService(store, reg, sdk.NewIDGenerator(sdk.UUIDv7()), nil)
	f := newFakes()
	h := web.NewWebHandler()
	Mount(h, Deps{Registry: reg, Entries: svc, Terms: f, Menus: f, Media: f, Inquiries: f}, nil)

	var first, second, got entryJSON
	if code := call(t, h, "PUT", Prefix+"/singletons/settings", `{"status":"published","fields":{"tagline":"Neighbours first"}}`, &first); code != http.StatusCreated {
		t.Fatalf("first PUT = %d (%+v)", code, first)
	}
	if code := call(t, h, "PUT", Prefix+"/singletons/settings", `{"status":"published","fields":{"tagline":"Everyone eats"}}`, &second); code != http.StatusOK || second.ID != first.ID {
		t.Fatalf("second PUT = %d id %q, want 200 on the same entry %q", code, second.ID, first.ID)
	}
	if code := call(t, h, "GET", Prefix+"/singletons/settings", "", &got); code != http.StatusOK || string(got.Fields["tagline"]) != `"Everyone eats"` {
		t.Fatalf("GET = %d %+v", code, got)
	}
	if code := call(t, h, "POST", Prefix+"/entries/"+first.ID+"/unpublish", "", nil); code != http.StatusBadRequest {
		t.Errorf("unpublish a singleton = %d, want 400", code)
	}
}

func TestTerms(t *testing.T) {
	h := newAPI(t)
	var page itemsJSON[termJSON]
	if code := call(t, h, "GET", Prefix+"/terms", "", &page); code != http.StatusOK || page.Items == nil || len(page.Items) != 0 {
		t.Fatalf("empty list = %d %+v (want [] not null)", code, page)
	}
	// Every term is a tag: a kind in the body is not read.
	var term termJSON
	if code := call(t, h, "POST", Prefix+"/terms", `{"kind":"category","name":"News"}`, &term); code != http.StatusCreated || term.Kind != "tag" {
		t.Fatalf("create = %d %+v", code, term)
	}
	if code := call(t, h, "GET", Prefix+"/terms", "", &page); code != http.StatusOK || len(page.Items) != 1 {
		t.Fatalf("list = %d %+v", code, page)
	}
	if code := call(t, h, "PUT", Prefix+"/terms/"+term.ID, `{"name":"Updates"}`, &term); code != http.StatusOK || term.Name != "Updates" || term.Slug != "news" {
		t.Fatalf("update = %d %+v (a rename keeps the slug)", code, term)
	}
	if code := call(t, h, "PUT", Prefix+"/terms/"+term.ID, `{"name":"Updates","slug":"updates"}`, &term); code != http.StatusOK || term.Slug != "updates" {
		t.Fatalf("update with slug = %d %+v", code, term)
	}
	var e struct{ Message string }
	if code := call(t, h, "POST", Prefix+"/terms", `{"name":""}`, &e); code != http.StatusBadRequest || e.Message != "term name is required" {
		t.Errorf("blank name = %d %q", code, e.Message)
	}
	if code := call(t, h, "DELETE", Prefix+"/terms/"+term.ID, "", nil); code != http.StatusNoContent {
		t.Fatalf("delete = %d", code)
	}
	if code := call(t, h, "GET", Prefix+"/terms/"+term.ID, "", nil); code != http.StatusNotFound {
		t.Fatalf("get after delete = %d", code)
	}
}

func TestMenus(t *testing.T) {
	h := newAPI(t)
	var m menuJSON
	if code := call(t, h, "POST", Prefix+"/menus", `{"name":"Main"}`, &m); code != http.StatusCreated {
		t.Fatalf("create = %d", code)
	}
	var got menuDetailJSON
	if code := call(t, h, "GET", Prefix+"/menus/"+m.ID, "", &got); code != http.StatusOK || got.Items == nil || len(got.Items) != 0 {
		t.Fatalf("empty menu = %d %+v (want items [])", code, got)
	}
	var it menuItemJSON
	if code := call(t, h, "POST", Prefix+"/menus/"+m.ID+"/items", `{"label":"About","url":"/about","position":1}`, &it); code != http.StatusCreated || it.MenuID != m.ID {
		t.Fatalf("add item = %d %+v", code, it)
	}
	if code := call(t, h, "PUT", Prefix+"/menu-items/"+it.ID, `{"label":"About us","url":"/about","position":2}`, &it); code != http.StatusOK || it.Label != "About us" || it.Position != 2 {
		t.Fatalf("update item = %d %+v", code, it)
	}
	if code := call(t, h, "GET", Prefix+"/menus/"+m.ID, "", &got); code != http.StatusOK || len(got.Items) != 1 || got.Items[0].Label != "About us" {
		t.Fatalf("menu with item = %d %+v", code, got)
	}
	var all itemsJSON[menuJSON]
	if code := call(t, h, "GET", Prefix+"/menus", "", &all); code != http.StatusOK || len(all.Items) != 1 || all.Items[0].ID != m.ID {
		t.Fatalf("list = %d %+v", code, all)
	}
	if code := call(t, h, "POST", Prefix+"/menus/missing/items", `{"label":"x","url":"/x"}`, nil); code != http.StatusNotFound {
		t.Errorf("item on a missing menu = %d, want 404", code)
	}
	if code := call(t, h, "DELETE", Prefix+"/menu-items/"+it.ID, "", nil); code != http.StatusNoContent {
		t.Fatalf("delete item = %d", code)
	}
	var renamed menuJSON
	if code := call(t, h, "PUT", Prefix+"/menus/"+m.ID, `{"name":"Main navigation"}`, &renamed); code != http.StatusOK || renamed.Name != "Main navigation" || renamed.Slug != m.Slug {
		t.Fatalf("rename = %d %+v", code, renamed)
	}
	if code := call(t, h, "PUT", Prefix+"/menus/"+m.ID, `{"name":" "}`, nil); code != http.StatusBadRequest {
		t.Errorf("blank rename = %d, want 400", code)
	}
	if code := call(t, h, "DELETE", Prefix+"/menus/"+m.ID, "", nil); code != http.StatusNoContent {
		t.Fatalf("delete menu = %d", code)
	}
	if code := call(t, h, "GET", Prefix+"/menus/"+m.ID, "", nil); code != http.StatusNotFound {
		t.Fatalf("get deleted menu = %d", code)
	}
}

func TestMedia(t *testing.T) {
	h, f := buildAPI(t, nil, nil)
	rec := upload(t, h, "logo.png", "text/plain", pngBytes)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload = %d %s", rec.Code, rec.Body.String())
	}
	if f.uploaded != "image/png" {
		t.Errorf("service got content type %q, want the sniffed image/png (not the client's text/plain)", f.uploaded)
	}
	var a assetJSON
	if code := call(t, h, "GET", Prefix+"/media/a1", "", &a); code != http.StatusOK || a.URL != "/media/a1/file" || a.Size != int64(len(pngBytes)) {
		t.Fatalf("get = %d %+v", code, a)
	}

	if rec := upload(t, h, "notes.txt", "image/png", []byte("plain words")); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "text/plain") {
		t.Errorf("disallowed upload = %d %s, want 400 naming the sniffed type", rec.Code, rec.Body.String())
	}
	if code := call(t, h, "POST", Prefix+"/media", `{}`, nil); code != http.StatusUnsupportedMediaType {
		t.Errorf("JSON upload = %d, want 415", code)
	}
	req := httptest.NewRequest("POST", Prefix+"/entries", strings.NewReader("--x--"))
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("Content-Type", "multipart/form-data; boundary=x")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusUnsupportedMediaType {
		t.Errorf("multipart to a JSON route = %d, want 415", rr.Code)
	}
	cross := httptest.NewRequest("POST", Prefix+"/media", strings.NewReader(""))
	cross.Header.Set("Sec-Fetch-Site", "cross-site")
	cross.Header.Set("Content-Type", "multipart/form-data; boundary=x")
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, cross)
	if rr.Code != http.StatusForbidden {
		t.Errorf("cross-site upload = %d, want 403", rr.Code)
	}

	if code := call(t, h, "PUT", Prefix+"/media/a1", `{"alt":"Our logo"}`, &a); code != http.StatusOK || a.Alt != "Our logo" {
		t.Fatalf("update alt = %d %+v", code, a)
	}
	if code := call(t, h, "PUT", Prefix+"/media/missing", `{"alt":"x"}`, nil); code != http.StatusNotFound {
		t.Errorf("update missing = %d, want 404", code)
	}

	var page itemsJSON[assetJSON]
	if code := call(t, h, "GET", Prefix+"/media", "", &page); code != http.StatusOK || len(page.Items) != 1 {
		t.Fatalf("list = %d %+v", code, page)
	}
	if rec := upload(t, h, "banner.png", "image/png", pngBytes); rec.Code != http.StatusCreated {
		t.Fatalf("second upload = %d", rec.Code)
	}
	var paged struct {
		Items      []assetJSON `json:"items"`
		NextCursor string      `json:"next_cursor"`
		HasMore    bool        `json:"has_more"`
	}
	if code := call(t, h, "GET", Prefix+"/media?limit=1&cursor=c1&q=PNG", "", &paged); code != http.StatusOK || len(paged.Items) != 1 || !paged.HasMore || paged.NextCursor != "next" {
		t.Fatalf("paged list = %d %+v", code, paged)
	}
	if f.listed.Limit != 1 || f.listed.Cursor != "c1" || f.listed.Search != "PNG" || f.listed.Order != (list.Order{}) {
		t.Errorf("list query = %+v, want limit 1, cursor c1, search PNG and the default order", f.listed)
	}
	if code := call(t, h, "GET", Prefix+"/media?limit=-1", "", nil); code != http.StatusBadRequest {
		t.Errorf("negative limit = %d, want 400", code)
	}
	if code := call(t, h, "DELETE", Prefix+"/media/a2", "", nil); code != http.StatusNoContent {
		t.Fatalf("delete second = %d", code)
	}
	if code := call(t, h, "DELETE", Prefix+"/media/a1", "", nil); code != http.StatusNoContent {
		t.Fatalf("delete = %d", code)
	}
}

func TestInquiries(t *testing.T) {
	var page itemsJSON[inquiryJSON]
	if code := call(t, newAPI(t), "GET", Prefix+"/inquiries", "", &page); code != http.StatusOK || len(page.Items) != 1 || page.Items[0].Email != "ada@example.org" {
		t.Fatalf("list = %d %+v", code, page)
	}
}

func TestPurgeOnSuccessfulWrite(t *testing.T) {
	ctx := context.Background()
	cache := cacher.NewMemory()
	h, _ := buildAPI(t, cache, nil)
	seed := func() {
		t.Helper()
		for _, k := range []string{"page:v2:home", "app:data"} {
			if err := cache.Set(ctx, k, []byte("x"), time.Hour); err != nil {
				t.Fatal(err)
			}
		}
	}
	present := func(k string) bool {
		_, ok, _ := cache.Get(ctx, k)
		return ok
	}

	seed()
	call(t, h, "GET", Prefix+"/schema", "", nil)
	if !present("page:v2:home") {
		t.Error("a read purged the page cache")
	}
	call(t, h, "POST", Prefix+"/terms", `{"kind":"tag","name":""}`, nil)
	if !present("page:v2:home") {
		t.Error("a refused write purged the page cache")
	}
	if code := call(t, h, "POST", Prefix+"/menus", `{"name":"Main"}`, nil); code != http.StatusCreated {
		t.Fatalf("create menu = %d", code)
	}
	if present("page:v2:home") {
		t.Error("a successful write left a cached page")
	}
	if !present("app:data") {
		t.Error("the purge deleted a key outside the page cache")
	}

	seed()
	if rec := upload(t, h, "logo.png", "image/png", pngBytes); rec.Code != http.StatusCreated {
		t.Fatalf("upload = %d", rec.Code)
	}
	if present("page:v2:home") {
		t.Error("a successful upload left a cached page")
	}
}

// noPrefixCache is a Storer without DeletePrefix.
type noPrefixCache struct{ cacher.Storer }

func TestNoPurgeWithoutPrefixDelete(t *testing.T) {
	if p := newPurger(noPrefixCache{cacher.NewMemory()}, nil); p != nil {
		t.Error("newPurger accepted a cache that cannot delete by prefix")
	}
	if p := newPurger(nil, nil); p != nil {
		t.Error("newPurger accepted a nil cache")
	}
}
