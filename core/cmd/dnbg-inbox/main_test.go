package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/github"
	"github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/inbox"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

// stubHC is one idle agent, t1 at turn 4, carrying label as its inbox.ask
// label, or an unreadable one when label is empty.
type stubHC struct {
	label string
	calls [][]string
}

func (s *stubHC) Run(_ context.Context, args ...string) ([]byte, error) {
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
			"status": map[string]string{"app": "codex", "state": "idle"},
		})
	case "label", "send":
		return []byte(`{}`), nil
	}
	return nil, fmt.Errorf("unexpected %q", args)
}

var clock = func() time.Time { return time.UnixMilli(1_800_000_000_000) }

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
	code := run(t.Context(), newInbox(hc, gh), args, clock, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestLsExitsZeroOnBadLabel(t *testing.T) {
	code, out, errOut := runCmd(t, &stubHC{}, "ls", "--json")
	if code != 0 {
		t.Fatalf("exit %d, stderr %s", code, errOut)
	}
	var l inbox.ItemList
	if err := json.Unmarshal([]byte(out), &l); err != nil || len(l.Items) != 1 || l.Items[0].ID != "t1:4:g" {
		t.Errorf("ls --json = %s (%v)", out, err)
	}
}

func TestActFlags(t *testing.T) {
	hc := &stubHC{}
	code, out, errOut := runCmd(t, hc, "act", "t1:4:g", "snooze", "--for", "15m")
	if code != 0 || !strings.Contains(out, `"result":"ok"`) {
		t.Fatalf("exit %d, out %s, stderr %s", code, out, errOut)
	}
	last := hc.calls[len(hc.calls)-1]
	want := fmt.Sprintf("inbox.snoozed.g=4:%d", clock().Add(15*time.Minute).UnixMilli())
	if last[len(last)-1] != want {
		t.Errorf("label argv %q, want %s", last, want)
	}

	hc = &stubHC{}
	runCmd(t, hc, "act", "--text", "hello there", "t1:4:g", "reply")
	last = hc.calls[len(hc.calls)-1]
	if last[0] != "send" || last[len(last)-1] != "hello there" {
		t.Errorf("reply argv %q", last)
	}

	hc = &stubHC{}
	runCmd(t, hc, "act", "t1:4:g", "snooze-agent")
	last = hc.calls[len(hc.calls)-1]
	if want := fmt.Sprintf("inbox.snoozed=4:%d", clock().Add(time.Hour).UnixMilli()); last[len(last)-1] != want {
		t.Errorf("default snooze argv %q, want %s", last, want)
	}
}

func TestActStalePrintsStale(t *testing.T) {
	hc := &stubHC{}
	code, out, _ := runCmd(t, hc, "act", "t1:3:g", "dismiss")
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
	for _, args := range [][]string{{}, {"nope"}, {"act", "t1:4:g"}, {"act", "t1:4:g", "reply", "extra"}, {"ls", "x"}, {"act", "a", "b", "--for", "soon"}} {
		if code, _, _ := runCmd(t, &stubHC{}, args...); code != 2 {
			t.Errorf("%q: exit %d, want 2", args, code)
		}
	}
}

const prSubject = "https://github.com/o/r/pull/5"

// prLabel is a label for t1's turn 4 whose one ask is about prSubject.
const prLabel = `{"version":1,"writer":"test","turn":4,"asks":[{"kind":"merge","text":"Merge it","subject":"` + prSubject + `"}]}`

// lsPRItem runs `ls --json` on prLabel and returns its one item, after
// checking the output against the item-list schema.
func lsPRItem(t *testing.T, gh *stubGH) inbox.Item {
	t.Helper()
	code, out, errOut := runWith(t, &stubHC{label: prLabel}, gh, "ls", "--json")
	if code != 0 {
		t.Fatalf("exit %d, stderr %s", code, errOut)
	}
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
	it := l.Items[0]
	if it.Subject == nil || it.Subject.URL != prSubject || it.Subject.Kind != github.PRKind {
		t.Errorf("subject = %+v, want %s of kind %s", it.Subject, prSubject, github.PRKind)
	}
	var open *inbox.Action
	for i := range it.Actions {
		if it.Actions[i].ID == github.ActOpen {
			open = &it.Actions[i]
		}
	}
	if open == nil || open.Scope != inbox.ScopeItem || open.Target == nil || open.Target.URL != prSubject {
		t.Errorf("open action = %+v in %+v", open, it.Actions)
	}
	return it
}

func TestLsGitHubPRFacts(t *testing.T) {
	gh := &stubGH{out: `{"title":"Add it","state":"OPEN","reviewDecision":"APPROVED","statusCheckRollup":[{"__typename":"CheckRun","status":"COMPLETED","conclusion":"SUCCESS"}],"mergeable":"MERGEABLE","mergeStateStatus":"CLEAN","additions":3,"deletions":1,"closingIssuesReferences":[{"url":"https://github.com/o/r/issues/2"}]}`}
	it := lsPRItem(t, gh)
	var names []string
	for _, f := range it.Subject.Facts {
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
	if f := it.Subject.Facts; len(f) != 1 || f[0].Name != github.FactError || !strings.Contains(f[0].Value, "could not resolve host") {
		t.Errorf("facts = %+v, want one error fact carrying gh's error", f)
	}
}

func TestLsNonPRSubjectRunsNoGH(t *testing.T) {
	label := `{"version":1,"writer":"test","turn":4,"asks":[{"kind":"check","text":"Look","subject":"https://github.com/o/r/issues/5"}]}`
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
	code, out, errOut := runWith(t, &stubHC{label: prLabel}, gh, "act", "t1:4:0", "dismiss")
	if code != 0 || !strings.Contains(out, `"result":"ok"`) {
		t.Fatalf("exit %d, out %s, stderr %s", code, out, errOut)
	}
	if len(gh.calls) != 0 {
		t.Errorf("gh calls = %q", gh.calls)
	}
}
