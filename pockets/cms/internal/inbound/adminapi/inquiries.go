package adminapi

import (
	"net/http"
	"time"

	"github.com/gopernicus/gopernicus/pockets/cms/domain/messaging"
	"github.com/gopernicus/gopernicus/sdk/pkg/web"
)

// inquiryJSON is one contact-form inquiry.
type inquiryJSON struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Email     string    `json:"email"`
	Message   string    `json:"message"`
	CreatedAt time.Time `json:"created_at"`
}

// listInquiries answers GET inquiries.
func (h *handlers) listInquiries(w http.ResponseWriter, r *http.Request) {
	qs, err := h.inquiries.ListInquiries(r.Context())
	if err != nil {
		respondError(w, err)
		return
	}
	_ = web.RespondJSONOK(w, collect(qs, func(q messaging.Inquiry) inquiryJSON {
		return inquiryJSON{ID: q.ID, Name: q.Name, Email: q.Email, Message: q.Message, CreatedAt: q.CreatedAt}
	}))
}
