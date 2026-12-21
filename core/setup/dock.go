package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// How long Herdr has to write a layout it was asked to clone.
const cloneWait = 5 * time.Second

// dock docks the mod as a panel beside Herdr's Files and Changes, with an
// Inbox button after theirs in the tab row, in the layout name. Herdr's own
// layouts are read-only and the mod's place is none, so Herdr docks it nowhere
// itself: this works on a personal layout, cloned from Herdr's main one when
// it does not exist yet. Only the clone needs Herdr; the window is switched to
// the layout afterwards, in setUpHerdr.
func (s *run) dock(ctx context.Context, herdrApp, name string) error {
	file := filepath.Join(s.appHome(), "layouts", name+".json")
	if _, err := os.Stat(file); errors.Is(err, fs.ErrNotExist) {
		if err := s.herdr(ctx, herdrApp, "layout.clone", map[string]string{"name": "main", "as": name}); err != nil {
			return fmt.Errorf("could not clone Herdr's main layout as %s, which needs a Herdr window open: %v", name, err)
		}
		if !waitForFile(file, cloneWait) {
			return fmt.Errorf("could not clone Herdr's main layout as %s, which needs a Herdr window open: Herdr did not write %s", name, file)
		}
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	layout, err := decodeJSON(b)
	if err != nil {
		return fmt.Errorf("%s: %v", file, err)
	}
	for _, id := range []string{"panel", "panel-body", "tabs"} {
		if n := countID(layout, id); n != 1 {
			return fmt.Errorf(`%s has no %q node, as Herdr's main layout does; clone main, or add a block with "content": {"mod": "crook", "props": {"bare": true}} where you want it`, name, id)
		}
	}
	docked := dockInbox(layout)
	if canonical(docked) == canonical(layout) {
		s.say("the layout %s already shows the crook mod", name)
	} else {
		if err := writeJSON(file, docked); err != nil {
			return err
		}
		s.say("docked the crook mod in the layout %s", name)
	}
	return nil
}

// herdr runs one of Herdr's commands.
func (s *run) herdr(ctx context.Context, herdrApp, command string, args any) error {
	b, err := json.Marshal(args)
	if err != nil {
		return err
	}
	res, err := s.Runner.Run(ctx, herdrApp, "do", command, string(b))
	if err != nil {
		return err
	}
	if res.Code != 0 {
		msg := strings.TrimSpace(res.Stderr)
		if msg == "" {
			msg = fmt.Sprintf("exit %d", res.Code)
		}
		return fmt.Errorf("herdr-app do %s: %s", command, msg)
	}
	return nil
}

func waitForFile(file string, wait time.Duration) bool {
	for deadline := time.Now().Add(wait); ; time.Sleep(100 * time.Millisecond) {
		if _, err := os.Stat(file); err == nil {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
	}
}

// decodeJSON keeps numbers as written, so that a layout comes back out as
// it went in.
func decodeJSON(b []byte) (any, error) {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, err
	}
	return v, nil
}

func canonical(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// writeJSON replaces file with v as JSON.
func writeJSON(file string, v any) error {
	var buf bytes.Buffer
	e := json.NewEncoder(&buf)
	e.SetEscapeHTML(false)
	e.SetIndent("", "  ")
	if err := e.Encode(v); err != nil {
		return err
	}
	return replaceFile(file, buf.Bytes())
}

// replaceFile gives file the content data through a copy beside it, so that a
// failed write leaves file whole. It keeps file's mode, and a symlink to it.
func replaceFile(file string, data []byte) error {
	mode := fs.FileMode(0o644)
	if real, err := filepath.EvalSymlinks(file); err == nil {
		file = real
		fi, err := os.Stat(file)
		if err != nil {
			return err
		}
		mode = fi.Mode().Perm()
	} else if _, lerr := os.Lstat(file); lerr == nil || !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(file), filepath.Base(file)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if err = errors.Join(err, tmp.Close()); err == nil {
		err = os.Chmod(tmp.Name(), mode)
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), file)
}

// The mod's two blocks: the panel in the `panel-body` stack, and the button
// beside the `tabs` block.
func inboxPanel() map[string]any {
	return map[string]any{"id": "inbox", "type": "block", "content": panelContent()}
}

func panelContent() map[string]any {
	return map[string]any{"mod": "crook", "props": map[string]any{"bare": true, "part": "panel"}}
}

func inboxButton() map[string]any {
	return map[string]any{"id": "inbox-button", "type": "block", "size": buttonWidth(), "window_drag": true, "content": buttonContent()}
}

func buttonContent() map[string]any {
	return map[string]any{"mod": "crook", "props": map[string]any{"part": "button"}}
}

// buttonWidth fits the button with a count of 9+ and the tab row's 12 px
// margin.
func buttonWidth() map[string]any { return map[string]any{"px": 116} }

// dockInbox adds the panel to the `panel-body` stack and puts the button
// beside the `tabs` block, once each, and points both at the mod.
func dockInbox(layout any) any {
	layout = walk(layout, func(m map[string]any) any {
		if m["id"] != "panel-body" {
			return m
		}
		children, _ := m["children"].([]any)
		for _, c := range children {
			if c, ok := c.(map[string]any); ok && c["id"] == "inbox" {
				c["content"] = panelContent()
				return m
			}
		}
		m["children"] = append(children, inboxPanel())
		return m
	})
	if countID(layout, "inbox-button") == 0 {
		layout = walk(layout, func(m map[string]any) any {
			if m["id"] != "tabs" || m["type"] != "block" {
				return m
			}
			row := map[string]any{"id": "tabs-row", "type": "row", "resizable": false}
			if size, ok := m["size"]; ok {
				row["size"] = size
				delete(m, "size")
			}
			row["children"] = []any{m, inboxButton()}
			return row
		})
	}
	return walk(layout, func(m map[string]any) any {
		if m["id"] == "inbox-button" {
			m["size"] = buttonWidth()
			m["content"] = buttonContent()
		}
		return m
	})
}

// walk applies f to every object in v, innermost first, and returns v with
// each replaced by what f returned. It leaves v itself unchanged.
func walk(v any, f func(map[string]any) any) any {
	switch v := v.(type) {
	case map[string]any:
		m := make(map[string]any, len(v))
		for k, x := range v {
			m[k] = walk(x, f)
		}
		return f(m)
	case []any:
		s := make([]any, len(v))
		for i, x := range v {
			s[i] = walk(x, f)
		}
		return s
	}
	return v
}

// docked reports whether a layout of the operator's shows the mod.
func (s *run) docked() bool {
	files, _ := filepath.Glob(filepath.Join(s.appHome(), "layouts", "*.json"))
	found := false
	for _, file := range files {
		b, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		layout, err := decodeJSON(b)
		if err != nil {
			continue
		}
		walk(layout, func(m map[string]any) any {
			if c, ok := m["content"].(map[string]any); ok && c["mod"] == "crook" {
				found = true
			}
			return m
		})
	}
	return found
}

// countID counts the objects in v whose id is id.
func countID(v any, id string) int {
	n := 0
	walk(v, func(m map[string]any) any {
		if m["id"] == id {
			n++
		}
		return m
	})
	return n
}
