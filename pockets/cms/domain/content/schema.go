package content

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/gopernicus/gopernicus/sdk"
)

// RootPrefix is the RoutePrefix that puts a type at the site root
// (/{slug}). Any number of types may sit there: slugs are unique across
// every type.
const RootPrefix = "/"

// FieldDef declares one custom field of a content type: its storage key, its
// editor label, its kind, and validation/render hints. FieldDefs are
// code-authored data (locked decision 3) — there is no DB-stored schema and no
// field-builder UI in v1. The generated editor renders one input per FieldDef.
type FieldDef struct {
	Key      string     // storage key in entry_fields
	Label    string     // editor label; "" → derived from Key
	Kind     FieldKind  // governs coercion + which editor input renders
	Required bool       // enforced on write by the Registry
	RelTo    string     // KindRelation: target content type slug
	Help     string     // optional editor help text
	Fields   []FieldDef // KindList: the fields of each item
	Blocks   []string   // KindBlocks: allowed block types; empty allows every registered block
	Options  []Option   // KindSelect: the allowed values, in display order
}

// DisplayLabel returns Label, or a title-cased fallback derived from Key.
func (d FieldDef) DisplayLabel() string {
	if d.Label != "" {
		return d.Label
	}
	if d.Key == "" {
		return ""
	}
	return strings.ToUpper(d.Key[:1]) + d.Key[1:]
}

// ContentType is a registered kind of content (locked decision 2: seed types
// Article and Page are registrations, not structs). It is the WordPress
// "post type": a slug, display names, the custom FieldDefs beyond the frozen
// spine, the templates it may render with, and the spine capabilities it opts
// into (Hierarchical → parent_id/menu_order; Routable → a public route).
type ContentType struct {
	Slug         string     // "article","page","product"
	Singular     string     // "Article"
	Plural       string     // "Articles"
	Fields       []FieldDef // custom fields beyond the spine
	Templates    []string   // supported template names; [0] = default
	Hierarchical bool       // gates parent_id/menu_order (pages)
	// Routable enables a public route for entries of this type.
	// It defaults to false, even when RoutePrefix is set.
	Routable bool
	// RoutePrefix is the public URL prefix: one slug segment ("showcase" →
	// /showcase/{slug}), RootPrefix ("/") for the site root, or "" for the
	// default (hierarchical types at the root, the rest under their plural).
	RoutePrefix string
	// Singleton types hold exactly one entry (site settings): its slug is the
	// type slug, so the slug uniqueness every store enforces refuses a second
	// one, and the slug is reserved for it across every type. A singleton is
	// neither Hierarchical nor Routable.
	Singleton bool
}

// AdminBase returns the URL path segment for this type's admin routes, derived
// from the plural display name (e.g. "Articles" → "articles"). Admin lives at
// /{AdminBase}, /{AdminBase}/new, /{AdminBase}/{id}/edit, etc.
func (c ContentType) AdminBase() string {
	return sdk.Slugify(c.Plural)
}

// PublicBase returns the URL prefix segment for this routable type's public
// pages, "" for a type at the site root (/{slug}). RoutePrefix overrides
// (RootPrefix maps to ""); otherwise hierarchical types are flat at the site
// root and the rest sit under their plural (/{plural}/{slug}).
func (c ContentType) PublicBase() string {
	if c.RoutePrefix == RootPrefix {
		return ""
	}
	if c.RoutePrefix != "" {
		return c.RoutePrefix
	}
	if c.Hierarchical {
		return ""
	}
	return sdk.Slugify(c.Plural)
}

// PublicPath returns the public URL path of an entry of ct with the given
// slug: /{slug} for a type at the site root, /{base}/{slug} otherwise. It is
// the one place a public entry path is built.
func PublicPath(ct ContentType, slug string) string {
	if base := ct.PublicBase(); base != "" {
		return "/" + base + "/" + slug
	}
	return "/" + slug
}

// DefaultTemplate returns the type's default template name (Templates[0]), or
// "default" when none are declared.
func (c ContentType) DefaultTemplate() string {
	if len(c.Templates) == 0 {
		return "default"
	}
	return c.Templates[0]
}

// SupportsTemplate reports whether template is one of the type's declared
// templates. A type with no declared templates accepts only "default".
func (c ContentType) SupportsTemplate(template string) bool {
	if template == "" {
		return true
	}
	if slices.Contains(c.Templates, template) {
		return true
	}
	return len(c.Templates) == 0 && template == "default"
}

// Field returns the FieldDef with the given key and whether it was found.
func (c ContentType) Field(key string) (FieldDef, bool) {
	return fieldByKey(c.Fields, key)
}

func fieldByKey(defs []FieldDef, key string) (FieldDef, bool) {
	for _, f := range defs {
		if f.Key == key {
			return f, true
		}
	}
	return FieldDef{}, false
}

// validateType enforces ContentType invariants at registration time. Kinds must
// be core kinds or already registered; block-type references are checked later
// by Registry.Check, so blocks may register after the types that use them.
func (r *Registry) validateType(c ContentType) error {
	if strings.TrimSpace(c.Slug) == "" {
		return fmt.Errorf("content type slug is required: %w", sdk.ErrInvalidInput)
	}
	if strings.TrimSpace(c.Singular) == "" || strings.TrimSpace(c.Plural) == "" {
		return fmt.Errorf("content type %q needs Singular and Plural names: %w", c.Slug, sdk.ErrInvalidInput)
	}
	if c.Singleton && (c.Hierarchical || c.Routable) {
		return fmt.Errorf("content type %q: a singleton cannot be Hierarchical or Routable: %w", c.Slug, sdk.ErrInvalidInput)
	}
	if c.RoutePrefix != "" && c.RoutePrefix != RootPrefix && !validSegment(c.RoutePrefix) {
		return fmt.Errorf("content type %q: RoutePrefix %q must be one segment of lowercase letters, digits, - or _, or %q for the site root: %w", c.Slug, c.RoutePrefix, RootPrefix, sdk.ErrInvalidInput)
	}
	return r.validateFieldDefs("content type "+strconv.Quote(c.Slug), c.Fields)
}

// validateFieldDefs checks a field set (a type's, a block's, or a list's item
// fields): keys present and unique, kinds known, and per-kind requirements.
func (r *Registry) validateFieldDefs(owner string, defs []FieldDef) error {
	seen := make(map[string]struct{}, len(defs))
	for _, f := range defs {
		if strings.TrimSpace(f.Key) == "" {
			return fmt.Errorf("%s has a field with no Key: %w", owner, sdk.ErrInvalidInput)
		}
		if _, dup := seen[f.Key]; dup {
			return fmt.Errorf("%s has duplicate field key %q: %w", owner, f.Key, sdk.ErrInvalidInput)
		}
		seen[f.Key] = struct{}{}
		if !f.Kind.Valid() {
			if _, ok := r.kinds[f.Kind]; !ok {
				return fmt.Errorf("%s field %q has invalid kind %q: %w", owner, f.Key, f.Kind, sdk.ErrInvalidInput)
			}
		}
		switch f.Kind {
		case KindRelation:
			if strings.TrimSpace(f.RelTo) == "" {
				return fmt.Errorf("%s relation field %q needs RelTo: %w", owner, f.Key, sdk.ErrInvalidInput)
			}
		case KindSelect:
			if len(f.Options) == 0 {
				return fmt.Errorf("%s select field %q needs Options: %w", owner, f.Key, sdk.ErrInvalidInput)
			}
			values := make(map[string]struct{}, len(f.Options))
			for _, o := range f.Options {
				if o.Value == "" {
					return fmt.Errorf("%s select field %q has an empty option value: %w", owner, f.Key, sdk.ErrInvalidInput)
				}
				if _, dup := values[o.Value]; dup {
					return fmt.Errorf("%s select field %q repeats option %q: %w", owner, f.Key, o.Value, sdk.ErrInvalidInput)
				}
				values[o.Value] = struct{}{}
			}
		case KindList:
			if len(f.Fields) == 0 {
				return fmt.Errorf("%s list field %q needs item Fields: %w", owner, f.Key, sdk.ErrInvalidInput)
			}
			if err := r.validateFieldDefs(owner+" list "+strconv.Quote(f.Key), f.Fields); err != nil {
				return err
			}
		}
	}
	return nil
}

// validName reports whether s is a type or kind name: lowercase letters,
// digits, "-" and "_", optionally namespaced once as "plugin/name".
func validName(s string) bool {
	parts := strings.Split(s, "/")
	if len(parts) > 2 {
		return false
	}
	for _, p := range parts {
		if !validSegment(p) {
			return false
		}
	}
	return true
}

// validSegment reports whether s is one non-empty path segment of lowercase
// letters, digits, "-" and "_".
func validSegment(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}
