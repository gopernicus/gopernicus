// Package entrysvc holds the content use-case service for the Registry model:
// one generic service over content.EntryRepository, driven by a *content.Registry
// for field validation. It replaces the per-type contentsvc (post + page) — all
// content types share this one service. Kept internal so it is NOT part of the
// pocket's public SemVer surface (plan §5/B3); hosts compose through
// cms.Register, not by importing the service.
package entrysvc

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/content/richtext"
	"github.com/gopernicus/gopernicus/sdk"
	sdkevents "github.com/gopernicus/gopernicus/sdk/capabilities/events"

	"github.com/gopernicus/gopernicus/sdk/pkg/list"
)

// Clock returns the current time. Injected so tests can pin timestamps.
type Clock func() time.Time

// Input is the host-agnostic write payload for an entry: the spine fields plus
// the custom Fields bag and hierarchy hints. The service validates Fields
// against the type's FieldDefs and gates hierarchy on the type's Hierarchical
// capability. Body is a rich-text document (JSON) or plain text, which is
// lifted to one; it is always stored as canonical document JSON.
type Input struct {
	Title string
	// Slug, when set, is the entry's URL slug (slugified); one that is taken
	// or reserved is refused on the slug field. Empty derives it from Title
	// on create (moving to a free -2, -3, … suffix) and keeps the current slug
	// on edit, so a title edit never moves a published URL. Singletons always
	// take the type's slug.
	Slug      string
	Excerpt   string
	Body      string
	Author    string
	Status    content.Status
	Template  string
	ParentID  string
	MenuOrder int
	Fields    content.Fields
}

// Service implements the content use cases over a content.EntryRepository,
// driven by a Registry. It accepts the repository interface and returns concrete
// structs (accept interfaces, return structs).
type Service struct {
	entries  content.EntryRepository
	registry *content.Registry
	// ids is the app-chosen entity-ID strategy (cms.Config.IDs); zero value →
	// default nanoids.
	ids    sdk.IDGenerator
	clock  Clock
	events sdkevents.Emitter

	// drafts and revisions are the optional working copy (SetWorkingCopy).
	drafts    content.DraftRepository
	revisions content.RevisionRepository

	// reserved holds the slugs no entry may take (SetReservedSlugs).
	reserved map[string]struct{}
}

// NewService constructs a Service. A nil clock defaults to time.Now. ids is the
// app's entity-ID strategy (cms.Config.IDs). The optional trailing emitter is
// the best-effort content-event rail (Mount.Events): omitted or nil, it defaults
// to sdkevents.Noop so emit call sites stay unconditional and a nil host bus
// simply drops events.
func NewService(entries content.EntryRepository, registry *content.Registry, ids sdk.IDGenerator, clock Clock, emitter ...sdkevents.Emitter) *Service {
	if clock == nil {
		clock = time.Now
	}
	var out sdkevents.Emitter = sdkevents.Noop{}
	if len(emitter) > 0 && emitter[0] != nil {
		out = emitter[0]
	}
	return &Service{entries: entries, registry: registry, ids: ids, clock: clock, events: out}
}

// emit publishes a content event best-effort AFTER a domain write has already
// succeeded (design §3): an emit error is logged, never returned to the caller.
func (s *Service) emit(ctx context.Context, evt sdkevents.Event) {
	if err := s.events.Emit(ctx, evt); err != nil {
		slog.Default().ErrorContext(ctx, "entrysvc: content event emit failed", "type", evt.Type(), "error", err)
	}
}

// Create validates and persists a new entry of the given type.
func (s *Service) Create(ctx context.Context, typeSlug string, in Input) (content.Entry, error) {
	ct, ok := s.registry.Type(typeSlug)
	if !ok {
		return content.Entry{}, fmt.Errorf("content type %q not registered: %w", typeSlug, sdk.ErrNotFound)
	}

	body, err := normalizeBody(in.Body)
	if err != nil {
		return content.Entry{}, err
	}
	e, err := content.NewEntry(s.ids, typeSlug, in.Title, in.Excerpt, body, in.Author, in.Status, in.Template, s.clock())
	if err != nil {
		return content.Entry{}, err
	}
	if in.Slug != "" {
		if err := e.SetSlug(in.Slug); err != nil {
			return content.Entry{}, err
		}
	}
	if ct.Singleton {
		e.Slug = ct.Slug
	}
	if !ct.SupportsTemplate(e.Template) {
		return content.Entry{}, sdk.Refuse("template", sdk.CodeInvalidFormat, fmt.Sprintf("content type %q does not support template %q", typeSlug, e.Template))
	}
	if ct.Hierarchical {
		e.SetHierarchy(in.ParentID, in.MenuOrder)
	}
	if e.Fields, err = s.validateFields(ctx, typeSlug, in.Fields); err != nil {
		return content.Entry{}, err
	}
	created, err := s.insert(ctx, ct, e, in.Slug != "")
	if err != nil {
		return content.Entry{}, err
	}
	s.emit(ctx, newContentUpdated(created.ID))
	return created, nil
}

// Edit loads the entry, applies the spine edit and revalidated fields, and
// persists it.
func (s *Service) Edit(ctx context.Context, id string, in Input) (content.Entry, error) {
	updated, err := s.edit(ctx, id, in)
	if err != nil {
		return content.Entry{}, err
	}
	s.emit(ctx, newContentUpdated(updated.ID))
	return updated, nil
}

// edit is Edit without the event, so Publish can apply a draft and emit
// content.published instead.
func (s *Service) edit(ctx context.Context, id string, in Input) (content.Entry, error) {
	e, err := s.entries.Get(ctx, id)
	if err != nil {
		return content.Entry{}, err
	}
	ct, ok := s.registry.Type(e.Type)
	if !ok {
		return content.Entry{}, fmt.Errorf("content type %q not registered: %w", e.Type, sdk.ErrNotFound)
	}
	body, err := normalizeBody(in.Body)
	if err != nil {
		return content.Entry{}, err
	}
	if err := e.ApplyEdit(in.Title, in.Excerpt, body, in.Author, in.Status, in.Template, s.clock()); err != nil {
		return content.Entry{}, err
	}
	current := e.Slug
	if in.Slug != "" {
		if err := e.SetSlug(in.Slug); err != nil {
			return content.Entry{}, err
		}
	}
	if ct.Singleton {
		e.Slug = ct.Slug
	}
	// A kept slug is never re-checked, so an entry whose slug became reserved
	// still saves.
	if e.Slug != current && s.isReserved(ct, e.Slug) {
		return content.Entry{}, refuseSlugReserved()
	}
	if !ct.SupportsTemplate(e.Template) {
		return content.Entry{}, sdk.Refuse("template", sdk.CodeInvalidFormat, fmt.Sprintf("content type %q does not support template %q", e.Type, e.Template))
	}
	if ct.Hierarchical {
		e.SetHierarchy(in.ParentID, in.MenuOrder)
	}
	if e.Fields, err = s.validateFields(ctx, e.Type, in.Fields); err != nil {
		return content.Entry{}, err
	}
	updated, err := s.entries.Update(ctx, id, e)
	if errors.Is(err, sdk.ErrAlreadyExists) && !ct.Singleton {
		return content.Entry{}, refuseSlugInUse()
	}
	return updated, err
}

// Get returns the entry with the given id, or sdk.ErrNotFound.
func (s *Service) Get(ctx context.Context, id string) (content.Entry, error) {
	return s.entries.Get(ctx, id)
}

// GetBySlug returns the entry of type typ with the given slug, or
// sdk.ErrNotFound, also when an entry of another type holds the slug.
func (s *Service) GetBySlug(ctx context.Context, typ, slug string) (content.Entry, error) {
	e, err := s.entries.GetBySlug(ctx, slug)
	if err != nil {
		return content.Entry{}, err
	}
	if e.Type != typ {
		return content.Entry{}, sdk.ErrNotFound
	}
	return e, nil
}

// GetBySlugAnyType returns the entry with the given slug, whatever its type,
// or sdk.ErrNotFound. Only the site-root route uses it; every other lookup
// names its type.
func (s *Service) GetBySlugAnyType(ctx context.Context, slug string) (content.Entry, error) {
	return s.entries.GetBySlug(ctx, slug)
}

// GetMany returns the entries with the given ids (spine and fields), keyed by
// id; absent ids are left out.
func (s *Service) GetMany(ctx context.Context, ids []string) (map[string]content.Entry, error) {
	return s.entries.GetMany(ctx, ids)
}

// GetSingleton returns the one entry of a singleton type (site settings), or
// sdk.ErrNotFound when it has not been created yet. A non-singleton type is
// sdk.ErrInvalidInput.
func (s *Service) GetSingleton(ctx context.Context, typeSlug string) (content.Entry, error) {
	ct, ok := s.registry.Type(typeSlug)
	if !ok {
		return content.Entry{}, fmt.Errorf("content type %q not registered: %w", typeSlug, sdk.ErrNotFound)
	}
	if !ct.Singleton {
		return content.Entry{}, fmt.Errorf("content type %q is not a singleton: %w", typeSlug, sdk.ErrInvalidInput)
	}
	return s.GetBySlug(ctx, typeSlug, ct.Slug)
}

// List returns a cursor-paginated page of entries matching q.
func (s *Service) List(ctx context.Context, q content.EntryQuery) (list.Page[content.Entry], error) {
	return s.entries.List(ctx, q)
}

// ListByTerm returns a cursor-paginated page of entries matching q associated
// with termID.
func (s *Service) ListByTerm(ctx context.Context, termID string, q content.EntryQuery) (list.Page[content.Entry], error) {
	return s.entries.ListByTerm(ctx, termID, q)
}

// PublishIfUnchanged publishes the entry while its draft still carries the
// token expected (zero: the caller saw no draft), and otherwise returns
// *sdk.StaleError with the current token, so nobody publishes a draft they
// have not seen. With a draft pending it applies the draft (fully validated),
// then its terms, appends a revision and deletes the draft; see publishDraft.
// Otherwise it marks the stored row published and, with a working copy wired,
// appends a revision. The token is ignored when no working copy is wired.
func (s *Service) PublishIfUnchanged(ctx context.Context, id string, expected time.Time) (content.Entry, error) {
	e, err := s.entries.Get(ctx, id)
	if err != nil {
		return content.Entry{}, err
	}
	if s.drafts != nil {
		d, err := s.drafts.GetDraft(ctx, id)
		if err != nil && !errors.Is(err, sdk.ErrNotFound) {
			return content.Entry{}, err
		}
		if !d.UpdatedAt.Equal(expected) {
			return content.Entry{}, &sdk.StaleError{CurrentUpdatedAt: d.UpdatedAt}
		}
		if err == nil {
			return s.publishDraft(ctx, d)
		}
	}
	e.Publish(s.clock())
	updated, err := s.entries.Update(ctx, id, e)
	if err != nil {
		return content.Entry{}, err
	}
	if err := s.appendRevision(ctx, updated, e.TermIDs); err != nil {
		return content.Entry{}, err
	}
	s.emit(ctx, newContentPublished(updated.ID))
	return updated, nil
}

// Unpublish loads the entry, returns it to draft, and persists it. A
// singleton (site settings) is refused with sdk.ErrInvalidInput: public reads
// ignore a singleton's status, so unpublishing it would hide nothing.
func (s *Service) Unpublish(ctx context.Context, id string) (content.Entry, error) {
	e, err := s.entries.Get(ctx, id)
	if err != nil {
		return content.Entry{}, err
	}
	if ct, ok := s.registry.Type(e.Type); ok && ct.Singleton {
		return content.Entry{}, fmt.Errorf("content type %q is a singleton and cannot be unpublished: %w", e.Type, sdk.ErrInvalidInput)
	}
	e.Unpublish(s.clock())
	updated, err := s.entries.Update(ctx, id, e)
	if err != nil {
		return content.Entry{}, err
	}
	s.emit(ctx, newContentUpdated(updated.ID))
	return updated, nil
}

// Delete removes the entry.
func (s *Service) Delete(ctx context.Context, id string) error {
	if err := s.entries.Delete(ctx, id); err != nil {
		return err
	}
	s.emit(ctx, newContentDeleted(id))
	return nil
}

// SetTerms replaces the entry's taxonomy associations.
func (s *Service) SetTerms(ctx context.Context, entryID string, termIDs []string) error {
	if err := s.entries.SetTerms(ctx, entryID, termIDs); err != nil {
		return err
	}
	s.emit(ctx, newContentUpdated(entryID))
	return nil
}

// validateFields runs the Registry's schema validation (required, kind
// coercion, structured values) and then verifies that every relation reference
// — top-level or nested inside blocks and lists — resolves to an existing entry
// of the declared RelTo type. Existence is enforced here, where the store is in
// reach.
func (s *Service) validateFields(ctx context.Context, typeSlug string, in content.Fields) (content.Fields, error) {
	out, refs, err := s.registry.ValidateEntryFields(typeSlug, in)
	if err != nil {
		return nil, err
	}
	for _, ref := range refs {
		if ref.Kind != content.KindRelation {
			continue
		}
		target, err := s.entries.Get(ctx, ref.ID)
		if err != nil {
			if errors.Is(err, sdk.ErrNotFound) {
				return nil, sdk.Refuse(content.FieldPath(ref.Path), sdk.CodeUnknownReference, fmt.Sprintf("points to missing entry %q", ref.ID))
			}
			return nil, err
		}
		if target.Type != ref.RelTo {
			return nil, sdk.Refuse(content.FieldPath(ref.Path), sdk.CodeInvalidFormat, fmt.Sprintf("must point to a %q, got %q", ref.RelTo, target.Type))
		}
	}
	return out, nil
}

// normalizeBody stores Body as a canonical rich-text document, lifting plain
// text, within the per-value size limit.
func normalizeBody(raw string) (string, error) {
	if len(raw) > content.MaxFieldValueBytes {
		return "", sdk.Refuse("body", sdk.CodeInvalidFormat, fmt.Sprintf("is larger than %d bytes", content.MaxFieldValueBytes))
	}
	body, err := richtext.NormalizeString(raw)
	if err != nil {
		return "", richtext.RefuseAt("body", err)
	}
	return body, nil
}
