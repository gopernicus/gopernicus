// Package base is the CMS pocket's default public-site Theme: stdlib
// html/template over a theme directory the host owns.
//
// A host copies the starter theme into its own repository once (CopyStarter)
// and edits it in place; there is no runtime fallback to the starter, so what
// the host's directory says is what the site renders. Public pages carry no
// JavaScript framework: the starter is semantic HTML and one stylesheet.
//
// # Theme layout
//
//	layout.html            defines "layout"; renders {{block "content" .}}
//	partials/*.html        shared {{define}}s, available to every template
//	blocks/{type}.html     one template per registered block type
//	                       (blocks/acme/hero.html for "acme/hero")
//	assets/                static files served by AssetHandler
//	home.html …            page templates; each defines "content"
//
// # Template hierarchy
//
// Each page renders the first template that exists, most specific first:
//
//	single:         single-{type}-{template}.html, single-{type}.html, single.html
//	taxonomy:       taxonomy-{kind}-{slug}.html, taxonomy-{kind}.html, taxonomy.html
//	error:          error-{status}.html, error.html
//	home, contact, contact-thanks: {kind}.html
//
// Every page and block template renders against a View (or a BlockView),
// whose methods resolve references: {{.RichText .Entry.Body}},
// {{.Blocks (.Entry.Fields.Blocks "layout")}}, {{.Image "asset-id"}},
// {{.Menu "main"}}, {{.URL .}}, {{.ThemeAsset "site.css"}}.
package base

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"net/http"
	"path"
	"sort"
	"strings"

	"github.com/gopernicus/gopernicus/pockets/cms"
	"github.com/gopernicus/gopernicus/sdk/pkg/web"
)

// DefaultAssetPrefix is the URL prefix theme assets are served under when
// Options.AssetPrefix is empty.
const DefaultAssetPrefix = "/theme/"

// requiredPages are the page templates every theme must provide.
var requiredPages = []string{
	"home.html", "single.html", "taxonomy.html", "error.html",
	"contact.html", "contact-thanks.html",
}

// Options configures a Theme.
type Options struct {
	// AssetPrefix is the URL path AssetHandler is mounted at; ThemeAsset
	// builds URLs under it. "" selects DefaultAssetPrefix.
	AssetPrefix string
}

// Theme renders public pages from a theme directory. It implements cms.Theme.
// It is immutable after New and safe for concurrent use.
type Theme struct {
	pages       map[string]*template.Template // page file → layout+partials+blocks+page
	blocks      map[string]bool               // block types with a template
	assets      fs.FS                         // assets/ sub-tree (nil when absent)
	assetHashes map[string]string             // asset path → short content hash
	assetPrefix string
}

var _ cms.Theme = (*Theme)(nil)

// New parses the theme in fsys. Every template parses up front, so a syntax
// error is a startup failure.
func New(fsys fs.FS, opts Options) (*Theme, error) {
	prefix := opts.AssetPrefix
	if prefix == "" {
		prefix = DefaultAssetPrefix
	}
	if !strings.HasPrefix(prefix, "/") || !strings.HasSuffix(prefix, "/") {
		return nil, fmt.Errorf("base: AssetPrefix %q must start and end with /", prefix)
	}

	layout, err := fs.ReadFile(fsys, "layout.html")
	if err != nil {
		return nil, fmt.Errorf("base: theme has no layout.html: %w", err)
	}
	shared := template.New("layout.html")
	if _, err := shared.Parse(string(layout)); err != nil {
		return nil, fmt.Errorf("base: layout.html: %w", err)
	}
	if shared.Lookup("layout") == nil {
		return nil, errors.New(`base: layout.html must {{define "layout"}}`)
	}

	t := &Theme{pages: map[string]*template.Template{}, blocks: map[string]bool{}, assetPrefix: prefix}

	// Partials and blocks join the shared set every page clones.
	for _, dir := range []string{"partials", "blocks"} {
		files, err := templateFiles(fsys, dir)
		if err != nil {
			return nil, err
		}
		for _, name := range files {
			src, err := fs.ReadFile(fsys, name)
			if err != nil {
				return nil, err
			}
			if _, err := shared.New(name).Parse(string(src)); err != nil {
				return nil, fmt.Errorf("base: %s: %w", name, err)
			}
			if dir == "blocks" {
				t.blocks[strings.TrimSuffix(strings.TrimPrefix(name, "blocks/"), ".html")] = true
			}
		}
	}

	// Page templates: every top-level .html other than layout.html.
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || path.Ext(name) != ".html" || name == "layout.html" {
			continue
		}
		src, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, err
		}
		page, err := shared.Clone()
		if err != nil {
			return nil, err
		}
		if _, err := page.New(name).Parse(string(src)); err != nil {
			return nil, fmt.Errorf("base: %s: %w", name, err)
		}
		t.pages[name] = page
	}

	if sub, err := fs.Sub(fsys, "assets"); err == nil {
		if hashes, err := hashAssets(sub); err == nil {
			t.assets, t.assetHashes = sub, hashes
		}
	}
	return t, nil
}

// Check refuses a theme that cannot render the site: a missing required page
// template, or a registered block type with no blocks/{type}.html.
func (t *Theme) Check(s cms.ThemeSchema) error {
	var errs []error
	for _, name := range requiredPages {
		if t.pages[name] == nil {
			errs = append(errs, fmt.Errorf("missing page template %s", name))
		}
	}
	for _, b := range s.Blocks {
		if !t.blocks[b.Type] {
			errs = append(errs, fmt.Errorf("block %q has no template blocks/%s.html", b.Type, b.Type))
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("base: theme cannot render the site: %w", errors.Join(errs...))
	}
	return nil
}

// Render renders p through the most specific template that exists. Output is
// buffered, so a template error never leaves a half-written page.
func (t *Theme) Render(p cms.Page) web.Renderer {
	return renderFunc(func(ctx context.Context, w io.Writer) error {
		name := t.resolve(p)
		page := t.pages[name]
		if page == nil {
			return fmt.Errorf("base: no template for %s page", p.Kind)
		}
		var buf bytes.Buffer
		if err := page.ExecuteTemplate(&buf, "layout", newView(t, page, p)); err != nil {
			return fmt.Errorf("base: %s: %w", name, err)
		}
		_, err := buf.WriteTo(w)
		return err
	})
}

// resolve picks the page template for p from the hierarchy.
func (t *Theme) resolve(p cms.Page) string {
	var candidates []string
	switch p.Kind {
	case cms.PageSingle:
		if p.Entry.Template != "" {
			candidates = append(candidates, "single-"+p.Type.Slug+"-"+p.Entry.Template+".html")
		}
		candidates = append(candidates, "single-"+p.Type.Slug+".html", "single.html")
	case cms.PageTaxonomy:
		kind := string(p.Term.Kind)
		candidates = []string{"taxonomy-" + kind + "-" + p.Term.Slug + ".html", "taxonomy-" + kind + ".html", "taxonomy.html"}
	case cms.PageError:
		candidates = []string{fmt.Sprintf("error-%d.html", p.Status), "error.html"}
	default:
		candidates = []string{string(p.Kind) + ".html"}
	}
	for _, c := range candidates {
		if t.pages[c] != nil {
			return c
		}
	}
	return candidates[len(candidates)-1]
}

// AssetHandler serves the theme's assets/ directory. Mount it at the
// AssetPrefix (StripPrefix is applied here). A request carrying the current
// content hash (?v=…, as ThemeAsset builds) is cacheable for a year.
func (t *Theme) AssetHandler() http.Handler {
	if t.assets == nil {
		return http.NotFoundHandler()
	}
	files := http.FileServerFS(t.assets)
	return http.StripPrefix(strings.TrimSuffix(t.assetPrefix, "/"), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r) // no directory listings
			return
		}
		if v := r.URL.Query().Get("v"); v != "" && v == t.assetHashes[strings.TrimPrefix(r.URL.Path, "/")] {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "public, max-age=300")
		}
		files.ServeHTTP(w, r)
	}))
}

// AssetPrefix reports the URL prefix AssetHandler expects to be mounted at.
func (t *Theme) AssetPrefix() string { return t.assetPrefix }

// assetURL returns the URL of a theme asset, with a content hash when the
// file exists so a changed file busts caches.
func (t *Theme) assetURL(p string) string {
	p = strings.TrimPrefix(p, "/")
	u := t.assetPrefix + p
	if h, ok := t.assetHashes[p]; ok {
		u += "?v=" + h
	}
	return u
}

// templateFiles lists the .html files under dir (recursively), sorted. A
// missing dir is empty.
func templateFiles(fsys fs.FS, dir string) ([]string, error) {
	var out []string
	err := fs.WalkDir(fsys, dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) && p == dir {
				return fs.SkipDir
			}
			return err
		}
		if !d.IsDir() && path.Ext(p) == ".html" {
			out = append(out, p)
		}
		return nil
	})
	sort.Strings(out)
	return out, err
}

func hashAssets(fsys fs.FS) (map[string]string, error) {
	out := map[string]string{}
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(b)
		out[p] = hex.EncodeToString(sum[:4])
		return nil
	})
	return out, err
}

// renderFunc adapts a render closure to web.Renderer.
type renderFunc func(context.Context, io.Writer) error

func (f renderFunc) Render(ctx context.Context, w io.Writer) error { return f(ctx, w) }
