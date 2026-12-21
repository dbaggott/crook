package setup

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// openCodePlugin is crook's plugin for OpenCode: a part for each window, which
// runs `crook hook`, and one for the server, which instructs the agents.
//
//go:embed opencode/package.json opencode/*.js
var openCodePlugin embed.FS

// changePlugin makes h's plugin folder hold crook's plugin, or none of it. The
// folder is crook's own; a file of anyone else's in it stays.
func (s *run) changePlugin(h hookHost, install bool) {
	changed, err := editPlugin(h.plugin, install)
	switch {
	case err != nil:
		s.todo("could not change crook's plugin for %s in %s: %v", h.title, h.plugin, err)
	case !install && changed:
		s.say("took crook's plugin for %s out of %s", h.title, h.plugin)
	case changed:
		s.say("installed crook's plugin for %s in %s", h.title, h.plugin)
		s.say("%s", h.note)
	}
}

// editPlugin is changePlugin's work on the folder dir, and whether it changed
// anything there.
func editPlugin(dir string, install bool) (bool, error) {
	files, err := fs.Sub(openCodePlugin, "opencode")
	if err != nil {
		return false, err
	}
	there, err := ownsPlugin(files, dir)
	if err != nil || !there && !install {
		return false, err
	}
	entries, err := fs.ReadDir(files, ".")
	if err != nil {
		return false, err
	}
	if !install {
		for _, entry := range entries {
			if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return false, err
			}
		}
		// Fails where the folder holds anything else, which is not crook's.
		_ = os.Remove(dir)
		return true, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, err
	}
	changed := false
	for _, entry := range entries {
		data, err := fs.ReadFile(files, entry.Name())
		if err != nil {
			return false, err
		}
		file := filepath.Join(dir, entry.Name())
		if old, err := os.ReadFile(file); err == nil && bytes.Equal(old, data) {
			continue
		}
		if err := replaceFile(file, data); err != nil {
			return false, err
		}
		changed = true
	}
	return changed, nil
}

// ownsPlugin reports whether dir holds crook's plugin, by the name in its
// package.json. A folder with anything else in it is an error.
func ownsPlugin(files fs.FS, dir string) (bool, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) || err == nil && len(entries) == 0 {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	name := func(files fs.FS) string {
		var manifest struct {
			Name string `json:"name"`
		}
		data, err := fs.ReadFile(files, "package.json")
		if err != nil || json.Unmarshal(data, &manifest) != nil {
			return ""
		}
		return manifest.Name
	}
	if got, want := name(os.DirFS(dir)), name(files); got != want {
		return false, errors.New("it holds something other than crook's plugin; move it away and run crook setup again")
	}
	return true, nil
}
