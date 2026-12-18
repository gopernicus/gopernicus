package entrysvc

import (
	"context"
	"crypto/rand"
	"errors"
	"strconv"

	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/sdk"
)

// fallbackSlug is the derived slug base when neither the title nor the type
// slug has a letter or digit.
const fallbackSlug = "entry"

// maxSlugProbe is the highest numeric suffix a derived slug tries (-2 … -50)
// before it falls back to a short random suffix.
const maxSlugProbe = 50

// slugSuffixAlphabet and slugSuffixLen shape the random fallback suffix.
const (
	slugSuffixAlphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	slugSuffixLen      = 6
)

// SetReservedSlugs sets the slugs no entry of any type may take: the first
// segments of the site's routes and the singleton type slugs (cms.Register
// builds the set). A singleton's own entry, whose slug is its type slug, is
// exempt. Root types additionally refuse every prefixed type's public base.
func (s *Service) SetReservedSlugs(slugs []string) {
	s.reserved = make(map[string]struct{}, len(slugs))
	for _, slug := range slugs {
		s.reserved[slug] = struct{}{}
	}
}

// isReserved reports whether an entry of ct may not take slug.
func (s *Service) isReserved(ct content.ContentType, slug string) bool {
	if ct.Singleton {
		return false
	}
	if _, ok := s.reserved[slug]; ok {
		return true
	}
	if !ct.Routable || ct.PublicBase() != "" {
		return false
	}
	for _, t := range s.registry.Types() {
		if t.Routable && t.PublicBase() == slug {
			return true
		}
	}
	return false
}

// insert persists a new entry of ct. A singleton is written as is. An
// explicit slug that is reserved or taken is refused on the slug field. A
// derived slug moves to the first free -2, -3, … suffix; when a concurrent
// writer takes it first, the probe runs once more before the refusal. A title
// with no Latin letter or digit derives from the type slug instead (post,
// post-2, …), so no entry takes the empty slug.
func (s *Service) insert(ctx context.Context, ct content.ContentType, e content.Entry, explicit bool) (content.Entry, error) {
	if ct.Singleton {
		return s.entries.Create(ctx, e)
	}
	if explicit {
		if s.isReserved(ct, e.Slug) {
			return content.Entry{}, refuseSlugReserved()
		}
		created, err := s.entries.Create(ctx, e)
		if errors.Is(err, sdk.ErrAlreadyExists) {
			return content.Entry{}, refuseSlugInUse()
		}
		return created, err
	}
	base := e.Slug
	if base == "" {
		base = sdk.Slugify(ct.Slug)
	}
	if base == "" {
		base = fallbackSlug
	}
	for range 2 {
		slug, err := s.availableSlug(ctx, ct, base)
		if err != nil {
			return content.Entry{}, err
		}
		e.Slug = slug
		created, err := s.entries.Create(ctx, e)
		if !errors.Is(err, sdk.ErrAlreadyExists) {
			return created, err
		}
	}
	return content.Entry{}, refuseSlugInUse()
}

// availableSlug returns base when an entry of ct may take it, otherwise the
// first free base-2 … base-50, otherwise base with a short random suffix.
// Each probe costs one GetBySlug lookup.
func (s *Service) availableSlug(ctx context.Context, ct content.ContentType, base string) (string, error) {
	for i := 1; i <= maxSlugProbe; i++ {
		candidate := base
		if i > 1 {
			candidate = base + "-" + strconv.Itoa(i)
		}
		if s.isReserved(ct, candidate) {
			continue
		}
		_, err := s.entries.GetBySlug(ctx, candidate)
		if errors.Is(err, sdk.ErrNotFound) {
			return candidate, nil
		}
		if err != nil {
			return "", err
		}
	}
	return base + "-" + randomSlugSuffix(), nil
}

// randomSlugSuffix returns slugSuffixLen random lowercase letters and digits.
func randomSlugSuffix() string {
	b := make([]byte, slugSuffixLen)
	_, _ = rand.Read(b) // crypto/rand.Read never returns an error
	for i := range b {
		b[i] = slugSuffixAlphabet[int(b[i])%len(slugSuffixAlphabet)]
	}
	return string(b)
}

func refuseSlugInUse() error {
	return sdk.Refuse("slug", content.CodeSlugInUse, "is already in use")
}

func refuseSlugReserved() error {
	return sdk.Refuse("slug", content.CodeSlugReserved, "is reserved")
}
