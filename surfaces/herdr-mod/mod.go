// Package herdrmod holds the files of the Herdr mod that Herdr loads, for
// `crook setup` to write out: one build of crook carries one copy of the mod.
package herdrmod

import "embed"

// Files is the mod as Herdr loads it, at the root of the file system.
//
//go:embed mod.json main.js inbox.js *.svg *.png
var Files embed.FS
