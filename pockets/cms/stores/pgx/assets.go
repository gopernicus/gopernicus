package pgx

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	pgxdb "github.com/gopernicus/gopernicus/integrations/datastores/pgxdb"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/media"
	"github.com/gopernicus/gopernicus/sdk"
	"github.com/gopernicus/gopernicus/sdk/pkg/list"
)

// AssetStore implements media.AssetRepository (metadata) over a PostgreSQL
// database.
type AssetStore struct {
	db     *pgxdb.DB
	schema pgxdb.Schema
}

var _ media.AssetRepository = (*AssetStore)(nil)

// NewAssetStore returns an AssetStore backed by db.
func NewAssetStore(db *pgxdb.DB, opts ...Option) *AssetStore {
	return &AssetStore{db: db, schema: newConfig(opts).schema}
}

// table renders name under the store's schema — the one chokepoint every
// statement in this file goes through.
func (s *AssetStore) table(name string) string { return s.schema.Table(name) }

const assetColumns = "id, filename, content_type, size, storage_key, alt, width, height, created_at"

// assetRow is the store-local, db-tagged projection of an assets row.
type assetRow struct {
	ID          string    `db:"id"`
	Filename    string    `db:"filename"`
	ContentType string    `db:"content_type"`
	Size        int64     `db:"size"`
	StorageKey  string    `db:"storage_key"`
	Alt         string    `db:"alt"`
	Width       int       `db:"width"`
	Height      int       `db:"height"`
	CreatedAt   time.Time `db:"created_at"`
}

func (r assetRow) toDomain() media.Asset {
	return media.Asset{
		ID:          r.ID,
		Filename:    r.Filename,
		ContentType: r.ContentType,
		Size:        r.Size,
		StorageKey:  r.StorageKey,
		Alt:         r.Alt,
		Width:       r.Width,
		Height:      r.Height,
		CreatedAt:   r.CreatedAt.UTC(),
	}
}

// Create persists asset metadata.
func (s *AssetStore) Create(ctx context.Context, a media.Asset) (media.Asset, error) {
	args := pgx.NamedArgs{
		"filename":     a.Filename,
		"content_type": a.ContentType,
		"size":         a.Size,
		"storage_key":  a.StorageKey,
		"alt":          a.Alt,
		"width":        a.Width,
		"height":       a.Height,
		"created_at":   a.CreatedAt.UTC(),
	}
	// Empty ID → the sdk.DatabaseID strategy (amended D10): omit the id
	// column so the schema default generates the key, read back with RETURNING.
	if a.ID == "" {
		q := `INSERT INTO ` + s.table(assetsTable) + ` (filename, content_type, size, storage_key, alt, width, height, created_at)
			VALUES (@filename, @content_type, @size, @storage_key, @alt, @width, @height, @created_at)
			RETURNING id`
		if err := s.db.QueryRow(ctx, q, args).Scan(&a.ID); err != nil {
			return media.Asset{}, pgxdb.MapError(err)
		}
		return a, nil
	}
	q := `INSERT INTO ` + s.table(assetsTable) + ` (` + assetColumns + `)
		VALUES (@id, @filename, @content_type, @size, @storage_key, @alt, @width, @height, @created_at)`
	args["id"] = a.ID
	if _, err := s.db.Exec(ctx, q, args); err != nil {
		return media.Asset{}, err
	}
	return a, nil
}

// Get returns the asset with the given id, or sdk.ErrNotFound.
func (s *AssetStore) Get(ctx context.Context, id string) (media.Asset, error) {
	q := `SELECT ` + assetColumns + ` FROM ` + s.table(assetsTable) + ` WHERE id = @id`
	row, err := pgxdb.QueryOne[assetRow](ctx, s.db, q, pgx.NamedArgs{"id": id})
	if err != nil {
		return media.Asset{}, err
	}
	return row.toDomain(), nil
}

// List returns a page of the assets matching q, in the resolved order (default
// created_at DESC, id DESC); idx_assets_created (0027) is its access path.
func (s *AssetStore) List(ctx context.Context, q media.AssetQuery) (list.Page[media.Asset], error) {
	lq := pgxdb.ListQuery[assetRow]{
		BaseSQL:      `SELECT ` + assetColumns + ` FROM ` + s.table(assetsTable),
		OrderFields:  media.OrderFields,
		DefaultOrder: media.DefaultOrder,
		SearchFields: media.SearchFields,
		PK:           "id",
		OrderValueOf: func(r assetRow, _ string) any { return r.CreatedAt },
		PKOf:         func(r assetRow) string { return r.ID },
	}
	page, err := pgxdb.List(ctx, s.db, lq, q.Request)
	if err != nil {
		return list.Page[media.Asset]{}, err
	}
	return list.MapPage(page, assetRow.toDomain), nil
}

// GetMany returns the assets with the given ids, keyed by id.
func (s *AssetStore) GetMany(ctx context.Context, ids []string) (map[string]media.Asset, error) {
	out := map[string]media.Asset{}
	ids = uniqueIDs(ids)
	if len(ids) == 0 {
		return out, nil
	}
	q := `SELECT ` + assetColumns + ` FROM ` + s.table(assetsTable) + ` WHERE id = ANY(@ids::text[])`
	rows, err := s.db.Query(ctx, q, pgx.NamedArgs{"ids": ids})
	if err != nil {
		return nil, pgxdb.MapError(err)
	}
	assets, err := pgx.CollectRows(rows, pgx.RowToStructByName[assetRow])
	if err != nil {
		return nil, pgxdb.MapError(err)
	}
	for _, a := range assets {
		out[a.ID] = a.toDomain()
	}
	return out, nil
}

// UpdateAlt sets an asset's alt text.
func (s *AssetStore) UpdateAlt(ctx context.Context, id, alt string) (media.Asset, error) {
	n, err := pgxdb.ExecAffecting(ctx, s.db, `UPDATE `+s.table(assetsTable)+` SET alt = @alt WHERE id = @id`, pgx.NamedArgs{"alt": alt, "id": id})
	if err != nil {
		return media.Asset{}, pgxdb.MapError(err)
	}
	if n == 0 {
		return media.Asset{}, sdk.ErrNotFound
	}
	return s.Get(ctx, id)
}

// Delete removes asset metadata by id.
func (s *AssetStore) Delete(ctx context.Context, id string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM `+s.table(assetsTable)+` WHERE id = @id`, pgx.NamedArgs{"id": id})
	return err
}
