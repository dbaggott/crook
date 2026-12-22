package github

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/dbaggott/crook/core/inbox"
)

// Merger composes and makes the merge of a GitHub pull request from GitHub's
// state: ARCHITECTURE.md's "The merge".
type Merger struct {
	Runner Runner
}

// headSHA matches a commit SHA, which becomes `gh`'s argv.
var headSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)

// mergeFields are the fields of `gh pr view --json` the merge comes from.
const mergeFields = "state,headRefOid,baseRefName,mergeStateStatus,statusCheckRollup,reviewDecision"

// Merge forms, besides inbox.FormNone.
const (
	formPlain       = "plain"
	formAuto        = "auto"
	formAfterChecks = "after-checks"
)

// Reasons for inbox.FormNone that are crook's own rather than GitHub's merge
// status.
const (
	reasonHeadMoved = "head-moved"
	// reasonMerged is the reason choose gives a PR whose state is MERGED.
	reasonMerged = "merged"
)

// stateMerged is GitHub's state of a merged PR.
const stateMerged = "MERGED"

// statusIndeterminate is the merge status GitHub answers while it recomputes
// mergeability.
const statusIndeterminate = "indeterminate"

// settle bounds how long a press waits for an indeterminate merge status to
// settle, reading it again each settlePoll.
var (
	settle     = 30 * time.Second
	settlePoll = 5 * time.Second
)

// readBack bounds the read after a merge, so that one that stalls leaves the
// press the time to tell the agent.
var readBack = 15 * time.Second

// Compose returns the merge command for the PR at prURL as GitHub's state
// stands now, pinned to head, or to the PR's own head when head is empty. It
// reads the state once.
func (m Merger) Compose(ctx context.Context, prURL, head string) (inbox.MergeCommand, error) {
	mg, err := m.read(ctx, prURL, head, false)
	if err != nil {
		return inbox.MergeCommand{}, err
	}
	return mg.command(), nil
}

// Merge merges head of the PR at prURL, under the operator's own `gh` login,
// when its merge is plain or auto now, and returns what GitHub says came of
// it. Any other form merges nothing. GitHub refuses the merge if the PR's head
// is no longer head. It fails when it could not tell whether the PR merged.
func (m Merger) Merge(ctx context.Context, prURL, head string) (inbox.MergeResult, error) {
	if !headSHA.MatchString(head) {
		return notMerged("the ask names no head commit to merge (%q)", head), nil
	}
	mg, err := m.read(ctx, prURL, head, true)
	if err != nil {
		return notMerged("%v", err), nil
	}
	switch {
	case mg.form == formPlain || mg.form == formAuto:
	case mg.reason == reasonMerged:
		return inbox.MergeResult{State: inbox.MergeAlready, Base: mg.base}, nil
	default:
		return notMerged("form %s, reason %s", mg.form, orNone(mg.reason)), nil
	}
	_, mergeErr := m.Runner.Run(ctx, mg.args()...)
	mergeErr = whyStopped(ctx, "gh pr merge", mergeErr)
	readCtx, cancel := context.WithTimeout(ctx, readBack)
	defer cancel()
	pr, readErr := view(readCtx, m.Runner, mg.url(), mergeFields)
	if readErr == nil {
		mg.base = pr.BaseRefName
	}
	switch {
	// Whatever gh said: it can fail after GitHub merged, as when the answer is
	// lost.
	case readErr == nil && pr.State == stateMerged:
		return inbox.MergeResult{State: inbox.MergeDone, Base: mg.base}, nil
	case mergeErr != nil && readErr != nil:
		return inbox.MergeResult{}, fmt.Errorf("the merge failed: %w; and the PR could not be read after it: %w", mergeErr, readErr)
	case mergeErr != nil:
		return notMerged("GitHub refused the merge: %v", mergeErr), nil
	case mg.form == formAuto:
		return inbox.MergeResult{State: inbox.MergeAuto, Base: mg.base}, nil
	}
	return inbox.MergeResult{State: inbox.MergeAccepted, Base: mg.base}, nil
}

func notMerged(format string, args ...any) inbox.MergeResult {
	return inbox.MergeResult{State: inbox.MergeNone, Why: fmt.Sprintf(format, args...)}
}

// merge is the merge of one PR, chosen from GitHub's state.
type merge struct {
	repo, number, head string
	// base is the branch the PR merges into.
	base         string
	form, reason string
	method       string
}

func (mg merge) url() string { return "https://github.com/" + mg.repo + "/pull/" + mg.number }

// read reads the PR's repo and state and chooses its merge. On a press, an
// indeterminate merge status is read again until it settles.
func (m Merger) read(ctx context.Context, pull, head string, press bool) (merge, error) {
	parts := prURL.FindStringSubmatch(pull)
	if parts == nil {
		return merge{}, fmt.Errorf("%q is not a pull request URL", pull)
	}
	if head != "" && !headSHA.MatchString(head) {
		return merge{}, fmt.Errorf("head %q is not a commit SHA", head)
	}
	repo, err := m.readRepo(ctx, parts[1])
	if err != nil {
		return merge{}, err
	}
	mg := merge{repo: parts[1], number: parts[2], method: repo.method}
	url := mg.url()
	pr, err := view(ctx, m.Runner, url, mergeFields)
	if err != nil {
		return merge{}, err
	}
	if head == "" {
		if head = pr.HeadRefOid; !headSHA.MatchString(head) {
			return merge{}, fmt.Errorf("GitHub gave no head commit for %s", url)
		}
	}
	mg.head = head
	mg.form, mg.reason = choose(repo, pr, head)
	for deadline := time.Now().Add(settle); press && mg.reason == statusIndeterminate && time.Now().Before(deadline); {
		select {
		case <-ctx.Done():
			return merge{}, whyStopped(ctx, "the merge status", ctx.Err())
		case <-time.After(settlePoll):
		}
		if pr, err = view(ctx, m.Runner, url, mergeFields); err != nil {
			return merge{}, err
		}
		mg.form, mg.reason = choose(repo, pr, head)
	}
	mg.base = pr.BaseRefName
	return mg, nil
}

// choose chooses the form of a PR's merge, and the reason for a FormNone:
//
//	the PR is not open                      none, its state: merged, closed
//	head is not the PR's head               none, head-moved
//	clean, unstable                         plain
//	blocked on checks running or expected   auto where the repo allows
//	                                        auto-merge, else after-checks
//	blocked on anything else                none, the block's cause
//	any other status                        none, the status
func choose(repo repoSettings, pr prView, head string) (form, reason string) {
	if pr.State != "OPEN" {
		return inbox.FormNone, strings.ToLower(pr.State)
	}
	if pr.HeadRefOid != head {
		return inbox.FormNone, reasonHeadMoved
	}
	status, cause := pr.mergeStatus()
	switch {
	case status == "clean" || status == "unstable":
		return formPlain, ""
	case status == "blocked" && (cause == "checks_running" || cause == "checks_expected"):
		if repo.autoMerge {
			return formAuto, ""
		}
		return formAfterChecks, ""
	case status == "blocked":
		return inbox.FormNone, cause
	}
	return inbox.FormNone, status
}

// mergeStatus maps GitHub's mergeStateStatus to a status, and for a blocked
// PR its cause. BLOCKED is several waits under one name, so its cause comes
// from the checks and the review decision. An empty rollup reads as checks
// still expected, since a required check that has not reported yet leaves the
// rollup empty too.
func (pr prView) mergeStatus() (status, cause string) {
	switch pr.MergeStateStatus {
	case "CLEAN", "HAS_HOOKS":
		return "clean", ""
	case "UNSTABLE":
		return "unstable", ""
	case "DIRTY":
		return "dirty", ""
	case "BEHIND":
		return "behind", ""
	case "UNKNOWN", "":
		return statusIndeterminate, ""
	case "BLOCKED":
		passing, failing, pending := pr.checkCounts()
		switch {
		case pending > 0:
			return "blocked", "checks_running"
		case failing > 0:
			return "blocked", "checks_failing"
		case pr.ReviewDecision == "REVIEW_REQUIRED" || pr.ReviewDecision == "CHANGES_REQUESTED":
			return "blocked", "review_required"
		case passing == 0:
			return "blocked", "checks_expected"
		}
		return "blocked", "terminal"
	}
	return "unrecognised", ""
}

// args is the argv of `gh pr merge` for a plain, auto or after-checks merge.
func (mg merge) args() []string {
	args := []string{"pr", "merge", mg.number, "--repo", mg.repo, "--" + mg.method, "--match-head-commit", mg.head}
	if mg.form == formAuto {
		args = append(args, "--auto")
	}
	return args
}

// command is the merge as the card shows it.
func (mg merge) command() inbox.MergeCommand {
	if mg.form == inbox.FormNone {
		return inbox.MergeCommand{Form: mg.form, Reason: mg.reason, Head: mg.head}
	}
	return inbox.MergeCommand{Form: mg.form, Command: "gh " + strings.Join(mg.args(), " "), Head: mg.head}
}

// repoSettings are a repo's settings the merge uses.
type repoSettings struct {
	// method is the first of squash, merge and rebase the repo allows.
	method    string
	autoMerge bool
}

// readRepo reads a repo's merge settings with `gh api`. GitHub leaves them
// out for a caller without push access, so a setting that is absent is a
// failed read.
func (m Merger) readRepo(ctx context.Context, repo string) (repoSettings, error) {
	out, err := m.Runner.Run(ctx, "api", "repos/"+repo)
	if err != nil {
		return repoSettings{}, fmt.Errorf("could not read the repo's merge settings: %w", whyStopped(ctx, "gh api", err))
	}
	var wire struct {
		Squash    *bool `json:"allow_squash_merge"`
		Merge     *bool `json:"allow_merge_commit"`
		Rebase    *bool `json:"allow_rebase_merge"`
		AutoMerge *bool `json:"allow_auto_merge"`
	}
	if err := json.Unmarshal(out, &wire); err != nil {
		return repoSettings{}, fmt.Errorf("gh api printed something other than a repo: %w", err)
	}
	for _, f := range []struct {
		name string
		v    *bool
	}{
		{"allow_squash_merge", wire.Squash}, {"allow_merge_commit", wire.Merge}, {"allow_rebase_merge", wire.Rebase},
		{"allow_auto_merge", wire.AutoMerge},
	} {
		if f.v == nil {
			return repoSettings{}, fmt.Errorf("GitHub gave no %s for %s, as it does for a caller without push access", f.name, repo)
		}
	}
	r := repoSettings{autoMerge: *wire.AutoMerge}
	switch {
	case *wire.Squash:
		r.method = "squash"
	case *wire.Merge:
		r.method = "merge"
	case *wire.Rebase:
		r.method = "rebase"
	default:
		return repoSettings{}, fmt.Errorf("%s allows no merge method", repo)
	}
	return r, nil
}

var _ inbox.Merger = Merger{}
