package cms

import (
	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
)

// SeedTypes returns the two built-in content types every CMS ships with —
// Article and Page — exactly as WordPress ships `post` and `page`. They are
// registrations, not Go structs (plan locked decision 2): Article is a flat,
// routable blog type; Page is hierarchical and flat-routed at the site root.
// Register always registers them; themes and their tests render them.
func SeedTypes() []content.ContentType {
	return []content.ContentType{
		{
			Slug:      "article",
			Singular:  "Article",
			Plural:    "Articles",
			Templates: []string{"default"},
			Routable:  true,
		},
		{
			Slug:         "page",
			Singular:     "Page",
			Plural:       "Pages",
			Templates:    []string{"default"},
			Hierarchical: true,
			Routable:     true,
		},
	}
}

// registerSeedTypes registers SeedTypes.
func registerSeedTypes(r *content.Registry) error {
	for _, ct := range SeedTypes() {
		if err := r.Register(ct); err != nil {
			return err
		}
	}
	return nil
}
