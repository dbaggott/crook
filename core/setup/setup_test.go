package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// fixture is a machine with a temporary home, Herdr's app, and the commands
// setup looks for on the login shell's PATH, which a fake Runner answers.
type fixture struct {
	t        *testing.T
	env      Env
	opts     Options
	vars     map[string]string
	bin      string
	appHome  string
	herdrApp string
	// The terminal-notifier.app brew reports, and the code the copy's test
	// banner exits with.
	notifierSrc string
	bannerCode  int
	// The code codesign exits with.
	codesignCode int
	// Whether launchd has the server loaded, and whether it refuses to load
	// it; a loaded server answers on localhost.
	loaded, noBootstrap bool
	// The Server header of a loaded server.
	serverName string
	// Whether systemctl --user reaches no user session, and whether the
	// user's services linger.
	noUserSession, linger bool
	// What systemctl --user show-environment prints.
	managerEnv string
	// What tailscale status --json and tailscale serve status --json print.
	tailnet, served string
	// How `crook notify post` exits, on Linux.
	notifyCode   int
	notifyStderr string
	// Whether tailscale refuses a change from a user who is not its operator.
	notOperator bool
	// How herdr-app do layout.clone and layout.switch exit, and what a
	// failed switch prints.
	cloneCode, switchCode int
	switchStderr          string
	// How hc ls exits.
	hcCode int
	// The XDG_STATE_HOME that launchd gives apps, and that the login shell has.
	launchdState, loginState string
	calls                    []string
	out, err                 bytes.Buffer
}

var mod = fstest.MapFS{
	"mod.json":  {Data: []byte(`{"place": "none", "title": "Crook"}`)},
	"main.js":   {Data: []byte("// main")},
	"crook.svg": {Data: []byte("<svg/>")},
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	root := t.TempDir()
	f := &fixture{
		t:        t,
		opts:     Options{Layout: DefaultLayout},
		vars:     map[string]string{},
		bin:      filepath.Join(root, "bin"),
		appHome:  filepath.Join(root, "herdr-app"),
		herdrApp: filepath.Join(root, "Herdr.app"),
	}
	f.vars["HERDR_APP_HOME"] = f.appHome
	f.vars["CROOK_HERDR_APP"] = f.herdrApp
	f.vars["CROOK_TAILSCALE_APP"] = filepath.Join(root, "no-tailscale")
	f.tailnet = `{"Self": {"UserID": 12, "DNSName": "mac.example.ts.net."}, "CertDomains": ["mac.example.ts.net"],
 "User": {"12": {"LoginName": "me@example.com"}}}`
	f.served = `{}`
	f.serverName = "crook/1.2.0"
	for _, cmd := range []string{"crook", "hc", "gh", "herdr-app", "brew", "tailscale"} {
		f.tool(cmd)
	}
	f.write(filepath.Join(f.herdrApp, "Contents", "Resources", "Herdr.icns"), "icon")
	prefix := filepath.Join(root, "Cellar", "terminal-notifier")
	f.notifierSrc = filepath.Join(prefix, "terminal-notifier.app")
	f.write(filepath.Join(f.notifierSrc, "Contents", "Info.plist"), "plist 2.0")
	f.write(filepath.Join(f.notifierSrc, "Contents", "MacOS", "terminal-notifier"), "binary")
	f.write(filepath.Join(f.notifierSrc, "Contents", "Resources", "Terminal.icns"), "terminal icon")
	os.Chmod(filepath.Join(f.notifierSrc, "Contents", "Info.plist"), 0o444)
	os.Chmod(filepath.Join(f.notifierSrc, "Contents", "Resources"), 0o555)
	t.Cleanup(func() { os.Chmod(filepath.Join(f.notifierSrc, "Contents", "Resources"), 0o755) })
	f.env = Env{
		OS:         "darwin",
		Getenv:     func(k string) string { return f.vars[k] },
		Home:       filepath.Join(root, "home"),
		Version:    "1.2.0",
		Executable: filepath.Join(f.bin, "crook"),
		LoginPath:  f.bin,
		Shell:      "/bin/zsh",
		Mod:        mod,
		Runner:     f,
		HTTP:       &http.Client{Transport: f},
		Out:        &f.out,
		Err:        &f.err,
	}
	return f
}

func (f *fixture) write(path, text string) {
	f.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

// tool puts an executable named cmd on the login PATH.
func (f *fixture) tool(cmd string) {
	f.write(filepath.Join(f.bin, cmd), "#!/bin/sh\n")
	os.Chmod(filepath.Join(f.bin, cmd), 0o755)
}

func (f *fixture) Run(_ context.Context, path string, args ...string) (Result, error) {
	name := filepath.Base(path)
	f.calls = append(f.calls, strings.Join(append([]string{name}, args...), " "))
	switch name {
	case "herdr-app":
		switch args[1] {
		case "layout.clone":
			if f.cloneCode != 0 {
				return Result{Code: f.cloneCode, Stderr: "herdr-app: no Herdr window"}, nil
			}
			var a struct{ As string }
			json.Unmarshal([]byte(args[2]), &a)
			f.write(filepath.Join(f.appHome, "layouts", a.As+".json"), mainLayout)
		case "layout.switch":
			if f.switchCode != 0 {
				return Result{Code: f.switchCode, Stderr: f.switchStderr}, nil
			}
		}
	case "brew":
		return Result{Stdout: filepath.Dir(f.notifierSrc) + "\n"}, nil
	case "terminal-notifier":
		return Result{Code: f.bannerCode}, nil
	case "crook":
		return Result{Code: f.notifyCode, Stderr: f.notifyStderr}, nil
	case "codesign":
		return Result{Code: f.codesignCode, Stderr: "codesign failed"}, nil
	case "hc":
		return Result{Code: f.hcCode, Stderr: "hc: no core"}, nil
	case "env":
		return Result{Stdout: "welcome\n<value>" + f.loginState + "</value>\n"}, nil
	case "launchctl":
		switch args[0] {
		case "getenv":
			return Result{Stdout: f.launchdState + "\n"}, nil
		case "bootstrap":
			if f.noBootstrap {
				return Result{Code: 5, Stderr: "Bootstrap failed: 5: Input/output error"}, nil
			}
			f.loaded = true
		case "bootout":
			f.loaded = false
		case "print":
			if !f.loaded {
				return Result{Code: 113}, nil
			}
		}
	case "systemctl":
		switch args[1] {
		case "disable":
			f.loaded = false
		case "show-environment":
			if f.noUserSession {
				return Result{Code: 1, Stderr: "Failed to connect to bus: No medium found"}, nil
			}
			return Result{Stdout: f.managerEnv}, nil
		case "restart":
			if f.noBootstrap {
				return Result{Code: 1, Stderr: "Job for crook-server.service failed"}, nil
			}
			f.loaded = true
		}
	case "loginctl":
		if f.linger {
			return Result{Stdout: "Linger=yes\n"}, nil
		}
		return Result{Stdout: "Linger=no\n"}, nil
	case "tailscale", "no-tailscale":
		switch strings.Join(args, " ") {
		case "status --json":
			return Result{Stdout: f.tailnet}, nil
		case "serve status --json":
			return Result{Stdout: f.served}, nil
		case "serve --bg --https=8738 http://127.0.0.1:8737":
			if f.notOperator {
				return Result{Code: 1, Stderr: "Access denied: serve config denied\n\nUse 'sudo tailscale serve --bg --https=8738 http://127.0.0.1:8737'.\nTo not require root, use 'sudo tailscale set --operator=$USER' once.\n"}, nil
			}
		}
	}
	return Result{}, nil
}

// RoundTrip answers a request to the server on localhost as a running server
// refuses one without a login.
func (f *fixture) RoundTrip(r *http.Request) (*http.Response, error) {
	if !f.loaded || r.URL.String() != "http://127.0.0.1:8737/v3/cards" {
		return nil, errors.New("connection refused")
	}
	return &http.Response{
		StatusCode: http.StatusForbidden,
		Header:     http.Header{"Server": {f.serverName}},
		Body:       io.NopCloser(strings.NewReader(`{"version":1,"result":"error","message":"refused"}`)),
		Request:    r,
	}, nil
}

// mainLayout is shaped like Herdr's main layout, in the places docking uses.
const mainLayout = `{"id": "root", "type": "row", "children": [
  {"id": "tabs", "type": "block", "size": {"px": 40}, "content": {"mod": "tabs"}},
  {"id": "panel", "type": "column", "children": [{"id": "panel-body", "type": "stack", "children": []}]}]}`

func (f *fixture) run() int {
	f.t.Helper()
	f.out.Reset()
	f.err.Reset()
	f.calls = nil
	code := Run(context.Background(), f.env, f.opts)
	f.t.Logf("exit %d\nstdout:\n%sstderr:\n%s", code, f.out.String(), f.err.String())
	return code
}

func (f *fixture) link() string {
	target, _ := os.Readlink(filepath.Join(f.appHome, "mods", "crook"))
	return target
}

func (f *fixture) layout(name string) any {
	f.t.Helper()
	b, err := os.ReadFile(filepath.Join(f.appHome, "layouts", name+".json"))
	if err != nil {
		f.t.Fatal(err)
	}
	v, err := decodeJSON(b)
	if err != nil {
		f.t.Fatal(err)
	}
	return v
}

func (f *fixture) switches() []string {
	var s []string
	for _, c := range f.calls {
		if strings.HasPrefix(c, "herdr-app do layout.switch") {
			s = append(s, c)
		}
	}
	return s
}

// modsIn counts the blocks that show the crook mod.
func modsIn(layout any) int {
	n := 0
	walk(layout, func(m map[string]any) any {
		if c, ok := m["content"].(map[string]any); ok && c["mod"] == "crook" {
			n++
		}
		return m
	})
	return n
}

func (f *fixture) wantStderr(t *testing.T, s string) {
	t.Helper()
	if !strings.Contains(f.err.String(), s) {
		t.Errorf("stderr lacks %q", s)
	}
}

func (f *fixture) wantStdout(t *testing.T, s string) {
	t.Helper()
	if !strings.Contains(f.out.String(), s) {
		t.Errorf("stdout lacks %q", s)
	}
}

func TestSetupInstallsStampsLinksAndDocks(t *testing.T) {
	f := newFixture(t)
	if code := f.run(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	dir := filepath.Join(f.env.Home, ".local", "share", "crook", "herdr-mod")
	if f.link() != dir {
		t.Errorf("link -> %q, want %q", f.link(), dir)
	}
	for name, file := range mod {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || !bytes.Equal(got, file.Data) {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dir, StampFile)); string(b) != "1.2.0\n" {
		t.Errorf("stamp %q", b)
	}
	if n := modsIn(f.layout("crook")); n != 2 {
		t.Errorf("%d blocks show the mod, want 2", n)
	}
	// A first link has no stale mod to clear, so only setUpHerdr's switch runs.
	if s := f.switches(); !slices.Equal(s, []string{`herdr-app do layout.switch {"name":"crook"}`}) {
		t.Errorf("switches %q", s)
	}
	if !slices.Contains(f.calls, "terminal-notifier -title Crook -message Banners for new inbox cards will look like this. -group crook-notifier-test") {
		t.Errorf("no test banner in %q", f.calls)
	}
}

func TestSetupReplacesAnOldMod(t *testing.T) {
	f := newFixture(t)
	f.run()
	dir := filepath.Join(f.env.Home, ".local", "share", "crook", "herdr-mod")
	f.write(filepath.Join(dir, "gone.js"), "old")
	f.env.Version = "1.3.0"
	if code := f.run(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if _, err := os.Stat(filepath.Join(dir, "gone.js")); err == nil {
		t.Error("an old file is still there")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, StampFile)); string(b) != "1.3.0\n" {
		t.Errorf("stamp %q", b)
	}
	if s := f.switches(); len(s) != 1 {
		t.Errorf("the link did not move, but switches are %q", s)
	}
}

func TestSetupDocksInTheLayoutNamed(t *testing.T) {
	f := newFixture(t)
	f.opts.Layout = "mine"
	if code := f.run(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if n := modsIn(f.layout("mine")); n != 2 {
		t.Errorf("%d blocks show the mod, want 2", n)
	}
	if !slices.Contains(f.calls, `herdr-app do layout.clone {"as":"mine","name":"main"}`) {
		t.Errorf("no clone in %q", f.calls)
	}
}

func TestDockingPointsADockedPanelAndButtonAtTheModOnce(t *testing.T) {
	f := newFixture(t)
	f.run()
	file := filepath.Join(f.appHome, "layouts", "crook.json")
	b, _ := os.ReadFile(file)
	f.write(file, strings.ReplaceAll(string(b), `"mod": "crook"`, `"mod": "old"`))
	if code := f.run(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	f.wantStdout(t, "docked the crook mod in the layout crook")
	layout := f.layout("crook")
	if n := modsIn(layout); n != 2 {
		t.Errorf("%d blocks show the mod, want 2", n)
	}
	if n := countID(layout, "inbox-button"); n != 1 {
		t.Errorf("%d buttons", n)
	}
	f.run()
	f.wantStdout(t, "the layout crook already shows the crook mod")
}

func TestASwitchThatFailsIsANoteNotAStepLeft(t *testing.T) {
	f := newFixture(t)
	f.run()
	f.switchCode = 1
	f.switchStderr = "herdr-app: no Herdr window"
	if code := f.run(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if strings.Contains(f.err.String(), "TODO:") {
		t.Errorf("stderr has a TODO: %q", f.err.String())
	}
	f.wantStdout(t, "could not switch Herdr to the layout crook")
	f.wantStdout(t, "open it in Herdr")
}

func TestACloneThatFailsNeedsAHerdrWindow(t *testing.T) {
	f := newFixture(t)
	f.cloneCode = 1
	if code := f.run(); code != 1 {
		t.Fatalf("exit %d", code)
	}
	f.wantStderr(t, "TODO: docking failed: could not clone Herdr's main layout as crook, which needs a Herdr window open")
	f.wantStderr(t, "run: crook setup")
}

func TestDockingNeedsTheMainLayoutsNodes(t *testing.T) {
	f := newFixture(t)
	f.write(filepath.Join(f.appHome, "layouts", "crook.json"), `{"id": "root", "type": "row", "children": []}`)
	if code := f.run(); code != 1 {
		t.Fatalf("exit %d", code)
	}
	f.wantStderr(t, `TODO: docking failed: crook has no "panel" node`)
	f.wantStderr(t, "run: crook setup")
}

func TestDockInboxPutsTheButtonBesideTheTabs(t *testing.T) {
	layout, _ := decodeJSON([]byte(mainLayout))
	docked := dockInbox(layout)
	want, _ := decodeJSON([]byte(`{"id": "root", "type": "row", "children": [
	  {"id": "tabs-row", "type": "row", "resizable": false, "size": {"px": 40}, "children": [
	    {"id": "tabs", "type": "block", "content": {"mod": "tabs"}},
	    {"id": "inbox-button", "type": "block", "size": {"px": 116}, "window_drag": true, "content": {"mod": "crook", "props": {"part": "button"}}}]},
	  {"id": "panel", "type": "column", "children": [{"id": "panel-body", "type": "stack", "children": [
	    {"id": "inbox", "type": "block", "content": {"mod": "crook", "props": {"bare": true, "part": "panel"}}}]}]}]}`))
	if canonical(docked) != canonical(want) {
		t.Errorf("docked\n%s\nwant\n%s", canonical(docked), canonical(want))
	}
	if canonical(dockInbox(docked)) != canonical(docked) {
		t.Error("docking twice changed the layout")
	}
	if canonical(layout) != canonical(func() any { l, _ := decodeJSON([]byte(mainLayout)); return l }()) {
		t.Error("docking changed its argument")
	}
}

func TestDevLinksTheTreesModAndStampsNothing(t *testing.T) {
	f := newFixture(t)
	tree := t.TempDir()
	f.write(filepath.Join(tree, "surfaces", "herdr-mod", "mod.json"), "{}")
	f.opts.Dev = tree
	if code := f.run(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if want := filepath.Join(tree, "surfaces", "herdr-mod"); f.link() != want {
		t.Errorf("link -> %q, want %q", f.link(), want)
	}
	if _, err := os.Stat(filepath.Join(tree, "surfaces", "herdr-mod", StampFile)); err == nil {
		t.Error("a --dev mod was stamped")
	}
	if _, err := os.Stat(filepath.Join(f.env.Home, ".local", "share", "crook")); err == nil {
		t.Error("a --dev run wrote the build's mod")
	}
}

func TestDevNeedsASourceTree(t *testing.T) {
	f := newFixture(t)
	f.opts.Dev = t.TempDir()
	if code := f.run(); code != 1 {
		t.Fatalf("exit %d", code)
	}
	f.wantStderr(t, "is not a crook source tree")
	if f.link() != "" {
		t.Errorf("linked %q", f.link())
	}
}

func TestAMovedLinkSwitchesAwayAndBack(t *testing.T) {
	f := newFixture(t)
	f.run()
	tree := t.TempDir()
	f.write(filepath.Join(tree, "surfaces", "herdr-mod", "mod.json"), "{}")
	for _, dev := range []string{tree, ""} {
		f.opts.Dev = dev
		if code := f.run(); code != 0 {
			t.Fatalf("exit %d", code)
		}
		want := []string{`herdr-app do layout.switch {"name":"main"}`, `herdr-app do layout.switch {"name":"crook"}`}
		if s := f.switches(); !slices.Equal(s, want) {
			t.Errorf("--dev %q: switches %q, want %q", dev, s, want)
		}
	}
}

func TestANonLinkAtTheLinkPathIsLeftAlone(t *testing.T) {
	f := newFixture(t)
	path := filepath.Join(f.appHome, "mods", "crook")
	f.write(filepath.Join(path, "mod.json"), "{}")
	if code := f.run(); code != 1 {
		t.Fatalf("exit %d", code)
	}
	f.wantStderr(t, "is not a symlink")
	if fi, err := os.Lstat(path); err != nil || !fi.IsDir() {
		t.Errorf("the folder was touched: %v", err)
	}
}

func TestWithoutHerdrsAppNoModIsInstalled(t *testing.T) {
	f := newFixture(t)
	f.vars["CROOK_HERDR_APP"] = filepath.Join(t.TempDir(), "none")
	if code := f.run(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	f.wantStdout(t, "Herdr's app is not installed here")
	if f.link() != "" || len(f.changes()) != 0 || len(f.callsTo("herdr-app")) != 0 {
		t.Errorf("installed more: link %q, calls %q", f.link(), f.calls)
	}
}

func TestEachStepLeftIsNamedAndExitsOne(t *testing.T) {
	for _, c := range []struct {
		name  string
		setUp func(*fixture)
		want  string
	}{
		{"no crook", func(f *fixture) { os.Remove(filepath.Join(f.bin, "crook")) }, "crook is not on your login shell's PATH"},
		{"another crook", func(f *fixture) {
			f.env.Executable = filepath.Join(f.t.TempDir(), "crook")
			f.write(f.env.Executable, "")
		}, "this crook ("},
		{"hc fails", func(f *fixture) { f.hcCode = 1 }, "Herdr can't be read: hc ls: exit 1: hc: no core"},
		{"no gh", func(f *fixture) { os.Remove(filepath.Join(f.bin, "gh")) }, "gh is not on your login shell's PATH"},
		{"no herdr-app", func(f *fixture) { os.Remove(filepath.Join(f.bin, "herdr-app")) }, "herdr-app is not on your login shell's PATH"},
		{"no terminal-notifier", func(f *fixture) { os.Remove(filepath.Join(f.bin, "brew")) }, "for banners, run: brew install terminal-notifier && crook setup"},
		{"notifications not allowed", func(f *fixture) { f.bannerCode = 3 }, "notifications are not allowed for Crook"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			c.setUp(f)
			if code := f.run(); code != 1 {
				t.Fatalf("exit %d", code)
			}
			f.wantStderr(t, "TODO: "+c.want)
		})
	}
}

func TestTheRunningCrookMayBeALinkToThePathOne(t *testing.T) {
	f := newFixture(t)
	f.env.Executable = filepath.Join(t.TempDir(), "crook")
	if err := os.Symlink(filepath.Join(f.bin, "crook"), f.env.Executable); err != nil {
		t.Fatal(err)
	}
	if code := f.run(); code != 0 {
		t.Fatalf("exit %d", code)
	}
}

func TestTheNotifierIsACopyUnderItsOwnIdentity(t *testing.T) {
	f := newFixture(t)
	if code := f.run(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	app := filepath.Join(f.env.Home, "Applications", "Crook.app")
	plist := filepath.Join(app, "Contents", "Info.plist")
	for _, want := range []string{
		"plutil -replace CFBundleIdentifier -string app.dnbg.crook.notifier " + plist,
		"plutil -replace CFBundleName -string Crook " + plist,
		"plutil -replace CFBundleIconFile -string Herdr " + plist,
		"codesign --force --sign - " + app,
	} {
		if !slices.Contains(f.calls, want) {
			t.Errorf("no %q in %q", want, f.calls)
		}
	}
	if !sameContents(filepath.Join(f.herdrApp, "Contents", "Resources", "Herdr.icns"), filepath.Join(app, "Contents", "Resources", "Herdr.icns")) {
		t.Error("the copy lacks Herdr's icon")
	}
	if !sameContents(filepath.Join(f.notifierSrc, "Contents", "MacOS", "terminal-notifier"), filepath.Join(app, "Contents", "MacOS", "terminal-notifier")) {
		t.Error("the copy lacks terminal-notifier")
	}
}

func TestTheNotifierIsMadeAgainOnlyWhenItsSourcesChange(t *testing.T) {
	f := newFixture(t)
	f.run()
	f.run()
	f.wantStdout(t, "the banner notifier is installed")
	if slices.ContainsFunc(f.calls, func(c string) bool { return strings.HasPrefix(c, "codesign") }) {
		t.Errorf("made again with nothing changed: %q", f.calls)
	}
	for _, change := range []func(){
		func() { f.write(filepath.Join(f.herdrApp, "Contents", "Resources", "Herdr.icns"), "new icon") },
		func() {
			plist := filepath.Join(f.notifierSrc, "Contents", "Info.plist")
			os.Chmod(plist, 0o644)
			f.write(plist, "plist 2.1")
		},
	} {
		change()
		f.run()
		f.wantStdout(t, "installed "+filepath.Join(f.env.Home, "Applications", "Crook.app"))
	}
}

func TestBannersElsewhereAreNotSetUpYet(t *testing.T) {
	f := newFixture(t)
	f.env.OS = "freebsd"
	if code := f.run(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	f.wantStdout(t, "banners on freebsd are not set up yet")
	if slices.ContainsFunc(f.calls, func(c string) bool { return strings.HasPrefix(c, "brew") }) {
		t.Errorf("asked brew on freebsd: %q", f.calls)
	}
}

// linux makes the fixture a Linux machine with Herdr's app where its
// installer puts it.
func (f *fixture) linux() {
	f.env.OS = "linux"
	delete(f.vars, "CROOK_HERDR_APP")
	if err := os.MkdirAll(filepath.Join(f.env.Home, ".local", "share", "herdr-app"), 0o755); err != nil {
		f.t.Fatal(err)
	}
}

func TestSetupOnLinuxInstallsDocksAndPostsATestNotification(t *testing.T) {
	f := newFixture(t)
	f.linux()
	if code := f.run(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if want := filepath.Join(f.env.Home, ".local", "share", "crook", "herdr-mod"); f.link() != want {
		t.Errorf("link -> %q, want %q", f.link(), want)
	}
	if n := modsIn(f.layout("crook")); n != 2 {
		t.Errorf("%d blocks show the mod, want 2", n)
	}
	if !slices.Contains(f.calls, "crook notify post --group crook-notifier-test --title Crook --message Banners for new inbox cards will look like this.") {
		t.Errorf("no test notification in %q", f.calls)
	}
	f.wantStdout(t, "posted a test notification")
	if slices.ContainsFunc(f.calls, func(c string) bool { return strings.HasPrefix(c, "brew") }) {
		t.Errorf("asked brew on linux: %q", f.calls)
	}
}

func TestOnLinuxWithoutANotificationServiceBannersAreLeft(t *testing.T) {
	f := newFixture(t)
	f.linux()
	f.notifyCode = 1
	f.notifyStderr = "crook notify: no notification service answers on the session bus (ServiceUnknown); notifications need the desktop's notification daemon\n"
	if code := f.run(); code != 1 {
		t.Fatalf("exit %d", code)
	}
	f.wantStderr(t, "TODO: no banners: crook notify: no notification service answers on the session bus")
	if n := modsIn(f.layout("crook")); n != 2 {
		t.Errorf("%d blocks show the mod, want 2", n)
	}
}

func TestOnLinuxHerdrsAppIsFoundWhereItsInstallerPutsIt(t *testing.T) {
	f := newFixture(t)
	f.linux()
	os.Remove(filepath.Join(f.bin, "herdr-app"))
	if code := f.run(); code != 1 {
		t.Fatalf("exit %d", code)
	}
	f.wantStderr(t, "TODO: herdr-app is not on your login shell's PATH")
}

func TestOnLinuxHerdrAppOnThePathIsHerdrsApp(t *testing.T) {
	f := newFixture(t)
	f.linux()
	f.vars["XDG_DATA_HOME"] = t.TempDir()
	if code := f.run(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if f.link() == "" {
		t.Error("the mod was not linked")
	}
}

// onLinuxWithoutHerdr is a Linux machine with herdr-app neither on the
// login PATH nor where Herdr's installer puts it, whose operator answers
// answer when asked, or who can't be asked when answer is nil.
func onLinuxWithoutHerdr(t *testing.T, answer *bool) (*fixture, *[]string) {
	f := newFixture(t)
	f.linux()
	f.vars["XDG_DATA_HOME"] = t.TempDir()
	os.Remove(filepath.Join(f.bin, "herdr-app"))
	var asked []string
	if answer != nil {
		f.env.Ask = func(q string) (bool, bool) {
			if !strings.Contains(q, "Herdr's app") {
				return false, false
			}
			asked = append(asked, q)
			return *answer, true
		}
	}
	return f, &asked
}

func TestOnLinuxWithoutHerdrSetupAsksWhetherItIsInstalled(t *testing.T) {
	yes, no := true, false
	f, asked := onLinuxWithoutHerdr(t, &no)
	if code := f.run(); code != 0 {
		t.Fatalf("no: exit %d", code)
	}
	f.wantStdout(t, "Herdr's app is not installed here")
	if len(*asked) != 1 || !strings.Contains((*asked)[0], "Is Herdr's app installed on this computer?") {
		t.Errorf("asked %q", *asked)
	}

	f, _ = onLinuxWithoutHerdr(t, &yes)
	if code := f.run(); code != 1 {
		t.Fatalf("yes: exit %d", code)
	}
	f.wantStderr(t, "TODO: herdr-app is not on your login shell's PATH; put it there and run crook setup again")

	f, _ = onLinuxWithoutHerdr(t, nil)
	if code := f.run(); code != 0 {
		t.Fatalf("not asked: exit %d", code)
	}
	f.wantStdout(t, "Herdr's app is not installed here")
}

func TestAMacIsNotAsked(t *testing.T) {
	f := newFixture(t)
	f.vars["CROOK_HERDR_APP"] = filepath.Join(t.TempDir(), "none")
	f.env.Ask = func(q string) (bool, bool) {
		if strings.Contains(q, "Herdr's app") {
			t.Errorf("asked %q", q)
		}
		return false, false
	}
	if code := f.run(); code != 0 {
		t.Fatalf("exit %d", code)
	}
}

func TestTerminalAskTakesALineStartingWithYAsYes(t *testing.T) {
	for in, want := range map[string]bool{"y\n": true, " Yes\n": true, "n\n": false, "\n": false, "": false} {
		var out bytes.Buffer
		if got, answered := TerminalAsk(strings.NewReader(in), &out)("Installed?"); got != want || answered != (in != "") {
			t.Errorf("%q: %v, answered %v, want %v", in, got, answered, want)
		}
		if out.String() != "crook setup: Installed? [y/N] " {
			t.Errorf("asked %q", out.String())
		}
	}
}

func TestNoMessageNamesAScriptOrACheckout(t *testing.T) {
	for _, set := range []func(*fixture){
		func(f *fixture) {},
		func(f *fixture) {
			for _, cmd := range []string{"crook", "hc", "gh", "brew"} {
				os.Remove(filepath.Join(f.bin, cmd))
			}
		},
		func(f *fixture) { f.write(filepath.Join(f.appHome, "layouts", "crook.json"), `{}`) },
		func(f *fixture) {
			f.phone(true)
			f.noBootstrap = true
		},
		func(f *fixture) {
			f.phone(true)
			os.Remove(filepath.Join(f.bin, "tailscale"))
		},
	} {
		f := newFixture(t)
		set(f)
		f.run()
		all := f.out.String() + f.err.String()
		for _, word := range []string{".sh", "checkout"} {
			if strings.Contains(all, word) {
				t.Errorf("output names %q:\n%s", word, all)
			}
		}
	}
}

type shellRunner string

func (s shellRunner) Run(context.Context, string, ...string) (Result, error) {
	return Result{Stdout: string(s)}, nil
}

func TestLoginPathSkipsWhatStartupFilesPrint(t *testing.T) {
	got, err := LoginPath(context.Background(), shellRunner("welcome from a startup file\n<value>x\n\n<value>/a:/b</value>\n"), "zsh")
	if err != nil || got != "/a:/b" {
		t.Errorf("%q, %v", got, err)
	}
	if _, err := LoginPath(context.Background(), shellRunner("no path\n"), "zsh"); err == nil {
		t.Error("no error without a PATH")
	}
}

func TestANotifierThatFailedToBuildIsMadeAgain(t *testing.T) {
	f := newFixture(t)
	f.codesignCode = 1
	if code := f.run(); code != 1 {
		t.Fatalf("exit %d", code)
	}
	f.wantStderr(t, "TODO: could not make the banner notifier")
	f.codesignCode = 0
	if code := f.run(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	f.wantStdout(t, "posted a test banner")
}
