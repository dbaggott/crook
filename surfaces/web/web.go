// Package web holds the files of the web app, which `crook serve` answers
// with: one build of crook carries one copy of it.
package web

import (
	"embed"
	"io/fs"

	herdrmod "github.com/dbaggott/crook/surfaces/herdr-mod"
)

//go:embed index.html style.css app.js icons.js page.js sw.js crook.webmanifest *.png
var own embed.FS

// Files is the web app, at the root of the file system. Its card logic is the
// Herdr mod's own inbox.js.
var Files fs.FS = files{}

type files struct{}

func (files) Open(name string) (fs.File, error) {
	if name == "inbox.js" {
		return herdrmod.Files.Open(name)
	}
	return own.Open(name)
}
