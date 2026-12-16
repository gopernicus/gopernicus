package cms

import (
	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/media"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/menus"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/taxonomy"
	"github.com/gopernicus/gopernicus/sdk/pkg/web"
)

// Theme is the public-site rendering port: every public page (home, entry,
// archives, errors, the contact form) renders through it from one Page model.
// It replaces the public methods of Views; the default implementation is the
// sibling module pockets/cms/views/base (stdlib html/template over a
// host-owned theme directory). The pocket core never imports a template
// engine.
type Theme interface {
	// Check is called once at registration with everything the site can
	// render. A theme refuses to boot (returns an error) when it cannot render
	// part of it — for example a registered block type with no template — so a
	// missing template is a startup failure, never a blank section in production.
	Check(s ThemeSchema) error
	// Render renders one public page.
	Render(p Page) web.Renderer
}

// ThemeSchema is what a theme must be able to render.
type ThemeSchema struct {
	Types  []content.ContentType
	Blocks []content.BlockDef
}

// PageKind names the kind of public page being rendered; a theme picks its
// template from it.
type PageKind string

// Public page kinds.
const (
	PageHome          PageKind = "home"           // recent entries
	PageSingle        PageKind = "single"         // one entry (Entry, Type)
	PageTaxonomy      PageKind = "taxonomy"       // a term's entries (Term, Items, Pager)
	PageError         PageKind = "error"          // Status, Message
	PageContact       PageKind = "contact"        // Contact
	PageContactThanks PageKind = "contact-thanks" // after a successful submission
)

// Page is the single data model every public page renders from. Fields that do
// not apply to a Kind are zero.
type Page struct {
	Kind    PageKind
	Status  int    // HTTP status (200 except for PageError and form errors)
	Path    string // the request path
	Heading string // a heading for list pages and errors

	Site     Site
	Settings content.Entry // the site-settings singleton (Config.SettingsType); zero when unset

	Entry content.Entry       // PageSingle
	Type  content.ContentType // PageSingle
	Term  taxonomy.Term       // PageTaxonomy
	Items []content.Entry     // PageHome, PageTaxonomy
	Pager Pager               // PageTaxonomy

	Message string       // PageError
	Contact ContactModel // PageContact

	SEO     SEO
	Preview bool // rendering a working copy for an editor (never cached)

	// Lookup resolves references (entries, assets, menus) while rendering. It
	// is request-scoped and memoized.
	Lookup Lookup
}

// Site describes the site as a whole.
type Site struct {
	Name string // Config.SiteName
	URL  string // Config.SiteURL, the absolute origin; "" when unset
}

// SEO is the page's search and sharing metadata, derived by the pocket from
// the entry (seo_title, seo_description and og_image fields when the type
// declares them; otherwise its title, excerpt and body text).
type SEO struct {
	Title       string
	Description string
	Canonical   string // absolute URL when Site.URL is set; "" otherwise
	OGImage     string // image URL; "" when none
	NoIndex     bool
}

// Lookup resolves references while a theme renders. Implementations are
// request-scoped and cache what they load. Only published entries resolve.
type Lookup interface {
	// URL returns an entry's public URL (no I/O).
	URL(e content.Entry) string
	// Entry returns a published entry by ID.
	Entry(id string) (content.Entry, bool)
	// EntryURL returns the public URL of a published, routable entry by ID.
	EntryURL(id string) (string, bool)
	// Asset returns a media asset's metadata by ID.
	Asset(id string) (media.Asset, bool)
	// AssetURL returns the URL a media asset is served at.
	AssetURL(id string) string
	// Menu returns a menu's items by menu slug (nil when absent).
	Menu(slug string) []menus.MenuItem
}

// viewsTheme adapts the legacy Views port's public methods to Theme, so hosts
// on the bundled goth views keep their public site unchanged while handlers
// render through one port. Per-entry bodies still resolve through the
// Registry's TemplateBindings.
type viewsTheme struct {
	views    Views
	registry *content.Registry
}

func (v viewsTheme) Check(ThemeSchema) error { return nil }

func (v viewsTheme) Render(p Page) web.Renderer {
	switch p.Kind {
	case PageHome:
		return v.views.Home(p.Lookup.Menu("main"), listItems(p))
	case PageTaxonomy:
		return v.views.Archive(p.Heading, p.Lookup.Menu("main"), listItems(p), p.Pager)
	case PageSingle:
		body, ok := v.registry.Render(p.Entry)
		if !ok {
			return v.views.Error(404, "not found")
		}
		return v.views.Single(p.Entry.Title, p.SEO.Description, p.Lookup.Menu("main"), body)
	case PageContact:
		return v.views.ContactForm(p.Contact)
	case PageContactThanks:
		return v.views.ContactThanks()
	default:
		return v.views.Error(p.Status, p.Message)
	}
}

func listItems(p Page) []ListItem {
	out := make([]ListItem, 0, len(p.Items))
	for _, e := range p.Items {
		out = append(out, ListItem{Title: e.Title, Href: p.Lookup.URL(e), Excerpt: e.Excerpt})
	}
	return out
}
