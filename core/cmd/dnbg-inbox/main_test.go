package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/config"
	"github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/github"
	"github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/inbox"
	"github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/push"
	"github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/serve"
	"github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/workflow"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

// stubHC is one idle agent, t1 at turn 4 with foreground pid 4242, carrying
// label as its inbox.ask label, or an unreadable one when label is empty.
type stubHC struct {
	label string
	mu    sync.Mutex
	calls [][]string
}

func (s *stubHC) Run(_ context.Context, args ...string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, args)
	switch args[0] {
	case "ls":
		return []byte(`{"terminals":[{"address":"t1"}]}`), nil
	case "get":
		label := s.label
		if label == "" {
			label = "{oops"
		}
		return json.Marshal(map[string]any{
			"address": "t1", "turn": 4, "labels": map[string]string{"inbox.ask": label},
			"status":     map[string]string{"app": "codex", "state": "idle"},
			"foreground": map[string]int{"pid": 4242},
		})
	case "label", "send":
		return []byte(`{}`), nil
	}
	return nil, fmt.Errorf("unexpected %q", args)
}

// stubGH answers every gh call with out, or fails when out is empty.
type stubGH struct {
	out   string
	calls [][]string
}

func (s *stubGH) Run(_ context.Context, args ...string) ([]byte, error) {
	s.calls = append(s.calls, args)
	if s.out == "" {
		return nil, errors.New("gh pr: exit status 1: could not resolve host: api.github.com")
	}
	return []byte(s.out), nil
}

func runCmd(t *testing.T, hc *stubHC, args ...string) (int, string, string) {
	t.Helper()
	return runWith(t, hc, &stubGH{}, args...)
}

func runWith(t *testing.T, hc *stubHC, gh *stubGH, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut strings.Builder
	code := run(t.Context(), newInbox(hc, gh, workflow.Performer{Runner: &stubScript{}, Scripts: noScripts}), args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func noScripts() (string, error) { return "", errors.New("no merge performer is installed") }

// stubScript prints out for every script it runs, and records each argv.
type stubScript struct {
	out   string
	calls [][]string
}

func (s *stubScript) Run(_ context.Context, path string, args ...string) ([]byte, error) {
	s.calls = append(s.calls, append([]string{path}, args...))
	return []byte(s.out), nil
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

func TestLsExitsZeroOnBadLabel(t *testing.T) {
	if it := lsOne(t, &stubHC{}); !strings.HasPrefix(it.ID, "t1:4242:4:stopped-") {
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
	if got, want := last(hc), "label inbox.hidden="+stopped.ID; got != want {
		t.Errorf("dismiss ran %q, want %q", got, want)
	}

	hc = &stubHC{label: prLabel}
	runCmd(t, hc, "act", "--answer", "m=a=b, hello there", "t1:4242:w4:turn", "reply")
	if got, want := last(hc), "send a=b, hello there"; got != want {
		t.Errorf("reply ran %q, want %q", got, want)
	}

	hc = &stubHC{label: `{"version":1,"writer":"test","pid":4242,"turn":4,"ended":true,"asks":[{"kind":"question","text":"One?","id":"1"},{"kind":"question","text":"Two?","id":"2"}]}`}
	runCmd(t, hc, "act", "t1:4242:w4:turn", "reply", "--answer", "1=first", "--answer", "2=second")
	if got := last(hc); !strings.Contains(got, "first") || !strings.Contains(got, "second") {
		t.Errorf("reply to two ran %q, want both answers", got)
	}
}

func TestLsPrintsALineForEachAsk(t *testing.T) {
	_, out, _ := runCmd(t, &stubHC{label: prLabel}, "ls")
	if want := "t1:4242:w4:turn\t\tm\tcheck\tLook at it\n"; out != want {
		t.Errorf("ls = %q, want %q", out, want)
	}
}

func TestActStalePrintsStale(t *testing.T) {
	hc := &stubHC{}
	code, out, _ := runCmd(t, hc, "act", "t1:4242:3:stopped-00000000", "dismiss")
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
	for _, args := range [][]string{{}, {"nope"}, {"act", "t1:4242:w4:m"}, {"act", "t1:4242:w4:m", "reply", "extra"}, {"ls", "x"}, {"act", "a", "b", "--for", "1h"}, {"act", "a", "b", "--answer", "no key"}, {"act", "a", "b", "--choose", "no key"}, {"serve", "x"}} {
		if code, _, _ := runCmd(t, &stubHC{}, args...); code != 2 {
			t.Errorf("%q: exit %d, want 2", args, code)
		}
	}
}

const prSubject = "https://github.com/o/r/pull/5"

// prLabel is a label for t1's turn 4 whose one ask is about prSubject.
const prLabel = `{"version":1,"writer":"test","pid":4242,"turn":4,"ended":true,"asks":[{"kind":"check","text":"Look at it","subject":"` + prSubject + `","id":"m"}]}`

// lsPRItem runs `ls --json` on prLabel and returns its one item, after
// checking the output against the item-list schema.
func lsPRItem(t *testing.T, gh *stubGH) inbox.Item {
	t.Helper()
	code, out, errOut := runWith(t, &stubHC{label: prLabel}, gh, "ls", "--json")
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
	gh := &stubGH{out: `{"title":"Add it","state":"OPEN","reviewDecision":"APPROVED","statusCheckRollup":[{"__typename":"CheckRun","status":"COMPLETED","conclusion":"SUCCESS"}],"mergeable":"MERGEABLE","mergeStateStatus":"CLEAN","additions":3,"deletions":1,"closingIssuesReferences":[{"url":"https://github.com/o/r/issues/2"}]}`}
	it := lsPRItem(t, gh)
	var names []string
	for _, f := range it.Asks[0].Subject.Facts {
		names = append(names, f.Name)
	}
	want := []string{github.FactTitle, github.FactState, github.FactReview, github.FactChecks, github.FactMergeable, github.FactDiff, github.FactCloses}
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
	label := `{"version":1,"writer":"test","pid":4242,"turn":4,"ended":true,"asks":[{"kind":"check","text":"Look","subject":"https://github.com/o/r/issues/5"}]}`
	gh := &stubGH{}
	code, out, errOut := runWith(t, &stubHC{label: label}, gh, "ls", "--json")
	if code != 0 || strings.Contains(out, `"kind":"github-pr"`) || strings.Contains(out, `"facts"`) {
		t.Errorf("exit %d, out %s, stderr %s", code, out, errOut)
	}
	if len(gh.calls) != 0 {
		t.Errorf("gh calls = %q", gh.calls)
	}
}

func TestActRunsNoGH(t *testing.T) {
	gh := &stubGH{}
	code, out, errOut := runWith(t, &stubHC{label: prLabel}, gh, "act", "t1:4242:w4:turn", "dismiss")
	if code != 0 || !strings.Contains(out, `"result":"ok"`) {
		t.Fatalf("exit %d, out %s, stderr %s", code, out, errOut)
	}
	if len(gh.calls) != 0 {
		t.Errorf("gh calls = %q", gh.calls)
	}
}

// mergeLabel is a label for t1's turn 4, from a writer other than dnbg,
// asking for prSubject's merge with a command of its own.
const mergeLabel = `{"version":1,"writer":"test","pid":4242,"turn":4,"ended":true,"asks":[{"kind":"merge","text":"Merge it","subject":"` + prSubject + `","command":"$(rm -rf ~)","id":"m"}]}`

// Without a performer the card offers no Merge, and shows why in place of
// the ask's command.
func TestLsOffersNoMergeWithoutAPerformer(t *testing.T) {
	home := t.TempDir()
	absent := workflow.Performer{Runner: &stubScript{}, Scripts: func() (string, error) {
		return workflow.FindScripts(func(string) string { return "" }, home)
	}}
	var out, errOut strings.Builder
	if code := run(t.Context(), newInbox(&stubHC{label: mergeLabel}, &stubGH{}, absent), []string{"ls", "--json"}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d, stderr %s", code, errOut.String())
	}
	it := checkedItem(t, out.String())
	if hasAction(it, inbox.ActMerge) || it.Asks[0].Command != "" {
		t.Errorf("merge offered %v, command %q, want neither", hasAction(it, inbox.ActMerge), it.Asks[0].Command)
	}
	if f := mergeFact(it); !strings.Contains(f, "no merge performer is installed") || !strings.Contains(f, "run dnbg-workflow's setup") {
		t.Errorf("merge fact = %q, want why, naming setup", f)
	}
	code, out2, _ := runWith(t, &stubHC{label: mergeLabel}, &stubGH{}, "act", "t1:4242:w4:turn", "merge", "--ask", "m")
	if code != 0 || !strings.Contains(out2, `"result":"stale"`) {
		t.Errorf("act without a performer: exit %d, out %s", code, out2)
	}
}

// performerDir is a performer whose merge-command.sh is the shell script
// body, and whose merge-pr.sh fails if it is ever run.
func performerDir(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	scripts := map[string]string{
		workflow.CommandScript: "#!/bin/sh\n" + body + "\n",
		workflow.MergeScript:   "#!/bin/sh\nexit 9\n",
	}
	for name, text := range scripts {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// lsMerge runs `ls --json` on mergeLabel with the performer in dir, its
// subject reads bounded by timeout, and returns its one item, after checking
// the output against the item-list schema.
func lsMerge(t *testing.T, dir string, timeout time.Duration) inbox.Item {
	t.Helper()
	in := newInbox(&stubHC{label: mergeLabel}, &stubGH{}, workflow.Performer{Runner: workflow.ExecRunner{}, Scripts: func() (string, error) { return dir, nil }})
	in.ReadTimeout = timeout
	var out, errOut strings.Builder
	if code := run(t.Context(), in, []string{"ls", "--json"}, &out, &errOut); code != 0 {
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

// The card shows the command merge-command.sh composes, never the ask's, and
// offers Merge whether or not there is one.
func TestLsComposesTheMergeCommand(t *testing.T) {
	line := "pr=" + prSubject + " form=%s reason=%s head=abc decided_by=" + prSubject + " ready=now"
	stack := "s=; r=$(gh api -X PUT repos/o/r/pulls/5/merge-async) && u=1\nfor i in $(seq 40); do break; done; echo \"${s:-$r}\""
	cases := []struct {
		name, body string
		command    string
		fact       string
	}{
		{"plain", "printf '%s\\n── command ──\\ngh pr merge 5 --repo o/r --squash\\nresult=OK\\n' \"" + fmt.Sprintf(line, "plain", "none") + "\"",
			"gh pr merge 5 --repo o/r --squash", ""},
		{"stack", "cat <<'EOF'\n" + fmt.Sprintf(line, "stack", "none") + "\n── command ──\n" + stack + "\nresult=OK\nEOF",
			stack, ""},
		{"none", "echo '" + fmt.Sprintf(line, "none", "not-approved") + "'; echo result=OK",
			"", "nothing to merge yet: not-approved"},
		{"a script that fails", "echo boom >&2; exit 3",
			"", "could not compose the merge command: merge-command.sh: exit status 3: boom"},
		{"result=ERROR", "echo result=ERROR reason=pr-state",
			"", "could not compose the merge command: merge-command.sh failed (pr-state)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			it := lsMerge(t, performerDir(t, c.body), 0)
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

func TestLsComposeOutOfTime(t *testing.T) {
	start := time.Now()
	it := lsMerge(t, performerDir(t, "sleep 30"), 200*time.Millisecond)
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("ls took %s", d)
	}
	if f := mergeFact(it); !strings.Contains(f, "did not answer in time") || !hasAction(it, inbox.ActMerge) || it.Asks[0].Command != "" {
		t.Errorf("merge fact %q, command %q, actions %+v", f, it.Asks[0].Command, it.Asks[0].Actions)
	}
}

// Each result merge-pr.sh prints reaches act's result, and the script is run
// with the subject's URL alone.
func TestActMerge(t *testing.T) {
	line := "pr=" + prSubject + " form=after-checks reason=none head=abc decided_by=" + prSubject + " ready=after-checks\n"
	cases := []struct {
		out    string
		code   int
		result string
		has    string
	}{
		{line + "result=MERGED\n", 0, inbox.ResultOK, "Merged."},
		{line + "result=AUTO-MERGE\n", 0, inbox.ResultOK, "Auto-merge is on"},
		{line + "result=QUEUED\n", 0, inbox.ResultOK, "Merge requested"},
		{line + "result=NOT-READY\n", 1, inbox.ResultError, "(form after-checks, reason none)"},
		{"result=ERROR reason=repo-query\n", 1, inbox.ResultError, "repo-query"},
	}
	dir := performerDir(t, "exit 9")
	script := filepath.Join(dir, workflow.MergeScript)
	for _, c := range cases {
		sc := &stubScript{out: c.out}
		hc := &stubHC{label: mergeLabel}
		in := newInbox(hc, &stubGH{}, workflow.Performer{Runner: sc, Scripts: func() (string, error) { return dir, nil }})
		var out, errOut strings.Builder
		code := run(t.Context(), in, []string{"act", "t1:4242:w4:turn", "merge", "--ask", "m"}, &out, &errOut)
		var res inbox.ActResult
		if err := json.Unmarshal([]byte(out.String()), &res); err != nil || code != c.code || res.Result != c.result || !strings.Contains(res.Message, c.has) {
			t.Errorf("%q: exit %d, out %s, stderr %s", c.out, code, out.String(), errOut.String())
		}
		if want := [][]string{{script, "--pr=" + prSubject}}; !reflect.DeepEqual(sc.calls, want) {
			t.Errorf("script calls = %q, want %q", sc.calls, want)
		}
		for _, call := range hc.calls {
			if call[0] == "label" || call[0] == "send" {
				t.Errorf("merge wrote %q to Herdr", call)
			}
		}
	}
}

// quiet is an `hc events` that reports nothing.
type quiet struct{}

// timeOf returns the time a served list carries, as its JSON has it.
func timeOf(list string) string {
	var l struct{ Time json.Number }
	_ = json.Unmarshal([]byte(list), &l)
	return l.Time.String()
}

func (quiet) Stream(ctx context.Context, _ func([]byte), _ ...string) error {
	<-ctx.Done()
	return ctx.Err()
}

// The server answers what `ls --json` and `act` print for the same Herdr.
func TestServeAnswersWhatTheCommandsPrint(t *testing.T) {
	hc := &stubHC{label: prLabel}
	in := newInbox(hc, &stubGH{}, workflow.Performer{Runner: &stubScript{}, Scripts: noScripts})
	log := slog.New(slog.DiscardHandler)
	srv, err := serve.New(in, quiet{}, config.Server{Login: "me@example.com", Host: "mac.example.ts.net"}, push.NewPusher(&push.Phones{}, nil, "mac.example.ts.net", log), time.Now, log)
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
	var code int
	var got string
	for range 500 {
		// The list is served before its facts are read.
		if code, got = ask("GET", "/v2/cards", ""); code == 200 && strings.Contains(got, `"facts"`) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Only the server stamps its list with a time.
	if strings.Contains(want, `"time"`) {
		t.Errorf("ls --json prints a time: %s", want)
	}
	served, stamped := strings.CutSuffix(got, `,"time":`+timeOf(got)+"}\n")
	if code != 200 || !stamped || served+"}\n" != want {
		t.Errorf("cards: %d %s\nls --json prints %s", code, got, want)
	}

	for _, c := range []struct {
		body string
		args []string
		code int
		has  string
	}{
		{`{"item":"t1:4242:w4:turn","action":"dismiss"}`, []string{"t1:4242:w4:turn", "dismiss"}, 200, `"result":"ok"`},
		{`{"item":"t1:4242:w4:turn","action":"reply","answers":[{"ask":"m","text":"yes"}]}`, []string{"t1:4242:w4:turn", "reply", "--answer", "m=yes"}, 200, `"result":"ok"`},
		{`{"item":"t1:4242:w4:turn","action":"reply","answers":[{"ask":"m","option":"yes"}]}`, []string{"t1:4242:w4:turn", "reply", "--choose", "m=yes"}, 500, `not an option`},
		{`{"item":"t1:4242:w3:turn","action":"dismiss"}`, []string{"t1:4242:w3:turn", "dismiss"}, 200, `"result":"stale"`},
		{`{"item":"t1:4242:w4:turn","action":"reply"}`, []string{"t1:4242:w4:turn", "reply"}, 500, `"result":"error"`},
	} {
		_, want, _ := runCmd(t, hc, append([]string{"act"}, c.args...)...)
		code, got := ask("POST", "/v2/act", c.body)
		if code != c.code || got != want || !strings.Contains(got, c.has) {
			t.Errorf("%s: %d %s\nact prints %s", c.body, code, got, want)
		}
	}
}
