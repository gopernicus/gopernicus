package cms_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gopernicus/gopernicus/pockets/cms"
)

var adminDist = fstest.MapFS{
	"index.html":         {Data: []byte(`<!doctype html><div id="root"></div><script type="module" src="/admin/assets/app-1a2b.js"></script>`)},
	"assets/app-1a2b.js": {Data: []byte(`console.log("admin")`)},
}

func serveAdmin(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func TestAdminHandler_ServesTheAppWithAStrictPolicy(t *testing.T) {
	h, err := cms.AdminHandler(adminDist, cms.AdminHandlerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	const wantCSP = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data: blob:; font-src 'self'; connect-src 'self'; frame-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'; object-src 'none'"
	for _, tc := range []struct {
		path, wantBody, wantCache string
		wantCode                  int
	}{
		{"/", `id="root"`, "no-cache, no-store, must-revalidate", http.StatusOK},
		{"/entries/abc/edit", `id="root"`, "no-cache, no-store, must-revalidate", http.StatusOK}, // a client route
		{"/assets/app-1a2b.js", `console.log`, "public, max-age=31536000, immutable", http.StatusOK},
		{"/assets/gone-9z.js", "", "", http.StatusNotFound}, // a stale chunk fails hard
		{"/api/nope", "", "", http.StatusNotFound},          // the cms's own routes
		{"/preview/e1", "", "", http.StatusNotFound},
	} {
		rec := serveAdmin(t, h, tc.path)
		if rec.Code != tc.wantCode {
			t.Errorf("%s = %d, want %d", tc.path, rec.Code, tc.wantCode)
			continue
		}
		if tc.wantBody != "" && !strings.Contains(rec.Body.String(), tc.wantBody) {
			t.Errorf("%s body = %q", tc.path, rec.Body.String())
		}
		if tc.wantCache != "" && rec.Header().Get("Cache-Control") != tc.wantCache {
			t.Errorf("%s Cache-Control = %q, want %q", tc.path, rec.Header().Get("Cache-Control"), tc.wantCache)
		}
		if got := rec.Header().Get("Content-Security-Policy"); got != wantCSP {
			t.Errorf("%s CSP = %q", tc.path, got)
		}
		if rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("Referrer-Policy") != "same-origin" {
			t.Errorf("%s missing nosniff or referrer policy: %v", tc.path, rec.Header())
		}
	}
}

func TestAdminHandler_WidensAndRefuses(t *testing.T) {
	h, err := cms.AdminHandler(adminDist, cms.AdminHandlerOptions{CSPSources: map[string][]string{
		"img-src":    {"https://tiles.example.org"},
		"object-src": {"https://embed.example.org"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	csp := serveAdmin(t, h, "/").Header().Get("Content-Security-Policy")
	for _, want := range []string{"img-src 'self' data: blob: https://tiles.example.org;", "object-src https://embed.example.org"} {
		if !strings.Contains(csp, want) {
			t.Errorf("CSP %q lacks %q", csp, want)
		}
	}
	for name, opts := range map[string]cms.AdminHandlerOptions{
		"unknown directive": {CSPSources: map[string][]string{"script-src-elem": {"https://x"}}},
		"injected policy":   {CSPSources: map[string][]string{"img-src": {"https://x; script-src *"}}},
		"empty source":      {CSPSources: map[string][]string{"img-src": {""}}},
	} {
		if _, err := cms.AdminHandler(adminDist, opts); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if _, err := cms.AdminHandler(fstest.MapFS{"assets/a.js": {}}, cms.AdminHandlerOptions{}); err == nil {
		t.Error("a dist without index.html was accepted")
	}
	if _, err := cms.AdminHandler(nil, cms.AdminHandlerOptions{}); err == nil {
		t.Error("a nil dist was accepted")
	}
}
