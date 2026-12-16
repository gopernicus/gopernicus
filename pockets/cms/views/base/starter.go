package base

import (
	"embed"
	"io/fs"
	"os"
)

// starterFS is the starter theme: a minimal, accessible, framework-free site
// meant to be copied into a host and edited in place.
//
//go:embed all:starter
var starterFS embed.FS

// Starter returns the starter theme's files. Hosts copy it (CopyStarter) rather
// than render from it: the copy is theirs to edit, and the pocket never falls
// back to the starter at runtime.
func Starter() fs.FS {
	sub, err := fs.Sub(starterFS, "starter")
	if err != nil {
		panic(err) // the embed path is fixed at compile time
	}
	return sub
}

// CopyStarter writes the starter theme into dir, creating it. It refuses to
// overwrite an existing file, so re-running it never clobbers a host's edits.
func CopyStarter(dir string) error {
	return os.CopyFS(dir, Starter())
}
