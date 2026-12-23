package setup

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const terminalKeeps = "agents started from this terminal keep their cards in "

func TestOneStateFolderIsNotMentioned(t *testing.T) {
	eachOS(t, func(t *testing.T, f *fixture) {
		check := func(what string) {
			t.Helper()
			if code := f.serve(); code != 0 || strings.Contains(f.out.String()+f.err.String(), terminalKeeps) {
				t.Errorf("%s: exit %d", what, code)
			}
		}
		check("all unset")
		same := filepath.Join(f.env.Home, ".local", "state")
		f.vars["XDG_STATE_HOME"] = same
		check("the default, set")
		other := filepath.Join(t.TempDir(), "state")
		f.vars["XDG_STATE_HOME"], f.launchdState, f.loginState = other, other, other
		check("all another")
		// One folder by two names.
		linked := filepath.Join(t.TempDir(), "linked")
		if err := os.MkdirAll(filepath.Join(other, "crook"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(other, linked); err != nil {
			t.Fatal(err)
		}
		f.vars["XDG_STATE_HOME"] = linked
		check("a link to it")
	})
}

func TestAServerThatReadsAnotherStateFolderIsNamedUntilSetupRunsAgain(t *testing.T) {
	eachOS(t, func(t *testing.T, f *fixture) {
		// What a definition has to escape.
		old, now := filepath.Join(t.TempDir(), `a "b" <&> 100% \n`), filepath.Join(t.TempDir(), "now")
		f.vars["XDG_STATE_HOME"], f.launchdState, f.loginState = old, old, old
		f.serve()
		f.vars["XDG_STATE_HOME"], f.launchdState, f.loginState = now, now, now
		if code := f.status(); code != 1 {
			t.Errorf("exit %d", code)
		}
		f.wantStdout(t, terminalKeeps+filepath.Join(now, "crook")+", but the server for your phone reads "+filepath.Join(old, "crook")+"; run crook setup from this terminal")
		f.opts.Phone = nil
		f.run()
		f.status()
		if strings.Contains(f.out.String(), terminalKeeps) {
			t.Error("still named after setup")
		}
	})
}

func TestAHerdrThatReadsAnotherStateFolderIsNamed(t *testing.T) {
	check := func(t *testing.T, f *fixture, there, fix string) {
		t.Helper()
		here := f.vars["XDG_STATE_HOME"]
		want := terminalKeeps + filepath.Join(here, "crook") + ", but Herdr's inbox reads " + filepath.Join(there, "crook") + "; " + fix
		if code := f.run(); code != 1 {
			t.Errorf("setup: exit %d", code)
		}
		f.wantStderr(t, want)
		if code := f.status(); code != 1 {
			t.Errorf("status: exit %d", code)
		}
		f.wantStdout(t, want)
	}
	t.Run("the app on a Mac", func(t *testing.T) {
		f := newFixture(t)
		// Its login shell's value is not what the app has.
		here := filepath.Join(t.TempDir(), "state")
		f.vars["XDG_STATE_HOME"], f.loginState = here, here
		check(t, f, filepath.Join(f.env.Home, ".local", "state"), "at each login, run launchctl setenv XDG_STATE_HOME "+here)
	})
	t.Run("hc alone", func(t *testing.T) {
		f := newLinuxFixture(t)
		os.Remove(filepath.Join(f.bin, "herdr-app"))
		f.vars["XDG_STATE_HOME"], f.loginState = filepath.Join(t.TempDir(), "state"), filepath.Join(t.TempDir(), "login")
		check(t, f, f.loginState, "set XDG_STATE_HOME where your login shell reads it")
	})
	t.Run("no Herdr", func(t *testing.T) {
		f := newLinuxFixture(t)
		os.Remove(filepath.Join(f.bin, "herdr-app"))
		os.Remove(filepath.Join(f.bin, "hc"))
		f.vars["XDG_STATE_HOME"] = filepath.Join(t.TempDir(), "state")
		if code := f.run(); code != 0 {
			t.Errorf("exit %d", code)
		}
	})
}

// The variable is taken out of the environment first, or a login shell started
// from this terminal would have this terminal's value.
func TestTheLoginShellsVariableIsNotTheTerminals(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", "/this/terminals")
	got, err := loginVariable(context.Background(), ExecRunner{}, "XDG_STATE_HOME", "/usr/bin/env", "-u", "XDG_STATE_HOME", "/bin/sh")
	if err != nil || got == "/this/terminals" {
		t.Errorf("%q, %v", got, err)
	}
}
