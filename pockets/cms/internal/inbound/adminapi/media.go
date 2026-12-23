package adminapi

import (
	"bytes"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strconv"
	"time"

	"github.com/gopernicus/gopernicus/pockets/cms/domain/media"
	"github.com/gopernicus/gopernicus/sdk/pkg/list"
	"github.com/gopernicus/gopernicus/sdk/pkg/web"
)

const (
	// multipartMemoryBytes is ParseMultipartForm's in-memory limit; larger
	// files spill to temporary files.
	multipartMemoryBytes = 32 << 20
	// sniffBytes is how much of a file http.DetectContentType considers.
	sniffBytes = 512
)

// assetJSON is one media asset. URL is its public byte endpoint.
type assetJSON struct {
	ID          string    `json:"id"`
	Filename    string    `json:"filename"`
	ContentType string    `json:"content_type"`
	Size        int64     `json:"size"`
	Alt         string    `json:"alt"`
	Width       int       `json:"width"`
	Height      int       `json:"height"`
	URL         string    `json:"url"`
	CreatedAt   time.Time `json:"created_at"`
}

// listMedia answers GET media?q=&limit=&cursor=, newest first. q matches the
// filename (a case-insensitive literal substring).
func (h *handlers) listMedia(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := 0
	if s := q.Get("limit"); s != "" {
		var err error
		if limit, err = strconv.Atoi(s); err != nil || limit < 0 {
			web.RespondJSONError(w, web.ErrBadRequest("limit must be a non-negative integer"))
			return
		}
	}
	page, err := h.media.ListAssets(r.Context(), media.AssetQuery{Request: list.Request{
		Cursor: q.Get("cursor"),
		Limit:  limit,
		Search: q.Get("q"),
	}})
	if err != nil {
		respondError(w, err)
		return
	}
	_ = web.RespondJSONOK(w, list.MapPage(page, toAssetJSON))
}

// uploadMedia answers POST media: a multipart/form-data body with one "file"
// part. The stored content type is sniffed from the bytes, never taken from
// the client, and the media service's upload policy decides what is allowed.
func (h *handlers) uploadMedia(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, h.maxUploadBytes)
	if err := r.ParseMultipartForm(multipartMemoryBytes); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) || errors.Is(err, multipart.ErrMessageTooLarge) {
			web.RespondJSONError(w, web.ErrPayloadTooLarge("upload too large"))
			return
		}
		web.RespondJSONError(w, web.ErrBadRequest("upload malformed"))
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	file, header, err := r.FormFile("file")
	if err != nil {
		web.RespondJSONError(w, web.ErrBadRequest("the upload needs a file part named \"file\""))
		return
	}
	defer file.Close()

	head := make([]byte, sniffBytes)
	n, err := io.ReadFull(file, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		respondError(w, err)
		return
	}
	head = head[:n]
	contentType, _, err := mime.ParseMediaType(http.DetectContentType(head))
	if err != nil {
		contentType = "application/octet-stream"
	}
	a, err := h.media.Upload(r.Context(), header.Filename, contentType, header.Size, io.MultiReader(bytes.NewReader(head), file))
	if err != nil {
		respondError(w, err)
		return
	}
	_ = web.RespondJSONCreated(w, toAssetJSON(a))
}

// getMedia answers GET media/{id}.
func (h *handlers) getMedia(w http.ResponseWriter, r *http.Request) {
	a, err := h.media.GetAsset(r.Context(), r.PathValue("id"))
	if err != nil {
		respondError(w, err)
		return
	}
	_ = web.RespondJSONOK(w, toAssetJSON(a))
}

// assetInput is an asset edit: the alt text (the bytes are immutable; upload
// a new asset to replace them).
type assetInput struct {
	Alt string `json:"alt"`
}

// updateMedia answers PUT media/{id}.
func (h *handlers) updateMedia(w http.ResponseWriter, r *http.Request) {
	in, err := web.DecodeJSON[assetInput](r)
	if err != nil {
		web.RespondJSONError(w, web.ErrValidation(err))
		return
	}
	a, err := h.media.UpdateAlt(r.Context(), r.PathValue("id"), in.Alt)
	if err != nil {
		respondError(w, err)
		return
	}
	_ = web.RespondJSONOK(w, toAssetJSON(a))
}

// deleteMedia answers DELETE media/{id}.
func (h *handlers) deleteMedia(w http.ResponseWriter, r *http.Request) {
	if err := h.media.DeleteAsset(r.Context(), r.PathValue("id")); err != nil {
		respondError(w, err)
		return
	}
	web.RespondNoContent(w)
}

// toAssetJSON converts an asset for the admin.
func toAssetJSON(a media.Asset) assetJSON {
	return assetJSON{ID: a.ID, Filename: a.Filename, ContentType: a.ContentType, Size: a.Size, Alt: a.Alt, Width: a.Width, Height: a.Height, URL: "/media/" + a.ID + "/file", CreatedAt: a.CreatedAt}
}
