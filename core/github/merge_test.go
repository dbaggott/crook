package github

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dbaggott/crook/core/inbox"
)

const (
	mergeURL = "https://github.com/o/r/pull/5"
	head     = "1111111111111111111111111111111111111111"
	otherSHA = "2222222222222222222222222222222222222222"
)

// repoJSON is `gh api repos/o/r` for a repo that allows squash and auto-merge
// and does not delete branches on merge itself.
const repoJSON = `{"default_branch":"main","allow_squash_merge":true,"allow_merge_commit":true,"allow_rebase_merge":true,"allow_auto_merge":true,"delete_branch_on_merge":false}`

// prState is a PR at head, based on main, with no checks.
type prState struct {
	State             string        `json:"state"`
	HeadRefOid        string        `json:"headRefOid"`
	BaseRefName       string        `json:"baseRefName"`
	MergeStateStatus  string        `json:"mergeStateStatus"`
	ReviewDecision    string        `json:"reviewDecision"`
	StatusCheckRollup []rollupCheck `json:"statusCheckRollup"`
}

func pr(status string) prState {
	return prState{State: "OPEN", HeadRefOid: head, BaseRefName: "main", MergeStateStatus: status}
}

var (
	passed  = rollupCheck{Name: "ci", WorkflowName: "CI", StartedAt: "2026-12-13T10:00:00Z", Status: "COMPLETED", Conclusion: "SUCCESS"}
	failed1 = rollupCheck{Name: "ci", WorkflowName: "CI", StartedAt: "2026-12-13T10:00:00Z", Status: "COMPLETED", Conclusion: "FAILURE"}
	running = rollupCheck{Name: "ci", WorkflowName: "CI", StartedAt: "2026-12-13T10:00:00Z", Status: "IN_PROGRESS"}
)

func (s prState) with(f func(*prState)) prState { f(&s); return s }

// mergeGH answers `gh api` with repo, each `gh pr view` with the next of prs
// (the last one again once they run out), and `gh pr merge` with mergeErr,
// recording every argv.
type mergeGH struct {
	repo     string
	prs      []prState
	mergeErr error
	calls    [][]string
}

func (g *mergeGH) Run(_ context.Context, args ...string) ([]byte, error) {
	g.calls = append(g.calls, args)
	switch {
	case args[0] == "api":
		return []byte(g.repo), nil
	case args[0] == "pr" && args[1] == "view":
		s := g.prs[0]
		if len(g.prs) > 1 {
			g.prs = g.prs[1:]
		}
		return json.Marshal(s)
	case args[0] == "pr" && args[1] == "merge":
		return nil, g.mergeErr
	}
	return nil, errors.New("unexpected call")
}

func (g *mergeGH) merges() [][]string { return g.callsOf("merge") }

func (g *mergeGH) views() [][]string { return g.callsOf("view") }

// callsOf is the recorded `gh pr <sub>` calls.
func (g *mergeGH) callsOf(sub string) [][]string {
	var out [][]string
	for _, c := range g.calls {
		if c[0] == "pr" && c[1] == sub {
			out = append(out, c)
		}
	}
	return out
}

func gh(prs ...prState) *mergeGH { return &mergeGH{repo: repoJSON, prs: prs} }

const (
	plainCmd = "gh pr merge 5 --repo o/r --squash --match-head-commit " + head
	autoCmd  = "gh pr merge 5 --repo o/r --squash --match-head-commit " + head + " --auto"
)

func TestCompose(t *testing.T) {
	noAuto := strings.Replace(repoJSON, `"allow_auto_merge":true`, `"allow_auto_merge":false`, 1)
	cases := []struct {
		name string
		repo string
		pr   prState
		head string
		want inbox.MergeCommand
	}{
		{"clean", repoJSON, pr("CLEAN"), head, inbox.MergeCommand{Form: "plain", Command: plainCmd}},
		{"has hooks", repoJSON, pr("HAS_HOOKS"), head, inbox.MergeCommand{Form: "plain", Command: plainCmd}},
		{"unstable", repoJSON, pr("UNSTABLE"), head, inbox.MergeCommand{Form: "plain", Command: plainCmd}},
		{"blocked on a running check", repoJSON, pr("BLOCKED").with(func(s *prState) { s.StatusCheckRollup = []rollupCheck{running} }), head,
			inbox.MergeCommand{Form: "auto", Command: autoCmd}},
		{"blocked on checks expected", repoJSON, pr("BLOCKED"), head, inbox.MergeCommand{Form: "auto", Command: autoCmd}},
		{"blocked on checks, no auto-merge", noAuto, pr("BLOCKED"), head, inbox.MergeCommand{Form: "after-checks", Command: plainCmd}},
		{"blocked on a failing check", repoJSON, pr("BLOCKED").with(func(s *prState) { s.StatusCheckRollup = []rollupCheck{failed1} }), head,
			inbox.MergeCommand{Form: "none", Reason: "checks_failing"}},
		{"blocked on review", repoJSON, pr("BLOCKED").with(func(s *prState) {
			s.StatusCheckRollup = []rollupCheck{passed}
			s.ReviewDecision = "REVIEW_REQUIRED"
		}), head, inbox.MergeCommand{Form: "none", Reason: "review_required"}},
		{"blocked on changes requested", repoJSON, pr("BLOCKED").with(func(s *prState) {
			s.StatusCheckRollup = []rollupCheck{passed}
			s.ReviewDecision = "CHANGES_REQUESTED"
		}), head, inbox.MergeCommand{Form: "none", Reason: "review_required"}},
		{"blocked on something else", repoJSON, pr("BLOCKED").with(func(s *prState) { s.StatusCheckRollup = []rollupCheck{passed} }), head,
			inbox.MergeCommand{Form: "none", Reason: "terminal"}},
		{"dirty", repoJSON, pr("DIRTY"), head, inbox.MergeCommand{Form: "none", Reason: "dirty"}},
		{"behind", repoJSON, pr("BEHIND"), head, inbox.MergeCommand{Form: "none", Reason: "behind"}},
		{"draft", repoJSON, pr("DRAFT"), head, inbox.MergeCommand{Form: "none", Reason: "unrecognised"}},
		{"indeterminate", repoJSON, pr("UNKNOWN"), head, inbox.MergeCommand{Form: "none", Reason: "indeterminate"}},
		{"into a branch other than the default", repoJSON, pr("CLEAN").with(func(s *prState) { s.BaseRefName = "develop" }), head,
			inbox.MergeCommand{Form: "plain", Command: plainCmd}},
		{"head moved, ahead of every other reason", repoJSON, pr("DIRTY").with(func(s *prState) {
			s.HeadRefOid = otherSHA
		}), head, inbox.MergeCommand{Form: "none", Reason: "head-moved"}},
		{"merged", repoJSON, pr("UNKNOWN").with(func(s *prState) { s.State = "MERGED" }), head,
			inbox.MergeCommand{Form: "none", Reason: "merged"}},
		{"closed", repoJSON, pr("UNKNOWN").with(func(s *prState) { s.State = "CLOSED" }), head,
			inbox.MergeCommand{Form: "none", Reason: "closed"}},
		{"not open, ahead of a moved head", repoJSON, pr("UNKNOWN").with(func(s *prState) {
			s.State = "MERGED"
			s.HeadRefOid = otherSHA
		}), head, inbox.MergeCommand{Form: "none", Reason: "merged"}},
		{"no head: the PR's own", repoJSON, pr("CLEAN"), "", inbox.MergeCommand{Form: "plain", Command: plainCmd}},
		{"repo deletes branches itself", strings.Replace(repoJSON, `"delete_branch_on_merge":false`, `"delete_branch_on_merge":true`, 1), pr("CLEAN"), head,
			inbox.MergeCommand{Form: "plain", Command: plainCmd}},
		{"first allowed method", strings.Replace(repoJSON, `"allow_squash_merge":true`, `"allow_squash_merge":false`, 1), pr("CLEAN"), head,
			inbox.MergeCommand{Form: "plain", Command: "gh pr merge 5 --repo o/r --merge --match-head-commit " + head}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g := &mergeGH{repo: c.repo, prs: []prState{c.pr}}
			c.want.Head = head
			got, err := Merger{Runner: g}.Compose(t.Context(), mergeURL, c.head)
			if err != nil || got != c.want {
				t.Errorf("Compose = %+v, %v, want %+v", got, err, c.want)
			}
			if len(g.calls) != 2 {
				t.Errorf("calls = %q, want one repo read and one PR read", g.calls)
			}
		})
	}
}

// With neither the ask nor GitHub naming a head, there is no commit to pin the
// merge to.
func TestComposeNoHeadAnywhere(t *testing.T) {
	g := gh(pr("CLEAN").with(func(s *prState) { s.HeadRefOid = "" }))
	if got, err := (Merger{Runner: g}).Compose(t.Context(), mergeURL, ""); err == nil {
		t.Errorf("Compose = %+v, want an error", got)
	}
}

// A repo read missing a merge setting, as it is for a caller without push
// access, is a failed read, and so is a repo that allows no method.
func TestComposeRepoUnreadable(t *testing.T) {
	cases := map[string]string{
		"no push access": `{"default_branch":"main"}`,
		"no method":      `{"default_branch":"main","allow_squash_merge":false,"allow_merge_commit":false,"allow_rebase_merge":false,"allow_auto_merge":true,"delete_branch_on_merge":false}`,
		"not a repo":     `nope`,
	}
	for name, repo := range cases {
		t.Run(name, func(t *testing.T) {
			g := &mergeGH{repo: repo, prs: []prState{pr("CLEAN")}}
			if got, err := (Merger{Runner: g}).Compose(t.Context(), mergeURL, head); err == nil {
				t.Errorf("Compose = %+v, want an error", got)
			}
		})
	}
}

func TestComposeRefusesBadInput(t *testing.T) {
	for _, c := range []struct{ url, head string }{
		{"https://github.com/o/r;id/pull/5", head},
		{mergeURL, "$(id)"},
		{mergeURL, strings.Repeat("A", 40)},
	} {
		g := gh(pr("CLEAN"))
		if _, err := (Merger{Runner: g}).Compose(t.Context(), c.url, c.head); err == nil || len(g.calls) != 0 {
			t.Errorf("%s @ %s: err %v, calls %q, want refused before any call", c.url, c.head, err, g.calls)
		}
	}
}

func TestMergePress(t *testing.T) {
	cases := []struct {
		name     string
		pr       prState
		wantArgs []string
		wantMsg  string
	}{
		{"plain", pr("CLEAN"), strings.Fields(plainCmd)[1:], "Merged into main."},
		{"into a branch other than the default", pr("CLEAN").with(func(s *prState) { s.BaseRefName = "develop" }), strings.Fields(plainCmd)[1:], "Merged into develop."},
		{"auto", pr("BLOCKED"), strings.Fields(autoCmd)[1:], "Auto-merge is on: GitHub merges the PR once its required checks pass."},
		{"after checks", pr("BLOCKED"), nil, "Not merged (form after-checks, reason none)."},
		{"not mergeable", pr("DIRTY"), nil, "Not merged (form none, reason dirty)."},
		{"head moved", pr("CLEAN").with(func(s *prState) { s.HeadRefOid = otherSHA }), nil, "Not merged (form none, reason head-moved)."},
		{"closed", pr("UNKNOWN").with(func(s *prState) { s.State = "CLOSED" }), nil, "Not merged (form none, reason closed)."},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g := gh(c.pr)
			if c.name == "after checks" {
				g.repo = strings.Replace(repoJSON, `"allow_auto_merge":true`, `"allow_auto_merge":false`, 1)
			}
			res := Merger{Runner: g}.Merge(t.Context(), mergeURL, head)
			wantResult := inbox.ResultOK
			if c.wantArgs == nil {
				wantResult = inbox.ResultError
			}
			if res.Result != wantResult || res.Message != c.wantMsg {
				t.Errorf("result = %+v, want %s saying %q", res, wantResult, c.wantMsg)
			}
			if n := len(g.views()); n != 1 {
				t.Errorf("PR reads = %d, want 1", n)
			}
			var want [][]string
			if c.wantArgs != nil {
				want = [][]string{c.wantArgs}
			}
			if got := g.merges(); !reflect.DeepEqual(got, want) {
				t.Errorf("merges = %q, want %q", got, want)
			}
		})
	}
}

// A press on a PR already merged, as one is once auto-merge has run, finds
// the press's goal met: it answers ok after one PR read and merges nothing.
func TestMergePressAlreadyMerged(t *testing.T) {
	g := gh(pr("UNKNOWN").with(func(s *prState) { s.State = "MERGED" }))
	res := Merger{Runner: g}.Merge(t.Context(), mergeURL, head)
	if res.Result != inbox.ResultOK || res.Message != "Already merged." || len(g.views()) != 1 || len(g.merges()) != 0 {
		t.Errorf("result = %+v, PR reads %d, merges %q", res, len(g.views()), g.merges())
	}
}

// GitHub refusing the merge, as it does when the head moved after the read,
// is the press's error.
func TestMergeRefusedByGitHub(t *testing.T) {
	g := gh(pr("CLEAN"))
	g.mergeErr = errors.New("gh pr merge: exit status 1: Head branch was modified")
	res := Merger{Runner: g}.Merge(t.Context(), mergeURL, head)
	if res.Result != inbox.ResultError || !strings.Contains(res.Message, "GitHub refused the merge") || !strings.Contains(res.Message, "Head branch was modified") {
		t.Errorf("result = %+v", res)
	}
}

// A press without a head merges nothing and reads nothing.
func TestMergeNeedsHead(t *testing.T) {
	g := gh(pr("CLEAN"))
	if res := (Merger{Runner: g}).Merge(t.Context(), mergeURL, ""); res.Result != inbox.ResultError || len(g.calls) != 0 {
		t.Errorf("result = %+v, calls %q", res, g.calls)
	}
}

// settleFast shortens the press's wait for an indeterminate status.
func settleFast(t *testing.T, window time.Duration) {
	oldSettle, oldPoll := settle, settlePoll
	settle, settlePoll = window, time.Millisecond
	t.Cleanup(func() { settle, settlePoll = oldSettle, oldPoll })
}

// A press reads an indeterminate status again until it settles, and names the
// base of the last read; a listing reads it once.
func TestMergeSettlesIndeterminate(t *testing.T) {
	settleFast(t, time.Minute)
	retargeted := pr("CLEAN").with(func(s *prState) { s.BaseRefName = "develop" })
	g := gh(pr("UNKNOWN"), pr("UNKNOWN"), retargeted)
	if res := (Merger{Runner: g}).Merge(t.Context(), mergeURL, head); res.Result != inbox.ResultOK || res.Message != "Merged into develop." || len(g.merges()) != 1 {
		t.Errorf("result = %+v, merges %q", res, g.merges())
	}

	g = gh(pr("UNKNOWN"), pr("CLEAN"))
	if mc, err := (Merger{Runner: g}).Compose(t.Context(), mergeURL, head); err != nil || mc.Reason != "indeterminate" {
		t.Errorf("Compose = %+v, %v, want indeterminate from one read", mc, err)
	}
}

// A status that stays indeterminate past the window merges nothing.
func TestMergeIndeterminateGivesUp(t *testing.T) {
	settleFast(t, 20*time.Millisecond)
	g := gh(pr("UNKNOWN"))
	res := Merger{Runner: g}.Merge(t.Context(), mergeURL, head)
	if res.Result != inbox.ResultError || !strings.Contains(res.Message, "reason indeterminate") || len(g.merges()) != 0 {
		t.Errorf("result = %+v, merges %q", res, g.merges())
	}
}
