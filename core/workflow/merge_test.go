package workflow

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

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

// scriptsDir is a scripts directory holding an empty merge-pr.sh.
func scriptsDir(t *testing.T) string {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, MergeScript), nil, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func merger(dir string, r Runner) Merger {
	return Merger{Runner: r, Scripts: func() (string, error) { return dir, nil }}
}

func TestMergeRunsTheScriptWithThePR(t *testing.T) {
	dir := scriptsDir(t)
	r := &fakeRunner{out: "pr=" + pr + " form=plain reason=none head=abc decided_by=" + pr + " ready=now\nresult=MERGED\n"}
	merger(dir, r).Merge(t.Context(), pr)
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
			res := merger(scriptsDir(t), &fakeRunner{out: c.out}).Merge(t.Context(), pr)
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
		if res := merger(scriptsDir(t), r).Merge(t.Context(), url); res.Result != inbox.ResultError || len(r.calls) != 0 {
			t.Errorf("%s: result %+v, calls %q", url, res, r.calls)
		}
	}
	r := &fakeRunner{}
	res := merger(t.TempDir(), r).Merge(t.Context(), pr)
	if res.Result != inbox.ResultError || !strings.Contains(res.Message, "no dnbg-workflow merge script") || len(r.calls) != 0 {
		t.Errorf("missing script: result %+v, calls %q", res, r.calls)
	}
	r = &fakeRunner{}
	m := Merger{Runner: r, Scripts: func() (string, error) { return "", errors.New("nowhere") }}
	if res := m.Merge(t.Context(), pr); res.Result != inbox.ResultError || res.Message != "nowhere" || len(r.calls) != 0 {
		t.Errorf("no scripts: result %+v, calls %q", res, r.calls)
	}
}

func TestMergeScriptFailure(t *testing.T) {
	r := &fakeRunner{err: errors.New("merge-pr.sh: exit status 2: boom")}
	res := merger(scriptsDir(t), r).Merge(t.Context(), pr)
	if res.Result != inbox.ResultError || !strings.Contains(res.Message, "boom") {
		t.Errorf("result = %+v", res)
	}
}

func TestFindScripts(t *testing.T) {
	none := func(string) string { return "" }
	home := t.TempDir()
	if _, err := FindScripts(none, home); err == nil || !strings.Contains(err.Error(), ScriptsEnv) {
		t.Errorf("no cache: err = %v, want one naming %s", err, ScriptsEnv)
	}
	cache := filepath.Join(home, pluginCache)
	for _, d := range []string{"2026.9.99", "2026.12.40", "2026.12.7", "latest", "2027.x.1"} {
		if err := os.MkdirAll(filepath.Join(cache, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(cache, "2027.1.1"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := FindScripts(none, home)
	if want := filepath.Join(cache, "2026.12.40", "scripts"); err != nil || got != want {
		t.Errorf("newest = %q, %v; want %q", got, err, want)
	}
	env := func(k string) string {
		if k == ScriptsEnv {
			return "/somewhere/scripts"
		}
		return ""
	}
	if got, err := FindScripts(env, home); err != nil || got != "/somewhere/scripts" {
		t.Errorf("override = %q, %v", got, err)
	}

	empty := t.TempDir()
	if err := os.MkdirAll(filepath.Join(empty, pluginCache, "latest"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := FindScripts(none, empty); err == nil {
		t.Error("no version: want an error")
	}
}
