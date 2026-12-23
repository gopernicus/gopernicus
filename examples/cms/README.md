# examples/cms

A hand-written server-side-rendered CMS host, built on the `pockets/cms`
pocket module over the `sdk` framework kernel, persisted in Turso/libSQL,
rendered through the [`ui/goth`](../../ui/goth/README.md) kit (templ + plain CSS)
via the `pockets/cms/views/goth` adapter.

The host builds a `ui/goth` bundle (`uigoth.New(uigoth.WithAssetBasePath(
"/assets/goth"))`), serves its embedded fingerprinted assets under that path with
`web.NewStaticFileServer(uigothassets.FS, web.WithAssetPrefix("dist/"))`, and passes
the bundle to `cmsViews`. The admin CRUD pages render through the GOTH default; the
public site is this host's own theme (`pockets/cms/inbound/theme`): the cms starter
theme from `pockets/cms/views/base`, copied into `files/` and edited in place
(stdlib `html/template`, no JavaScript), passed as `cms.Config.Theme`. See
`ui/goth/README.md` §11 for the admin adopter guide.

**Domains (from `pockets/cms`):** `content` (articles, hierarchical pages, and
host-registered custom types via the Registry model: this host adds a `post`
type at the site root beside pages, `RoutePrefix: "/"`, so posts and pages share
`/{slug}` and slugs are unique across every type), `taxonomy` (tags, with a
public archive at `/tag/{slug}` listing every routable type), `menus` (nested nav), `media` (uploads), `messaging` (contact
inquiries). **Surfaces:** an admin CRUD area, the admin JSON API under `/admin/api`
(schema, entries, singletons, terms, menus, media, inquiries; same-origin only, behind
the same admin gate; a successful write clears the cached public pages) that the
coming React admin uses, with drafts (`PUT /admin/api/entries/{id}/draft` saves a working
copy the public site never shows until publish, and each publish records a revision; the draft
writes, publish and discard carry the draft token `expected_updated_at`, so a write that lost to
another tab answers 409 `stale` instead of overwriting it) and
a themed preview of the working copy at `/admin/preview/{id}`, and a themed public site (menu-driven nav, SEO meta,
render-cached). An image upload records its width and height; `cmd/server/main.go`
adds WebP to the formats read with a blank import of `golang.org/x/image/webp`, the
one reason this host depends on `golang.org/x/image`.
The admin is ungated by acknowledgement (`cms.Config.AdminUngatedAcknowledged`) — demo only, refused in production.

See [ARCHITECTURE.md](../../ARCHITECTURE.md) for the layering rule and
[NOTES.md](../../NOTES.md) for the decision log.

## Layout

This app is a thin host: the CMS hexagon itself lives in the `pockets/cms`
module, not here.

```
cmd/server                 composition root — wires everything; the only place that names concrete adapters
pockets/cms/inbound/theme  this host's public-site theme (copied from the cms starter, edited in place)
workshop/migrations        host-owned migration runner — applies pockets/cms/stores/turso's scaffolded SQL pre-boot
pockets/cms (module)      the hexagon — content, taxonomy, menus, media, messaging (services + ports); datastore-free
pockets/cms/stores/turso  the Turso/libSQL store adapter module for pockets/cms (SQL + migrations)
integrations/              reusable third-party connectors — datastores/turso today
sdk/                       stdlib-only kernel — config, logging, errs, web, repository, id, slug, filestorage, email, cacher, pocket
```

Dependencies point inward: `cmd` wires concrete adapters, the pocket module
never imports this app or `integrations/`, and everything ultimately stands on
`sdk`. See the root [README.md](../../README.md) for the full 6-module map.

## Health check

| route | probes |
|---|---|
| `GET /healthz` | pings Turso via the connector's `StatusCheck`: reachable ⇒ `200 {"status":"ok"}`, unreachable ⇒ `503 {"status":"unavailable"}`. Host-local, unauthenticated (mounted outside any gated group — a readiness probe can't log in). |

## Requirements

- Go 1.26+
- A Turso / libSQL database (remote). `templ` is pinned via the `tool`
  directive in `pockets/cms/views/goth/go.mod` (where the `.templ` sources live
  since the GOTH migration); `go tool templ` needs no global install.

## Environment

Copy `.env.example` to `.env` and fill in. The runtime mode is never written
there: `APP_RUNTIME_MODE` (`development` | `production`) is read from the process
environment only (`environment.LoadEnvForMode`, which refuses a `.env` naming
it). `make run` exports `APP_RUNTIME_MODE=development`; a direct run prefixes it:
`APP_RUNTIME_MODE=development go run ./cmd/server`.

| var | meaning |
|---|---|
| `APP_RUNTIME_MODE` | `development` or `production`, process environment only (never `.env`) |
| `TURSO_DATABASE_URL` | `libsql://<db>.turso.io`, or a local `file:cms.db` (the pure-Go SQLite driver is linked in) |
| `TURSO_AUTH_TOKEN` | Turso auth token |
| `HOST`, `PORT` | listen address (default `localhost:8080`) |
| `SHUTDOWN_TIMEOUT` | graceful-drain window (default `10s`) |
| `TRUSTED_PROXY_COUNT` | reverse-proxy hops in front of the host (`TrustProxies`; default `0`) |
| `PUBLIC_BASE_URL` | the externally visible origin; production requires an `https` origin (`ValidateProduction`) |
| `LOG_LEVEL`, `LOG_FORMAT`, `LOG_OUTPUT` | `slog` setup |
| `MEDIA_DIR` | disk path for uploaded assets (default `media-data`) |
| `SMTP_HOST`, `SMTP_PORT`, `SMTP_USERNAME`, `SMTP_PASSWORD` | email delivery; unset ⇒ console sender (logs mail) |
| `CMS_MAIL_FROM`, `CMS_CONTACT_TO` | From address + operator inbox for contact inquiries |
| `CMS_ADMIN_PATH` | the admin path; the admin API and preview move under it (default `admin`; the goth admin pages are unaffected: they sit at the root, `/{type}`, `/terms`, `/menus`, `/media`) |
| `CMS_ADMIN_DIST` | development only: a built React admin directory, served at the admin path through `cms.AdminHandler` |
| `CMS_ADMIN_SHOWCASE` | development only: `1` adds a `showcase` type with a field of every core kind, served under `/showcase/{slug}` (`RoutePrefix: "showcase"`), for the admin's browser tests |

## Make targets

Run from the repo root (the `Makefile` covers all 6 modules):

| target | does |
|---|---|
| `make generate` | `templ generate` in the `views/goth` + `ui/goth` modules → `*_templ.go` |
| `make build` | generate + `go build ./...` per module |
| `make run` | generate + migrate + `go run ./cmd/server` (this app), both with `APP_RUNTIME_MODE=development` |
| `make migrate` | applies `workshop/migrations` pre-boot with `APP_RUNTIME_MODE=development` (host-owned, separate from `run`'s server boot) |
| `make test` | `go test ./...` per module |
| `make check` | generate (fail on drift) + vet + build + test per module + the thirty-six layering guards |

Migrations are scaffolded into `workshop/migrations/primary` from
`pockets/cms/stores/turso` (D4: scaffold-and-own) and applied by this host's
own runner — never by the framework at server boot.

## Integration tests

The live-Turso integration test lives in the pocket's store adapter module
and is build-tagged, skipping without credentials:

```
cd ../../pockets/cms/stores/turso && go test -tags=integration ./...   # needs TURSO_* env / .env
```

## Layering guards

Run from the repo root (`make guard` runs all thirty-six; each must print nothing):

```
grep -rn --include='*.go' -E '"gopernicus/' .                                         # no legacy import path
grep -rn --include='*.go' -E '"github.com/gopernicus/gopernicus/(integrations|examples|pockets/cms/stores)' pockets/cms --exclude-dir=stores   # pocket core stays adapter-free
grep -rn --include='*.go' '"github.com/' sdk/ | grep -v '"github.com/gopernicus/gopernicus/sdk'          # sdk allows only internal sdk imports from github.com
grep -rnE '"(cloud\.google\.com|golang\.org/x|gopkg\.in)/' --include='*.go' sdk/                        # sdk is stdlib-only
grep -rn --include='*.go' -E '"github.com/gopernicus/gopernicus/(pockets|integrations|examples)' sdk/                        # sdk never imports outward
```

`sdk` is the adapter between the standard library and the application: it
imports **only** the standard library (and other `sdk` packages). Concrete
third-party drivers live in **`integrations/`** (reusable connectors, one
external lib each). The `pockets/cms` hexagon is datastore-free — its store
SQL lives in the separate `pockets/cms/stores/turso` module, which this host
depends on. The `templ` render seam in `sdk/pkg/web` takes a local `Renderer`
interface that `templ.Component` satisfies implicitly, so `sdk` never imports
`templ`.
