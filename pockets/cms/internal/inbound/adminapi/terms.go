package adminapi

import (
	"net/http"
	"time"

	"github.com/gopernicus/gopernicus/pockets/cms/domain/taxonomy"
	"github.com/gopernicus/gopernicus/pockets/cms/internal/logic/taxonomysvc"
	"github.com/gopernicus/gopernicus/sdk/pkg/web"
)

// termJSON is one category or tag.
type termJSON struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Slug      string    `json:"slug"`
	Name      string    `json:"name"`
	ParentID  string    `json:"parent_id"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// termInput is a term write. Kind is read on create only. An omitted or empty
// slug derives it from the name on create and keeps the current slug on
// update, so a rename never moves the term's public URL.
type termInput struct {
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	ParentID string `json:"parent_id"`
	Slug     string `json:"slug"`
}

// toTermInput maps the wire shape onto the service input.
func (in termInput) toTermInput() taxonomysvc.TermInput {
	return taxonomysvc.TermInput{Name: in.Name, ParentID: in.ParentID, Slug: in.Slug}
}

// listTerms answers GET terms?kind=category|tag.
func (h *handlers) listTerms(w http.ResponseWriter, r *http.Request) {
	kind := taxonomy.Kind(r.URL.Query().Get("kind"))
	if !kind.Valid() {
		web.RespondJSONError(w, web.ErrBadRequest("kind must be category or tag"))
		return
	}
	ts, err := h.terms.ListTerms(r.Context(), kind)
	if err != nil {
		respondError(w, err)
		return
	}
	_ = web.RespondJSONOK(w, collect(ts, toTermJSON))
}

// createTerm answers POST terms.
func (h *handlers) createTerm(w http.ResponseWriter, r *http.Request) {
	in, err := web.DecodeJSON[termInput](r)
	if err != nil {
		web.RespondJSONError(w, web.ErrValidation(err))
		return
	}
	kind := taxonomy.Kind(in.Kind)
	if !kind.Valid() {
		web.RespondJSONError(w, web.ErrBadRequest("kind must be category or tag"))
		return
	}
	t, err := h.terms.CreateTerm(r.Context(), kind, in.toTermInput())
	if err != nil {
		respondError(w, err)
		return
	}
	_ = web.RespondJSONCreated(w, toTermJSON(t))
}

// getTerm answers GET terms/{id}.
func (h *handlers) getTerm(w http.ResponseWriter, r *http.Request) {
	t, err := h.terms.GetTerm(r.Context(), r.PathValue("id"))
	if err != nil {
		respondError(w, err)
		return
	}
	_ = web.RespondJSONOK(w, toTermJSON(t))
}

// updateTerm answers PUT terms/{id}: name, parent and slug (a term's kind is
// fixed).
func (h *handlers) updateTerm(w http.ResponseWriter, r *http.Request) {
	in, err := web.DecodeJSON[termInput](r)
	if err != nil {
		web.RespondJSONError(w, web.ErrValidation(err))
		return
	}
	t, err := h.terms.EditTerm(r.Context(), r.PathValue("id"), in.toTermInput())
	if err != nil {
		respondError(w, err)
		return
	}
	_ = web.RespondJSONOK(w, toTermJSON(t))
}

// deleteTerm answers DELETE terms/{id}.
func (h *handlers) deleteTerm(w http.ResponseWriter, r *http.Request) {
	if err := h.terms.DeleteTerm(r.Context(), r.PathValue("id")); err != nil {
		respondError(w, err)
		return
	}
	web.RespondNoContent(w)
}

// toTermJSON converts a term for the admin.
func toTermJSON(t taxonomy.Term) termJSON {
	return termJSON{ID: t.ID, Kind: string(t.Kind), Slug: t.Slug, Name: t.Name, ParentID: t.ParentID, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt}
}

// itemsJSON is the envelope for an unpaged collection, shaped like a page so
// the admin reads every collection the same way.
type itemsJSON[T any] struct {
	Items []T `json:"items"`
}

// collect maps xs into an items envelope, never marshaling null.
func collect[S, T any](xs []S, fn func(S) T) itemsJSON[T] {
	out := make([]T, 0, len(xs))
	for _, x := range xs {
		out = append(out, fn(x))
	}
	return itemsJSON[T]{Items: out}
}
