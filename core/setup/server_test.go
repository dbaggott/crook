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

func (f *fixture) unit() string {
	return filepath.Join(f.env.Home, ".config", "systemd", "user", "crook-server.service")
}

// service is the file that defines the server's service on the fixture's OS.
func (f *fixture) service() string {
	if f.env.OS == "linux" {
		return f.unit()
	}
	return f.plist()
}

// newLinuxFixture is a Linux machine with a systemd user session whose
// services linger, and no Herdr app.
func newLinuxFixture(t *testing.T) *fixture {
	f := newFixture(t)
	f.env.OS = "linux"
	f.vars["CROOK_HERDR_APP"] = filepath.Join(t.TempDir(), "none")
	f.tool("systemctl")
	f.tool("loginctl")
	f.linger = true
	f.managerEnv = "HOME=" + f.env.Home + "\nPATH=/usr/local/bin:/usr/bin\n"
	return f
}

// eachOS runs test on a fixture of each OS the server can be set up on.
func eachOS(t *testing.T, test func(t *testing.T, f *fixture)) {
	for name, fixture := range map[string]func(*testing.T) *fixture{"darwin": newFixture, "linux": newLinuxFixture} {
		t.Run(name, func(t *testing.T) { test(t, fixture(t)) })
	}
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

// launchctlChanges is the launchctl calls other than the read of the
// environment launchd gives apps.
func (f *fixture) launchctlChanges() []string {
	return slices.DeleteFunc(f.callsTo("launchctl"), func(c string) bool { return c == "getenv XDG_STATE_HOME" })
}

// systemctlChanges is the systemctl calls other than the read of the user
// manager's environment.
func (f *fixture) systemctlChanges() []string {
	return slices.DeleteFunc(f.callsTo("systemctl"), func(c string) bool { return c == "--user show-environment" })
}

func (f *fixture) serve() int {
	f.phone(true)
	return f.run()
}

// phone has the next runs given --phone, or --no-phone.
func (f *fixture) phone(want bool) { f.opts.Phone = &want }

var domain = "gui/" + strconv.Itoa(os.Getuid())

func TestWithoutServeNoServerIsSetUp(t *testing.T) {
	eachOS(t, func(t *testing.T, f *fixture) {
		if code := f.run(); code != 0 {
			t.Fatalf("exit %d", code)
		}
		for _, path := range []string{f.service(), f.config()} {
			if _, err := os.Stat(path); err == nil {
				t.Errorf("%s was written", path)
			}
		}
		if c := slices.Concat(f.launchctlChanges(), f.systemctlChanges(), f.callsTo("loginctl"), f.changes()); len(c) != 0 {
			t.Errorf("calls %q", c)
		}
	})
}

func TestServeRecordsTheLoginStartsTheServerAndPublishesIt(t *testing.T) {
	eachOS(t, func(t *testing.T, f *fixture) {
		f.write(f.config(), `{"other": "/p", "server": {"login": "old"}}`)
		if code := f.serve(); code != 0 {
			t.Fatalf("exit %d", code)
		}
		var config any
		if err := json.Unmarshal([]byte(f.read(f.config())), &config); err != nil {
			t.Fatal(err)
		}
		want := map[string]any{"other": "/p", "phone": true, "server": map[string]any{"login": "me@example.com", "host": "mac.example.ts.net"}}
		if !jsonEqual(config, want) {
			t.Errorf("config %v, want %v", config, want)
		}
		if !f.loaded {
			t.Error("the server was not started")
		}
		if got := f.changes(); !slices.Equal(got, []string{"serve --bg --https=8738 http://127.0.0.1:8737"}) {
			t.Errorf("tailscale %q", got)
		}
		f.wantStdout(t, "published at https://mac.example.ts.net:8738")
	})
}

func TestThePlistRunsTheServerFromLogin(t *testing.T) {
	f := newFixture(t)
	f.env.LoginPath += ":/a&b"
	f.vars["CLAUDE_CONFIG_DIR"] = "/claude"
	if code := f.serve(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	plist := f.read(f.plist())
	for _, want := range []string{
		"<string>" + filepath.Join(f.bin, "crook") + "</string><string>serve</string>",
		"<key>PATH</key><string>" + f.bin + ":/a&amp;b</string>",
		"<key>XDG_CONFIG_HOME</key><string>" + filepath.Join(f.env.Home, ".config") + "</string>",
		"<key>XDG_STATE_HOME</key><string>" + filepath.Join(f.env.Home, ".local", "state") + "</string>",
		"<key>CLAUDE_CONFIG_DIR</key><string>/claude</string>",
		"<key>RunAtLoad</key><true/>",
		"<key>KeepAlive</key><true/>",
		"<key>ExitTimeOut</key><integer>300</integer>",
		"<key>StandardErrorPath</key><string>" + filepath.Join(f.env.Home, "Library", "Logs", "crook-server.log") + "</string>",
	} {
		if !strings.Contains(plist, want) {
			t.Errorf("plist lacks %q:\n%s", want, plist)
		}
	}
	if !slices.Contains(f.launchctlChanges(), "bootstrap "+domain+" "+f.plist()) {
		t.Errorf("launchctl %q", f.launchctlChanges())
	}
}

func jsonEqual(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

func TestServeReplacesAConfigThatIsNotAJSONObject(t *testing.T) {
	for _, text := range []string{"oops", "[1]", "null"} {
		eachOS(t, func(t *testing.T, f *fixture) {
			f.write(f.config(), text)
			if code := f.serve(); code != 0 {
				t.Fatalf("%s: exit %d", text, code)
			}
			if got := f.read(f.config()); !strings.Contains(got, `"login": "me@example.com"`) {
				t.Errorf("%s: config %s", text, got)
			}
		})
	}
}

func TestServeKeepsTheConfigsModeAndALinkToIt(t *testing.T) {
	eachOS(t, func(t *testing.T, f *fixture) {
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
	})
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
		if !serve {
			f.opts.Phone = nil
		}
		if code := f.run(); code != 0 {
			t.Fatalf("serve %v: exit %d", serve, code)
		}
		// bootout is launchd's SIGTERM, then SIGKILL after ExitTimeOut;
		// kickstart -k would kill.
		got := f.launchctlChanges()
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
	eachOS(t, func(t *testing.T, f *fixture) {
		f.served = `{"TCP": {"443": {"HTTPS": true}}, "Web": {"mac.example.ts.net:443": {"Handlers": {"/": {"Proxy": "http://127.0.0.1:3000"}}}}}`
		if code := f.serve(); code != 0 {
			t.Fatalf("exit %d", code)
		}
		if got := f.changes(); !slices.Equal(got, []string{"serve --bg --https=8738 http://127.0.0.1:8737"}) {
			t.Errorf("tailscale %q", got)
		}
	})
}

func TestServeLeavesItsOwnEntryAsItIs(t *testing.T) {
	eachOS(t, func(t *testing.T, f *fixture) {
		f.served = `{"TCP": {"8738": {"HTTPS": true}}, "Web": {"mac.example.ts.net:8738": {"Handlers": {"/": {"Proxy": "http://127.0.0.1:8737"}}}}}`
		if code := f.serve(); code != 0 {
			t.Fatalf("exit %d", code)
		}
		if got := f.changes(); len(got) != 0 {
			t.Errorf("tailscale %q", got)
		}
		f.wantStdout(t, "published at https://mac.example.ts.net:8738")
	})
}

func TestServePublishesAgainAfterTheMachineIsRenamed(t *testing.T) {
	eachOS(t, func(t *testing.T, f *fixture) {
		f.served = `{"TCP": {"8738": {"HTTPS": true}}, "Web": {"old.example.ts.net:8738": {"Handlers": {"/": {"Proxy": "http://127.0.0.1:8737"}}}}}`
		if code := f.serve(); code != 0 {
			t.Fatalf("exit %d", code)
		}
		if got := f.changes(); len(got) != 1 {
			t.Errorf("tailscale %q", got)
		}
	})
}

func TestAnotherEntryOnTheServersPortIsATODOAndIsKept(t *testing.T) {
	for _, held := range []string{
		`{"TCP": {"8738": {"TCPForward": "127.0.0.1:5432"}}}`,
		`{"TCP": {"8738": {"HTTPS": true}}, "Web": {"mac.example.ts.net:8738": {"Handlers": {"/": {"Proxy": "http://127.0.0.1:3000"}}}}}`,
		`{"TCP": {"8738": {"HTTPS": true}}, "Web": {"mac.example.ts.net:8738": {"Handlers": {"/": {"Proxy": "http://127.0.0.1:8737"}, "/x": {"Path": "/tmp"}}}}}`,
		`{"Foreground": {"s1": {"TCP": {"8738": {"HTTPS": true}}}}}`,
	} {
		eachOS(t, func(t *testing.T, f *fixture) {
			f.served = held
			if code := f.serve(); code != 1 {
				t.Fatalf("%s: exit %d", held, code)
			}
			f.wantStderr(t, "TODO: another tailscale serve entry has port 8738; remove it and run crook setup --phone")
			if got := f.changes(); len(got) != 0 {
				t.Errorf("%s: tailscale %q", held, got)
			}
		})
	}
}

func TestNoCertificatesIsATODOAndNothingIsPublished(t *testing.T) {
	eachOS(t, func(t *testing.T, f *fixture) {
		f.tailnet = strings.Replace(f.tailnet, `"CertDomains": ["mac.example.ts.net"]`, `"CertDomains": null`, 1)
		if code := f.serve(); code != 1 {
			t.Fatalf("exit %d", code)
		}
		f.wantStderr(t, "TODO: HTTPS certificates are not enabled")
		f.wantStderr(t, "run crook setup --phone")
		if got := f.changes(); len(got) != 0 {
			t.Errorf("tailscale %q", got)
		}
	})
}

func TestNoTailscaleOrNoLoginIsATODOAndNoServerIsSetUp(t *testing.T) {
	for _, c := range []struct {
		name  string
		setUp func(*fixture)
		want  string
	}{
		{"tagged", func(f *fixture) {
			f.tailnet = strings.Replace(f.tailnet, `"UserID": 12`, `"UserID": 12, "Tags": ["tag:server"]`, 1)
		}, "Tailscale gave no login and machine name; sign in to it and run crook setup --phone"},
		{"signed out", func(f *fixture) { f.tailnet = `{"Self": {"UserID": 0}}` }, "Tailscale gave no login"},
		{"no tailscale", func(f *fixture) { os.Remove(filepath.Join(f.bin, "tailscale")) }, "the server needs Tailscale; install it and run crook setup --phone"},
	} {
		t.Run(c.name, func(t *testing.T) {
			eachOS(t, func(t *testing.T, f *fixture) {
				c.setUp(f)
				if code := f.serve(); code != 1 {
					t.Fatalf("exit %d", code)
				}
				f.wantStderr(t, "TODO: "+c.want)
				if _, err := os.Stat(f.service()); err == nil {
					t.Error("the service was written")
				}
				if _, err := os.Stat(f.config()); err == nil {
					t.Error("the config was written")
				}
			})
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
	eachOS(t, func(t *testing.T, f *fixture) {
		f.noBootstrap = true
		if code := f.serve(); code != 1 {
			t.Fatalf("exit %d", code)
		}
		f.wantStderr(t, "TODO: the server did not start")
		f.wantStderr(t, map[string]string{
			"darwin": filepath.Join(f.env.Home, "Library", "Logs", "crook-server.log"),
			"linux":  "journalctl --user -u crook-server",
		}[f.env.OS])
		if got := f.changes(); len(got) != 0 {
			t.Errorf("tailscale %q", got)
		}
	})
}

func TestServeElsewhereIsNotSetUpYet(t *testing.T) {
	f := newFixture(t)
	f.env.OS = "freebsd"
	if code := f.serve(); code != 1 {
		t.Fatalf("exit %d", code)
	}
	f.wantStderr(t, "TODO: the server can't be set up on freebsd yet")
	if c := append(f.launchctlChanges(), f.callsTo("tailscale")...); len(c) != 0 {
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

func TestTheUnitRunsTheLoginPathCrookFromBoot(t *testing.T) {
	f := newLinuxFixture(t)
	f.env.LoginPath += `:/a%b"c`
	if code := f.serve(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	unit := f.read(f.unit())
	for _, want := range []string{
		`ExecStart="` + filepath.Join(f.bin, "crook") + `" serve`,
		`Environment="PATH=` + f.bin + `:/a%%b\"c"`,
		`Environment="XDG_CONFIG_HOME=` + filepath.Join(f.env.Home, ".config") + `"`,
		`Environment="XDG_STATE_HOME=` + filepath.Join(f.env.Home, ".local", "state") + `"`,
		"Restart=on-failure",
		"KillSignal=SIGTERM",
		"KillMode=mixed",
		"TimeoutStopSec=300",
		"RestartSec=5",
		"StartLimitIntervalSec=0",
		"WantedBy=default.target",
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("unit lacks %q:\n%s", want, unit)
		}
	}
	want := []string{"--user daemon-reload", "--user enable crook-server.service", "--user restart crook-server.service"}
	if got := f.systemctlChanges(); !slices.Equal(got, want) {
		t.Errorf("systemctl %q, want %q", got, want)
	}
}

func TestTheUnitQuotesTheCrookItRuns(t *testing.T) {
	f := newLinuxFixture(t)
	dir := filepath.Join(t.TempDir(), `my $HOME%n`)
	f.env.LoginPath = dir + ":" + f.env.LoginPath
	f.env.Executable = filepath.Join(dir, "crook")
	f.write(f.env.Executable, "")
	os.Chmod(f.env.Executable, 0o755)
	if code := f.serve(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if want := `ExecStart="` + strings.NewReplacer("$", "$$", "%", "%%").Replace(f.env.Executable) + `" serve`; !strings.Contains(f.read(f.unit()), want) {
		t.Errorf("unit lacks %q:\n%s", want, f.read(f.unit()))
	}
}

func TestALaterRunRestartsAnInstalledUnit(t *testing.T) {
	for _, serve := range []bool{false, true} {
		f := newLinuxFixture(t)
		f.serve()
		f.loaded = false
		if !serve {
			f.opts.Phone = nil
		}
		if code := f.run(); code != 0 {
			t.Fatalf("serve %v: exit %d", serve, code)
		}
		if got := f.callsTo("systemctl"); !slices.Contains(got, "--user restart crook-server.service") || !f.loaded {
			t.Errorf("serve %v: systemctl %q", serve, got)
		}
	}
}

func TestWithoutLingerTheServerIsSetUpAndEnablingItIsATODO(t *testing.T) {
	f := newLinuxFixture(t)
	f.linger = false
	if code := f.serve(); code != 1 {
		t.Fatalf("exit %d", code)
	}
	f.wantStderr(t, "TODO: the server runs only while you are logged in; to run it from boot, run sudo loginctl enable-linger $USER")
	if got := slices.Compact(f.callsTo("loginctl")); !slices.Equal(got, []string{"show-user " + strconv.Itoa(os.Getuid()) + " -p Linger"}) {
		t.Errorf("loginctl %q", got)
	}
	if !f.loaded || len(f.changes()) != 1 {
		t.Errorf("loaded %v, tailscale %q", f.loaded, f.changes())
	}
}

func TestTailscalesRefusalOfANonOperatorIsATODO(t *testing.T) {
	f := newLinuxFixture(t)
	f.notOperator = true
	if code := f.serve(); code != 1 {
		t.Fatalf("exit %d", code)
	}
	f.wantStderr(t, "TODO: Tailscale lets only root and its operator publish; run sudo tailscale set --operator=$USER, then crook setup --phone")
	if !f.loaded {
		t.Error("the server was not started")
	}
}

func TestNoSystemdUserSessionIsATODOAndNoServerIsSetUp(t *testing.T) {
	for name, setUp := range map[string]func(*fixture){
		"no session":   func(f *fixture) { f.noUserSession = true },
		"no systemctl": func(f *fixture) { os.Remove(filepath.Join(f.bin, "systemctl")) },
	} {
		t.Run(name, func(t *testing.T) {
			f := newLinuxFixture(t)
			setUp(f)
			if code := f.serve(); code != 1 {
				t.Fatalf("exit %d", code)
			}
			f.wantStderr(t, "TODO: the server needs a systemd user session, which systemctl --user could not reach; from a login with one, run crook setup --phone")
			for _, path := range []string{f.unit(), f.config()} {
				if _, err := os.Stat(path); err == nil {
					t.Errorf("%s was written", path)
				}
			}
			if c := f.changes(); len(c) != 0 {
				t.Errorf("tailscale %q", c)
			}
		})
	}
}

// The user manager looks for units under its own XDG_CONFIG_HOME, which need
// not be setup's, while the server reads the config setup wrote.
func TestTheUnitGoesWhereTheUserManagerLooks(t *testing.T) {
	for _, c := range []struct {
		name, managerConfig, want string
	}{
		{"the manager's own", "managed", "managed"},
		{"the manager has none", "", ".config"},
		{"quoted, as systemd prints a value with a space", "'odd dir'", ".config"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newLinuxFixture(t)
			setups := filepath.Join(f.env.Home, "dotconfig")
			f.vars["XDG_CONFIG_HOME"] = setups
			if c.managerConfig != "" {
				v := c.managerConfig
				if !strings.HasPrefix(v, "'") {
					v = filepath.Join(f.env.Home, v)
				}
				f.managerEnv += "XDG_CONFIG_HOME=" + v + "\n"
			}
			if code := f.serve(); code != 0 {
				t.Fatalf("exit %d", code)
			}
			unit := f.read(filepath.Join(f.env.Home, c.want, "systemd", "user", "crook-server.service"))
			if want := `Environment="XDG_CONFIG_HOME=` + setups + `"`; !strings.Contains(unit, want) {
				t.Errorf("unit lacks %q:\n%s", want, unit)
			}
			if _, err := os.Stat(filepath.Join(setups, "crook", "config.json")); err != nil {
				t.Errorf("the config is not under setup's XDG_CONFIG_HOME: %v", err)
			}
			if _, err := os.Stat(filepath.Join(setups, "systemd")); err == nil {
				t.Error("a unit was written under setup's XDG_CONFIG_HOME")
			}
			f.opts.Phone = nil
			f.loaded = false
			if f.run(); !f.loaded {
				t.Error("a later run did not find the unit to restart")
			}
		})
	}
}

// askedAboutPhone has setup ask, answers the question about the phone, and
// counts how often it was asked; no other question gets an answer.
func (f *fixture) askedAboutPhone(yes, answered bool) *int {
	asked := new(int)
	f.env.Ask = func(q string) (bool, bool) {
		if !strings.Contains(q, "phone") {
			return false, false
		}
		*asked++
		return yes, answered
	}
	return asked
}

func TestYesToThePhoneSetsTheServerUpAndIsNotAskedAgain(t *testing.T) {
	eachOS(t, func(t *testing.T, f *fixture) {
		asked := f.askedAboutPhone(true, true)
		for range 2 {
			if code := f.run(); code != 0 {
				t.Fatalf("exit %d", code)
			}
		}
		if *asked != 1 || !f.loaded || !strings.Contains(f.read(f.config()), "me@example.com") {
			t.Errorf("asked %d times, loaded %v", *asked, f.loaded)
		}
	})
}

func TestNoToThePhoneIsRemembered(t *testing.T) {
	eachOS(t, func(t *testing.T, f *fixture) {
		asked := f.askedAboutPhone(false, true)
		for range 2 {
			if code := f.run(); code != 0 {
				t.Fatalf("exit %d", code)
			}
			f.wantStdout(t, "off; crook setup --phone sets it up")
		}
		if *asked != 1 || f.loaded || len(f.changes()) != 0 {
			t.Errorf("asked %d times, loaded %v, tailscale %q", *asked, f.loaded, f.changes())
		}
		if code := f.serve(); code != 0 || !f.loaded {
			t.Errorf("--phone after a no: exit %d, loaded %v", code, f.loaded)
		}
	})
}

func TestAnUnansweredOrUnfinishedPhoneSetupIsAskedAboutAgain(t *testing.T) {
	for name, answered := range map[string]bool{"unanswered": false, "no tailscale": true} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			os.Remove(filepath.Join(f.bin, "tailscale"))
			asked := f.askedAboutPhone(answered, answered)
			f.run()
			f.run()
			if *asked != 2 || exists(f.config()) {
				t.Errorf("asked %d times, config written: %v", *asked, exists(f.config()))
			}
			if answered {
				f.wantStderr(t, "install it and run crook setup --phone")
			}
		})
	}
}

// A server set up before the answer was recorded.
func TestAnInstalledServerIsAYes(t *testing.T) {
	eachOS(t, func(t *testing.T, f *fixture) {
		f.serve()
		f.write(f.config(), `{"server": {"login": "me@example.com", "host": "mac.example.ts.net"}}`)
		f.opts.Phone = nil
		asked := f.askedAboutPhone(false, true)
		if code := f.run(); code != 0 || *asked != 0 || !f.loaded {
			t.Errorf("exit %d, asked %d times, loaded %v", code, *asked, f.loaded)
		}
	})
}

func TestAConfigThatCannotBeReadIsNotReplacedByAnAnswer(t *testing.T) {
	f := newFixture(t)
	f.write(f.config(), "{")
	asked := f.askedAboutPhone(true, true)
	f.run()
	if *asked != 0 || f.read(f.config()) != "{" {
		t.Errorf("asked %d times, config %s", *asked, f.read(f.config()))
	}
}

func TestNoPhoneRemovesTheServerAndItsEntry(t *testing.T) {
	const publish, off = "serve --bg --https=8738 http://127.0.0.1:8737", "serve --https=8738 off"
	// Tailscale turns off only an entry under the machine's present name.
	for host, want := range map[string][]string{"mac": {off}, "old": {publish, off}, "": nil} {
		eachOS(t, func(t *testing.T, f *fixture) {
			f.serve()
			if host != "" {
				f.served = strings.Replace(published, "mac.", host+".", 1)
			}
			f.phone(false)
			if code := f.run(); code != 0 {
				t.Fatalf("exit %d", code)
			}
			if f.loaded || exists(f.service()) {
				t.Errorf("loaded %v, service there %v", f.loaded, exists(f.service()))
			}
			if got := f.changes(); !slices.Equal(got, want) {
				t.Errorf("host %q: tailscale %q, want %q", host, got, want)
			}
			f.served = "{}"
			f.opts.Phone = nil
			if code := f.run(); code != 0 || f.loaded {
				t.Errorf("a later run: exit %d, loaded %v", code, f.loaded)
			}
			f.wantStdout(t, "off; crook setup --phone sets it up")
		})
	}
}

func TestAnEntryUnderAnotherNameWithoutCertificatesIsATODO(t *testing.T) {
	f := newFixture(t)
	f.serve()
	f.served = strings.Replace(published, "mac.", "old.", 1)
	f.tailnet = strings.Replace(f.tailnet, `"CertDomains": ["mac.example.ts.net"]`, `"CertDomains": null`, 1)
	f.phone(false)
	if code := f.run(); code != 1 || len(f.changes()) != 0 {
		t.Errorf("exit %d, tailscale %q", code, f.changes())
	}
	f.wantStderr(t, "tailscale serve reset")
}

func TestNoPhoneKeepsAConfigItCannotRead(t *testing.T) {
	f := newFixture(t)
	f.serve()
	f.write(f.config(), "{,")
	f.phone(false)
	if code := f.run(); code != 1 || f.read(f.config()) != "{," || f.loaded {
		t.Errorf("exit %d, config %s, loaded %v", code, f.read(f.config()), f.loaded)
	}
}

func TestALaterRunPublishesAServerThatIsNotPublished(t *testing.T) {
	eachOS(t, func(t *testing.T, f *fixture) {
		certified := f.tailnet
		f.tailnet = strings.Replace(f.tailnet, `"CertDomains": ["mac.example.ts.net"]`, `"CertDomains": null`, 1)
		if code := f.serve(); code != 1 {
			t.Fatalf("without certificates: exit %d", code)
		}
		f.opts.Phone = nil
		f.tailnet = certified
		if code := f.run(); code != 0 || len(f.changes()) != 1 {
			t.Errorf("exit %d, tailscale %q", code, f.changes())
		}
		f.served = published
		if code := f.run(); code != 0 || len(f.changes()) != 0 {
			t.Errorf("once published: exit %d, tailscale %q", code, f.changes())
		}
	})
}

func TestNoPhoneKeepsAnotherEntryOnThePort(t *testing.T) {
	f := newFixture(t)
	f.serve()
	f.served = `{"TCP": {"8738": {"TCPForward": "127.0.0.1:5432"}}}`
	f.phone(false)
	if code := f.run(); code != 0 || len(f.changes()) != 0 {
		t.Errorf("exit %d, tailscale %q", code, f.changes())
	}
}

func TestALaterRunRestartsButDoesNotPublishForAnotherLogin(t *testing.T) {
	eachOS(t, func(t *testing.T, f *fixture) {
		f.serve()
		recorded := f.read(f.config())
		f.opts.Phone = nil
		f.loaded = false
		f.tailnet = strings.NewReplacer("me@example.com", "me@work.com", "mac.example", "mac.work").Replace(f.tailnet)
		if code := f.run(); code != 1 || !f.loaded || len(f.changes()) != 0 {
			t.Errorf("exit %d, loaded %v, tailscale %q", code, f.loaded, f.changes())
		}
		f.wantStderr(t, "name or login has changed; to use the present ones, run crook setup --phone")
		if got := f.read(f.config()); got != recorded {
			t.Errorf("config %s, want %s", got, recorded)
		}
	})
}

func TestALaterRunRestartsTheServerWhileTailscaleIsSignedOut(t *testing.T) {
	for name, served := range map[string]string{
		"not published":             "{}",
		"another entry on the port": `{"TCP": {"8738": {"TCPForward": "127.0.0.1:5432"}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			eachOS(t, func(t *testing.T, f *fixture) {
				f.serve()
				f.opts.Phone = nil
				f.loaded = false
				f.served = served
				f.tailnet = `{"Self": {"UserID": 0}}`
				if code := f.run(); code != 1 || !f.loaded || len(f.changes()) != 0 {
					t.Errorf("exit %d, loaded %v, tailscale %q", code, f.loaded, f.changes())
				}
				f.wantStderr(t, "TODO: Tailscale gave no login and machine name; sign in to it and run crook setup\n")
			})
		})
	}
}

func TestNoPhoneWhileTailscaleIsSignedOutAsksToSignIn(t *testing.T) {
	eachOS(t, func(t *testing.T, f *fixture) {
		f.serve()
		f.served = published
		f.tailnet = `{"Self": {"UserID": 0}}`
		f.phone(false)
		if code := f.run(); code != 1 || f.loaded || len(f.changes()) != 0 {
			t.Errorf("exit %d, loaded %v, tailscale %q", code, f.loaded, f.changes())
		}
		f.wantStderr(t, "sign in to it and run crook setup --no-phone")
		if strings.Contains(f.err.String(), "reset") {
			t.Error("advised a reset of every entry")
		}
	})
}
