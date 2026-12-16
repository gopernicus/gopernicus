// Package theme is this host's public-site theme for the cms example: the
// pocket's starter theme (pockets/cms/views/base), copied into files/ with
// base.CopyStarter and edited in place — ACME branding in assets/site.css and
// the footer in layout.html. The pocket renders only what files/ says; there is
// no fallback to the starter.
package theme

import (
	"embed"
	"io/fs"

	"github.com/gopernicus/gopernicus/pockets/cms/views/base"
)

//go:embed all:files
var files embed.FS

// FS returns the theme's files.
func FS() fs.FS {
	sub, err := fs.Sub(files, "files")
	if err != nil {
		panic(err) // the embed path is fixed at compile time
	}
	return sub
}

// New parses the theme. Pass the result to cms.Config.Theme and mount its
// AssetHandler at its AssetPrefix.
func New() (*base.Theme, error) {
	return base.New(FS(), base.Options{})
}
