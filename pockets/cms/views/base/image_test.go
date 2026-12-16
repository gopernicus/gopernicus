package base_test

import (
	"testing"

	"github.com/gopernicus/gopernicus/pockets/cms"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/media"
	"github.com/gopernicus/gopernicus/pockets/cms/views/base"
)

// assetLookup knows two assets: one with dimensions, one without.
type assetLookup struct{ stubLookup }

func (assetLookup) Asset(id string) (media.Asset, bool) {
	switch id {
	case "sized":
		return media.Asset{ID: id, Alt: `A "quoted" <alt>`, Width: 1600, Height: 900}, true
	case "unsized":
		return media.Asset{ID: id, Alt: "doc"}, true
	}
	return media.Asset{}, false
}

func TestImageEmitsKnownDimensions(t *testing.T) {
	v := base.View{Page: cms.Page{Lookup: assetLookup{}}}
	for _, tc := range []struct {
		got, want string
	}{
		{string(v.Image("sized")), `<img src="/media/sized/file" alt="A &#34;quoted&#34; &lt;alt&gt;" width="1600" height="900" loading="lazy" decoding="async">`},
		{string(v.HeroImage("sized")), `<img src="/media/sized/file" alt="A &#34;quoted&#34; &lt;alt&gt;" width="1600" height="900" fetchpriority="high">`},
		{string(v.Image("unsized")), `<img src="/media/unsized/file" alt="doc" loading="lazy" decoding="async">`},
		{string(v.Image("absent")), ``},
		{string(v.Image("")), ``},
	} {
		if tc.got != tc.want {
			t.Errorf("got  %s\nwant %s", tc.got, tc.want)
		}
	}
}
