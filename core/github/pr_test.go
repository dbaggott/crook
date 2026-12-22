package github

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/dbaggott/crook/core/inbox"
)

// fakeGH answers every call with out, or err when set, and records the argv.
type fakeGH struct {
	out   string
	err   error
	calls [][]string
}

func (f *fakeGH) Run(_ context.Context, args ...string) ([]byte, error) {
	f.calls = append(f.calls, args)
	if f.err != nil {
		return nil, f.err
	}
	return []byte(f.out), nil
}

const prURLText = "https://github.com/o/r.x/pull/57"

// viewJSON is `gh pr view --json <viewFields>` output with a check in every
// state the summary counts, a cancelled run of check a that a later run
// replaced, and a failed run of check i whose re-run is queued.
const viewJSON = `{
  "title": "Add the thing",
  "state": "OPEN",
  "baseRefName": "release/2.x",
  "reviewDecision": "CHANGES_REQUESTED",
  "statusCheckRollup": [
    {"__typename": "CheckRun", "name": "a", "workflowName": "CI", "startedAt": "2026-12-13T10:00:00Z", "status": "COMPLETED", "conclusion": "CANCELLED"},
    {"__typename": "CheckRun", "name": "a", "workflowName": "CI", "startedAt": "2026-12-13T10:05:00Z", "status": "COMPLETED", "conclusion": "SUCCESS"},
    {"__typename": "CheckRun", "name": "a", "workflowName": "Lint", "startedAt": "2026-12-13T10:00:00Z", "status": "COMPLETED", "conclusion": "SKIPPED"},
    {"__typename": "CheckRun", "name": "c", "workflowName": "CI", "startedAt": "2026-12-13T10:00:00Z", "status": "COMPLETED", "conclusion": "FAILURE"},
    {"__typename": "CheckRun", "name": "d", "workflowName": "CI", "startedAt": "2026-12-13T10:00:00Z", "status": "IN_PROGRESS", "conclusion": ""},
    {"__typename": "CheckRun", "name": "h", "workflowName": "CI", "startedAt": "2026-12-13T10:00:00Z", "status": "COMPLETED", "conclusion": "STARTUP_FAILURE"},
    {"__typename": "CheckRun", "name": "i", "workflowName": "CI", "startedAt": "2026-12-13T10:00:00Z", "status": "COMPLETED", "conclusion": "FAILURE"},
    {"__typename": "CheckRun", "name": "i", "workflowName": "CI", "startedAt": "0001-01-01T00:00:00Z", "status": "QUEUED", "conclusion": ""},
    {"__typename": "StatusContext", "context": "e", "state": "SUCCESS"},
    {"__typename": "StatusContext", "context": "f", "state": "PENDING"},
    {"__typename": "StatusContext", "context": "g", "state": "ERROR"}
  ],
  "mergeable": "MERGEABLE",
  "mergeStateStatus": "BLOCKED",
  "additions": 120,
  "deletions": 7,
  "closingIssuesReferences": [
    {"number": 3, "url": "https://github.com/o/r.x/issues/3"},
    {"number": 9, "url": "https://github.com/o/r.x/issues/9"}
  ]
}`

func openAction(url string) []inbox.Action {
	return []inbox.Action{{ID: ActOpen, Label: "Open", Kind: inbox.ActionNavigate, Target: &inbox.Target{URL: url}}}
}

func TestClaimPR(t *testing.T) {
	kind, actions, ok := PRProvider{}.Claim(prURLText)
	if !ok || kind != PRKind || !reflect.DeepEqual(actions, openAction(prURLText)) {
		t.Errorf("Claim = %q, %+v, %v", kind, actions, ok)
	}
}

// A URL that is not a GitHub PR, or that carries characters outside the
// pattern, is not claimed, so no facts are read for it.
func TestClaimLeavesOtherURLsAlone(t *testing.T) {
	for _, url := range []string{
		"https://github.com/o/r/issues/5",
		"https://github.com/o/r/pull/5/files",
		"https://github.com/o/r/pull/0",
		"https://github.com/o/r/pull/05",
		"https://github.com/o/r/pull/5?x=1",
		"https://github.com/o/r/pull/5 --web",
		"https://github.com/o/r;id/pull/5",
		"https://github.com/o/r/x/pull/5",
		"https://github.com.evil/o/r/pull/5",
		"http://github.com/o/r/pull/5",
		"https://example.com/o/r/pull/5",
	} {
		if kind, actions, ok := (PRProvider{}).Claim(url); ok || kind != "" || actions != nil {
			t.Errorf("%s: claimed (kind=%q actions=%v)", url, kind, actions)
		}
	}
}

func TestFactsPR(t *testing.T) {
	gh := &fakeGH{out: viewJSON}
	facts := PRProvider{Runner: gh}.Facts(t.Context(), prURLText)
	want := []inbox.Fact{
		{Name: FactTitle, Value: "Add the thing"},
		{Name: FactState, Value: "open"},
		{Name: FactBase, Value: "release/2.x"},
		{Name: FactReview, Value: "changes requested"},
		{Name: FactChecks, Value: "3 passing, 3 failing, 3 pending"},
		{Name: FactMergeable, Value: "mergeable (blocked)"},
		{Name: FactDiff, Value: "+120 -7"},
		{Name: FactCloses, Value: "https://github.com/o/r.x/issues/3, https://github.com/o/r.x/issues/9"},
	}
	if !reflect.DeepEqual(facts, want) {
		t.Errorf("facts = %+v\nwant %+v", facts, want)
	}
	wantCalls := [][]string{{"pr", "view", prURLText, "--json", viewFields}}
	if !reflect.DeepEqual(gh.calls, wantCalls) {
		t.Errorf("gh calls = %q, want %q", gh.calls, wantCalls)
	}
}

func TestFactsEmptyFields(t *testing.T) {
	gh := &fakeGH{out: `{"title":"t","state":"MERGED","baseRefName":"main","reviewDecision":"","statusCheckRollup":[],"mergeable":"UNKNOWN","mergeStateStatus":"","additions":0,"deletions":0,"closingIssuesReferences":[]}`}
	got := map[string]string{}
	for _, f := range (PRProvider{Runner: gh}).Facts(t.Context(), prURLText) {
		got[f.Name] = f.Value
	}
	want := map[string]string{
		FactTitle: "t", FactState: "merged", FactBase: "main", FactReview: "none", FactChecks: "none",
		FactMergeable: "unknown", FactDiff: "+0 -0", FactCloses: "none",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("facts = %v, want %v", got, want)
	}
}

// blockingGH answers only when its context ends, as a hung gh does once
// exec kills it.
type blockingGH struct{}

func (blockingGH) Run(ctx context.Context, _ ...string) ([]byte, error) {
	<-ctx.Done()
	return nil, errors.New("signal: killed")
}

func TestFactsUnreadablePR(t *testing.T) {
	timedOut, cancelTimeout := context.WithTimeout(t.Context(), 0)
	defer cancelTimeout()
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	for name, c := range map[string]struct {
		runner Runner
		ctx    context.Context
		url    string
		want   string
	}{
		"gh fails":       {&fakeGH{err: errors.New("gh pr: exit status 1: could not resolve host")}, t.Context(), prURLText, "could not resolve host"},
		"gh prints junk": {&fakeGH{out: "<html>"}, t.Context(), prURLText, "something other than a PR"},
		"gh prints null": {&fakeGH{out: "null"}, t.Context(), prURLText, "no PR state"},
		"gh prints {}":   {&fakeGH{out: "{}"}, t.Context(), prURLText, "no PR state"},
		"gh hangs":       {blockingGH{}, timedOut, prURLText, "did not answer in time"},
		"ls cancelled":   {blockingGH{}, cancelled, prURLText, "context canceled"},
		"not a PR URL":   {&fakeGH{out: viewJSON}, t.Context(), "https://github.com/o/r/issues/5", "not a pull request URL"},
	} {
		facts := PRProvider{Runner: c.runner}.Facts(c.ctx, c.url)
		if len(facts) != 1 || facts[0].Name != FactError || !strings.Contains(facts[0].Value, c.want) {
			t.Errorf("%s: facts = %+v, want one error fact containing %q", name, facts, c.want)
		}
	}
}

// Every variable gh takes a token from is left out of its environment, and
// nothing else is.
func TestIsToken(t *testing.T) {
	for kv, want := range map[string]bool{
		"GH_TOKEN=x": true, "GITHUB_TOKEN=x": true, "GH_ENTERPRISE_TOKEN=x": true, "GITHUB_ENTERPRISE_TOKEN=": true,
		"GH_TOKEN_X=x": false, "PATH=/bin": false, "GH_HOST=github.com": false,
	} {
		if got := isToken(kv); got != want {
			t.Errorf("isToken(%q) = %v, want %v", kv, got, want)
		}
	}
}
