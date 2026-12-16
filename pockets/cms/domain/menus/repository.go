package menus

import "context"

// MenuRepository is the app port for persisting menus and their items.
// Implemented by pocket store adapters (pockets/cms/stores/turso) or any
// host-provided implementation (see examples/minimal's memstore).
type MenuRepository interface {
	// CreateMenu persists a new menu; slug collision → sdk.ErrAlreadyExists.
	CreateMenu(ctx context.Context, m Menu) (Menu, error)
	// GetMenu returns the menu with the given id, or sdk.ErrNotFound.
	GetMenu(ctx context.Context, id string) (Menu, error)
	// GetMenuBySlug returns the menu with the given slug, or sdk.ErrNotFound.
	GetMenuBySlug(ctx context.Context, slug string) (Menu, error)
	// ListMenus returns all menus ordered by name.
	ListMenus(ctx context.Context) ([]Menu, error)
	// UpdateMenu persists a menu's name and updated_at (its slug never
	// changes, so themes that look a menu up by slug keep finding it), or
	// returns sdk.ErrNotFound.
	UpdateMenu(ctx context.Context, id string, m Menu) (Menu, error)
	// DeleteMenu removes a menu and all of its items, or returns
	// sdk.ErrNotFound.
	DeleteMenu(ctx context.Context, id string) error

	// ItemsForMenu returns a menu's items ordered by (parent, position).
	ItemsForMenu(ctx context.Context, menuID string) ([]MenuItem, error)
	// AddItem persists a new item.
	AddItem(ctx context.Context, item MenuItem) (MenuItem, error)
	// GetItem returns the item with the given id, or sdk.ErrNotFound.
	GetItem(ctx context.Context, id string) (MenuItem, error)
	// UpdateItem persists changes; missing id → sdk.ErrNotFound.
	UpdateItem(ctx context.Context, id string, item MenuItem) (MenuItem, error)
	// DeleteItem removes an item by id.
	DeleteItem(ctx context.Context, id string) error
}
