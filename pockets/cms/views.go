package cms

import inbound "github.com/gopernicus/gopernicus/pockets/cms/internal/inbound/cms"

// Views is the CMS pocket's HTML rendering port (FS3). Public type alias of the
// transport-package interface (A1 precedent), so hosts implement/override it
// without importing internal/. The bundled default lives in the sibling module
// pockets/cms/views/goth (rendered through ui/goth); the blessed customization
// path is embedding that concrete default and overriding individual methods. A nil
// Config.Views means the HTML surface is not registered (only the media byte
// endpoint mounts).
type Views = inbound.Views

// View models re-exported from the transport package so hosts can build listings
// and forms without importing internal/ (A1 precedent).
type (
	ListItem       = inbound.ListItem
	EntryListItem  = inbound.EntryListItem
	Pager          = inbound.Pager
	EntryFormModel = inbound.EntryFormModel
	FieldInput     = inbound.FieldInput
	SelectOption   = inbound.SelectOption
	TermChoice     = inbound.TermChoice
	TermFormModel  = inbound.TermFormModel
	ContactModel   = inbound.ContactModel
)

// Theme is the CMS pocket's public-site rendering port: every public page
// renders through it from one Page model. The bundled default is the sibling
// module pockets/cms/views/base (stdlib html/template over a host-owned theme
// directory, copied from its starter). A nil Config.Theme falls back to the
// public methods of Config.Views.
type Theme = inbound.Theme

// Public-site page model re-exported for theme implementations.
type (
	Page        = inbound.Page
	PageKind    = inbound.PageKind
	Site        = inbound.Site
	SEO         = inbound.SEO
	Lookup      = inbound.Lookup
	ThemeSchema = inbound.ThemeSchema
)

// Public page kinds.
const (
	PageHome          = inbound.PageHome
	PageSingle        = inbound.PageSingle
	PageTaxonomy      = inbound.PageTaxonomy
	PageError         = inbound.PageError
	PageContact       = inbound.PageContact
	PageContactThanks = inbound.PageContactThanks
)
