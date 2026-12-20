package setup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func (f *fixture) plist() string {
	return filepath.Join(f.env.Home, "Library", "LaunchAgents", "app.dnbg.crook-server.plist")
}

func (f *fixture) config() string {
	return filepath.Join(f.env.Home, ".config", "crook", "config.json")
}

func (f *fixture) read(path string) string {
	f.t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		f.t.Fatal(err)
	}
	return string(b)
}

// callsTo is the calls made to the command name, without its name.
func (f *fixture) callsTo(name string) []string {
	var calls []string
	for _, c := range f.calls {
		if rest, ok := strings.CutPrefix(c, name+" "); ok {
			calls = append(calls, rest)
		}
	}
	return calls
}

// changes is the tailscale calls that change something.
func (f *fixture) changes() []string {
	return slices.DeleteFunc(f.callsTo("tailscale"), func(c string) bool { return strings.HasSuffix(c, "--json") })
}

func (f *fixture) serve() int {
	f.opts.Serve = true
	return f.run()
}

var domain = "gui/" + strconv.Itoa(os.Getuid())

func TestWithoutServeNoServerIsSetUp(t *testing.T) {
	f := newFixture(t)
	if code := f.run(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	for _, path := range []string{f.plist(), f.config()} {
		if _, err := os.Stat(path); err == nil {
			t.Errorf("%s was written", path)
		}
	}
	if c := append(f.callsTo("launchctl"), f.callsTo("tailscale")...); len(c) != 0 {
		t.Errorf("calls %q", c)
	}
}

func TestServeRecordsTheLoginStartsTheServerAndPublishesIt(t *testing.T) {
	f := newFixture(t)
	f.env.LoginPath += ":/a&b"
	f.write(f.config(), `{"other": "/p", "server": {"login": "old"}}`)
	if code := f.serve(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	var config any
	if err := json.Unmarshal([]byte(f.read(f.config())), &config); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"other": "/p", "server": map[string]any{"login": "me@example.com", "host": "mac.example.ts.net"}}
	if !jsonEqual(config, want) {
		t.Errorf("config %v, want %v", config, want)
	}
	plist := f.read(f.plist())
	for _, want := range []string{
		"<string>" + filepath.Join(f.bin, "crook") + "</string><string>serve</string>",
		"<key>PATH</key><string>" + f.bin + ":/a&amp;b</string>",
		"<key>XDG_CONFIG_HOME</key><string>" + filepath.Join(f.env.Home, ".config") + "</string>",
		"<key>XDG_STATE_HOME</key><string>" + filepath.Join(f.env.Home, ".local", "state") + "</string>",
		"<key>RunAtLoad</key><true/>",
		"<key>KeepAlive</key><true/>",
		"<key>ExitTimeOut</key><integer>300</integer>",
		"<key>StandardErrorPath</key><string>" + filepath.Join(f.env.Home, "Library", "Logs", "crook-server.log") + "</string>",
	} {
		if !strings.Contains(plist, want) {
			t.Errorf("plist lacks %q:\n%s", want, plist)
		}
	}
	if !slices.Contains(f.callsTo("launchctl"), "bootstrap "+domain+" "+f.plist()) {
		t.Errorf("launchctl %q", f.callsTo("launchctl"))
	}
	if got := f.changes(); !slices.Equal(got, []string{"serve --bg --https=8738 http://127.0.0.1:8737"}) {
		t.Errorf("tailscale %q", got)
	}
	f.wantStdout(t, "published at https://mac.example.ts.net:8738")
}

func jsonEqual(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

func TestServeReplacesAConfigThatIsNotAJSONObject(t *testing.T) {
	for _, text := range []string{"oops", "[1]", "null"} {
		f := newFixture(t)
		f.write(f.config(), text)
		if code := f.serve(); code != 0 {
			t.Fatalf("%s: exit %d", text, code)
		}
		if got := f.read(f.config()); !strings.Contains(got, `"login": "me@example.com"`) {
			t.Errorf("%s: config %s", text, got)
		}
	}
}

func TestServeKeepsTheConfigsModeAndALinkToIt(t *testing.T) {
	f := newFixture(t)
	real := filepath.Join(t.TempDir(), "config.json")
	f.write(real, `{"other": 1}`)
	os.Chmod(real, 0o600)
	os.MkdirAll(filepath.Dir(f.config()), 0o755)
	if err := os.Symlink(real, f.config()); err != nil {
		t.Fatal(err)
	}
	if code := f.serve(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if fi, err := os.Lstat(f.config()); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link was replaced: %v", err)
	}
	if fi, _ := os.Stat(real); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode().Perm())
	}
	if got := f.read(real); !strings.Contains(got, `"other": 1`) || !strings.Contains(got, "me@example.com") {
		t.Errorf("config %s", got)
	}
}

func TestServeSetsUpWithoutHerdrsApp(t *testing.T) {
	f := newFixture(t)
	f.vars["CROOK_HERDR_APP"] = filepath.Join(t.TempDir(), "none")
	if code := f.serve(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if !f.loaded || len(f.changes()) != 1 {
		t.Errorf("loaded %v, tailscale %q", f.loaded, f.changes())
	}
}

func TestALaterRunRestartsAnInstalledServerWithSIGTERM(t *testing.T) {
	for _, serve := range []bool{false, true} {
		f := newFixture(t)
		f.serve()
		f.opts.Serve = serve
		if code := f.run(); code != 0 {
			t.Fatalf("serve %v: exit %d", serve, code)
		}
		// bootout is launchd's SIGTERM, then SIGKILL after ExitTimeOut;
		// kickstart -k would kill.
		got := f.callsTo("launchctl")
		if len(got) < 2 || got[0] != "bootout "+domain+"/app.dnbg.crook-server" || got[len(got)-1] != "bootstrap "+domain+" "+f.plist() {
			t.Errorf("serve %v: launchctl %q", serve, got)
		}
		if slices.ContainsFunc(got, func(c string) bool { return strings.HasPrefix(c, "kickstart") }) {
			t.Errorf("serve %v: kickstart in %q", serve, got)
		}
		if !f.loaded || !strings.Contains(f.read(f.plist()), "<key>ExitTimeOut</key>") {
			t.Errorf("serve %v: loaded %v", serve, f.loaded)
		}
	}
}

func TestServeKeepsTheOtherTailscaleServeEntries(t *testing.T) {
	f := newFixture(t)
	f.served = `{"TCP": {"443": {"HTTPS": true}}, "Web": {"mac.example.ts.net:443": {"Handlers": {"/": {"Proxy": "http://127.0.0.1:3000"}}}}}`
	if code := f.serve(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if got := f.changes(); !slices.Equal(got, []string{"serve --bg --https=8738 http://127.0.0.1:8737"}) {
		t.Errorf("tailscale %q", got)
	}
}

func TestServeLeavesItsOwnEntryAsItIs(t *testing.T) {
	f := newFixture(t)
	f.served = `{"TCP": {"8738": {"HTTPS": true}}, "Web": {"mac.example.ts.net:8738": {"Handlers": {"/": {"Proxy": "http://127.0.0.1:8737"}}}}}`
	if code := f.serve(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if got := f.changes(); len(got) != 0 {
		t.Errorf("tailscale %q", got)
	}
	f.wantStdout(t, "published at https://mac.example.ts.net:8738")
}

func TestServePublishesAgainAfterTheMachineIsRenamed(t *testing.T) {
	f := newFixture(t)
	f.served = `{"TCP": {"8738": {"HTTPS": true}}, "Web": {"old.example.ts.net:8738": {"Handlers": {"/": {"Proxy": "http://127.0.0.1:8737"}}}}}`
	if code := f.serve(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if got := f.changes(); len(got) != 1 {
		t.Errorf("tailscale %q", got)
	}
}

func TestAnotherEntryOnTheServersPortIsATODOAndIsKept(t *testing.T) {
	for _, held := range []string{
		`{"TCP": {"8738": {"TCPForward": "127.0.0.1:5432"}}}`,
		`{"TCP": {"8738": {"HTTPS": true}}, "Web": {"mac.example.ts.net:8738": {"Handlers": {"/": {"Proxy": "http://127.0.0.1:3000"}}}}}`,
		`{"TCP": {"8738": {"HTTPS": true}}, "Web": {"mac.example.ts.net:8738": {"Handlers": {"/": {"Proxy": "http://127.0.0.1:8737"}, "/x": {"Path": "/tmp"}}}}}`,
		`{"Foreground": {"s1": {"TCP": {"8738": {"HTTPS": true}}}}}`,
	} {
		f := newFixture(t)
		f.served = held
		if code := f.serve(); code != 1 {
			t.Fatalf("%s: exit %d", held, code)
		}
		f.wantStderr(t, "TODO: another tailscale serve entry has port 8738; remove it and run crook setup --serve")
		if got := f.changes(); len(got) != 0 {
			t.Errorf("%s: tailscale %q", held, got)
		}
	}
}

func TestNoCertificatesIsATODOAndNothingIsPublished(t *testing.T) {
	f := newFixture(t)
	f.tailnet = strings.Replace(f.tailnet, `"CertDomains": ["mac.example.ts.net"]`, `"CertDomains": null`, 1)
	if code := f.serve(); code != 1 {
		t.Fatalf("exit %d", code)
	}
	f.wantStderr(t, "TODO: HTTPS certificates are not enabled")
	f.wantStderr(t, "run crook setup --serve")
	if got := f.changes(); len(got) != 0 {
		t.Errorf("tailscale %q", got)
	}
}

func TestNoTailscaleOrNoLoginIsATODOAndNoServerIsSetUp(t *testing.T) {
	for _, c := range []struct {
		name  string
		setUp func(*fixture)
		want  string
	}{
		{"tagged", func(f *fixture) {
			f.tailnet = strings.Replace(f.tailnet, `"UserID": 12`, `"UserID": 12, "Tags": ["tag:server"]`, 1)
		}, "Tailscale gave no login and machine name; sign in to it and run crook setup --serve"},
		{"signed out", func(f *fixture) { f.tailnet = `{"Self": {"UserID": 0}}` }, "Tailscale gave no login"},
		{"no tailscale", func(f *fixture) { os.Remove(filepath.Join(f.bin, "tailscale")) }, "the server needs Tailscale; install it and run crook setup --serve"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			c.setUp(f)
			if code := f.serve(); code != 1 {
				t.Fatalf("exit %d", code)
			}
			f.wantStderr(t, "TODO: "+c.want)
			if _, err := os.Stat(f.plist()); err == nil {
				t.Error("the plist was written")
			}
			if _, err := os.Stat(f.config()); err == nil {
				t.Error("the config was written")
			}
		})
	}
}

func TestTailscalesAppStandsInForATailscaleOffThePath(t *testing.T) {
	f := newFixture(t)
	if err := os.Rename(filepath.Join(f.bin, "tailscale"), f.vars["CROOK_TAILSCALE_APP"]); err != nil {
		t.Fatal(err)
	}
	if code := f.serve(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if got := f.callsTo("no-tailscale"); !slices.Contains(got, "serve --bg --https=8738 http://127.0.0.1:8737") {
		t.Errorf("the app's tailscale %q", got)
	}
}

func TestAServerThatDoesNotStartIsATODOAndIsNotPublished(t *testing.T) {
	f := newFixture(t)
	f.noBootstrap = true
	if code := f.serve(); code != 1 {
		t.Fatalf("exit %d", code)
	}
	f.wantStderr(t, "TODO: the server did not start")
	f.wantStderr(t, filepath.Join(f.env.Home, "Library", "Logs", "crook-server.log"))
	if got := f.changes(); len(got) != 0 {
		t.Errorf("tailscale %q", got)
	}
}

func TestServeElsewhereIsNotSetUpYet(t *testing.T) {
	f := newFixture(t)
	f.env.OS = "linux"
	if code := f.serve(); code != 1 {
		t.Fatalf("exit %d", code)
	}
	f.wantStderr(t, "TODO: the server can't be set up on linux yet")
	if c := append(f.callsTo("launchctl"), f.callsTo("tailscale")...); len(c) != 0 {
		t.Errorf("calls %q", c)
	}
}

// D10: the plist names the crook on the login PATH, which survives an
// upgrade, whatever path the running one has.
func TestThePlistNamesTheLoginPathCrook(t *testing.T) {
	for _, c := range []struct {
		name     string
		link     bool
		mismatch bool
	}{
		{"another file", false, true},
		{"a link to the same file", true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			f.env.Executable = filepath.Join(t.TempDir(), "Cellar", "crook")
			if c.link {
				os.MkdirAll(filepath.Dir(f.env.Executable), 0o755)
				if err := os.Symlink(filepath.Join(f.bin, "crook"), f.env.Executable); err != nil {
					t.Fatal(err)
				}
			} else {
				f.write(f.env.Executable, "")
			}
			code := f.serve()
			if want := "<string>" + filepath.Join(f.bin, "crook") + "</string><string>serve</string>"; !strings.Contains(f.read(f.plist()), want) {
				t.Errorf("plist lacks %q", want)
			}
			if c.mismatch {
				if code != 1 {
					t.Errorf("exit %d", code)
				}
				f.wantStderr(t, "TODO: this crook ("+f.env.Executable+") is not the one on your login shell's PATH")
			} else if code != 0 {
				t.Errorf("exit %d", code)
			}
		})
	}
}
