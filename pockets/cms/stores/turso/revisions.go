package turso

import (
	"context"

	tursodb "github.com/gopernicus/gopernicus/integrations/datastores/turso"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
)

// RevisionStore implements content.RevisionRepository over a libSQL database.
type RevisionStore struct {
	db *tursodb.DB
}

var _ content.RevisionRepository = (*RevisionStore)(nil)

// NewRevisionStore returns a RevisionStore backed by db.
func NewRevisionStore(db *tursodb.DB) *RevisionStore {
	return &RevisionStore{db: db}
}

// revisionRow is the store-local projection of an entry_revisions row.
type revisionRow struct {
	ID        string       `db:"id"`
	EntryID   string       `db:"entry_id"`
	Snapshot  string       `db:"snapshot"`
	CreatedAt tursodb.Time `db:"created_at"`
}

// AppendRevision stores a revision; an empty ID takes the schema default.
func (s *RevisionStore) AppendRevision(ctx context.Context, r content.Revision) (content.Revision, error) {
	if r.ID == "" {
		const q = `INSERT INTO entry_revisions (entry_id, snapshot, created_at) VALUES (?, ?, ?) RETURNING id`
		if err := s.db.QueryRow(ctx, q, r.EntryID, r.Snapshot, tursodb.FormatTime(r.CreatedAt)).Scan(&r.ID); err != nil {
			return content.Revision{}, tursodb.MapError(err)
		}
		return r, nil
	}
	const q = `INSERT INTO entry_revisions (id, entry_id, snapshot, created_at) VALUES (?, ?, ?, ?)`
	if _, err := s.db.Exec(ctx, q, r.ID, r.EntryID, r.Snapshot, tursodb.FormatTime(r.CreatedAt)); err != nil {
		return content.Revision{}, tursodb.MapError(err)
	}
	return r, nil
}

// ListRevisions returns up to limit revisions of the entry, newest first.
func (s *RevisionStore) ListRevisions(ctx context.Context, entryID string, limit int) ([]content.Revision, error) {
	q := `SELECT id, entry_id, snapshot, created_at FROM entry_revisions WHERE entry_id = ?
		ORDER BY created_at DESC, id DESC`
	args := []any{entryID}
	if limit > 0 {
		q += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := s.db.Query(ctx, q, args...)
	if err != nil {
		return nil, tursodb.MapError(err)
	}
	defer rows.Close()
	out := []content.Revision{}
	for rows.Next() {
		row, err := tursodb.ScanStruct[revisionRow](rows)
		if err != nil {
			return nil, err
		}
		out = append(out, content.Revision{ID: row.ID, EntryID: row.EntryID, Snapshot: row.Snapshot, CreatedAt: row.CreatedAt.Time})
	}
	return out, tursodb.MapError(rows.Err())
}
