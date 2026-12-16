package adminapi

import (
	"net/http"
	"time"

	"github.com/gopernicus/gopernicus/pockets/cms/domain/menus"
	"github.com/gopernicus/gopernicus/sdk/pkg/web"
)

// menuJSON is one menu, as listed.
type menuJSON struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Slug      string    `json:"slug"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// menuDetailJSON is one menu with its items, as read by id.
type menuDetailJSON struct {
	menuJSON
	Items []menuItemJSON `json:"items"`
}

// menuItemJSON is one menu item.
type menuItemJSON struct {
	ID        string    `json:"id"`
	MenuID    string    `json:"menu_id"`
	Label     string    `json:"label"`
	URL       string    `json:"url"`
	ParentID  string    `json:"parent_id"`
	Position  int       `json:"position"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// menuInput is a menu create.
type menuInput struct {
	Name string `json:"name"`
}

// menuItemInput is a menu-item write.
type menuItemInput struct {
	Label    string `json:"label"`
	URL      string `json:"url"`
	ParentID string `json:"parent_id"`
	Position int    `json:"position"`
}

// listMenus answers GET menus.
func (h *handlers) listMenus(w http.ResponseWriter, r *http.Request) {
	ms, err := h.menus.ListMenus(r.Context())
	if err != nil {
		respondError(w, err)
		return
	}
	_ = web.RespondJSONOK(w, collect(ms, toMenuJSON))
}

// createMenu answers POST menus.
func (h *handlers) createMenu(w http.ResponseWriter, r *http.Request) {
	in, err := web.DecodeJSON[menuInput](r)
	if err != nil {
		web.RespondJSONError(w, web.ErrValidation(err))
		return
	}
	m, err := h.menus.CreateMenu(r.Context(), in.Name)
	if err != nil {
		respondError(w, err)
		return
	}
	_ = web.RespondJSONCreated(w, toMenuJSON(m))
}

// getMenu answers GET menus/{id}, with the menu's items.
func (h *handlers) getMenu(w http.ResponseWriter, r *http.Request) {
	m, err := h.menus.GetMenu(r.Context(), r.PathValue("id"))
	if err != nil {
		respondError(w, err)
		return
	}
	items, err := h.menus.Items(r.Context(), m.ID)
	if err != nil {
		respondError(w, err)
		return
	}
	_ = web.RespondJSONOK(w, menuDetailJSON{menuJSON: toMenuJSON(m), Items: collect(items, toMenuItemJSON).Items})
}

// renameMenu answers PUT menus/{id}: the name only (the slug never changes,
// so themes keep finding the menu).
func (h *handlers) renameMenu(w http.ResponseWriter, r *http.Request) {
	in, err := web.DecodeJSON[menuInput](r)
	if err != nil {
		web.RespondJSONError(w, web.ErrValidation(err))
		return
	}
	m, err := h.menus.RenameMenu(r.Context(), r.PathValue("id"), in.Name)
	if err != nil {
		respondError(w, err)
		return
	}
	_ = web.RespondJSONOK(w, toMenuJSON(m))
}

// deleteMenu answers DELETE menus/{id}, removing its items too.
func (h *handlers) deleteMenu(w http.ResponseWriter, r *http.Request) {
	if err := h.menus.DeleteMenu(r.Context(), r.PathValue("id")); err != nil {
		respondError(w, err)
		return
	}
	web.RespondNoContent(w)
}

// addMenuItem answers POST menus/{id}/items.
func (h *handlers) addMenuItem(w http.ResponseWriter, r *http.Request) {
	in, err := web.DecodeJSON[menuItemInput](r)
	if err != nil {
		web.RespondJSONError(w, web.ErrValidation(err))
		return
	}
	it, err := h.menus.AddMenuItem(r.Context(), r.PathValue("id"), in.Label, in.URL, in.ParentID, in.Position)
	if err != nil {
		respondError(w, err)
		return
	}
	_ = web.RespondJSONCreated(w, toMenuItemJSON(it))
}

// updateMenuItem answers PUT menu-items/{id}.
func (h *handlers) updateMenuItem(w http.ResponseWriter, r *http.Request) {
	in, err := web.DecodeJSON[menuItemInput](r)
	if err != nil {
		web.RespondJSONError(w, web.ErrValidation(err))
		return
	}
	it, err := h.menus.EditMenuItem(r.Context(), r.PathValue("id"), in.Label, in.URL, in.ParentID, in.Position)
	if err != nil {
		respondError(w, err)
		return
	}
	_ = web.RespondJSONOK(w, toMenuItemJSON(it))
}

// deleteMenuItem answers DELETE menu-items/{id}.
func (h *handlers) deleteMenuItem(w http.ResponseWriter, r *http.Request) {
	if err := h.menus.RemoveMenuItem(r.Context(), r.PathValue("id")); err != nil {
		respondError(w, err)
		return
	}
	web.RespondNoContent(w)
}

// toMenuJSON converts a menu.
func toMenuJSON(m menus.Menu) menuJSON {
	return menuJSON{ID: m.ID, Name: m.Name, Slug: m.Slug, CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt}
}

// toMenuItemJSON converts a menu item.
func toMenuItemJSON(it menus.MenuItem) menuItemJSON {
	return menuItemJSON{ID: it.ID, MenuID: it.MenuID, Label: it.Label, URL: it.URL, ParentID: it.ParentID, Position: it.Position, CreatedAt: it.CreatedAt, UpdatedAt: it.UpdatedAt}
}
