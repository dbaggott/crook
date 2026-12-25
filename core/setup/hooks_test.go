package setup

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dbaggott/crook/core/writer"
)

// newHooksFixture is a machine with every harness on its PATH, and the files
// their hooks go in.
func newHooksFixture(t *testing.T) (f *fixture, files map[string]string) {
	t.Helper()
	f = newFixture(t)
	for _, h := range writer.Harnesses {
		f.tool(h.Name)
	}
	return f, map[string]string{
		"claude": filepath.Join(f.env.Home, ".claude", "settings.json"),
		"codex":  filepath.Join(f.env.Home, ".codex", "hooks.json"),
		"agy":    filepath.Join(f.env.Home, ".gemini", "config", "hooks.json"),
	}
}

// answers has setup ask, answers the question about hooks, and records it; no
// other question gets an answer.
func (f *fixture) answers(yes bool) *[]string {
	asked := &[]string{}
	f.env.Ask = func(q string) (bool, bool) {
		if !strings.Contains(q, "hooks") {
			return false, false
		}
		*asked = append(*asked, q)
		return yes, true
	}
	return asked
}

// runWith is one run with --hooks or --no-hooks, and leaves neither.
func (f *fixture) runWith(hooks bool) {
	f.t.Helper()
	f.opts.Hooks = &hooks
	if code := f.run(); code != 0 {
		f.t.Fatalf("exit %d: %s", code, f.err.String())
	}
	f.opts.Hooks = nil
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func wantJSON(t *testing.T, got, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal([]byte(got), &g); err != nil {
		t.Fatalf("%v: %s", err, got)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

const claudeHooks = `{"hooks": {
  "SessionStart": [{"hooks": [{"type": "command", "command": "crook hook claude \"$PPID\" || true", "timeout": 10}]}],
  "UserPromptSubmit": [{"hooks": [{"type": "command", "command": "crook hook claude \"$PPID\" || true", "timeout": 10}]}],
  "Stop": [
    {"hooks": [{"type": "command", "command": "crook hook claude \"$PPID\" || true", "timeout": 10}]},
    {"hooks": [{"type": "command", "command": "crook await-reply claude \"$PPID\"; [ $? -ne 10 ] || exit 2", "timeout": 86460, "asyncRewake": true}]}
  ],
  "StopFailure": [{"hooks": [{"type": "command", "command": "crook hook claude \"$PPID\" || true", "timeout": 10}]}],
  "PreToolUse": [{"matcher": "AskUserQuestion", "hooks": [{"type": "command", "command": "crook hook claude \"$PPID\" || true", "timeout": 10}]}],
  "PostToolUse": [{"matcher": "AskUserQuestion", "hooks": [{"type": "command", "command": "crook hook claude \"$PPID\" || true", "timeout": 10}]}],
  "PermissionRequest": [{"hooks": [{"type": "command", "command": "crook hook claude \"$PPID\" || true", "timeout": 86460}]}],
  "Notification": [{"matcher": "permission_prompt", "hooks": [{"type": "command", "command": "crook hook claude \"$PPID\" || true", "timeout": 10}]}],
  "PostToolBatch": [{"hooks": [{"type": "command", "command": "crook hook claude \"$PPID\" || true", "timeout": 10}]}],
  "Interrupt": [{"hooks": [{"type": "command", "command": "crook hook claude \"$PPID\" || true", "timeout": 10}]}],
  "SubagentStop": [{"hooks": [{"type": "command", "command": "crook hook claude \"$PPID\" || true", "timeout": 10}]}],
  "SessionEnd": [{"hooks": [{"type": "command", "command": "crook hook claude \"$PPID\" || true", "timeout": 3}]}]
}}`

func TestYesInstallsEachHarnessesHooksAndIsNotAskedAgain(t *testing.T) {
	f, files := newHooksFixture(t)
	asked := f.answers(true)
	if code := f.run(); code != 0 {
		t.Fatalf("exit %d: %s", code, f.err.String())
	}
	if len(*asked) != 1 || !strings.Contains((*asked)[0], "Claude Code, Codex, Antigravity CLI, OpenCode") {
		t.Errorf("asked %q", *asked)
	}
	wantJSON(t, f.read(files["claude"]), claudeHooks)
	wantJSON(t, f.read(files["codex"]), `{"hooks": {
	  "SessionStart": [{"hooks": [{"type": "command", "command": "crook hook codex \"$PPID\" || true", "timeout": 10}]}],
	  "UserPromptSubmit": [{"hooks": [{"type": "command", "command": "crook hook codex \"$PPID\" || true", "timeout": 10}]}],
	  "Stop": [{"hooks": [{"type": "command", "command": "crook hook codex \"$PPID\" || true", "timeout": 10}]}],
	  "SessionEnd": [{"hooks": [{"type": "command", "command": "crook hook codex \"$PPID\" || true", "timeout": 3}]}],
	  "PermissionRequest": [{"hooks": [{"type": "command", "command": "crook hook codex \"$PPID\" || true", "timeout": 10}]}],
	  "PostToolUse": [{"hooks": [{"type": "command", "command": "crook hook codex \"$PPID\" || true", "timeout": 10}]}],
	  "SubagentStop": [{"hooks": [{"type": "command", "command": "crook hook codex \"$PPID\" || true", "timeout": 10}]}],
	  "Interrupt": [{"hooks": [{"type": "command", "command": "crook hook codex \"$PPID\" || true", "timeout": 3}]}]
	}}`)
	wantJSON(t, f.read(files["agy"]), `{"crook": {
	  "SessionStart": [{"type": "command", "command": "crook hook agy \"$PPID\" || true", "timeout": 10}],
	  "PreInvocation": [{"type": "command", "command": "crook hook agy \"$PPID\" || true", "timeout": 10}],
	  "PreToolUse": [{"matcher": "ask_question|run_command|read_file|write_file|edit_file", "hooks": [{"type": "command", "command": "crook hook agy \"$PPID\" || true", "timeout": 10}]}],
	  "PostToolUse": [{"matcher": "ask_question|run_command|read_file|write_file|edit_file", "hooks": [{"type": "command", "command": "crook hook agy \"$PPID\" || true", "timeout": 10}]}],
	  "Stop": [{"type": "command", "command": "crook hook agy \"$PPID\" || true", "timeout": 10}]
	}}`)
	f.wantStdout(t, "/hooks")

	before := map[string]string{}
	for name, file := range files {
		before[name] = f.read(file)
		// A write would fail.
		os.Chmod(file, 0o444)
	}
	if code := f.run(); code != 0 {
		t.Fatalf("exit %d: %s", code, f.err.String())
	}
	if len(*asked) != 1 {
		t.Errorf("asked again: %q", *asked)
	}
	for name, file := range files {
		if f.read(file) != before[name] {
			t.Errorf("a second run changed %s", file)
		}
	}
}

func TestNoInstallsNothingAndIsNotAskedAgain(t *testing.T) {
	f, files := newHooksFixture(t)
	asked := f.answers(false)
	for range 2 {
		if code := f.run(); code != 0 {
			t.Fatalf("exit %d: %s", code, f.err.String())
		}
		f.wantStdout(t, "crook setup --hooks")
	}
	if len(*asked) != 1 {
		t.Errorf("asked %q, want one question", *asked)
	}
	for _, file := range files {
		if exists(file) {
			t.Errorf("wrote %s", file)
		}
	}
	f.runWith(true)
	wantJSON(t, f.read(files["claude"]), claudeHooks)
	f.run()
	if len(*asked) != 1 {
		t.Errorf("asked again after --hooks: %q", *asked)
	}
}

func TestWhereSetupCannotAskItInstallsNothing(t *testing.T) {
	f, files := newHooksFixture(t)
	if code := f.run(); code != 0 {
		t.Fatalf("exit %d: %s", code, f.err.String())
	}
	f.wantStdout(t, "crook setup --hooks")
	for _, file := range files {
		if exists(file) {
			t.Errorf("wrote %s", file)
		}
	}
	if exists(f.config()) {
		t.Errorf("recorded an answer: %s", f.read(f.config()))
	}
}

// The end of its input is not a no, which would keep setup from asking again.
func TestNoAnswerIsNotRecorded(t *testing.T) {
	f, files := newHooksFixture(t)
	f.env.Ask = TerminalAsk(strings.NewReader(""), io.Discard)
	if code := f.run(); code != 0 {
		t.Fatalf("exit %d: %s", code, f.err.String())
	}
	f.wantStdout(t, "crook setup --hooks")
	if exists(f.config()) || exists(files["claude"]) {
		t.Error("took no answer for an answer")
	}
}

// The command gives crook the harness's pid, and no exit but 0 whatever crook
// is there, since a harness takes 2 as a refusal.
func TestTheInstalledCommand(t *testing.T) {
	bin := t.TempDir()
	crook := "#!/bin/sh\necho \"$*\"\nexit 2\n"
	if err := os.WriteFile(filepath.Join(bin, "crook"), []byte(crook), 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(h writer.Harness, hook writer.Hook) (string, error) {
		cmd := exec.Command("sh", "-c", hookHost{Harness: h}.command(hook))
		cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
		out, err := cmd.Output()
		return string(out), err
	}
	for _, h := range writer.Harnesses {
		for _, hook := range append([]writer.Hook{{}}, h.Hooks...) {
			subcommand := "hook"
			if hook.AwaitsReply {
				subcommand = "await-reply"
			}
			out, err := run(h, hook)
			if want := fmt.Sprintf("%s %s %d\n", subcommand, h.Name, os.Getpid()); err != nil || out != want {
				t.Errorf("printed %q, %v, want %q", out, err, want)
			}
		}
	}
	// A reply's exit alone wakes the agent.
	for code, want := range map[int]int{0: 0, 1: 0, 2: 0, 127: 0, writer.ReplyExit: 2} {
		if err := os.WriteFile(filepath.Join(bin, "crook"), fmt.Appendf(nil, "#!/bin/sh\nexit %d\n", code), 0o755); err != nil {
			t.Fatal(err)
		}
		_, err := run(writer.Harness{Name: "claude"}, writer.Hook{AwaitsReply: true})
		got := 0
		if exit := (*exec.ExitError)(nil); errors.As(err, &exit) {
			got = exit.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("crook's %d became %d, want %d", code, got, want)
		}
	}
}

func TestAChangedFileKeepsItsLinkAndItsMode(t *testing.T) {
	f, files := newHooksFixture(t)
	real := filepath.Join(t.TempDir(), "dotfiles.json")
	f.write(real, `{"model": "m"}`)
	if err := errors.Join(os.Chmod(real, 0o600), os.MkdirAll(filepath.Dir(files["claude"]), 0o755), os.Symlink(real, files["claude"])); err != nil {
		t.Fatal(err)
	}
	f.runWith(true)
	if !strings.Contains(f.read(real), "crook hook claude") {
		t.Errorf("the link's file has %s", f.read(real))
	}
	link, err := os.Lstat(files["claude"])
	if err != nil || link.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link is gone: %v, %v", link, err)
	}
	if fi, err := os.Stat(real); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, %v, want 0600", fi.Mode(), err)
	}
}

func TestTheAnswerKeepsTheRestOfTheConfig(t *testing.T) {
	f, _ := newHooksFixture(t)
	f.write(f.config(), `{"server": {"login": "me@example.com", "host": "mac"}, "other": 1}`)
	f.runWith(true)
	wantJSON(t, f.read(f.config()), `{"server": {"login": "me@example.com", "host": "mac"}, "other": 1, "hooks": true}`)
	f.runWith(false)
	wantJSON(t, f.read(f.config()), `{"server": {"login": "me@example.com", "host": "mac"}, "other": 1, "hooks": false}`)
}

func TestAConfigThatCannotBeReadLeavesTheHooks(t *testing.T) {
	f, files := newHooksFixture(t)
	f.answers(true)
	f.write(f.config(), `{`)
	if code := f.run(); code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
	f.wantStderr(t, "config could not be read")
	if exists(files["claude"]) || f.read(f.config()) != "{" {
		t.Error("changed a file")
	}
}

// Files with other hooks and settings, as an operator has them.
var others = map[string]string{
	"claude": `{
  "model": "opus",
  "hooks": {
    "Stop": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "say done 2>&1 && true"
          }
        ]
      }
    ],
    "PreCompact": []
  },
  "env": {
    "A": "<b>"
  }
}
`,
	"codex": `{
  "description": "mine",
  "hooks": {
    "Stop": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "say done 2>&1 && true"
          }
        ]
      }
    ]
  }
}
`,
	"agy": `{
  "mine": {
    "Stop": [
      {
        "type": "command",
        "command": "say done 2>&1 && true"
      }
    ]
  }
}
`,
}

func TestOtherHooksAndSettingsStayAsTheyWere(t *testing.T) {
	f, files := newHooksFixture(t)
	for name, file := range files {
		f.write(file, others[name])
	}
	f.runWith(true)
	for name, file := range files {
		got := f.read(file)
		if !strings.Contains(got, "crook hook "+name) || !strings.Contains(got, `say done 2>&1 && true`) {
			t.Errorf("%s has\n%s", file, got)
		}
	}
	if got := f.read(files["claude"]); strings.Index(got, `"model"`) > strings.Index(got, `"hooks"`) || !strings.Contains(got, `"<b>"`) {
		t.Errorf("the settings moved:\n%s", got)
	}
	f.runWith(false)
	for name, file := range files {
		if got := f.read(file); got != others[name] {
			t.Errorf("%s has\n%s\nwant it as it was", file, got)
		}
	}
}

func TestNoHooksLeavesNoFileOfItsOwnMaking(t *testing.T) {
	f, files := newHooksFixture(t)
	f.runWith(false)
	for _, file := range files {
		if exists(file) {
			t.Errorf("wrote %s", file)
		}
	}
}

// Codex keeps the operator's trust in a hook by its place in its list.
func TestAnOlderEntryIsUpdatedInItsPlace(t *testing.T) {
	f, files := newHooksFixture(t)
	f.write(files["codex"], `{"hooks": {
	  "Stop": [
	    {"hooks": [{"type": "command", "command": "/old/bin/crook hook codex"}]},
	    {"hooks": [{"type": "command", "command": "mine"}]},
	    {"hooks": [{"type": "command", "command": "crook hook codex", "timeout": 5}]}
	  ],
	  "PreCompact": [{"hooks": [{"type": "command", "command": "crook hook codex"}]}]
	}}`)
	f.runWith(true)
	const own = `{"hooks": [{"type": "command", "command": "crook hook codex \"$PPID\" || true", "timeout": 10}]}`
	wantJSON(t, f.read(files["codex"]), `{"hooks": {
	  "Stop": [`+own+`, {"hooks": [{"type": "command", "command": "mine"}]}],
	  "SessionStart": [`+own+`], "UserPromptSubmit": [`+own+`], "SessionEnd": [`+strings.Replace(own, "10", "3", 1)+`],
	  "PermissionRequest": [`+own+`], "PostToolUse": [`+own+`], "SubagentStop": [`+own+`], "Interrupt": [`+strings.Replace(own, "10", "3", 1)+`]
	}}`)
}

// Crook has two entries at Claude Code's Stop, each kept apart from the other.
func TestTheTwoEntriesOfOneEventAreUpdatedInTheirPlaces(t *testing.T) {
	const (
		hook  = `{"hooks": [{"type": "command", "command": "crook hook claude \"$PPID\" || true", "timeout": 10}]}`
		await = `{"hooks": [{"type": "command", "command": "crook await-reply claude \"$PPID\"; [ $? -ne 10 ] || exit 2", "timeout": 86460, "asyncRewake": true}]}`
		mine  = `{"hooks": [{"type": "command", "command": "mine"}]}`
		old   = `{"hooks": [{"type": "command", "command": "crook await-reply claude", "timeout": 5}]}`
	)
	for before, after := range map[string]string{
		hook + "," + mine:                           hook + "," + mine + "," + await,
		old + "," + mine + "," + hook:               await + "," + mine + "," + hook,
		hook + "," + old + "," + await + "," + mine: hook + "," + await + "," + mine,
	} {
		f, files := newHooksFixture(t)
		f.write(files["claude"], `{"hooks": {"Stop": [`+before+`]}}`)
		f.runWith(true)
		var got struct {
			Hooks map[string]json.RawMessage `json:"hooks"`
		}
		if err := json.Unmarshal([]byte(f.read(files["claude"])), &got); err != nil {
			t.Fatal(err)
		}
		wantJSON(t, string(got.Hooks["Stop"]), "["+after+"]")
		f.runWith(false)
		wantJSON(t, f.read(files["claude"]), `{"hooks": {"Stop": [`+mine+`]}}`)
	}
}

func TestAHookPutInCrooksGroupStays(t *testing.T) {
	f, files := newHooksFixture(t)
	f.runWith(true)
	mixed := strings.Replace(f.read(files["claude"]), `"Stop": [
      {
        "hooks": [`, `"Stop": [
      {
        "hooks": [{"type": "command", "command": "mine"},`, 1)
	f.write(files["claude"], mixed)
	f.runWith(false)
	wantJSON(t, f.read(files["claude"]), `{"hooks": {"Stop": [{"hooks": [{"type": "command", "command": "mine"}]}]}}`)
}

func TestAHooksFileThatCannotBeReadIsATODOAndIsKept(t *testing.T) {
	for _, text := range []string{`{`, `[]`, `{"hooks": []}`, `{"hooks": {"Stop": {}}}`, `{} {}`} {
		f, files := newHooksFixture(t)
		f.write(files["claude"], text)
		yes := true
		f.opts.Hooks = &yes
		if code := f.run(); code != 1 {
			t.Errorf("%s: exit %d, want 1", text, code)
		}
		f.wantStderr(t, files["claude"])
		if got := f.read(files["claude"]); got != text {
			t.Errorf("%s became %s", text, got)
		}
		if !exists(files["codex"]) {
			t.Error("Codex's hooks were not installed")
		}
	}
}

func TestOnlyTheHarnessesHereGetHooks(t *testing.T) {
	f := newFixture(t)
	asked := f.answers(true)
	f.run()
	if len(*asked) != 0 {
		t.Errorf("with no harness, asked %q", *asked)
	}
	// One not on the PATH that has run here counts, wherever its folder is.
	dir := filepath.Join(t.TempDir(), "codex")
	os.Mkdir(dir, 0o755)
	f.vars["CODEX_HOME"] = dir
	f.run()
	if len(*asked) != 1 || strings.Contains((*asked)[0], "Claude") {
		t.Errorf("asked %q", *asked)
	}
	if !exists(filepath.Join(dir, "hooks.json")) || exists(filepath.Join(f.env.Home, ".claude")) {
		t.Error("want Codex's hooks alone")
	}
}

func TestEveryHarnessHasAPlaceForItsHooks(t *testing.T) {
	f := newFixture(t)
	for _, h := range (&run{Env: f.env}).hookHosts() {
		if h.title == "" || h.home == "" || (h.plugin == "") != (h.file != "" && h.key != "" && len(h.Hooks) > 0) {
			t.Errorf("%s has %+v", h.Name, h)
		}
	}
}
