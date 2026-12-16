package cms

import (
	"context"
	"errors"
	"net/http"

	"github.com/gopernicus/gopernicus/pockets/cms/domain/messaging"
	"github.com/gopernicus/gopernicus/sdk"
	"github.com/gopernicus/gopernicus/sdk/pkg/web"
)

// messagingService is the narrow surface the contact handlers consume.
type messagingService interface {
	Submit(ctx context.Context, name, email, message string) (messaging.Inquiry, error)
	ListInquiries(ctx context.Context) ([]messaging.Inquiry, error)
}

// ContactHandlers holds the public contact form (rendered through the Theme,
// via pub) + the admin inquiry list (rendered through views).
type ContactHandlers struct {
	svc   messagingService
	pub   *PublicHandlers
	views Views
}

// NewContactHandlers constructs the contact handlers over svc, the public
// handlers (for themed pages) and the admin HTML port (nil when no admin).
func NewContactHandlers(svc messagingService, pub *PublicHandlers, views Views) *ContactHandlers {
	return &ContactHandlers{svc: svc, pub: pub, views: views}
}

// Form renders the public contact form.
func (h *ContactHandlers) Form(w http.ResponseWriter, r *http.Request) {
	h.pub.render(w, r, h.pub.page(r, PageContact))
}

// Submit handles a contact-form submission.
func (h *ContactHandlers) Submit(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		h.renderPublicError(w, r, err)
		return
	}
	model := ContactModel{
		Name:    r.PostForm.Get("name"),
		Email:   r.PostForm.Get("email"),
		Message: r.PostForm.Get("message"),
	}

	if _, err := h.svc.Submit(r.Context(), model.Name, model.Email, model.Message); err != nil {
		if errors.Is(err, sdk.ErrInvalidInput) {
			model.FormError = err.Error()
			p := h.pub.page(r, PageContact)
			p.Status, p.Contact = http.StatusBadRequest, model
			h.pub.render(w, r, p)
			return
		}
		// Inquiry may still be persisted (notification failure); surface a 500.
		h.renderPublicError(w, r, err)
		return
	}
	h.pub.render(w, r, h.pub.page(r, PageContactThanks))
}

// Inquiries renders the admin list of received inquiries.
func (h *ContactHandlers) Inquiries(w http.ResponseWriter, r *http.Request) {
	items, err := h.svc.ListInquiries(r.Context())
	if err != nil {
		h.renderError(w, r, err)
		return
	}
	web.Render(r.Context(), w, http.StatusOK, h.views.InquiriesList(items))
}

func (h *ContactHandlers) renderError(w http.ResponseWriter, r *http.Request, err error) {
	mapped := web.ErrFromDomain(err)
	if mapped.Status >= http.StatusInternalServerError {
		web.RecordError(w, err)
	}
	web.Render(r.Context(), w, mapped.Status, h.views.AdminError(mapped.Status, mapped.Message))
}

// renderPublicError renders through the public error view: a public route must
// not render the admin chrome, which would leak the admin navigation.
func (h *ContactHandlers) renderPublicError(w http.ResponseWriter, r *http.Request, err error) {
	h.pub.renderError(w, r, err)
}
