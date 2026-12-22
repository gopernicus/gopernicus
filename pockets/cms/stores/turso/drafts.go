package turso

import (
	"context"
	"errors"
	"time"

	tursodb "github.com/gopernicus/gopernicus/integrations/datastores/turso"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/sdk"
	"github.com/gopernicus/gopernicus/sdk/pkg/list"
)

// draftOrderFields and draftOrder page ListDrafts newest first, entry_id
// breaking ties.
var (
	draftOrderFields = map[string]list.OrderField{"updated_at": {Column: "updated_at"}}
	draftOrder       = list.NewOrder("updated_at", list.DESC)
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

func (r draftRow) toDomain() content.Draft {
	return content.Draft{EntryID: r.EntryID, Snapshot: r.Snapshot, UpdatedAt: r.UpdatedAt.Time}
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

// GetDrafts returns the drafts of the given entries keyed by entry id, in one
// query; entries without a draft are left out.
func (s *DraftStore) GetDrafts(ctx context.Context, entryIDs []string) (map[string]content.Draft, error) {
	out := map[string]content.Draft{}
	entryIDs = uniqueIDs(entryIDs)
	if len(entryIDs) == 0 {
		return out, nil
	}
	q := `SELECT entry_id, snapshot, updated_at FROM entry_drafts WHERE entry_id IN (` + placeholders(len(entryIDs)) + `)`
	rows, err := s.db.Query(ctx, q, anyArgs(entryIDs)...)
	if err != nil {
		return nil, tursodb.MapError(err)
	}
	defer rows.Close()
	for rows.Next() {
		row, err := tursodb.ScanStruct[draftRow](rows)
		if err != nil {
			return nil, err
		}
		out[row.EntryID] = row.toDomain()
	}
	return out, tursodb.MapError(rows.Err())
}

// ListDrafts returns a page of the drafts on entries of q.Type, newest first
// (updated_at, then entry_id, descending).
func (s *DraftStore) ListDrafts(ctx context.Context, q content.DraftQuery) (list.Page[content.Draft], error) {
	lq := tursodb.ListQuery[draftRow]{
		BaseSQL: `SELECT d.entry_id, d.snapshot, d.updated_at FROM entry_drafts d
			JOIN entries e ON e.id = d.entry_id WHERE e.type = ?`,
		Args:         []any{q.Type},
		OrderFields:  draftOrderFields,
		DefaultOrder: draftOrder,
		PK:           "entry_id",
		OrderValueOf: func(r draftRow, _ string) any { return r.UpdatedAt.Time },
		PKOf:         func(r draftRow) string { return r.EntryID },
	}
	page, err := tursodb.List(ctx, s.db, lq, list.Request{Cursor: q.Cursor, Limit: q.Limit})
	if err != nil {
		return list.Page[content.Draft]{}, err
	}
	return list.MapPage(page, draftRow.toDomain), nil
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
