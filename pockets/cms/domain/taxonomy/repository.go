package taxonomy

import "context"

// TermRepository is the app port for persisting terms. Slug uniqueness is
// per-kind. Rows of the retired category kind are inert: Get and ListByKind
// never return them, and they keep their entry links. Implemented by pocket
// store adapters (pockets/cms/stores/turso) or any host-provided
// implementation (see examples/minimal's memstore).
type TermRepository interface {
	// Get returns the term with the given id, or sdk.ErrNotFound.
	Get(ctx context.Context, id string) (Term, error)
	// GetBySlug returns the term with the given kind+slug, or sdk.ErrNotFound.
	GetBySlug(ctx context.Context, kind Kind, slug string) (Term, error)
	// ListByKind returns all terms of a kind, ordered by name.
	ListByKind(ctx context.Context, kind Kind) ([]Term, error)
	// Create persists a new term; (kind,slug) collision → sdk.ErrAlreadyExists.
	Create(ctx context.Context, t Term) (Term, error)
	// Update persists changes; missing id → sdk.ErrNotFound.
	Update(ctx context.Context, id string, t Term) (Term, error)
	// Delete removes the term (and any post associations) by id.
	Delete(ctx context.Context, id string) error
}
