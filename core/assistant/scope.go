package assistant

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/dbaggott/crook/core/github"
	"github.com/dbaggott/crook/core/inbox"
)

// stopped is why the assistant answers nothing on this machine at now, or nil.
func (f File) stopped(now time.Time) error {
	s, err := f.Read()
	if err != nil {
		return fmt.Errorf("the assistant's setting can't be read: %w", err)
	}
	if !s.On {
		return errors.New("the operator turned the assistant off")
	}
	l, err := f.local()
	if err != nil {
		return fmt.Errorf("whether this machine missed a change of the assistant's setting can't be read: %w", err)
	}
	if l.MissedAtMs != 0 || l.gap(now) {
		return errors.New(waiting)
	}
	return nil
}

// WaitFor is how long it, a card that is new now, waits for the assistant
// before it is shown: 0 for one that the assistant is not asked about, and while
// it answers nothing on this machine.
func (f File) WaitFor(it inbox.Item, now time.Time) time.Duration {
	s, err := f.Read()
	if err != nil || f.stopped(now) != nil || !asks(it) || s.outside(it) != "" {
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
	case !it.AssistantReplies():
		return "the assistant can't reply to this agent"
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
