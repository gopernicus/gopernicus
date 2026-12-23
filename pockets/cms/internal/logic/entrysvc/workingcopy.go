package entrysvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/sdk"
	"github.com/gopernicus/gopernicus/sdk/pkg/list"
)

// ErrNoWorkingCopy is returned by the draft methods when no working copy is
// wired (cms.Repositories.Drafts or Revisions is nil).
var ErrNoWorkingCopy = errors.New("entrysvc: no working copy configured")

// Draft is an entry's pending working copy as the service decodes it: the
// editable state an editor saved, and the terms it carries. Input.Status is
// always empty; publishing decides the status.
type Draft struct {
	EntryID   string
	Input     Input
	TermIDs   []string
	UpdatedAt time.Time
}

// snapshot is the JSON stored in drafts and revisions. Its field names are a
// storage format: renaming one breaks every stored snapshot.
type snapshot struct {
	Title     string                   `json:"title"`
	Slug      string                   `json:"slug,omitempty"`
	Excerpt   string                   `json:"excerpt"`
	Body      string                   `json:"body"`
	Author    string                   `json:"author"`
	Template  string                   `json:"template"`
	ParentID  string                   `json:"parent_id,omitempty"`
	MenuOrder int                      `json:"menu_order,omitempty"`
	Fields    map[string]snapshotValue `json:"fields"`
	TermIDs   []string                 `json:"term_ids"`
}

type snapshotValue struct {
	Kind content.FieldKind `json:"kind"`
	Raw  string            `json:"raw"`
}

// ListedEntry is one row of an entry list. With a working copy wired, HasDraft
// reports a pending draft, DraftTitle is that draft's title (empty when its
// snapshot is unreadable) and DraftUpdatedAt its token.
type ListedEntry struct {
	content.Entry
	HasDraft       bool
	DraftTitle     string
	DraftUpdatedAt time.Time
}

// SetWorkingCopy wires the optional draft and revision stores. Either nil
// leaves the working copy off: drafts answer ErrNoWorkingCopy and Publish
// writes the entry directly without a revision.
func (s *Service) SetWorkingCopy(drafts content.DraftRepository, revisions content.RevisionRepository) {
	if drafts == nil || revisions == nil {
		s.drafts, s.revisions = nil, nil
		return
	}
	s.drafts, s.revisions = drafts, revisions
}

// HasWorkingCopy reports whether drafts and revisions are wired.
func (s *Service) HasWorkingCopy() bool { return s.drafts != nil }

// SaveDraft creates or replaces the entry's draft while it still carries the
// token expected (its UpdatedAt, or zero when the editor saw no draft), and
// otherwise returns *sdk.StaleError with the current token, so one tab never
// overwrites another's autosave. It is the autosave path, so it checks only
// what a half-finished edit can already get right: the entry exists, the body
// is a valid document, and every field is declared by the type. Required
// fields, references and templates are checked on publish.
//
// The new token is the clock at microsecond precision (pgx stores no finer),
// moved past expected when the clock has not: two saves in one tick still
// change it.
func (s *Service) SaveDraft(ctx context.Context, id string, in Input, termIDs []string, expected time.Time) (Draft, error) {
	if s.drafts == nil {
		return Draft{}, ErrNoWorkingCopy
	}
	e, err := s.entries.Get(ctx, id)
	if err != nil {
		return Draft{}, err
	}
	ct, ok := s.registry.Type(e.Type)
	if !ok {
		return Draft{}, fmt.Errorf("content type %q not registered: %w", e.Type, sdk.ErrNotFound)
	}
	body, err := normalizeBody(in.Body)
	if err != nil {
		return Draft{}, err
	}
	snap := snapshot{
		Title: in.Title, Slug: in.Slug, Excerpt: in.Excerpt, Body: body, Author: in.Author, Template: in.Template,
		ParentID: in.ParentID, MenuOrder: in.MenuOrder,
		Fields: map[string]snapshotValue{}, TermIDs: termIDs,
	}
	for key, v := range in.Fields {
		def, declared := ct.Field(key)
		if !declared {
			return Draft{}, sdk.Refuse(content.FieldPath(key), sdk.CodeUnknownField, fmt.Sprintf("is not a field of content type %q", e.Type))
		}
		if len(v.Raw) > content.MaxFieldValueBytes {
			return Draft{}, sdk.Refuse(content.FieldPath(key), sdk.CodeInvalidFormat, fmt.Sprintf("is larger than %d bytes", content.MaxFieldValueBytes))
		}
		snap.Fields[key] = snapshotValue{Kind: def.Kind, Raw: v.Raw}
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		return Draft{}, err
	}
	now := s.clock().UTC().Truncate(time.Microsecond)
	if floor := expected.UTC().Truncate(time.Microsecond).Add(time.Microsecond); !expected.IsZero() && now.Before(floor) {
		now = floor
	}
	d, err := s.drafts.PutDraft(ctx, content.Draft{EntryID: id, Snapshot: string(raw), UpdatedAt: now}, expected)
	if err != nil {
		return Draft{}, err
	}
	return decodeDraft(d)
}

// GetDraft returns the entry's draft, or sdk.ErrNotFound when it has none.
func (s *Service) GetDraft(ctx context.Context, id string) (Draft, error) {
	if s.drafts == nil {
		return Draft{}, ErrNoWorkingCopy
	}
	d, err := s.drafts.GetDraft(ctx, id)
	if err != nil {
		return Draft{}, err
	}
	return decodeDraft(d)
}

// DiscardDraft deletes the entry's draft while it still carries the token
// expected, and otherwise returns *sdk.StaleError with the current token.
// With expected zero and no draft it returns sdk.ErrNotFound. The entry is
// unchanged.
func (s *Service) DiscardDraft(ctx context.Context, id string, expected time.Time) error {
	if s.drafts == nil {
		return ErrNoWorkingCopy
	}
	// A missing entry is not found, never a stale token.
	if _, err := s.entries.Get(ctx, id); err != nil {
		return err
	}
	return s.drafts.DeleteDraft(ctx, id, expected)
}

// ListWithDrafts is List with each row's pending draft, read for the whole
// page in one call. Without a working copy no row has a draft.
func (s *Service) ListWithDrafts(ctx context.Context, q content.EntryQuery) (list.Page[ListedEntry], error) {
	page, err := s.entries.List(ctx, q)
	if err != nil {
		return list.Page[ListedEntry]{}, err
	}
	drafts := map[string]content.Draft{}
	if s.drafts != nil && len(page.Items) > 0 {
		ids := make([]string, len(page.Items))
		for i, e := range page.Items {
			ids[i] = e.ID
		}
		if drafts, err = s.drafts.GetDrafts(ctx, ids); err != nil {
			return list.Page[ListedEntry]{}, err
		}
	}
	return list.MapPage(page, func(e content.Entry) ListedEntry {
		d, ok := drafts[e.ID]
		if !ok {
			return ListedEntry{Entry: e}
		}
		return s.listed(ctx, e, d)
	}), nil
}

// ListPending returns a page of the entries of q.Type that have a draft,
// newest draft first, or ErrNoWorkingCopy when none is wired.
func (s *Service) ListPending(ctx context.Context, q content.DraftQuery) (list.Page[ListedEntry], error) {
	if s.drafts == nil {
		return list.Page[ListedEntry]{}, ErrNoWorkingCopy
	}
	page, err := s.drafts.ListDrafts(ctx, q)
	if err != nil {
		return list.Page[ListedEntry]{}, err
	}
	ids := make([]string, len(page.Items))
	for i, d := range page.Items {
		ids[i] = d.EntryID
	}
	entries, err := s.entries.GetMany(ctx, ids)
	if err != nil {
		return list.Page[ListedEntry]{}, err
	}
	out := list.Page[ListedEntry]{
		Items:      make([]ListedEntry, 0, len(page.Items)),
		NextCursor: page.NextCursor, HasMore: page.HasMore,
		HasPrev: page.HasPrev, PreviousCursor: page.PreviousCursor, Total: page.Total,
	}
	for _, d := range page.Items {
		// An entry deleted since the drafts were read takes its draft with it.
		e, ok := entries[d.EntryID]
		if !ok {
			continue
		}
		out.Items = append(out.Items, s.listed(ctx, e, d))
	}
	return out, nil
}

// WorkingCopy returns the entry as an editor sees it: its draft applied when
// one is pending, otherwise the stored row. Nothing is persisted. The draft
// is applied without publish-time validation, so a half-finished edit still
// previews.
func (s *Service) WorkingCopy(ctx context.Context, id string) (content.Entry, error) {
	e, err := s.entries.Get(ctx, id)
	if err != nil {
		return content.Entry{}, err
	}
	if s.drafts == nil {
		return e, nil
	}
	d, err := s.GetDraft(ctx, id)
	if errors.Is(err, sdk.ErrNotFound) {
		return e, nil
	}
	if err != nil {
		return content.Entry{}, err
	}
	in := d.Input
	if err := e.ApplyEdit(in.Title, in.Excerpt, in.Body, in.Author, e.Status, in.Template, d.UpdatedAt); err != nil {
		return content.Entry{}, err
	}
	if in.Slug != "" {
		// An unsluggable draft slug keeps the live slug here; publish refuses it.
		_ = e.SetSlug(in.Slug)
	}
	if ct, ok := s.registry.Type(e.Type); ok && ct.Hierarchical {
		e.SetHierarchy(in.ParentID, in.MenuOrder)
	}
	e.Fields, e.TermIDs = in.Fields, d.TermIDs
	return e, nil
}

// publishDraft applies d to its entry with full validation and the published
// status (one row write), sets its terms, appends a revision, and deletes the
// draft. There is no transaction across those writes; each is safe to repeat,
// so on a failure the draft stays and publishing again finishes the job. The
// delete is conditional on d's token: an autosave that lands mid-publish
// keeps its newer draft pending instead of being lost.
//
// Two windows remain, both narrow and both accepted without a transaction:
//   - A discard that lands between PublishIfUnchanged's read of d and the
//     entry write here still publishes d: the discard deleted the draft, but
//     its content goes live anyway.
//   - Two publishes holding the same token can both pass the check and both
//     apply d. The result is the same content written twice (two revisions),
//     not a lost edit.
func (s *Service) publishDraft(ctx context.Context, d content.Draft) (content.Entry, error) {
	dec, err := decodeDraft(d)
	if err != nil {
		return content.Entry{}, err
	}
	in := dec.Input
	in.Status = content.StatusPublished
	updated, err := s.edit(ctx, d.EntryID, in)
	if err != nil {
		return content.Entry{}, err
	}
	if err := s.entries.SetTerms(ctx, d.EntryID, dec.TermIDs); err != nil {
		return content.Entry{}, err
	}
	if err := s.appendRevision(ctx, updated, dec.TermIDs); err != nil {
		return content.Entry{}, err
	}
	var stale *sdk.StaleError
	if err := s.drafts.DeleteDraft(ctx, d.EntryID, d.UpdatedAt); err != nil && !errors.As(err, &stale) {
		return content.Entry{}, err
	}
	updated.TermIDs = dec.TermIDs
	s.emit(ctx, newContentPublished(updated.ID))
	return updated, nil
}

// appendRevision records e (with termIDs) as a published state. It does
// nothing when no working copy is wired.
func (s *Service) appendRevision(ctx context.Context, e content.Entry, termIDs []string) error {
	if s.revisions == nil {
		return nil
	}
	snap := snapshot{
		Title: e.Title, Slug: e.Slug, Excerpt: e.Excerpt, Body: e.Body, Author: e.Author, Template: e.Template,
		ParentID: e.ParentID, MenuOrder: e.MenuOrder,
		Fields: make(map[string]snapshotValue, len(e.Fields)), TermIDs: termIDs,
	}
	for k, v := range e.Fields {
		snap.Fields[k] = snapshotValue{Kind: v.Kind, Raw: v.Raw}
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	id, err := s.ids.Generate()
	if err != nil {
		return err
	}
	_, err = s.revisions.AppendRevision(ctx, content.Revision{ID: id, EntryID: e.ID, Snapshot: string(raw), CreatedAt: s.clock().UTC()})
	return err
}

// listed is e's list row with its draft d. An unreadable snapshot is logged
// and lists without a draft title, so one bad draft never fails a page.
func (s *Service) listed(ctx context.Context, e content.Entry, d content.Draft) ListedEntry {
	title, err := draftTitle(d)
	if err != nil {
		slog.Default().ErrorContext(ctx, "entrysvc: draft title unreadable", "entry_id", d.EntryID, "error", err)
	}
	return ListedEntry{Entry: e, HasDraft: true, DraftTitle: title, DraftUpdatedAt: d.UpdatedAt}
}

// draftTitle reads only the title from a stored draft's snapshot.
func draftTitle(d content.Draft) (string, error) {
	var snap struct {
		Title string `json:"title"`
	}
	if err := json.Unmarshal([]byte(d.Snapshot), &snap); err != nil {
		return "", fmt.Errorf("draft for entry %q is unreadable: %w", d.EntryID, err)
	}
	return snap.Title, nil
}

// decodeDraft turns a stored draft into the service's view of it.
func decodeDraft(d content.Draft) (Draft, error) {
	var snap snapshot
	if err := json.Unmarshal([]byte(d.Snapshot), &snap); err != nil {
		return Draft{}, fmt.Errorf("draft for entry %q is unreadable: %w", d.EntryID, err)
	}
	fields := make(content.Fields, len(snap.Fields))
	for k, v := range snap.Fields {
		fields[k] = content.Value{Kind: v.Kind, Raw: v.Raw}
	}
	return Draft{
		EntryID: d.EntryID,
		Input: Input{
			Title: snap.Title, Slug: snap.Slug, Excerpt: snap.Excerpt, Body: snap.Body, Author: snap.Author, Template: snap.Template,
			ParentID: snap.ParentID, MenuOrder: snap.MenuOrder, Fields: fields,
		},
		TermIDs:   snap.TermIDs,
		UpdatedAt: d.UpdatedAt,
	}, nil
}
