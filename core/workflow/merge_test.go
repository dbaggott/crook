package workflow

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/config"
	"github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/inbox"
)

const pr = "https://github.com/o/r/pull/5"

// fakeRunner prints out, or fails with err, and records each call.
type fakeRunner struct {
	out   string
	err   error
	calls [][]string
}

func (f *fakeRunner) Run(_ context.Context, path string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, append([]string{path}, args...))
	return []byte(f.out), f.err
}

// scriptsDir is an installed performer directory: both scripts, empty and
// executable.
func scriptsDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{CommandScript, MergeScript} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func performer(dir string, r Runner) Performer {
	return Performer{Runner: r, Scripts: func() (string, error) { return dir, nil }}
}

func TestMergeRunsTheScriptWithThePR(t *testing.T) {
	dir := scriptsDir(t)
	r := &fakeRunner{out: "pr=" + pr + " form=plain reason=none head=abc decided_by=" + pr + " ready=now\nresult=MERGED\n"}
	performer(dir, r).Merge(t.Context(), pr)
	want := [][]string{{filepath.Join(dir, MergeScript), "--pr=" + pr}}
	if !reflect.DeepEqual(r.calls, want) {
		t.Errorf("calls = %q, want %q", r.calls, want)
	}
}

func TestMergeResults(t *testing.T) {
	line := "pr=" + pr + " form=after-checks reason=none head=abc decided_by=" + pr + " ready=after-checks\n"
	cases := []struct {
		name, out string
		result    string
		msgHas    []string
	}{
		{"merged", line + "result=MERGED\n", inbox.ResultOK, []string{"Merged"}},
		{"auto-merge", line + "result=AUTO-MERGE\n", inbox.ResultOK, []string{"Auto-merge is on"}},
		{"queued", line + "result=QUEUED\n", inbox.ResultOK, []string{"Merge requested"}},
		{"not ready", line + "result=NOT-READY\n", inbox.ResultError, []string{"not ready", "form after-checks", "reason none"}},
		{"not ready with a reason", strings.Replace(line, "form=after-checks reason=none", "form=none reason=dirty", 1) + "result=NOT-READY\n",
			inbox.ResultError, []string{"form none", "reason dirty"}},
		{"refused merge", line + "result=ERROR reason=merge-failed\n", inbox.ResultError, []string{"merge-failed"}},
		{"failed read", "result=ERROR reason=pr-verdict\n", inbox.ResultError, []string{"pr-verdict"}},
		{"no result", "", inbox.ResultError, []string{"no result"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := performer(scriptsDir(t), &fakeRunner{out: c.out}).Merge(t.Context(), pr)
			if res.Version != inbox.ProtocolVersion || res.Result != c.result {
				t.Errorf("result = %+v, want %s", res, c.result)
			}
			for _, s := range c.msgHas {
				if !strings.Contains(res.Message, s) {
					t.Errorf("message %q lacks %q", res.Message, s)
				}
			}
		})
	}
}

func TestMergeRefusesWithoutRunning(t *testing.T) {
	for _, url := range []string{"https://github.com/o/r/issues/5", "https://github.com/o/r;id/pull/5", "https://github.com/o/r/pull/5 x"} {
		r := &fakeRunner{}
		if res := performer(scriptsDir(t), r).Merge(t.Context(), url); res.Result != inbox.ResultError || len(r.calls) != 0 {
			t.Errorf("%s: result %+v, calls %q", url, res, r.calls)
		}
	}
	r := &fakeRunner{}
	m := Performer{Runner: r, Scripts: func() (string, error) { return "", errors.New("nowhere") }}
	if res := m.Merge(t.Context(), pr); res.Result != inbox.ResultError || res.Message != "nowhere" || len(r.calls) != 0 {
		t.Errorf("no scripts: result %+v, calls %q", res, r.calls)
	}
}

func TestMergeScriptFailure(t *testing.T) {
	r := &fakeRunner{err: errors.New("merge-pr.sh: exit status 2: boom")}
	res := performer(scriptsDir(t), r).Merge(t.Context(), pr)
	if res.Result != inbox.ResultError || !strings.Contains(res.Message, "boom") {
		t.Errorf("result = %+v", res)
	}
}

// env is a getenv that knows only vars.
func env(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

// record writes setup's record under xdg, naming dir.
func record(t *testing.T, xdg, dir string) {
	t.Helper()
	path := filepath.Join(xdg, config.File)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"other":1,"performer":"`+dir+`"}`), 0o644); err != nil {
		t.Fatal(err)
	}
}

// cached installs versions under home's plugin cache, each with an installed
// performer in its scripts, and returns the cache.
func cached(t *testing.T, home string, versions ...string) string {
	t.Helper()
	cache := filepath.Join(home, pluginCache)
	for _, v := range versions {
		dir := filepath.Join(cache, v, "scripts")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{CommandScript, MergeScript} {
			if err := os.WriteFile(filepath.Join(dir, name), nil, 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	return cache
}

// The variable wins over the record, which wins over the cache.
func TestFindScriptsOrder(t *testing.T) {
	home, xdg := t.TempDir(), t.TempDir()
	byVar, byRecord := scriptsDir(t), scriptsDir(t)
	cache := cached(t, home, "2026.12.40")
	record(t, xdg, byRecord)
	vars := map[string]string{ScriptsEnv: byVar, "XDG_CONFIG_HOME": xdg}
	if got, err := FindScripts(env(vars), home); err != nil || got != byVar {
		t.Errorf("variable: %q, %v; want %q", got, err, byVar)
	}
	delete(vars, ScriptsEnv)
	if got, err := FindScripts(env(vars), home); err != nil || got != byRecord {
		t.Errorf("record: %q, %v; want %q", got, err, byRecord)
	}
	delete(vars, "XDG_CONFIG_HOME")
	if got, err := FindScripts(env(vars), home); err != nil || got != filepath.Join(cache, "2026.12.40", "scripts") {
		t.Errorf("cache: %q, %v", got, err)
	}
}

// Without $XDG_CONFIG_HOME the record is under home's .config.
func TestFindScriptsRecordUnderHome(t *testing.T) {
	home := t.TempDir()
	dir := scriptsDir(t)
	record(t, filepath.Join(home, ".config"), dir)
	if got, err := FindScripts(env(nil), home); err != nil || got != dir {
		t.Errorf("got %q, %v; want %q", got, err, dir)
	}
}

func TestFindScriptsNewestCached(t *testing.T) {
	home := t.TempDir()
	cache := cached(t, home, "2026.9.99", "2026.12.40", "2026.12.7")
	for _, d := range []string{"latest", "2027.x.1"} {
		if err := os.MkdirAll(filepath.Join(cache, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(cache, "2027.1.1"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := FindScripts(env(nil), home)
	if want := filepath.Join(cache, "2026.12.40", "scripts"); err != nil || got != want {
		t.Errorf("newest = %q, %v; want %q", got, err, want)
	}
}

// A directory missing either script, or holding one that is not executable,
// is not installed: the variable naming one is an error, and a record naming
// one gives way to the cache.
func TestFindScriptsNotInstalled(t *testing.T) {
	for _, c := range []struct {
		name  string
		spoil func(dir string) error
	}{
		{"no merge-command.sh", func(dir string) error { return os.Remove(filepath.Join(dir, CommandScript)) }},
		{"no merge-pr.sh", func(dir string) error { return os.Remove(filepath.Join(dir, MergeScript)) }},
		{"merge-pr.sh not executable", func(dir string) error { return os.Chmod(filepath.Join(dir, MergeScript), 0o644) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			home, xdg := t.TempDir(), t.TempDir()
			dir := scriptsDir(t)
			if err := c.spoil(dir); err != nil {
				t.Fatal(err)
			}
			if _, err := FindScripts(env(map[string]string{ScriptsEnv: dir}), home); err == nil || !strings.Contains(err.Error(), ScriptsEnv) {
				t.Errorf("variable: err = %v, want one naming %s", err, ScriptsEnv)
			}
			record(t, xdg, dir)
			vars := env(map[string]string{"XDG_CONFIG_HOME": xdg})
			if _, err := FindScripts(vars, home); err == nil || !strings.Contains(err.Error(), dir) {
				t.Errorf("record alone: err = %v, want one naming %s", err, dir)
			}
			cache := cached(t, home, "2026.12.40")
			if got, err := FindScripts(vars, home); err != nil || got != filepath.Join(cache, "2026.12.40", "scripts") {
				t.Errorf("record then cache: %q, %v", got, err)
			}
		})
	}
}

func TestFindScriptsNone(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, pluginCache, "latest"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := FindScripts(env(nil), home)
	if err == nil || !strings.Contains(err.Error(), ScriptsEnv) || !strings.Contains(err.Error(), "setup") {
		t.Errorf("err = %v, want one naming setup and %s", err, ScriptsEnv)
	}
}

func TestInstalled(t *testing.T) {
	if !performer(scriptsDir(t), &fakeRunner{}).Installed() {
		t.Error("a found directory: not installed")
	}
	p := Performer{Runner: &fakeRunner{}, Scripts: func() (string, error) { return "", errors.New("nowhere") }}
	if p.Installed() {
		t.Error("none found: installed")
	}
}

func TestComposeRunsTheScriptWithThePR(t *testing.T) {
	dir := scriptsDir(t)
	r := &fakeRunner{out: "pr=" + pr + " form=plain reason=none head=abc decided_by=" + pr + " ready=now\n── command ──\ngh pr merge 5\nresult=OK\n"}
	if _, err := performer(dir, r).Compose(t.Context(), pr); err != nil {
		t.Fatal(err)
	}
	want := [][]string{{filepath.Join(dir, CommandScript), "--pr=" + pr}}
	if !reflect.DeepEqual(r.calls, want) {
		t.Errorf("calls = %q, want %q", r.calls, want)
	}
}

func TestComposeOutput(t *testing.T) {
	line := func(form, reason string) string {
		return "pr=" + pr + " form=" + form + " reason=" + reason + " head=abc decided_by=" + pr + " ready=now\n"
	}
	stack := "s=; r=$(gh api -X PUT x) && u=1\nfor i in $(seq 40); do break; done"
	cases := []struct {
		name, out string
		want      inbox.MergeCommand
		errHas    string
	}{
		{"plain", line("plain", "none") + "── command ──\ngh pr merge 5 --squash\nresult=OK\n", inbox.MergeCommand{Form: "plain", Reason: "none", Command: "gh pr merge 5 --squash"}, ""},
		{"stack, with check lines", line("stack", "none") + "check=pending pr=" + pr + " name=ci\n── command ──\n" + stack + "\nresult=OK\n", inbox.MergeCommand{Form: "stack", Reason: "none", Command: stack}, ""},
		{"none", line("none", "not-approved") + "result=OK\n", inbox.MergeCommand{Form: "none", Reason: "not-approved"}, ""},
		{"failed read", "result=ERROR reason=pr-state\n", inbox.MergeCommand{}, "pr-state"},
		{"no result", line("plain", "none"), inbox.MergeCommand{}, "no result"},
		{"unknown form", line("later", "none") + "result=OK\n", inbox.MergeCommand{}, "no known form"},
		{"a form with no command", line("auto", "none") + "result=OK\n", inbox.MergeCommand{}, "no command"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := performer(scriptsDir(t), &fakeRunner{out: c.out}).Compose(t.Context(), pr)
			if c.errHas == "" && (err != nil || got != c.want) {
				t.Errorf("got %+v, %v; want %+v", got, err, c.want)
			}
			if c.errHas != "" && (err == nil || !strings.Contains(err.Error(), c.errHas)) {
				t.Errorf("err = %v, want one with %q", err, c.errHas)
			}
		})
	}
}

func TestComposeRefusesWithoutRunning(t *testing.T) {
	r := &fakeRunner{}
	if _, err := performer(scriptsDir(t), r).Compose(t.Context(), "https://github.com/o/r;id/pull/5"); err == nil || len(r.calls) != 0 {
		t.Errorf("err %v, calls %q", err, r.calls)
	}
}

// A script still running at the deadline is killed, and says so.
func TestComposeTimesOut(t *testing.T) {
	dir := scriptsDir(t)
	if err := os.WriteFile(filepath.Join(dir, CommandScript), []byte("#!/bin/sh\nsleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := performer(dir, ExecRunner{}).Compose(ctx, pr)
	if err == nil || !strings.Contains(err.Error(), "did not answer in time") {
		t.Errorf("err = %v", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("Compose returned after %s", d)
	}
}

// A script that exits 0 succeeded, though a child it left behind still holds
// its stdout.
func TestExecRunnerSucceedsPastALingeringChild(t *testing.T) {
	script := filepath.Join(t.TempDir(), "s.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho result=MERGED\nsleep 5 &\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := ExecRunner{}.Run(t.Context(), script)
	if err != nil || string(out) != "result=MERGED\n" {
		t.Errorf("out %q, err %v", out, err)
	}
}
