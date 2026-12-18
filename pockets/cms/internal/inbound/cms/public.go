package cms

import (
	"context"
	"net/http"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/content/richtext"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/media"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/menus"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/taxonomy"
	"github.com/gopernicus/gopernicus/sdk/pkg/list"
	"github.com/gopernicus/gopernicus/sdk/pkg/web"
)

// homeEntryLimit caps how many recent entries the home page shows.
const homeEntryLimit = 5

// archiveType is the content type whose entries taxonomy archives list. v1 is
// article-only (plan §"Open", resolved 2026-06-22); generalize later.
const archiveType = "article"

// seoDescriptionMax bounds a derived meta description, in runes.
const seoDescriptionMax = 160

// SiteConfig is the site-wide data the public handlers hand every page.
type SiteConfig struct {
	Name         string // Site.Name
	URL          string // Site.URL: absolute origin for canonical links; "" disables them
	SettingsType string // singleton type loaded into Page.Settings; "" for none
}

// PublicHandlers render the public site: they sequence reads, build one Page
// per request, and render it through the Theme port.
type PublicHandlers struct {
	svc      entryService
	menus    menuService
	taxo     taxonomyService
	media    mediaService
	registry *content.Registry
	theme    Theme
	site     SiteConfig
}

// NewPublicHandlers constructs the public site handlers over the Theme port.
func NewPublicHandlers(svc entryService, menusvc menuService, taxo taxonomyService, mediasvc mediaService, registry *content.Registry, theme Theme, site SiteConfig) *PublicHandlers {
	return &PublicHandlers{svc: svc, menus: menusvc, taxo: taxo, media: mediasvc, registry: registry, theme: theme, site: site}
}

// page starts a Page for r with the site-wide fields filled.
func (h *PublicHandlers) page(r *http.Request, kind PageKind) Page {
	p := Page{
		Kind:   kind,
		Status: http.StatusOK,
		Path:   r.URL.Path,
		Site:   Site{Name: h.site.Name, URL: strings.TrimRight(h.site.URL, "/")},
		Lookup: newLookup(r.Context(), h.svc, h.menus, h.media, h.registry),
	}
	if h.site.SettingsType != "" {
		if s, err := h.svc.GetBySlug(r.Context(), h.site.SettingsType, h.site.SettingsType); err == nil {
			p.Settings = s
		}
	}
	p.SEO.Title = h.site.Name
	if p.Site.URL != "" {
		p.SEO.Canonical = p.Site.URL + r.URL.Path
	}
	return p
}

func (h *PublicHandlers) render(w http.ResponseWriter, r *http.Request, p Page) {
	web.Render(r.Context(), w, p.Status, h.theme.Render(p))
}

// Home renders recent published entries across all routable, non-hierarchical
// types, newest first.
func (h *PublicHandlers) Home(w http.ResponseWriter, r *http.Request) {
	var entries []content.Entry
	for _, ct := range h.registry.Types() {
		if !ct.Routable || ct.Hierarchical {
			continue
		}
		page, err := h.svc.List(r.Context(), content.EntryQuery{
			Type:    ct.Slug,
			Status:  content.StatusPublished,
			Request: list.Request{Limit: list.MaxLimit},
		})
		if err != nil {
			h.renderError(w, r, err)
			return
		}
		entries = append(entries, page.Items...)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].CreatedAt.After(entries[j].CreatedAt) })
	if len(entries) > homeEntryLimit {
		entries = entries[:homeEntryLimit]
	}
	p := h.page(r, PageHome)
	p.Items = entries
	prefetch(p, entries...)
	h.render(w, r, p)
}

// Single renders one published entry of ct (a prefixed type) by slug. Drafts,
// missing entries and entries of another type are 404.
func (h *PublicHandlers) Single(w http.ResponseWriter, r *http.Request, ct content.ContentType) {
	e, err := h.svc.GetBySlug(r.Context(), ct.Slug, r.PathValue("slug"))
	if err != nil {
		h.renderError(w, r, err)
		return
	}
	if e.Status != content.StatusPublished {
		h.notFound(w, r)
		return
	}
	h.single(w, r, ct, e)
}

// Root renders one published entry at the site root (/{slug}), whatever its
// type, provided that type is routable at the root. Drafts, missing entries
// and entries of a prefixed or unroutable type are 404.
func (h *PublicHandlers) Root(w http.ResponseWriter, r *http.Request) {
	e, err := h.svc.GetBySlugAnyType(r.Context(), r.PathValue("slug"))
	if err != nil {
		h.renderError(w, r, err)
		return
	}
	ct, ok := h.registry.Type(e.Type)
	if !ok || !ct.Routable || ct.PublicBase() != "" || e.Status != content.StatusPublished {
		h.notFound(w, r)
		return
	}
	h.single(w, r, ct, e)
}

// single renders e, a published entry of ct.
func (h *PublicHandlers) single(w http.ResponseWriter, r *http.Request, ct content.ContentType, e content.Entry) {
	p := h.page(r, PageSingle)
	p.Entry, p.Type = e, ct
	p.SEO = entrySEO(p, ct, e)
	prefetch(p, e)
	h.render(w, r, p)
}

// Category renders the archive for a category slug.
func (h *PublicHandlers) Category(w http.ResponseWriter, r *http.Request) {
	h.archive(w, r, taxonomy.KindCategory)
}

// Tag renders the archive for a tag slug.
func (h *PublicHandlers) Tag(w http.ResponseWriter, r *http.Request) {
	h.archive(w, r, taxonomy.KindTag)
}

func (h *PublicHandlers) archive(w http.ResponseWriter, r *http.Request, kind taxonomy.Kind) {
	term, err := h.taxo.GetTermBySlug(r.Context(), kind, r.PathValue("slug"))
	if err != nil {
		h.renderError(w, r, err)
		return
	}
	page, err := h.svc.ListByTerm(r.Context(), term.ID, content.EntryQuery{
		Type:    archiveType,
		Status:  content.StatusPublished,
		Request: list.Request{Cursor: r.URL.Query().Get("cursor")},
	})
	if err != nil {
		h.renderError(w, r, err)
		return
	}
	p := h.page(r, PageTaxonomy)
	p.Term, p.Items = term, page.Items
	prefetch(p, page.Items...)
	p.Heading = string(kind) + ": " + term.Name
	// The public archive pages by cursor only (no order param), but threads the
	// page's reverse-probe prev state through so the "← Newer" control works.
	p.Pager = Pager{
		NextCursor:     page.NextCursor,
		HasPrev:        page.HasPrev,
		PreviousCursor: page.PreviousCursor,
		BaseHref:       "/" + string(kind) + "/" + term.Slug,
	}
	p.SEO.Title = term.Name + titleSuffix(h.site.Name)
	h.render(w, r, p)
}

func (h *PublicHandlers) notFound(w http.ResponseWriter, r *http.Request) {
	p := h.page(r, PageError)
	p.Status, p.Heading, p.Message = http.StatusNotFound, "Not found", "not found"
	p.SEO.NoIndex = true
	h.render(w, r, p)
}

func (h *PublicHandlers) renderError(w http.ResponseWriter, r *http.Request, err error) {
	mapped := web.ErrFromDomain(err)
	if mapped.Status >= http.StatusInternalServerError {
		web.RecordError(w, err)
	}
	p := h.page(r, PageError)
	p.Status, p.Heading, p.Message = mapped.Status, http.StatusText(mapped.Status), mapped.Message
	p.SEO.NoIndex = true
	h.render(w, r, p)
}

// entrySEO derives an entry page's metadata: the seo_title, seo_description
// and og_image fields when the type declares them, else the entry's title, its
// excerpt or body text, and no image.
func entrySEO(p Page, ct content.ContentType, e content.Entry) SEO {
	seo := p.SEO
	seo.Title = e.Title + titleSuffix(p.Site.Name)
	if t := strings.TrimSpace(e.Fields.String("seo_title")); t != "" {
		if _, ok := ct.Field("seo_title"); ok {
			seo.Title = t
		}
	}
	desc := e.Excerpt
	if _, ok := ct.Field("seo_description"); ok && strings.TrimSpace(e.Fields.String("seo_description")) != "" {
		desc = e.Fields.String("seo_description")
	}
	if strings.TrimSpace(desc) == "" {
		d, _ := richtext.Parse(e.Body)
		desc = richtext.PlainText(d)
	}
	seo.Description = truncateRunes(strings.Join(strings.Fields(desc), " "), seoDescriptionMax)
	if def, ok := ct.Field("og_image"); ok && def.Kind == content.KindImage {
		if id := e.Fields.Image("og_image"); id != "" {
			seo.OGImage = p.Site.URL + p.Lookup.AssetURL(id)
		}
	}
	return seo
}

func titleSuffix(siteName string) string {
	if siteName == "" {
		return ""
	}
	return " | " + siteName
}

func truncateRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:max-1])) + "…"
}

// lookup is the request-scoped Lookup: it loads on demand and memoizes, so a
// page that references the same entry or image twice loads it once. Holding the
// request context is deliberate — a lookup lives exactly as long as one render.
type lookup struct {
	ctx      context.Context
	svc      entryService
	menusvc  menuService
	mediasvc mediaService
	registry *content.Registry

	entries map[string]*content.Entry // nil value: looked up, not found/unpublished
	assets  map[string]*media.Asset
	menus   map[string][]menus.MenuItem
}

func newLookup(ctx context.Context, svc entryService, menusvc menuService, mediasvc mediaService, registry *content.Registry) *lookup {
	return &lookup{
		ctx: ctx, svc: svc, menusvc: menusvc, mediasvc: mediasvc, registry: registry,
		entries: map[string]*content.Entry{}, assets: map[string]*media.Asset{}, menus: map[string][]menus.MenuItem{},
	}
}

// prefetch batch-loads what the page's entries reference, when p's Lookup is
// the request lookup.
func prefetch(p Page, entries ...content.Entry) {
	if l, ok := p.Lookup.(*lookup); ok {
		l.prefetch(entries)
	}
}

// prefetch loads, in one GetMany per kind, the entries and assets that
// entries' fields and rich text reference, so a theme resolving them reads
// the memo instead of the store once per reference. References it cannot
// see (rich text nested inside blocks or lists) still resolve one at a time;
// a failed batch leaves every reference to that path too.
func (l *lookup) prefetch(entries []content.Entry) {
	var entryIDs, assetIDs []string
	for _, e := range entries {
		if _, refs, err := l.registry.ValidateEntryFields(e.Type, e.Fields); err == nil {
			for _, r := range refs {
				switch r.Kind {
				case content.KindImage:
					assetIDs = append(assetIDs, r.ID)
				case content.KindRelation, content.KindLink:
					entryIDs = append(entryIDs, r.ID)
				}
			}
		}
		entryIDs = append(entryIDs, docEntryIDs(e.Body)...)
		// A top-level image field is a bare asset ID the validator reports no
		// Ref for (nested images it does).
		for _, v := range e.Fields {
			switch v.Kind {
			case content.KindImage:
				assetIDs = append(assetIDs, strings.TrimSpace(v.Raw))
			case content.KindRichText:
				entryIDs = append(entryIDs, docEntryIDs(v.Raw)...)
			}
		}
	}
	if ids := l.unseenEntries(entryIDs); len(ids) > 0 {
		if got, err := l.svc.GetMany(l.ctx, ids); err == nil {
			for _, id := range ids {
				if e, ok := got[id]; ok && e.Status == content.StatusPublished {
					l.entries[id] = &e
				} else {
					l.entries[id] = nil
				}
			}
		}
	}
	if ids := l.unseenAssets(assetIDs); len(ids) > 0 && l.mediasvc != nil {
		if got, err := l.mediasvc.GetMany(l.ctx, ids); err == nil {
			for _, id := range ids {
				if a, ok := got[id]; ok {
					l.assets[id] = &a
				} else {
					l.assets[id] = nil
				}
			}
		}
	}
}

// unseenEntries returns the distinct, non-blank ids not yet memoized.
func (l *lookup) unseenEntries(ids []string) []string {
	var out []string
	for _, id := range ids {
		if _, seen := l.entries[id]; !seen && id != "" && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// unseenAssets returns the distinct, non-blank asset ids not yet memoized.
func (l *lookup) unseenAssets(ids []string) []string {
	var out []string
	for _, id := range ids {
		if _, seen := l.assets[id]; !seen && id != "" && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// docEntryIDs returns the entries a rich-text document's links point at.
func docEntryIDs(raw string) []string {
	doc, err := richtext.Parse(raw)
	if err != nil {
		return nil
	}
	var out []string
	var walk func([]richtext.Node)
	walk = func(nodes []richtext.Node) {
		for _, n := range nodes {
			for _, m := range n.Marks {
				if id, _ := m.Attrs["entryID"].(string); id != "" {
					out = append(out, id)
				}
			}
			walk(n.Content)
		}
	}
	walk(doc.Content)
	return out
}

func (l *lookup) URL(e content.Entry) string {
	ct, ok := l.registry.Type(e.Type)
	if !ok || !ct.Routable {
		return ""
	}
	return content.PublicPath(ct, e.Slug)
}

func (l *lookup) Entry(id string) (content.Entry, bool) {
	if e, seen := l.entries[id]; seen {
		if e == nil {
			return content.Entry{}, false
		}
		return *e, true
	}
	e, err := l.svc.Get(l.ctx, id)
	if err != nil || e.Status != content.StatusPublished {
		l.entries[id] = nil
		return content.Entry{}, false
	}
	l.entries[id] = &e
	return e, true
}

func (l *lookup) EntryURL(id string) (string, bool) {
	e, ok := l.Entry(id)
	if !ok {
		return "", false
	}
	u := l.URL(e)
	return u, u != ""
}

func (l *lookup) Asset(id string) (media.Asset, bool) {
	if a, seen := l.assets[id]; seen {
		if a == nil {
			return media.Asset{}, false
		}
		return *a, true
	}
	if l.mediasvc == nil {
		return media.Asset{}, false
	}
	a, err := l.mediasvc.GetAsset(l.ctx, id)
	if err != nil {
		l.assets[id] = nil
		return media.Asset{}, false
	}
	l.assets[id] = &a
	return a, true
}

func (l *lookup) AssetURL(id string) string {
	if id == "" {
		return ""
	}
	return "/media/" + id + "/file"
}

func (l *lookup) Menu(slug string) []menus.MenuItem {
	if items, seen := l.menus[slug]; seen {
		return items
	}
	var items []menus.MenuItem
	if m, err := l.menusvc.GetMenuBySlug(l.ctx, slug); err == nil {
		items, _ = l.menusvc.Items(l.ctx, m.ID)
	}
	l.menus[slug] = items
	return items
}
