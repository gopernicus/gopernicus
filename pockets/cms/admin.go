package cms

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"slices"
	"strings"

	"github.com/gopernicus/gopernicus/sdk/pkg/web"
)

// adminCSP is the admin's fixed Content-Security-Policy, in order. Everything
// comes from the admin's own origin: no inline script or style, no third-party
// origin. The admin may frame its own preview; nothing may frame the admin.
var adminCSP = []cspDirective{
	{"default-src", []string{"'self'"}},
	{"script-src", []string{"'self'"}},
	{"style-src", []string{"'self'"}},
	{"img-src", []string{"'self'", "data:", "blob:"}},
	{"font-src", []string{"'self'"}},
	{"connect-src", []string{"'self'"}},
	{"frame-src", []string{"'self'"}},
	{"frame-ancestors", []string{"'none'"}},
	{"base-uri", []string{"'self'"}},
	{"form-action", []string{"'self'"}},
	{"object-src", []string{"'none'"}},
}

// adminReserved are paths under the admin's mount that belong to the cms's
// own routes. A miss there is a 404, never the app's index.html.
var adminReserved = []string{"/api", "/preview"}

// cspDirective is one directive of a Content-Security-Policy.
type cspDirective struct {
	name    string
	sources []string
}

// AdminHandlerOptions configures AdminHandler.
type AdminHandlerOptions struct {
	// CSPSources widens directives of the admin's Content-Security-Policy,
	// for example {"img-src": {"https://tiles.example.org"}} for a map block's
	// tiles. A directive starting at 'none' is replaced, not appended to. An
	// unknown directive, or a source holding whitespace, ';' or ',', is an
	// error.
	CSPSources map[string][]string
}

// AdminHandler serves a built admin app (the React admin's dist directory)
// as a single-page app: a client route serves index.html, hashed files under
// assets/ are cached as immutable, and api/ and preview/ under the mount are
// left to the cms's own routes. Every response carries the admin's strict
// Content-Security-Policy, nosniff, and a same-origin referrer policy.
//
// Paths are relative to the mount. The host mounts it at cfg.AdminPrefix()
// (the admin API is that path + "/api"), strips the prefix, and puts the
// handler behind the same admin gate as the admin API, for example:
//
//	h, err := cms.AdminHandler(dist, cms.AdminHandlerOptions{})
//	base := cfg.AdminPrefix()
//	r.Handle("GET", base+"/{path...}", http.StripPrefix(base, h).ServeHTTP, adminMW...)
//
// dist must hold index.html.
func AdminHandler(dist fs.FS, opts AdminHandlerOptions) (http.Handler, error) {
	if dist == nil {
		return nil, errors.New("cms: AdminHandler needs the admin's dist files")
	}
	if _, err := fs.Stat(dist, "index.html"); err != nil {
		return nil, fmt.Errorf("cms: AdminHandler: dist has no index.html: %w", err)
	}
	csp, err := buildAdminCSP(opts.CSPSources)
	if err != nil {
		return nil, err
	}
	files := web.NewStaticFileServer(dist, web.WithSPAMode(), web.WithReservedPrefixes(adminReserved...))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		files.ServeHTTP(w, r)
	}), nil
}

// buildAdminCSP renders adminCSP widened by extra.
func buildAdminCSP(extra map[string][]string) (string, error) {
	for name := range extra {
		if !slices.ContainsFunc(adminCSP, func(d cspDirective) bool { return d.name == name }) {
			return "", fmt.Errorf("cms: AdminHandler: unknown CSP directive %q", name)
		}
	}
	parts := make([]string, 0, len(adminCSP))
	for _, d := range adminCSP {
		sources := d.sources
		if add := extra[d.name]; len(add) > 0 {
			for _, src := range add {
				if src == "" || strings.ContainsAny(src, " \t\r\n;,") {
					return "", fmt.Errorf("cms: AdminHandler: CSP source %q for %s is not a single source", src, d.name)
				}
			}
			if slices.Equal(sources, []string{"'none'"}) {
				sources = nil
			}
			sources = append(slices.Clone(sources), add...)
		}
		parts = append(parts, d.name+" "+strings.Join(sources, " "))
	}
	return strings.Join(parts, "; "), nil
}
