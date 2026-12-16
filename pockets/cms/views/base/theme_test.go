package base_test

import (
	"bytes"
	"context"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gopernicus/gopernicus/pockets/cms"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/media"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/menus"
	"github.com/gopernicus/gopernicus/pockets/cms/views/base"
	"github.com/gopernicus/gopernicus/pockets/cms/views/base/themetest"
)

// withFiles overlays extra files on the starter theme.
func withFiles(extra map[string]string) fs.FS {
	m := fstest.MapFS{}
	_ = fs.WalkDir(base.Starter(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, _ := fs.ReadFile(base.Starter(), p)
		m[p] = &fstest.MapFile{Data: b}
		return nil
	})
	for p, s := range extra {
		m[p] = &fstest.MapFile{Data: []byte(s)}
	}
	return m
}

var (
	heroBlock    = content.BlockDef{Type: "hero", Fields: []content.FieldDef{{Key: "heading", Kind: content.KindText}}}
	sectionBlock = content.BlockDef{Type: "acme/section", Fields: []content.FieldDef{{Key: "children", Kind: content.KindBlocks}}}
	landingType  = content.ContentType{
		Slug: "landing", Singular: "Landing", Plural: "Landings", Routable: true, Templates: []string{"default", "wide"},
		Fields: []content.FieldDef{{Key: "layout", Kind: content.KindBlocks}, {Key: "summary", Kind: content.KindRichText}},
	}
	blockTemplates = map[string]string{
		"blocks/hero.html":         `<section class="hero"><h2>{{.Data.String "heading"}}</h2></section>`,
		"blocks/acme/section.html": `<section data-id="{{.Block.ID}}">{{.Blocks (.Data.Blocks "children")}}</section>`,
	}
)

func TestStarterRendersEveryPage(t *testing.T) {
	out := themetest.Run(t, base.Starter(), themetest.Schema{})
	if len(out) < 8 {
		t.Fatalf("rendered %d pages, want every kind", len(out))
	}
	for name, html := range out {
		if !strings.Contains(html, `<meta name="color-scheme" content="light dark">`) {
			t.Errorf("%s: no color-scheme meta", name)
		}
		if !strings.Contains(html, `href="/theme/site.css?v=`) {
			t.Errorf("%s: stylesheet URL is not content-hashed", name)
		}
		if strings.Contains(html, "<script") {
			t.Errorf("%s: the starter ships JavaScript", name)
		}
	}
	single := out["single article/default"]
	for _, want := range []string{"<h1>Fixture Article</h1>", "<h2>Heading</h2>", "<strong>Bold</strong>", `<ol start="3">`, `<link rel="canonical" href="https://example.com/">`} {
		if !strings.Contains(single, want) {
			t.Errorf("single article: missing %q in\n%s", want, single)
		}
	}
	if !strings.Contains(out["contact (error)"], `aria-describedby="contact-error"`) || !strings.Contains(out["contact (error)"], `role="alert"`) {
		t.Errorf("contact error page does not associate the error:\n%s", out["contact (error)"])
	}
	if !strings.Contains(out["home"], `<a href="/" aria-current="page">Home</a>`) {
		t.Errorf("home page does not mark the current nav item:\n%s", out["home"])
	}
}

func TestStarterWithBlocksAndCustomType(t *testing.T) {
	theme := withFiles(blockTemplates)
	out := themetest.Run(t, theme, themetest.Schema{Types: []content.ContentType{landingType}, Blocks: []content.BlockDef{heroBlock, sectionBlock}})
	html := out["single landing/default"]
	if !strings.Contains(html, `<section class="hero">`) || !strings.Contains(html, `<section data-id="b1">`) {
		t.Errorf("block layout not rendered:\n%s", html)
	}
}

func TestCheckRefusesMissingTemplates(t *testing.T) {
	theme, err := base.New(base.Starter(), base.Options{})
	if err != nil {
		t.Fatal(err)
	}
	err = theme.Check(cms.ThemeSchema{Blocks: []content.BlockDef{heroBlock}})
	if err == nil || !strings.Contains(err.Error(), "blocks/hero.html") {
		t.Fatalf("Check with an untemplated block = %v, want a refusal naming blocks/hero.html", err)
	}

	m := withFiles(nil).(fstest.MapFS)
	delete(m, "contact.html")
	theme, err = base.New(m, base.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := theme.Check(cms.ThemeSchema{}); err == nil || !strings.Contains(err.Error(), "contact.html") {
		t.Fatalf("Check without contact.html = %v, want a refusal naming it", err)
	}
}

func TestNewRefusesBrokenThemes(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"syntax error":   {"single.html": `{{define "content"}}{{.Entry.Title}`},
		"layout no def":  {"layout.html": `<html></html>`},
		"block syntax":   {"blocks/hero.html": `{{if}}`},
		"partial syntax": {"partials/x.html": `{{end}}`},
	} {
		if _, err := base.New(withFiles(files), base.Options{}); err == nil {
			t.Errorf("%s: New accepted a broken theme", name)
		}
	}
	if _, err := base.New(fstest.MapFS{}, base.Options{}); err == nil {
		t.Error("New accepted a theme with no layout.html")
	}
	if _, err := base.New(base.Starter(), base.Options{AssetPrefix: "assets"}); err == nil {
		t.Error("New accepted a relative AssetPrefix")
	}
}

func render(t *testing.T, theme *base.Theme, p cms.Page) string {
	t.Helper()
	var buf bytes.Buffer
	if err := theme.Render(p).Render(context.Background(), &buf); err != nil {
		t.Fatalf("render: %v", err)
	}
	return buf.String()
}

func TestTemplateHierarchy(t *testing.T) {
	theme, err := base.New(withFiles(map[string]string{
		"single-landing.html":      `{{define "content"}}TYPE{{end}}`,
		"single-landing-wide.html": `{{define "content"}}TYPE-WIDE{{end}}`,
		"taxonomy-tag.html":        `{{define "content"}}TAG{{end}}`,
		"error-404.html":           `{{define "content"}}NOTFOUND{{end}}`,
	}), base.Options{})
	if err != nil {
		t.Fatal(err)
	}
	page := func(kind cms.PageKind) cms.Page { return cms.Page{Kind: kind, Lookup: stubLookup{}} }
	cases := []struct {
		name string
		p    cms.Page
		want string
	}{
		{"type+template", func() cms.Page {
			p := page(cms.PageSingle)
			p.Type, p.Entry = landingType, content.Entry{Template: "wide"}
			return p
		}(), "TYPE-WIDE"},
		{"type", func() cms.Page {
			p := page(cms.PageSingle)
			p.Type, p.Entry = landingType, content.Entry{Template: "default"}
			return p
		}(), "TYPE"},
		{"fallback single", func() cms.Page {
			p := page(cms.PageSingle)
			p.Type, p.Entry = cms.SeedTypes()[0], content.Entry{Title: "Plain", Template: "default"}
			return p
		}(), "<h1>Plain</h1>"},
		{"taxonomy kind", func() cms.Page {
			p := page(cms.PageTaxonomy)
			p.Term.Kind = "tag"
			return p
		}(), "TAG"},
		{"error status", func() cms.Page { p := page(cms.PageError); p.Status = 404; return p }(), "NOTFOUND"},
		{"error fallback", func() cms.Page {
			p := page(cms.PageError)
			p.Status, p.Heading, p.Message = 500, "Internal Server Error", "boom"
			return p
		}(), "boom"},
	}
	for _, c := range cases {
		if got := render(t, theme, c.p); !strings.Contains(got, c.want) {
			t.Errorf("%s: output lacks %q:\n%s", c.name, c.want, got)
		}
	}
}

func TestOutputIsEscaped(t *testing.T) {
	theme, err := base.New(base.Starter(), base.Options{})
	if err != nil {
		t.Fatal(err)
	}
	p := cms.Page{Kind: cms.PageSingle, Type: cms.SeedTypes()[0], Lookup: stubLookup{},
		SEO:   cms.SEO{Title: `"><script>alert(1)</script>`},
		Entry: content.Entry{Title: "<script>alert(1)</script>", Body: "a <b>raw</b> line"}}
	got := render(t, theme, p)
	if strings.Contains(got, "<script>") {
		t.Fatalf("unescaped script in output:\n%s", got)
	}
	if !strings.Contains(got, "<p>a &lt;b&gt;raw&lt;/b&gt; line</p>") {
		t.Errorf("legacy plain-text body not lifted and escaped:\n%s", got)
	}
}

func TestBlocksNestingIsBounded(t *testing.T) {
	theme, err := base.New(withFiles(map[string]string{
		"blocks/loop.html":    `{{.Blocks (.Data.Blocks "self")}}`,
		"single-landing.html": `{{define "content"}}{{.Blocks (.Entry.Fields.Blocks "layout")}}{{end}}`,
	}), base.Options{})
	if err != nil {
		t.Fatal(err)
	}
	// A tree deeper than MaxNestingDepth (only reachable by content written
	// outside validation): rendering stops with an error instead of recursing.
	raw := `{"id":"x","type":"loop","data":{}}`
	for i := 0; i < content.MaxNestingDepth+1; i++ {
		raw = `{"id":"x","type":"loop","data":{"self":[` + raw + `]}}`
	}
	p := cms.Page{Kind: cms.PageSingle, Type: landingType, Lookup: stubLookup{},
		Entry: content.Entry{Fields: content.Fields{"layout": {Kind: content.KindBlocks, Raw: "[" + raw + "]"}}}}
	var buf bytes.Buffer
	if err := theme.Render(p).Render(context.Background(), &buf); err == nil || !strings.Contains(err.Error(), "nesting") {
		t.Fatalf("deep block tree: err = %v, want a nesting error", err)
	}
	if buf.Len() != 0 {
		t.Errorf("a failed render wrote %d bytes; output must be buffered", buf.Len())
	}
}

func TestAssetHandler(t *testing.T) {
	theme, err := base.New(base.Starter(), base.Options{})
	if err != nil {
		t.Fatal(err)
	}
	html := render(t, theme, cms.Page{Kind: cms.PageContactThanks, Lookup: stubLookup{}})
	i := strings.Index(html, "/theme/site.css?v=")
	if i < 0 {
		t.Fatalf("no hashed stylesheet URL in\n%s", html)
	}
	hashed := html[i : i+strings.IndexByte(html[i:], '"')]

	mux := http.NewServeMux()
	mux.Handle(theme.AssetPrefix(), theme.AssetHandler())
	get := func(u string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", u, nil))
		return rec
	}
	if rec := get(hashed); rec.Code != 200 || !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") || !strings.Contains(rec.Body.String(), "color-scheme") {
		t.Errorf("GET %s = %d %q", hashed, rec.Code, rec.Header().Get("Cache-Control"))
	}
	if rec := get("/theme/site.css?v=stale"); rec.Code != 200 || strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
		t.Errorf("stale hash: %d %q, want 200 short-cached", rec.Code, rec.Header().Get("Cache-Control"))
	}
	if rec := get("/theme/"); rec.Code != 404 {
		t.Errorf("GET /theme/ = %d, want 404 (no listings)", rec.Code)
	}
	if rec := get("/theme/../layout.html"); rec.Code == 200 {
		t.Errorf("GET outside assets/ = 200")
	}
}

func TestCopyStarter(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "theme")
	if err := base.CopyStarter(dir); err != nil {
		t.Fatal(err)
	}
	themetest.Run(t, os.DirFS(dir), themetest.Schema{})

	if err := os.WriteFile(filepath.Join(dir, "home.html"), []byte(`{{define "content"}}EDITED{{end}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := base.CopyStarter(dir); err == nil {
		t.Fatal("CopyStarter over an existing theme succeeded; it must refuse to overwrite")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "home.html")); !strings.Contains(string(b), "EDITED") {
		t.Fatal("CopyStarter clobbered a host edit")
	}
}

type stubLookup struct{}

func (stubLookup) URL(e content.Entry) string         { return "/" + e.Slug }
func (stubLookup) Entry(string) (content.Entry, bool) { return content.Entry{}, false }
func (stubLookup) EntryURL(string) (string, bool)     { return "", false }
func (stubLookup) Asset(string) (media.Asset, bool)   { return media.Asset{}, false }
func (stubLookup) AssetURL(id string) string          { return "/media/" + id + "/file" }
func (stubLookup) Menu(string) []menus.MenuItem       { return nil }
