// Package cms is the public surface of the CMS pocket module: the registration
// entry point (Register), the host-filled ports (Repositories), and the
// customization config (Config). Implementation lives in internal/; the domain
// type and repository-interface packages (content, menus, taxonomy, media,
// messaging) are public because hosts reference them, but the service concretes
// and handlers stay internal. The pocket is datastore-free: it depends on its
// repository ports, never on a concrete store.
//
// Content follows the Registry model (plan: cms-content-engine): all content is
// a content.Entry on a frozen spine + EAV fields, and content types are
// registered as data (Article and Page ship as seed registrations). Adding a
// type or field is a code change with zero DB migration.
package cms

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/gopernicus/gopernicus/pockets"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/media"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/menus"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/messaging"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/taxonomy"
	"github.com/gopernicus/gopernicus/pockets/cms/internal/inbound/adminapi"
	inbound "github.com/gopernicus/gopernicus/pockets/cms/internal/inbound/cms"
	"github.com/gopernicus/gopernicus/pockets/cms/internal/logic/entrysvc"
	"github.com/gopernicus/gopernicus/pockets/cms/internal/logic/mediasvc"
	"github.com/gopernicus/gopernicus/pockets/cms/internal/logic/menussvc"
	"github.com/gopernicus/gopernicus/pockets/cms/internal/logic/messagingsvc"
	"github.com/gopernicus/gopernicus/pockets/cms/internal/logic/taxonomysvc"
	"github.com/gopernicus/gopernicus/sdk"
	"github.com/gopernicus/gopernicus/sdk/capabilities/cacher"
	"github.com/gopernicus/gopernicus/sdk/capabilities/notify"
	"github.com/gopernicus/gopernicus/sdk/capabilities/notify/email"
	"github.com/gopernicus/gopernicus/sdk/pkg/environment"
	"github.com/gopernicus/gopernicus/sdk/pkg/web"
)

// defaultAdminPath is Config.AdminPath when unset.
const defaultAdminPath = "admin"

// Route segments no entry may take as its slug (see reservedSlugs).
var (
	// pocketRouteSlugs are the first segments of the pocket's fixed public
	// routes, plus "api" for the host convention.
	pocketRouteSlugs = []string{"media", "tag", "menu", "api", "contact"}
	// gothRouteSlugs are the goth admin pages' fixed segments, which share
	// the router with the public site: their first segments, and "new", which
	// GET /{adminBase}/new would shadow under a public base equal to an admin
	// base. They drop when the goth admin retires (slice 7).
	gothRouteSlugs = []string{"terms", "menus", "menu-items", "inquiries", "new"}
)

// Admin and mail posture errors returned by Register. A refused configuration
// registers nothing.
var (
	// ErrAdminUngatedRefused is returned when production RuntimeMode meets
	// AdminUngatedAcknowledged: production never mounts the admin surface ungated.
	ErrAdminUngatedRefused = errors.New("cms: production RuntimeMode refuses Config.AdminUngatedAcknowledged — pass Config.AdminMiddleware with a gate that authorizes, not only authenticates")
	// ErrAdminAcknowledgedWithMiddleware is returned in every mode, zero
	// included, when AdminUngatedAcknowledged is set beside a non-empty
	// AdminMiddleware: acknowledging an ungated surface that is gated is
	// contradictory wiring.
	ErrAdminAcknowledgedWithMiddleware = errors.New("cms: Config.AdminUngatedAcknowledged set but Config.AdminMiddleware gates the admin surface")
	// ErrInsecureMailTransport is returned when production RuntimeMode meets a
	// Mailer that notify.CheckTransport rejects (a development-only or
	// metadata-less sender, e.g. the console sender). It wraps
	// notify.ErrInsecureTransport as well.
	ErrInsecureMailTransport = errors.New("cms: production RuntimeMode rejects Config.Mailer")
)

// Repositories is the set of outbound ports the pocket needs. A store adapter
// (e.g. pockets/cms/stores/turso) fills it; the pocket stays dialect-blind.
// All content rides the single Entries port (the Registry model); Terms/Menus/
// Media/Inquiries stay typed.
type Repositories struct {
	Entries   content.EntryRepository
	Terms     taxonomy.TermRepository
	Menus     menus.MenuRepository
	Media     media.AssetRepository
	Inquiries messaging.InquiryRepository

	// InquiryMaintenance is the OPTIONAL inquiry disposal capability over the
	// same rows as Inquiries (the bundled stores fill both from one store).
	// Register resolves it once and logs inquiry_maintenance=wired|absent;
	// production WARNs when it is nil. The pocket never calls it: the host's
	// retention schedule calls PurgeBefore and its erasure runbook calls
	// DeleteByEmail on the eraser it wired here.
	InquiryMaintenance messaging.InquiryEraser

	// Drafts and Revisions are the OPTIONAL working copy (the bundled stores
	// fill both). With both set, an editor's autosave goes to a draft that
	// the public site never shows until publish, and each publish appends a
	// revision. With either nil, the draft routes are not mounted, publish
	// writes the entry directly, and Register logs working_copy=absent.
	Drafts    content.DraftRepository
	Revisions content.RevisionRepository
}

// TemplateBinding binds a dev-authored render func to a registered type's
// template. Hosts supply these via Config.Templates to render their custom
// content types (the per-type seam, complementing the chrome seam Config.Views).
type TemplateBinding = content.TemplateBinding

// Config carries host-provided collaborators and overrides. Zero values fall
// back to sensible defaults where possible: a nil Views leaves the HTML surface
// unregistered (FS3 — only GET /media/{id}/file mounts), a nil Cache disables
// public-page caching. Types/Templates let a host register custom content types
// and their renderers on top of the Article/Page seeds. Blobs and Mailer are
// host infrastructure the pocket cannot default.
type Config struct {
	Views     Views                 // HTML rendering port; nil → HTML surface not registered (FS3)
	Types     []content.ContentType // host-registered custom types
	Templates []TemplateBinding     // host (type,template) → render func
	Cache     cacher.Storer         // nil → no public-page caching
	// Kinds and Blocks register plugin field kinds and block types (namespaced
	// names like "acme/hero" for plugins); they register before Types, which
	// may then use them.
	Kinds  []content.FieldKindDef
	Blocks []content.BlockDef
	// Theme renders the public site (pockets/cms/views/base is the default
	// implementation). Nil falls back to Views' public methods. With a Theme
	// and nil Views the public site mounts and no admin pages do.
	Theme Theme
	// SiteName and SiteURL describe the site to every public page; SiteURL is
	// the absolute origin (e.g. https://example.org) used for canonical and
	// og:image URLs, and "" leaves them out. (env: CMS_SITE_NAME, CMS_SITE_URL)
	SiteName string `env:"CMS_SITE_NAME"`
	SiteURL  string `env:"CMS_SITE_URL"`
	// SettingsType names a registered singleton type whose entry every public
	// page carries as Page.Settings (site-wide settings editable in the admin).
	// "" for none.
	SettingsType string
	// PageCache controls public-page TTL, body limit and optional host scope.
	// Zero config selects 60 seconds and 1 MiB; negative TTL disables caching.
	PageCache cacher.PageConfig
	Blobs     media.BlobStore // blob storage for media (disk/s3); host-owned
	Mailer    email.Sender    // contact-form delivery; host-owned
	// MailFrom is the From address for contact notifications. (env: CMS_MAIL_FROM)
	MailFrom string `env:"CMS_MAIL_FROM"`
	// ContactTo is the recipient for contact notifications. (env: CMS_CONTACT_TO)
	ContactTo string `env:"CMS_CONTACT_TO"`

	// MaxUploadBytes caps one media upload's request body; a larger upload
	// answers 413. Zero selects 32 MiB; negative is refused (sdk.ErrInvalidInput).
	MaxUploadBytes int64
	// AllowedMediaTypes is the media upload allow-list, matched against the
	// type sniffed from the file's first 512 bytes (http.DetectContentType) —
	// the client's Content-Type is never consulted — after mime.ParseMediaType
	// on both sides. Nil or empty selects DefaultAllowedMediaTypes(); an upload
	// outside the list answers 400 naming the allowed types; an entry
	// mime.ParseMediaType rejects is refused (sdk.ErrInvalidInput).
	//
	// An image upload records its width and height, which themes emit on
	// <img> so the browser reserves the space. PNG, JPEG and GIF are read
	// out of the box; for WebP, the host adds a blank import of
	// golang.org/x/image/webp to its main package (cms itself stays free
	// of the dependency). An unread type uploads fine and records 0x0.
	AllowedMediaTypes []string

	// IDs is the app's entity-ID strategy, decided once at wiring (amended D9):
	// it mints the keys of entries, assets, menus, menu items, inquiries, and
	// terms. These are all records, so the zero value selects the record-class
	// default, sdk.UUIDv7(); a configured generator overrides it for every key.
	// To keep NanoIDs, pass sdk.NewIDGenerator with a generator from
	// sdk.NanoID("", 0) (the zero value no longer means NanoID here).
	// sdk.DatabaseID delegates key generation to the database (the bundled
	// stores omit the id column and read it back with RETURNING); an
	// integration's GenerateFunc (e.g. google-uuid) chooses another shape.
	// Media storage keys never follow IDs.
	IDs sdk.IDGenerator

	// AdminMiddleware wraps every admin route the pocket mounts (the CRUD/
	// management surface); public routes (site pages, asset serving, the contact
	// form) are never wrapped. Empty is deny-by-absence: the admin routes are not
	// mounted (404/405) and Register logs a WARN, unless AdminUngatedAcknowledged
	// is set. A gate must authorize, not only authenticate.
	// This is the cross-pocket wiring seam of pockets/README.md §5 (C2): a host
	// passes another pocket's middleware here — e.g. auth's RequireAccessToken() — so cms
	// gates its admin surface without importing auth. Structural typing means auth
	// need not know cms exists and cms never imports auth.
	AdminMiddleware []web.Middleware

	// AdminUngatedAcknowledged mounts the admin routes with no AdminMiddleware,
	// with a WARN — a development/demo posture. It is a wiring assertion written
	// in the composition root, never an env knob (no env tag). Production
	// RuntimeMode refuses it (ErrAdminUngatedRefused); beside a non-empty
	// AdminMiddleware it is ErrAdminAcknowledgedWithMiddleware in every mode.
	AdminUngatedAcknowledged bool

	// AdminPath is the URL path the goth-free admin lives under: the admin
	// JSON API at /{AdminPath}/api, the preview at /{AdminPath}/preview/{id},
	// and the host mounts AdminHandler at /{AdminPath}. Empty selects "admin".
	// Lowercase letters, digits, '-' and '_', in one or more '/'-separated
	// segments; anything else is refused (sdk.ErrInvalidInput). The goth
	// admin pages stay at /admin. (env: CMS_ADMIN_PATH)
	AdminPath string `env:"CMS_ADMIN_PATH"`

	// ReservedSlugs are the first segments of host routes beside the site
	// (e.g. "login", "healthz"): no entry of any type may take one as its
	// slug, and no type may use one as its RoutePrefix. The pocket reserves
	// its own routes, the admin path and singleton type slugs itself. Each is
	// one segment of lowercase letters, digits, '-' and '_' (surrounding
	// slashes trimmed); anything else is refused (sdk.ErrInvalidInput).
	ReservedSlugs []string

	// RuntimeMode is the host's deployment posture, resolved by the composition
	// root from the process environment (no env tag). Zero is mode-blind. A
	// non-zero mode is validated; production refuses AdminUngatedAcknowledged
	// and a Mailer that notify.CheckTransport rejects (ErrInsecureMailTransport).
	RuntimeMode environment.Mode
}

// DefaultAllowedMediaTypes returns a new copy of the upload allow-list an empty
// Config.AllowedMediaTypes selects: PNG, JPEG, GIF, WebP and PDF. SVG is absent
// by design: it is a script-capable document.
func DefaultAllowedMediaTypes() []string {
	return []string{"image/png", "image/jpeg", "image/gif", "image/webp", "application/pdf"}
}

// Register wires the CMS pocket onto the host's mount: it builds the content
// Registry (seed types + host types + their templates), builds the domain
// services from the supplied repositories, and registers the pocket's routes.
// Migrations are registered by the store adapter (see pockets/cms/stores/turso),
// not here — the core is dialect-blind.
func Register(m pockets.Mount, repos Repositories, cfg Config) error {
	if err := checkPosture(cfg); err != nil {
		return err
	}
	if cfg.MaxUploadBytes < 0 {
		return fmt.Errorf("cms: Config.MaxUploadBytes %d is negative: %w", cfg.MaxUploadBytes, sdk.ErrInvalidInput)
	}
	allowedMediaTypes := cfg.AllowedMediaTypes
	if len(allowedMediaTypes) == 0 {
		allowedMediaTypes = DefaultAllowedMediaTypes()
	}
	gated := len(cfg.AdminMiddleware) > 0
	inquiryMaintenance := "absent"
	if repos.InquiryMaintenance != nil {
		inquiryMaintenance = "wired"
	}

	registry := content.NewRegistry()
	if err := registerSeedTypes(registry); err != nil {
		return err
	}
	for _, k := range cfg.Kinds {
		if err := registry.RegisterKind(k); err != nil {
			return err
		}
	}
	for _, b := range cfg.Blocks {
		if err := registry.RegisterBlock(b); err != nil {
			return err
		}
	}
	for _, ct := range cfg.Types {
		if err := registry.Register(ct); err != nil {
			return err
		}
	}
	if cfg.Views != nil {
		for _, b := range cfg.Views.SeedTemplates() {
			if err := registry.RegisterTemplate(b.Type, b.Template, b.Fn); err != nil {
				return err
			}
		}
	}
	for _, b := range cfg.Templates {
		if err := registry.RegisterTemplate(b.Type, b.Template, b.Fn); err != nil {
			return err
		}
	}
	if err := registry.Check(); err != nil {
		return err
	}
	if cfg.SettingsType != "" {
		st, ok := registry.Type(cfg.SettingsType)
		if !ok || !st.Singleton {
			return fmt.Errorf("cms: Config.SettingsType %q is not a registered singleton type: %w", cfg.SettingsType, sdk.ErrInvalidInput)
		}
	}
	if m.Logger != nil {
		for _, t := range registry.Types() {
			if t.Singleton && t.Slug != cfg.SettingsType {
				m.Logger.Warn("cms: singleton type is editable but no page reads it — set Config.SettingsType to it, or the theme never sees its fields", "type", t.Slug, "settings_type", cfg.SettingsType)
			}
		}
	}
	reserved, err := reservedSlugs(cfg, registry)
	if err != nil {
		return err
	}
	if cfg.Theme != nil {
		if err := cfg.Theme.Check(inbound.ThemeSchema{Types: registry.Types(), Blocks: registry.Blocks()}); err != nil {
			return fmt.Errorf("cms: Config.Theme: %w", err)
		}
	}

	ids := cfg.IDs.Or(sdk.UUIDv7())
	entrySvc := entrysvc.NewService(repos.Entries, registry, ids, nil, m.Events)
	entrySvc.SetWorkingCopy(repos.Drafts, repos.Revisions)
	entrySvc.SetReservedSlugs(reserved)
	workingCopy := "absent"
	if entrySvc.HasWorkingCopy() {
		workingCopy = "wired"
	}
	termSvc := taxonomysvc.NewService(repos.Terms, ids, nil)
	menuSvc := menussvc.NewService(repos.Menus, ids, nil)
	mediaSvc := mediasvc.NewService(repos.Media, cfg.Blobs, ids, nil)
	if err := mediaSvc.SetUploadPolicy(mediasvc.UploadPolicy{AllowedMediaTypes: allowedMediaTypes}); err != nil {
		return fmt.Errorf("cms: Config.AllowedMediaTypes: %w", err)
	}
	contactSvc := messagingsvc.NewService(repos.Inquiries, cfg.Mailer, cfg.MailFrom, cfg.ContactTo, ids, nil)

	inboundDeps := inbound.Deps{
		Registry:       registry,
		Entries:        entrySvc,
		Taxo:           termSvc,
		Menus:          menuSvc,
		Media:          mediaSvc,
		Contact:        contactSvc,
		MaxUploadBytes: cfg.MaxUploadBytes,
		Theme:          cfg.Theme,
		Site:           inbound.SiteConfig{Name: cfg.SiteName, URL: cfg.SiteURL, SettingsType: cfg.SettingsType},
	}
	inbound.Mount(m.Router, inboundDeps, cfg.Views, cfg.Cache, cfg.PageCache, cfg.AdminMiddleware, gated || cfg.AdminUngatedAcknowledged)

	// The admin JSON API (the goth-free admin's server half) and the preview
	// route mount whenever the admin is enabled, with or without Views.
	if gated || cfg.AdminUngatedAcknowledged {
		// Preview renders an entry's working copy through the Theme.
		preview := inbound.MountPreview(m.Router, cfg.AdminPrefix(), inboundDeps, cfg.AdminMiddleware)
		adminapi.Mount(m.Router, adminapi.Deps{
			Prefix:         cfg.AdminPrefix() + "/api",
			Registry:       registry,
			Entries:        entrySvc,
			Terms:          termSvc,
			Menus:          menuSvc,
			Media:          mediaSvc,
			Inquiries:      contactSvc,
			MaxUploadBytes: cfg.MaxUploadBytes,
			PageCache:      cfg.Cache,
			Logger:         m.Logger,
			PreviewPath:    preview,
			// The same condition inbound.Mount uses to mount the public routes.
			PublicRoutes: cfg.Theme != nil || cfg.Views != nil,
		}, cfg.AdminMiddleware)
	}

	// An acknowledged ungated admin always mounts (the admin API needs no
	// Views). With neither Views nor a gate, the not-mounted warning stays quiet: a
	// theme-only or headless host has no admin to miss.
	if m.Logger != nil && !gated {
		if cfg.AdminUngatedAcknowledged {
			m.Logger.Warn("cms: admin routes mounted UNGATED by Config.AdminUngatedAcknowledged — development only; production refuses it", "posture_waiver", "AdminUngatedAcknowledged")
		} else if cfg.Views != nil {
			m.Logger.Warn("cms: admin routes NOT mounted (404/405): Config.AdminMiddleware is empty (deny-by-absence) — pass a gate that authorizes, or set Config.AdminUngatedAcknowledged for a development demo", "admin_mounted", false)
		}
	}

	if m.Logger != nil {
		m.Logger.Info("registered cms pocket", "inquiry_maintenance", inquiryMaintenance, "working_copy", workingCopy)
		if inquiryMaintenance == "absent" && cfg.RuntimeMode.IsProduction() {
			m.Logger.Warn("cms: Repositories.InquiryMaintenance is nil — stored inquiries (name, email, message) can never be deleted or purged; wire the store's messaging.InquiryEraser and schedule PurgeBefore", "inquiry_maintenance", "absent", "runtime_mode", cfg.RuntimeMode.String())
		}
	}

	return nil
}

// reservedSlugs returns the slugs no entry may take: the first segment of the
// admin path (which also holds the admin API and the preview), the pocket's
// fixed routes, the goth admin pages' segments, every singleton type slug and
// Config.ReservedSlugs. It refuses, as a boot error rather than a mux panic
// later, two routable types with the same public base and a public base in
// the set. Type admin bases are left out of that base check: a type's default
// public base is its plural, which is also its admin base, and the public
// GET /{base}/{slug} does not collide with the admin routes.
func reservedSlugs(cfg Config, registry *content.Registry) ([]string, error) {
	admin, _, _ := strings.Cut(strings.TrimPrefix(cfg.AdminPrefix(), "/"), "/")
	routes := []string{admin}
	routes = append(routes, pocketRouteSlugs...)
	routes = append(routes, gothRouteSlugs...)
	for _, raw := range cfg.ReservedSlugs {
		slug := strings.Trim(raw, "/")
		if !validAdminPath(slug) || strings.Contains(slug, "/") {
			return nil, fmt.Errorf("cms: Config.ReservedSlugs entry %q must be one segment of lowercase letters, digits, '-' and '_': %w", raw, sdk.ErrInvalidInput)
		}
		routes = append(routes, slug)
	}
	var adminBases []string
	for _, t := range registry.Types() {
		if t.Singleton {
			routes = append(routes, t.Slug)
		}
		adminBases = append(adminBases, t.AdminBase())
	}
	bases := map[string]string{}
	for _, t := range registry.Types() {
		pb := t.PublicBase()
		if !t.Routable || pb == "" {
			continue
		}
		if other, dup := bases[pb]; dup {
			return nil, fmt.Errorf("cms: content types %q and %q share the public base /%s: %w", other, t.Slug, pb, sdk.ErrInvalidInput)
		}
		bases[pb] = t.Slug
		if slices.Contains(routes, pb) {
			return nil, fmt.Errorf("cms: content type %q public base /%s is a reserved route segment: %w", t.Slug, pb, sdk.ErrInvalidInput)
		}
	}
	return append(routes, adminBases...), nil
}

// checkPosture validates the admin-gate and mail-transport wiring before
// anything is registered. Zero RuntimeMode is mode-blind: only the
// contradictory acknowledgement is refused.
// AdminPrefix returns the rooted admin path, "/admin" unless AdminPath sets
// another. Register refuses a malformed AdminPath before using it.
func (c Config) AdminPrefix() string {
	p := strings.Trim(c.AdminPath, "/")
	if p == "" {
		p = defaultAdminPath
	}
	return "/" + p
}

// validAdminPath reports whether p (slashes trimmed) is one or more segments
// of lowercase letters, digits, '-' and '_'.
func validAdminPath(p string) bool {
	for _, seg := range strings.Split(strings.Trim(p, "/"), "/") {
		if seg == "" {
			return false
		}
		for _, c := range seg {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
				return false
			}
		}
	}
	return true
}

func checkPosture(cfg Config) error {
	if cfg.AdminPath != "" && !validAdminPath(cfg.AdminPath) {
		return fmt.Errorf("cms: Config.AdminPath %q must be lowercase letters, digits, '-' and '_' in '/'-separated segments: %w", cfg.AdminPath, sdk.ErrInvalidInput)
	}
	if cfg.RuntimeMode != "" {
		if err := environment.ValidateMode(cfg.RuntimeMode); err != nil {
			return fmt.Errorf("cms: Config.RuntimeMode: %w", err)
		}
	}
	if len(cfg.AdminMiddleware) > 0 && cfg.AdminUngatedAcknowledged {
		return ErrAdminAcknowledgedWithMiddleware
	}
	if cfg.RuntimeMode == "" {
		return nil
	}
	if cfg.RuntimeMode.IsProduction() && cfg.AdminUngatedAcknowledged {
		return ErrAdminUngatedRefused
	}
	if _, err := notify.CheckTransport(cfg.RuntimeMode, cfg.Mailer); err != nil {
		return fmt.Errorf("%w: %w", ErrInsecureMailTransport, err)
	}
	return nil
}
