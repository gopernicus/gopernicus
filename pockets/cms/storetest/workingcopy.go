package storetest

import (
	"context"
	"errors"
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
	if _, err := repo.PutDraft(ctx, first); err != nil {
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
	if _, err := repo.PutDraft(ctx, second); err != nil {
		t.Fatalf("PutDraft again: %v", err)
	}
	if got, _ := repo.GetDraft(ctx, e.ID); got.Snapshot != second.Snapshot || !got.UpdatedAt.Equal(second.UpdatedAt) {
		t.Errorf("second PutDraft did not replace the draft: %+v", got)
	}

	if err := repo.DeleteDraft(ctx, e.ID); err != nil {
		t.Fatalf("DeleteDraft: %v", err)
	}
	if _, err := repo.GetDraft(ctx, e.ID); !errors.Is(err, sdk.ErrNotFound) {
		t.Errorf("GetDraft after delete = %v, want ErrNotFound", err)
	}
	if err := repo.DeleteDraft(ctx, e.ID); !errors.Is(err, sdk.ErrNotFound) {
		t.Errorf("DeleteDraft(absent) = %v, want ErrNotFound", err)
	}
	if _, err := repo.PutDraft(ctx, content.Draft{EntryID: "no-such-entry", Snapshot: "{}", UpdatedAt: suiteBase}); err == nil {
		t.Error("PutDraft for a missing entry succeeded; the entry must exist")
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

// testWorkingCopyCascades: deleting an entry deletes its draft and revisions,
// and nobody else's.
func testWorkingCopyCascades(t *testing.T, repos cms.Repositories) {
	requireWorkingCopy(t, repos)
	ctx := context.Background()
	gone, kept := seedEntry(t, repos, "gone"), seedEntry(t, repos, "kept")
	for _, e := range []content.Entry{gone, kept} {
		if _, err := repos.Drafts.PutDraft(ctx, content.Draft{EntryID: e.ID, Snapshot: "{}", UpdatedAt: suiteBase}); err != nil {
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
