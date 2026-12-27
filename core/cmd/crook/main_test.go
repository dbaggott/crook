package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dbaggott/crook/core/assistant"
	"github.com/dbaggott/crook/core/config"
	"github.com/dbaggott/crook/core/github"
	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/integration"
	"github.com/dbaggott/crook/core/peer"
	"github.com/dbaggott/crook/core/process"
	"github.com/dbaggott/crook/core/push"
	"github.com/dbaggott/crook/core/serve"
	"github.com/dbaggott/crook/core/store"
	"github.com/dbaggott/crook/core/webpush"
	"github.com/dbaggott/crook/core/writer"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

// stubHC is one idle agent, t1 at turn 4 with foreground pid 4242, whose last
// report is report, or an unreadable one when that is empty. It is the table
// of the processes too.
type stubHC struct {
	report string
	// store holds the agent's record, once keep has made it.
	store *store.Store
	mu    sync.Mutex
	calls [][]string
}

// agent is the stub's agent.
var agent = store.Agent{Process: process.Process{Pid: 4242, Start: "5000"}}

// keep is the inbox of hc's agent, whose record it makes at the first call.
func (s *stubHC) keep(t *testing.T, gh *stubGH) *inbox.Inbox {
	t.Helper()
	if s.store == nil {
		s.store = store.Open(t.TempDir())
		s.reset(t)
	}
	in := newInbox(s.store, []integration.Integration{integration.NewHerdr(s)}, gh)
	in.Processes = s
	return in
}

// reset has the agent's record be only its report.
func (s *stubHC) reset(t *testing.T) {
	t.Helper()
	if err := s.store.Update(agent, func(r *store.Record, _ bool) error {
		*r = store.Record{Report: cmp.Or(s.report, "{oops"), Turn: store.Stopped, Integration: "herdr"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func (s *stubHC) Of(pid int) (process.Process, bool) { return agent.Process, pid == agent.Pid }

func (s *stubHC) Runs(p process.Process) bool { return p == agent.Process }

func (s *stubHC) OverShell(int) bool { return false }

func (s *stubHC) StartedSince(int, time.Time) (bool, error) { return false, nil }

// Stream reports nothing.
func (s *stubHC) Stream(ctx context.Context, _ func([]byte), _ ...string) error {
	<-ctx.Done()
	return ctx.Err()
}

func (s *stubHC) Run(_ context.Context, args ...string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, args)
	switch args[0] {
	case "ls":
		return []byte(`{"terminals":[{"address":"t1"}]}`), nil
	case "get":
		return json.Marshal(map[string]any{
			"address": "t1", "turn": 4,
			"status":     map[string]string{"app": "codex", "state": "idle"},
			"foreground": map[string]int{"pid": 4242},
		})
	case "label", "send":
		return []byte(`{}`), nil
	}
	return nil, fmt.Errorf("unexpected %q", args)
}

// stubGH answers `gh api` with repo and every other gh call with out, or
// fails when the answer is empty. A `gh pr merge` answers {}. With hang set,
// `gh api` answers only when its context ends. Once a merge ran, a PR it
// answers is merged.
type stubGH struct {
	out, repo string
	hang      bool
	merged    bool
	mu        sync.Mutex
	calls     [][]string
}

func (s *stubGH) Run(ctx context.Context, args ...string) ([]byte, error) {
	if args[0] == "api" && s.hang {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, args)
	answer := s.out
	switch {
	case args[0] == "api" && args[1] != "graphql":
		// No rule applies to any branch.
		answer = "[]"
	case args[0] == "api":
		answer = s.repo
	case len(args) > 1 && args[0] == "pr" && args[1] == "merge":
		s.merged = true
		answer = "{}"
	case s.merged:
		answer = strings.Replace(answer, `"state":"OPEN"`, `"state":"MERGED"`, 1)
	}
	if answer == "" {
		return nil, errors.New("gh pr: exit status 1: could not resolve host: api.github.com")
	}
	return []byte(answer), nil
}

func runCmd(t *testing.T, hc *stubHC, args ...string) (int, string, string) {
	t.Helper()
	return runWith(t, hc, &stubGH{}, args...)
}

func runWith(t *testing.T, hc *stubHC, gh *stubGH, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut strings.Builder
	code := run(t.Context(), hc.keep(t, gh), args, strings.NewReader(""), &out, &errOut)
	return code, out.String(), errOut.String()
}

// lsOne runs `ls --json` on hc and returns its one item.
func lsOne(t *testing.T, hc *stubHC) inbox.Item {
	t.Helper()
	code, out, errOut := runCmd(t, hc, "ls", "--json")
	if code != 0 {
		t.Fatalf("exit %d, stderr %s", code, errOut)
	}
	var l inbox.ItemList
	if err := json.Unmarshal([]byte(out), &l); err != nil || len(l.Items) != 1 {
		t.Fatalf("ls --json = %s (%v)", out, err)
	}
	return l.Items[0]
}

func TestLsExitsZeroOnABadReport(t *testing.T) {
	if it := lsOne(t, &stubHC{}); !strings.HasPrefix(it.ID, "4242-5000:4:stopped-") {
		t.Errorf("id = %s, want the fallback card at Herdr's turn", it.ID)
	}
}

func TestActFlags(t *testing.T) {
	last := func(hc *stubHC) string {
		c := hc.calls[len(hc.calls)-1]
		return c[0] + " " + c[len(c)-1]
	}
	hc := &stubHC{}
	stopped := lsOne(t, hc)
	code, out, errOut := runCmd(t, hc, "act", stopped.ID, "dismiss")
	if code != 0 || !strings.Contains(out, `"result":"ok"`) {
		t.Fatalf("exit %d, out %s, stderr %s", code, out, errOut)
	}
	if r, _, err := hc.store.Get(agent); r.Dismissed != stopped.ID {
		t.Errorf("dismissed %q, %v, want %s", r.Dismissed, err, stopped.ID)
	}

	hc = &stubHC{report: prReport}
	runCmd(t, hc, "act", "--answer", "m=a=b, hello there", "4242-5000:w4:turn", "reply")
	if got, want := last(hc), "send a=b, hello there"; got != want {
		t.Errorf("reply ran %q, want %q", got, want)
	}

	hc = &stubHC{report: `{"version":8,"writer":"test","time":1766246400000,"turn":4,"ended":true,"asks":[{"kind":"question","text":"One?","id":"1"},{"kind":"question","text":"Two?","id":"2"}]}`}
	runCmd(t, hc, "act", "4242-5000:w4:turn", "reply", "--answer", "1=first", "--answer", "2=second")
	if got := last(hc); !strings.Contains(got, "first") || !strings.Contains(got, "second") {
		t.Errorf("reply to two ran %q, want both answers", got)
	}
}

func TestLsPrintsALineForEachAsk(t *testing.T) {
	_, out, _ := runCmd(t, &stubHC{report: prReport}, "ls")
	if want := "4242-5000:w4:turn\t\tm\tcheck\tLook at it\n"; out != want {
		t.Errorf("ls = %q, want %q", out, want)
	}
}

func TestActStalePrintsStale(t *testing.T) {
	hc := &stubHC{}
	code, out, _ := runCmd(t, hc, "act", "4242-5000:3:stopped-00000000", "dismiss")
	if code != 0 || !strings.Contains(out, `"result":"stale"`) {
		t.Errorf("exit %d, out %s", code, out)
	}
	for _, c := range hc.calls {
		if c[0] == "label" || c[0] == "send" {
			t.Errorf("stale act wrote %q", c)
		}
	}
}

func TestUsage(t *testing.T) {
	for _, args := range [][]string{{}, {"nope"}, {"act", "4242-5000:w4:m"}, {"act", "4242-5000:w4:m", "reply", "extra"}, {"ls", "x"}, {"act", "a", "b", "--for", "1h"}, {"act", "a", "b", "--answer", "no key"}, {"act", "a", "b", "--choose", "no key"}, {"ask"}, {"ask", "q", "x", "--about", "w"}, {"wait"}, {"wait", "1", "2"}, {"withdraw"}, {"serve", "x"}, {"version", "x"}, {"setup", "x"}, {"setup", "--bogus"}, {"setup", "--hooks", "--no-hooks"}, {"setup", "--phone", "--no-phone"}, {"setup", "--serve", "--no-phone"}, {"status", "x"}, {"report"}, {"report", "x"}, {"report", "0"}, {"report", "1", "2"}, {"report", "1", "--bogus"}} {
		if code, _, _ := runCmd(t, &stubHC{}, args...); code != 2 {
			t.Errorf("%q: exit %d, want 2", args, code)
		}
	}
}

func TestSetupHelpNamesEveryFlagChoice(t *testing.T) {
	code, out, errs := runCmd(t, &stubHC{}, "setup", "--help")
	if code != 0 || errs != "" {
		t.Errorf("exit %d, stderr %q", code, errs)
	}
	for _, flag := range []string{"--hooks, --no-hooks", "--phone, --no-phone", "--layout", "--dev"} {
		if !strings.Contains(out, flag) {
			t.Errorf("help lacks %s", flag)
		}
	}
}

// A harness takes a hook's exit 2 as a refusal of the prompt or of the turn's
// end.
func TestHookExitsZeroWhateverItIsGiven(t *testing.T) {
	for _, args := range [][]string{{"hook"}, {"hook", "nope"}, {"hook", "claude"}, {"hook", "claude", "x"}, {"hook", "claude", "1", "x"}, {"hook", "--bogus"}} {
		if code, out, _ := runCmd(t, &stubHC{}, args...); code != 0 || out != "" {
			t.Errorf("%q: exit %d, printed %q", args, code, out)
		}
	}
}

func TestTheConfigSaysWhichSessionsAreInstructed(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	for _, name := range []string{"HC_TERMINAL_ID", "CLAUDE_CODE_ENTRYPOINT", writer.OffVariable} {
		t.Setenv(name, "")
	}
	told := func() bool {
		var out strings.Builder
		in := strings.NewReader(`{"hook_event_name":"SessionStart","source":"resume"}`)
		run(t.Context(), (&stubHC{}).keep(t, &stubGH{}), []string{"hook", "claude", "1"}, in, &out, io.Discard)
		return out.String() != ""
	}
	if !told() {
		t.Error("with no config, printed nothing")
	}
	path := filepath.Join(dir, "crook", "config.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	for text, want := range map[string]bool{`{"closingLine": "herdr"}`: false, `{"agents": "integrations"}`: false, `{"agents": "all"}`: true} {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if told() != want {
			t.Errorf("%s: told a session outside Herdr: %t", text, !want)
		}
	}
	os.Remove(path)
	t.Setenv(writer.OffVariable, "1")
	if told() {
		t.Error("told a session that crook is off for")
	}
}

// A plain build is dev, and a release sets its version at link time.
func TestVersion(t *testing.T) {
	if code, out, _ := runCmd(t, &stubHC{}, "version"); code != 0 || out != "dev\n" {
		t.Errorf("version: exit %d, %q", code, out)
	}
	if testing.Short() {
		t.Skip("builds crook")
	}
	bin := filepath.Join(t.TempDir(), "crook")
	if out, err := exec.Command("go", "build", "-ldflags", "-X main.version=1.2.3", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if out, err := exec.Command(bin, "version").Output(); err != nil || string(out) != "1.2.3\n" {
		t.Errorf("a release build's version: %q, %v", out, err)
	}
}

const prSubject = "https://github.com/o/r/pull/5"

// prReport is the report of t1's turn 4 whose one ask is about prSubject.
const prReport = `{"version":8,"writer":"test","time":1766246400000,"turn":4,"ended":true,"asks":[{"kind":"check","text":"Look at it","subject":"` + prSubject + `","id":"m"}]}`

// lsPRItem runs `ls --json` on prReport and returns its one item, after
// checking the output against the item-list schema.
func lsPRItem(t *testing.T, gh *stubGH) inbox.Item {
	t.Helper()
	code, out, errOut := runWith(t, &stubHC{report: prReport}, gh, "ls", "--json")
	if code != 0 {
		t.Fatalf("exit %d, stderr %s", code, errOut)
	}
	it := checkedItem(t, out)
	if len(it.Asks) != 1 || it.Asks[0].Subject == nil || it.Asks[0].Subject.URL != prSubject || it.Asks[0].Subject.Kind != github.PRKind {
		t.Fatalf("asks = %+v, want one about %s of kind %s", it.Asks, prSubject, github.PRKind)
	}
	var open *inbox.Action
	for i, a := range it.Asks[0].Actions {
		if a.ID == github.ActOpen {
			open = &it.Asks[0].Actions[i]
		}
	}
	if open == nil || open.Target == nil || open.Target.URL != prSubject {
		t.Errorf("open action = %+v in %+v", open, it.Asks[0].Actions)
	}
	return it
}

// checkedItem checks `ls --json`'s output against the item-list schema and
// returns its one item.
func checkedItem(t *testing.T, out string) inbox.Item {
	t.Helper()
	path, err := filepath.Abs("../../../protocol/item-list.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	s, err := jsonschema.NewCompiler().Compile(path)
	if err != nil {
		t.Fatal(err)
	}
	v, err := jsonschema.UnmarshalJSON(bytes.NewReader([]byte(out)))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Validate(v); err != nil {
		t.Errorf("ls output fails the schema: %v\n%s", err, out)
	}
	var l inbox.ItemList
	if err := json.Unmarshal([]byte(out), &l); err != nil || len(l.Items) != 1 {
		t.Fatalf("ls --json = %s (%v)", out, err)
	}
	return l.Items[0]
}

func TestLsGitHubPRFacts(t *testing.T) {
	gh := &stubGH{out: `{"title":"Add it","state":"OPEN","baseRefName":"main","reviewDecision":"APPROVED","statusCheckRollup":[{"__typename":"CheckRun","status":"COMPLETED","conclusion":"SUCCESS"}],"mergeable":"MERGEABLE","mergeStateStatus":"CLEAN","additions":3,"deletions":1,"closingIssuesReferences":[{"url":"https://github.com/o/r/issues/2"}]}`}
	it := lsPRItem(t, gh)
	var names []string
	for _, f := range it.Asks[0].Subject.Facts {
		names = append(names, f.Name)
	}
	want := []string{github.FactTitle, github.FactState, github.FactBase, github.FactReview, github.FactChecks, github.FactMergeable, github.FactDiff, github.FactCloses}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Errorf("fact names = %v, want %v", names, want)
	}
	if len(gh.calls) != 1 || gh.calls[0][2] != prSubject {
		t.Errorf("gh calls = %q", gh.calls)
	}
}

func TestLsGitHubUnreachable(t *testing.T) {
	it := lsPRItem(t, &stubGH{})
	if f := it.Asks[0].Subject.Facts; len(f) != 1 || f[0].Name != github.FactError || !strings.Contains(f[0].Value, "could not resolve host") {
		t.Errorf("facts = %+v, want one error fact carrying gh's error", f)
	}
}

func TestLsNonPRSubjectRunsNoGH(t *testing.T) {
	report := `{"version":8,"writer":"test","time":1766246400000,"turn":4,"ended":true,"asks":[{"kind":"check","text":"Look","subject":"https://github.com/o/r/issues/5"}]}`
	gh := &stubGH{}
	code, out, errOut := runWith(t, &stubHC{report: report}, gh, "ls", "--json")
	if code != 0 || strings.Contains(out, `"kind":"github-pr"`) || strings.Contains(out, `"facts"`) {
		t.Errorf("exit %d, out %s, stderr %s", code, out, errOut)
	}
	if len(gh.calls) != 0 {
		t.Errorf("gh calls = %q", gh.calls)
	}
}

func TestActRunsNoGH(t *testing.T) {
	gh := &stubGH{}
	code, out, errOut := runWith(t, &stubHC{report: prReport}, gh, "act", "4242-5000:w4:turn", "dismiss")
	if code != 0 || !strings.Contains(out, `"result":"ok"`) {
		t.Fatalf("exit %d, out %s, stderr %s", code, out, errOut)
	}
	if len(gh.calls) != 0 {
		t.Errorf("gh calls = %q", gh.calls)
	}
}

// mergeHead is the head mergeReport asks to merge.
const mergeHead = "1111111111111111111111111111111111111111"

// mergeReport is the report of t1's turn 4, from a writer other than crook,
// asking for prSubject's squash merge at mergeHead, with a command of its own.
const mergeReport = `{"version":8,"writer":"test","time":1766246400000,"turn":4,"ended":true,"asks":[{"kind":"merge","text":"Merge it","subject":"` + prSubject + `","command":"$(rm -rf ~)","head":"` + mergeHead + `","method":"squash","id":"m"}]}`

// noHeadReport is mergeReport without its head.
var noHeadReport = strings.Replace(mergeReport, `"head":"`+mergeHead+`",`, "", 1)

// mergeRepo is the answer to `gh api graphql` for a repo that allows squash and
// auto-merge.
const mergeRepo = `{"data":{"repository":{"viewerPermission":"ADMIN","viewerDefaultMergeMethod":"SQUASH","squashMergeAllowed":true,"mergeCommitAllowed":false,"rebaseMergeAllowed":false,"autoMergeAllowed":true,"ref":{"refUpdateRule":null}}}}`

// mergePR is `gh pr view` of prSubject: clean, at head, based on main.
func mergePR(head string) string {
	return `{"title":"Add it","state":"OPEN","headRefOid":"` + head + `","baseRefName":"main","reviewDecision":"APPROVED","statusCheckRollup":[],"mergeable":"MERGEABLE","mergeStateStatus":"CLEAN","additions":3,"deletions":1,"closingIssuesReferences":[]}`
}

// mergeGH is gh for a clean prSubject at head.
func mergeGH(head string) *stubGH { return &stubGH{out: mergePR(head), repo: mergeRepo} }

// lsMerge runs `ls --json` on report with gh, its subject reads bounded by
// timeout, and returns its one item, after checking the output against the
// item-list schema.
func lsMerge(t *testing.T, report string, gh *stubGH, timeout time.Duration) inbox.Item {
	t.Helper()
	in := (&stubHC{report: report}).keep(t, gh)
	in.ReadTimeout = timeout
	var out, errOut strings.Builder
	if code := run(t.Context(), in, []string{"ls", "--json"}, strings.NewReader(""), &out, &errOut); code != 0 {
		t.Fatalf("exit %d, stderr %s", code, errOut.String())
	}
	return checkedItem(t, out.String())
}

func hasAction(it inbox.Item, id string) bool {
	for _, a := range it.Asks[0].Actions {
		if a.ID == id {
			return true
		}
	}
	return false
}

func mergeFact(it inbox.Item) string {
	for _, f := range it.Asks[0].Subject.Facts {
		if f.Name == inbox.FactMerge {
			return f.Value
		}
	}
	return ""
}

// The card shows the command crook composes, pinned to the ask's head, never
// the ask's, and offers Merge whether or not there is one.
func TestLsComposesTheMergeCommand(t *testing.T) {
	const moved = "2222222222222222222222222222222222222222"
	cases := []struct {
		name    string
		gh      *stubGH
		command string
		fact    string
	}{
		{"plain", mergeGH(mergeHead), "gh pr merge 5 --repo o/r --squash --match-head-commit " + mergeHead, ""},
		{"head moved", mergeGH(moved), "", "nothing to merge: head-moved"},
		{"merged", &stubGH{out: strings.Replace(mergePR(mergeHead), `"state":"OPEN"`, `"state":"MERGED"`, 1), repo: mergeRepo}, "", "nothing to merge: merged"},
		{"repo unreadable", &stubGH{out: mergePR(mergeHead)}, "", "could not compose the merge command: could not read the repo's merge settings: gh pr: exit status 1: could not resolve host: api.github.com"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			it := lsMerge(t, mergeReport, c.gh, 0)
			if it.Asks[0].Command != c.command {
				t.Errorf("command = %q, want %q", it.Asks[0].Command, c.command)
			}
			if got := mergeFact(it); got != c.fact {
				t.Errorf("merge fact = %q, want %q", got, c.fact)
			}
			if !hasAction(it, inbox.ActMerge) {
				t.Error("no Merge")
			}
			if !hasAction(it, github.ActOpen) {
				t.Error("no Open")
			}
		})
	}
}

// A merge ask with no head gets the command, and Merge, at the pull request's
// own head. A press merges that commit, and nothing once the head has moved.
func TestMergeWithNoHeadOnTheAsk(t *testing.T) {
	const moved = "2222222222222222222222222222222222222222"
	want := "gh pr merge 5 --repo o/r --squash --match-head-commit " + mergeHead
	action := "merge-" + mergeHead
	if it := lsMerge(t, noHeadReport, mergeGH(mergeHead), 0); !hasAction(it, action) || it.Asks[0].Command != want {
		t.Errorf("actions %+v, command %q, want %s and %q", it.Asks[0].Actions, it.Asks[0].Command, action, want)
	}
	for head, result := range map[string]string{mergeHead: "Merged into main.", moved: "reason head-moved"} {
		gh := mergeGH(head)
		_, out, _ := runWith(t, &stubHC{report: noHeadReport}, gh, "act", "4242-5000:w4:turn", action, "--ask", "m")
		merged := slices.ContainsFunc(gh.calls, func(c []string) bool { return "gh "+strings.Join(c, " ") == want })
		if !strings.Contains(out, result) || merged != (head == mergeHead) {
			t.Errorf("head %s: out %s, gh calls %q", head, out, gh.calls)
		}
	}
}

func TestLsComposeOutOfTime(t *testing.T) {
	start := time.Now()
	gh := mergeGH(mergeHead)
	gh.hang = true
	it := lsMerge(t, mergeReport, gh, 200*time.Millisecond)
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("ls took %s", d)
	}
	if f := mergeFact(it); !strings.Contains(f, "did not answer in time") || !hasAction(it, inbox.ActMerge) || it.Asks[0].Command != "" {
		t.Errorf("merge fact %q, command %q, actions %+v", f, it.Asks[0].Command, it.Asks[0].Actions)
	}
}

// A Merge press runs `gh pr merge` pinned to the ask's head when the merge
// works now and tells the agent, and does neither when the head moved.
func TestActMerge(t *testing.T) {
	cases := []struct {
		name   string
		head   string
		code   int
		result string
		has    string
		merge  [][]string
		sent   []string
	}{
		{"plain", mergeHead, 0, inbox.ResultOK, "Merged into main.",
			[][]string{{"pr", "merge", "5", "--repo", "o/r", "--squash", "--match-head-commit", mergeHead}},
			[]string{"I merged https://github.com/o/r/pull/5."}},
		{"head moved", "2222222222222222222222222222222222222222", 1, inbox.ResultError, "reason head-moved", nil, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			hc := &stubHC{report: mergeReport}
			gh := mergeGH(c.head)
			code, out, errOut := runWith(t, hc, gh, "act", "4242-5000:w4:turn", "merge", "--ask", "m")
			var res inbox.ActResult
			if err := json.Unmarshal([]byte(out), &res); err != nil || code != c.code || res.Result != c.result || !strings.Contains(res.Message, c.has) {
				t.Errorf("exit %d, out %s, stderr %s", code, out, errOut)
			}
			var merges [][]string
			for _, call := range gh.calls {
				if call[0] == "pr" && call[1] == "merge" {
					merges = append(merges, call)
				}
			}
			if !reflect.DeepEqual(merges, c.merge) {
				t.Errorf("merges = %q, want %q", merges, c.merge)
			}
			var sent []string
			for _, call := range hc.calls {
				if call[0] == "send" {
					sent = append(sent, call[len(call)-1])
				}
			}
			if !slices.Equal(sent, c.sent) {
				t.Errorf("sent %q, want %q", sent, c.sent)
			}
		})
	}
}

// act --tell-later merges and tells no one, and tell sends what it left untold.
func TestActTellLater(t *testing.T) {
	sends := func(hc *stubHC) (sent []string) {
		for _, call := range hc.calls {
			if call[0] == "send" {
				sent = append(sent, call[len(call)-1])
			}
		}
		return sent
	}
	hc := &stubHC{report: mergeReport}
	const id, untold = "4242-5000:w4:turn", "I merged https://github.com/o/r/pull/5."
	code, out, errOut := runWith(t, hc, mergeGH(mergeHead), "act", id, "merge", "--ask", "m", "--tell-later")
	var res inbox.ActResult
	if err := json.Unmarshal([]byte(out), &res); err != nil || code != 0 || res.Untold != untold || len(sends(hc)) != 0 {
		t.Fatalf("exit %d, out %s, stderr %s, sent %q", code, out, errOut, sends(hc))
	}
	if code, out, errOut := runWith(t, hc, mergeGH(mergeHead), "tell", id, untold); code != 0 || !slices.Equal(sends(hc), []string{untold}) {
		t.Errorf("exit %d, out %s, stderr %s, sent %q", code, out, errOut, sends(hc))
	}
	if code, _, _ := runWith(t, hc, mergeGH(mergeHead), "tell", id); code != 2 {
		t.Errorf("tell with no text exited %d, want 2", code)
	}
}

// observedAt returns the time a served list carries, as its JSON has it.
func observedAt(list string) string {
	var l struct{ ObservedAtMs json.Number }
	_ = json.Unmarshal([]byte(list), &l)
	return l.ObservedAtMs.String()
}

// The server answers what `ls --json` and `act` print for the same Herdr,
// both naming this build's version.
func TestServeAnswersWhatTheCommandsPrint(t *testing.T) {
	was := version
	version = "1.2.3"
	t.Cleanup(func() { version = was })
	hc := &stubHC{report: prReport}
	in := hc.keep(t, &stubGH{})
	log := slog.New(slog.DiscardHandler)
	browsers, err := webpush.Open(filepath.Join(t.TempDir(), "browsers.json"), "mac.example.ts.net", http.DefaultClient, func() []inbox.PresenceEntry { return nil }, nil, time.Now, log)
	if err != nil {
		t.Fatal(err)
	}
	relay := peer.NewRelay(peer.Open(filepath.Join(t.TempDir(), "peers.json"), ""), "", nil, nil, 0, log)
	setting := assistant.File(filepath.Join(t.TempDir(), "assistant.json"))
	srv, err := serve.New(in, config.Server{Login: "me@example.com", Host: "mac.example.ts.net"}, nil, nil, push.NewPusher(&push.Phones{}, nil, "mac.example.ts.net", nil, log), browsers, nil, relay, &assistant.Autopilot{Inbox: in, Setting: setting, Sharing: assistant.NewSharing(setting, relay, time.Now, log), Now: time.Now, Log: log}, version, time.Now, log)
	if err != nil {
		t.Fatal(err)
	}
	l, err := serve.Listen(0)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- srv.Run(ctx, l) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run: %v", err)
		}
	}()
	ask := func(method, path, body string) (int, string) {
		t.Helper()
		r, err := http.NewRequestWithContext(t.Context(), method, "http://"+l.Addr().String()+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		r.Host = "mac.example.ts.net:8738"
		r.Header.Set(serve.LoginHeader, "me@example.com")
		r.Header.Set(serve.ClientHeader, "test")
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, string(data)
	}

	_, want, _ := runCmd(t, hc, "ls", "--json")
	if !strings.HasPrefix(want, `{"protocolVersion":7,"crookVersion":"1.2.3",`) {
		t.Errorf("ls --json does not name the versions: %s", want)
	}
	var code int
	var got string
	for range 500 {
		// The list is served before its facts are read.
		if code, got = ask("GET", "/v3/cards", ""); code == 200 && strings.Contains(got, `"facts"`) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Only the server stamps its list with a time.
	if strings.Contains(want, `"observedAtMs"`) {
		t.Errorf("ls --json prints a time: %s", want)
	}
	served, stamped := strings.CutSuffix(got, `,"observedAtMs":`+observedAt(got)+"}\n")
	if code != 200 || !stamped || served+"}\n" != want {
		t.Errorf("cards: %d %s\nls --json prints %s", code, got, want)
	}

	for _, c := range []struct {
		body string
		args []string
		code int
		has  string
	}{
		{`{"item":"4242-5000:w4:turn","action":"dismiss"}`, []string{"4242-5000:w4:turn", "dismiss"}, 200, `"result":"ok"`},
		{`{"item":"4242-5000:w4:turn","action":"reply","answers":[{"ask":"m","text":"yes"}]}`, []string{"4242-5000:w4:turn", "reply", "--answer", "m=yes"}, 200, `"result":"ok"`},
		{`{"item":"4242-5000:w4:turn","action":"reply","answers":[{"ask":"m","options":["yes"]}]}`, []string{"4242-5000:w4:turn", "reply", "--choose", "m=yes"}, 500, `no option`},
		{`{"item":"4242-5000:w3:turn","action":"dismiss"}`, []string{"4242-5000:w3:turn", "dismiss"}, 200, `"result":"stale"`},
		{`{"item":"4242-5000:w4:turn","action":"reply"}`, []string{"4242-5000:w4:turn", "reply"}, 500, `"result":"error"`},
	} {
		_, want, _ := runCmd(t, hc, append([]string{"act"}, c.args...)...)
		hc.reset(t)
		code, got := ask("POST", "/v3/act", c.body)
		if code != c.code || got != want || !strings.Contains(got, c.has) {
			t.Errorf("%s: %d %s\nact prints %s", c.body, code, got, want)
		}
		hc.reset(t)
	}
}
