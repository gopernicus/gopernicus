package cms

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/sdk"
)

// TestPublishRefusesAPendingDraft: the HTML form never sees the working copy,
// so it publishes only while there is no draft (token zero), and a draft
// saved in the admin app answers a page that says so instead of being applied
// blind.
func TestPublishRefusesAPendingDraft(t *testing.T) {
	var gotExpected []time.Time
	svc := &fakeEntrySvc{publishFn: func(_ context.Context, id string, expected time.Time) (content.Entry, error) {
		gotExpected = append(gotExpected, expected)
		if id == "drafted" {
			return content.Entry{}, &sdk.StaleError{CurrentUpdatedAt: time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)}
		}
		return content.Entry{ID: id}, nil
	}}
	h := BuildRouter(newTestRegistry(), svc, &fakeTaxo{}, &fakeMenuSvc{}, &fakeMediaSvc{}, &fakeContactSvc{}, nil, slog.New(slog.DiscardHandler), WithViews(stubViews{}), WithAdminUngated())

	post := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(""))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	if rec := post("/articles/clean/publish"); rec.Code != http.StatusSeeOther {
		t.Fatalf("publish without a draft = %d %q, want 303", rec.Code, rec.Body.String())
	}
	rec := post("/articles/drafted/publish")
	if rec.Code != http.StatusConflict {
		t.Fatalf("publish over an admin-app draft = %d, want 409", rec.Code)
	}
	if body := rec.Body.String(); !strings.Contains(body, "STUB-ADMINERROR:409:This Article has unpublished changes saved in the admin app.") {
		t.Errorf("page = %q, want the pending-draft message", body)
	}
	for i, e := range gotExpected {
		if !e.IsZero() {
			t.Errorf("publish %d sent token %v, want zero (no draft)", i, e)
		}
	}
}
