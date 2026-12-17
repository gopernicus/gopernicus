package cms_test

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gopernicus/gopernicus/pockets"
	"github.com/gopernicus/gopernicus/pockets/cms"
	"github.com/gopernicus/gopernicus/sdk/pkg/web"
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

func TestMountAdmin_RedirectsTheBarePrefix(t *testing.T) {
	h, err := cms.AdminHandler(adminDist, cms.AdminHandlerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var gated []string
	gate := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gated = append(gated, r.URL.Path)
			next.ServeHTTP(w, r)
		})
	}
	r := web.NewWebHandler()
	cms.MountAdmin(pockets.Mount{Router: r}, cms.Config{AdminPath: "studio", AdminMiddleware: []web.Middleware{gate}}, h)

	rec := serveAdmin(t, r, "/studio?tab=1")
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/studio/?tab=1" {
		t.Fatalf("bare prefix = %d Location %q, want 302 to /studio/?tab=1", rec.Code, rec.Header().Get("Location"))
	}
	rec = serveAdmin(t, r, "/studio/")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `id="root"`) {
		t.Fatalf("prefix/ = %d %q, want index.html", rec.Code, rec.Body.String())
	}
	if rec = serveAdmin(t, r, "/studio/entries/abc"); rec.Code != http.StatusOK {
		t.Fatalf("client route = %d, want 200", rec.Code)
	}
	if want := []string{"/studio", "/studio/", "/studio/entries/abc"}; !slices.Equal(gated, want) {
		t.Errorf("gated paths = %v, want %v", gated, want)
	}
}

func TestMountAdmin_FollowsTheAdminPosture(t *testing.T) {
	h, err := cms.AdminHandler(adminDist, cms.AdminHandlerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name               string
		acknowledged       bool
		wantBare, wantRoot int
	}{
		{"no gate, not acknowledged: nothing mounts", false, http.StatusNotFound, http.StatusNotFound},
		{"no gate, acknowledged: mounted", true, http.StatusFound, http.StatusOK},
	} {
		r := web.NewWebHandler()
		cms.MountAdmin(pockets.Mount{Router: r}, cms.Config{AdminPath: "studio", AdminUngatedAcknowledged: tc.acknowledged}, h)
		if got := serveAdmin(t, r, "/studio").Code; got != tc.wantBare {
			t.Errorf("%s: /studio = %d, want %d", tc.name, got, tc.wantBare)
		}
		if got := serveAdmin(t, r, "/studio/").Code; got != tc.wantRoot {
			t.Errorf("%s: /studio/ = %d, want %d", tc.name, got, tc.wantRoot)
		}
	}
}
