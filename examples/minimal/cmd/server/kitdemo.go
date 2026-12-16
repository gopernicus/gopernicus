package main

import (
	"errors"
	"net/http"
	"os"

	"github.com/gopernicus/gopernicus/pockets"
	"github.com/gopernicus/gopernicus/pockets/cms"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/sdk/capabilities/filestorage"
	"github.com/gopernicus/gopernicus/sdk/pkg/environment"
)

// kitDemoAdminPath roots the goth-free admin in the kit demo, so it does not
// collide with the goth admin pages at /admin.
const kitDemoAdminPath = "studio"

// kitDemo is the CMS_KIT_DEMO=1 proof host for the admin kit
// (pockets/cms/admin/packages/cms-admin-kit): a "showcase" type with a field of
// every core kind, two blocks (one nesting the other), media on a scratch disk
// directory, and the admin JSON API at /studio/api. With CMS_ADMIN_DIST set to
// a built admin directory, cms.AdminHandler serves it at /studio under the
// admin's strict CSP. Development only.
type kitDemo struct {
	dist string
}

// newKitDemo reads the demo switches; ok is false when CMS_KIT_DEMO is unset.
func newKitDemo(mode environment.Mode) (kitDemo, bool, error) {
	if os.Getenv("CMS_KIT_DEMO") != "1" {
		return kitDemo{}, false, nil
	}
	if mode.IsProduction() {
		return kitDemo{}, false, errors.New("CMS_KIT_DEMO is development-only")
	}
	return kitDemo{dist: os.Getenv("CMS_ADMIN_DIST")}, true, nil
}

// configure adds the demo schema, admin path and media store to cfg.
func (d kitDemo) configure(cfg *cms.Config) error {
	dir, err := os.MkdirTemp("", "cms-kit-media-")
	if err != nil {
		return err
	}
	blobs, err := filestorage.NewDisk(dir)
	if err != nil {
		return err
	}
	cfg.Blobs = blobs
	cfg.AdminPath = kitDemoAdminPath
	cfg.Blocks = append(cfg.Blocks, kitDemoBlocks()...)
	cfg.Types = append(cfg.Types, kitDemoType())
	return nil
}

// mount serves the built admin at the admin path when CMS_ADMIN_DIST is set.
func (d kitDemo) mount(m pockets.Mount, cfg cms.Config) error {
	if d.dist == "" {
		return nil
	}
	h, err := cms.AdminHandler(os.DirFS(d.dist), cms.AdminHandlerOptions{})
	if err != nil {
		return err
	}
	base := cfg.AdminPrefix()
	m.Router.Handle(http.MethodGet, base+"/{path...}", http.StripPrefix(base, h).ServeHTTP)
	return nil
}

func kitDemoBlocks() []content.BlockDef {
	return []content.BlockDef{
		{Type: "callout", Label: "Callout", Help: "A highlighted note", Fields: []content.FieldDef{
			{Key: "title", Label: "Title", Kind: content.KindText, Required: true},
			{Key: "body", Label: "Body", Kind: content.KindRichText},
			{Key: "link", Label: "Link", Kind: content.KindLink},
			{Key: "image", Label: "Image", Kind: content.KindImage},
		}},
		{Type: "section", Label: "Section", Help: "A heading over nested blocks", Fields: []content.FieldDef{
			{Key: "heading", Label: "Heading", Kind: content.KindText},
			{Key: "content", Label: "Content", Kind: content.KindBlocks, Blocks: []string{"callout"}},
		}},
	}
}

func kitDemoType() content.ContentType {
	return content.ContentType{
		Slug: "showcase", Singular: "Showcase", Plural: "Showcases",
		Fields: []content.FieldDef{
			{Key: "tagline", Label: "Tagline", Kind: content.KindText, Help: "One line under the title"},
			{Key: "intro", Label: "Intro", Kind: content.KindRichText},
			{Key: "rating", Label: "Rating", Kind: content.KindNumber},
			{Key: "featured", Label: "Featured", Kind: content.KindBool},
			{Key: "starts", Label: "Starts", Kind: content.KindDate},
			{Key: "hero", Label: "Hero image", Kind: content.KindImage},
			{Key: "related", Label: "Related page", Kind: content.KindRelation, RelTo: "page"},
			{Key: "cta", Label: "Call to action", Kind: content.KindLink},
			{Key: "tone", Label: "Tone", Kind: content.KindSelect, Options: []content.Option{{Value: "calm", Label: "Calm"}, {Value: "bold", Label: "Bold"}}},
			{Key: "faq", Label: "FAQ", Kind: content.KindList, Fields: []content.FieldDef{
				{Key: "question", Label: "Question", Kind: content.KindText, Required: true},
				{Key: "answer", Label: "Answer", Kind: content.KindRichText},
			}},
			{Key: "layout", Label: "Layout", Kind: content.KindBlocks},
		},
	}
}
