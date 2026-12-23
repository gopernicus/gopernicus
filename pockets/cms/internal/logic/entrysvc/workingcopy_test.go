package entrysvc

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/sdk"
	"github.com/gopernicus/gopernicus/sdk/pkg/list"
)

// errRevisionDown is what a failing fakeRevisions returns.
var errRevisionDown = errors.New("revisions down")

type fakeDrafts struct{ byEntry map[string]content.Draft }

func (f *fakeDrafts) GetDraft(_ context.Context, id string) (content.Draft, error) {
	d, ok := f.byEntry[id]
	if !ok {
		return content.Draft{}, sdk.ErrNotFound
	}
	return d, nil
}
func (f *fakeDrafts) PutDraft(_ context.Context, d content.Draft, expected time.Time) (content.Draft, error) {
	if current := f.byEntry[d.EntryID].UpdatedAt; !current.Equal(expected) {
		return content.Draft{}, &sdk.StaleError{CurrentUpdatedAt: current}
	}
	f.byEntry[d.EntryID] = d
	return d, nil
}
func (f *fakeDrafts) DeleteDraft(_ context.Context, id string, expected time.Time) error {
	d, ok := f.byEntry[id]
	if !ok && expected.IsZero() {
		return sdk.ErrNotFound
	}
	if !d.UpdatedAt.Equal(expected) {
		return &sdk.StaleError{CurrentUpdatedAt: d.UpdatedAt}
	}
	delete(f.byEntry, id)
	return nil
}

func (f *fakeDrafts) GetDrafts(_ context.Context, ids []string) (map[string]content.Draft, error) {
	out := map[string]content.Draft{}
	for _, id := range ids {
		if d, ok := f.byEntry[id]; ok {
			out[id] = d
		}
	}
	return out, nil
}

// ListDrafts lists every draft newest first: type scoping and paging are the
// store's, proven by storetest.
func (f *fakeDrafts) ListDrafts(context.Context, content.DraftQuery) (list.Page[content.Draft], error) {
	var out []content.Draft
	for _, d := range f.byEntry {
		out = append(out, d)
	}
	slices.SortFunc(out, func(a, b content.Draft) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	return list.Items(out), nil
}

type fakeRevisions struct {
	revs []content.Revision
	fail bool
}

func (f *fakeRevisions) AppendRevision(_ context.Context, r content.Revision) (content.Revision, error) {
	if f.fail {
		return content.Revision{}, errRevisionDown
	}
	f.revs = append(f.revs, r)
	return r, nil
}
func (f *fakeRevisions) ListRevisions(_ context.Context, id string, _ int) ([]content.Revision, error) {
	return f.revs, nil
}

// wcService returns a service with a working copy and one published article.
func wcService(t *testing.T) (*Service, *fakeRepo, *fakeDrafts, *fakeRevisions, content.Entry) {
	t.Helper()
	repo := newFakeRepo()
	svc := NewService(repo, testRegistry(t), sdk.IDGenerator{}, fixedClock())
	drafts, revs := &fakeDrafts{byEntry: map[string]content.Draft{}}, &fakeRevisions{}
	svc.SetWorkingCopy(drafts, revs)
	e, err := svc.Create(context.Background(), "article", Input{
		Title: "Live title", Status: content.StatusPublished,
		Fields: content.Fields{"rating": {Kind: content.KindNumber, Raw: "4"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return svc, repo, drafts, revs, e
}

func TestWorkingCopy_AutosaveNeverTouchesTheLiveRow(t *testing.T) {
	ctx := context.Background()
	svc, repo, _, _, e := wcService(t)

	// Half-finished: the required rating is missing. Autosave still saves.
	d, err := svc.SaveDraft(ctx, e.ID, Input{Title: "Draft title", Body: "new words"}, []string{"t1"}, time.Time{})
	if err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}
	if d.Input.Title != "Draft title" || d.Input.Status != "" || len(d.TermIDs) != 1 {
		t.Errorf("SaveDraft returned %+v", d)
	}
	if !json.Valid([]byte(d.Input.Body)) {
		t.Errorf("draft body %q is not a normalized document", d.Input.Body)
	}
	if live := repo.entries[e.ID]; live.Title != "Live title" || live.Status != content.StatusPublished {
		t.Errorf("autosave changed the live row: %+v", live)
	}
	wc, err := svc.WorkingCopy(ctx, e.ID)
	if err != nil || wc.Title != "Draft title" || wc.Status != content.StatusPublished || wc.TermIDs[0] != "t1" {
		t.Errorf("WorkingCopy = %+v (err %v)", wc, err)
	}

	if _, err := svc.SaveDraft(ctx, e.ID, Input{Title: "x", Fields: content.Fields{"nope": {Raw: "1"}}}, nil, time.Time{}); !errors.Is(err, sdk.ErrInvalidInput) {
		t.Errorf("undeclared field = %v, want ErrInvalidInput", err)
	}
	if _, err := svc.SaveDraft(ctx, "missing", Input{Title: "x"}, nil, time.Time{}); !errors.Is(err, sdk.ErrNotFound) {
		t.Errorf("missing entry = %v, want ErrNotFound", err)
	}
}

func TestWorkingCopy_PublishAppliesTheDraft(t *testing.T) {
	ctx := context.Background()
	svc, repo, drafts, revs, e := wcService(t)
	rb := newRecordingBus(t)
	svc.events = rb

	if _, err := svc.SaveDraft(ctx, e.ID, Input{Title: "New title", Fields: content.Fields{"rating": {Kind: content.KindNumber, Raw: "5"}}}, []string{"t1", "t2"}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	got, err := publishPending(ctx, svc, e.ID)
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	if got.Title != "New title" || got.Status != content.StatusPublished || got.Fields.String("rating") != "5" {
		t.Errorf("published = %+v", got)
	}
	if live := repo.entries[e.ID]; live.Title != "New title" {
		t.Errorf("live row not updated: %+v", live)
	}
	if terms := repo.terms[e.ID]; len(terms) != 2 {
		t.Errorf("terms = %v, want the draft's", terms)
	}
	if _, pending := drafts.byEntry[e.ID]; pending {
		t.Error("draft still pending after publish")
	}
	if len(revs.revs) != 1 || revs.revs[0].EntryID != e.ID || revs.revs[0].ID == "" {
		t.Fatalf("revisions = %+v, want one", revs.revs)
	}
	var snap snapshot
	if err := json.Unmarshal([]byte(revs.revs[0].Snapshot), &snap); err != nil || snap.Title != "New title" || len(snap.TermIDs) != 2 {
		t.Errorf("revision snapshot = %+v (err %v)", snap, err)
	}
	assertContentEvent(t, rb.last(), "content.published", e.ID)
}

func TestWorkingCopy_DraftSlug(t *testing.T) {
	ctx := context.Background()
	svc, repo, _, revs, e := wcService(t)
	rating := content.Fields{"rating": {Kind: content.KindNumber, Raw: "4"}}

	// A retitled draft keeps the live slug through preview and publish.
	if _, err := svc.SaveDraft(ctx, e.ID, Input{Title: "Retitled", Fields: rating}, nil, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if wc, _ := svc.WorkingCopy(ctx, e.ID); wc.Slug != "live-title" {
		t.Errorf("preview slug = %q, want the live slug", wc.Slug)
	}
	if got, err := publishPending(ctx, svc, e.ID); err != nil || got.Slug != "live-title" {
		t.Fatalf("publish retitled: slug=%q err=%v", got.Slug, err)
	}

	// A draft's explicit slug shows in preview and lands on publish.
	if _, err := svc.SaveDraft(ctx, e.ID, Input{Title: "Retitled", Slug: "New Home", Fields: rating}, nil, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if live := repo.entries[e.ID]; live.Slug != "live-title" {
		t.Errorf("autosave moved the live slug to %q", live.Slug)
	}
	if wc, _ := svc.WorkingCopy(ctx, e.ID); wc.Slug != "new-home" {
		t.Errorf("preview slug = %q, want new-home", wc.Slug)
	}
	if got, err := publishPending(ctx, svc, e.ID); err != nil || got.Slug != "new-home" {
		t.Fatalf("publish with slug: slug=%q err=%v", got.Slug, err)
	}
	var snap snapshot
	if err := json.Unmarshal([]byte(revs.revs[len(revs.revs)-1].Snapshot), &snap); err != nil || snap.Slug != "new-home" {
		t.Errorf("revision snapshot slug = %q (err %v)", snap.Slug, err)
	}

	// An unsluggable draft slug saves (autosave is lenient) but never publishes.
	if _, err := svc.SaveDraft(ctx, e.ID, Input{Title: "Retitled", Slug: "!!!", Fields: rating}, nil, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if _, err := publishPending(ctx, svc, e.ID); !errors.Is(err, sdk.ErrInvalidInput) {
		t.Errorf("publish unsluggable slug: err=%v, want ErrInvalidInput", err)
	}
}

func TestWorkingCopy_InvalidDraftDoesNotPublish(t *testing.T) {
	ctx := context.Background()
	svc, repo, drafts, revs, e := wcService(t)
	if _, err := svc.SaveDraft(ctx, e.ID, Input{Title: "No rating"}, nil, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if _, err := publishPending(ctx, svc, e.ID); !errors.Is(err, sdk.ErrInvalidInput) {
		t.Fatalf("Publish = %v, want ErrInvalidInput (rating is required)", err)
	}
	if repo.entries[e.ID].Title != "Live title" || len(revs.revs) != 0 {
		t.Error("a refused publish changed the row or wrote a revision")
	}
	if _, pending := drafts.byEntry[e.ID]; !pending {
		t.Error("a refused publish dropped the draft")
	}
}

func TestWorkingCopy_FailedRevisionKeepsTheDraftAndRetries(t *testing.T) {
	ctx := context.Background()
	svc, _, drafts, revs, e := wcService(t)
	if _, err := svc.SaveDraft(ctx, e.ID, Input{Title: "Retry me", Fields: content.Fields{"rating": {Kind: content.KindNumber, Raw: "3"}}}, nil, time.Time{}); err != nil {
		t.Fatal(err)
	}
	revs.fail = true
	if _, err := publishPending(ctx, svc, e.ID); !errors.Is(err, errRevisionDown) {
		t.Fatalf("Publish = %v, want the revision error", err)
	}
	if _, pending := drafts.byEntry[e.ID]; !pending {
		t.Fatal("draft dropped although the revision failed")
	}
	revs.fail = false
	if got, err := publishPending(ctx, svc, e.ID); err != nil || got.Title != "Retry me" {
		t.Fatalf("retry = %+v, %v", got, err)
	}
	if _, pending := drafts.byEntry[e.ID]; pending || len(revs.revs) != 1 {
		t.Errorf("after retry: draft pending %t, revisions %d", pending, len(revs.revs))
	}
}

func TestWorkingCopy_PublishWithoutDraftStillRecordsARevision(t *testing.T) {
	ctx := context.Background()
	svc, _, _, revs, e := wcService(t)
	if _, err := svc.Unpublish(ctx, e.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := publishPending(ctx, svc, e.ID); err != nil {
		t.Fatal(err)
	}
	if len(revs.revs) != 1 {
		t.Errorf("revisions = %d, want 1", len(revs.revs))
	}
	if err := svc.DiscardDraft(ctx, e.ID, time.Time{}); !errors.Is(err, sdk.ErrNotFound) {
		t.Errorf("DiscardDraft(none) = %v, want ErrNotFound", err)
	}
}

func TestWorkingCopy_Unwired(t *testing.T) {
	ctx := context.Background()
	repo := newFakeRepo()
	svc := NewService(repo, testRegistry(t), sdk.IDGenerator{}, fixedClock())
	svc.SetWorkingCopy(&fakeDrafts{byEntry: map[string]content.Draft{}}, nil) // half-wired is unwired
	if svc.HasWorkingCopy() {
		t.Fatal("HasWorkingCopy with a nil revisions store")
	}
	e, err := svc.Create(ctx, "article", Input{Title: "T", Fields: content.Fields{"rating": {Kind: content.KindNumber, Raw: "1"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveDraft(ctx, e.ID, Input{Title: "x"}, nil, time.Time{}); !errors.Is(err, ErrNoWorkingCopy) {
		t.Errorf("SaveDraft = %v, want ErrNoWorkingCopy", err)
	}
	if got, err := publishPending(ctx, svc, e.ID); err != nil || got.Status != content.StatusPublished {
		t.Errorf("Publish without a working copy = %+v, %v", got, err)
	}
	if wc, err := svc.WorkingCopy(ctx, e.ID); err != nil || wc.Title != "T" {
		t.Errorf("WorkingCopy without a working copy = %+v, %v", wc, err)
	}
}

func TestWorkingCopy_DraftTokens(t *testing.T) {
	ctx := context.Background()
	svc, _, drafts, _, e := wcService(t)
	in := Input{Title: "Tokened", Fields: content.Fields{"rating": {Kind: content.KindNumber, Raw: "4"}}}
	var stale *sdk.StaleError

	first, err := svc.SaveDraft(ctx, e.ID, in, nil, time.Time{})
	if err != nil {
		t.Fatalf("SaveDraft(zero): %v", err)
	}
	if want := fixedClock()(); !first.UpdatedAt.Equal(want) {
		t.Errorf("first token = %v, want the clock %v", first.UpdatedAt, want)
	}
	// The clock has not moved: the next token still moves past the last.
	second, err := svc.SaveDraft(ctx, e.ID, in, nil, first.UpdatedAt)
	if err != nil {
		t.Fatalf("SaveDraft(first token): %v", err)
	}
	if want := first.UpdatedAt.Add(time.Microsecond); !second.UpdatedAt.Equal(want) {
		t.Errorf("same-tick token = %v, want %v", second.UpdatedAt, want)
	}
	// Another tab still holding the first token, or none, loses.
	if _, err := svc.SaveDraft(ctx, e.ID, in, nil, first.UpdatedAt); !errors.As(err, &stale) || !stale.CurrentUpdatedAt.Equal(second.UpdatedAt) {
		t.Errorf("SaveDraft(old token) = %v, want StaleError at %v", err, second.UpdatedAt)
	}
	if _, err := svc.SaveDraft(ctx, e.ID, in, nil, time.Time{}); !errors.As(err, &stale) {
		t.Errorf("SaveDraft(zero over a draft) = %v, want StaleError", err)
	}
	if err := svc.DiscardDraft(ctx, e.ID, first.UpdatedAt); !errors.As(err, &stale) {
		t.Errorf("DiscardDraft(old token) = %v, want StaleError", err)
	}
	if _, err := svc.PublishIfUnchanged(ctx, e.ID, first.UpdatedAt); !errors.As(err, &stale) || !stale.CurrentUpdatedAt.Equal(second.UpdatedAt) {
		t.Errorf("PublishIfUnchanged(old token) = %v, want StaleError at %v", err, second.UpdatedAt)
	}
	if _, pending := drafts.byEntry[e.ID]; !pending {
		t.Fatal("a stale publish or discard dropped the draft")
	}
	if _, err := svc.PublishIfUnchanged(ctx, e.ID, second.UpdatedAt); err != nil {
		t.Fatalf("PublishIfUnchanged(current token): %v", err)
	}
	if _, pending := drafts.byEntry[e.ID]; pending {
		t.Error("draft still pending after publish")
	}
	// After publish the token is zero again: expecting the old one is stale.
	if _, err := svc.SaveDraft(ctx, e.ID, in, nil, second.UpdatedAt); !errors.As(err, &stale) || !stale.CurrentUpdatedAt.IsZero() {
		t.Errorf("SaveDraft(token of a published draft) = %v, want StaleError at zero", err)
	}
	if _, err := svc.PublishIfUnchanged(ctx, e.ID, time.Time{}); err != nil {
		t.Errorf("PublishIfUnchanged(zero, no draft) = %v", err)
	}
	if err := svc.DiscardDraft(ctx, e.ID, time.Time{}); !errors.Is(err, sdk.ErrNotFound) {
		t.Errorf("DiscardDraft(zero, no draft) = %v, want ErrNotFound", err)
	}
}

// racingDrafts lands another tab's autosave between publish's read and its
// delete.
type racingDrafts struct {
	*fakeDrafts
	raced bool
}

func (r *racingDrafts) DeleteDraft(ctx context.Context, id string, expected time.Time) error {
	if !r.raced {
		r.raced = true
		d := r.byEntry[id]
		d.Snapshot = strings.Replace(d.Snapshot, "Publish me", "Typed meanwhile", 1)
		d.UpdatedAt = d.UpdatedAt.Add(time.Second)
		r.byEntry[id] = d
	}
	return r.fakeDrafts.DeleteDraft(ctx, id, expected)
}

func TestWorkingCopy_PublishKeepsAnAutosaveThatLandsMidway(t *testing.T) {
	ctx := context.Background()
	svc, repo, drafts, revs, e := wcService(t)
	racing := &racingDrafts{fakeDrafts: drafts}
	svc.SetWorkingCopy(racing, revs)
	d, err := svc.SaveDraft(ctx, e.ID, Input{Title: "Publish me", Fields: content.Fields{"rating": {Kind: content.KindNumber, Raw: "4"}}}, nil, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PublishIfUnchanged(ctx, e.ID, d.UpdatedAt); err != nil {
		t.Fatalf("PublishIfUnchanged: %v", err)
	}
	if repo.entries[e.ID].Title != "Publish me" {
		t.Errorf("live title = %q, want the published draft's", repo.entries[e.ID].Title)
	}
	left, err := svc.GetDraft(ctx, e.ID)
	if err != nil || left.Input.Title != "Typed meanwhile" {
		t.Errorf("the mid-publish autosave was lost: %+v (err %v)", left, err)
	}
}

// publishPending publishes whatever draft is pending, as an editor holding
// its token would.
func publishPending(ctx context.Context, svc *Service, id string) (content.Entry, error) {
	var expected time.Time
	if svc.drafts != nil {
		if d, err := svc.drafts.GetDraft(ctx, id); err == nil {
			expected = d.UpdatedAt
		}
	}
	return svc.PublishIfUnchanged(ctx, id, expected)
}

func TestWorkingCopy_DiscardMissingEntryIsNotFound(t *testing.T) {
	svc, _, _, _, _ := wcService(t)
	if err := svc.DiscardDraft(context.Background(), "missing", time.Now()); !errors.Is(err, sdk.ErrNotFound) {
		t.Errorf("DiscardDraft(missing entry) = %v, want ErrNotFound", err)
	}
}

func TestWorkingCopy_ListWithDrafts(t *testing.T) {
	ctx := context.Background()
	svc, _, _, _, live := wcService(t)
	bare, err := svc.Create(ctx, "article", Input{Title: "No draft", Fields: content.Fields{"rating": {Kind: content.KindNumber, Raw: "1"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveDraft(ctx, live.ID, Input{Title: "Working title"}, nil, time.Time{}); err != nil {
		t.Fatal(err)
	}
	page, err := svc.ListWithDrafts(ctx, content.EntryQuery{Type: "article"})
	if err != nil {
		t.Fatal(err)
	}
	rows := map[string]ListedEntry{}
	for _, r := range page.Items {
		rows[r.ID] = r
	}
	if r := rows[live.ID]; !r.HasDraft || r.DraftTitle != "Working title" || r.Title != "Live title" {
		t.Errorf("drafted row = %+v, want the live title and the draft's", r)
	}
	if r := rows[bare.ID]; r.HasDraft || r.DraftTitle != "" {
		t.Errorf("row without a draft = %+v", r)
	}

	svc.SetWorkingCopy(nil, nil)
	page, err = svc.ListWithDrafts(ctx, content.EntryQuery{Type: "article"})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range page.Items {
		if r.HasDraft {
			t.Errorf("row %s has a draft without a working copy", r.ID)
		}
	}
}

func TestWorkingCopy_ListPending(t *testing.T) {
	ctx := context.Background()
	svc, repo, drafts, _, live := wcService(t)
	other, err := svc.Create(ctx, "article", Input{Title: "Other", Fields: content.Fields{"rating": {Kind: content.KindNumber, Raw: "1"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Create(ctx, "article", Input{Title: "Untouched", Fields: content.Fields{"rating": {Kind: content.KindNumber, Raw: "1"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveDraft(ctx, live.ID, Input{Title: "Older"}, nil, time.Time{}); err != nil {
		t.Fatal(err)
	}
	d, err := svc.SaveDraft(ctx, other.ID, Input{Title: "Newer"}, nil, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	// The fixed clock gives both drafts one token; move the second ahead.
	stored := drafts.byEntry[other.ID]
	stored.UpdatedAt = d.UpdatedAt.Add(time.Second)
	drafts.byEntry[other.ID] = stored
	drafts.byEntry["gone"] = content.Draft{EntryID: "gone", Snapshot: `{"title":"orphan"}`, UpdatedAt: d.UpdatedAt.Add(time.Hour)}

	page, err := svc.ListPending(ctx, content.DraftQuery{Type: "article"})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 2 || page.Items[0].ID != other.ID || page.Items[1].ID != live.ID {
		t.Fatalf("ListPending = %+v, want the newer draft then the older, without the orphan", page.Items)
	}
	if r := page.Items[0]; !r.HasDraft || r.DraftTitle != "Newer" || r.Title != "Other" {
		t.Errorf("pending row = %+v", r)
	}
	if _, ok := repo.entries["gone"]; ok {
		t.Fatal("fixture: the orphan's entry exists")
	}

	svc.SetWorkingCopy(nil, nil)
	if _, err := svc.ListPending(ctx, content.DraftQuery{Type: "article"}); !errors.Is(err, ErrNoWorkingCopy) {
		t.Errorf("ListPending without a working copy = %v, want ErrNoWorkingCopy", err)
	}
}

func TestWorkingCopy_ListsSurviveAnUnreadableDraft(t *testing.T) {
	ctx := context.Background()
	svc, _, drafts, _, live := wcService(t)
	at := time.Date(2026, 6, 22, 13, 0, 0, 0, time.UTC)
	drafts.byEntry[live.ID] = content.Draft{EntryID: live.ID, Snapshot: "{not json", UpdatedAt: at}

	page, err := svc.ListWithDrafts(ctx, content.EntryQuery{Type: "article"})
	if err != nil {
		t.Fatalf("ListWithDrafts with a corrupt draft: %v", err)
	}
	if len(page.Items) != 1 || !page.Items[0].HasDraft || page.Items[0].DraftTitle != "" || !page.Items[0].DraftUpdatedAt.Equal(at) {
		t.Errorf("ListWithDrafts = %+v, want the row with a draft and no draft title", page.Items)
	}
	pending, err := svc.ListPending(ctx, content.DraftQuery{Type: "article"})
	if err != nil {
		t.Fatalf("ListPending with a corrupt draft: %v", err)
	}
	if len(pending.Items) != 1 || !pending.Items[0].HasDraft || pending.Items[0].DraftTitle != "" {
		t.Errorf("ListPending = %+v, want the row with no draft title", pending.Items)
	}
}

// pagedDrafts answers ListDrafts with a fixed page.
type pagedDrafts struct {
	*fakeDrafts
	page list.Page[content.Draft]
}

func (p pagedDrafts) ListDrafts(context.Context, content.DraftQuery) (list.Page[content.Draft], error) {
	return p.page, nil
}

func TestWorkingCopy_ListPendingKeepsPagingWhenEveryRowIsSkipped(t *testing.T) {
	ctx := context.Background()
	svc := NewService(newFakeRepo(), testRegistry(t), sdk.IDGenerator{}, fixedClock())
	svc.SetWorkingCopy(pagedDrafts{
		fakeDrafts: &fakeDrafts{byEntry: map[string]content.Draft{}},
		page: list.Page[content.Draft]{
			Items:      []content.Draft{{EntryID: "gone", Snapshot: "{}"}},
			HasMore:    true,
			NextCursor: "next",
		},
	}, &fakeRevisions{})
	page, err := svc.ListPending(ctx, content.DraftQuery{Type: "article"})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 0 || page.Items == nil || !page.HasMore || page.NextCursor != "next" {
		t.Errorf("ListPending = %+v, want an empty page that still pages on", page)
	}
}
