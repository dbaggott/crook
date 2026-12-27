package assistant

import (
	"slices"
	"time"

	"github.com/dbaggott/crook/core/github"
	"github.com/dbaggott/crook/core/inbox"
)

// WaitFor is how long it, a card that is new now, waits for the assistant
// before it is shown: 0 for one that the assistant is not asked about, and while
// it answers nothing on this machine, as when no server runs.
func (f File) WaitFor(it inbox.Item, now time.Time) time.Duration {
	s, err := f.Read()
	if err != nil || !s.On || !asks(it) || s.outside(it) != "" {
		return 0
	}
	if l, err := f.local(); err != nil || l.MissedAtMs != 0 || l.gap(now) {
		return 0
	}
	return time.Duration(s.WaitSeconds) * time.Second
}

// asks reports whether it wants anything of the operator.
func asks(it inbox.Item) bool {
	return slices.ContainsFunc(it.Asks, func(a inbox.Ask) bool { return a.Kind != inbox.KindDone && a.Kind != inbox.KindLimited })
}

// outside is why the assistant is not asked about it, or empty.
func (s Setting) outside(it inbox.Item) string {
	has := func(kind string) bool {
		return slices.ContainsFunc(it.Asks, func(a inbox.Ask) bool { return a.Kind == kind })
	}
	switch {
	case has(inbox.KindBlocked):
		return "a prompt in its terminal takes only your own answer"
	case it.Source != inbox.SourceReport:
		return "it stopped or failed without a question"
	case has(inbox.KindCheck):
		return "it asks you to do or check something"
	case !it.Replies():
		return "crook can't reply to this agent"
	case !has(inbox.KindMerge):
		return ""
	}
	ask, _, _ := it.Merge()
	if ask == nil {
		return "it asks for a merge together with something else, or names no one pull request"
	}
	if repo, _ := github.RepoOf(ask.Subject.URL); !s.allowsMerge(repo) {
		return "you did not allow merges in " + repo
	}
	return ""
}
