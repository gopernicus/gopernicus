package adminapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/content/richtext"
	"github.com/gopernicus/gopernicus/pockets/cms/internal/logic/entrysvc"
	"github.com/gopernicus/gopernicus/sdk"
	"github.com/gopernicus/gopernicus/sdk/pkg/list"
	"github.com/gopernicus/gopernicus/sdk/pkg/web"
)

// entryJSON is one entry as the admin reads it. Body is the rich-text document
// (legacy plain text lifted); Fields maps each set field to its typed JSON.
type entryJSON struct {
	ID          string                     `json:"id"`
	Type        string                     `json:"type"`
	Slug        string                     `json:"slug"`
	Title       string                     `json:"title"`
	Status      string                     `json:"status"`
	Excerpt     string                     `json:"excerpt"`
	Author      string                     `json:"author"`
	Template    string                     `json:"template"`
	ParentID    string                     `json:"parent_id"`
	MenuOrder   int                        `json:"menu_order"`
	Body        json.RawMessage            `json:"body"`
	Fields      map[string]json.RawMessage `json:"fields"`
	TermIDs     []string                   `json:"term_ids"`
	PublishedAt *time.Time                 `json:"published_at"`
	CreatedAt   time.Time                  `json:"created_at"`
	UpdatedAt   time.Time                  `json:"updated_at"`
	// HasDraft reports a pending working copy (GET entries/{id}/draft).
	HasDraft bool `json:"has_draft"`
	// URL is the public path at the live slug; served only while published.
	// A pending draft's slug does not move it. It is absent when the type has
	// no route or the host mounts no public routes, and relative to the cms
	// mount: a pockets.PrefixRegistrar prefix is not in it.
	URL string `json:"url,omitempty"`
}

// statusPending is the entries list's status for entries with a draft.
const statusPending = "pending"

// entrySummaryJSON is one row of an entry list. URL is as on entryJSON.
// HasDraft is absent without a working copy; DraftTitle and DraftUpdatedAt
// are set only on a row with a draft.
type entrySummaryJSON struct {
	ID          string     `json:"id"`
	Type        string     `json:"type"`
	Slug        string     `json:"slug"`
	Title       string     `json:"title"`
	Status      string     `json:"status"`
	PublishedAt *time.Time `json:"published_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	URL         string     `json:"url,omitempty"`
	HasDraft    *bool      `json:"has_draft,omitempty"`
	DraftTitle  *string    `json:"draft_title,omitempty"`
	// DraftUpdatedAt is when the draft was last saved.
	DraftUpdatedAt *time.Time `json:"draft_updated_at,omitempty"`
}

// entryInput is an entry write. PUT replaces the whole entry: an omitted field
// is cleared, except slug, which an omitted or empty value keeps (a title edit
// never moves a published URL), and TermIDs replaces the entry's terms. Type is required on
// create and, on update, must match the entry's type when given.
type entryInput struct {
	Type      string                     `json:"type"`
	Title     string                     `json:"title"`
	Slug      string                     `json:"slug"`
	Excerpt   string                     `json:"excerpt"`
	Body      json.RawMessage            `json:"body"`
	Author    string                     `json:"author"`
	Status    string                     `json:"status"`
	Template  string                     `json:"template"`
	ParentID  string                     `json:"parent_id"`
	MenuOrder int                        `json:"menu_order"`
	Fields    map[string]json.RawMessage `json:"fields"`
	TermIDs   []string                   `json:"term_ids"`
}

// listEntries answers GET entries?type=&status=&q=&order=&limit=&cursor=. q
// matches the live title only (a case-insensitive literal substring), never a
// pending draft's, which is how the admin finds an entry to relate or link
// to. status=pending lists the entries with a draft, newest draft first; it
// needs a working copy and takes no q or order.
func (h *handlers) listEntries(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	ct, ok := h.registry.Type(q.Get("type"))
	if !ok {
		web.RespondJSONError(w, web.ErrBadRequest("type must name a registered content type"))
		return
	}
	status := q.Get("status")
	switch {
	case status == statusPending && !h.entries.HasWorkingCopy():
		web.RespondJSONError(w, web.ErrBadRequest("status pending needs a working copy"))
		return
	case status == statusPending && (q.Get("q") != "" || q.Get("order") != ""):
		web.RespondJSONError(w, web.ErrBadRequest("status pending takes no q or order"))
		return
	case status != "" && status != statusPending && status != string(content.StatusDraft) && status != string(content.StatusPublished):
		web.RespondJSONError(w, web.ErrBadRequest("status must be draft, published or pending"))
		return
	}
	order, err := list.ParseOrder(content.OrderFields, q.Get("order"), content.DefaultOrder)
	if err != nil {
		web.RespondJSONError(w, web.ErrBadRequest("order is not a supported ordering"))
		return
	}
	limit := 0
	if s := q.Get("limit"); s != "" {
		if limit, err = strconv.Atoi(s); err != nil || limit < 0 {
			web.RespondJSONError(w, web.ErrBadRequest("limit must be a non-negative integer"))
			return
		}
	}
	var page list.Page[entrysvc.ListedEntry]
	if status == statusPending {
		page, err = h.entries.ListPending(r.Context(), content.DraftQuery{Type: ct.Slug, Cursor: q.Get("cursor"), Limit: limit})
	} else {
		page, err = h.entries.ListWithDrafts(r.Context(), content.EntryQuery{Type: ct.Slug, Status: content.Status(status), Request: list.Request{
			Cursor: q.Get("cursor"),
			Limit:  limit,
			Order:  order,
			Search: q.Get("q"),
		}})
	}
	if err != nil {
		respondError(w, err)
		return
	}
	withDrafts := h.entries.HasWorkingCopy()
	_ = web.RespondJSONOK(w, list.MapPage(page, func(e entrysvc.ListedEntry) entrySummaryJSON {
		row := entrySummaryJSON{ID: e.ID, Type: e.Type, Slug: e.Slug, Title: e.Title, Status: string(e.Status), PublishedAt: e.PublishedAt, UpdatedAt: e.UpdatedAt, URL: h.publicURL(ct, e.Entry)}
		if withDrafts {
			row.HasDraft = &e.HasDraft
			if e.HasDraft {
				row.DraftTitle, row.DraftUpdatedAt = &e.DraftTitle, &e.DraftUpdatedAt
			}
		}
		return row
	}))
}

// getEntry answers GET entries/{id}.
func (h *handlers) getEntry(w http.ResponseWriter, r *http.Request) {
	h.respondEntry(w, r, r.PathValue("id"), http.StatusOK)
}

// createEntry answers POST entries.
func (h *handlers) createEntry(w http.ResponseWriter, r *http.Request) {
	body, err := web.DecodeJSONLimit[entryInput](r, maxEntryBodyBytes)
	if err != nil {
		web.RespondJSONError(w, web.ErrValidation(err))
		return
	}
	ct, ok := h.registry.Type(body.Type)
	if !ok {
		web.RespondJSONError(w, web.ErrBadRequest("type must name a registered content type"))
		return
	}
	in, err := toInput(ct, body)
	if err != nil {
		respondError(w, err)
		return
	}
	e, err := h.entries.Create(r.Context(), ct.Slug, in)
	if err != nil {
		respondError(w, err)
		return
	}
	if err := h.entries.SetTerms(r.Context(), e.ID, body.TermIDs); err != nil {
		respondError(w, err)
		return
	}
	h.respondEntry(w, r, e.ID, http.StatusCreated)
}

// updateEntry answers PUT entries/{id}.
func (h *handlers) updateEntry(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	current, err := h.entries.Get(r.Context(), id)
	if err != nil {
		respondError(w, err)
		return
	}
	body, err := web.DecodeJSONLimit[entryInput](r, maxEntryBodyBytes)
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
	in, err := toInput(ct, body)
	if err != nil {
		respondError(w, err)
		return
	}
	if _, err := h.entries.Edit(r.Context(), id, in); err != nil {
		respondError(w, err)
		return
	}
	if err := h.entries.SetTerms(r.Context(), id, body.TermIDs); err != nil {
		respondError(w, err)
		return
	}
	h.respondEntry(w, r, id, http.StatusOK)
}

// deleteEntry answers DELETE entries/{id}.
func (h *handlers) deleteEntry(w http.ResponseWriter, r *http.Request) {
	if err := h.entries.Delete(r.Context(), r.PathValue("id")); err != nil {
		respondError(w, err)
		return
	}
	web.RespondNoContent(w)
}

// publishEntry answers POST entries/{id}/publish. With a working copy it
// publishes only while the draft still carries the body's expected_updated_at
// (none means the editor saw no draft); a lost race answers 409 code "stale".
func (h *handlers) publishEntry(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	expected, err := expectedToken(w, r)
	if err != nil {
		web.RespondJSONError(w, web.ErrValidation(err))
		return
	}
	if _, err := h.entries.PublishIfUnchanged(r.Context(), id, expected); err != nil {
		respondError(w, err)
		return
	}
	h.respondEntry(w, r, id, http.StatusOK)
}

// unpublishEntry answers POST entries/{id}/unpublish.
func (h *handlers) unpublishEntry(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := h.entries.Unpublish(r.Context(), id); err != nil {
		respondError(w, err)
		return
	}
	h.respondEntry(w, r, id, http.StatusOK)
}

// respondEntry re-reads the entry (so terms are loaded) and writes it.
func (h *handlers) respondEntry(w http.ResponseWriter, r *http.Request, id string, status int) {
	e, err := h.entries.Get(r.Context(), id)
	if err != nil {
		respondError(w, err)
		return
	}
	out, err := toEntryJSON(e)
	if err != nil {
		respondError(w, err)
		return
	}
	out.URL = h.entryURL(e)
	if out.HasDraft, err = h.hasDraft(r.Context(), id); err != nil {
		respondError(w, err)
		return
	}
	_ = web.RespondJSON(w, status, out)
}

// entryURL is e's public path, "" when its type is unknown or has no route.
func (h *handlers) entryURL(e content.Entry) string {
	ct, ok := h.registry.Type(e.Type)
	if !ok {
		return ""
	}
	return h.publicURL(ct, e)
}

// publicURL is e's public path as an entry of ct, "" when ct has no route or
// no public routes are mounted.
func (h *handlers) publicURL(ct content.ContentType, e content.Entry) string {
	if !h.publicRoutes || !ct.Routable {
		return ""
	}
	return content.PublicPath(ct, e.Slug)
}

// hasDraft reports whether the entry has a pending working copy.
func (h *handlers) hasDraft(ctx context.Context, id string) (bool, error) {
	if !h.entries.HasWorkingCopy() {
		return false, nil
	}
	_, err := h.entries.GetDraft(ctx, id)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, sdk.ErrNotFound):
		return false, nil
	}
	return false, err
}

// toInput converts a write into the service input for ct.
func toInput(ct content.ContentType, in entryInput) (entrysvc.Input, error) {
	body, err := decodeBody(in.Body)
	if err != nil {
		return entrysvc.Input{}, err
	}
	fields, err := decodeFields(ct, in.Fields)
	if err != nil {
		return entrysvc.Input{}, err
	}
	return entrysvc.Input{
		Title:     in.Title,
		Slug:      in.Slug,
		Excerpt:   in.Excerpt,
		Body:      body,
		Author:    in.Author,
		Status:    content.Status(in.Status),
		Template:  in.Template,
		ParentID:  in.ParentID,
		MenuOrder: in.MenuOrder,
		Fields:    fields,
	}, nil
}

// decodeBody accepts null/absent or a rich-text document object; the service
// validates and canonicalizes it. A JSON string is refused rather than lifted,
// so the admin never stores quoted text by accident.
func decodeBody(raw json.RawMessage) (string, error) {
	if isNull(raw) {
		return "", nil
	}
	if _, err := richtext.ParseJSON(raw); err != nil {
		return "", richtext.RefuseAt("body", err)
	}
	return string(raw), nil
}

// toEntryJSON converts an entry for the admin.
func toEntryJSON(e content.Entry) (entryJSON, error) {
	doc, err := richtext.Parse(e.Body)
	if err != nil {
		return entryJSON{}, fmt.Errorf("entry %s body: %w", e.ID, err)
	}
	body, err := json.Marshal(doc)
	if err != nil {
		return entryJSON{}, err
	}
	terms := e.TermIDs
	if terms == nil {
		terms = []string{}
	}
	return entryJSON{
		ID:          e.ID,
		Type:        e.Type,
		Slug:        e.Slug,
		Title:       e.Title,
		Status:      string(e.Status),
		Excerpt:     e.Excerpt,
		Author:      e.Author,
		Template:    e.Template,
		ParentID:    e.ParentID,
		MenuOrder:   e.MenuOrder,
		Body:        body,
		Fields:      encodeFields(e.Fields),
		TermIDs:     terms,
		PublishedAt: e.PublishedAt,
		CreatedAt:   e.CreatedAt,
		UpdatedAt:   e.UpdatedAt,
	}, nil
}

// isNull reports whether raw is absent or JSON null.
func isNull(raw json.RawMessage) bool {
	t := bytes.TrimSpace(raw)
	return len(t) == 0 || bytes.Equal(t, []byte("null"))
}

// getSingleton answers GET singletons/{type}: the one entry of a singleton
// type (site settings), or 404 before it is first saved.
func (h *handlers) getSingleton(w http.ResponseWriter, r *http.Request) {
	e, err := h.entries.GetSingleton(r.Context(), r.PathValue("type"))
	if err != nil {
		respondError(w, err)
		return
	}
	out, err := toEntryJSON(e)
	if err != nil {
		respondError(w, err)
		return
	}
	out.URL = h.entryURL(e)
	if out.HasDraft, err = h.hasDraft(r.Context(), e.ID); err != nil {
		respondError(w, err)
		return
	}
	_ = web.RespondJSONOK(w, out)
}

// putSingleton answers PUT singletons/{type}: it creates the singleton on
// first save (201). After that, without a working copy it replaces it live
// (200); with one it answers 409 code "already_exists" and no longer edits
// live, and the stock admin's settings screen edits through the draft and
// publish routes only. PUT entries/{id} still edits any entry live,
// singletons included. The body is decoded and validated first, so a bad
// body answers 400 even when the entry exists. A blank title takes the
// type's singular name.
func (h *handlers) putSingleton(w http.ResponseWriter, r *http.Request) {
	ct, ok := h.registry.Type(r.PathValue("type"))
	if !ok || !ct.Singleton {
		web.RespondJSONError(w, web.ErrNotFound("not a singleton type"))
		return
	}
	body, err := web.DecodeJSONLimit[entryInput](r, maxEntryBodyBytes)
	if err != nil {
		web.RespondJSONError(w, web.ErrValidation(err))
		return
	}
	if body.Type != "" && body.Type != ct.Slug {
		web.RespondJSONError(w, web.ErrBadRequest("type does not match the path"))
		return
	}
	if body.Title == "" {
		body.Title = ct.Singular
	}
	in, err := toInput(ct, body)
	if err != nil {
		respondError(w, err)
		return
	}
	current, err := h.entries.GetSingleton(r.Context(), ct.Slug)
	switch {
	case errors.Is(err, sdk.ErrNotFound):
		e, err := h.entries.Create(r.Context(), ct.Slug, in)
		if err != nil {
			respondError(w, err)
			return
		}
		h.respondEntry(w, r, e.ID, http.StatusCreated)
	case err != nil:
		respondError(w, err)
	case h.entries.HasWorkingCopy():
		web.RespondJSONError(w, web.ErrConflict("the singleton exists; edit its draft and publish it"))
	default:
		if _, err := h.entries.Edit(r.Context(), current.ID, in); err != nil {
			respondError(w, err)
			return
		}
		h.respondEntry(w, r, current.ID, http.StatusOK)
	}
}
