package cms

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/gopernicus/gopernicus/pockets"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/sdk"
	"github.com/gopernicus/gopernicus/sdk/pkg/web"
)

// checkTheme records the schema it was checked against and can refuse it.
type checkTheme struct {
	got *ThemeSchema
	err error
}

func (t checkTheme) Check(s ThemeSchema) error { *t.got = s; return t.err }
func (checkTheme) Render(Page) web.Renderer    { return nil }

var heroBlock = content.BlockDef{Type: "acme/hero", Fields: []content.FieldDef{{Key: "heading", Kind: content.KindText}}}

func TestRegister_ThemeCheckedAgainstTypesAndBlocks(t *testing.T) {
	var got ThemeSchema
	landing := content.ContentType{Slug: "landing", Singular: "Landing", Plural: "Landings", Routable: true,
		Fields: []content.FieldDef{{Key: "layout", Kind: content.KindBlocks, Blocks: []string{"acme/hero"}}}}
	err := Register(pockets.Mount{Router: newRecordingRegistrar()}, Repositories{}, Config{
		Theme: checkTheme{got: &got}, Types: []content.ContentType{landing}, Blocks: []content.BlockDef{heroBlock},
	})
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	var slugs []string
	for _, ct := range got.Types {
		slugs = append(slugs, ct.Slug)
	}
	if !slices.Equal(slugs, []string{"article", "page", "landing"}) || len(got.Blocks) != 1 || got.Blocks[0].Type != "acme/hero" {
		t.Errorf("theme checked against types %q blocks %+v", slugs, got.Blocks)
	}
}

func TestRegister_ThemeRefusalFailsRegister(t *testing.T) {
	var got ThemeSchema
	refusal := errors.New("block acme/hero has no template")
	err := Register(pockets.Mount{Router: newRecordingRegistrar()}, Repositories{}, Config{Theme: checkTheme{got: &got, err: refusal}})
	if !errors.Is(err, refusal) || !strings.Contains(err.Error(), "Config.Theme") {
		t.Fatalf("Register = %v, want the theme's refusal", err)
	}
}

func TestRegister_SettingsTypeMustBeASingleton(t *testing.T) {
	var got ThemeSchema
	settings := content.ContentType{Slug: "settings", Singular: "Settings", Plural: "Settings", Singleton: true}
	ok := Register(pockets.Mount{Router: newRecordingRegistrar()}, Repositories{}, Config{
		Theme: checkTheme{got: &got}, Types: []content.ContentType{settings}, SettingsType: "settings"})
	if ok != nil {
		t.Fatalf("Register with a singleton SettingsType: %v", ok)
	}
	for _, name := range []string{"page", "nope"} {
		err := Register(pockets.Mount{Router: newRecordingRegistrar()}, Repositories{}, Config{
			Theme: checkTheme{got: &got}, SettingsType: name})
		if !errors.Is(err, sdk.ErrInvalidInput) {
			t.Errorf("SettingsType %q: Register = %v, want ErrInvalidInput", name, err)
		}
	}
}

// TestRegister_UnreadSingletonWarns: a singleton no SettingsType reads is
// editable but never reaches a page, so Register warns and still succeeds.
func TestRegister_UnreadSingletonWarns(t *testing.T) {
	var got ThemeSchema
	settings := content.ContentType{Slug: "settings", Singular: "Settings", Plural: "Settings", Singleton: true}
	footer := content.ContentType{Slug: "footer", Singular: "Footer", Plural: "Footers", Singleton: true}
	for _, tc := range []struct {
		name, settingsType string
		wantUnread         []string
	}{
		{"none read", "", []string{"settings", "footer"}},
		{"one read", "settings", []string{"footer"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log, buf := captureLog()
			err := Register(pockets.Mount{Router: newRecordingRegistrar(), Logger: log}, Repositories{}, Config{
				Theme: checkTheme{got: &got}, Types: []content.ContentType{settings, footer}, SettingsType: tc.settingsType})
			if err != nil {
				t.Fatalf("Register: %v", err)
			}
			out := buf.String()
			if n := strings.Count(out, "no page reads it"); n != len(tc.wantUnread) {
				t.Errorf("unread-singleton warnings = %d, want %d: %s", n, len(tc.wantUnread), out)
			}
			for _, slug := range tc.wantUnread {
				if !strings.Contains(out, "type="+slug+" ") {
					t.Errorf("no warning names %q: %s", slug, out)
				}
			}
		})
	}

	// A Register that fails warns about nothing.
	log, buf := captureLog()
	err := Register(pockets.Mount{Router: newRecordingRegistrar(), Logger: log}, Repositories{}, Config{
		Theme: checkTheme{got: &got}, Types: []content.ContentType{settings}, SettingsType: "nope"})
	if !errors.Is(err, sdk.ErrInvalidInput) || strings.Contains(buf.String(), "no page reads it") {
		t.Errorf("failing Register = %v, log: %s", err, buf.String())
	}
}

// adminAPIRoutes is the admin JSON API's route set.
var adminAPIRoutes = []string{
	"GET /admin/api/schema",
	"GET /admin/api/entries",
	"POST /admin/api/entries",
	"GET /admin/api/entries/{id}",
	"PUT /admin/api/entries/{id}",
	"DELETE /admin/api/entries/{id}",
	"POST /admin/api/entries/{id}/publish",
	"POST /admin/api/entries/{id}/unpublish",
	"GET /admin/api/singletons/{type}",
	"PUT /admin/api/singletons/{type}",
	"GET /admin/api/terms",
	"POST /admin/api/terms",
	"GET /admin/api/terms/{id}",
	"GET /admin/preview/{id}",
	"PUT /admin/api/terms/{id}",
	"DELETE /admin/api/terms/{id}",
	"GET /admin/api/menus",
	"POST /admin/api/menus",
	"GET /admin/api/menus/{id}",
	"PUT /admin/api/menus/{id}",
	"DELETE /admin/api/menus/{id}",
	"POST /admin/api/menus/{id}/items",
	"PUT /admin/api/menu-items/{id}",
	"DELETE /admin/api/menu-items/{id}",
	"GET /admin/api/media",
	"POST /admin/api/media",
	"GET /admin/api/media/{id}",
	"PUT /admin/api/media/{id}",
	"DELETE /admin/api/media/{id}",
	"GET /admin/api/inquiries",
}

// TestRegister_ThemeWithoutViewsMountsThePublicSite: Theme alone mounts the
// public site; with the admin enabled it adds the admin JSON API and no HTML
// admin.
func TestRegister_ThemeWithoutViewsMountsThePublicSite(t *testing.T) {
	public := slices.DeleteFunc(slices.Clone(publicRouteSet), func(r string) bool { return r == "GET /menu/{slug}" })
	for _, tc := range []struct {
		name string
		cfg  Config
		want []string
	}{
		{"admin disabled", Config{}, public},
		{"admin acknowledged", Config{AdminUngatedAcknowledged: true}, append(slices.Clone(public), adminAPIRoutes...)},
		{"admin at a custom path", Config{AdminUngatedAcknowledged: true, AdminPath: "/office/cms/"}, append(slices.Clone(public), reRoot(adminAPIRoutes, "/office/cms")...)},
	} {
		var got ThemeSchema
		rec := newRecordingRegistrar()
		tc.cfg.Theme = checkTheme{got: &got}
		if err := Register(pockets.Mount{Router: rec}, Repositories{}, tc.cfg); err != nil {
			t.Fatalf("%s: Register: %v", tc.name, err)
		}
		slices.Sort(tc.want)
		if got := rec.sorted(); !slices.Equal(got, tc.want) {
			t.Errorf("%s: routes = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// reRoot moves routes under /admin to base.
func reRoot(routes []string, base string) []string {
	out := make([]string, len(routes))
	for i, r := range routes {
		out[i] = strings.Replace(r, " /admin/", " "+base+"/", 1)
	}
	return out
}

func TestConfig_AdminPath(t *testing.T) {
	for path, want := range map[string]string{"": "/admin", "studio": "/studio", "/office/cms/": "/office/cms", "admin_2": "/admin_2"} {
		if got := (Config{AdminPath: path}).AdminPrefix(); got != want {
			t.Errorf("AdminPrefix(%q) = %q, want %q", path, got, want)
		}
	}
	for _, bad := range []string{"Admin", "a b", "a//b", "../x", "x?y", "é"} {
		err := Register(pockets.Mount{Router: newRecordingRegistrar()}, Repositories{}, Config{AdminUngatedAcknowledged: true, AdminPath: bad})
		if !errors.Is(err, sdk.ErrInvalidInput) {
			t.Errorf("AdminPath %q: Register = %v, want ErrInvalidInput", bad, err)
		}
	}
}

func TestRegister_PreviewCapabilityMatchesTheRoute(t *testing.T) {
	var got ThemeSchema
	for _, tc := range []struct {
		name  string
		theme Theme
	}{
		{"with a theme", checkTheme{got: &got}},
		{"without a theme", nil},
	} {
		h := web.NewWebHandler()
		if err := Register(pockets.Mount{Router: h}, Repositories{}, Config{AdminUngatedAcknowledged: true, Theme: tc.theme}); err != nil {
			t.Fatalf("%s: Register: %v", tc.name, err)
		}
		routed := slices.ContainsFunc(h.Routes(), func(r web.Route) bool {
			return r.Method == http.MethodGet && r.Pattern == "/admin/preview/{id}"
		})
		req := httptest.NewRequest(http.MethodGet, "/admin/api/schema", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var schema struct {
			Capabilities struct {
				Preview     bool   `json:"preview"`
				PreviewPath string `json:"preview_path"`
			} `json:"capabilities"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &schema); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%s: schema = %d %s (%v)", tc.name, rec.Code, rec.Body.String(), err)
		}
		if schema.Capabilities.Preview != routed || routed != (tc.theme != nil) {
			t.Errorf("%s: capabilities.preview = %v, preview routed = %v", tc.name, schema.Capabilities.Preview, routed)
		}
		if want := map[bool]string{true: "/admin/preview"}[routed]; schema.Capabilities.PreviewPath != want {
			t.Errorf("%s: capabilities.preview_path = %q, want %q", tc.name, schema.Capabilities.PreviewPath, want)
		}
	}
}
