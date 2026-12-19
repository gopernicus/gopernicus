// Package taxonomy is the bounded context for classifying content with flat
// tags. Other domains reference terms by ID only.
package taxonomy

import (
	"fmt"
	"strings"
	"time"

	"github.com/gopernicus/gopernicus/sdk"
)

// Kind names a term's taxonomy. Tag is the only kind; rows of the retired
// category kind stay in a store untouched and are never read back.
type Kind string

const (
	KindTag Kind = "tag"
)

// Valid reports whether k is a known kind.
func (k Kind) Valid() bool { return k == KindTag }

// Term is a classification term: a flat tag.
type Term struct {
	ID        string
	Kind      Kind
	Slug      string
	Name      string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// NewTerm validates inputs, generates a slug, mints its ID from ids (empty under
// sdk.DatabaseID — the store then assigns the key), and returns a new Term.
// Validation failures wrap sdk.ErrInvalidInput.
func NewTerm(ids sdk.IDGenerator, kind Kind, name string, now time.Time) (Term, error) {
	name = strings.TrimSpace(name)
	if err := validate(kind, name); err != nil {
		return Term{}, err
	}

	now = now.UTC()
	return Term{
		ID:        ids.MustGenerate(),
		Kind:      kind,
		Slug:      sdk.Slugify(name),
		Name:      name,
		CreatedAt: now,
		UpdatedAt: now,
	}, nil
}

// ApplyEdit updates the mutable fields in place and bumps UpdatedAt. The slug
// is kept: a rename never moves a term's public URL (SetSlug does that).
func (t *Term) ApplyEdit(name string, now time.Time) error {
	name = strings.TrimSpace(name)
	if err := validate(t.Kind, name); err != nil {
		return err
	}

	t.Name = name
	t.UpdatedAt = now.UTC()
	return nil
}

// SetSlug sets the slug explicitly, slugified. A slug with no letter or digit
// wraps sdk.ErrInvalidInput.
func (t *Term) SetSlug(slug string) error {
	s := sdk.Slugify(slug)
	if s == "" {
		return fmt.Errorf("slug must contain at least one alphanumeric character: %w", sdk.ErrInvalidInput)
	}
	t.Slug = s
	return nil
}

func validate(kind Kind, name string) error {
	if !kind.Valid() {
		return fmt.Errorf("invalid kind %q: %w", kind, sdk.ErrInvalidInput)
	}
	if name == "" {
		return fmt.Errorf("name is required: %w", sdk.ErrInvalidInput)
	}
	if sdk.Slugify(name) == "" {
		return fmt.Errorf("name must contain an alphanumeric character: %w", sdk.ErrInvalidInput)
	}
	return nil
}
