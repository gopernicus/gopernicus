package pgx

import (
	"context"
	"time"

	"github.com/gopernicus/gopernicus/sdk"

	"github.com/jackc/pgx/v5"

	pgxdb "github.com/gopernicus/gopernicus/integrations/datastores/pgxdb"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/sdk/pkg/list"
)

// EntryStore implements content.EntryRepository over a PostgreSQL database. It is
// the single content store on the frozen spine: Create/Update write the spine
// row and replace the entry's entry_fields rows in one Tx; Get loads spine +
// fields (coerced via kind) + terms; List/ListByTerm query indexed spine
// columns. One store replaces the former PostStore + PageStore.
type EntryStore struct {
	db     *pgxdb.DB
	schema pgxdb.Schema
}

var _ content.EntryRepository = (*EntryStore)(nil)

// NewEntryStore returns an EntryStore backed by db.
func NewEntryStore(db *pgxdb.DB, opts ...Option) *EntryStore {
	return &EntryStore{db: db, schema: newConfig(opts).schema}
}

// table renders name under the store's schema — the one chokepoint every
// statement in this file goes through.
func (s *EntryStore) table(name string) string { return s.schema.Table(name) }

const entryColumns = "id, type, slug, title, status, body, excerpt, author, template, parent_id, menu_order, published_at, created_at, updated_at"

// entryRow is the store-local, db-tagged projection of an entries spine row that
// pgx.RowToStructByName scans into; toDomain maps it to the persistence-free
// domain entity (fields + terms hydrate separately).
type entryRow struct {
	ID          string     `db:"id"`
	Type        string     `db:"type"`
	Slug        string     `db:"slug"`
	Title       string     `db:"title"`
	Status      string     `db:"status"`
	Body        string     `db:"body"`
	Excerpt     string     `db:"excerpt"`
	Author      string     `db:"author"`
	Template    string     `db:"template"`
	ParentID    string     `db:"parent_id"`
	MenuOrder   int        `db:"menu_order"`
	PublishedAt *time.Time `db:"published_at"`
	CreatedAt   time.Time  `db:"created_at"`
	UpdatedAt   time.Time  `db:"updated_at"`
}

func (r entryRow) toDomain() content.Entry {
	return content.Entry{
		ID:          r.ID,
		Type:        r.Type,
		Slug:        r.Slug,
		Title:       r.Title,
		Status:      content.Status(r.Status),
		Body:        r.Body,
		Excerpt:     r.Excerpt,
		Author:      r.Author,
		Template:    r.Template,
		ParentID:    r.ParentID,
		MenuOrder:   r.MenuOrder,
		PublishedAt: pgxdb.FromNullTimePtr(r.PublishedAt),
		CreatedAt:   r.CreatedAt.UTC(),
		UpdatedAt:   r.UpdatedAt.UTC(),
	}
}

// fieldRow is the store-local, db-tagged projection of an entry_fields row.
type fieldRow struct {
	Key   string `db:"key"`
	Kind  string `db:"kind"`
	Value string `db:"value"`
}

// entryFieldRow is a fieldRow with its entry, for batched loads.
type entryFieldRow struct {
	EntryID string `db:"entry_id"`
	Key     string `db:"key"`
	Kind    string `db:"kind"`
	Value   string `db:"value"`
}

// Create persists a new entry and its custom fields in one transaction.
func (s *EntryStore) Create(ctx context.Context, e content.Entry) (content.Entry, error) {
	err := s.db.InTx(ctx, func(tx *pgxdb.Tx) error {
		args := pgx.NamedArgs{
			"type":         e.Type,
			"slug":         e.Slug,
			"title":        e.Title,
			"status":       string(e.Status),
			"body":         e.Body,
			"excerpt":      e.Excerpt,
			"author":       e.Author,
			"template":     e.Template,
			"parent_id":    e.ParentID,
			"menu_order":   e.MenuOrder,
			"published_at": pgxdb.NullTimePtr(e.PublishedAt),
			"created_at":   e.CreatedAt.UTC(),
			"updated_at":   e.UpdatedAt.UTC(),
		}
		// Empty ID → the sdk.DatabaseID strategy (amended D10): omit the id
		// column so the schema default generates the key, read back with RETURNING.
		// The generated key must be assigned before writeFields writes the child rows.
		if e.ID == "" {
			q := `INSERT INTO ` + s.table(entriesTable) + ` (type, slug, title, status, body, excerpt, author, template, parent_id, menu_order, published_at, created_at, updated_at)
				VALUES (@type, @slug, @title, @status, @body, @excerpt, @author, @template, @parent_id, @menu_order, @published_at, @created_at, @updated_at)
				RETURNING id`
			if err := tx.QueryRow(ctx, q, args).Scan(&e.ID); err != nil {
				return err
			}
			return s.writeFields(ctx, tx, e.ID, e.Fields)
		}
		q := `INSERT INTO ` + s.table(entriesTable) + ` (` + entryColumns + `)
			VALUES (@id, @type, @slug, @title, @status, @body, @excerpt, @author, @template, @parent_id, @menu_order, @published_at, @created_at, @updated_at)`
		args["id"] = e.ID
		if _, err := tx.Exec(ctx, q, args); err != nil {
			return err
		}
		return s.writeFields(ctx, tx, e.ID, e.Fields)
	})
	if err != nil {
		return content.Entry{}, pgxdb.MapError(err)
	}
	return e, nil
}

// Update persists changes to the entry with the given id, replacing its custom
// fields, in one transaction.
func (s *EntryStore) Update(ctx context.Context, id string, e content.Entry) (content.Entry, error) {
	err := s.db.InTx(ctx, func(tx *pgxdb.Tx) error {
		q := `UPDATE ` + s.table(entriesTable) + `
			SET type = @type, slug = @slug, title = @title, status = @status, body = @body,
				excerpt = @excerpt, author = @author, template = @template, parent_id = @parent_id,
				menu_order = @menu_order, published_at = @published_at, updated_at = @updated_at
			WHERE id = @id`
		n, err := pgxdb.ExecAffecting(ctx, tx, q, pgx.NamedArgs{
			"type":         e.Type,
			"slug":         e.Slug,
			"title":        e.Title,
			"status":       string(e.Status),
			"body":         e.Body,
			"excerpt":      e.Excerpt,
			"author":       e.Author,
			"template":     e.Template,
			"parent_id":    e.ParentID,
			"menu_order":   e.MenuOrder,
			"published_at": pgxdb.NullTimePtr(e.PublishedAt),
			"updated_at":   e.UpdatedAt.UTC(),
			"id":           id,
		})
		if err != nil {
			return err
		}
		if n == 0 {
			return sdk.ErrNotFound
		}
		if _, err := tx.Exec(ctx, "DELETE FROM "+s.table(entryFieldsTable)+" WHERE entry_id = @entry_id", pgx.NamedArgs{"entry_id": id}); err != nil {
			return err
		}
		return s.writeFields(ctx, tx, id, e.Fields)
	})
	if err != nil {
		return content.Entry{}, pgxdb.MapError(err)
	}
	return e, nil
}

// Get returns the entry with the given id — spine, fields, and term IDs.
func (s *EntryStore) Get(ctx context.Context, id string) (content.Entry, error) {
	q := `SELECT ` + entryColumns + ` FROM ` + s.table(entriesTable) + ` WHERE id = @id`
	row, err := pgxdb.QueryOne[entryRow](ctx, s.db, q, pgx.NamedArgs{"id": id})
	if err != nil {
		return content.Entry{}, err
	}
	return s.hydrate(ctx, row.toDomain())
}

// GetMany returns the entries with the given ids — spine and fields, no term
// IDs — keyed by id, in two queries.
func (s *EntryStore) GetMany(ctx context.Context, ids []string) (map[string]content.Entry, error) {
	out := map[string]content.Entry{}
	ids = uniqueIDs(ids)
	if len(ids) == 0 {
		return out, nil
	}
	args := pgx.NamedArgs{"ids": ids}
	rows, err := s.db.Query(ctx, `SELECT `+entryColumns+` FROM `+s.table(entriesTable)+` WHERE id = ANY(@ids::text[])`, args)
	if err != nil {
		return nil, pgxdb.MapError(err)
	}
	spines, err := pgx.CollectRows(rows, pgx.RowToStructByName[entryRow])
	if err != nil {
		return nil, pgxdb.MapError(err)
	}
	for _, r := range spines {
		e := r.toDomain()
		e.Fields = content.Fields{}
		out[e.ID] = e
	}
	q := `SELECT entry_id, key, kind, value FROM ` + s.table(entryFieldsTable) + ` WHERE entry_id = ANY(@ids::text[]) ORDER BY entry_id, key, ordinal`
	frows, err := s.db.Query(ctx, q, args)
	if err != nil {
		return nil, pgxdb.MapError(err)
	}
	fields, err := pgx.CollectRows(frows, pgx.RowToStructByName[entryFieldRow])
	if err != nil {
		return nil, pgxdb.MapError(err)
	}
	for _, f := range fields {
		if e, ok := out[f.EntryID]; ok {
			e.Fields[f.Key] = content.Value{Kind: content.FieldKind(f.Kind), Raw: f.Value}
		}
	}
	return out, nil
}

// GetBySlug returns the entry with the given slug, whatever its type.
func (s *EntryStore) GetBySlug(ctx context.Context, slug string) (content.Entry, error) {
	q := `SELECT ` + entryColumns + ` FROM ` + s.table(entriesTable) + ` WHERE slug = @slug`
	row, err := pgxdb.QueryOne[entryRow](ctx, s.db, q, pgx.NamedArgs{"slug": slug})
	if err != nil {
		return content.Entry{}, err
	}
	return s.hydrate(ctx, row.toDomain())
}

// Delete removes the entry; its fields and terms cascade.
func (s *EntryStore) Delete(ctx context.Context, id string) error {
	n, err := pgxdb.ExecAffecting(ctx, s.db, "DELETE FROM "+s.table(entriesTable)+" WHERE id = @id", pgx.NamedArgs{"id": id})
	if err != nil {
		return pgxdb.MapError(err)
	}
	if n == 0 {
		return sdk.ErrNotFound
	}
	return nil
}

// List returns a page of entries matching q, in the resolved order (default
// created_at DESC, id DESC).
func (s *EntryStore) List(ctx context.Context, q content.EntryQuery) (list.Page[content.Entry], error) {
	typ, err := q.ListType()
	if err != nil {
		return list.Page[content.Entry]{}, err
	}
	where, args := s.entryFilter(" WHERE type = @type", pgx.NamedArgs{"type": typ}, q, "")
	return s.listPage(ctx, where, args, q.Request)
}

// ListByTerm returns a page of entries matching q that are associated with
// termID, across q.TermTypes, in the resolved order.
// Over a type set, term_id (idx_entry_terms_term) drives the plan, so the sort
// is bounded by one term's entries; 0019 (type, created_at, id) stays as is.
func (s *EntryStore) ListByTerm(ctx context.Context, termID string, q content.EntryQuery) (list.Page[content.Entry], error) {
	types, err := q.TermTypes()
	if err != nil {
		return list.Page[content.Entry]{}, err
	}
	pred, args := " WHERE type = ANY(@types::text[])", pgx.NamedArgs{"types": types}
	if len(types) == 1 {
		pred, args = " WHERE type = @type", pgx.NamedArgs{"type": types[0]}
	}
	where, args := s.entryFilter(pred, args, q, termID)
	return s.listPage(ctx, where, args, q.Request)
}

// entryFilter appends the optional term and status filters to the type
// predicate where (whose args seed args) — never string concatenation of
// values. The list helper's keyset builder appends its predicate with AND;
// the count wrap reuses the same fragment and args.
func (s *EntryStore) entryFilter(where string, args pgx.NamedArgs, q content.EntryQuery, termID string) (string, pgx.NamedArgs) {
	if termID != "" {
		where += " AND id IN (SELECT entry_id FROM " + s.table(entryTermsTable) + " WHERE term_id = @term_id)"
		args["term_id"] = termID
	}
	if q.Status != "" {
		where += " AND status = @status"
		args["status"] = string(q.Status)
	}
	return where, args
}

// listPage runs the paginated spine query via pgxdb.List over the entry row
// struct, then hydrates fields + terms for the rows on this page only.
func (s *EntryStore) listPage(ctx context.Context, where string, args pgx.NamedArgs, req list.Request) (list.Page[content.Entry], error) {
	lq := pgxdb.ListQuery[entryRow]{
		BaseSQL:      `SELECT ` + entryColumns + ` FROM ` + s.table(entriesTable) + where,
		Args:         args,
		OrderFields:  content.OrderFields,
		DefaultOrder: content.DefaultOrder,
		SearchFields: content.SearchFields,
		PK:           "id",
		OrderValueOf: func(r entryRow, _ string) any { return r.CreatedAt },
		PKOf:         func(r entryRow) string { return r.ID },
	}
	page, err := pgxdb.List(ctx, s.db, lq, req)
	if err != nil {
		return list.Page[content.Entry]{}, err
	}
	domainPage := list.MapPage(page, entryRow.toDomain)

	for i := range domainPage.Items {
		if domainPage.Items[i].Fields, err = s.loadFields(ctx, domainPage.Items[i].ID); err != nil {
			return list.Page[content.Entry]{}, err
		}
		if domainPage.Items[i].TermIDs, err = s.loadTermIDs(ctx, domainPage.Items[i].ID); err != nil {
			return list.Page[content.Entry]{}, err
		}
	}
	return domainPage, nil
}

// SetTerms replaces the entry's tag associations in a single transaction — a
// DELETE of the prior rows and one UNNEST insert of the new set. Links to a
// term of another kind (the retired category) are kept, so the insert skips
// one it already holds.
func (s *EntryStore) SetTerms(ctx context.Context, entryID string, termIDs []string) error {
	return s.db.InTx(ctx, func(tx *pgxdb.Tx) error {
		if _, err := tx.Exec(ctx, "DELETE FROM "+s.table(entryTermsTable)+" WHERE entry_id = @entry_id AND "+s.notOtherKind(), pgx.NamedArgs{"entry_id": entryID}); err != nil {
			return err
		}
		if len(termIDs) == 0 {
			return nil
		}
		q := `INSERT INTO ` + s.table(entryTermsTable) + ` (entry_id, term_id)
			SELECT @entry_id, term_id FROM UNNEST(@term_ids::text[]) AS a(term_id)
			ON CONFLICT DO NOTHING`
		_, err := tx.Exec(ctx, q, pgx.NamedArgs{"entry_id": entryID, "term_ids": termIDs})
		return err
	})
}

// hydrate loads an entry's fields and term IDs onto e.
func (s *EntryStore) hydrate(ctx context.Context, e content.Entry) (content.Entry, error) {
	var err error
	if e.Fields, err = s.loadFields(ctx, e.ID); err != nil {
		return content.Entry{}, err
	}
	if e.TermIDs, err = s.loadTermIDs(ctx, e.ID); err != nil {
		return content.Entry{}, err
	}
	return e, nil
}

// loadFields returns the custom fields for entryID, tagged with their stored
// kind. Repeater ordinals are deferred, so flat fields are keyed by key.
func (s *EntryStore) loadFields(ctx context.Context, entryID string) (content.Fields, error) {
	q := `SELECT key, kind, value FROM ` + s.table(entryFieldsTable) + ` WHERE entry_id = @entry_id ORDER BY key, ordinal`
	rows, err := s.db.Query(ctx, q, pgx.NamedArgs{"entry_id": entryID})
	if err != nil {
		return nil, pgxdb.MapError(err)
	}
	frows, err := pgx.CollectRows(rows, pgx.RowToStructByName[fieldRow])
	if err != nil {
		return nil, pgxdb.MapError(err)
	}
	fields := content.Fields{}
	for _, f := range frows {
		fields[f.Key] = content.Value{Kind: content.FieldKind(f.Kind), Raw: f.Value}
	}
	return fields, nil
}

// loadTermIDs returns the tag IDs associated with entryID; links to a term of
// another kind are not read.
func (s *EntryStore) loadTermIDs(ctx context.Context, entryID string) ([]string, error) {
	q := `SELECT term_id FROM ` + s.table(entryTermsTable) + ` WHERE entry_id = @entry_id AND ` + s.notOtherKind() + ` ORDER BY term_id`
	rows, err := s.db.Query(ctx, q, pgx.NamedArgs{"entry_id": entryID})
	if err != nil {
		return nil, pgxdb.MapError(err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, pgxdb.MapError(err)
	}
	return ids, nil
}

// notOtherKind is the entry_terms predicate that leaves out links to a term
// of a kind other than tag (the retired category). A link to no term row
// passes, as before.
func (s *EntryStore) notOtherKind() string {
	return "term_id NOT IN (SELECT id FROM " + s.table(termsTable) + " WHERE kind <> 'tag')"
}

// writeFields inserts the entry's custom fields as one UNNEST statement. Callers
// run it inside the same Tx as the spine write (and after deleting prior rows on
// update). Flat fields use ordinal 0 (repeaters deferred).
func (s *EntryStore) writeFields(ctx context.Context, tx *pgxdb.Tx, entryID string, fields content.Fields) error {
	if len(fields) == 0 {
		return nil
	}
	keys := make([]string, 0, len(fields))
	kinds := make([]string, 0, len(fields))
	values := make([]string, 0, len(fields))
	for key, v := range fields {
		keys = append(keys, key)
		kinds = append(kinds, string(v.Kind))
		values = append(values, v.Raw)
	}
	q := `INSERT INTO ` + s.table(entryFieldsTable) + ` (entry_id, key, kind, value, ordinal)
		SELECT @entry_id, key, kind, value, 0
		FROM UNNEST(@keys::text[], @kinds::text[], @values::text[]) AS f(key, kind, value)`
	_, err := tx.Exec(ctx, q, pgx.NamedArgs{
		"entry_id": entryID,
		"keys":     keys,
		"kinds":    kinds,
		"values":   values,
	})
	return err
}
