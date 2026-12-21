package cms

import (
	"fmt"
	"net/http"

	"github.com/gopernicus/gopernicus/pockets"
	"github.com/gopernicus/gopernicus/sdk"
	"github.com/gopernicus/gopernicus/sdk/pkg/web"
)

// MountPreview registers GET {adminPrefix}/preview/{id} (adminPrefix is
// cms.Config.AdminPrefix, "/admin" by default) behind adminMW when d.Theme
// is set: the entry as an editor sees it (its pending draft applied, else the
// stored row, in any status) rendered by the public theme with Page.Preview
// set. It never passes through the page cache, and the admin may frame it.
// Without a theme there is nothing to preview with, and nothing is mounted.
// It returns the preview base it mounted ({adminPrefix}/preview, the path an
// entry ID is appended to), or "" when it mounted nothing.
func MountPreview(r pockets.RouteRegistrar, adminPrefix string, d Deps, adminMW []web.Middleware) string {
	if d.Theme == nil {
		return ""
	}
	base := adminPrefix + "/preview"
	pub := NewPublicHandlers(d.Entries, d.Menus, d.Taxo, d.Media, d.Registry, d.Theme, d.Site)
	r.Handle("GET", base+"/{id}", pub.Preview, adminMW...)
	return base
}

// Preview renders the working copy of the entry named by the {id} path value.
func (h *PublicHandlers) Preview(w http.ResponseWriter, r *http.Request) {
	hdr := w.Header()
	hdr.Set("Cache-Control", "no-store")
	hdr.Set("X-Robots-Tag", "noindex")
	hdr.Set("Content-Security-Policy", "frame-ancestors 'self'")
	e, err := h.svc.WorkingCopy(r.Context(), r.PathValue("id"))
	if err != nil {
		h.renderError(w, r, err)
		return
	}
	ct, ok := h.registry.Type(e.Type)
	if !ok {
		h.renderError(w, r, fmt.Errorf("content type %q not registered: %w", e.Type, sdk.ErrNotFound))
		return
	}
	p := h.page(r, PageSingle)
	p.Entry, p.Type, p.Preview = e, ct, true
	p.SEO = entrySEO(p, ct, e)
	p.SEO.NoIndex = true
	prefetch(p, e)
	h.render(w, r, p)
}
