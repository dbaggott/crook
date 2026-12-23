package setup

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// status is Status's exit code, with what it printed left in f.out.
func (f *fixture) status() int {
	f.t.Helper()
	f.out.Reset()
	f.calls = nil
	code := Status(context.Background(), f.env)
	f.t.Logf("exit %d\n%s", code, f.out.String())
	return code
}

// published is what tailscale serve status prints once the server is
// published.
const published = `{"TCP": {"8738": {"HTTPS": true}}, "Web": {"mac.example.ts.net:8738": {"Handlers": {"/": {"Proxy": "http://127.0.0.1:8737"}}}}}`

func TestStatusOfAWorkingSetup(t *testing.T) {
	f, _ := newHooksFixture(t)
	f.served = published
	yes := true
	f.opts.Hooks, f.opts.Phone = &yes, &yes
	if code := f.run(); code != 0 {
		t.Fatalf("setup: exit %d", code)
	}
	if code := f.status(); code != 0 {
		t.Errorf("exit %d", code)
	}
	want := `crook   version 1.2.0
Herdr   crook's mod is installed
Hooks   installed in Claude Code, Codex, Antigravity CLI, OpenCode
Phone   the server is running
        it starts when you log in
        published at https://mac.example.ts.net:8738
`
	if f.out.String() != want {
		t.Errorf("got\n%swant\n%s", f.out.String(), want)
	}
	if got := f.changes(); len(got) != 0 {
		t.Errorf("tailscale %q", got)
	}
}

// What was never asked for is not a fault.
func TestStatusOfAMachineWithNothingSetUp(t *testing.T) {
	f, _ := newHooksFixture(t)
	f.vars["CROOK_HERDR_APP"] = filepath.Join(t.TempDir(), "none")
	if code := f.status(); code != 0 {
		t.Errorf("exit %d", code)
	}
	f.wantStdout(t, "Herdr   Herdr's app is not installed here")
	f.wantStdout(t, "Hooks   off; crook setup --hooks installs them in Claude Code")
	f.wantStdout(t, "Phone   off; crook setup --phone sets it up")
	if exists(f.env.Home) {
		t.Error("wrote to the home folder")
	}
}

// Herdr is one integration, and crook works without it.
func TestAMachineWithoutHerdrIsNoFault(t *testing.T) {
	eachOS(t, func(t *testing.T, f *fixture) {
		f.vars["CROOK_HERDR_APP"] = filepath.Join(t.TempDir(), "none")
		os.Remove(filepath.Join(f.bin, "hc"))
		os.Remove(filepath.Join(f.bin, "herdr-app"))
		if code := f.run(); code != 0 || f.err.Len() != 0 {
			t.Errorf("setup: exit %d", code)
		}
		f.wantStdout(t, "Herdr   not here; crook works without it\n")
		if code := f.status(); code != 0 {
			t.Errorf("status: exit %d", code)
		}
	})
	// Its app without its hc, which is not a fault either.
	f := newFixture(t)
	os.Remove(filepath.Join(f.bin, "hc"))
	if code := f.run(); code != 0 {
		t.Errorf("exit %d", code)
	}
	f.wantStdout(t, "Herdr   its hc is not on your login shell's PATH")
	f.wantStdout(t, "crook's mod is installed")
}

func TestStatusNamesWhatIsWrong(t *testing.T) {
	for _, c := range []struct {
		name  string
		spoil func(f *fixture, files map[string]string)
		want  string
	}{
		{"no gh", func(f *fixture, _ map[string]string) { os.Remove(filepath.Join(f.bin, "gh")) }, "gh is not on your login shell's PATH"},
		{"an upgrade without setup", func(f *fixture, _ map[string]string) { f.env.Version = "1.3.0" }, "Herdr   crook's mod is from crook 1.2.0; run crook setup"},
		{"hc fails", func(f *fixture, _ map[string]string) { f.hcCode = 1 }, "Herdr   Herdr can't be read: hc ls: exit 1: hc: no core"},
		{"no mod", func(f *fixture, _ map[string]string) { os.Remove(filepath.Join(f.appHome, "mods", "crook")) }, "Herdr   crook's mod is not installed"},
		{"hooks gone", func(f *fixture, files map[string]string) { os.Remove(files["codex"]) }, "Hooks   missing or out of date in Codex; run crook setup"},
		{"plugin changed", func(f *fixture, _ map[string]string) {
			f.write(filepath.Join(f.env.Home, ".config", "opencode", "plugins", "crook", "tui.js"), "old")
		}, "missing or out of date in OpenCode"},
		{"server down", func(f *fixture, _ map[string]string) { f.loaded = false }, "Phone   the server is not answering"},
		{"server gone", func(f *fixture, _ map[string]string) { os.Remove(f.plist()) }, "Phone   the server is not installed; run crook setup --phone"},
		{"server of an older crook", func(f *fixture, _ map[string]string) { f.serverName = "" }, "Phone   the server is running another version of crook"},
		{"machine renamed", func(f *fixture, _ map[string]string) {
			f.tailnet = strings.ReplaceAll(f.tailnet, "mac.example", "mac2.example")
		}, "name or login has changed; run crook setup --phone"},
		{"off but published", func(f *fixture, _ map[string]string) {
			os.Remove(f.plist())
			f.write(f.config(), `{"hooks": true, "phone": false}`)
		}, "Phone   off, but still published on your tailnet; run crook setup --no-phone"},
		{"not docked", func(f *fixture, _ map[string]string) { os.RemoveAll(filepath.Join(f.appHome, "layouts")) }, "Herdr   crook's mod is in none of your Herdr layouts"},
		{"no herdr-app", func(f *fixture, _ map[string]string) { os.Remove(filepath.Join(f.bin, "herdr-app")) }, "Herdr   herdr-app is not on your login shell's PATH"},
		{"not published", func(f *fixture, _ map[string]string) { f.served = "{}" }, "not published on your tailnet; run crook setup --phone"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, files := newHooksFixture(t)
			f.served = published
			yes := true
			f.opts.Hooks, f.opts.Phone = &yes, &yes
			if code := f.run(); code != 0 {
				t.Fatalf("setup: exit %d", code)
			}
			c.spoil(f, files)
			if code := f.status(); code != 1 {
				t.Errorf("exit %d", code)
			}
			f.wantStdout(t, c.want)
		})
	}
}

func TestStatusSaysWhenALinuxServerStarts(t *testing.T) {
	f := newLinuxFixture(t)
	f.serve()
	f.status()
	f.wantStdout(t, "it starts when this machine starts")
	f.linger = false
	f.status()
	f.wantStdout(t, "it starts when you log in, and stops when you log out")
}

func TestStatusOfHooksItCannotReadDoesNotSayThereIsNoAgent(t *testing.T) {
	f := newFixture(t)
	f.tool("codex")
	f.write(filepath.Join(f.env.Home, ".codex", "hooks.json"), "{")
	if code := f.status(); code != 1 {
		t.Errorf("exit %d", code)
	}
	f.wantStdout(t, "could not read Codex's")
	if strings.Contains(f.out.String(), "no coding agent found") {
		t.Error("said no coding agent was found")
	}
}
