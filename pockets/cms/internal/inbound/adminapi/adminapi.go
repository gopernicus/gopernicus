// Package adminapi is the cms admin JSON API: the server half of the
// goth-free admin. The React admin (and any host-written admin) talks only to
// these routes, mounted under Deps.Prefix (default Prefix) behind the host's
// admin gate.
//
// Every route is guarded, outermost first, by cross-origin protection
// (net/http.CrossOriginProtection: Sec-Fetch-Site, or Origin against Host) and,
// on unsafe methods, by a body rule: application/json, or multipart/form-data
// on the one upload route. A cross-site form can neither reach a handler nor
// smuggle a body. A request with no body AND no Content-Type header (a plain
// fetch DELETE or publish POST) passes the body rule: there is no body to
// smuggle, and an HTML form always sends a Content-Type, so form-born requests
// stay refused even when empty. Such a bodiless, untyped unsafe request relies
// on cross-origin protection alone: the content-type rule no longer backs it.
// The gap is negligible, since only legacy browsers omit both Sec-Fetch-Site
// and Origin, and the admin gate still applies. Then the host's
// AdminMiddleware runs, then
// (when the page cache can delete by prefix) the purge that drops cached public
// pages after every successful write, then the handler.
package adminapi

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/gopernicus/gopernicus/pockets"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/media"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/menus"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/messaging"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/taxonomy"
	"github.com/gopernicus/gopernicus/pockets/cms/internal/logic/entrysvc"
	"github.com/gopernicus/gopernicus/pockets/cms/internal/logic/taxonomysvc"
	"github.com/gopernicus/gopernicus/sdk"
	"github.com/gopernicus/gopernicus/sdk/capabilities/cacher"
	"github.com/gopernicus/gopernicus/sdk/pkg/list"
	"github.com/gopernicus/gopernicus/sdk/pkg/web"
)

const (
	// Prefix is where the admin API mounts by default (Deps.Prefix unset).
	Prefix = "/admin/api"

	// ContractVersion is the admin API contract the schema endpoint reports.
	// Admin clients check it at startup: a major mismatch blocks, a minor
	// drift warns.
	ContractVersion = "0.9"

	// maxEntryBodyBytes bounds an entry write's JSON. The registry caps each
	// field value at content.MaxFieldValueBytes; this leaves room for several.
	maxEntryBodyBytes = 4 << 20

	// defaultMaxUploadBytes caps an upload when Deps.MaxUploadBytes is zero.
	defaultMaxUploadBytes = 32 << 20

	// pagePrefix is the key prefix cacher.Pages documents for its entries.
	pagePrefix = "page:"

	mediaTypeJSON      = "application/json"
	mediaTypeMultipart = "multipart/form-data"
)

// entryService is the slice of the entry service the admin API uses.
type entryService interface {
	Create(ctx context.Context, typeSlug string, in entrysvc.Input) (content.Entry, error)
	Edit(ctx context.Context, id string, in entrysvc.Input) (content.Entry, error)
	Get(ctx context.Context, id string) (content.Entry, error)
	GetSingleton(ctx context.Context, typeSlug string) (content.Entry, error)
	Delete(ctx context.Context, id string) error
	ListWithDrafts(ctx context.Context, q content.EntryQuery) (list.Page[entrysvc.ListedEntry], error)
	ListPending(ctx context.Context, q content.DraftQuery) (list.Page[entrysvc.ListedEntry], error)
	PublishIfUnchanged(ctx context.Context, id string, expected time.Time) (content.Entry, error)
	Unpublish(ctx context.Context, id string) (content.Entry, error)
	SetTerms(ctx context.Context, entryID string, termIDs []string) error

	HasWorkingCopy() bool
	SaveDraft(ctx context.Context, id string, in entrysvc.Input, termIDs []string, expected time.Time) (entrysvc.Draft, error)
	GetDraft(ctx context.Context, id string) (entrysvc.Draft, error)
	DiscardDraft(ctx context.Context, id string, expected time.Time) error
}

// termService is the slice of the taxonomy service the admin API uses.
type termService interface {
	CreateTerm(ctx context.Context, kind taxonomy.Kind, in taxonomysvc.TermInput) (taxonomy.Term, error)
	GetTerm(ctx context.Context, id string) (taxonomy.Term, error)
	ListTerms(ctx context.Context, kind taxonomy.Kind) ([]taxonomy.Term, error)
	EditTerm(ctx context.Context, id string, in taxonomysvc.TermInput) (taxonomy.Term, error)
	DeleteTerm(ctx context.Context, id string) error
}

// menuService is the slice of the menus service the admin API uses.
type menuService interface {
	CreateMenu(ctx context.Context, name string) (menus.Menu, error)
	GetMenu(ctx context.Context, id string) (menus.Menu, error)
	ListMenus(ctx context.Context) ([]menus.Menu, error)
	RenameMenu(ctx context.Context, id, name string) (menus.Menu, error)
	DeleteMenu(ctx context.Context, id string) error
	Items(ctx context.Context, menuID string) ([]menus.MenuItem, error)
	AddMenuItem(ctx context.Context, menuID, label, url, parentID string, position int) (menus.MenuItem, error)
	GetMenuItem(ctx context.Context, id string) (menus.MenuItem, error)
	EditMenuItem(ctx context.Context, id, label, url, parentID string, position int) (menus.MenuItem, error)
	RemoveMenuItem(ctx context.Context, id string) error
}

// mediaService is the slice of the media service the admin API uses.
type mediaService interface {
	Upload(ctx context.Context, filename, contentType string, size int64, reader io.Reader) (media.Asset, error)
	GetAsset(ctx context.Context, id string) (media.Asset, error)
	ListAssets(ctx context.Context, q media.AssetQuery) (list.Page[media.Asset], error)
	AllowedMediaTypes() []string
	UpdateAlt(ctx context.Context, id, alt string) (media.Asset, error)
	DeleteAsset(ctx context.Context, id string) error
}

// inquiryService is the slice of the messaging service the admin API uses.
type inquiryService interface {
	ListInquiries(ctx context.Context) ([]messaging.Inquiry, error)
}

// Deps are what the admin API needs.
type Deps struct {
	// Prefix is the rooted path the API mounts under (cms.Config.AdminPrefix
	// + "/api"); empty selects Prefix.
	Prefix    string
	Registry  *content.Registry
	Entries   entryService
	Terms     termService
	Menus     menuService
	Media     mediaService
	Inquiries inquiryService
	// MaxUploadBytes caps a media upload's request body; zero selects 32 MiB.
	MaxUploadBytes int64
	// PageCache is the public page cache. When it can delete by prefix, every
	// successful write drops the cached pages; otherwise they age out by TTL.
	PageCache cacher.Storer
	// Logger reports purge failures; nil discards them.
	Logger *slog.Logger
	// PreviewPath is the preview base the host mounted (cms MountPreview's
	// {adminPrefix}/preview; it needs a Theme), "" when there is none. GET
	// schema tells the admin through capabilities.preview and preview_path.
	PreviewPath string
	// PublicRoutes reports that the public entry routes are mounted (a Theme
	// or Views); without them an entry has no url.
	PublicRoutes bool
}

// Mount registers the admin API on r. adminMW is the host's admin gate; the
// caller mounts the API only when the admin is enabled (deny-by-absence).
func Mount(r pockets.RouteRegistrar, d Deps, adminMW []web.Middleware) {
	if d.MaxUploadBytes == 0 {
		d.MaxUploadBytes = defaultMaxUploadBytes
	}
	prefix := d.Prefix
	if prefix == "" {
		prefix = Prefix
	}
	h := &handlers{
		registry: d.Registry, entries: d.Entries, terms: d.Terms, menus: d.Menus,
		media: d.Media, inquiries: d.Inquiries, maxUploadBytes: d.MaxUploadBytes,
		previewPath: d.PreviewPath, publicRoutes: d.PublicRoutes,
	}
	inner := slices.Clone(adminMW)
	if p := newPurger(d.PageCache, d.Logger); p != nil {
		inner = append(inner, p.middleware)
	}
	jsonMW := append([]web.Middleware{guard(mediaTypeJSON)}, inner...)
	uploadMW := append([]web.Middleware{guard(mediaTypeMultipart)}, inner...)
	handle := func(method, path string, fn http.HandlerFunc) {
		r.Handle(method, prefix+path, fn, jsonMW...)
	}
	// A draft write changes nothing the public sees, so it skips the purge:
	// autosave would otherwise empty the page cache every few seconds.
	draftMW := append([]web.Middleware{guard(mediaTypeJSON)}, slices.Clone(adminMW)...)

	handle("GET", "/schema", h.schema)

	handle("GET", "/entries", h.listEntries)
	handle("POST", "/entries", h.createEntry)
	handle("GET", "/entries/{id}", h.getEntry)
	handle("PUT", "/entries/{id}", h.updateEntry)
	handle("DELETE", "/entries/{id}", h.deleteEntry)
	handle("POST", "/entries/{id}/publish", h.publishEntry)
	handle("POST", "/entries/{id}/unpublish", h.unpublishEntry)
	if d.Entries.HasWorkingCopy() {
		for _, m := range []struct {
			method string
			fn     http.HandlerFunc
		}{{"GET", h.getDraft}, {"PUT", h.putDraft}, {"DELETE", h.deleteDraft}} {
			r.Handle(m.method, prefix+"/entries/{id}/draft", m.fn, draftMW...)
		}
	}

	handle("GET", "/singletons/{type}", h.getSingleton)
	handle("PUT", "/singletons/{type}", h.putSingleton)

	handle("GET", "/terms", h.listTerms)
	handle("POST", "/terms", h.createTerm)
	handle("GET", "/terms/{id}", h.getTerm)
	handle("PUT", "/terms/{id}", h.updateTerm)
	handle("DELETE", "/terms/{id}", h.deleteTerm)

	handle("GET", "/menus", h.listMenus)
	handle("POST", "/menus", h.createMenu)
	handle("GET", "/menus/{id}", h.getMenu)
	handle("PUT", "/menus/{id}", h.renameMenu)
	handle("DELETE", "/menus/{id}", h.deleteMenu)
	handle("POST", "/menus/{id}/items", h.addMenuItem)
	handle("PUT", "/menu-items/{id}", h.updateMenuItem)
	handle("DELETE", "/menu-items/{id}", h.deleteMenuItem)

	handle("GET", "/media", h.listMedia)
	r.Handle("POST", prefix+"/media", h.uploadMedia, uploadMW...)
	handle("GET", "/media/{id}", h.getMedia)
	handle("PUT", "/media/{id}", h.updateMedia)
	handle("DELETE", "/media/{id}", h.deleteMedia)

	handle("GET", "/inquiries", h.listInquiries)
}

// handlers holds the admin API's dependencies.
type handlers struct {
	registry       *content.Registry
	entries        entryService
	terms          termService
	menus          menuService
	media          mediaService
	inquiries      inquiryService
	maxUploadBytes int64
	previewPath    string
	publicRoutes   bool
}

// guard refuses cross-origin browser requests and, on unsafe methods, any
// request whose media type is not want, unless it is bodiless with no
// Content-Type at all. Both answer JSON errors.
func guard(want string) web.Middleware {
	cop := http.NewCrossOriginProtection()
	cop.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		web.RespondJSONError(w, web.ErrForbidden("cross-origin request refused"))
	}))
	return func(next http.Handler) http.Handler {
		return cop.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !safeMethod(r.Method) && !bodilessUntyped(r) && mediaType(r.Header.Get("Content-Type")) != want {
				web.RespondJSONError(w, web.NewError(http.StatusUnsupportedMediaType, "request content type must be "+want))
				return
			}
			next.ServeHTTP(w, r)
		}))
	}
}

// purger drops cached public pages after a successful admin write. Menus and
// settings appear on every page, so it clears the whole page cache rather
// than guessing which pages a write touched.
type purger struct {
	cache cacher.PrefixDeleter
	log   *slog.Logger
}

// newPurger returns a purger over store, or nil when store is nil or cannot
// delete by prefix.
func newPurger(store cacher.Storer, log *slog.Logger) *purger {
	pd, ok := store.(cacher.PrefixDeleter)
	if !ok || pd == nil {
		return nil
	}
	return &purger{cache: pd, log: log}
}

// middleware purges after an unsafe request that succeeded.
func (p *purger) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if safeMethod(r.Method) {
			next.ServeHTTP(w, r)
			return
		}
		rec := web.NewStatusRecorder(w)
		next.ServeHTTP(rec, r)
		if s := rec.Status(); s < 200 || s >= 300 {
			return
		}
		// The response is already written; the purge must not depend on the
		// client staying connected.
		if err := p.cache.DeletePrefix(context.WithoutCancel(r.Context()), pagePrefix); err != nil && p.log != nil {
			p.log.WarnContext(r.Context(), "cms admin api: page cache purge failed; pages refresh when their TTL expires", "error", err)
		}
	})
}

// safeMethod reports whether m changes nothing (and so carries no body rule).
func safeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

// bodilessUntyped reports a request that carries no body and no Content-Type
// header. The server sets Body to http.NoBody only for a known zero length, so
// a chunked or unknown-length body never qualifies.
func bodilessUntyped(r *http.Request) bool {
	_, typed := r.Header["Content-Type"]
	return !typed && r.ContentLength == 0 && len(r.TransferEncoding) == 0 && (r.Body == nil || r.Body == http.NoBody)
}

// mediaType returns a Content-Type header's media type, or "" when it does
// not parse.
func mediaType(contentType string) string {
	mt, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return ""
	}
	return mt
}

// respondError writes err as JSON. A field refusal (*sdk.ValidationError)
// answers the sdk's 400 body with fields[{field, code, message}], so the editor
// can mark the field. Any other invalid-input error keeps its message (minus
// the sentinel's suffix): the text names schema keys and rules the gated admin
// already sees in GET schema. Every other error gets the sdk's generic mapping.
func respondError(w http.ResponseWriter, err error) {
	var ve *sdk.ValidationError
	if errors.As(err, &ve) && len(ve.Violations) > 0 {
		web.RespondJSONDomainError(w, err)
		return
	}
	if errors.Is(err, sdk.ErrInvalidInput) {
		msg := strings.TrimSuffix(err.Error(), ": "+sdk.ErrInvalidInput.Error())
		web.RespondJSONDomainError(w, web.NewSafeDomainError(web.ErrBadRequest(msg), err))
		return
	}
	web.RespondJSONDomainError(w, err)
}
