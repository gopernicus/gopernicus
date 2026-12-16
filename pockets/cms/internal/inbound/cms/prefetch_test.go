package cms

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"testing"

	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/media"
	"github.com/gopernicus/gopernicus/sdk"
	"github.com/gopernicus/gopernicus/sdk/pkg/web"
)

// countingMedia counts per-ID and batch asset reads.
type countingMedia struct {
	*fakeMediaSvc
	gets, batches int
	batched       []string
}

func (c *countingMedia) GetAsset(_ context.Context, id string) (media.Asset, error) {
	c.gets++
	return media.Asset{ID: id}, nil
}

func (c *countingMedia) GetMany(_ context.Context, ids []string) (map[string]media.Asset, error) {
	c.batches++
	c.batched = append(c.batched, ids...)
	out := map[string]media.Asset{}
	for _, id := range ids {
		if id != "gone" {
			out[id] = media.Asset{ID: id, Width: 800, Height: 600}
		}
	}
	return out, nil
}

// TestLookup_PrefetchesAPagesReferencesInOneBatch: a single page's image,
// relation and rich-text links load in one GetMany per kind; the theme's
// lookups then read the memo, drafts and missing references stay hidden, and
// nothing falls back to per-ID reads.
func TestLookup_PrefetchesAPagesReferencesInOneBatch(t *testing.T) {
	reg := content.NewRegistry()
	_ = reg.Register(content.ContentType{Slug: "article", Singular: "Article", Plural: "Articles", Templates: []string{"default"}, Routable: true})
	_ = reg.Register(content.ContentType{Slug: "page", Singular: "Page", Plural: "Pages", Templates: []string{"default"}, Hierarchical: true, Routable: true,
		Fields: []content.FieldDef{
			{Key: "hero", Kind: content.KindImage},
			{Key: "missing_image", Kind: content.KindImage},
			{Key: "related", Kind: content.KindRelation, RelTo: "article"},
			{Key: "draft_rel", Kind: content.KindRelation, RelTo: "article"},
			{Key: "intro", Kind: content.KindRichText},
		}})
	for _, typ := range []string{"article", "page"} {
		_ = reg.RegisterTemplate(typ, "default", func(e content.Entry) web.Renderer { return stringRenderer(e.Title) })
	}
	link := func(id string) string {
		return `{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"see","marks":[{"type":"link","attrs":{"entryID":"` + id + `"}}]}]}]}`
	}
	gets, batches := 0, 0
	entries := &fakeEntrySvc{
		getSlugFn: func(_ context.Context, _, slug string) (content.Entry, error) {
			if slug != "about" {
				return content.Entry{}, sdk.ErrNotFound
			}
			return content.Entry{ID: "p1", Type: "page", Slug: "about", Title: "About", Status: content.StatusPublished,
				Body: link("body-link"),
				Fields: content.Fields{
					"hero":          {Kind: content.KindImage, Raw: "img1"},
					"missing_image": {Kind: content.KindImage, Raw: "gone"},
					"related":       {Kind: content.KindRelation, Raw: "rel1"},
					"draft_rel":     {Kind: content.KindRelation, Raw: "draft1"},
					"intro":         {Kind: content.KindRichText, Raw: link("rel1")},
				}}, nil
		},
		getFn: func(_ context.Context, id string) (content.Entry, error) {
			gets++
			return content.Entry{ID: id, Type: "article", Status: content.StatusPublished}, nil
		},
		getManyFn: func(_ context.Context, ids []string) (map[string]content.Entry, error) {
			batches++
			slices.Sort(ids)
			if want := []string{"body-link", "draft1", "rel1"}; !slices.Equal(ids, want) {
				t.Errorf("GetMany ids = %v, want %v (distinct)", ids, want)
			}
			return map[string]content.Entry{
				"rel1":      {ID: "rel1", Type: "article", Slug: "rel", Status: content.StatusPublished},
				"body-link": {ID: "body-link", Type: "article", Slug: "linked", Status: content.StatusPublished},
				"draft1":    {ID: "draft1", Type: "article", Slug: "draft", Status: content.StatusDraft},
			}, nil
		},
	}
	assets := &countingMedia{fakeMediaSvc: &fakeMediaSvc{}}
	last := &Page{}
	r := BuildRouter(reg, entries, &fakeTaxo{}, &fakeMenuSvc{}, assets, &fakeContactSvc{}, nil, slog.New(slog.DiscardHandler), WithTheme(recordingTheme{last}, SiteConfig{}))
	if rec := get(t, r, "/about"); rec.Code != http.StatusOK {
		t.Fatalf("GET /about = %d", rec.Code)
	}
	l := last.Lookup
	if a, ok := l.Asset("img1"); !ok || a.Width != 800 {
		t.Errorf("Asset(img1) = %+v %t", a, ok)
	}
	if _, ok := l.Asset("gone"); ok {
		t.Error("a missing asset resolved")
	}
	if u, ok := l.EntryURL("rel1"); !ok || u != "/articles/rel" {
		t.Errorf("EntryURL(rel1) = %q %t", u, ok)
	}
	if _, ok := l.EntryURL("body-link"); !ok {
		t.Error("the body's link target was not resolved")
	}
	if _, ok := l.Entry("draft1"); ok {
		t.Error("a draft relation resolved")
	}
	if batches != 1 || assets.batches != 1 || gets != 0 || assets.gets != 0 {
		t.Errorf("entry batches %d gets %d; asset batches %d gets %d — want one batch each, no per-ID reads", batches, gets, assets.batches, assets.gets)
	}
	// A reference the prefetch could not see still resolves on its own.
	if _, ok := l.Entry("elsewhere"); !ok || gets != 1 {
		t.Errorf("unprefetched Entry fell back to Get %d times, want 1", gets)
	}
}
