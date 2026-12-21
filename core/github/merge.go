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
	reasonHeadMoved   = "head-moved"
	reasonWaitsOnBase = "waits-on-base"
	// reasonMerged is the reason choose gives a PR whose state is MERGED.
	reasonMerged = "merged"
)

// statusIndeterminate is the merge status GitHub answers while it recomputes
// mergeability.
const statusIndeterminate = "indeterminate"

// settle bounds how long a press waits for an indeterminate merge status to
// settle, reading it again each settlePoll.
var (
	settle     = 30 * time.Second
	settlePoll = 5 * time.Second
)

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
// when its merge is plain or auto now. A PR already merged is the press's
// goal met, so it answers ok; any other form merges nothing and says why. GitHub refuses the merge if the PR's head is no longer head.
func (m Merger) Merge(ctx context.Context, prURL, head string) inbox.ActResult {
	if !headSHA.MatchString(head) {
		return failed("Not merged: the ask names no head commit to merge (%q).", head)
	}
	mg, err := m.read(ctx, prURL, head, true)
	if err != nil {
		return failed("Not merged: %v", err)
	}
	switch {
	case mg.form == formPlain || mg.form == formAuto:
	case mg.reason == reasonMerged:
		return ok("Already merged.")
	default:
		return failed("Not merged (form %s, reason %s).", mg.form, orNone(mg.reason))
	}
	if _, err := m.Runner.Run(ctx, mg.args()...); err != nil {
		return failed("Not merged: GitHub refused the merge: %v", whyStopped(ctx, "gh pr merge", err))
	}
	if mg.form == formAuto {
		return ok("Auto-merge is on: GitHub merges the PR once its required checks pass.")
	}
	return ok("Merged.")
}

// merge is the merge of one PR, chosen from GitHub's state.
type merge struct {
	repo, number, head string
	form, reason       string
	method             string
	deleteBranch       bool
}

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
	url := "https://github.com/" + parts[1] + "/pull/" + parts[2]
	pr, err := view(ctx, m.Runner, url, mergeFields)
	if err != nil {
		return merge{}, err
	}
	if head == "" {
		if head = pr.HeadRefOid; !headSHA.MatchString(head) {
			return merge{}, fmt.Errorf("GitHub gave no head commit for %s", url)
		}
	}
	mg := merge{repo: parts[1], number: parts[2], head: head, method: repo.method, deleteBranch: !repo.deletesBranch}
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
	return mg, nil
}

// choose chooses the form of a PR's merge, and the reason for a FormNone:
//
//	the PR is not open                      none, its state: merged, closed
//	head is not the PR's head               none, head-moved
//	the base is not the default branch      none, waits-on-base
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
	if pr.BaseRefName != repo.defaultBranch {
		return inbox.FormNone, reasonWaitsOnBase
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
	if mg.deleteBranch {
		args = append(args, "--delete-branch")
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
	defaultBranch string
	// method is the first of squash, merge and rebase the repo allows.
	method                   string
	autoMerge, deletesBranch bool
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
		DefaultBranch string `json:"default_branch"`
		Squash        *bool  `json:"allow_squash_merge"`
		Merge         *bool  `json:"allow_merge_commit"`
		Rebase        *bool  `json:"allow_rebase_merge"`
		AutoMerge     *bool  `json:"allow_auto_merge"`
		DeletesBranch *bool  `json:"delete_branch_on_merge"`
	}
	if err := json.Unmarshal(out, &wire); err != nil {
		return repoSettings{}, fmt.Errorf("gh api printed something other than a repo: %w", err)
	}
	for _, f := range []struct {
		name string
		v    *bool
	}{
		{"allow_squash_merge", wire.Squash}, {"allow_merge_commit", wire.Merge}, {"allow_rebase_merge", wire.Rebase},
		{"allow_auto_merge", wire.AutoMerge}, {"delete_branch_on_merge", wire.DeletesBranch},
	} {
		if f.v == nil {
			return repoSettings{}, fmt.Errorf("GitHub gave no %s for %s, as it does for a caller without push access", f.name, repo)
		}
	}
	if wire.DefaultBranch == "" {
		return repoSettings{}, fmt.Errorf("GitHub gave no default branch for %s", repo)
	}
	r := repoSettings{defaultBranch: wire.DefaultBranch, autoMerge: *wire.AutoMerge, deletesBranch: *wire.DeletesBranch}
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

func ok(msg string) inbox.ActResult {
	return inbox.ActResult{ProtocolVersion: inbox.ProtocolVersion, Result: inbox.ResultOK, Message: msg}
}

func failed(format string, args ...any) inbox.ActResult {
	return inbox.ActResult{ProtocolVersion: inbox.ProtocolVersion, Result: inbox.ResultError, Message: fmt.Sprintf(format, args...)}
}

var _ inbox.Merger = Merger{}
