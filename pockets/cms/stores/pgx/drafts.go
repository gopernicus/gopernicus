package pgx

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	pgxdb "github.com/gopernicus/gopernicus/integrations/datastores/pgxdb"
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

// DraftStore implements content.DraftRepository over a PostgreSQL database.
type DraftStore struct {
	db     *pgxdb.DB
	schema pgxdb.Schema
}

var _ content.DraftRepository = (*DraftStore)(nil)

// NewDraftStore returns a DraftStore backed by db.
func NewDraftStore(db *pgxdb.DB, opts ...Option) *DraftStore {
	return &DraftStore{db: db, schema: newConfig(opts).schema}
}

// table renders name under the store's schema.
func (s *DraftStore) table(name string) string { return s.schema.Table(name) }

// draftRow is the store-local projection of an entry_drafts row.
type draftRow struct {
	EntryID   string    `db:"entry_id"`
	Snapshot  string    `db:"snapshot"`
	UpdatedAt time.Time `db:"updated_at"`
}

func (r draftRow) toDomain() content.Draft {
	return content.Draft{EntryID: r.EntryID, Snapshot: r.Snapshot, UpdatedAt: r.UpdatedAt.UTC()}
}

// GetDraft returns the entry's draft, or sdk.ErrNotFound.
func (s *DraftStore) GetDraft(ctx context.Context, entryID string) (content.Draft, error) {
	q := `SELECT entry_id, snapshot, updated_at FROM ` + s.table(entryDraftsTable) + ` WHERE entry_id = @entry_id`
	row, err := pgxdb.QueryOne[draftRow](ctx, s.db, q, pgx.NamedArgs{"entry_id": entryID})
	if err != nil {
		return content.Draft{}, err
	}
	return content.Draft{EntryID: row.EntryID, Snapshot: row.Snapshot, UpdatedAt: row.UpdatedAt.UTC()}, nil
}

// PutDraft creates or replaces the entry's draft while it still carries the
// expected token (zero: no draft yet), and returns the row as stored.
func (s *DraftStore) PutDraft(ctx context.Context, d content.Draft, expected time.Time) (content.Draft, error) {
	var q string
	args := pgx.NamedArgs{"entry_id": d.EntryID, "snapshot": d.Snapshot, "updated_at": d.UpdatedAt.UTC()}
	if expected.IsZero() {
		q = `INSERT INTO ` + s.table(entryDraftsTable) + ` (entry_id, snapshot, updated_at)
			VALUES (@entry_id, @snapshot, @updated_at)
			ON CONFLICT (entry_id) DO NOTHING
			RETURNING entry_id, snapshot, updated_at`
	} else {
		q = `UPDATE ` + s.table(entryDraftsTable) + ` SET snapshot = @snapshot, updated_at = @updated_at
			WHERE entry_id = @entry_id AND updated_at = @expected
			RETURNING entry_id, snapshot, updated_at`
		args["expected"] = expected.UTC()
	}
	row, err := pgxdb.QueryOne[draftRow](ctx, s.db, q, args)
	if errors.Is(err, sdk.ErrNotFound) {
		return content.Draft{}, s.stale(ctx, d.EntryID)
	}
	if err != nil {
		return content.Draft{}, err
	}
	return content.Draft{EntryID: row.EntryID, Snapshot: row.Snapshot, UpdatedAt: row.UpdatedAt.UTC()}, nil
}

// DeleteDraft removes the entry's draft while it still carries the expected
// token. With expected zero and no draft it returns sdk.ErrNotFound.
func (s *DraftStore) DeleteDraft(ctx context.Context, entryID string, expected time.Time) error {
	q := `DELETE FROM ` + s.table(entryDraftsTable) + ` WHERE entry_id = @entry_id AND updated_at = @expected`
	n, err := pgxdb.ExecAffecting(ctx, s.db, q, pgx.NamedArgs{"entry_id": entryID, "expected": expected.UTC()})
	if err != nil {
		return pgxdb.MapError(err)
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
	q := `SELECT entry_id, snapshot, updated_at FROM ` + s.table(entryDraftsTable) + ` WHERE entry_id = ANY(@ids::text[])`
	rows, err := s.db.Query(ctx, q, pgx.NamedArgs{"ids": entryIDs})
	if err != nil {
		return nil, pgxdb.MapError(err)
	}
	drafts, err := pgx.CollectRows(rows, pgx.RowToStructByName[draftRow])
	if err != nil {
		return nil, pgxdb.MapError(err)
	}
	for _, r := range drafts {
		out[r.EntryID] = r.toDomain()
	}
	return out, nil
}

// ListDrafts returns a page of the drafts on entries of q.Type, newest first
// (updated_at, then entry_id, descending).
func (s *DraftStore) ListDrafts(ctx context.Context, q content.DraftQuery) (list.Page[content.Draft], error) {
	lq := pgxdb.ListQuery[draftRow]{
		BaseSQL: `SELECT d.entry_id, d.snapshot, d.updated_at FROM ` + s.table(entryDraftsTable) + ` d
			JOIN ` + s.table(entriesTable) + ` e ON e.id = d.entry_id WHERE e.type = @type`,
		Args:         pgx.NamedArgs{"type": q.Type},
		OrderFields:  draftOrderFields,
		DefaultOrder: draftOrder,
		PK:           "entry_id",
		OrderValueOf: func(r draftRow, _ string) any { return r.UpdatedAt },
		PKOf:         func(r draftRow) string { return r.EntryID },
	}
	page, err := pgxdb.List(ctx, s.db, lq, list.Request{Cursor: q.Cursor, Limit: q.Limit})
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
