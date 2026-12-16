package cms

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/sdk"
	"github.com/gopernicus/gopernicus/sdk/pkg/web"
)

func previewRouter(entries entryService, theme Theme, adminMW ...web.Middleware) http.Handler {
	h := web.NewWebHandler()
	MountPreview(h, "/admin", Deps{Registry: newTestRegistry(), Entries: entries, Taxo: &fakeTaxo{}, Menus: &fakeMenuSvc{}, Media: &fakeMediaSvc{}, Theme: theme}, adminMW)
	return h
}

func TestPreview_RendersTheWorkingCopy(t *testing.T) {
	entries := &fakeEntrySvc{workingFn: func(_ context.Context, id string) (content.Entry, error) {
		if id != "e1" {
			return content.Entry{}, sdk.ErrNotFound
		}
		// A draft entry: preview shows any status.
		return content.Entry{ID: "e1", Type: "article", Slug: "hello", Title: "Draft title", Status: content.StatusDraft}, nil
	}}
	last := &Page{}
	h := previewRouter(entries, recordingTheme{last})

	rec := get(t, h, "/admin/preview/e1")
	if rec.Code != http.StatusOK || rec.Body.String() != "single:Draft title" {
		t.Fatalf("preview = %d %q", rec.Code, rec.Body.String())
	}
	if !last.Preview || !last.SEO.NoIndex || last.Type.Slug != "article" {
		t.Errorf("page = preview %t noindex %t type %q", last.Preview, last.SEO.NoIndex, last.Type.Slug)
	}
	for k, want := range map[string]string{
		"Cache-Control":           "no-store",
		"X-Robots-Tag":            "noindex",
		"Content-Security-Policy": "frame-ancestors 'self'",
	} {
		if got := rec.Header().Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}

	rec = get(t, h, "/admin/preview/missing")
	if rec.Code != http.StatusNotFound || last.Kind != PageError || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("missing = %d kind %q cache %q", rec.Code, last.Kind, rec.Header().Get("Cache-Control"))
	}
}

func TestPreview_BehindTheGateAndOnlyWithATheme(t *testing.T) {
	deny := func(http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) })
	}
	entries := &fakeEntrySvc{workingFn: func(context.Context, string) (content.Entry, error) {
		return content.Entry{ID: "e1", Type: "article", Title: "T"}, nil
	}}
	if rec := get(t, previewRouter(entries, recordingTheme{&Page{}}, deny), "/admin/preview/e1"); rec.Code != http.StatusUnauthorized {
		t.Errorf("gated preview = %d, want 401", rec.Code)
	}
	rec := httptest.NewRecorder()
	previewRouter(entries, nil).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/preview/e1", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("preview without a theme = %d, want no route", rec.Code)
	}
}
