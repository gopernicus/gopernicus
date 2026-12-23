package turso

import (
	"context"

	tursodb "github.com/gopernicus/gopernicus/integrations/datastores/turso"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/media"
	"github.com/gopernicus/gopernicus/sdk"
	"github.com/gopernicus/gopernicus/sdk/pkg/list"
)

// AssetStore implements media.AssetRepository (metadata) over a libSQL database.
type AssetStore struct {
	db *tursodb.DB
}

var _ media.AssetRepository = (*AssetStore)(nil)

// NewAssetStore returns an AssetStore backed by db.
func NewAssetStore(db *tursodb.DB) *AssetStore {
	return &AssetStore{db: db}
}

const assetColumns = "id, filename, content_type, size, storage_key, alt, width, height, created_at"

// assetRow is the store-local, db-tagged projection of an assets row.
type assetRow struct {
	ID          string       `db:"id"`
	Filename    string       `db:"filename"`
	ContentType string       `db:"content_type"`
	Size        int64        `db:"size"`
	StorageKey  string       `db:"storage_key"`
	Alt         string       `db:"alt"`
	Width       int          `db:"width"`
	Height      int          `db:"height"`
	CreatedAt   tursodb.Time `db:"created_at"`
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
		CreatedAt:   r.CreatedAt.Time,
	}
}

// Create persists asset metadata.
func (s *AssetStore) Create(ctx context.Context, a media.Asset) (media.Asset, error) {
	// Empty ID → the sdk.DatabaseID strategy (amended D10): omit the id
	// column so the schema default generates the key, read back with RETURNING.
	if a.ID == "" {
		const q = `INSERT INTO assets (filename, content_type, size, storage_key, alt, width, height, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`
		if err := s.db.QueryRow(ctx, q,
			a.Filename, a.ContentType, a.Size, a.StorageKey, a.Alt, a.Width, a.Height,
			tursodb.FormatTime(a.CreatedAt),
		).Scan(&a.ID); err != nil {
			return media.Asset{}, tursodb.MapError(err)
		}
		return a, nil
	}
	const q = `INSERT INTO assets (` + assetColumns + `) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`
	_, err := s.db.Exec(ctx, q,
		a.ID, a.Filename, a.ContentType, a.Size, a.StorageKey, a.Alt, a.Width, a.Height,
		tursodb.FormatTime(a.CreatedAt),
	)
	if err != nil {
		return media.Asset{}, err
	}
	return a, nil
}

// Get returns the asset with the given id, or sdk.ErrNotFound.
func (s *AssetStore) Get(ctx context.Context, id string) (media.Asset, error) {
	const q = `SELECT ` + assetColumns + ` FROM assets WHERE id = ?`
	row, err := tursodb.QueryOne[assetRow](ctx, s.db, q, id)
	if err != nil {
		return media.Asset{}, err
	}
	return row.toDomain(), nil
}

// List returns a page of the assets matching q, in the resolved order (default
// created_at DESC, id DESC); idx_assets_created (0027) is its access path.
func (s *AssetStore) List(ctx context.Context, q media.AssetQuery) (list.Page[media.Asset], error) {
	lq := tursodb.ListQuery[assetRow]{
		BaseSQL:      `SELECT ` + assetColumns + ` FROM assets`,
		OrderFields:  media.OrderFields,
		DefaultOrder: media.DefaultOrder,
		SearchFields: media.SearchFields,
		PK:           "id",
		OrderValueOf: func(r assetRow, _ string) any { return r.CreatedAt.Time },
		PKOf:         func(r assetRow) string { return r.ID },
	}
	page, err := tursodb.List(ctx, s.db, lq, q.Request)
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
	q := `SELECT ` + assetColumns + ` FROM assets WHERE id IN (` + placeholders(len(ids)) + `)`
	rows, err := s.db.Query(ctx, q, anyArgs(ids)...)
	if err != nil {
		return nil, tursodb.MapError(err)
	}
	defer rows.Close()
	for rows.Next() {
		row, err := tursodb.ScanStruct[assetRow](rows)
		if err != nil {
			return nil, err
		}
		out[row.ID] = row.toDomain()
	}
	return out, tursodb.MapError(rows.Err())
}

// UpdateAlt sets an asset's alt text.
func (s *AssetStore) UpdateAlt(ctx context.Context, id, alt string) (media.Asset, error) {
	n, err := tursodb.ExecAffecting(ctx, s.db, `UPDATE assets SET alt = ? WHERE id = ?`, alt, id)
	if err != nil {
		return media.Asset{}, tursodb.MapError(err)
	}
	if n == 0 {
		return media.Asset{}, sdk.ErrNotFound
	}
	return s.Get(ctx, id)
}

// Delete removes asset metadata by id.
func (s *AssetStore) Delete(ctx context.Context, id string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM assets WHERE id = ?`, id)
	return err
}
