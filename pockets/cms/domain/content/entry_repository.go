package content

import (
	"context"
	"fmt"
	"slices"

	"github.com/gopernicus/gopernicus/sdk"
	"github.com/gopernicus/gopernicus/sdk/pkg/list"
)

// EntryQuery is a type-scoped, optionally status-filtered list query over
// entries. It embeds the generic cursor Request. Type is required for
// type-scoped lists (the spine is shared, so an unfiltered list mixes types);
// an empty Status matches any status. Types is honoured by ListByTerm only,
// which takes exactly one of Type and Types (see TermTypes).
type EntryQuery struct {
	Type   string   // content type slug; required for type-scoped lists
	Types  []string // ListByTerm only: entries of any of these types
	Status Status   // "" = any status
	list.Request
}

// ListType is the type a List over q matches: Type, as before (an empty Type
// matches no entry). Types is for ListByTerm only, so a List query setting it
// is sdk.ErrInvalidInput. Every store resolves its List filter through it.
func (q EntryQuery) ListType() (string, error) {
	if len(q.Types) > 0 {
		return "", fmt.Errorf("entry query sets Types, which only ListByTerm honours: %w", sdk.ErrInvalidInput)
	}
	return q.Type, nil
}

// TermTypes is the type set a ListByTerm over q matches: Types when set, else
// Type alone. Both set, neither, or a blank element in Types is
// sdk.ErrInvalidInput. A duplicate element is allowed and matches as one.
// Every store resolves its ListByTerm filter through it, so they refuse alike.
func (q EntryQuery) TermTypes() ([]string, error) {
	switch {
	case q.Type != "" && len(q.Types) > 0:
		return nil, fmt.Errorf("entry query sets both Type and Types: %w", sdk.ErrInvalidInput)
	case q.Type != "":
		return []string{q.Type}, nil
	case len(q.Types) > 0:
		if slices.Contains(q.Types, "") {
			return nil, fmt.Errorf("entry query Types holds a blank type: %w", sdk.ErrInvalidInput)
		}
		return q.Types, nil
	default:
		return nil, fmt.Errorf("entry query by term needs Type or Types: %w", sdk.ErrInvalidInput)
	}
}

// EntryRepository is the single generic port for persisting all content
// (plan §4). One port replaces the former per-type PostRepository/PageRepository
// because every type rides the shared Entry + EAV rail. Implemented by
// stores/turso (entries + entry_fields) and the in-memory example store.
type EntryRepository interface {
	// Create persists a new entry and its custom fields. A slug another entry
	// of any type holds returns sdk.ErrAlreadyExists.
	Create(ctx context.Context, e Entry) (Entry, error)

	// Update persists changes to the entry with the given id, replacing its
	// custom fields. A missing id returns sdk.ErrNotFound; a slug another
	// entry of any type holds returns sdk.ErrAlreadyExists.
	Update(ctx context.Context, id string, e Entry) (Entry, error)

	// Get returns the entry with the given id — spine, custom fields, and term
	// IDs — or sdk.ErrNotFound.
	Get(ctx context.Context, id string) (Entry, error)

	// GetMany returns the entries with the given ids — spine and custom
	// fields, without term IDs — keyed by id. Absent ids are left out (never
	// an error); an empty ids returns an empty map.
	GetMany(ctx context.Context, ids []string) (map[string]Entry, error)

	// GetBySlug returns the entry with the given slug, whatever its type, or
	// sdk.ErrNotFound. Slugs are unique across every type.
	GetBySlug(ctx context.Context, slug string) (Entry, error)

	// Delete removes the entry (and its fields/terms via cascade), or returns
	// sdk.ErrNotFound.
	Delete(ctx context.Context, id string) error

	// List returns a cursor-paginated page of entries of q.Type matching q; a
	// query setting Types is sdk.ErrInvalidInput (see ListType).
	List(ctx context.Context, q EntryQuery) (list.Page[Entry], error)

	// ListByTerm returns a cursor-paginated page of entries matching q that are
	// associated with termID, across the types q.TermTypes resolves; a query
	// setting both Type and Types, or neither, is sdk.ErrInvalidInput.
	ListByTerm(ctx context.Context, termID string, q EntryQuery) (list.Page[Entry], error)

	// SetTerms replaces the entry's taxonomy associations with termIDs.
	SetTerms(ctx context.Context, entryID string, termIDs []string) error
}
