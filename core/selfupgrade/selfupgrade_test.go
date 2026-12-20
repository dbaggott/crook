package selfupgrade

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const latest = "v1.3.0"

// fixture is a machine with a fake Homebrew under homebrew/, a decoy brew on
// the login shell's PATH, and a fake release server, whose installer, like
// the fakes and the installed crook, logs what it was run with.
type fixture struct {
	t        *testing.T
	root     string
	loginBin string
	log      string
	// setup is what the installed crook logs when its setup runs.
	setup    string
	env      Env
	out, err bytes.Buffer
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	// Resolved, as the running crook's path is, since macOS's temporary
	// folder is under a symlink.
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, root: root, loginBin: filepath.Join(root, "login-bin"), log: filepath.Join(root, "log")}
	// A brew first on the login PATH that is not the Homebrew of the
	// running copy, whose own brew is under homebrew/.
	f.script(filepath.Join(f.loginBin, "brew"), `echo "wrong brew $*" >>"$FAKE_LOG"`)
	f.script(filepath.Join(root, "homebrew", "bin", "brew"), `echo "brew $* secs=$HOMEBREW_AUTO_UPDATE_SECS" >>"$FAKE_LOG"`)

	mux := http.NewServeMux()
	mux.HandleFunc("/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/releases/tag/"+latest, http.StatusFound)
	})
	mux.HandleFunc("/releases/tag/"+latest, func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("/"+latest+"/install.sh", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`echo "install PREFIX=$PREFIX CROOK_VERSION=$CROOK_VERSION" >>"$FAKE_LOG"; exit "${INSTALL_CODE:-0}"` + "\n"))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	f.env = Env{
		Version:       "1.2.0",
		LoginPath:     f.loginBin,
		Environ:       []string{"PATH=" + os.Getenv("PATH"), "FAKE_LOG=" + f.log, "PREFIX=/elsewhere", "CROOK_VERSION=v0.1.0"},
		LatestRelease: srv.URL + "/releases/latest",
		Installer:     func(tag string) string { return srv.URL + "/" + tag + "/install.sh" },
		HTTP:          srv.Client(),
		Stdin:         strings.NewReader(""),
		Out:           &f.out,
		Err:           &f.err,
	}
	return f
}

func (f *fixture) script(path, body string) {
	f.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		f.t.Fatal(err)
	}
}

// installed puts the running crook at path, under the fixture's root, and
// its folder on the login shell's PATH, after the decoy brew's.
func (f *fixture) installed(path string) string {
	f.t.Helper()
	path = filepath.Join(f.root, path)
	f.script(path, `echo "$0 $*" >>"$FAKE_LOG"; exit "${SETUP_CODE:-0}"`)
	f.env.Executable = path
	f.env.LoginPath = f.loginBin + string(filepath.ListSeparator) + filepath.Dir(path)
	f.setup = path + " setup"
	return path
}

func (f *fixture) run() int {
	f.t.Helper()
	return Run(context.Background(), f.env)
}

func (f *fixture) logged() []string {
	f.t.Helper()
	data, err := os.ReadFile(f.log)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		f.t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func (f *fixture) wantLogged(want ...string) {
	f.t.Helper()
	got := f.logged()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		f.t.Errorf("ran:\n%s\nwant:\n%s\nstderr: %s", strings.Join(got, "\n"), strings.Join(want, "\n"), f.err.String())
	}
}

func TestBrewInstallUpgradesThroughBrewThenRunsLoginPathSetup(t *testing.T) {
	f := newFixture(t)
	cellar := f.installed("homebrew/Cellar/crook/1.2.0/bin/crook")
	link := filepath.Join(f.root, "homebrew", "bin", "crook")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(cellar, link); err != nil {
		t.Fatal(err)
	}
	f.env.Executable = link
	f.env.LoginPath = f.loginBin + string(filepath.ListSeparator) + filepath.Dir(link)
	f.setup = link + " setup"

	if code := f.run(); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, f.err.String())
	}
	f.wantLogged("brew upgrade dbaggott/tap/crook secs=0", f.setup)
}

func TestCurlInstallRerunsTheInstallerIntoItsPrefixThenRunsSetup(t *testing.T) {
	f := newFixture(t)
	f.installed("prefix/bin/crook")

	if code := f.run(); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, f.err.String())
	}
	f.wantLogged("install PREFIX="+filepath.Join(f.root, "prefix")+" CROOK_VERSION="+latest, f.setup)
}

func TestCurlInstallAtTheLatestReleaseSaysSoAndStillRunsSetup(t *testing.T) {
	f := newFixture(t)
	f.installed("prefix/bin/crook")
	f.env.Version = strings.TrimPrefix(latest, "v")

	if code := f.run(); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, f.err.String())
	}
	f.wantLogged(f.setup)
	if !strings.Contains(f.out.String(), "is the latest release") {
		t.Errorf("stdout %q does not say it is the latest release", f.out.String())
	}
}

func TestSetupExitCodePassesThrough(t *testing.T) {
	f := newFixture(t)
	f.installed("prefix/bin/crook")
	f.env.Environ = append(f.env.Environ, "SETUP_CODE=3")

	if code := f.run(); code != 3 {
		t.Fatalf("exit %d, want setup's 3; stderr: %s", code, f.err.String())
	}
}

func TestFailedInstallRunsNoSetup(t *testing.T) {
	f := newFixture(t)
	f.installed("prefix/bin/crook")
	f.env.Environ = append(f.env.Environ, "INSTALL_CODE=1")

	if code := f.run(); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	f.wantLogged("install PREFIX=" + filepath.Join(f.root, "prefix") + " CROOK_VERSION=" + latest)
}

func TestRefusesACopyNoRouteInstalled(t *testing.T) {
	for _, tc := range []struct {
		name, path, version string
		readOnly            bool
	}{
		{name: "dev build in a prefix", path: "prefix/bin/crook", version: "dev"},
		{name: "go install", path: "go/bin/crook", version: "dev"},
		{name: "build outside a bin folder", path: "checkout/crook", version: "1.2.0"},
		{name: "unwritable folder", path: "system/bin/crook", version: "1.2.0", readOnly: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			exe := f.installed(tc.path)
			f.env.Version = tc.version
			if tc.readOnly {
				if os.Geteuid() == 0 {
					t.Skip("root can write to any folder")
				}
				dir := filepath.Dir(exe)
				if err := os.Chmod(dir, 0o555); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
			}

			if code := f.run(); code != 1 {
				t.Fatalf("exit %d, want 1", code)
			}
			f.wantLogged()
			for _, route := range []string{"brew install dbaggott/tap/crook", "curl installer"} {
				if !strings.Contains(f.err.String(), route) {
					t.Errorf("stderr %q does not name %q", f.err.String(), route)
				}
			}
		})
	}
}

func TestRefusesWhenTheLoginPathCrookIsAnotherCopy(t *testing.T) {
	f := newFixture(t)
	exe := f.installed("prefix/bin/crook")
	other := filepath.Join(f.loginBin, "crook")
	f.script(other, `echo "other $*" >>"$FAKE_LOG"`)

	if code := f.run(); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	f.wantLogged()
	for _, path := range []string{exe, other} {
		if !strings.Contains(f.err.String(), path) {
			t.Errorf("stderr %q does not name %s", f.err.String(), path)
		}
	}
}
