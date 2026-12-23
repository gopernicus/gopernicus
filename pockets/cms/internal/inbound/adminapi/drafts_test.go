package adminapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/pockets/cms/internal/logic/entrysvc"
	"github.com/gopernicus/gopernicus/sdk"
	"github.com/gopernicus/gopernicus/sdk/capabilities/cacher"
	"github.com/gopernicus/gopernicus/sdk/pkg/list"
	"github.com/gopernicus/gopernicus/sdk/pkg/web"
)

// memDrafts is an in-memory DraftRepository that checks its entry exists.
type memDrafts struct {
	mu      sync.Mutex
	store   *memEntries
	byEntry map[string]content.Draft
}

func (m *memDrafts) GetDraft(_ context.Context, id string) (content.Draft, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.byEntry[id]
	if !ok {
		return content.Draft{}, sdk.ErrNotFound
	}
	return d, nil
}
func (m *memDrafts) PutDraft(ctx context.Context, d content.Draft, expected time.Time) (content.Draft, error) {
	if _, err := m.store.Get(ctx, d.EntryID); err != nil {
		return content.Draft{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if current := m.byEntry[d.EntryID].UpdatedAt; !current.Equal(expected) {
		return content.Draft{}, &sdk.StaleError{CurrentUpdatedAt: current}
	}
	m.byEntry[d.EntryID] = d
	return d, nil
}
func (m *memDrafts) DeleteDraft(_ context.Context, id string, expected time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.byEntry[id]
	if !ok && expected.IsZero() {
		return sdk.ErrNotFound
	}
	if !d.UpdatedAt.Equal(expected) {
		return &sdk.StaleError{CurrentUpdatedAt: d.UpdatedAt}
	}
	delete(m.byEntry, id)
	return nil
}

func (m *memDrafts) GetDrafts(_ context.Context, ids []string) (map[string]content.Draft, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]content.Draft{}
	for _, id := range ids {
		if d, ok := m.byEntry[id]; ok {
			out[id] = d
		}
	}
	return out, nil
}

// ListDrafts lists the type's drafts newest first on one page; paging is the
// store's, proven by storetest.
func (m *memDrafts) ListDrafts(ctx context.Context, q content.DraftQuery) (list.Page[content.Draft], error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []content.Draft
	for id, d := range m.byEntry {
		if e, err := m.store.Get(ctx, id); err == nil && e.Type == q.Type {
			out = append(out, d)
		}
	}
	slices.SortFunc(out, func(a, b content.Draft) int {
		if c := b.UpdatedAt.Compare(a.UpdatedAt); c != 0 {
			return c
		}
		return strings.Compare(b.EntryID, a.EntryID)
	})
	return list.Items(out), nil
}

// memRevisions is an in-memory RevisionRepository.
type memRevisions struct {
	mu    sync.Mutex
	store *memEntries
	revs  []content.Revision
}

func (m *memRevisions) AppendRevision(_ context.Context, r content.Revision) (content.Revision, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.revs = append(m.revs, r)
	return r, nil
}
func (m *memRevisions) ListRevisions(context.Context, string, int) ([]content.Revision, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]content.Revision(nil), m.revs...), nil
}

func TestDraftLifecycle(t *testing.T) {
	h := newAPI(t)
	var e entryJSON
	if code := call(t, h, "POST", Prefix+"/entries", `{"type":"article","template":"default","title":"Live"}`, &e); code != http.StatusCreated {
		t.Fatalf("create = %d", code)
	}
	if code := call(t, h, "POST", Prefix+"/entries/"+e.ID+"/publish", "", &e); code != http.StatusOK || e.HasDraft {
		t.Fatalf("publish = %d has_draft %t", code, e.HasDraft)
	}
	draftURL := Prefix + "/entries/" + e.ID + "/draft"
	if code := call(t, h, "GET", draftURL, "", nil); code != http.StatusNotFound {
		t.Fatalf("GET draft before save = %d, want 404", code)
	}

	doc := `{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"draft words"}]}]}`
	var d draftJSON
	if code := call(t, h, "PUT", draftURL, `{"title":"Draft","body":`+doc+`,"term_ids":["t1"]}`, &d); code != http.StatusOK {
		t.Fatalf("PUT draft = %d", code)
	}
	if d.EntryID != e.ID || d.Title != "Draft" || d.Slug != "live" || !strings.Contains(string(d.Body), "draft words") || len(d.TermIDs) != 1 || d.UpdatedAt.IsZero() {
		t.Errorf("draft = %+v", d)
	}
	var live entryJSON
	call(t, h, "GET", Prefix+"/entries/"+e.ID, "", &live)
	if live.Title != "Live" || !live.HasDraft {
		t.Errorf("live entry after autosave = title %q has_draft %t; want Live, true", live.Title, live.HasDraft)
	}

	// Publishing without the token means "I saw no draft": stale, and the
	// draft stays.
	var stale web.Error
	if code := call(t, h, "POST", Prefix+"/entries/"+e.ID+"/publish", "", &stale); code != http.StatusConflict || stale.Code != "stale" {
		t.Fatalf("publish without the token = %d %+v, want 409 stale", code, stale)
	}
	if code := call(t, h, "POST", Prefix+"/entries/"+e.ID+"/publish", token(d.UpdatedAt), &live); code != http.StatusOK || live.Title != "Draft" || live.HasDraft {
		t.Fatalf("publish draft = %d %q has_draft %t", code, live.Title, live.HasDraft)
	}
	if code := call(t, h, "GET", draftURL, "", nil); code != http.StatusNotFound {
		t.Errorf("draft survived publish: %d", code)
	}

	call(t, h, "PUT", draftURL, `{"title":"Abandoned"}`, &d)
	if code := call(t, h, "DELETE", draftURL, "", nil); code != http.StatusConflict {
		t.Fatalf("DELETE draft without the token = %d, want 409", code)
	}
	if code := call(t, h, "DELETE", draftURL, token(d.UpdatedAt), nil); code != http.StatusNoContent {
		t.Fatalf("DELETE draft = %d", code)
	}
	if code := call(t, h, "DELETE", draftURL, "", nil); code != http.StatusNotFound {
		t.Errorf("DELETE absent draft = %d, want 404", code)
	}
	call(t, h, "GET", Prefix+"/entries/"+e.ID, "", &live)
	if live.Title != "Draft" {
		t.Errorf("discarding a draft changed the entry: %q", live.Title)
	}
}

func TestDraftRefusals(t *testing.T) {
	h := newAPI(t)
	var e entryJSON
	call(t, h, "POST", Prefix+"/entries", `{"type":"article","template":"default","title":"T"}`, &e)
	draftURL := Prefix + "/entries/" + e.ID + "/draft"
	for _, tc := range []struct {
		name, url, body string
		want            int
	}{
		{"missing entry", Prefix + "/entries/nope/draft", `{"title":"x"}`, http.StatusNotFound},
		{"type change", draftURL, `{"type":"landing","title":"x"}`, http.StatusBadRequest},
		{"unknown field", draftURL, `{"title":"x","fields":{"nope":"1"}}`, http.StatusBadRequest},
		{"bad body", draftURL, `{"title":"x","body":{"type":"nope"}}`, http.StatusBadRequest},
	} {
		if code := call(t, h, "PUT", tc.url, tc.body, nil); code != tc.want {
			t.Errorf("%s = %d, want %d", tc.name, code, tc.want)
		}
	}
	req := func(site string) int {
		r, _ := http.NewRequest("PUT", draftURL, strings.NewReader(`{"title":"x"}`))
		r.Header.Set("Sec-Fetch-Site", site)
		r.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec.Code
	}
	if code := req("cross-site"); code != http.StatusForbidden {
		t.Errorf("cross-site autosave = %d, want 403", code)
	}
}

// token is a conditional write's body for t.
func token(t time.Time) string {
	return `{"expected_updated_at":"` + t.UTC().Format(time.RFC3339Nano) + `"}`
}

// TestDraftStaleTokens: each draft write is conditional on the token the
// editor holds; a lost race answers 409 code "stale" with the current token
// and changes nothing.
func TestDraftStaleTokens(t *testing.T) {
	h := newAPI(t)
	var e entryJSON
	call(t, h, "POST", Prefix+"/entries", `{"type":"article","template":"default","title":"T"}`, &e)
	draftURL := Prefix + "/entries/" + e.ID + "/draft"
	put := func(body string, expected time.Time) (int, draftJSON, web.Error) {
		t.Helper()
		if !expected.IsZero() {
			body = strings.TrimSuffix(body, "}") + `,"expected_updated_at":"` + expected.UTC().Format(time.RFC3339Nano) + `"}`
		}
		req := httptest.NewRequest("PUT", draftURL, strings.NewReader(body))
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var d draftJSON
		var werr web.Error
		if rec.Code == http.StatusOK {
			_ = json.Unmarshal(rec.Body.Bytes(), &d)
		} else {
			_ = json.Unmarshal(rec.Body.Bytes(), &werr)
		}
		return rec.Code, d, werr
	}

	code, first, _ := put(`{"title":"tab A"}`, time.Time{})
	if code != http.StatusOK {
		t.Fatalf("first PUT = %d", code)
	}
	code, second, _ := put(`{"title":"tab A again"}`, first.UpdatedAt)
	if code != http.StatusOK || !second.UpdatedAt.After(first.UpdatedAt) {
		t.Fatalf("PUT with the token = %d, token %v after %v", code, second.UpdatedAt, first.UpdatedAt)
	}
	// Tab B still holds the first token; a tab that saw no draft holds zero.
	for name, expected := range map[string]time.Time{"old token": first.UpdatedAt, "no token": {}} {
		code, _, werr := put(`{"title":"tab B"}`, expected)
		if code != http.StatusConflict || werr.Code != "stale" {
			t.Fatalf("%s: PUT = %d %+v, want 409 stale", name, code, werr)
		}
		if current, err := time.Parse(time.RFC3339Nano, werr.CurrentUpdatedAt); err != nil || !current.Equal(second.UpdatedAt) {
			t.Errorf("%s: current_updated_at = %q, want %v", name, werr.CurrentUpdatedAt, second.UpdatedAt)
		}
	}
	var got draftJSON
	call(t, h, "GET", draftURL, "", &got)
	if got.Title != "tab A again" || !got.UpdatedAt.Equal(second.UpdatedAt) {
		t.Errorf("a stale write changed the draft: %+v", got)
	}

	var werr web.Error
	if code := call(t, h, "DELETE", draftURL, token(first.UpdatedAt), &werr); code != http.StatusConflict || werr.Code != "stale" {
		t.Errorf("DELETE with an old token = %d %+v, want 409 stale", code, werr)
	}
	if code := call(t, h, "POST", Prefix+"/entries/"+e.ID+"/publish", token(first.UpdatedAt), &werr); code != http.StatusConflict || werr.Code != "stale" {
		t.Errorf("publish with an old token = %d %+v, want 409 stale", code, werr)
	}
	for _, body := range []string{`{"expected_updated_at":"yesterday"}`, `{"expected_updated_at":1}`, `{"other":"x"}`, `[]`} {
		if code := call(t, h, "POST", Prefix+"/entries/"+e.ID+"/publish", body, nil); code != http.StatusBadRequest {
			t.Errorf("publish body %s = %d, want 400", body, code)
		}
	}
	if code, _, _ := put(`{"title":"x","expected_updated_at":"yesterday"}`, time.Time{}); code != http.StatusBadRequest {
		t.Errorf("PUT with a malformed token = %d, want 400", code)
	}
	if code := call(t, h, "DELETE", draftURL, `{"expected_updated_at":null}`, nil); code != http.StatusConflict {
		t.Errorf("DELETE with a null token over a draft = %d, want 409", code)
	}
	if code := call(t, h, "DELETE", draftURL, token(second.UpdatedAt), nil); code != http.StatusNoContent {
		t.Errorf("DELETE with the current token = %d, want 204", code)
	}
}

// TestAutosaveDoesNotPurge: a draft write leaves cached pages alone; the
// publish that applies it purges.
func TestAutosaveDoesNotPurge(t *testing.T) {
	ctx := context.Background()
	cache := cacher.NewMemory()
	h, _ := buildAPI(t, cache, nil)
	var e entryJSON
	call(t, h, "POST", Prefix+"/entries", `{"type":"article","template":"default","title":"T"}`, &e)
	if err := cache.Set(ctx, "page:v2:home", []byte("x"), time.Hour); err != nil {
		t.Fatal(err)
	}
	var d draftJSON
	if code := call(t, h, "PUT", Prefix+"/entries/"+e.ID+"/draft", `{"title":"autosaved"}`, &d); code != http.StatusOK {
		t.Fatalf("PUT draft = %d", code)
	}
	if _, ok, _ := cache.Get(ctx, "page:v2:home"); !ok {
		t.Error("autosave purged the page cache")
	}
	if code := call(t, h, "POST", Prefix+"/entries/"+e.ID+"/publish", token(d.UpdatedAt), nil); code != http.StatusOK {
		t.Fatalf("publish = %d", code)
	}
	if _, ok, _ := cache.Get(ctx, "page:v2:home"); ok {
		t.Error("publish left a cached page")
	}
}

// noWorkingCopy is an entry service with the working copy off; Mount only asks
// HasWorkingCopy, so the embedded nil interface is never called.
type noWorkingCopy struct{ entryService }

func (noWorkingCopy) HasWorkingCopy() bool { return false }

// TestDraftRoutesNeedAWorkingCopy: without one, the draft routes are absent.
func TestDraftRoutesNeedAWorkingCopy(t *testing.T) {
	h := web.NewWebHandler()
	reg := content.NewRegistry()
	_ = reg.Register(content.ContentType{Slug: "article", Singular: "Article", Plural: "Articles"})
	f := newFakes()
	Mount(h, Deps{Registry: reg, Entries: noWorkingCopy{}, Terms: f, Menus: f, Media: f, Inquiries: f}, nil)
	if code := call(t, h, "GET", Prefix+"/entries/x/draft", "", nil); code != http.StatusNotFound {
		t.Errorf("GET draft without a working copy = %d, want no route", code)
	}
}

// TestDraftTokenEdges: publishing with no token and no draft is the plain
// publish; a token for a draft that is gone is stale with the zero instant
// as the current token; an oversized token body answers 413.
func TestDraftTokenEdges(t *testing.T) {
	h := newAPI(t)
	var e entryJSON
	call(t, h, "POST", Prefix+"/entries", `{"type":"article","template":"default","title":"Edges"}`, &e)
	draftURL := Prefix + "/entries/" + e.ID + "/draft"

	if code := call(t, h, "POST", Prefix+"/entries/"+e.ID+"/publish", "", &e); code != http.StatusOK || e.Status != "published" {
		t.Fatalf("publish without a token or a draft = %d %q, want 200 published", code, e.Status)
	}
	var d draftJSON
	call(t, h, "PUT", draftURL, `{"title":"Edges 2"}`, &d)
	if code := call(t, h, "DELETE", draftURL, token(d.UpdatedAt), nil); code != http.StatusNoContent {
		t.Fatalf("DELETE = %d", code)
	}
	for _, tc := range []struct{ method, url, body string }{
		{"PUT", draftURL, `{"title":"late","expected_updated_at":"` + d.UpdatedAt.UTC().Format(time.RFC3339Nano) + `"}`},
		{"POST", Prefix + "/entries/" + e.ID + "/publish", token(d.UpdatedAt)},
		{"DELETE", draftURL, token(d.UpdatedAt)},
	} {
		var werr web.Error
		if code := call(t, h, tc.method, tc.url, tc.body, &werr); code != http.StatusConflict || werr.Code != "stale" {
			t.Errorf("%s with the token of a gone draft = %d %+v, want 409 stale", tc.method, code, werr)
			continue
		}
		if current, err := time.Parse(time.RFC3339Nano, werr.CurrentUpdatedAt); err != nil || !current.IsZero() {
			t.Errorf("%s: current_updated_at = %q, want the zero instant (no draft)", tc.method, werr.CurrentUpdatedAt)
		}
	}
	huge := `{"expected_updated_at":"` + strings.Repeat("x", web.DefaultBodyLimit) + `"}`
	if code := call(t, h, "POST", Prefix+"/entries/"+e.ID+"/publish", huge, nil); code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized publish body = %d, want 413", code)
	}
	if code := call(t, h, "DELETE", draftURL, huge, nil); code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized discard body = %d, want 413", code)
	}
	if code := call(t, h, "DELETE", Prefix+"/entries/missing/draft", token(d.UpdatedAt), nil); code != http.StatusNotFound {
		t.Errorf("discard for a missing entry = %d, want 404", code)
	}
}

// TestPendingChanges: list rows carry has_draft, and draft_title on a row with
// a draft; status=pending lists only drafted entries, newest draft first, and
// publishing takes an entry off it; q still matches the live title only.
func TestPendingChanges(t *testing.T) {
	h := newAPI(t)
	var published, fresh, plain entryJSON
	call(t, h, "POST", Prefix+"/entries", `{"type":"article","template":"default","title":"Live title"}`, &published)
	call(t, h, "POST", Prefix+"/entries/"+published.ID+"/publish", "", &published)
	call(t, h, "POST", Prefix+"/entries", `{"type":"article","template":"default","title":"Untitled"}`, &fresh)
	call(t, h, "POST", Prefix+"/entries", `{"type":"article","template":"default","title":"Plain"}`, &plain)
	var older, newer draftJSON
	if code := call(t, h, "PUT", Prefix+"/entries/"+published.ID+"/draft", `{"title":"Edited title"}`, &older); code != http.StatusOK {
		t.Fatalf("PUT draft = %d", code)
	}
	time.Sleep(2 * time.Millisecond)
	if code := call(t, h, "PUT", Prefix+"/entries/"+fresh.ID+"/draft", `{"title":"Working title"}`, &newer); code != http.StatusOK {
		t.Fatalf("PUT draft = %d", code)
	}

	type row struct {
		ID         string     `json:"id"`
		Title      string     `json:"title"`
		HasDraft   *bool      `json:"has_draft"`
		DraftTitle *string    `json:"draft_title"`
		DraftAt    *time.Time `json:"draft_updated_at"`
	}
	var page struct {
		Items []row `json:"items"`
	}
	if code := call(t, h, "GET", Prefix+"/entries?type=article", "", &page); code != http.StatusOK || len(page.Items) != 3 {
		t.Fatalf("list = %d %+v", code, page)
	}
	for _, r := range page.Items {
		switch r.ID {
		case published.ID:
			if r.Title != "Live title" || r.HasDraft == nil || !*r.HasDraft || r.DraftTitle == nil || *r.DraftTitle != "Edited title" || r.DraftAt == nil || !r.DraftAt.Equal(older.UpdatedAt) {
				t.Errorf("drafted row = %+v", r)
			}
		case plain.ID:
			if r.HasDraft == nil || *r.HasDraft || r.DraftTitle != nil || r.DraftAt != nil {
				t.Errorf("row without a draft = %+v, want has_draft false and no draft_title or draft_updated_at", r)
			}
		}
	}

	if code := call(t, h, "GET", Prefix+"/entries?type=article&status=pending", "", &page); code != http.StatusOK {
		t.Fatalf("pending = %d", code)
	}
	if len(page.Items) != 2 || page.Items[0].ID != fresh.ID || page.Items[1].ID != published.ID {
		t.Fatalf("pending = %+v, want the newest draft first", page.Items)
	}
	if r := page.Items[0]; r.DraftTitle == nil || *r.DraftTitle != "Working title" {
		t.Errorf("pending row = %+v", r)
	}

	if code := call(t, h, "GET", Prefix+"/entries?type=article&q=edited", "", &page); code != http.StatusOK || len(page.Items) != 0 {
		t.Errorf("q matched a draft title: %d %+v", code, page.Items)
	}

	if code := call(t, h, "POST", Prefix+"/entries/"+published.ID+"/publish", token(older.UpdatedAt), nil); code != http.StatusOK {
		t.Fatalf("publish = %d", code)
	}
	call(t, h, "GET", Prefix+"/entries?type=article&status=pending", "", &page)
	if len(page.Items) != 1 || page.Items[0].ID != fresh.ID {
		t.Errorf("pending after publish = %+v, want only the never-published entry", page.Items)
	}

	for _, query := range []string{"status=pending&q=x", "status=pending&order=created_at", "status=later"} {
		if code := call(t, h, "GET", Prefix+"/entries?type=article&"+query, "", nil); code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", query, code)
		}
	}
}

// TestPendingNeedsAWorkingCopy: without one, rows carry no draft fields and
// status=pending is refused.
func TestPendingNeedsAWorkingCopy(t *testing.T) {
	reg := content.NewRegistry()
	_ = reg.Register(content.ContentType{Slug: "article", Singular: "Article", Plural: "Articles"})
	store := &memEntries{byID: map[string]content.Entry{}, terms: map[string][]string{}}
	svc := entrysvc.NewService(store, reg, sdk.NewIDGenerator(sdk.UUIDv7()), nil)
	h := web.NewWebHandler()
	f := newFakes()
	Mount(h, Deps{Registry: reg, Entries: svc, Terms: f, Menus: f, Media: f, Inquiries: f}, nil)
	call(t, h, "POST", Prefix+"/entries", `{"type":"article","title":"One"}`, nil)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", Prefix+"/entries?type=article", nil)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "has_draft") || strings.Contains(rec.Body.String(), "draft_title") {
		t.Errorf("list without a working copy = %d %s, want no draft fields", rec.Code, rec.Body.String())
	}
	if code := call(t, h, "GET", Prefix+"/entries?type=article&status=pending", "", nil); code != http.StatusBadRequest {
		t.Errorf("status=pending without a working copy = %d, want 400", code)
	}
}
