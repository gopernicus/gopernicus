package media

import "context"

// AssetRepository is the app port for persisting asset metadata. Binary content
// is handled separately by a BlobStore. Implemented by pocket store adapters
// (pockets/cms/stores/turso) or any host-provided implementation (see
// examples/minimal's memstore).
type AssetRepository interface {
	// Create persists asset metadata.
	Create(ctx context.Context, a Asset) (Asset, error)
	// Get returns the asset with the given id, or sdk.ErrNotFound.
	Get(ctx context.Context, id string) (Asset, error)
	// List returns all assets, newest first.
	List(ctx context.Context) ([]Asset, error)
	// GetMany returns the assets with the given ids, keyed by id. Absent ids
	// are left out (never an error); an empty ids returns an empty map.
	GetMany(ctx context.Context, ids []string) (map[string]Asset, error)
	// UpdateAlt sets an asset's alt text and returns the asset, or
	// sdk.ErrNotFound.
	UpdateAlt(ctx context.Context, id, alt string) (Asset, error)
	// Delete removes asset metadata by id.
	Delete(ctx context.Context, id string) error
}
