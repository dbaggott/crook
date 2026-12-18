// Package github is the subject provider for GitHub pull requests: it reads a
// PR's facts with `gh` and gives its card an Open action.
//
// Every call goes through a Runner, so a test substitutes one that answers
// from fixtures and records the argv each call would have run.
package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/dbaggott/crook/core/inbox"
)

// PRKind is the subject kind of a GitHub pull request, which actions on a PR
// key on.
const PRKind = inbox.SubjectGitHubPR

// prURL is the PR_URL pattern of
// https://github.com/dbaggott/dnbg-plugins/blob/main/dnbg-workflow/scripts/merge-command.sh. Its
// parts become `gh`'s argv, so only characters GitHub allows in a name get
// through.
var prURL = regexp.MustCompile(`^https://github\.com/([A-Za-z0-9_-]+/[A-Za-z0-9._-]+)/pull/([1-9][0-9]*)$`)

// viewFields are the fields of `gh pr view --json` the facts come from.
const viewFields = "title,state,reviewDecision,statusCheckRollup,mergeable,mergeStateStatus,additions,deletions,closingIssuesReferences"

// Fact names.
const (
	FactTitle     = "title"
	FactState     = "state"
	FactReview    = "review"
	FactChecks    = "checks"
	FactMergeable = "mergeable"
	FactDiff      = "diff"
	FactCloses    = "closes"
	// FactError replaces the others when the PR could not be read.
	FactError = "error"
)

// ActOpen is the id of the action that opens the PR in a browser.
const ActOpen = "open"

// Runner runs `gh` with args and returns what it printed on stdout.
type Runner interface {
	Run(ctx context.Context, args ...string) ([]byte, error)
}

// ExecRunner runs the `gh` found on PATH.
type ExecRunner struct{}

func (ExecRunner) Run(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "gh", args...)
	// A child gh leaves holding the pipes open would otherwise keep Output
	// waiting past ctx's deadline.
	cmd.WaitDelay = time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, fmt.Errorf("gh %s: %w: %s", args[0], err, msg)
		}
		return nil, fmt.Errorf("gh %s: %w", args[0], err)
	}
	return out, nil
}

// PRProvider claims a subject whose URL is a GitHub pull request, and reads
// its facts.
type PRProvider struct {
	Runner Runner
}

// IsPR reports whether url is a pull request URL that is safe to pass to a
// command.
func IsPR(url string) bool { return prURL.MatchString(url) }

// Claim claims a URL that matches prURL, with an Open action, and leaves any
// other alone.
func (PRProvider) Claim(url string) (string, []inbox.Action, bool) {
	if !prURL.MatchString(url) {
		return "", nil, false
	}
	open := inbox.Action{
		ID: ActOpen, Label: "Open", Kind: inbox.ActionNavigate,
		Target: &inbox.Target{URL: url},
	}
	return PRKind, []inbox.Action{open}, true
}

// Facts reads a claimed PR's facts with one `gh pr view`. A PR it cannot read
// gets one error fact in place of the others.
func (p PRProvider) Facts(ctx context.Context, url string) []inbox.Fact {
	// The argv is built from the pattern's parts, never from the URL as given.
	m := prURL.FindStringSubmatch(url)
	if m == nil {
		return []inbox.Fact{unreadable(fmt.Errorf("%q is not a pull request URL", url))}
	}
	pr, err := p.view(ctx, "https://github.com/"+m[1]+"/pull/"+m[2])
	// gh killed at the context's end reports only the kill, so say why.
	switch {
	case err == nil:
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		err = fmt.Errorf("gh pr view did not answer in time: %w", ctx.Err())
	case ctx.Err() != nil:
		err = fmt.Errorf("gh pr view was stopped: %w", ctx.Err())
	}
	if err != nil {
		return []inbox.Fact{unreadable(err)}
	}
	return pr.facts()
}

func unreadable(err error) inbox.Fact {
	return inbox.Fact{Name: FactError, Value: "could not read the PR from GitHub: " + err.Error()}
}

func (p PRProvider) view(ctx context.Context, url string) (prView, error) {
	var pr prView
	out, err := p.Runner.Run(ctx, "pr", "view", url, "--json", viewFields)
	if err != nil {
		return pr, err
	}
	if err := json.Unmarshal(out, &pr); err != nil {
		return pr, fmt.Errorf("gh pr view printed something other than a PR: %w", err)
	}
	// state is a non-null enum on every PR, so its absence means gh printed
	// no PR at all, and the zero values would read as facts.
	if pr.State == "" {
		return pr, fmt.Errorf("gh pr view printed no PR state")
	}
	return pr, nil
}

// prView is the part of `gh pr view --json <viewFields>` the facts use.
type prView struct {
	Title                   string        `json:"title"`
	State                   string        `json:"state"`
	ReviewDecision          string        `json:"reviewDecision"`
	StatusCheckRollup       []rollupCheck `json:"statusCheckRollup"`
	Mergeable               string        `json:"mergeable"`
	MergeStateStatus        string        `json:"mergeStateStatus"`
	Additions               int           `json:"additions"`
	Deletions               int           `json:"deletions"`
	ClosingIssuesReferences []struct {
		URL string `json:"url"`
	} `json:"closingIssuesReferences"`
}

func (pr prView) facts() []inbox.Fact {
	mergeable := words(pr.Mergeable)
	if pr.MergeStateStatus != "" {
		mergeable += " (" + words(pr.MergeStateStatus) + ")"
	}
	closes := make([]string, len(pr.ClosingIssuesReferences))
	for i, c := range pr.ClosingIssuesReferences {
		closes[i] = c.URL
	}
	return []inbox.Fact{
		{Name: FactTitle, Value: pr.Title},
		{Name: FactState, Value: words(pr.State)},
		{Name: FactReview, Value: words(pr.ReviewDecision)},
		{Name: FactChecks, Value: pr.checks()},
		{Name: FactMergeable, Value: mergeable},
		{Name: FactDiff, Value: fmt.Sprintf("+%d -%d", pr.Additions, pr.Deletions)},
		{Name: FactCloses, Value: orNone(strings.Join(closes, ", "))},
	}
}

// rollupCheck is one entry of statusCheckRollup: a CheckRun, which has Name,
// WorkflowName, StartedAt, Status and Conclusion, or a StatusContext, which
// has Context and State.
type rollupCheck struct {
	Name         string `json:"name"`
	WorkflowName string `json:"workflowName"`
	StartedAt    string `json:"startedAt"`
	Status       string `json:"status"`
	Conclusion   string `json:"conclusion"`
	Context      string `json:"context"`
	State        string `json:"state"`
}

// checks counts the latest run of each check, keyed as `gh pr checks` keys
// them (cli/cli pkg/cmd/pr/checks/aggregate.go), so a re-run replaces the
// run it repeats. A check is pending until it finishes; a finished one passes
// on SUCCESS, SKIPPED or NEUTRAL and fails on anything else.
func (pr prView) checks() string {
	latest := map[string]rollupCheck{}
	for _, c := range pr.StatusCheckRollup {
		key := "context/" + c.Context
		if c.Context == "" {
			key = "run/" + c.Name + "/" + c.WorkflowName
		}
		if prev, ok := latest[key]; !ok || c.newerThan(prev) {
			latest[key] = c
		}
	}
	if len(latest) == 0 {
		return "none"
	}
	var passing, failing, pending int
	for _, c := range latest {
		switch {
		case !c.finished():
			pending++
		case c.result() == "SUCCESS" || c.result() == "SKIPPED" || c.result() == "NEUTRAL":
			passing++
		default:
			failing++
		}
	}
	return fmt.Sprintf("%d passing, %d failing, %d pending", passing, failing, pending)
}

// finished reports whether the check has a result: a check run that is
// COMPLETED, or a status context that is neither PENDING nor EXPECTED.
func (c rollupCheck) finished() bool {
	if c.Context != "" {
		return c.State != "PENDING" && c.State != "EXPECTED"
	}
	return c.Status == "COMPLETED"
}

func (c rollupCheck) result() string {
	if c.Context != "" {
		return c.State
	}
	return c.Conclusion
}

// newerThan orders two runs of one check. A run still to finish is newer
// than a finished one, since a queued run has no start time yet; otherwise
// the later start is newer. startedAt is RFC 3339 in UTC, so it orders as a
// string.
func (c rollupCheck) newerThan(prev rollupCheck) bool {
	if c.finished() != prev.finished() {
		return !c.finished()
	}
	return c.StartedAt > prev.StartedAt
}

// words turns a GraphQL enum value such as CHANGES_REQUESTED into
// "changes requested", and an absent one into "none".
func words(enum string) string {
	return orNone(strings.ToLower(strings.ReplaceAll(enum, "_", " ")))
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}
