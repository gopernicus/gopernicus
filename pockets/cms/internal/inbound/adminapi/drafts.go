package adminapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/pockets/cms/internal/logic/entrysvc"
	"github.com/gopernicus/gopernicus/sdk"
	"github.com/gopernicus/gopernicus/sdk/pkg/web"
)

// draftJSON is an entry's pending working copy, in the entry's own shapes:
// body is the document object and fields use the entry field codec.
type draftJSON struct {
	EntryID string `json:"entry_id"`
	Title   string `json:"title"`
	// Slug is the slug publishing the draft gives the entry: the draft's own,
	// or the live slug when the draft keeps it.
	Slug      string                     `json:"slug"`
	Excerpt   string                     `json:"excerpt"`
	Author    string                     `json:"author"`
	Template  string                     `json:"template"`
	ParentID  string                     `json:"parent_id"`
	MenuOrder int                        `json:"menu_order"`
	Body      json.RawMessage            `json:"body"`
	Fields    map[string]json.RawMessage `json:"fields"`
	TermIDs   []string                   `json:"term_ids"`
	UpdatedAt time.Time                  `json:"updated_at"`
}

// draftInput is the body of PUT entries/{id}/draft: an entry write plus the
// draft token the editor holds. An omitted token means zero: the editor saw no
// draft, so the save only creates one.
type draftInput struct {
	entryInput
	ExpectedUpdatedAt time.Time `json:"expected_updated_at"`
}

// getDraft answers GET entries/{id}/draft, or 404 when none is pending.
func (h *handlers) getDraft(w http.ResponseWriter, r *http.Request) {
	d, err := h.entries.GetDraft(r.Context(), r.PathValue("id"))
	if err != nil {
		respondError(w, err)
		return
	}
	h.respondDraft(w, r, d, http.StatusOK)
}

// putDraft answers PUT entries/{id}/draft: the autosave. It takes the same
// body as PUT entries/{id} and saves it as the working copy; the live entry
// and the public site are unchanged until POST entries/{id}/publish.
// Required fields and references are checked at publish, not here. The write
// is conditional on expected_updated_at (see draftInput); a lost race answers
// 409 code "stale" with current_updated_at.
func (h *handlers) putDraft(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	current, err := h.entries.Get(r.Context(), id)
	if err != nil {
		respondError(w, err)
		return
	}
	body, err := web.DecodeJSONLimit[draftInput](r, maxEntryBodyBytes)
	if err != nil {
		web.RespondJSONError(w, web.ErrValidation(err))
		return
	}
	if body.Type != "" && body.Type != current.Type {
		web.RespondJSONError(w, web.ErrBadRequest("an entry's type cannot change"))
		return
	}
	ct, ok := h.registry.Type(current.Type)
	if !ok {
		respondError(w, fmt.Errorf("content type %q not registered: %w", current.Type, sdk.ErrNotFound))
		return
	}
	in, err := toInput(ct, body.entryInput)
	if err != nil {
		respondError(w, err)
		return
	}
	d, err := h.entries.SaveDraft(r.Context(), id, in, body.TermIDs, body.ExpectedUpdatedAt)
	if err != nil {
		respondError(w, err)
		return
	}
	h.respondDraft(w, r, d, http.StatusOK)
}

// deleteDraft answers DELETE entries/{id}/draft: discard the working copy
// while it still carries the body's expected_updated_at (see expectedToken).
func (h *handlers) deleteDraft(w http.ResponseWriter, r *http.Request) {
	expected, err := expectedToken(w, r)
	if err != nil {
		web.RespondJSONError(w, web.ErrValidation(err))
		return
	}
	if err := h.entries.DiscardDraft(r.Context(), r.PathValue("id"), expected); err != nil {
		respondError(w, err)
		return
	}
	web.RespondNoContent(w)
}

// expectedToken reads the optional body of a conditional publish or discard,
// {"expected_updated_at": token}. No body, no key, or null means zero: the
// editor saw no draft.
func expectedToken(w http.ResponseWriter, r *http.Request) (time.Time, error) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, web.DefaultBodyLimit))
	if err != nil {
		return time.Time{}, fmt.Errorf("read body: %w", err)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return time.Time{}, nil
	}
	r.Body = io.NopCloser(bytes.NewReader(data))
	body, err := web.ReadBody(w, r, web.BodyKeyExpectedUpdatedAt)
	if err != nil {
		return time.Time{}, err
	}
	var expected time.Time
	if body.OptStr(web.BodyKeyExpectedUpdatedAt) != nil {
		expected = body.ExpectedUpdatedAt()
	}
	return expected, body.Err()
}

// respondDraft writes d through the entry codec.
func (h *handlers) respondDraft(w http.ResponseWriter, r *http.Request, d entrysvc.Draft, status int) {
	e, err := h.entries.Get(r.Context(), d.EntryID)
	if err != nil {
		respondError(w, err)
		return
	}
	in := d.Input
	e.Title, e.Excerpt, e.Author, e.Template = in.Title, in.Excerpt, in.Author, in.Template
	if in.Slug != "" {
		e.Slug = in.Slug
	}
	e.ParentID, e.MenuOrder, e.Body, e.Fields = in.ParentID, in.MenuOrder, in.Body, in.Fields
	if e.Fields == nil {
		e.Fields = content.Fields{}
	}
	out, err := toEntryJSON(e)
	if err != nil {
		respondError(w, err)
		return
	}
	terms := d.TermIDs
	if terms == nil {
		terms = []string{}
	}
	_ = web.RespondJSON(w, status, draftJSON{
		EntryID: d.EntryID, Title: out.Title, Slug: out.Slug, Excerpt: out.Excerpt, Author: out.Author,
		Template: out.Template, ParentID: out.ParentID, MenuOrder: out.MenuOrder,
		Body: out.Body, Fields: out.Fields, TermIDs: terms, UpdatedAt: d.UpdatedAt,
	})
}
