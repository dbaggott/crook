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
// recording every argv. A `gh pr view` after a merge fails with afterErr when
// it is set.
type mergeGH struct {
	repo     string
	prs      []prState
	mergeErr error
	afterErr error
	// stall has that read answer only when its context ends.
	stall bool
	calls [][]string
}

func (g *mergeGH) Run(ctx context.Context, args ...string) ([]byte, error) {
	g.calls = append(g.calls, args)
	switch {
	case args[0] == "api":
		return []byte(g.repo), nil
	case args[0] == "pr" && args[1] == "view":
		if g.stall && len(g.merges()) > 0 {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		if g.afterErr != nil && len(g.merges()) > 0 {
			return nil, g.afterErr
		}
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

// merged is s once merged.
func merged(s prState) prState { s.State = "MERGED"; return s }

// A press runs `gh pr merge` at plain or auto alone, once, and what GitHub
// says of the PR after it, more than how gh ended, is what came of it.
func TestMergePress(t *testing.T) {
	noAuto := strings.Replace(repoJSON, `"allow_auto_merge":true`, `"allow_auto_merge":false`, 1)
	plain, auto := strings.Fields(plainCmd)[1:], strings.Fields(autoCmd)[1:]
	develop := pr("CLEAN").with(func(s *prState) { s.BaseRefName = "develop" })
	boom, unread := errors.New("boom"), errors.New("no network")
	none := func(why string) inbox.MergeResult { return inbox.MergeResult{State: inbox.MergeNone, Why: why} }
	is := func(state inbox.MergeState, base string) inbox.MergeResult {
		return inbox.MergeResult{State: state, Base: base}
	}
	cases := []struct {
		name string
		repo string
		// prs are the PR as each read finds it.
		prs      []prState
		mergeErr error
		// readErr fails the read after the merge.
		readErr  error
		wantArgs []string
		want     inbox.MergeResult
		// wantErr has the press fail with each of these.
		wantErr []error
	}{
		{name: "merged", prs: []prState{pr("CLEAN"), merged(pr("CLEAN"))}, wantArgs: plain, want: is(inbox.MergeDone, "main")},
		{name: "merged into a branch other than the default", prs: []prState{develop, merged(develop)}, wantArgs: plain, want: is(inbox.MergeDone, "develop")},
		{name: "merged into the base of the last read", prs: []prState{pr("CLEAN"), merged(develop)}, wantArgs: plain, want: is(inbox.MergeDone, "develop")},
		{name: "merged, though gh failed", prs: []prState{pr("CLEAN"), merged(pr("CLEAN"))}, mergeErr: boom, wantArgs: plain, want: is(inbox.MergeDone, "main")},
		{name: "refused by GitHub", prs: []prState{pr("CLEAN")}, mergeErr: boom, wantArgs: plain, want: none("GitHub refused the merge: boom")},
		{name: "failed, and unreadable after", prs: []prState{pr("CLEAN")}, mergeErr: boom, readErr: unread, wantArgs: plain, wantErr: []error{boom, unread}},
		{name: "accepted", prs: []prState{pr("CLEAN")}, wantArgs: plain, want: is(inbox.MergeAccepted, "main")},
		{name: "accepted, and unreadable after", prs: []prState{pr("CLEAN")}, readErr: unread, wantArgs: plain, want: is(inbox.MergeAccepted, "main")},
		{name: "auto", prs: []prState{pr("BLOCKED")}, wantArgs: auto, want: is(inbox.MergeAuto, "main")},
		{name: "auto, and unreadable after", prs: []prState{pr("BLOCKED")}, readErr: unread, wantArgs: auto, want: is(inbox.MergeAuto, "main")},
		{name: "auto, merged at once", prs: []prState{pr("BLOCKED"), merged(pr("CLEAN"))}, wantArgs: auto, want: is(inbox.MergeDone, "main")},
		{name: "auto, refused", prs: []prState{pr("BLOCKED")}, mergeErr: boom, wantArgs: auto, want: none("GitHub refused the merge: boom")},
		{name: "already merged", prs: []prState{merged(pr("UNKNOWN"))}, want: is(inbox.MergeAlready, "main")},
		{name: "after checks", repo: noAuto, prs: []prState{pr("BLOCKED")}, want: none("form after-checks, reason none")},
		{name: "not mergeable", prs: []prState{pr("DIRTY")}, want: none("form none, reason dirty")},
		{name: "head moved", prs: []prState{pr("CLEAN").with(func(s *prState) { s.HeadRefOid = otherSHA })}, want: none("form none, reason head-moved")},
		{name: "closed", prs: []prState{pr("UNKNOWN").with(func(s *prState) { s.State = "CLOSED" })}, want: none("form none, reason closed")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g := gh(c.prs...)
			if c.repo != "" {
				g.repo = c.repo
			}
			g.mergeErr, g.afterErr = c.mergeErr, c.readErr
			got, err := Merger{Runner: g}.Merge(t.Context(), mergeURL, head)
			if got != c.want || (err != nil) != (c.wantErr != nil) {
				t.Errorf("Merge = %+v, %v, want %+v, %v", got, err, c.want, c.wantErr)
			}
			for _, want := range c.wantErr {
				if !errors.Is(err, want) {
					t.Errorf("err = %v, want one with %v", err, want)
				}
			}
			var want [][]string
			reads := 1
			if c.wantArgs != nil {
				want = [][]string{c.wantArgs}
				reads = 2
			}
			if got := g.merges(); !reflect.DeepEqual(got, want) {
				t.Errorf("merges = %q, want %q", got, want)
			}
			if n := len(g.views()); n != reads {
				t.Errorf("PR reads = %d, want %d", n, reads)
			}
		})
	}
}

// A read after the merge that stalls ends while the press still has time.
func TestMergeReadBackStalls(t *testing.T) {
	old := readBack
	readBack = 10 * time.Millisecond
	t.Cleanup(func() { readBack = old })
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	g := gh(pr("CLEAN"))
	g.stall = true
	res, err := Merger{Runner: g}.Merge(ctx, mergeURL, head)
	if err != nil || res.State != inbox.MergeAccepted || ctx.Err() != nil {
		t.Errorf("result = %+v, %v, press's context %v, want accepted with time left", res, err, ctx.Err())
	}
}

// A press without a head merges nothing and reads nothing.
func TestMergeNeedsHead(t *testing.T) {
	g := gh(pr("CLEAN"))
	if res, err := (Merger{Runner: g}).Merge(t.Context(), mergeURL, ""); err != nil || res.State != inbox.MergeNone || len(g.calls) != 0 {
		t.Errorf("result = %+v, %v, calls %q", res, err, g.calls)
	}
}

// settleFast shortens the press's wait for an indeterminate status.
func settleFast(t *testing.T, window time.Duration) {
	oldSettle, oldPoll := settle, settlePoll
	settle, settlePoll = window, time.Millisecond
	t.Cleanup(func() { settle, settlePoll = oldSettle, oldPoll })
}

// A press reads an indeterminate status again until it settles; a listing reads
// it once.
func TestMergeSettlesIndeterminate(t *testing.T) {
	settleFast(t, time.Minute)
	g := gh(pr("UNKNOWN"), pr("UNKNOWN"), pr("CLEAN"), merged(pr("CLEAN")))
	if res, err := (Merger{Runner: g}).Merge(t.Context(), mergeURL, head); err != nil || res.State != inbox.MergeDone || len(g.merges()) != 1 {
		t.Errorf("result = %+v, %v, merges %q", res, err, g.merges())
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
	res, err := Merger{Runner: g}.Merge(t.Context(), mergeURL, head)
	if err != nil || res.State != inbox.MergeNone || !strings.Contains(res.Why, "reason indeterminate") || len(g.merges()) != 0 {
		t.Errorf("result = %+v, %v, merges %q", res, err, g.merges())
	}
}
