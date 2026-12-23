// Command server is the cms composition root: it loads config, builds the
// logger and database, mounts the CMS pocket module (store adapter + pocket),
// runs migrations, and serves with graceful shutdown. cmd is the only place that
// names concrete providers; the pocket is reached only through its narrow
// Mount + Register surface.
package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	tursodb "github.com/gopernicus/gopernicus/integrations/datastores/turso"
	"github.com/gopernicus/gopernicus/integrations/tracing/otel"
	"github.com/gopernicus/gopernicus/pockets"
	"github.com/gopernicus/gopernicus/pockets/cms"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	cmsturso "github.com/gopernicus/gopernicus/pockets/cms/stores/turso"
	cmsgoth "github.com/gopernicus/gopernicus/pockets/cms/views/goth"
	"github.com/gopernicus/gopernicus/sdk"
	"github.com/gopernicus/gopernicus/sdk/capabilities/cacher"
	"github.com/gopernicus/gopernicus/sdk/capabilities/filestorage"
	"github.com/gopernicus/gopernicus/sdk/capabilities/notify/email"
	"github.com/gopernicus/gopernicus/sdk/pkg/environment"
	"github.com/gopernicus/gopernicus/sdk/pkg/logging"
	"github.com/gopernicus/gopernicus/sdk/pkg/web"
	uigoth "github.com/gopernicus/gopernicus/ui/goth"
	uigothassets "github.com/gopernicus/gopernicus/ui/goth/assets"

	// The pure-Go SQLite driver, for a local "file:" TURSO_DATABASE_URL.
	_ "github.com/gopernicus/gopernicus/integrations/datastores/turso/localfile"

	// WebP joins PNG, JPEG and GIF in the decoders cms reads an upload's
	// width and height with (see cms.Config.AllowedMediaTypes).
	_ "golang.org/x/image/webp"
)

// gothAssetBasePath is the public URL prefix this host serves the ui/goth
// fingerprinted assets (the admin pages' stylesheet) under. The bundle pins the
// same path so the emitted stylesheet href and the asset route agree.
const gothAssetBasePath = "/assets/goth"

// postType is a second type at the site root beside the seeded page: posts and
// pages share /{slug}, and slugs are unique across both.
var postType = content.ContentType{
	Slug: "post", Singular: "Post", Plural: "Posts", Routable: true, RoutePrefix: content.RootPrefix,
}

// settingsType is the site settings singleton every public page carries
// (cms.Config.SettingsType); the theme's footer shows its tagline.
var settingsType = content.ContentType{
	Slug: "settings", Singular: "Site settings", Plural: "Site settings", Singleton: true,
	Fields: []content.FieldDef{
		{Key: "tagline", Label: "Tagline", Kind: content.KindText, Help: "One line in the footer of every page"},
	},
}

func main() {
	// The runtime mode comes from the process environment only; .env is loaded
	// in development and never opened in production. A missing .env is allowed;
	// malformed configuration must stop startup.
	mode, err := environment.LoadEnvForMode("APP_RUNTIME_MODE")
	if err != nil {
		slog.Error("load environment", "error", err)
		os.Exit(1)
	}

	logOpts := logging.Options{Format: "json"}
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
	// Parsed before the tracer, whose flush budget reuses SHUTDOWN_TIMEOUT.
	srv := web.ServerConfig{Port: "8080"}
	if err := environment.ParseEnvTags("", &srv); err != nil {
		return err
	}
	if mode.IsProduction() {
		if err := srv.ValidateProduction(); err != nil {
			return err
		}
	}

	// Database. The Turso datastore connector owns the driver, DSN, and dialect
	// error mapping; the pocket store adapter owns the CMS schema + repositories.
	db, err := tursodb.Open(ctx, tursodb.Config{
		URL:             sdk.Secret(os.Getenv("TURSO_DATABASE_URL")),
		AuthToken:       sdk.Secret(os.Getenv("TURSO_AUTH_TOKEN")),
		MaxOpenConns:    4,
		MaxIdleConns:    4,
		ConnMaxLifetime: time.Hour,
		RuntimeMode:     mode,
	})
	if err != nil {
		return err
	}
	defer db.Close()

	// Tracing. Gate the tracer CHOICE, not the middleware: TRACING_ENABLED=true
	// builds an OpenTelemetry tracer from the TRACING_* env knobs (see
	// .env.example); otherwise a no-op tracer keeps the always-wired middleware
	// inert. With tracing enabled, client IP + user-agent leave the process to
	// the configured trace backend.
	tracer, shutdownTracer, err := buildTracer(ctx, mode)
	if err != nil {
		return err
	}
	defer func() {
		// Fresh context: the run-scoped ctx is already cancelled by the time
		// web.Run returns, which would make the OTLP batch exporter skip its
		// final flush (mirrors web.Run's own srv.Shutdown pattern).
		shutdownCtx, cancel := context.WithTimeout(context.Background(), srv.ShutdownTimeout)
		defer cancel()
		if err := shutdownTracer(shutdownCtx); err != nil {
			log.ErrorContext(shutdownCtx, "tracer shutdown failed", "error", err)
		}
	}()

	// Host-owned HTTP router + middleware stack. The pocket mounts its routes
	// onto this via the narrow RouteRegistrar; it never sees the concrete handler.
	// TrustProxies runs outermost so every later layer sees the resolved client
	// IP; SecurityHeaders sends HSTS and the browser defaults (TLS terminates at
	// the edge). Tracing sits OUTER of Logger so the traced context (and its
	// trace_id/span_id) is on the request when Logger emits its access line, and
	// so web.RecordError's direct writer type-assert keeps landing on Logger's
	// writer.
	router := web.NewWebHandler()
	router.Use(web.TrustProxies(srv.TrustedProxyCount), web.SecurityHeaders(), web.RequestID(),
		otel.Middleware(tracer, otel.HTTPConfig{}), web.Logger(log), web.Panics(log))

	// The host owns its database lifecycle: migrations are scaffolded into
	// ./workshop/migrations and applied PRE-BOOT by that runner (go run
	// ./workshop/migrations / make migrate), never by the framework at startup.
	// So no migration registrar is wired here.
	mount := pockets.Mount{Router: router, Logger: log}

	// Host infrastructure the pocket can't default: blob storage for media and
	// an email sender for the contact form.
	diskStore, err := filestorage.NewDisk(environment.GetEnvOrDefault("MEDIA_DIR", "media-data"))
	if err != nil {
		return err
	}
	defer diskStore.Close()

	var sender email.Sender
	if host := os.Getenv("SMTP_HOST"); host != "" {
		sender = email.NewSMTP(email.SMTPConfig{
			Host:     host,
			Port:     environment.GetEnvOrDefault("SMTP_PORT", "587"),
			Username: os.Getenv("SMTP_USERNAME"),
			Password: sdk.Secret(os.Getenv("SMTP_PASSWORD")),
		})
	} else {
		sender = email.NewConsole(log)
	}

	// The ui/goth presentation bundle backs the admin pages; the host serves the
	// kit's fingerprinted assets (the admin pages' stylesheet) under the path the
	// bundle names.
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

	// The development-only React admin wiring (CMS_ADMIN_DIST,
	// CMS_ADMIN_SHOWCASE); off unless set.
	dev, err := newStudio(mode)
	if err != nil {
		return err
	}

	// The public site renders through this host's own theme (html/template,
	// copied from the pocket's starter); the host serves its assets.
	siteTheme, err := dev.theme()
	if err != nil {
		return err
	}
	router.Handle(http.MethodGet, siteTheme.AssetPrefix()+"{path...}", siteTheme.AssetHandler().ServeHTTP)

	// Mount the CMS pocket: the store adapter supplies the repositories (the
	// schema was applied pre-boot by the host's migration runner); the pocket
	// wires its services + routes.
	repos := dev.repositories(cmsturso.Repositories(db))
	cmsCfg := cms.Config{
		Views:     cmsViews,  // the admin pages (ui/goth)
		Theme:     siteTheme, // the public site (host-owned theme)
		SiteName:  "ACME",
		Types:     []content.ContentType{postType, settingsType},
		Blobs:     diskStore,
		Cache:     cacher.NewMemory(), // in-memory public-page cache; redis later
		Mailer:    sender,
		MailFrom:  "cms@localhost",
		ContactTo: "ops@localhost",
		// The host's own route beside the site: no entry may take its slug.
		ReservedSlugs: []string{"healthz"},
		// Every public page carries the settings entry as Page.Settings.
		SettingsType: settingsType.Slug,
		// Demo posture: this host has no identity pocket, so the admin surface is
		// mounted ungated by acknowledgement — development only, refused in
		// production. A real host passes an authorizing AdminMiddleware instead.
		AdminUngatedAcknowledged: true,
		RuntimeMode:              mode,
	}
	if err := environment.ParseEnvTags("", &cmsCfg); err != nil {
		return err
	}
	dev.configure(&cmsCfg)
	if err := cms.Register(mount, repos, cmsCfg); err != nil {
		return err
	}
	if err := dev.mount(mount, cmsCfg); err != nil {
		return err
	}

	// Host-local liveness+readiness probe (host route, not pocket surface).
	// Mounted on the root router with no middleware, outside any gated group —
	// unauthenticated by design, since a readiness probe can't log in.
	router.Handle(http.MethodGet, "/healthz", healthzHandler(db))

	return web.Run(ctx, router, srv, log)
}

// healthzHandler is this DB-backed host's readiness probe: it pings Turso via
// the connector's StatusCheck, so 200 {"status":"ok"} means the process is up
// AND the database is reachable; a probe failure returns 503
// {"status":"unavailable"}.
func healthzHandler(db *tursodb.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := tursodb.StatusCheck(r.Context(), db); err != nil {
			_ = web.RespondJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "unavailable"})
			return
		}
		_ = web.RespondJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
}

// buildTracer gates the TRACER CHOICE on TRACING_ENABLED (the Tracing middleware
// is always wired). Enabled → an OpenTelemetry tracer built from the TRACING_*
// env tags via environment.ParseEnvTags, under the host's mode; disabled → nil
// (Noop middleware). The returned shutdown func flushes+stops an owned provider
// and is a no-op for Noop.
func buildTracer(ctx context.Context, mode environment.Mode) (*otel.Tracer, func(context.Context) error, error) {
	enabled, _ := strconv.ParseBool(os.Getenv("TRACING_ENABLED"))
	if !enabled {
		return nil, func(context.Context) error { return nil }, nil
	}
	var cfg otel.Config
	if err := environment.ParseEnvTags("", &cfg); err != nil {
		return nil, nil, err
	}
	cfg.RuntimeMode = mode
	tracer, err := otel.Open(ctx, cfg)
	if err != nil {
		return nil, nil, err
	}
	return tracer, tracer.Shutdown, nil
}
