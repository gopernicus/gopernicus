// Command server is a second CMS host that proves the pocket-module opt-out
// (plan §1.5): it mounts pockets/cms backed by an in-memory store, so its
// module graph contains NO libsql — only pockets/cms, its bundled views module
// pockets/cms/views/goth, ui/goth, and sdk.
// Compare its go.mod to examples/cms: same pocket, different datastore, and the
// driver a host doesn't use never enters its build.
package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	cataloghttp "github.com/gopernicus/gopernicus/examples/minimal/internal/inbound/domains/catalog"
	"github.com/gopernicus/gopernicus/examples/minimal/internal/logic/domains/catalog"
	catalogstore "github.com/gopernicus/gopernicus/examples/minimal/internal/outbound/domains/catalog"
	"github.com/gopernicus/gopernicus/examples/minimal/pockets/cms/outbound/memstore"
	"github.com/gopernicus/gopernicus/pockets"
	"github.com/gopernicus/gopernicus/pockets/cms"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/menus"
	cmsgoth "github.com/gopernicus/gopernicus/pockets/cms/views/goth"
	"github.com/gopernicus/gopernicus/sdk"
	"github.com/gopernicus/gopernicus/sdk/capabilities/cacher"
	"github.com/gopernicus/gopernicus/sdk/capabilities/notify/email"
	"github.com/gopernicus/gopernicus/sdk/pkg/environment"
	"github.com/gopernicus/gopernicus/sdk/pkg/logging"
	"github.com/gopernicus/gopernicus/sdk/pkg/web"
	uigoth "github.com/gopernicus/gopernicus/ui/goth"
	uigothassets "github.com/gopernicus/gopernicus/ui/goth/assets"
)

// gothAssetBasePath is the public URL prefix this host serves the ui/goth
// fingerprinted assets (the CMS pages' stylesheet) under. The bundle pins the same
// path so the emitted stylesheet href and the asset route agree.
const gothAssetBasePath = "/assets/goth"

func main() {
	// The runtime mode comes from the process environment only; .env is loaded
	// in development and never opened in production. A missing .env is allowed;
	// malformed configuration must stop startup.
	mode, err := environment.LoadEnvForMode("APP_RUNTIME_MODE")
	if err != nil {
		slog.Error("load environment", "error", err)
		os.Exit(1)
	}

	logOpts := logging.Options{Format: "text"}
	if err := environment.ParseEnvTags("", &logOpts); err != nil {
		slog.Error("configure logging", "error", err)
		os.Exit(1)
	}
	log := logging.New(logOpts)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, log, mode); err != nil {
		log.Error("server exited with error", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, log *slog.Logger, mode environment.Mode) error {
	srv := web.ServerConfig{Port: "8081"}
	if err := environment.ParseEnvTags("", &srv); err != nil {
		return err
	}
	if mode.IsProduction() {
		if err := srv.ValidateProduction(); err != nil {
			return err
		}
	}

	// The store is in-memory: no driver, no migrations, no datastore module.
	store := memstore.New()
	repos := store.Repositories()
	if err := seed(ctx, repos); err != nil {
		return err
	}

	// Host-owned router + middleware. The pocket mounts its routes onto this.
	// TrustProxies runs outermost so every later layer sees the resolved client
	// IP; SecurityHeaders sends HSTS and the browser defaults.
	router := web.NewWebHandler()
	router.Use(web.TrustProxies(srv.TrustedProxyCount), web.SecurityHeaders(), web.RequestID(), web.Logger(log), web.Panics(log))

	mount := pockets.Mount{Router: router, Logger: log}

	// The ui/goth presentation bundle backs the CMS views; the host serves the
	// kit's fingerprinted assets (the CMS pages' stylesheet) under the path the
	// bundle names. The kit owns no route, so the host mounts it.
	bundle, err := uigoth.New(uigoth.WithAssetBasePath(gothAssetBasePath))
	if err != nil {
		return err
	}
	cmsViews, err := cmsgoth.New(bundle)
	if err != nil {
		return err
	}
	uigothStatic := web.NewStaticFileServer(uigothassets.FS, web.WithAssetPrefix("dist/"))
	uigothStatic.AddRoutes(router, gothAssetBasePath)

	// The host chooses a public data projection with 30-second freshness, its
	// own namespace and an error hook. Swap this store for cacher.Noop{} to
	// disable data caching while keeping the catalog route and source working.
	catalogCache := cacher.New(cacher.NewMemory(cacher.WithMaxEntries(100)), cacher.WithNamespace("minimal-catalog:v1"), cacher.WithOnError(func(ctx context.Context, operation string, err error) {
		log.WarnContext(ctx, "catalog cache failed", "operation", operation, "error", err)
	}))
	cataloghttp.Mount(router, catalog.New(catalogstore.NewCMS(repos.Entries), catalogCache, 30*time.Second))

	cmsCfg := cms.Config{
		Views:     cmsViews,                                // the ui/goth-backed bundled default
		Types:     []content.ContentType{productType()},    // host-registered custom type (zero migration)
		Templates: []cms.TemplateBinding{productBinding()}, // its dev-authored renderer
		Cache:     cacher.NewMemory(),
		Mailer:    email.NewConsole(log),
		MailFrom:  "cms@localhost",
		ContactTo: "ops@localhost",
		// Demo posture: this host has no identity pocket, so the admin surface is
		// mounted ungated by acknowledgement — development only, refused in
		// production. A real host passes an authorizing AdminMiddleware instead.
		AdminUngatedAcknowledged: true,
		RuntimeMode:              mode,
	}
	demo, demoOn, err := newKitDemo(mode)
	if err != nil {
		return err
	}
	if demoOn {
		if err := demo.configure(&cmsCfg); err != nil {
			return err
		}
	}
	if err := cms.Register(mount, repos, cmsCfg); err != nil {
		return err
	}
	if demoOn {
		if err := demo.mount(mount, cmsCfg); err != nil {
			return err
		}
	}

	// Host-local liveness probe (host route, not pocket surface). Mounted on
	// the root router with no middleware, outside any gated group —
	// unauthenticated by design, since a readiness probe can't log in.
	router.Handle(http.MethodGet, "/healthz", healthzHandler())

	return web.Run(ctx, router, srv, log)
}

// healthzHandler is this host's liveness probe. This host is memory-backed, so
// there is no DB to probe — reaching the handler is itself the liveness signal.
func healthzHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}
}

// seed populates a little content so the public site renders something.
// ids seeds demo content with the default entity-ID strategy, matching the
// zero-value cms.Config.IDs the host wires.
var ids = sdk.IDGenerator{}

func seed(ctx context.Context, repos cms.Repositories) error {
	now := time.Now().UTC()

	menu, err := menus.NewMenu(ids, "Main", now)
	if err != nil {
		return err
	}
	if _, err := repos.Menus.CreateMenu(ctx, menu); err != nil {
		return err
	}
	for i, link := range []struct{ label, url string }{{"Home", "/"}, {"About", "/about"}} {
		item, err := menus.NewMenuItem(ids, menu.ID, link.label, link.url, "", i, now)
		if err != nil {
			return err
		}
		if _, err := repos.Menus.AddItem(ctx, item); err != nil {
			return err
		}
	}

	// Content is the Registry model: Articles and the About Page are content.Entry
	// rows on the shared spine, distinguished by Type — no per-type tables.
	articles := []struct{ title, excerpt, body string }{
		{"Running CMS without a database", "This host uses an in-memory store.", "The pockets/cms module is datastore-free; this host supplies its own store, so no libsql is in its module graph."},
		{"Bring your own store", "Implement the repository ports, mount the pocket.", "Swap the datastore without forking the pocket — that is the whole point of the module split."},
	}
	for _, a := range articles {
		e, err := content.NewEntry(ids, "article", a.title, a.excerpt, a.body, "demo", content.StatusPublished, "", now)
		if err != nil {
			return err
		}
		if _, err := repos.Entries.Create(ctx, e); err != nil {
			return err
		}
	}

	page, err := content.NewEntry(ids, "page", "About", "", "This page is served from memory — no SQL involved.", "", content.StatusPublished, "", now)
	if err != nil {
		return err
	}
	if _, err := repos.Entries.Create(ctx, page); err != nil {
		return err
	}

	// A product: the host's custom type, with EAV custom fields, on the same rail.
	prod, err := content.NewEntry(ids, "product", "Widget 3000", "The flagship widget.", "Built to last; ships worldwide.", "", content.StatusPublished, "", now)
	if err != nil {
		return err
	}
	prod.Fields = content.Fields{
		"subtitle": {Kind: content.KindText, Raw: "Now with more widgets"},
		"price":    {Kind: content.KindNumber, Raw: "49.99"},
	}
	if _, err := repos.Entries.Create(ctx, prod); err != nil {
		return err
	}
	return nil
}
