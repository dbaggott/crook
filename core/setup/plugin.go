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
	names, err := fs.Glob(files, "*.js")
	if err != nil {
		return false, err
	}
	if !install {
		// The manifest goes last, so that a removal cut short can be done again.
		for _, name := range append(names, manifest) {
			if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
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
	for _, name := range append([]string{manifest}, names...) {
		data, err := fs.ReadFile(files, name)
		if err != nil {
			return false, err
		}
		file := filepath.Join(dir, name)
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

// pluginIn reports whether dir holds crook's plugin, and whether it is the one
// this build carries.
func pluginIn(dir string) (there, current bool, err error) {
	files, err := fs.Sub(openCodePlugin, "opencode")
	if err != nil {
		return false, false, err
	}
	if there, err = ownsPlugin(files, dir); err != nil || !there {
		return false, false, err
	}
	entries, err := fs.ReadDir(files, ".")
	if err != nil {
		return false, false, err
	}
	for _, e := range entries {
		want, err := fs.ReadFile(files, e.Name())
		if err != nil {
			return false, false, err
		}
		if got, err := os.ReadFile(filepath.Join(dir, e.Name())); err != nil || !bytes.Equal(got, want) {
			return true, false, nil
		}
	}
	return true, true, nil
}

// manifest is the file whose name field says whose plugin a folder holds.
const manifest = "package.json"

// ownsPlugin reports whether dir holds crook's plugin. Another plugin there is
// an error.
func ownsPlugin(files fs.FS, dir string) (bool, error) {
	got, err := pluginName(os.DirFS(dir))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	want, err := pluginName(files)
	if err != nil {
		return false, err
	}
	if got != want {
		return false, errors.New("it holds another plugin; move it away and run crook setup again")
	}
	return true, nil
}

// pluginName is the name in the manifest among files.
func pluginName(files fs.FS) (string, error) {
	data, err := fs.ReadFile(files, manifest)
	if err != nil {
		return "", err
	}
	var m struct {
		Name string `json:"name"`
	}
	err = json.Unmarshal(data, &m)
	return m.Name, err
}
