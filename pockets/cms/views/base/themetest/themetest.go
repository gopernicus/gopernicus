// Package themetest renders every page of a theme against fixture content, so
// a broken template fails a host's tests instead of a production request.
//
//	func TestTheme(t *testing.T) {
//		themetest.Run(t, os.DirFS("theme"), themetest.Schema{Types: myTypes, Blocks: myBlocks})
//	}
//
// The fixtures exercise every page kind, every registered content type with
// each of its templates, and every registered block type (with empty data, so
// block templates must tolerate absent fields).
package themetest

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gopernicus/gopernicus/pockets/cms"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/media"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/menus"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/taxonomy"
	"github.com/gopernicus/gopernicus/pockets/cms/views/base"
)

// fixtureBody is a rich-text document using every node and mark.
const fixtureBody = `{"type":"doc","content":[` +
	`{"type":"heading","attrs":{"level":2},"content":[{"type":"text","text":"Heading"}]},` +
	`{"type":"paragraph","content":[{"type":"text","text":"Bold","marks":[{"type":"bold"}]},{"type":"text","text":" and "},{"type":"text","text":"a link","marks":[{"type":"link","attrs":{"href":"https://example.com"}}]},{"type":"hardBreak"},{"type":"text","text":"italic","marks":[{"type":"italic"}]}]},` +
	`{"type":"bulletList","content":[{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"One"}]}]}]},` +
	`{"type":"orderedList","attrs":{"start":3},"content":[{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"Three"}]}]}]},` +
	`{"type":"blockquote","content":[{"type":"paragraph","content":[{"type":"text","text":"Quote"}]}]},` +
	`{"type":"horizontalRule"}]}`

// Schema is what the theme must render: the host's content types (the cms
// seed types Article and Page are always included) and block types.
type Schema struct {
	Types  []content.ContentType
	Blocks []content.BlockDef
}

// Run parses the theme, checks it against s, and renders every fixture page,
// failing t on any error. It returns the rendered pages by name for further
// assertions.
func Run(t testing.TB, fsys fs.FS, s Schema) map[string]string {
	t.Helper()
	theme, err := base.New(fsys, base.Options{})
	if err != nil {
		t.Fatalf("parse theme: %v", err)
	}
	types := append(cms.SeedTypes(), s.Types...)
	if err := theme.Check(cms.ThemeSchema{Types: types, Blocks: s.Blocks}); err != nil {
		t.Fatalf("check theme: %v", err)
	}

	lk := lookup{}
	site := cms.Site{Name: "Example Co", URL: "https://example.com"}
	page := func(kind cms.PageKind) cms.Page {
		return cms.Page{Kind: kind, Status: http.StatusOK, Path: "/", Site: site, Lookup: lk,
			SEO: cms.SEO{Title: "Example Co", Description: "A description.", Canonical: "https://example.com/"}}
	}
	entries := []content.Entry{fixtureEntry(types[0], "default", s.Blocks), fixtureEntry(types[1], "default", s.Blocks)}

	pages := map[string]cms.Page{}
	p := page(cms.PageHome)
	p.Items = entries
	pages["home"] = p
	p = page(cms.PageHome)
	pages["home (empty)"] = p
	for _, ct := range types {
		if !ct.Routable {
			continue
		}
		tmpls := ct.Templates
		if len(tmpls) == 0 {
			tmpls = []string{""}
		}
		for _, tmpl := range tmpls {
			p = page(cms.PageSingle)
			p.Type, p.Entry = ct, fixtureEntry(ct, tmpl, s.Blocks)
			pages["single "+ct.Slug+"/"+tmpl] = p
		}
	}
	for _, kind := range []taxonomy.Kind{taxonomy.KindCategory, taxonomy.KindTag} {
		p = page(cms.PageTaxonomy)
		p.Term = taxonomy.Term{ID: "t1", Kind: kind, Name: "News", Slug: "news"}
		p.Heading, p.Items = string(kind)+": News", entries
		p.Pager = cms.Pager{NextCursor: "next", HasPrev: true, PreviousCursor: "prev", BaseHref: "/" + string(kind) + "/news"}
		pages["taxonomy "+string(kind)] = p
	}
	for _, status := range []int{http.StatusNotFound, http.StatusInternalServerError} {
		p = page(cms.PageError)
		p.Status, p.Heading, p.Message = status, http.StatusText(status), "message"
		pages[fmt.Sprintf("error %d", status)] = p
	}
	pages["contact"] = page(cms.PageContact)
	p = page(cms.PageContact)
	p.Status = http.StatusBadRequest
	p.Contact = cms.ContactModel{Name: "Ada", Email: "ada@example.com", Message: "Hi", FormError: "message is required"}
	pages["contact (error)"] = p
	pages["contact-thanks"] = page(cms.PageContactThanks)

	out := map[string]string{}
	for name, p := range pages {
		var buf bytes.Buffer
		if err := theme.Render(p).Render(context.Background(), &buf); err != nil {
			t.Errorf("render %s: %v", name, err)
			continue
		}
		if !strings.Contains(buf.String(), "<html") {
			t.Errorf("render %s: output has no <html> element", name)
		}
		out[name] = buf.String()
	}
	return out
}

// fixtureEntry is a published entry of ct with every declared field set to a
// representative value; blocks fields hold one empty block of each allowed type.
func fixtureEntry(ct content.ContentType, tmpl string, blocks []content.BlockDef) content.Entry {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	e := content.Entry{
		ID: "e-" + ct.Slug, Type: ct.Slug, Slug: "fixture-" + ct.Slug, Title: "Fixture " + ct.Singular,
		Status: content.StatusPublished, Template: tmpl, Body: fixtureBody, Excerpt: "An excerpt.",
		CreatedAt: now, UpdatedAt: now, Fields: content.Fields{},
	}
	for _, f := range ct.Fields {
		e.Fields[f.Key] = content.Value{Kind: f.Kind, Raw: fixtureValue(f, blocks)}
	}
	return e
}

func fixtureValue(f content.FieldDef, blocks []content.BlockDef) string {
	switch f.Kind {
	case content.KindNumber:
		return "42"
	case content.KindBool:
		return "true"
	case content.KindDate:
		return "2026-01-02T03:04:05Z"
	case content.KindRichText:
		return fixtureBody
	case content.KindImage:
		return "asset-1"
	case content.KindRelation:
		return "e-related"
	case content.KindSelect:
		if len(f.Options) > 0 {
			return f.Options[0].Value
		}
		return ""
	case content.KindLink:
		return `{"href":"https://example.com","label":"Example"}`
	case content.KindList:
		return `[{"id":"i1","data":{}}]`
	case content.KindBlocks:
		var parts []string
		allowed := f.Blocks
		if len(allowed) == 0 {
			for _, b := range blocks {
				allowed = append(allowed, b.Type)
			}
		}
		for i, typ := range allowed {
			parts = append(parts, fmt.Sprintf(`{"id":"b%d","type":%q,"data":{}}`, i, typ))
		}
		return "[" + strings.Join(parts, ",") + "]"
	default:
		return "Text"
	}
}

// lookup is a fixture cms.Lookup: every ID resolves.
type lookup struct{}

func (lookup) URL(e content.Entry) string { return "/" + e.Slug }
func (lookup) Entry(id string) (content.Entry, bool) {
	return content.Entry{ID: id, Slug: id, Title: "Related", Status: content.StatusPublished}, true
}
func (lookup) EntryURL(id string) (string, bool) { return "/" + id, true }
func (lookup) Asset(id string) (media.Asset, bool) {
	return media.Asset{ID: id, Filename: "image.jpg", ContentType: "image/jpeg", Alt: "An image"}, true
}
func (lookup) AssetURL(id string) string { return "/media/" + id + "/file" }
func (lookup) Menu(string) []menus.MenuItem {
	return []menus.MenuItem{{ID: "m1", Label: "Home", URL: "/"}, {ID: "m2", Label: "About", URL: "/about"}}
}
