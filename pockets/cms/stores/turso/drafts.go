package turso

import (
	"context"
	"errors"
	"time"

	tursodb "github.com/gopernicus/gopernicus/integrations/datastores/turso"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/sdk"
)

// DraftStore implements content.DraftRepository over a libSQL database.
type DraftStore struct {
	db *tursodb.DB
}

var _ content.DraftRepository = (*DraftStore)(nil)

// NewDraftStore returns a DraftStore backed by db.
func NewDraftStore(db *tursodb.DB) *DraftStore {
	return &DraftStore{db: db}
}

// draftRow is the store-local projection of an entry_drafts row.
type draftRow struct {
	EntryID   string       `db:"entry_id"`
	Snapshot  string       `db:"snapshot"`
	UpdatedAt tursodb.Time `db:"updated_at"`
}

// GetDraft returns the entry's draft, or sdk.ErrNotFound.
func (s *DraftStore) GetDraft(ctx context.Context, entryID string) (content.Draft, error) {
	const q = `SELECT entry_id, snapshot, updated_at FROM entry_drafts WHERE entry_id = ?`
	row, err := tursodb.QueryOne[draftRow](ctx, s.db, q, entryID)
	if err != nil {
		return content.Draft{}, err
	}
	return content.Draft{EntryID: row.EntryID, Snapshot: row.Snapshot, UpdatedAt: row.UpdatedAt.Time}, nil
}

// PutDraft creates or replaces the entry's draft while it still carries the
// expected token (zero: no draft yet). Timestamps are stored as fixed-width
// text, so the draft returned is the draft stored.
func (s *DraftStore) PutDraft(ctx context.Context, d content.Draft, expected time.Time) (content.Draft, error) {
	var (
		n   int64
		err error
	)
	if expected.IsZero() {
		const q = `INSERT INTO entry_drafts (entry_id, snapshot, updated_at) VALUES (?, ?, ?)
			ON CONFLICT (entry_id) DO NOTHING`
		n, err = tursodb.ExecAffecting(ctx, s.db, q, d.EntryID, d.Snapshot, tursodb.FormatTime(d.UpdatedAt))
	} else {
		const q = `UPDATE entry_drafts SET snapshot = ?, updated_at = ? WHERE entry_id = ? AND updated_at = ?`
		n, err = tursodb.ExecAffecting(ctx, s.db, q, d.Snapshot, tursodb.FormatTime(d.UpdatedAt), d.EntryID, tursodb.FormatTime(expected))
	}
	if err != nil {
		return content.Draft{}, tursodb.MapError(err)
	}
	if n == 0 {
		return content.Draft{}, s.stale(ctx, d.EntryID)
	}
	d.UpdatedAt = d.UpdatedAt.UTC()
	return d, nil
}

// DeleteDraft removes the entry's draft while it still carries the expected
// token. With expected zero and no draft it returns sdk.ErrNotFound.
func (s *DraftStore) DeleteDraft(ctx context.Context, entryID string, expected time.Time) error {
	const q = `DELETE FROM entry_drafts WHERE entry_id = ? AND updated_at = ?`
	n, err := tursodb.ExecAffecting(ctx, s.db, q, entryID, tursodb.FormatTime(expected))
	if err != nil {
		return tursodb.MapError(err)
	}
	if n > 0 {
		return nil
	}
	err = s.stale(ctx, entryID)
	var stale *sdk.StaleError
	if expected.IsZero() && errors.As(err, &stale) && stale.CurrentUpdatedAt.IsZero() {
		return sdk.ErrNotFound
	}
	return err
}

// stale reports a conditional write that matched no row: *sdk.StaleError with
// the stored token, or token zero when the entry has no draft.
func (s *DraftStore) stale(ctx context.Context, entryID string) error {
	current, err := s.GetDraft(ctx, entryID)
	if errors.Is(err, sdk.ErrNotFound) {
		return &sdk.StaleError{}
	}
	if err != nil {
		return err
	}
	return &sdk.StaleError{CurrentUpdatedAt: current.UpdatedAt}
}
