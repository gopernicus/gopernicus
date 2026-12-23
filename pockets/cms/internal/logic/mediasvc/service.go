// Package mediasvc holds the media use-case service, kept internal so it is not
// part of the pocket's public SemVer surface (plan §5/B3). The public domain
// types, AssetRepository, and BlobStore port stay in package media.
package mediasvc

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/gif"  // registers GIF for image.DecodeConfig
	_ "image/jpeg" // registers JPEG for image.DecodeConfig
	_ "image/png"  // registers PNG for image.DecodeConfig
	"io"
	"mime"
	"slices"
	"strings"
	"time"

	"github.com/gopernicus/gopernicus/pockets/cms/domain/media"
	"github.com/gopernicus/gopernicus/sdk"
	"github.com/gopernicus/gopernicus/sdk/pkg/list"
)

// dimensionBytes bounds how much of an upload is kept to read its width and
// height: enough for a JPEG whose frame header sits behind a large EXIF block.
const dimensionBytes = 1 << 20

// Clock returns the current time. Injected so tests can pin timestamps.
type Clock func() time.Time

// UploadPolicy is the upload rule set cms.Register resolves from cms.Config and
// installs with SetUploadPolicy.
type UploadPolicy struct {
	// AllowedMediaTypes lists the media types an upload may carry. Entries and
	// the upload's type are both compared after mime.ParseMediaType, so case
	// and parameters never decide. Empty refuses every upload.
	AllowedMediaTypes []string
}

// MediaService implements the media use cases over asset metadata + a blob
// store. It owns the CMS rules (key generation, validation via NewAsset).
type MediaService struct {
	assets media.AssetRepository
	blobs  media.BlobStore
	// ids is the app-chosen entity-ID strategy (cms.Config.IDs); zero value →
	// default nanoids.
	ids   sdk.IDGenerator
	clock Clock
	// allowed is the parsed upload allow-list (SetUploadPolicy); empty refuses
	// every upload.
	allowed []string
}

// NewService constructs a MediaService. A nil clock defaults to time.Now. ids is
// the app's entity-ID strategy (cms.Config.IDs).
func NewService(assets media.AssetRepository, blobs media.BlobStore, ids sdk.IDGenerator, clock Clock) *MediaService {
	if clock == nil {
		clock = time.Now
	}
	return &MediaService{assets: assets, blobs: blobs, ids: ids, clock: clock}
}

// SetUploadPolicy installs p, replacing any earlier policy. cms.Register calls
// it once, before the routes mount. An entry mime.ParseMediaType rejects wraps
// sdk.ErrInvalidInput and leaves the previous policy in place.
func (s *MediaService) SetUploadPolicy(p UploadPolicy) error {
	allowed := make([]string, 0, len(p.AllowedMediaTypes))
	for _, t := range p.AllowedMediaTypes {
		mt, _, err := mime.ParseMediaType(t)
		if err != nil {
			return fmt.Errorf("allowed media type %q: %w", t, sdk.ErrInvalidInput)
		}
		allowed = append(allowed, mt)
	}
	s.allowed = allowed
	return nil
}

// Upload validates, stores the bytes, and persists the asset metadata. A
// contentType outside the upload policy wraps sdk.ErrInvalidInput with a
// message naming the allowed types.
func (s *MediaService) Upload(ctx context.Context, filename, contentType string, size int64, reader io.Reader) (media.Asset, error) {
	a, err := media.NewAsset(s.ids, filename, contentType, size, s.clock())
	if err != nil {
		return media.Asset{}, err
	}
	if mt, _, err := mime.ParseMediaType(contentType); err != nil || !slices.Contains(s.allowed, mt) {
		return media.Asset{}, fmt.Errorf("unsupported file type; allowed: %s: %w", strings.Join(s.allowed, ", "), sdk.ErrInvalidInput)
	}
	head := &prefixBuffer{max: dimensionBytes}
	if err := s.blobs.Upload(ctx, a.StorageKey, io.TeeReader(reader, head)); err != nil {
		return media.Asset{}, err
	}
	a.Width, a.Height = dimensions(head.Bytes())
	return s.assets.Create(ctx, a)
}

// dimensions reads an image's width and height from its first bytes. It
// knows PNG, JPEG and GIF, plus any format the host registers with the image
// package (a blank import of golang.org/x/image/webp adds WebP). Anything
// else, including a non-image, is 0x0.
func dimensions(head []byte) (int, int) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(head))
	if err != nil {
		return 0, 0
	}
	return cfg.Width, cfg.Height
}

// prefixBuffer keeps the first max bytes written to it and discards the rest,
// always reporting a full write so it never stops the tee it sits behind.
type prefixBuffer struct {
	buf bytes.Buffer
	max int
}

func (p *prefixBuffer) Write(b []byte) (int, error) {
	if room := p.max - p.buf.Len(); room > 0 {
		p.buf.Write(b[:min(room, len(b))])
	}
	return len(b), nil
}

// Bytes returns the kept prefix.
func (p *prefixBuffer) Bytes() []byte { return p.buf.Bytes() }

// GetMany returns the assets with the given ids, keyed by id; absent ids are
// left out.
func (s *MediaService) GetMany(ctx context.Context, ids []string) (map[string]media.Asset, error) {
	return s.assets.GetMany(ctx, ids)
}

// UpdateAlt sets an asset's alt text (trimmed).
func (s *MediaService) UpdateAlt(ctx context.Context, id, alt string) (media.Asset, error) {
	return s.assets.UpdateAlt(ctx, id, strings.TrimSpace(alt))
}

// GetAsset returns the asset metadata with the given id.
func (s *MediaService) GetAsset(ctx context.Context, id string) (media.Asset, error) {
	return s.assets.Get(ctx, id)
}

// ListAssets returns a page of the assets matching q, newest first by default.
func (s *MediaService) ListAssets(ctx context.Context, q media.AssetQuery) (list.Page[media.Asset], error) {
	return s.assets.List(ctx, q)
}

// AllowedMediaTypes returns a copy of the upload allow-list SetUploadPolicy
// installed, each entry as mime.ParseMediaType reads it.
func (s *MediaService) AllowedMediaTypes() []string {
	return slices.Clone(s.allowed)
}

// OpenAsset returns the asset metadata and an open reader for its bytes. The
// caller must close the reader.
func (s *MediaService) OpenAsset(ctx context.Context, id string) (media.Asset, io.ReadCloser, error) {
	a, err := s.assets.Get(ctx, id)
	if err != nil {
		return media.Asset{}, nil, err
	}
	rc, err := s.blobs.Download(ctx, a.StorageKey)
	if err != nil {
		return media.Asset{}, nil, err
	}
	return a, rc, nil
}

// DeleteAsset removes both the bytes and the metadata.
func (s *MediaService) DeleteAsset(ctx context.Context, id string) error {
	a, err := s.assets.Get(ctx, id)
	if err != nil {
		return err
	}
	if err := s.blobs.Delete(ctx, a.StorageKey); err != nil {
		return err
	}
	return s.assets.Delete(ctx, id)
}
