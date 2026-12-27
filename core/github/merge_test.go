package github

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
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

// repoJSON is the answer to `gh api graphql` for a repo that allows every
// method and auto-merge, with no classic protection on the branch asked about,
// for an operator who squashes there.
const repoJSON = `{"data":{"repository":{"viewerPermission":"WRITE","viewerDefaultMergeMethod":"SQUASH","squashMergeAllowed":true,"mergeCommitAllowed":true,"rebaseMergeAllowed":true,"autoMergeAllowed":true,"defaultBranchRef":{"name":"main"},"ref":{"refUpdateRule":null}}}}`

// repoWith is repoJSON with each old, new pair of edits replaced.
func repoWith(edits ...string) string {
	return strings.NewReplacer(edits...).Replace(repoJSON)
}

const (
	noAutoMerge = `"autoMergeAllowed":true`
	linearRule  = `{"refUpdateRule":{"requiresLinearHistory":true}}`
	noRule      = `{"refUpdateRule":null}`
)

// squashPin is a merge at head by squash, with nothing left open.
var squashPin = inbox.MergePin{Head: head, Method: "squash"}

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

// mergeGH answers `gh api graphql` with repo, a read of a branch's rules with
// rules or rulesErr, each `gh pr view` with the next of prs
// (the last one again once they run out), and `gh pr merge` with mergeErr,
// recording every argv. A `gh pr view` after a merge fails with afterErr when
// it is set.
type mergeGH struct {
	repo     string
	rules    string
	rulesErr error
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
	case args[0] == "api" && args[1] == "graphql":
		return []byte(g.repo), nil
	case args[0] == "api":
		return []byte(cmp.Or(g.rules, "[]")), g.rulesErr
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
	noAuto := repoWith(noAutoMerge, `"autoMergeAllowed":false`)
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
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g := &mergeGH{repo: c.repo, prs: []prState{c.pr}}
			c.want.Pin = squashPin
			got, err := Merger{Runner: g}.Compose(t.Context(), mergeURL, inbox.MergePin{Head: c.head, Method: "squash"})
			if err != nil || got != c.want {
				t.Errorf("Compose = %+v, %v, want %+v", got, err, c.want)
			}
			if len(g.views()) != 1 {
				t.Errorf("calls = %q, want one PR read", g.calls)
			}
		})
	}
}

// With neither the ask nor GitHub naming a head, there is no commit to pin the
// merge to.
func TestComposeNoHeadAnywhere(t *testing.T) {
	g := gh(pr("CLEAN").with(func(s *prState) { s.HeadRefOid = "" }))
	if got, err := (Merger{Runner: g}).Compose(t.Context(), mergeURL, inbox.MergePin{}); err == nil {
		t.Errorf("Compose = %+v, want an error", got)
	}
}

// A repo that could not be read, or that the operator can't push to, is a
// failed read, and so are a base branch or its rules that could not be read.
func TestComposeRepoUnreadable(t *testing.T) {
	cases := map[string]*mergeGH{
		"no push access":   {repo: repoWith(`"WRITE"`, `"READ"`)},
		"no repo":          {repo: `{"data":{"repository":null}}`},
		"not a repo":       {repo: `nope`},
		"no base branch":   {repo: repoWith(noRule, `null`)},
		"no rules":         {repo: repoJSON, rulesErr: errors.New("boom")},
		"rules not a list": {repo: repoJSON, rules: `{"message":"Not Found"}`},
	}
	for name, g := range cases {
		t.Run(name, func(t *testing.T) {
			g.prs = []prState{pr("CLEAN")}
			if got, err := (Merger{Runner: g}).Compose(t.Context(), mergeURL, squashPin); err == nil {
				t.Errorf("Compose = %+v, want an error", got)
			}
			if res, err := (Merger{Runner: g}).Merge(t.Context(), mergeURL, squashPin, nil); err != nil || res.State != inbox.MergeNone || len(g.merges()) != 0 {
				t.Errorf("Merge = %+v, %v, merges %q, want nothing merged", res, err, g.merges())
			}
		})
	}
}

// The method is the ask's when it is allowed. With none named, it is the
// operator's own, or the first allowed when theirs is not. The settings and
// each kind of rule narrow what is allowed, together.
func TestComposeMethod(t *testing.T) {
	const (
		own        = `"viewerDefaultMergeMethod":"SQUASH"`
		ownMerge   = `"viewerDefaultMergeMethod":"MERGE"`
		ownRebase  = `"viewerDefaultMergeMethod":"REBASE"`
		noSquash   = `"squashMergeAllowed":true`
		noRebase   = `"rebaseMergeAllowed":true`
		linearSet  = `[{"type":"deletion"},{"type":"required_linear_history"}]`
		rebaseOnly = `[{"type":"pull_request","parameters":{"allowed_merge_methods":["rebase"]}}]`
		queue      = `[{"type":"merge_queue","parameters":{"merge_method":"MERGE"}}]`
		anyMethod  = `[{"type":"pull_request","parameters":{"required_approving_review_count":1}}]`
		together   = `[{"type":"pull_request","parameters":{"allowed_merge_methods":["merge","rebase"]}},{"type":"required_linear_history"}]`
	)
	cases := []struct {
		name, repo, rules, asked string
		// want is the method, and "" is method-not-allowed.
		want string
	}{
		{"named", repoJSON, "", "rebase", "rebase"},
		{"named, over the operator's own", repoWith(own, ownMerge), "", "squash", "squash"},
		{"named, off in the repo", repoWith(noRebase, `"rebaseMergeAllowed":false`), "", "rebase", ""},
		{"named, forbidden by classic linear history", repoWith(noRule, linearRule), "", "merge", ""},
		{"named, forbidden by a linear history rule", repoJSON, linearSet, "merge", ""},
		{"named, forbidden by a pull request rule", repoJSON, rebaseOnly, "squash", ""},
		{"named, allowed by a pull request rule", repoJSON, rebaseOnly, "rebase", "rebase"},
		{"named, with a pull request rule that limits none", repoJSON, anyMethod, "merge", "merge"},
		{"named, forbidden by one rule of two", repoJSON, together, "merge", ""},
		{"named, linear history leaves the others", repoWith(noRule, linearRule), linearSet, "rebase", "rebase"},
		{"named, other than the merge queue's", repoJSON, queue, "rebase", ""},
		{"the merge queue's, over the operator's own", repoJSON, queue, "", "merge"},
		{"the operator's own", repoWith(own, ownRebase), "", "", "rebase"},
		{"the operator's own, off in the repo", repoWith(own, ownRebase, noRebase, `"rebaseMergeAllowed":false`), "", "", "squash"},
		{"the operator's own, forbidden by linear history", repoWith(own, ownMerge, noRule, linearRule), "", "", "squash"},
		{"the first allowed of what is left", repoWith(noSquash, `"squashMergeAllowed":false`), linearSet, "", "rebase"},
		{"rules that narrow together", repoJSON, together, "", "rebase"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g := &mergeGH{repo: c.repo, rules: c.rules, prs: []prState{pr("CLEAN")}}
			got, err := Merger{Runner: g}.Compose(t.Context(), mergeURL, inbox.MergePin{Head: head, Method: c.asked})
			want := inbox.MergeCommand{Form: "plain", Command: "gh pr merge 5 --repo o/r --" + c.want + " --match-head-commit " + head, Pin: inbox.MergePin{Head: head, Method: c.want}}
			if c.want == "" {
				want = inbox.MergeCommand{Form: "none", Reason: "method-not-allowed", Pin: inbox.MergePin{Head: head, Method: c.asked}}
			}
			if err != nil || got != want {
				t.Errorf("Compose = %+v, %v, want %+v", got, err, want)
			}
		})
	}
}

// A repo whose plan has no rules has none to read.
func TestComposePlanWithoutRules(t *testing.T) {
	g := gh(pr("CLEAN"))
	g.rulesErr = errors.New("gh api: exit status 1: gh: Upgrade to GitHub Pro or make this repository public to enable this feature. (HTTP 403)")
	if got, err := (Merger{Runner: g}).Compose(t.Context(), mergeURL, squashPin); err != nil || got.Command != plainCmd {
		t.Errorf("Compose = %+v, %v, want %s", got, err, plainCmd)
	}
}

// With no method named and none allowed, there is none to compose with.
func TestComposeNoMethodAllowed(t *testing.T) {
	g := &mergeGH{repo: repoJSON, rules: `[{"type":"pull_request","parameters":{"allowed_merge_methods":[]}}]`, prs: []prState{pr("CLEAN")}}
	if got, err := (Merger{Runner: g}).Compose(t.Context(), mergeURL, inbox.MergePin{Head: head}); err == nil {
		t.Errorf("Compose = %+v, want an error", got)
	}
}

// A method that is not allowed comes after what is final and a moved head, and
// ahead of GitHub's status.
func TestMethodNotAllowedOrder(t *testing.T) {
	moved := pr("DIRTY").with(func(s *prState) { s.HeadRefOid = otherSHA })
	for want, s := range map[string]prState{"merged": merged(pr("UNKNOWN")), "head-moved": moved, "method-not-allowed": pr("DIRTY")} {
		g := &mergeGH{repo: repoWith(`"squashMergeAllowed":true`, `"squashMergeAllowed":false`), prs: []prState{s}}
		if got, err := (Merger{Runner: g}).Compose(t.Context(), mergeURL, squashPin); err != nil || got.Reason != want {
			t.Errorf("Compose = %+v, %v, want %s", got, err, want)
		}
	}
}

// A PR that is no longer open is told as that, with its commit and a method to
// press Merge with, though its base branch is gone and its rules can't be read.
func TestNotOpenReadsNoRules(t *testing.T) {
	g := &mergeGH{repo: repoWith(noRule, `null`), rulesErr: errors.New("boom"), prs: []prState{merged(pr("UNKNOWN"))}}
	want := inbox.MergeCommand{Form: "none", Reason: "merged", Pin: squashPin}
	if got, err := (Merger{Runner: g}).Compose(t.Context(), mergeURL, inbox.MergePin{}); err != nil || got != want {
		t.Errorf("Compose = %+v, %v, want %+v", got, err, want)
	}
	if res, err := (Merger{Runner: g}).Merge(t.Context(), mergeURL, squashPin, nil); err != nil || res.State != inbox.MergeAlready {
		t.Errorf("Merge = %+v, %v, want already merged", res, err)
	}
}

// The base branch's name is a value of the query, and escaped in the path.
func TestBaseBranchIsEscaped(t *testing.T) {
	g := gh(pr("CLEAN").with(func(s *prState) { s.BaseRefName = "release/1#2%{x}?" }))
	if _, err := (Merger{Runner: g}).Compose(t.Context(), mergeURL, squashPin); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"base=refs/heads/release/1#2%{x}?", "repos/o/r/rules/branches/release%2F1%232%25%7Bx%7D%3F?per_page=100"} {
		if !slices.ContainsFunc(g.calls, func(c []string) bool { return slices.Contains(c, want) }) {
			t.Errorf("calls = %q, want one with %q", g.calls, want)
		}
	}
}

// A press merges by the method its card showed, also once the operator's own
// is another, and merges nothing once that method is not allowed.
func TestMergeKeepsTheMethodShown(t *testing.T) {
	g := gh(pr("CLEAN"))
	shown, err := Merger{Runner: g}.Compose(t.Context(), mergeURL, inbox.MergePin{})
	if err != nil || shown.Command != plainCmd {
		t.Fatalf("Compose = %+v, %v, want %s", shown, err, plainCmd)
	}
	g.repo = repoWith(`"viewerDefaultMergeMethod":"SQUASH"`, `"viewerDefaultMergeMethod":"REBASE"`)
	if _, err := (Merger{Runner: g}).Merge(t.Context(), mergeURL, shown.Pin, nil); err != nil || !reflect.DeepEqual(g.merges(), [][]string{strings.Fields(plainCmd)[1:]}) {
		t.Errorf("merges = %q, %v, want %s", g.merges(), err, plainCmd)
	}
	g = gh(pr("CLEAN"))
	g.repo = repoWith(`"squashMergeAllowed":true`, `"squashMergeAllowed":false`)
	res, err := Merger{Runner: g}.Merge(t.Context(), mergeURL, shown.Pin, nil)
	if err != nil || res.State != inbox.MergeNone || !strings.Contains(res.Why, "method-not-allowed") || len(g.merges()) != 0 {
		t.Errorf("Merge = %+v, %v, merges %q, want method-not-allowed and none", res, err, g.merges())
	}
}

func TestComposeRefusesBadInput(t *testing.T) {
	for _, c := range []struct{ url, head, method string }{
		{"https://github.com/o/r;id/pull/5", head, "squash"},
		{mergeURL, "$(id)", "squash"},
		{mergeURL, strings.Repeat("A", 40), "squash"},
		{mergeURL, head, "admin"},
	} {
		g := gh(pr("CLEAN"))
		if _, err := (Merger{Runner: g}).Compose(t.Context(), c.url, inbox.MergePin{Head: c.head, Method: c.method}); err == nil || len(g.calls) != 0 {
			t.Errorf("%+v: err %v, calls %q, want refused before any call", c, err, g.calls)
		}
	}
}

// merged is s once merged.
func merged(s prState) prState { s.State = "MERGED"; return s }

// A press runs `gh pr merge` at plain or auto alone, once, and what GitHub
// says of the PR after it, more than how gh ended, is what came of it.
func TestMergePress(t *testing.T) {
	noAuto := repoWith(noAutoMerge, `"autoMergeAllowed":false`)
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
			got, err := Merger{Runner: g}.Merge(t.Context(), mergeURL, squashPin, nil)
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
	res, err := Merger{Runner: g}.Merge(ctx, mergeURL, squashPin, nil)
	if err != nil || res.State != inbox.MergeAccepted || ctx.Err() != nil {
		t.Errorf("result = %+v, %v, press's context %v, want accepted with time left", res, err, ctx.Err())
	}
}

// A press that leaves its commit or its method open merges nothing and reads
// nothing.
func TestMergeNeedsAFullPin(t *testing.T) {
	for _, pin := range []inbox.MergePin{{}, {Head: head}, {Method: "squash"}} {
		g := gh(pr("CLEAN"))
		if res, err := (Merger{Runner: g}).Merge(t.Context(), mergeURL, pin, nil); err != nil || res.State != inbox.MergeNone || len(g.calls) != 0 {
			t.Errorf("%+v: result = %+v, %v, calls %q", pin, res, err, g.calls)
		}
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
	if res, err := (Merger{Runner: g}).Merge(t.Context(), mergeURL, squashPin, nil); err != nil || res.State != inbox.MergeDone || len(g.merges()) != 1 {
		t.Errorf("result = %+v, %v, merges %q", res, err, g.merges())
	}

	g = gh(pr("UNKNOWN"), pr("CLEAN"))
	if mc, err := (Merger{Runner: g}).Compose(t.Context(), mergeURL, squashPin); err != nil || mc.Reason != "indeterminate" {
		t.Errorf("Compose = %+v, %v, want indeterminate from one read", mc, err)
	}
}

// A status that stays indeterminate past the window merges nothing.
func TestMergeIndeterminateGivesUp(t *testing.T) {
	settleFast(t, 20*time.Millisecond)
	g := gh(pr("UNKNOWN"))
	res, err := Merger{Runner: g}.Merge(t.Context(), mergeURL, squashPin, nil)
	if err != nil || res.State != inbox.MergeNone || !strings.Contains(res.Why, "reason indeterminate") || len(g.merges()) != 0 {
		t.Errorf("result = %+v, %v, merges %q", res, err, g.merges())
	}
}

type answers string

func (a answers) Run(context.Context, ...string) ([]byte, error) { return []byte(a), nil }

func TestWhoMerged(t *testing.T) {
	const url = "https://github.com/o/r/pull/1"
	for out, want := range map[string]string{
		`{"state":"MERGED","mergedAt":"2026-12-23T10:00:00Z","mergedBy":{"login":"octo"}}`: "octo",
		`{"state":"MERGED","mergedAt":"2026-12-23T10:00:00Z","mergedBy":null}`:             "someone GitHub does not name",
		`{"state":"OPEN","mergedAt":null,"mergedBy":null}`:                                 "",
	} {
		by, at, err := Merger{Runner: answers(out)}.Merged(t.Context(), url)
		if err != nil || by != want || at.IsZero() != (want == "") {
			t.Errorf("%s: %q, %v, %v", out, by, at, err)
		}
	}
	if _, _, err := (Merger{Runner: answers(`{}`)}).Merged(t.Context(), "--web"); err == nil {
		t.Error("asked GitHub about what is no pull request")
	}
}

// A merge that the operator did not press takes more than a press does.
func TestAStandingMergeIsClean(t *testing.T) {
	allowed := func(string) error { return nil }
	for name, c := range map[string]struct {
		pr            prState
		repo          string
		allows        func(string) error
		merges, later bool
	}{
		"clean":                  {pr("CLEAN"), repoJSON, allowed, true, false},
		"a failing check":        {pr("UNSTABLE"), repoJSON, allowed, false, true},
		"checks still run":       {pr("BLOCKED"), repoJSON, allowed, false, true},
		"another branch":         {pr("CLEAN"), repoWith(`{"name":"main"}`, `{"name":"trunk"}`), allowed, false, false},
		"unknown default branch": {pr("CLEAN"), repoWith(`{"name":"main"}`, `null`), allowed, false, false},
		"not allowed":            {pr("CLEAN"), repoJSON, func(repo string) error { return errors.New("no " + repo) }, false, false},
		"a conflict":             {pr("DIRTY"), repoJSON, allowed, false, false},
		"closed":                 {pr("BLOCKED").with(func(s *prState) { s.State = "CLOSED" }), repoJSON, allowed, false, false},
		"head moved, checks run": {pr("BLOCKED").with(func(s *prState) { s.HeadRefOid = otherSHA }), repoJSON, allowed, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			g := gh(c.pr, merged(c.pr))
			g.repo = c.repo
			res, err := Merger{Runner: g}.Merge(t.Context(), mergeURL, squashPin, &inbox.Standing{Allows: c.allows})
			if err != nil || (len(g.merges()) == 1) != c.merges || (res.State == inbox.MergeDone) != c.merges || res.Later != c.later {
				t.Errorf("Merge = %+v, %v, merges %q", res, err, g.merges())
			}
		})
	}
}
