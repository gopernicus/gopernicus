package pgx

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	pgxdb "github.com/gopernicus/gopernicus/integrations/datastores/pgxdb"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/sdk"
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

// GetDraft returns the entry's draft, or sdk.ErrNotFound.
func (s *DraftStore) GetDraft(ctx context.Context, entryID string) (content.Draft, error) {
	q := `SELECT entry_id, snapshot, updated_at FROM ` + s.table(entryDraftsTable) + ` WHERE entry_id = @entry_id`
	row, err := pgxdb.QueryOne[draftRow](ctx, s.db, q, pgx.NamedArgs{"entry_id": entryID})
	if err != nil {
		return content.Draft{}, err
	}
	return content.Draft{EntryID: row.EntryID, Snapshot: row.Snapshot, UpdatedAt: row.UpdatedAt.UTC()}, nil
}

// PutDraft creates or replaces the entry's draft.
func (s *DraftStore) PutDraft(ctx context.Context, d content.Draft) (content.Draft, error) {
	q := `INSERT INTO ` + s.table(entryDraftsTable) + ` (entry_id, snapshot, updated_at)
		VALUES (@entry_id, @snapshot, @updated_at)
		ON CONFLICT (entry_id) DO UPDATE SET snapshot = EXCLUDED.snapshot, updated_at = EXCLUDED.updated_at`
	args := pgx.NamedArgs{"entry_id": d.EntryID, "snapshot": d.Snapshot, "updated_at": d.UpdatedAt.UTC()}
	if _, err := s.db.Exec(ctx, q, args); err != nil {
		return content.Draft{}, pgxdb.MapError(err)
	}
	return d, nil
}

// DeleteDraft removes the entry's draft, or returns sdk.ErrNotFound.
func (s *DraftStore) DeleteDraft(ctx context.Context, entryID string) error {
	q := `DELETE FROM ` + s.table(entryDraftsTable) + ` WHERE entry_id = @entry_id`
	n, err := pgxdb.ExecAffecting(ctx, s.db, q, pgx.NamedArgs{"entry_id": entryID})
	if err != nil {
		return pgxdb.MapError(err)
	}
	if n == 0 {
		return sdk.ErrNotFound
	}
	return nil
}
