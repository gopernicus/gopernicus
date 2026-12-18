package content

import (
	"context"
	"time"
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
