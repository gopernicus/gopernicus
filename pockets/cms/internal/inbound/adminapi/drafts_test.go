package adminapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/sdk"
	"github.com/gopernicus/gopernicus/sdk/capabilities/cacher"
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
func (m *memDrafts) PutDraft(ctx context.Context, d content.Draft) (content.Draft, error) {
	if _, err := m.store.Get(ctx, d.EntryID); err != nil {
		return content.Draft{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.byEntry[d.EntryID] = d
	return d, nil
}
func (m *memDrafts) DeleteDraft(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.byEntry[id]; !ok {
		return sdk.ErrNotFound
	}
	delete(m.byEntry, id)
	return nil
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

	if code := call(t, h, "POST", Prefix+"/entries/"+e.ID+"/publish", "", &live); code != http.StatusOK || live.Title != "Draft" || live.HasDraft {
		t.Fatalf("publish draft = %d %q has_draft %t", code, live.Title, live.HasDraft)
	}
	if code := call(t, h, "GET", draftURL, "", nil); code != http.StatusNotFound {
		t.Errorf("draft survived publish: %d", code)
	}

	call(t, h, "PUT", draftURL, `{"title":"Abandoned"}`, nil)
	if code := call(t, h, "DELETE", draftURL, "", nil); code != http.StatusNoContent {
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
	if code := call(t, h, "PUT", Prefix+"/entries/"+e.ID+"/draft", `{"title":"autosaved"}`, nil); code != http.StatusOK {
		t.Fatalf("PUT draft = %d", code)
	}
	if _, ok, _ := cache.Get(ctx, "page:v2:home"); !ok {
		t.Error("autosave purged the page cache")
	}
	call(t, h, "POST", Prefix+"/entries/"+e.ID+"/publish", "", nil)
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
