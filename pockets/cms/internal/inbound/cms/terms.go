package cms

import (
	"context"
	"errors"
	"net/http"

	"github.com/gopernicus/gopernicus/pockets/cms/domain/taxonomy"
	"github.com/gopernicus/gopernicus/pockets/cms/internal/logic/taxonomysvc"
	"github.com/gopernicus/gopernicus/sdk"
	"github.com/gopernicus/gopernicus/sdk/pkg/web"
)

// taxonomyService is the narrow surface the taxonomy handlers consume.
type taxonomyService interface {
	CreateTerm(ctx context.Context, kind taxonomy.Kind, in taxonomysvc.TermInput) (taxonomy.Term, error)
	GetTerm(ctx context.Context, id string) (taxonomy.Term, error)
	GetTermBySlug(ctx context.Context, kind taxonomy.Kind, slug string) (taxonomy.Term, error)
	ListTerms(ctx context.Context, kind taxonomy.Kind) ([]taxonomy.Term, error)
	EditTerm(ctx context.Context, id string, in taxonomysvc.TermInput) (taxonomy.Term, error)
	DeleteTerm(ctx context.Context, id string) error
}

// TermHandlers holds the taxonomy admin handlers.
type TermHandlers struct {
	svc   taxonomyService
	views Views
}

// NewTermHandlers constructs the term handlers over svc and the HTML port.
func NewTermHandlers(svc taxonomyService, views Views) *TermHandlers {
	return &TermHandlers{svc: svc, views: views}
}

// List renders categories and tags.
func (h *TermHandlers) List(w http.ResponseWriter, r *http.Request) {
	cats, err := h.svc.ListTerms(r.Context(), taxonomy.KindCategory)
	if err != nil {
		h.renderError(w, r, err)
		return
	}
	tags, err := h.svc.ListTerms(r.Context(), taxonomy.KindTag)
	if err != nil {
		h.renderError(w, r, err)
		return
	}
	web.Render(r.Context(), w, http.StatusOK, h.views.TermsList(cats, tags))
}

// New renders an empty term form. The kind is taken from ?kind= (default tag).
func (h *TermHandlers) New(w http.ResponseWriter, r *http.Request) {
	kind := taxonomy.Kind(r.URL.Query().Get("kind"))
	if !kind.Valid() {
		kind = taxonomy.KindTag
	}
	web.Render(r.Context(), w, http.StatusOK, h.views.TermForm(TermFormModel{
		Heading: "New " + string(kind),
		Action:  "/terms",
		Kind:    string(kind),
	}))
}

// Create handles the term create form.
func (h *TermHandlers) Create(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		h.renderError(w, r, err)
		return
	}
	kind := taxonomy.Kind(r.PostForm.Get("kind"))
	name := r.PostForm.Get("name")
	parentID := r.PostForm.Get("parent_id")

	if _, err := h.svc.CreateTerm(r.Context(), kind, taxonomysvc.TermInput{Name: name, ParentID: parentID}); err != nil {
		h.renderTermFormError(w, r, err, TermFormModel{
			Heading: "New " + string(kind), Action: "/terms", Kind: string(kind), Name: name, ParentID: parentID,
		})
		return
	}
	web.RespondRedirect(w, r, "/terms", http.StatusSeeOther)
}

// Edit renders a prefilled term form.
func (h *TermHandlers) Edit(w http.ResponseWriter, r *http.Request) {
	t, err := h.svc.GetTerm(r.Context(), r.PathValue("id"))
	if err != nil {
		h.renderError(w, r, err)
		return
	}
	web.Render(r.Context(), w, http.StatusOK, h.views.TermForm(TermFormModel{
		Heading:  "Edit " + string(t.Kind),
		Action:   "/terms/" + t.ID,
		Kind:     string(t.Kind),
		Name:     t.Name,
		ParentID: t.ParentID,
	}))
}

// Update handles the term edit form.
func (h *TermHandlers) Update(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := r.ParseForm(); err != nil {
		h.renderError(w, r, err)
		return
	}
	name := r.PostForm.Get("name")
	parentID := r.PostForm.Get("parent_id")

	if _, err := h.svc.EditTerm(r.Context(), id, taxonomysvc.TermInput{Name: name, ParentID: parentID}); err != nil {
		if errors.Is(err, sdk.ErrNotFound) {
			h.renderError(w, r, err)
			return
		}
		h.renderTermFormError(w, r, err, TermFormModel{
			Heading: "Edit term", Action: "/terms/" + id, Name: name, ParentID: parentID,
		})
		return
	}
	web.RespondRedirect(w, r, "/terms", http.StatusSeeOther)
}

// Delete removes a term.
func (h *TermHandlers) Delete(w http.ResponseWriter, r *http.Request) {
	if err := h.svc.DeleteTerm(r.Context(), r.PathValue("id")); err != nil {
		h.renderError(w, r, err)
		return
	}
	web.RespondRedirect(w, r, "/terms", http.StatusSeeOther)
}

func (h *TermHandlers) renderError(w http.ResponseWriter, r *http.Request, err error) {
	mapped := web.ErrFromDomain(err)
	if mapped.Status >= http.StatusInternalServerError {
		web.RecordError(w, err)
	}
	web.Render(r.Context(), w, mapped.Status, h.views.AdminError(mapped.Status, mapped.Message))
}

func (h *TermHandlers) renderTermFormError(w http.ResponseWriter, r *http.Request, err error, model TermFormModel) {
	status := http.StatusBadRequest
	switch {
	case errors.Is(err, sdk.ErrAlreadyExists):
		status = http.StatusConflict
		model.FormError = "A term of that kind with the same slug already exists."
	case errors.Is(err, sdk.ErrInvalidInput):
		model.FormError = err.Error()
	default:
		h.renderError(w, r, err)
		return
	}
	web.Render(r.Context(), w, status, h.views.TermForm(model))
}
