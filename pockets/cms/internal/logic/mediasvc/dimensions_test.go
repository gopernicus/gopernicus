package mediasvc

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"

	"github.com/gopernicus/gopernicus/sdk"
)

// encoded returns a w×h image in the named format.
func encoded(t *testing.T, format string, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var buf bytes.Buffer
	var err error
	switch format {
	case "png":
		err = png.Encode(&buf, img)
	case "jpeg":
		err = jpeg.Encode(&buf, img, nil)
	case "gif":
		err = gif.Encode(&buf, img, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestUpload_RecordsDimensions(t *testing.T) {
	ctx := context.Background()
	svc := NewService(newFakeAssets(), newMemBlobs(), sdk.IDGenerator{}, nil)
	if err := svc.SetUploadPolicy(UploadPolicy{AllowedMediaTypes: []string{"image/png", "image/jpeg", "image/gif", "image/webp", "application/pdf"}}); err != nil {
		t.Fatal(err)
	}
	// A JPEG whose frame header sits past a 300 KiB APP segment block: the
	// dimension prefix must reach it.
	bigJPEG := encoded(t, "jpeg", 40, 30)
	var padded bytes.Buffer
	padded.Write(bigJPEG[:2]) // SOI
	for range 5 {
		seg := make([]byte, 60<<10)
		padded.Write([]byte{0xFF, 0xE1, byte((len(seg) + 2) >> 8), byte(len(seg) + 2)})
		padded.Write(seg)
	}
	padded.Write(bigJPEG[2:])

	for _, tc := range []struct {
		name, ctype string
		data        []byte
		w, h        int
	}{
		{"png", "image/png", encoded(t, "png", 320, 200), 320, 200},
		{"jpeg", "image/jpeg", encoded(t, "jpeg", 64, 48), 64, 48},
		{"gif", "image/gif", encoded(t, "gif", 10, 7), 10, 7},
		{"jpeg behind large metadata", "image/jpeg", padded.Bytes(), 40, 30},
		// WebP decodes only when the host registers it (golang.org/x/image/webp).
		{"webp unregistered", "image/webp", []byte("RIFF\x1a\x00\x00\x00WEBPVP8 "), 0, 0},
		{"pdf", "application/pdf", []byte("%PDF-1.7\n"), 0, 0},
	} {
		a, err := svc.Upload(ctx, tc.name+".bin", tc.ctype, int64(len(tc.data)), bytes.NewReader(tc.data))
		if err != nil {
			t.Fatalf("%s: Upload: %v", tc.name, err)
		}
		if a.Width != tc.w || a.Height != tc.h {
			t.Errorf("%s: dimensions = %dx%d, want %dx%d", tc.name, a.Width, a.Height, tc.w, tc.h)
		}
	}
}

func TestUpload_StoresEveryByteBeyondTheDimensionPrefix(t *testing.T) {
	ctx := context.Background()
	blobs := newMemBlobs()
	svc := NewService(newFakeAssets(), blobs, sdk.IDGenerator{}, nil)
	if err := svc.SetUploadPolicy(UploadPolicy{AllowedMediaTypes: []string{"application/pdf"}}); err != nil {
		t.Fatal(err)
	}
	data := bytes.Repeat([]byte("x"), dimensionBytes*2+17)
	a, err := svc.Upload(ctx, "big.pdf", "application/pdf", int64(len(data)), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if got := blobs.data[a.StorageKey]; !bytes.Equal(got, data) {
		t.Errorf("stored %d bytes, want %d", len(got), len(data))
	}
}

func TestUpdateAlt_Trims(t *testing.T) {
	ctx := context.Background()
	assets := newFakeAssets()
	svc := NewService(assets, newMemBlobs(), sdk.IDGenerator{}, nil)
	if err := svc.SetUploadPolicy(UploadPolicy{AllowedMediaTypes: []string{"image/png"}}); err != nil {
		t.Fatal(err)
	}
	a, err := svc.Upload(ctx, "a.png", "image/png", 3, bytes.NewReader([]byte("png")))
	if err != nil {
		t.Fatal(err)
	}
	got, err := svc.UpdateAlt(ctx, a.ID, "  A red dot  ")
	if err != nil || got.Alt != "A red dot" {
		t.Fatalf("UpdateAlt = %+v, %v", got, err)
	}
}
