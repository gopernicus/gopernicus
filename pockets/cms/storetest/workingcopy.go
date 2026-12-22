package storetest

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/gopernicus/gopernicus/pockets/cms"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/sdk"
)

// requireWorkingCopy skips loudly when the store leaves the optional working
// copy (Drafts, Revisions) unwired.
func requireWorkingCopy(t *testing.T, repos cms.Repositories) {
	t.Helper()
	if repos.Drafts == nil || repos.Revisions == nil {
		t.Skip("Repositories.Drafts/Revisions not wired — working-copy conformance NOT verified")
	}
}

// seedEntry creates one draft article for the working-copy cases.
func seedEntry(t *testing.T, repos cms.Repositories, slug string) content.Entry {
	t.Helper()
	e, err := repos.Entries.Create(context.Background(), newEntry(ids.MustGenerate(), "article", slug, slug, "", suiteBase))
	if err != nil {
		t.Fatalf("Create %s: %v", slug, err)
	}
	return e
}

// testDraftsRoundTrip: a draft is absent until put, round-trips byte for byte
// with its timestamp, is replaced by a second put, and is gone after delete.
func testDraftsRoundTrip(t *testing.T, repos cms.Repositories) {
	requireWorkingCopy(t, repos)
	ctx := context.Background()
	repo := repos.Drafts
	e := seedEntry(t, repos, "drafted")

	if _, err := repo.GetDraft(ctx, e.ID); !errors.Is(err, sdk.ErrNotFound) {
		t.Fatalf("GetDraft before put = %v, want ErrNotFound", err)
	}
	first := content.Draft{EntryID: e.ID, Snapshot: exactText, UpdatedAt: suiteBase.Add(time.Minute)}
	if _, err := repo.PutDraft(ctx, first, time.Time{}); err != nil {
		t.Fatalf("PutDraft: %v", err)
	}
	got, err := repo.GetDraft(ctx, e.ID)
	if err != nil {
		t.Fatalf("GetDraft: %v", err)
	}
	if got.EntryID != e.ID || got.Snapshot != exactText || !got.UpdatedAt.Equal(first.UpdatedAt) {
		t.Errorf("GetDraft = %+v, want the exact snapshot at %v", got, first.UpdatedAt)
	}

	second := content.Draft{EntryID: e.ID, Snapshot: `{"title":"second"}`, UpdatedAt: suiteBase.Add(2 * time.Minute)}
	if _, err := repo.PutDraft(ctx, second, first.UpdatedAt); err != nil {
		t.Fatalf("PutDraft again: %v", err)
	}
	if got, _ := repo.GetDraft(ctx, e.ID); got.Snapshot != second.Snapshot || !got.UpdatedAt.Equal(second.UpdatedAt) {
		t.Errorf("second PutDraft did not replace the draft: %+v", got)
	}

	if err := repo.DeleteDraft(ctx, e.ID, second.UpdatedAt); err != nil {
		t.Fatalf("DeleteDraft: %v", err)
	}
	if _, err := repo.GetDraft(ctx, e.ID); !errors.Is(err, sdk.ErrNotFound) {
		t.Errorf("GetDraft after delete = %v, want ErrNotFound", err)
	}
	if err := repo.DeleteDraft(ctx, e.ID, time.Time{}); !errors.Is(err, sdk.ErrNotFound) {
		t.Errorf("DeleteDraft(absent) = %v, want ErrNotFound", err)
	}
	var stale *sdk.StaleError
	if _, err := repo.PutDraft(ctx, content.Draft{EntryID: "no-such-entry", Snapshot: "{}", UpdatedAt: suiteBase}, time.Time{}); err == nil || errors.As(err, &stale) {
		t.Errorf("PutDraft for a missing entry = %v; the entry must exist, and that is not a stale token", err)
	}
}

// testDraftsConditional: PutDraft and DeleteDraft write only while the stored
// draft carries the expected token (zero: no draft), compared at the store's
// precision, and a lost write returns *sdk.StaleError with the stored token
// and changes nothing.
func testDraftsConditional(t *testing.T, repos cms.Repositories) {
	requireWorkingCopy(t, repos)
	ctx := context.Background()
	repo := repos.Drafts
	e := seedEntry(t, repos, "conditional")

	wantStale := func(op string, err error, current time.Time) {
		t.Helper()
		var stale *sdk.StaleError
		if !errors.As(err, &stale) {
			t.Fatalf("%s = %v, want *sdk.StaleError", op, err)
		}
		if !stale.CurrentUpdatedAt.Equal(current) {
			t.Errorf("%s: current token = %v, want %v", op, stale.CurrentUpdatedAt, current)
		}
		if !errors.Is(err, sdk.ErrConflict) {
			t.Errorf("%s: StaleError does not unwrap to ErrConflict", op)
		}
	}
	wantSnapshot := func(want string) {
		t.Helper()
		if got, err := repo.GetDraft(ctx, e.ID); err != nil || got.Snapshot != want {
			t.Fatalf("GetDraft = %q (err %v), want %q", got.Snapshot, err, want)
		}
	}

	// Expecting a draft that does not exist is stale (token zero).
	_, err := repo.PutDraft(ctx, content.Draft{EntryID: e.ID, Snapshot: "x", UpdatedAt: suiteBase}, suiteBase)
	wantStale("PutDraft(expecting a missing draft)", err, time.Time{})
	wantStale("DeleteDraft(expecting a missing draft)", repo.DeleteDraft(ctx, e.ID, suiteBase), time.Time{})

	// A microsecond token, the precision the entry service writes, round-trips.
	t1 := suiteBase.Add(time.Minute + 123456*time.Microsecond)
	got, err := repo.PutDraft(ctx, content.Draft{EntryID: e.ID, Snapshot: "one", UpdatedAt: t1}, time.Time{})
	if err != nil {
		t.Fatalf("PutDraft(zero): %v", err)
	}
	if got.Snapshot != "one" || !got.UpdatedAt.Equal(t1) {
		t.Errorf("PutDraft returned %+v, want the stored draft at %v", got, t1)
	}
	stored, err := repo.GetDraft(ctx, e.ID)
	if err != nil || !stored.UpdatedAt.Equal(t1) {
		t.Fatalf("GetDraft token = %v (err %v), want %v", stored.UpdatedAt, err, t1)
	}

	// A second create, and a wrong token, lose and change nothing.
	_, err = repo.PutDraft(ctx, content.Draft{EntryID: e.ID, Snapshot: "racer", UpdatedAt: t1.Add(time.Second)}, time.Time{})
	wantStale("PutDraft(zero over a draft)", err, t1)
	_, err = repo.PutDraft(ctx, content.Draft{EntryID: e.ID, Snapshot: "racer", UpdatedAt: t1.Add(time.Second)}, t1.Add(-time.Microsecond))
	wantStale("PutDraft(wrong token)", err, t1)
	wantSnapshot("one")

	// The token GetDraft returned wins.
	t2 := t1.Add(time.Microsecond)
	if _, err := repo.PutDraft(ctx, content.Draft{EntryID: e.ID, Snapshot: "two", UpdatedAt: t2}, stored.UpdatedAt); err != nil {
		t.Fatalf("PutDraft(current token): %v", err)
	}
	wantSnapshot("two")

	// Delete keeps a draft whose token moved on.
	wantStale("DeleteDraft(old token)", repo.DeleteDraft(ctx, e.ID, t1), t2)
	wantStale("DeleteDraft(zero over a draft)", repo.DeleteDraft(ctx, e.ID, time.Time{}), t2)
	wantSnapshot("two")
	if err := repo.DeleteDraft(ctx, e.ID, t2); err != nil {
		t.Fatalf("DeleteDraft(current token): %v", err)
	}
	if _, err := repo.GetDraft(ctx, e.ID); !errors.Is(err, sdk.ErrNotFound) {
		t.Errorf("GetDraft after delete = %v, want ErrNotFound", err)
	}
	// Zero again creates: the token resets after a delete.
	if _, err := repo.PutDraft(ctx, content.Draft{EntryID: e.ID, Snapshot: "three", UpdatedAt: t2.Add(time.Microsecond)}, time.Time{}); err != nil {
		t.Fatalf("PutDraft(zero after delete): %v", err)
	}
	wantSnapshot("three")
}

// testDraftsStoredToken: a draft put with a nanosecond timestamp returns the
// token as stored (at the store's precision), GetDraft returns the same one,
// and a conditional write holding it wins. A store that returned the
// unstored nanosecond time would hand out a token that never matches.
func testDraftsStoredToken(t *testing.T, repos cms.Repositories) {
	requireWorkingCopy(t, repos)
	ctx := context.Background()
	repo := repos.Drafts
	e := seedEntry(t, repos, "nanos")

	put, err := repo.PutDraft(ctx, content.Draft{EntryID: e.ID, Snapshot: "one", UpdatedAt: suiteBase.Add(123456789 * time.Nanosecond)}, time.Time{})
	if err != nil {
		t.Fatalf("PutDraft: %v", err)
	}
	got, err := repo.GetDraft(ctx, e.ID)
	if err != nil {
		t.Fatalf("GetDraft: %v", err)
	}
	if !put.UpdatedAt.Equal(got.UpdatedAt) {
		t.Fatalf("PutDraft returned token %v, GetDraft %v: the returned token must be the stored one", put.UpdatedAt, got.UpdatedAt)
	}
	if _, err := repo.PutDraft(ctx, content.Draft{EntryID: e.ID, Snapshot: "two", UpdatedAt: suiteBase.Add(time.Second)}, put.UpdatedAt); err != nil {
		t.Fatalf("PutDraft with the returned token: %v", err)
	}
	if got, _ := repo.GetDraft(ctx, e.ID); got.Snapshot != "two" {
		t.Errorf("snapshot = %q, want two", got.Snapshot)
	}
}

// draftRaceWriters is how many writers each concurrency case races.
const draftRaceWriters = 8

// testDraftsConcurrentWriters: writers racing on one token see exactly one
// winner; every other gets *sdk.StaleError. Creates (zero token), updates and
// deletes holding the same token each race.
func testDraftsConcurrentWriters(t *testing.T, repos cms.Repositories) {
	requireWorkingCopy(t, repos)
	ctx := context.Background()
	repo := repos.Drafts
	e := seedEntry(t, repos, "raced")

	race := func(op string, write func(i int) error) {
		t.Helper()
		errs := make([]error, draftRaceWriters)
		var wg sync.WaitGroup
		for i := range draftRaceWriters {
			wg.Add(1)
			go func() {
				defer wg.Done()
				errs[i] = write(i)
			}()
		}
		wg.Wait()
		won := 0
		for i, err := range errs {
			var stale *sdk.StaleError
			switch {
			case err == nil:
				won++
			case errors.As(err, &stale):
			default:
				t.Errorf("%s writer %d: %v, want nil or *sdk.StaleError", op, i, err)
			}
		}
		if won != 1 {
			t.Fatalf("%s: %d writers won, want exactly 1", op, won)
		}
	}
	draft := func(i int) content.Draft {
		return content.Draft{EntryID: e.ID, Snapshot: fmt.Sprintf("writer %d", i), UpdatedAt: suiteBase.Add(time.Duration(i+1) * time.Minute)}
	}

	race("create", func(i int) error { _, err := repo.PutDraft(ctx, draft(i), time.Time{}); return err })
	current, err := repo.GetDraft(ctx, e.ID)
	if err != nil {
		t.Fatalf("GetDraft: %v", err)
	}
	race("update", func(i int) error {
		d := draft(i)
		d.UpdatedAt = d.UpdatedAt.Add(time.Hour)
		_, err := repo.PutDraft(ctx, d, current.UpdatedAt)
		return err
	})
	current, err = repo.GetDraft(ctx, e.ID)
	if err != nil {
		t.Fatalf("GetDraft: %v", err)
	}
	race("delete", func(int) error { return repo.DeleteDraft(ctx, e.ID, current.UpdatedAt) })
	if _, err := repo.GetDraft(ctx, e.ID); !errors.Is(err, sdk.ErrNotFound) {
		t.Errorf("GetDraft after the delete race = %v, want ErrNotFound", err)
	}
}

// putDraft stores a draft on entryID at the given time, failing the test on error.
func putDraft(t *testing.T, repos cms.Repositories, entryID, snapshot string, at time.Time) content.Draft {
	t.Helper()
	d, err := repos.Drafts.PutDraft(context.Background(), content.Draft{EntryID: entryID, Snapshot: snapshot, UpdatedAt: at}, time.Time{})
	if err != nil {
		t.Fatalf("PutDraft %s: %v", entryID, err)
	}
	return d
}

// testDraftsGetDrafts: GetDrafts returns the drafts of the ids asked for, keyed
// by entry id, leaving out entries without a draft, unknown ids and blanks;
// duplicates are harmless and no ids is an empty (non-nil) map.
func testDraftsGetDrafts(t *testing.T, repos cms.Repositories) {
	requireWorkingCopy(t, repos)
	ctx := context.Background()
	a, b, bare := seedEntry(t, repos, "many-a"), seedEntry(t, repos, "many-b"), seedEntry(t, repos, "many-bare")
	putDraft(t, repos, a.ID, exactText, suiteBase.Add(time.Minute))
	putDraft(t, repos, b.ID, `{"title":"b"}`, suiteBase.Add(2*time.Minute))

	got, err := repos.Drafts.GetDrafts(ctx, []string{a.ID, bare.ID, "no-such-entry", "", b.ID, a.ID})
	if err != nil {
		t.Fatalf("GetDrafts: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("GetDrafts returned %d drafts, want 2: %+v", len(got), got)
	}
	if d := got[a.ID]; d.EntryID != a.ID || d.Snapshot != exactText || !d.UpdatedAt.Equal(suiteBase.Add(time.Minute)) {
		t.Errorf("GetDrafts[a] = %+v, want the exact snapshot", d)
	}
	if d := got[b.ID]; d.Snapshot != `{"title":"b"}` || !d.UpdatedAt.Equal(suiteBase.Add(2*time.Minute)) {
		t.Errorf("GetDrafts[b] = %+v", d)
	}
	if _, ok := got[bare.ID]; ok {
		t.Error("GetDrafts returned a draft for an entry without one")
	}
	for _, in := range [][]string{nil, {}} {
		empty, err := repos.Drafts.GetDrafts(ctx, in)
		if err != nil || empty == nil || len(empty) != 0 {
			t.Errorf("GetDrafts(%v) = %v, %v; want an empty map", in, empty, err)
		}
	}
}

// collectDrafts walks every page of ListDrafts(typ) at limit, failing on a
// page over the limit or a draft listed twice.
func collectDrafts(t *testing.T, repo content.DraftRepository, typ string, limit int) []content.Draft {
	t.Helper()
	q := content.DraftQuery{Type: typ, Limit: limit}
	var out []content.Draft
	seen := map[string]bool{}
	for i := 0; i < 100; i++ {
		page, err := repo.ListDrafts(context.Background(), q)
		if err != nil {
			t.Fatalf("ListDrafts(page %d): %v", i, err)
		}
		if page.Items == nil {
			t.Fatalf("ListDrafts(page %d) returned nil items; an empty page is []", i)
		}
		if len(page.Items) > limit {
			t.Fatalf("page %d returned %d drafts, exceeds limit %d", i, len(page.Items), limit)
		}
		for _, d := range page.Items {
			if seen[d.EntryID] {
				t.Errorf("draft %q listed on more than one page", d.EntryID)
			}
			seen[d.EntryID] = true
			out = append(out, d)
		}
		if !page.HasMore {
			return out
		}
		if page.NextCursor == "" {
			t.Fatal("ListDrafts reported HasMore with an empty NextCursor")
		}
		q.Cursor = page.NextCursor
	}
	t.Fatal("ListDrafts paging did not terminate")
	return nil
}

// testDraftsListNewestFirst: ListDrafts lists drafts newest first (updated_at,
// then entry id, descending), every page boundary — including one inside equal
// timestamps — neither repeats nor skips a draft, entries without a draft are
// absent, and an unreadable cursor is sdk.ErrInvalidInput.
func testDraftsListNewestFirst(t *testing.T, repos cms.Repositories) {
	requireWorkingCopy(t, repos)
	ctx := context.Background()
	at := map[string]time.Duration{"pend-a": 1, "pend-b": 2, "pend-c": 2, "pend-d": 2, "pend-e": 3}
	for id, d := range at {
		if _, err := repos.Entries.Create(ctx, newEntry(id, "article", id, id, "", suiteBase)); err != nil {
			t.Fatalf("Create %s: %v", id, err)
		}
		putDraft(t, repos, id, `{"title":"`+id+`"}`, suiteBase.Add(d*time.Minute))
	}
	seedEntry(t, repos, "pend-none")
	want := []string{"pend-e", "pend-d", "pend-c", "pend-b", "pend-a"}

	for _, limit := range []int{1, 2, 3, 10} {
		got := collectDrafts(t, repos.Drafts, "article", limit)
		ids := make([]string, len(got))
		for i, d := range got {
			ids[i] = d.EntryID
		}
		if !slices.Equal(ids, want) {
			t.Errorf("limit %d: ListDrafts order = %v, want %v", limit, ids, want)
		}
	}
	first, err := repos.Drafts.ListDrafts(ctx, content.DraftQuery{Type: "article", Limit: 10})
	if err != nil || len(first.Items) != len(want) || first.HasMore || first.NextCursor != "" {
		t.Fatalf("ListDrafts(limit 10) = %d items, has_more %v, next %q (err %v); want one complete page", len(first.Items), first.HasMore, first.NextCursor, err)
	}
	if d := first.Items[0]; d.Snapshot != `{"title":"pend-e"}` || !d.UpdatedAt.Equal(suiteBase.Add(3*time.Minute)) {
		t.Errorf("ListDrafts[0] = %+v, want pend-e's draft as stored", d)
	}
	p1, err := repos.Drafts.ListDrafts(ctx, content.DraftQuery{Type: "article", Limit: 2})
	if err != nil || p1.HasPrev {
		t.Fatalf("ListDrafts(first page) has_prev %v (err %v), want false", p1.HasPrev, err)
	}
	p2, err := repos.Drafts.ListDrafts(ctx, content.DraftQuery{Type: "article", Limit: 2, Cursor: p1.NextCursor})
	if err != nil || !p2.HasPrev {
		t.Errorf("ListDrafts(second page) has_prev %v (err %v), want true", p2.HasPrev, err)
	}
	if _, err := repos.Drafts.ListDrafts(ctx, content.DraftQuery{Type: "article", Cursor: "not a cursor"}); !errors.Is(err, sdk.ErrInvalidInput) {
		t.Errorf("ListDrafts(unreadable cursor) = %v, want ErrInvalidInput", err)
	}
}

// testDraftsListTypeScoped: ListDrafts returns only drafts whose entry is of
// the asked type; a type without drafts is an empty page.
func testDraftsListTypeScoped(t *testing.T, repos cms.Repositories) {
	requireWorkingCopy(t, repos)
	ctx := context.Background()
	article := seedEntry(t, repos, "scoped-article")
	page, err := repos.Entries.Create(ctx, newEntry(ids.MustGenerate(), "page", "scoped-page", "scoped-page", "", suiteBase))
	if err != nil {
		t.Fatalf("Create page: %v", err)
	}
	putDraft(t, repos, article.ID, "{}", suiteBase.Add(time.Minute))
	putDraft(t, repos, page.ID, "{}", suiteBase.Add(2*time.Minute))

	for typ, want := range map[string]string{"article": article.ID, "page": page.ID} {
		got := collectDrafts(t, repos.Drafts, typ, 10)
		if len(got) != 1 || got[0].EntryID != want {
			t.Errorf("ListDrafts(%s) = %+v, want only %s", typ, got, want)
		}
	}
	if got := collectDrafts(t, repos.Drafts, "landing", 10); len(got) != 0 {
		t.Errorf("ListDrafts(landing) = %+v, want none", got)
	}
}

// testRevisionsAppendAndList: revisions list newest first (created_at, then
// id), honor limit, stay scoped to their entry, keep a supplied ID verbatim
// and receive one when it is empty.
func testRevisionsAppendAndList(t *testing.T, repos cms.Repositories) {
	requireWorkingCopy(t, repos)
	ctx := context.Background()
	repo := repos.Revisions
	e, other := seedEntry(t, repos, "revised"), seedEntry(t, repos, "other")

	appendRev := func(entryID, id, snap string, at time.Time) content.Revision {
		t.Helper()
		r, err := repo.AppendRevision(ctx, content.Revision{ID: id, EntryID: entryID, Snapshot: snap, CreatedAt: at})
		if err != nil {
			t.Fatalf("AppendRevision %q: %v", snap, err)
		}
		return r
	}
	oldest := appendRev(e.ID, ids.MustGenerate(), "v1", suiteBase)
	middle := appendRev(e.ID, ids.MustGenerate(), exactText, suiteBase.Add(time.Hour))
	tieLow := appendRev(e.ID, "rev-a", "v3a", suiteBase.Add(2*time.Hour))
	tieHigh := appendRev(e.ID, "rev-b", "v3b", suiteBase.Add(2*time.Hour))
	appendRev(other.ID, ids.MustGenerate(), "elsewhere", suiteBase.Add(3*time.Hour))
	if tieLow.ID != "rev-a" {
		t.Errorf("supplied ID stored as %q, want rev-a", tieLow.ID)
	}
	assigned := appendRev(e.ID, "", "assigned", suiteBase.Add(-time.Hour))
	if assigned.ID == "" {
		t.Error("AppendRevision with an empty ID returned no ID")
	}

	all, err := repo.ListRevisions(ctx, e.ID, 0)
	if err != nil {
		t.Fatalf("ListRevisions: %v", err)
	}
	want := []string{tieHigh.ID, tieLow.ID, middle.ID, oldest.ID, assigned.ID}
	if len(all) != len(want) {
		t.Fatalf("ListRevisions returned %d, want %d: %+v", len(all), len(want), all)
	}
	for i, r := range all {
		if r.ID != want[i] {
			t.Errorf("ListRevisions[%d] = %s, want %s", i, r.ID, want[i])
		}
		if r.EntryID != e.ID {
			t.Errorf("ListRevisions[%d] belongs to %s", i, r.EntryID)
		}
	}
	if all[2].Snapshot != exactText || !all[2].CreatedAt.Equal(middle.CreatedAt) {
		t.Errorf("revision did not round-trip: %+v", all[2])
	}

	two, err := repo.ListRevisions(ctx, e.ID, 2)
	if err != nil || len(two) != 2 || two[0].ID != tieHigh.ID || two[1].ID != tieLow.ID {
		t.Errorf("ListRevisions(limit 2) = %+v (err %v)", two, err)
	}
	none, err := repo.ListRevisions(ctx, "no-such-entry", 0)
	if err != nil || none == nil || len(none) != 0 {
		t.Errorf("ListRevisions(unknown) = %v, %v; want an empty slice", none, err)
	}
	if _, err := repo.AppendRevision(ctx, content.Revision{EntryID: "no-such-entry", Snapshot: "{}", CreatedAt: suiteBase}); err == nil {
		t.Error("AppendRevision for a missing entry succeeded; the entry must exist")
	}
}

// testWorkingCopyCascades: deleting an entry deletes its draft (GetDraft,
// GetDrafts and ListDrafts no longer see it) and revisions, and nobody else's.
func testWorkingCopyCascades(t *testing.T, repos cms.Repositories) {
	requireWorkingCopy(t, repos)
	ctx := context.Background()
	gone, kept := seedEntry(t, repos, "gone"), seedEntry(t, repos, "kept")
	for _, e := range []content.Entry{gone, kept} {
		if _, err := repos.Drafts.PutDraft(ctx, content.Draft{EntryID: e.ID, Snapshot: "{}", UpdatedAt: suiteBase}, time.Time{}); err != nil {
			t.Fatalf("PutDraft: %v", err)
		}
		if _, err := repos.Revisions.AppendRevision(ctx, content.Revision{ID: ids.MustGenerate(), EntryID: e.ID, Snapshot: "{}", CreatedAt: suiteBase}); err != nil {
			t.Fatalf("AppendRevision: %v", err)
		}
	}
	if err := repos.Entries.Delete(ctx, gone.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := repos.Drafts.GetDraft(ctx, gone.ID); !errors.Is(err, sdk.ErrNotFound) {
		t.Errorf("draft survived its entry's delete (err %v)", err)
	}
	if got, err := repos.Drafts.GetDrafts(ctx, []string{gone.ID, kept.ID}); err != nil || len(got) != 1 || got[kept.ID].EntryID != kept.ID {
		t.Errorf("GetDrafts after the delete = %+v (err %v), want only the kept entry's draft", got, err)
	}
	if listed := collectDrafts(t, repos.Drafts, "article", 10); len(listed) != 1 || listed[0].EntryID != kept.ID {
		t.Errorf("ListDrafts after the delete = %+v, want only the kept entry's draft", listed)
	}
	if revs, err := repos.Revisions.ListRevisions(ctx, gone.ID, 0); err != nil || len(revs) != 0 {
		t.Errorf("revisions survived their entry's delete: %v (err %v)", revs, err)
	}
	if _, err := repos.Drafts.GetDraft(ctx, kept.ID); err != nil {
		t.Errorf("another entry's draft was deleted: %v", err)
	}
	if revs, _ := repos.Revisions.ListRevisions(ctx, kept.ID, 0); len(revs) != 1 {
		t.Errorf("another entry's revisions = %d, want 1", len(revs))
	}
}
