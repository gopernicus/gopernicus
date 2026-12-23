package main

import (
	"errors"
	"io/fs"
	"os"
	"testing/fstest"

	"github.com/gopernicus/gopernicus/examples/cms/pockets/cms/inbound/theme"
	"github.com/gopernicus/gopernicus/pockets"
	"github.com/gopernicus/gopernicus/pockets/cms"
	"github.com/gopernicus/gopernicus/pockets/cms/domain/content"
	"github.com/gopernicus/gopernicus/pockets/cms/views/base"
	"github.com/gopernicus/gopernicus/sdk/pkg/environment"
)

// showcaseBlockTemplates render the showcase blocks on the public site. They
// join the theme only when the showcase is on, so the demo theme's own files
// stay as they are.
var showcaseBlockTemplates = map[string]string{
	"blocks/callout.html": `<aside class="callout"><h2>{{.Data.String "title"}}</h2></aside>`,
	"blocks/section.html": `<section><h2>{{.Data.String "heading"}}</h2>{{.Blocks (.Data.Blocks "content")}}</section>`,
}

// studio is the development wiring for the React admin
// (pockets/cms/admin/packages/cms-admin): with CMS_ADMIN_DIST set to a built
// admin directory, cms.AdminHandler serves it at the admin path (set
// CMS_ADMIN_PATH=studio to keep it clear of the goth admin pages at /admin).
// CMS_ADMIN_SHOWCASE=1 adds a "showcase" type with a field of every core kind
// and two blocks, served under /showcase/{slug}, for the admin's browser
// tests. CMS_ADMIN_NO_WORKING_COPY=1 leaves the drafts and revisions
// unwired, for the admin's browser tests of a host without a working copy.
// Development only.
type studio struct {
	dist          string
	showcase      bool
	noWorkingCopy bool
}

// newStudio reads the switches; it refuses any in production.
func newStudio(mode environment.Mode) (studio, error) {
	s := studio{
		dist:          os.Getenv("CMS_ADMIN_DIST"),
		showcase:      os.Getenv("CMS_ADMIN_SHOWCASE") == "1",
		noWorkingCopy: os.Getenv("CMS_ADMIN_NO_WORKING_COPY") == "1",
	}
	if (s.dist != "" || s.showcase || s.noWorkingCopy) && mode.IsProduction() {
		return studio{}, errors.New("CMS_ADMIN_DIST, CMS_ADMIN_SHOWCASE and CMS_ADMIN_NO_WORKING_COPY are development-only")
	}
	return s, nil
}

// repositories drops the working copy from repos when that switch is on.
func (s studio) repositories(repos cms.Repositories) cms.Repositories {
	if s.noWorkingCopy {
		repos.Drafts, repos.Revisions = nil, nil
	}
	return repos
}

// theme parses the site theme, with the showcase block templates when the
// showcase is on.
func (s studio) theme() (*base.Theme, error) {
	if !s.showcase {
		return theme.New()
	}
	files := fstest.MapFS{}
	err := fs.WalkDir(theme.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(theme.FS(), p)
		files[p] = &fstest.MapFile{Data: data}
		return err
	})
	if err != nil {
		return nil, err
	}
	for name, src := range showcaseBlockTemplates {
		files[name] = &fstest.MapFile{Data: []byte(src)}
	}
	return base.New(files, base.Options{})
}

// configure adds the showcase type and blocks to cfg when the showcase is on.
func (s studio) configure(cfg *cms.Config) {
	if !s.showcase {
		return
	}
	cfg.Blocks = append(cfg.Blocks, showcaseBlocks()...)
	cfg.Types = append(cfg.Types, showcaseType())
}

// mount serves the built admin at the admin path when CMS_ADMIN_DIST is set.
func (s studio) mount(m pockets.Mount, cfg cms.Config) error {
	if s.dist == "" {
		return nil
	}
	h, err := cms.AdminHandler(os.DirFS(s.dist), cms.AdminHandlerOptions{})
	if err != nil {
		return err
	}
	cms.MountAdmin(m, cfg, h)
	return nil
}

func showcaseBlocks() []content.BlockDef {
	return []content.BlockDef{
		{Type: "callout", Label: "Callout", Help: "A highlighted note", Fields: []content.FieldDef{
			{Key: "title", Label: "Title", Kind: content.KindText, Required: true},
			{Key: "body", Label: "Body", Kind: content.KindRichText},
		}},
		{Type: "section", Label: "Section", Help: "A heading over nested blocks", Fields: []content.FieldDef{
			{Key: "heading", Label: "Heading", Kind: content.KindText},
			{Key: "content", Label: "Content", Kind: content.KindBlocks, Blocks: []string{"callout"}},
		}},
	}
}

func showcaseType() content.ContentType {
	return content.ContentType{
		Slug: "showcase", Singular: "Showcase", Plural: "Showcases", Routable: true, RoutePrefix: "showcase",
		Templates: []string{"default", "wide"},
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
