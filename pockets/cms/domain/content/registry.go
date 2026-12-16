package content

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/gopernicus/gopernicus/sdk"
	"github.com/gopernicus/gopernicus/sdk/pkg/web"
)

// templateSep separates type slug from template name in the render map. The NUL
// byte cannot appear in a slug or template name, so it is a collision-free join.
const templateSep = "\x00"

// TemplateFunc renders one entry of a given (type, template) to a web.Renderer.
// It is dev-authored templ (locked decision 3): presentation stays typed even
// though the content core is dynamic. The host binds these via RegisterTemplate.
type TemplateFunc func(e Entry) web.Renderer

// TemplateBinding binds a render func to a registered type's template. It is the
// per-entry render seam as data: a Views value carries its seed bindings (see
// cms.Register), and a host supplies custom ones via cms.Config.Templates.
type TemplateBinding struct {
	Type     string
	Template string
	Fn       TemplateFunc
}

// Registry holds the registered content types and their per-(type, template)
// render funcs (plan §3). It is the WordPress "post type" table built as code,
// not data: adding a type is a registration, never a migration. Construct one
// with NewRegistry, populate it during pocket/host registration, then treat it
// as read-only while serving.
type Registry struct {
	types      map[string]ContentType
	order      []string // registration order, for stable Types()
	templates  map[string]TemplateFunc
	blocks     map[string]BlockDef
	blockOrder []string // registration order, for stable Blocks()
	kinds      map[FieldKind]FieldKindDef
	kindOrder  []FieldKind
}

// NewRegistry returns an empty Registry (the core field kinds are built in).
func NewRegistry() *Registry {
	return &Registry{
		types:     make(map[string]ContentType),
		templates: make(map[string]TemplateFunc),
		blocks:    make(map[string]BlockDef),
		kinds:     make(map[FieldKind]FieldKindDef),
	}
}

// Register adds a content type. It validates the type and rejects a duplicate
// slug. Registration order is preserved for Types().
func (r *Registry) Register(ct ContentType) error {
	if err := r.validateType(ct); err != nil {
		return err
	}
	if _, dup := r.types[ct.Slug]; dup {
		return fmt.Errorf("content type %q already registered: %w", ct.Slug, sdk.ErrAlreadyExists)
	}
	r.types[ct.Slug] = ct
	r.order = append(r.order, ct.Slug)
	return nil
}

// RegisterKind adds a field kind beyond the core set. Its name must be
// namespaced ("plugin/name"), unique, and come with a Validate func. Register a
// kind before any type or block that uses it.
func (r *Registry) RegisterKind(k FieldKindDef) error {
	name := string(k.Name)
	if !validName(name) || !strings.Contains(name, "/") {
		return fmt.Errorf("field kind %q must be a namespaced name like \"plugin/kind\": %w", name, sdk.ErrInvalidInput)
	}
	if k.Validate == nil {
		return fmt.Errorf("field kind %q needs a Validate func: %w", name, sdk.ErrInvalidInput)
	}
	if _, dup := r.kinds[k.Name]; dup {
		return fmt.Errorf("field kind %q already registered: %w", name, sdk.ErrAlreadyExists)
	}
	r.kinds[k.Name] = k
	r.kindOrder = append(r.kindOrder, k.Name)
	return nil
}

// Kinds returns the registered (non-core) field kinds in registration order.
func (r *Registry) Kinds() []FieldKindDef {
	out := make([]FieldKindDef, 0, len(r.kindOrder))
	for _, k := range r.kindOrder {
		out = append(out, r.kinds[k])
	}
	return out
}

// RegisterBlock adds a block type. Its fields are validated like a content
// type's; references to other block types are checked by Check.
func (r *Registry) RegisterBlock(b BlockDef) error {
	if !validName(b.Type) {
		return fmt.Errorf("block type %q must be lowercase letters, digits, - or _, optionally \"plugin/name\": %w", b.Type, sdk.ErrInvalidInput)
	}
	if _, dup := r.blocks[b.Type]; dup {
		return fmt.Errorf("block type %q already registered: %w", b.Type, sdk.ErrAlreadyExists)
	}
	if err := r.validateFieldDefs("block "+strconv.Quote(b.Type), b.Fields); err != nil {
		return err
	}
	r.blocks[b.Type] = b
	r.blockOrder = append(r.blockOrder, b.Type)
	return nil
}

// Block returns the registered block type and whether it was found.
func (r *Registry) Block(typ string) (BlockDef, bool) {
	b, ok := r.blocks[typ]
	return b, ok
}

// Blocks returns the registered block types in registration order.
func (r *Registry) Blocks() []BlockDef {
	out := make([]BlockDef, 0, len(r.blockOrder))
	for _, t := range r.blockOrder {
		out = append(out, r.blocks[t])
	}
	return out
}

// Check verifies cross-references once registration is complete: every block
// type a blocks field allows is registered, and a blocks field that allows every
// block has at least one to allow. cms.Register calls it after all types and
// blocks are in; a failure means the wiring is wrong, so it is a boot error.
func (r *Registry) Check() error {
	for _, slug := range r.order {
		if err := r.checkRefs("content type "+strconv.Quote(slug), r.types[slug].Fields); err != nil {
			return err
		}
	}
	for _, typ := range r.blockOrder {
		if err := r.checkRefs("block "+strconv.Quote(typ), r.blocks[typ].Fields); err != nil {
			return err
		}
	}
	return nil
}

func (r *Registry) checkRefs(owner string, defs []FieldDef) error {
	for _, f := range defs {
		switch f.Kind {
		case KindBlocks:
			if len(f.Blocks) == 0 && len(r.blocks) == 0 {
				return fmt.Errorf("%s blocks field %q allows every block, but no block types are registered: %w", owner, f.Key, sdk.ErrInvalidInput)
			}
			for _, t := range f.Blocks {
				if _, ok := r.blocks[t]; !ok {
					return fmt.Errorf("%s blocks field %q allows unregistered block type %q: %w", owner, f.Key, t, sdk.ErrInvalidInput)
				}
			}
		case KindList:
			if err := r.checkRefs(owner+" list "+strconv.Quote(f.Key), f.Fields); err != nil {
				return err
			}
		}
	}
	return nil
}

// RegisterTemplate binds a render func to a (type, template) pair. The type must
// be registered and must declare the template (per ContentType.SupportsTemplate);
// fn must be non-nil. An empty template binds the type's default.
func (r *Registry) RegisterTemplate(typeSlug, template string, fn TemplateFunc) error {
	ct, ok := r.types[typeSlug]
	if !ok {
		return fmt.Errorf("content type %q not registered: %w", typeSlug, sdk.ErrNotFound)
	}
	if fn == nil {
		return fmt.Errorf("template func for %q/%q is nil: %w", typeSlug, template, sdk.ErrInvalidInput)
	}
	if template == "" {
		template = ct.DefaultTemplate()
	}
	if !ct.SupportsTemplate(template) {
		return fmt.Errorf("content type %q does not declare template %q: %w", typeSlug, template, sdk.ErrInvalidInput)
	}
	r.templates[typeSlug+templateSep+template] = fn
	return nil
}

// Type returns the registered content type for slug and whether it was found.
func (r *Registry) Type(slug string) (ContentType, bool) {
	ct, ok := r.types[slug]
	return ct, ok
}

// Types returns the registered content types in registration order.
func (r *Registry) Types() []ContentType {
	out := make([]ContentType, 0, len(r.order))
	for _, slug := range r.order {
		out = append(out, r.types[slug])
	}
	return out
}

// Render resolves the render func for e's (Type, Template) and applies it. When
// the exact template is unbound it falls back to the type's default template.
// Returns false when no func resolves (caller renders a not-found / error page).
func (r *Registry) Render(e Entry) (web.Renderer, bool) {
	if fn, ok := r.templates[e.Type+templateSep+e.Template]; ok {
		return fn(e), true
	}
	if ct, ok := r.types[e.Type]; ok {
		if fn, ok := r.templates[e.Type+templateSep+ct.DefaultTemplate()]; ok {
			return fn(e), true
		}
	}
	return nil, false
}
