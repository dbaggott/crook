package setup

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/dbaggott/crook/core/config"
	"github.com/dbaggott/crook/core/writer"
)

// hookHost is where a harness takes its user-level hooks from.
type hookHost struct {
	writer.Harness
	// title is what the operator calls the harness.
	title string
	// home is the harness's own folder, there once it has run.
	home string
	// plugin is the folder crook's own plugin goes in, in a harness that takes
	// one in place of hooks in a file; the fields below are then empty.
	plugin string
	// file holds the hooks, in the object at its key key.
	file, key string
	// flat is whether an event lists the handlers that have no matcher
	// themselves, rather than groups of them.
	flat bool
	// note tells the operator what the harness needs once its hooks change.
	note string
}

// hookHosts are the harnesses `crook hook` knows, found here or not.
func (s *run) hookHosts() []hookHost {
	claude := s.getenv("CLAUDE_CONFIG_DIR", filepath.Join(s.Home, ".claude"))
	codex := s.getenv("CODEX_HOME", filepath.Join(s.Home, ".codex"))
	gemini := filepath.Join(s.Home, ".gemini")
	openCode := s.getenv("OPENCODE_CONFIG_DIR", filepath.Join(s.getenv("XDG_CONFIG_HOME", filepath.Join(s.Home, ".config")), "opencode"))
	places := map[string]hookHost{
		"claude": {title: "Claude Code", home: claude, file: filepath.Join(claude, "settings.json"), key: "hooks"},
		"codex": {title: "Codex", home: codex, file: filepath.Join(codex, "hooks.json"), key: "hooks",
			note: "Codex runs them once you trust them: its next session asks, or run /hooks in it. Until then, no card shows what the new ones tell. Start it with codex --no-daemon, as crook can't tell its sessions apart otherwise"},
		// Antigravity's file is keyed by a name for each set of hooks.
		"agy": {title: "Antigravity CLI", home: filepath.Join(gemini, "antigravity-cli"),
			file: filepath.Join(gemini, "config", "hooks.json"), key: "crook", flat: true,
			note: "Outside Herdr, crook shows when Antigravity CLI waits for leave to run a command or to read or change a file. It can't tell when an MCP tool, the web or a subagent waits for one: look for those in its terminal"},
		"opencode": {title: "OpenCode", home: openCode, plugin: filepath.Join(openCode, "plugins", "crook")},
	}
	var hosts []hookHost
	for _, h := range writer.Harnesses {
		host := places[h.Name]
		host.Harness = h
		hosts = append(hosts, host)
	}
	return hosts
}

// setUpHooks installs crook's hooks in each harness here, or takes them out,
// as the operator answered: now, or in an earlier run.
func (s *run) setUpHooks() {
	path := config.Path(s.Getenv, s.Home)
	c, err := config.Read(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		s.todo("crook's hooks were left as they are, as its config could not be read: %v", err)
		return
	}
	hosts := s.hookHosts()
	var here []hookHost
	var titles []string
	for _, h := range hosts {
		if s.harnessHere(h) {
			here = append(here, h)
			titles = append(titles, h.title)
		}
	}
	want := c.Hooks
	if s.opts.Hooks != nil {
		want = s.opts.Hooks
	}
	if want == nil {
		if len(here) == 0 {
			return
		}
		if s.Ask == nil {
			return
		}
		yes, answered := s.Ask(fmt.Sprintf("Install hooks in %s, so that your agents tell crook what they need from you?", strings.Join(titles, ", ")))
		if !answered {
			return
		}
		want = &yes
	}
	if c.Hooks == nil || *c.Hooks != *want {
		if err := config.SetHooks(path, *want); err != nil {
			s.todo("could not record in %s whether you want crook's hooks: %v", path, err)
			return
		}
	}
	if !*want {
		for _, h := range hosts {
			s.changeHooks(h, false)
		}
		return
	}
	for _, h := range here {
		s.changeHooks(h, true)
	}
	if len(here) > 0 && !c.Limited() {
		s.say(`agents in ordinary terminals have cards too; for those in Herdr alone, set "agents": "%s" in %s`, config.InIntegrations, path)
	}
}

// harnessHere reports whether h is installed: its command is on the login
// shell's PATH, or it has run here.
func (s *run) harnessHere(h hookHost) bool {
	if _, ok := s.look(h.Name); ok {
		return true
	}
	fi, err := os.Stat(h.home)
	return err == nil && fi.IsDir()
}

// changeHooks makes h have crook's hooks, or none of them.
func (s *run) changeHooks(h hookHost, install bool) {
	if h.plugin != "" {
		s.changePlugin(h, install)
		return
	}
	data, err := os.ReadFile(h.file)
	if errors.Is(err, fs.ErrNotExist) {
		if !install {
			return
		}
		data, err = []byte("{}"), nil
	}
	var changed bool
	if err == nil {
		data, changed, err = editHooks(data, h, install)
	}
	if err == nil && changed {
		if err = os.MkdirAll(filepath.Dir(h.file), 0o755); err == nil {
			err = replaceFile(h.file, data)
		}
	}
	switch {
	case err != nil:
		s.todo("could not change %s's hooks in %s: %v", h.title, h.file, err)
	case !install && changed:
		s.say("took crook's hooks out of %s", h.file)
	case install && changed:
		s.say("installed crook's hooks for %s in %s", h.title, h.file)
		if h.note != "" {
			s.say("%s", h.note)
		}
	}
}

// hooksIn reports whether h has any of crook's hooks, or its plugin, and
// whether they are the ones this build installs.
func hooksIn(h hookHost) (there, current bool, err error) {
	if h.plugin != "" {
		return pluginIn(h.plugin)
	}
	data, err := os.ReadFile(h.file)
	if errors.Is(err, fs.ErrNotExist) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	_, there, err = editHooks(data, h, false)
	if err != nil {
		return false, false, err
	}
	_, stale, err := editHooks(data, h, true)
	return there, !stale, err
}

// hookTimeout is how many seconds a harness lets a hook run that has no Timeout.
const hookTimeout = 10

// The subcommands of crook that hooks run.
const (
	hookCommand  = "hook"
	awaitCommand = "await-reply"
)

// subcommand is the one of crook that hook runs.
func subcommand(hook writer.Hook) string {
	if hook.AwaitsReply {
		return awaitCommand
	}
	return hookCommand
}

// command is what hook of h runs. It names no folder, so it survives an
// upgrade and a settings file shared between machines. $PPID is the harness,
// whose shell this runs in and from which crook finds the process that names
// the agent. A crook from before the subcommand exits 2 on it, which a harness
// takes as a refusal of the prompt or of the turn's end, or as a reply, so only
// the exit that means one becomes a 2.
func (h hookHost) command(hook writer.Hook) string {
	run := "crook " + subcommand(hook) + " " + h.Name + ` "$PPID"`
	if hook.AwaitsReply {
		return fmt.Sprintf("%s; [ $? -ne %d ] || exit 2", run, writer.ReplyExit)
	}
	return run + " || true"
}

// owns returns which subcommand of crook's command runs, by whatever path it
// names crook, or "" when it is not one crook installed for h.
func (h hookHost) owns(command string) string {
	words := strings.Fields(command)
	if len(words) >= 3 && filepath.Base(words[0]) == "crook" && words[2] == h.Name &&
		(words[1] == hookCommand || words[1] == awaitCommand) {
		return words[1]
	}
	return ""
}

// handler is one command a harness runs at an event.
type handler struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Timeout int    `json:"timeout"`
	// Wakes has the command run in the background and wake the agent when it
	// exits with 2, with what it wrote to stderr.
	Wakes bool `json:"asyncRewake,omitempty"`
}

// handlerGroup is a list of handlers that run for one matcher.
type handlerGroup struct {
	Matcher string    `json:"matcher,omitempty"`
	Hooks   []handler `json:"hooks"`
}

// entry is what crook installs at one event, and the subcommand it runs, which
// no other entry of crook's at that event does.
type entry struct {
	subcommand string
	value      json.RawMessage
}

// entry is what crook installs at hook.
func (h hookHost) entry(hook writer.Hook) any {
	run := handler{Type: "command", Command: h.command(hook), Timeout: cmp.Or(hook.Timeout, hookTimeout), Wakes: hook.AwaitsReply}
	if h.flat && hook.Matcher == "" {
		return run
	}
	return handlerGroup{Matcher: hook.Matcher, Hooks: []handler{run}}
}

// editHooks is the hooks file data with crook's entries as install wants them,
// and whether that changes it. Everything else in it stays, in its order. An
// entry stays where it is in its list, since Codex keeps the operator's trust
// in a hook by its place there.
func editHooks(data []byte, h hookHost, install bool) ([]byte, bool, error) {
	file, err := parseObject(data)
	if err != nil {
		return nil, false, err
	}
	events := object{}
	if raw, ok := file.get(h.key); ok {
		if events, err = parseObject(raw); err != nil {
			return nil, false, fmt.Errorf("%s: %w", h.key, err)
		}
	}
	entries := map[string][]entry{}
	if install {
		for _, hook := range h.Hooks {
			value, err := json.Marshal(h.entry(hook))
			if err != nil {
				return nil, false, err
			}
			entries[hook.Event] = append(entries[hook.Event], entry{subcommand(hook), value})
			if _, ok := events.get(hook.Event); !ok {
				events = append(events, member{hook.Event, json.RawMessage("[]")})
			}
		}
	}
	changed := false
	var kept object
	for _, event := range events {
		list, listChanged, err := h.editEvent(event.value, entries[event.key])
		if err != nil {
			return nil, false, fmt.Errorf("%s.%s: %w", h.key, event.key, err)
		}
		if !listChanged {
			kept = append(kept, event)
			continue
		}
		changed = true
		if len(list) == 0 {
			continue
		}
		kept = append(kept, member{event.key, rawList(list)})
	}
	if !changed {
		return data, false, nil
	}
	if len(kept) == 0 {
		file = file.without(h.key)
	} else {
		file = file.with(h.key, kept.raw())
	}
	var out bytes.Buffer
	if err := json.Indent(&out, file.raw(), "", "  "); err != nil {
		return nil, false, err
	}
	out.WriteByte('\n')
	return out.Bytes(), true, nil
}

// editEvent is one event's list with entries as crook's only ones in it, and
// whether that changes the list.
func (h hookHost) editEvent(raw json.RawMessage, entries []entry) ([]json.RawMessage, bool, error) {
	var list, out []json.RawMessage
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, false, err
	}
	changed := false
	place := func(old json.RawMessage, subcommand string) {
		i := slices.IndexFunc(entries, func(e entry) bool { return e.subcommand == subcommand })
		if i < 0 {
			changed = true
			return
		}
		if now := entries[i].value; !sameJSON(old, now) {
			old, changed = now, true
		}
		out, entries = append(out, old), slices.Delete(slices.Clone(entries), i, i+1)
	}
	for _, item := range list {
		group, err := parseObject(item)
		if err != nil {
			return nil, false, err
		}
		raw, grouped := group.get("hooks")
		if h.flat && !grouped {
			if own, err := h.ownsHandler(item); err != nil {
				return nil, false, err
			} else if own != "" {
				place(item, own)
			} else {
				out = append(out, item)
			}
			continue
		}
		var handlers, others []json.RawMessage
		var owned string
		if grouped {
			if err := json.Unmarshal(raw, &handlers); err != nil {
				return nil, false, err
			}
		}
		for _, handler := range handlers {
			if own, err := h.ownsHandler(handler); err != nil {
				return nil, false, err
			} else if own == "" {
				others = append(others, handler)
			} else {
				owned = own
			}
		}
		switch {
		case len(others) == len(handlers):
			out = append(out, item)
		case len(others) == 0:
			place(item, owned)
		default:
			// The operator put another hook in crook's group: it stays, and
			// crook's gets a group of its own.
			out, changed = append(out, group.with("hooks", rawList(others)).raw()), true
		}
	}
	for _, e := range entries {
		out, changed = append(out, e.value), true
	}
	return out, changed, nil
}

// rawList is list as a JSON array, each value as it was written.
func rawList(list []json.RawMessage) json.RawMessage {
	b := []byte{'['}
	for i, value := range list {
		if i > 0 {
			b = append(b, ',')
		}
		b = append(b, value...)
	}
	return append(b, ']')
}

func (h hookHost) ownsHandler(raw json.RawMessage) (string, error) {
	var handler struct {
		Command string `json:"command"`
	}
	err := json.Unmarshal(raw, &handler)
	return h.owns(handler.Command), err
}

func sameJSON(a, b []byte) bool {
	var x, y any
	return json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil && reflect.DeepEqual(x, y)
}

// object is a JSON object with its members in order, so that a file the
// operator also edits keeps its own.
type object []member

type member struct {
	key   string
	value json.RawMessage
}

func parseObject(data []byte) (object, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	if t, err := dec.Token(); err != nil {
		return nil, err
	} else if t != json.Delim('{') {
		return nil, errors.New("not a JSON object")
	}
	o := object{}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return nil, err
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, err
		}
		o = append(o, member{key.(string), value})
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("text after the JSON object")
	}
	return o, nil
}

func (o object) index(key string) int {
	return slices.IndexFunc(o, func(m member) bool { return m.key == key })
}

func (o object) get(key string) (json.RawMessage, bool) {
	if i := o.index(key); i >= 0 {
		return o[i].value, true
	}
	return nil, false
}

func (o object) with(key string, value json.RawMessage) object {
	if i := o.index(key); i >= 0 {
		o[i].value = value
		return o
	}
	return append(o, member{key, value})
}

func (o object) without(key string) object {
	return slices.DeleteFunc(o, func(m member) bool { return m.key == key })
}

// raw is o as JSON, each value as it was written.
func (o object) raw() json.RawMessage {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, m := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		key, _ := json.Marshal(m.key)
		b.Write(key)
		b.WriteByte(':')
		b.Write(m.value)
	}
	b.WriteByte('}')
	return b.Bytes()
}
