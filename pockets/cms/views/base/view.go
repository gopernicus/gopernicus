package base

import (
	"bytes"
	"fmt"
	"html/template"
	"strconv"
	"strings"

	"github.com/gopernicus/gopernicus/pockets/cms"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/content/richtext"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/media"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/menus"
)

// View is what page templates render against: the cms.Page plus methods that
// resolve references. Inside {{range}}, reach them through $ ({{$.URL .}}).
type View struct {
	cms.Page

	theme *Theme
	tmpl  *template.Template
	depth int // block nesting depth, bounded by content.MaxNestingDepth
}

// BlockView is what a blocks/{type}.html template renders against: the
// enclosing View plus the block being rendered. .Data reads its fields
// ({{.Data.String "heading"}}).
type BlockView struct {
	View
	Block content.Block
	Data  content.Data
}

func newView(t *Theme, tmpl *template.Template, p cms.Page) View {
	return View{Page: p, theme: t, tmpl: tmpl}
}

// RichText renders a rich-text value as HTML: a richtext.Doc (from a
// .Fields.RichText or .Data.RichText accessor) or the stored string form (an
// entry's .Body). Internal links resolve to published entries' URLs; output
// is escaped by construction.
func (v View) RichText(value any) (template.HTML, error) {
	opts := richtext.HTMLOptions{ResolveLink: v.Lookup.EntryURL}
	switch d := value.(type) {
	case string:
		return template.HTML(richtext.RenderString(d, opts)), nil
	case richtext.Doc:
		return template.HTML(richtext.HTML(d, opts)), nil
	default:
		return "", fmt.Errorf("RichText: want a richtext.Doc or string, got %T", value)
	}
}

// Blocks renders each block through its blocks/{type}.html template, in order.
// A block whose type has no template is an error (Check refuses such themes at
// boot, so this only fires for content written under an older registration).
func (v View) Blocks(blocks []content.Block) (template.HTML, error) {
	if v.depth >= content.MaxNestingDepth {
		return "", fmt.Errorf("Blocks: nesting deeper than %d", content.MaxNestingDepth)
	}
	var buf bytes.Buffer
	for _, b := range blocks {
		name := "blocks/" + b.Type + ".html"
		if v.tmpl.Lookup(name) == nil {
			return "", fmt.Errorf("Blocks: no template %s", name)
		}
		child := v
		child.depth++
		if err := v.tmpl.ExecuteTemplate(&buf, name, BlockView{View: child, Block: b, Data: b.Data}); err != nil {
			return "", err
		}
	}
	return template.HTML(buf.String()), nil
}

// URL is an entry's public URL ("" when its type is not routable).
func (v View) URL(e content.Entry) string { return v.Lookup.URL(e) }

// EntryURL is the public URL of a published entry by ID ("" when it cannot be
// linked).
func (v View) EntryURL(id string) string {
	u, _ := v.Lookup.EntryURL(id)
	return u
}

// Related loads a published entry by ID (zero when missing), for relation
// fields: {{with $.Related (.Entry.Fields.Relation "author")}}…{{end}}.
func (v View) Related(id string) content.Entry {
	e, _ := v.Lookup.Entry(id)
	return e
}

// LinkURL resolves a link value's URL: its entry's URL when it names one (and the
// entry is published), else its href.
func (v View) LinkURL(l content.Link) string {
	if l.EntryID != "" {
		if u, ok := v.Lookup.EntryURL(l.EntryID); ok {
			return u
		}
	}
	return l.Href
}

// Asset loads a media asset's metadata by ID (zero when missing).
func (v View) Asset(id string) media.Asset {
	a, _ := v.Lookup.Asset(id)
	return a
}

// AssetURL is the URL a media asset is served at.
func (v View) AssetURL(id string) string { return v.Lookup.AssetURL(id) }

// Image renders an <img> for a media asset, lazy-loaded, with its stored alt
// text. Empty when id is empty or the asset is missing. For the page's main
// (largest) image use HeroImage instead.
func (v View) Image(id string) template.HTML { return v.img(id, `loading="lazy" decoding="async"`) }

// HeroImage renders an <img> for the page's most prominent image: loaded
// eagerly at high priority (it is the likely Largest Contentful Paint).
func (v View) HeroImage(id string) template.HTML { return v.img(id, `fetchpriority="high"`) }

func (v View) img(id, attrs string) template.HTML {
	if id == "" {
		return ""
	}
	a, ok := v.Lookup.Asset(id)
	if !ok {
		return ""
	}
	// Intrinsic dimensions, when known, let the browser reserve the box before
	// the bytes arrive (no layout shift); CSS still scales the image.
	if a.Width > 0 && a.Height > 0 {
		attrs = `width="` + strconv.Itoa(a.Width) + `" height="` + strconv.Itoa(a.Height) + `" ` + attrs
	}
	return template.HTML(`<img src="` + template.HTMLEscapeString(v.Lookup.AssetURL(id)) +
		`" alt="` + template.HTMLEscapeString(a.Alt) + `" ` + attrs + `>`)
}

// Menu returns a menu's top-level items by menu slug (nil when absent).
func (v View) Menu(slug string) []menus.MenuItem {
	var top []menus.MenuItem
	for _, it := range v.Lookup.Menu(slug) {
		if it.ParentID == "" {
			top = append(top, it)
		}
	}
	return top
}

// Submenu returns the children of a menu item, in position order.
func (v View) Submenu(slug, parentID string) []menus.MenuItem {
	var out []menus.MenuItem
	for _, it := range v.Lookup.Menu(slug) {
		if it.ParentID == parentID && parentID != "" {
			out = append(out, it)
		}
	}
	return out
}

// Current reports whether href is the page being rendered, for
// aria-current="page".
func (v View) Current(href string) bool {
	return href == v.Path || (href != "/" && strings.TrimSuffix(href, "/") == strings.TrimSuffix(v.Path, "/"))
}

// ThemeAsset is the URL of a file under the theme's assets/ directory, with a
// content hash that busts caches when the file changes.
func (v View) ThemeAsset(p string) string { return v.theme.assetURL(p) }
