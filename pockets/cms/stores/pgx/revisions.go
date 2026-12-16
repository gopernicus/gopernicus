package pgx

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	pgxdb "github.com/gopernicus/gopernicus/integrations/datastores/pgxdb"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
)

// RevisionStore implements content.RevisionRepository over a PostgreSQL
// database.
type RevisionStore struct {
	db     *pgxdb.DB
	schema pgxdb.Schema
}

var _ content.RevisionRepository = (*RevisionStore)(nil)

// NewRevisionStore returns a RevisionStore backed by db.
func NewRevisionStore(db *pgxdb.DB, opts ...Option) *RevisionStore {
	return &RevisionStore{db: db, schema: newConfig(opts).schema}
}

// table renders name under the store's schema.
func (s *RevisionStore) table(name string) string { return s.schema.Table(name) }

// revisionRow is the store-local projection of an entry_revisions row.
type revisionRow struct {
	ID        string    `db:"id"`
	EntryID   string    `db:"entry_id"`
	Snapshot  string    `db:"snapshot"`
	CreatedAt time.Time `db:"created_at"`
}

// AppendRevision stores a revision; an empty ID takes the schema default.
func (s *RevisionStore) AppendRevision(ctx context.Context, r content.Revision) (content.Revision, error) {
	args := pgx.NamedArgs{"entry_id": r.EntryID, "snapshot": r.Snapshot, "created_at": r.CreatedAt.UTC()}
	if r.ID == "" {
		q := `INSERT INTO ` + s.table(entryRevisionsTable) + ` (entry_id, snapshot, created_at)
			VALUES (@entry_id, @snapshot, @created_at) RETURNING id`
		if err := s.db.QueryRow(ctx, q, args).Scan(&r.ID); err != nil {
			return content.Revision{}, pgxdb.MapError(err)
		}
		return r, nil
	}
	args["id"] = r.ID
	q := `INSERT INTO ` + s.table(entryRevisionsTable) + ` (id, entry_id, snapshot, created_at)
		VALUES (@id, @entry_id, @snapshot, @created_at)`
	if _, err := s.db.Exec(ctx, q, args); err != nil {
		return content.Revision{}, pgxdb.MapError(err)
	}
	return r, nil
}

// ListRevisions returns up to limit revisions of the entry, newest first.
func (s *RevisionStore) ListRevisions(ctx context.Context, entryID string, limit int) ([]content.Revision, error) {
	q := `SELECT id, entry_id, snapshot, created_at FROM ` + s.table(entryRevisionsTable) + `
		WHERE entry_id = @entry_id ORDER BY created_at DESC, id DESC`
	args := pgx.NamedArgs{"entry_id": entryID}
	if limit > 0 {
		q += ` LIMIT @limit`
		args["limit"] = limit
	}
	rows, err := s.db.Query(ctx, q, args)
	if err != nil {
		return nil, pgxdb.MapError(err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowToStructByName[revisionRow])
	if err != nil {
		return nil, pgxdb.MapError(err)
	}
	out := make([]content.Revision, 0, len(got))
	for _, r := range got {
		out = append(out, content.Revision{ID: r.ID, EntryID: r.EntryID, Snapshot: r.Snapshot, CreatedAt: r.CreatedAt.UTC()})
	}
	return out, nil
}
