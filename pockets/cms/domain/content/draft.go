package content

import (
	"context"
	"time"

	"github.com/gopernicus/gopernicus/sdk/pkg/list"
)

// Draft is an entry's pending working copy: at most one per entry. Saving a
// draft never changes what the public site shows; publishing applies it.
// Snapshot is the editable state as JSON, owned and encoded by the entry
// service. Stores keep it byte for byte.
type Draft struct {
	EntryID   string
	Snapshot  string
	UpdatedAt time.Time
}

// DraftQuery asks for one page of the drafts pending on entries of a type,
// newest first. Type is required.
type DraftQuery struct {
	Type string
	// Cursor is a previous page's NextCursor; empty is the first page.
	Cursor string
	// Limit is the page size; <= 0 is list.DefaultLimit, and it is capped at
	// list.MaxLimit.
	Limit int
}

// Revision is one published state of an entry, appended on publish and never
// changed. Snapshot uses the same encoding as Draft.Snapshot, so restoring a
// revision means copying its snapshot into a draft.
type Revision struct {
	ID        string
	EntryID   string
	Snapshot  string
	CreatedAt time.Time
}

// DraftRepository persists working copies. A draft belongs to its entry:
// deleting the entry deletes the draft.
type DraftRepository interface {
	// GetDraft returns the entry's draft, or sdk.ErrNotFound when it has none.
	GetDraft(ctx context.Context, entryID string) (Draft, error)

	// PutDraft creates or replaces the entry's draft, but only while the
	// stored draft still carries the token expected: its UpdatedAt, or the
	// zero time for "no draft yet". Otherwise it writes nothing and returns
	// *sdk.StaleError carrying the stored token (zero when there is no
	// draft). Tokens compare with time.Time.Equal at the store's precision.
	// The entry must exist. It returns the draft as stored.
	PutDraft(ctx context.Context, d Draft, expected time.Time) (Draft, error)

	// DeleteDraft removes the entry's draft while it still carries the token
	// expected. A draft with another token is kept and *sdk.StaleError
	// carries its token; expecting a draft that is gone is stale too (token
	// zero). With expected zero and no draft it returns sdk.ErrNotFound.
	DeleteDraft(ctx context.Context, entryID string, expected time.Time) error

	// GetDrafts returns the drafts of the given entries, keyed by entry id.
	// An entry without a draft, or an id that matches no entry, is left out
	// (never an error); an empty entryIDs returns an empty map.
	GetDrafts(ctx context.Context, entryIDs []string) (map[string]Draft, error)

	// ListDrafts returns a cursor-paginated page of the drafts whose entry is
	// of type q.Type, newest first: UpdatedAt, then EntryID, descending, so a
	// page boundary inside equal timestamps neither repeats nor skips a draft.
	// A cursor from another order field starts at the first page; an
	// unreadable one is sdk.ErrInvalidInput.
	ListDrafts(ctx context.Context, q DraftQuery) (list.Page[Draft], error)
}

// RevisionRepository persists published states. Revisions belong to their
// entry: deleting the entry deletes them.
type RevisionRepository interface {
	// AppendRevision stores a new revision. An empty ID is assigned by the
	// store; a supplied ID is stored verbatim. The entry must exist.
	AppendRevision(ctx context.Context, r Revision) (Revision, error)

	// ListRevisions returns up to limit revisions of the entry, newest first
	// (created_at, then id, descending). limit <= 0 returns them all. An entry
	// without revisions returns an empty slice.
	ListRevisions(ctx context.Context, entryID string, limit int) ([]Revision, error)
}
