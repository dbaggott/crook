package github

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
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
	// reasonMethodNotAllowed is a merge held to a method that the repo or a
	// rule on the base branch forbids.
	reasonMethodNotAllowed = "method-not-allowed"
)

// GitHub's states of a PR.
const (
	stateOpen   = "OPEN"
	stateMerged = "MERGED"
	stateClosed = "CLOSED"
)

// statusClean is the merge status of a PR that nothing holds back.
const statusClean = "clean"

// statusBlocked is that of one that waits for a check, a review or a rule.
const statusBlocked = "blocked"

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
// stands now, held to what pin names. The commit it leaves open is the PR's own
// head, and the method the operator's own on GitHub where that is allowed, and
// otherwise the first allowed. It reads the state once.
func (m Merger) Compose(ctx context.Context, prURL string, pin inbox.MergePin) (inbox.MergeCommand, error) {
	mg, err := m.read(ctx, prURL, pin, false)
	if err != nil {
		return inbox.MergeCommand{}, err
	}
	return mg.command(), nil
}

// Merge merges the PR at prURL as pin says, under the operator's own `gh`
// login, when its merge is plain or auto now, and returns what GitHub says came
// of it. Any other form merges nothing. GitHub refuses the merge if the PR's
// head is no longer pin's. It fails when it could not tell whether the PR
// merged. standing holds a merge that the operator did not press to more, per
// inbox.Merger.
func (m Merger) Merge(ctx context.Context, prURL string, pin inbox.MergePin, standing *inbox.Standing) (inbox.MergeResult, error) {
	if pin.Head == "" || pin.Method == "" {
		return notMerged("the press names no commit or no method (%q, %q)", pin.Head, pin.Method), nil
	}
	mg, err := m.read(ctx, prURL, pin, true)
	if err != nil {
		res := notMerged("%v", err)
		res.Later = true
		return res, nil
	}
	if standing != nil && mg.reason != reasonMerged {
		switch {
		case mg.base == "" || mg.base != mg.defaultBranch:
			return notMerged("it merges into %q, which is not the repo's default branch", mg.base), nil
		case mg.status != statusClean:
			res := notMerged("GitHub does not call it clean, but %s", cmp.Or(mg.reason, mg.status))
			res.Later = mg.mayBeClean()
			return res, nil
		}
	}
	switch {
	case mg.form == formPlain || mg.form == formAuto:
	case mg.reason == reasonMerged:
		return inbox.MergeResult{State: inbox.MergeAlready, Base: mg.base}, nil
	default:
		return notMerged("form %s, reason %s", mg.form, orNone(mg.reason)), nil
	}
	if standing != nil {
		if err := standing.Allows(mg.repo); err != nil {
			return notMerged("%v", err), nil
		}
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
	repo, number string
	pin          inbox.MergePin
	// base is the branch the PR merges into.
	base         string
	form, reason string
	// status is mergeStatus's, and defaultBranch the repo's.
	status, defaultBranch string
}

// mayBeClean reports whether a merge that is not clean may become so with its
// commit as it is: its checks or a review may still come.
func (mg merge) mayBeClean() bool {
	switch mg.reason {
	case reasonHeadMoved, reasonMethodNotAllowed, strings.ToLower(stateClosed):
		return false
	}
	return mg.status == statusBlocked || mg.status == "unstable" || mg.status == statusIndeterminate
}

func (mg merge) url() string { return "https://github.com/" + mg.repo + "/pull/" + mg.number }

// read reads the PR's state and what its repo and base branch allow, and
// chooses its merge. On a press, an indeterminate merge status is read again
// until it settles.
func (m Merger) read(ctx context.Context, pull string, pin inbox.MergePin, press bool) (merge, error) {
	parts := prURL.FindStringSubmatch(pull)
	if parts == nil {
		return merge{}, fmt.Errorf("%q is not a pull request URL", pull)
	}
	if pin.Head != "" && !headSHA.MatchString(pin.Head) {
		return merge{}, fmt.Errorf("head %q is not a commit SHA", pin.Head)
	}
	if pin.Method != "" && !inbox.IsMethod(pin.Method) {
		return merge{}, fmt.Errorf("method %q is not squash, merge or rebase", pin.Method)
	}
	mg := merge{repo: parts[1], number: parts[2], pin: pin}
	pr, err := view(ctx, m.Runner, mg.url(), mergeFields)
	if err != nil {
		return merge{}, err
	}
	if mg.pin.Head == "" {
		if mg.pin.Head = pr.HeadRefOid; !headSHA.MatchString(mg.pin.Head) {
			return merge{}, fmt.Errorf("GitHub gave no head commit for %s", mg.url())
		}
	}
	repo, err := m.readRepo(ctx, mg.repo, pr)
	if err != nil {
		return merge{}, err
	}
	if mg.pin.Method == "" {
		if mg.pin.Method, err = repo.method(); err != nil {
			return merge{}, fmt.Errorf("%s: %w", mg.repo, err)
		}
	}
	mg.form, mg.reason = choose(repo, pr, mg.pin)
	for deadline := time.Now().Add(settle); press && mg.reason == statusIndeterminate && time.Now().Before(deadline); {
		select {
		case <-ctx.Done():
			return merge{}, whyStopped(ctx, "the merge status", ctx.Err())
		case <-time.After(settlePoll):
		}
		if pr, err = view(ctx, m.Runner, mg.url(), mergeFields); err != nil {
			return merge{}, err
		}
		mg.form, mg.reason = choose(repo, pr, mg.pin)
	}
	mg.base, mg.defaultBranch = pr.BaseRefName, repo.defaultBranch
	mg.status, _ = pr.mergeStatus()
	return mg, nil
}

// choose chooses the form of a PR's merge, and the reason for a FormNone:
//
//	the PR is not open                      none, its state: merged, closed
//	head is not the PR's head               none, head-moved
//	the method is not an allowed one        none, method-not-allowed
//	clean, unstable                         plain
//	blocked on checks running or expected   auto where the repo allows
//	                                        auto-merge, else after-checks
//	blocked on anything else                none, the block's cause
//	any other status                        none, the status
func choose(repo repoSettings, pr prView, pin inbox.MergePin) (form, reason string) {
	if pr.State != stateOpen {
		return inbox.FormNone, strings.ToLower(pr.State)
	}
	if pr.HeadRefOid != pin.Head {
		return inbox.FormNone, reasonHeadMoved
	}
	if !slices.Contains(repo.methods, pin.Method) {
		return inbox.FormNone, reasonMethodNotAllowed
	}
	status, cause := pr.mergeStatus()
	switch {
	case status == statusClean || status == "unstable":
		return formPlain, ""
	case status == statusBlocked && (cause == "checks_running" || cause == "checks_expected"):
		if repo.autoMerge {
			return formAuto, ""
		}
		return formAfterChecks, ""
	case status == statusBlocked:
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
		return statusClean, ""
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
			return statusBlocked, "checks_running"
		case failing > 0:
			return statusBlocked, "checks_failing"
		case pr.ReviewDecision == "REVIEW_REQUIRED" || pr.ReviewDecision == "CHANGES_REQUESTED":
			return statusBlocked, "review_required"
		case passing == 0:
			return statusBlocked, "checks_expected"
		}
		return statusBlocked, "terminal"
	}
	return "unrecognised", ""
}

// args is the argv of `gh pr merge` for a plain, auto or after-checks merge.
func (mg merge) args() []string {
	args := []string{"pr", "merge", mg.number, "--repo", mg.repo, "--" + mg.pin.Method, "--match-head-commit", mg.pin.Head}
	if mg.form == formAuto {
		args = append(args, "--auto")
	}
	return args
}

// command is the merge as the card shows it.
func (mg merge) command() inbox.MergeCommand {
	if mg.form == inbox.FormNone {
		return inbox.MergeCommand{Form: mg.form, Reason: mg.reason, Pin: mg.pin}
	}
	return inbox.MergeCommand{Form: mg.form, Command: "gh " + strings.Join(mg.args(), " "), Pin: mg.pin}
}

// repoSettings are what a repo and a PR's base branch allow, and what the
// operator prefers there.
type repoSettings struct {
	// methods are those allowed, in the order crook tries them.
	methods []string
	// preferred is the operator's own method on GitHub, allowed or not.
	preferred string
	autoMerge bool
	// defaultBranch is the repo's.
	defaultBranch string
}

// method is the one for a merge that names none.
func (r repoSettings) method() (string, error) {
	switch {
	case len(r.methods) == 0:
		return "", errors.New("no merge method is allowed")
	case slices.Contains(r.methods, r.preferred):
		return r.preferred, nil
	}
	return r.methods[0], nil
}

// allowOnly takes away the methods that keep does not hold for.
func (r *repoSettings) allowOnly(keep func(method string) bool) {
	r.methods = slices.DeleteFunc(r.methods, func(m string) bool { return !keep(m) })
}

func notMergeCommit(method string) bool { return method != inbox.MethodMerge }

// repoQuery reads a repo's merge settings, the operator's own method there, and
// what classic branch protection holds them to on a branch.
const repoQuery = `query($owner: String!, $name: String!, $base: String!) {
  repository(owner: $owner, name: $name) {
    viewerPermission
    viewerDefaultMergeMethod
    squashMergeAllowed
    mergeCommitAllowed
    rebaseMergeAllowed
    autoMergeAllowed
    defaultBranchRef { name }
    ref(qualifiedName: $base) { refUpdateRule { requiresLinearHistory } }
  }
}`

// readRepo reads what the repo and pr's base branch allow. A caller without
// push access can merge nothing, so that is a failed read. The branch's rules
// count only while pr is open: once it is not, its branch may be gone.
func (m Merger) readRepo(ctx context.Context, repo string, pr prView) (repoSettings, error) {
	fail := func(err error) (repoSettings, error) {
		return repoSettings{}, fmt.Errorf("could not read the repo's merge settings: %w", err)
	}
	owner, name, _ := strings.Cut(repo, "/")
	out, err := m.Runner.Run(ctx, "api", "graphql", "-f", "query="+repoQuery,
		"-f", "owner="+owner, "-f", "name="+name, "-f", "base=refs/heads/"+pr.BaseRefName)
	if err != nil {
		return fail(whyStopped(ctx, "gh api", err))
	}
	var wire struct {
		Data struct {
			Repository *struct {
				Permission string `json:"viewerPermission"`
				Preferred  string `json:"viewerDefaultMergeMethod"`
				Squash     bool   `json:"squashMergeAllowed"`
				Merge      bool   `json:"mergeCommitAllowed"`
				Rebase     bool   `json:"rebaseMergeAllowed"`
				AutoMerge  bool   `json:"autoMergeAllowed"`
				Default    struct {
					Name string `json:"name"`
				} `json:"defaultBranchRef"`
				Ref *struct {
					// Rule is null where no classic protection applies.
					Rule *struct {
						LinearHistory bool `json:"requiresLinearHistory"`
					} `json:"refUpdateRule"`
				} `json:"ref"`
			} `json:"repository"`
		} `json:"data"`
	}
	if err := json.Unmarshal(out, &wire); err != nil {
		return fail(fmt.Errorf("gh api printed something other than a repo: %w", err))
	}
	w := wire.Data.Repository
	if w == nil {
		return fail(fmt.Errorf("GitHub gave no repo %s", repo))
	}
	if !slices.Contains([]string{"WRITE", "MAINTAIN", "ADMIN"}, w.Permission) {
		return fail(fmt.Errorf("your gh login has no push access to %s", repo))
	}
	r := repoSettings{preferred: strings.ToLower(w.Preferred), autoMerge: w.AutoMerge, defaultBranch: w.Default.Name}
	for _, method := range []struct {
		name    string
		allowed bool
	}{{inbox.MethodSquash, w.Squash}, {inbox.MethodMerge, w.Merge}, {inbox.MethodRebase, w.Rebase}} {
		if method.allowed {
			r.methods = append(r.methods, method.name)
		}
	}
	if pr.State != stateOpen {
		return r, nil
	}
	if w.Ref == nil {
		return fail(fmt.Errorf("GitHub gave no branch %q", pr.BaseRefName))
	}
	if w.Ref.Rule != nil && w.Ref.Rule.LinearHistory {
		r.allowOnly(notMergeCommit)
	}
	if err := m.applyRules(ctx, repo, pr.BaseRefName, &r); err != nil {
		return repoSettings{}, fmt.Errorf("could not read the rules on %s: %w", pr.BaseRefName, err)
	}
	return r, nil
}

// needsPlan is in GitHub's refusal to read the rules of a repo whose plan has
// none, as a private one's on a free plan. Assumed from what GitHub documents of
// its plans, not observed on this read.
const needsPlan = "Upgrade to GitHub"

// applyRules takes from r the methods that a ruleset's rule on branch forbids.
func (m Merger) applyRules(ctx context.Context, repo, branch string, r *repoSettings) error {
	out, err := m.Runner.Run(ctx, "api", "repos/"+repo+"/rules/branches/"+url.PathEscape(branch)+"?per_page=100")
	if err != nil && strings.Contains(err.Error(), needsPlan) {
		return nil
	}
	if err != nil {
		return whyStopped(ctx, "gh api", err)
	}
	var rules []struct {
		Type       string `json:"type"`
		Parameters struct {
			// Methods is absent where the rule limits none.
			Methods []string `json:"allowed_merge_methods"`
			// QueueMethod is how a merge queue merges, whatever method a merge
			// names.
			QueueMethod string `json:"merge_method"`
		} `json:"parameters"`
	}
	if err := json.Unmarshal(out, &rules); err != nil {
		return fmt.Errorf("gh api printed something other than a list of rules: %w", err)
	}
	for _, rule := range rules {
		switch {
		case rule.Type == "required_linear_history":
			r.allowOnly(notMergeCommit)
		case rule.Type == "merge_queue":
			r.allowOnly(func(method string) bool { return strings.EqualFold(method, rule.Parameters.QueueMethod) })
		case rule.Type == "pull_request" && rule.Parameters.Methods != nil:
			r.allowOnly(func(method string) bool { return slices.Contains(rule.Parameters.Methods, method) })
		}
	}
	return nil
}

var _ inbox.Merger = Merger{}

// Merged returns who merged the pull request at prURL and when, a zero time for
// one that is not merged.
func (m Merger) Merged(ctx context.Context, prURL string) (by string, at time.Time, err error) {
	if !IsPR(prURL) {
		return "", at, fmt.Errorf("%q is not a pull request URL", prURL)
	}
	pr, err := view(ctx, m.Runner, prURL, "state,mergedAt,mergedBy")
	if err != nil || pr.MergedAt == nil {
		return "", at, err
	}
	return cmp.Or(pr.MergedBy.Login, "someone GitHub does not name"), *pr.MergedAt, nil
}
