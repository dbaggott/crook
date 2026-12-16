package inbox

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"
)

// SubjectProvider adds a kind, actions and facts to an ask whose subject URL
// it recognises. Claim reads nothing, so computing items costs no fetch; only
// Read asks for Facts.
type SubjectProvider interface {
	// Claim reports whether the provider recognises url, and if so the
	// subject's kind and the actions it adds.
	Claim(url string) (kind string, actions []Action, ok bool)
	// Facts reads the facts about a URL the provider claimed. It returns by
	// ctx's deadline, and a fact it could not read becomes a fact saying so.
	Facts(ctx context.Context, url string) []Fact
}

// FactsTimeout bounds the reading of every subject's facts and merge command
// in one Read call, so a slow subject source costs cards their facts rather
// than holding up `ls`.
const FactsTimeout = 10 * time.Second

// Performer is the installed merge performer, ARCHITECTURE.md's "The merge
// performer".
type Performer interface {
	// Installed reports whether a performer is installed.
	Installed() bool
	// Compose returns the merge command for a pull request as GitHub's state
	// stands.
	Compose(ctx context.Context, prURL string) (MergeCommand, error)
	// Merge merges a pull request when the operator presses Merge.
	Merge(ctx context.Context, prURL string) ActResult
}

// MergeCommand is what the performer composes for a pull request: its form,
// the reason for a FormNone, and otherwise the command.
type MergeCommand struct {
	Form, Reason, Command string
}

// FormNone is the form of a pull request with nothing to merge yet.
const FormNone = "none"

// FactMerge is the fact a merge ask gets when it has no command: why.
const FactMerge = "merge"

// claim gives an ask's subject to the first provider that recognises its URL,
// and returns the actions that provider adds.
func (in *Inbox) claim(a *Ask) []Action {
	if a.Subject == nil {
		return nil
	}
	kind, _, actions := in.provider(a.Subject.URL)
	a.Subject.Kind = kind
	return actions
}

// provider returns the first provider that recognises url, with its claim.
func (in *Inbox) provider(url string) (kind string, p SubjectProvider, actions []Action) {
	for _, p := range in.Providers {
		if kind, actions, ok := p.Claim(url); ok {
			return kind, p, actions
		}
	}
	return "", nil, nil
}

// isMerge reports whether an ask is for the merge of a GitHub PR. Every such
// ask shows a composed command or why it has none, and offers Merge when a
// performer is installed.
func (a *Ask) isMerge() bool {
	return a.Kind == KindMerge && a.Subject != nil && a.Subject.Kind == SubjectGitHubPR
}

// SubjectRef names what there is to read about one card's subject: its facts,
// and its merge command when one of the card's asks is for its merge.
type SubjectRef struct {
	ItemID, URL string
	Merge       bool
}

// Subjects returns what there is to read about items, each once.
func Subjects(items []Item) []SubjectRef {
	var out []SubjectRef
	for i := range items {
		for j := range items[i].Asks {
			if ref, ok := items[i].subject(&items[i].Asks[j]); ok && !slices.Contains(out, ref) {
				out = append(out, ref)
			}
		}
	}
	return out
}

// subject returns what there is to read about ask a of the item, if a provider
// claimed its subject.
func (it *Item) subject(a *Ask) (SubjectRef, bool) {
	if a.Subject == nil || a.Subject.Kind == "" {
		return SubjectRef{}, false
	}
	return SubjectRef{ItemID: it.ID, URL: a.Subject.URL, Merge: a.isMerge()}, true
}

// Reading is what Read found about a subject.
type Reading struct {
	facts []Fact
	merge MergeCommand
	// mergeErr is why the performer composed no command, if it failed.
	mergeErr error
}

// Read reads the facts of every subject in refs, and composes the command of
// every merge, reading each distinct URL once, all at the same time, within
// the read timeout.
func (in *Inbox) Read(ctx context.Context, refs []SubjectRef) map[SubjectRef]Reading {
	timeout := in.ReadTimeout
	if timeout == 0 {
		timeout = FactsTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	byURL := map[string]*Reading{}
	composing := map[string]bool{}
	var wg sync.WaitGroup
	for _, ref := range refs {
		r := byURL[ref.URL]
		if r == nil {
			r = &Reading{}
			byURL[ref.URL] = r
			if _, p, _ := in.provider(ref.URL); p != nil {
				wg.Go(func() { r.facts = p.Facts(ctx, ref.URL) })
			}
		}
		if ref.Merge && !composing[ref.URL] {
			composing[ref.URL] = true
			wg.Go(func() { r.merge, r.mergeErr = in.compose(ctx, ref.URL) })
		}
	}
	wg.Wait()
	out := make(map[SubjectRef]Reading, len(refs))
	for _, ref := range refs {
		out[ref] = *byURL[ref.URL]
	}
	return out
}

// errNoPerformer is why an inbox with no Performer composes nothing.
var errNoPerformer = errors.New("no merge performer is installed")

// compose asks the performer for prURL's merge command.
func (in *Inbox) compose(ctx context.Context, prURL string) (MergeCommand, error) {
	if in.Performer == nil {
		return MergeCommand{}, errNoPerformer
	}
	return in.Performer.Compose(ctx, prURL)
}

// WithReadings returns a copy of items in which every subject that readings
// has shows its facts, and every merge ask its composed command, or a fact
// saying why it has none. It leaves items as they are.
func WithReadings(items []Item, readings map[SubjectRef]Reading) []Item {
	out := slices.Clone(items)
	for i := range out {
		it := &out[i]
		it.Asks = slices.Clone(it.Asks)
		for j := range it.Asks {
			a := &it.Asks[j]
			ref, ok := it.subject(a)
			if !ok {
				continue
			}
			r, ok := readings[ref]
			if !ok {
				continue
			}
			s := *a.Subject
			s.Facts = slices.Clone(r.facts)
			a.Subject = &s
			if !ref.Merge {
				continue
			}
			switch {
			case r.mergeErr != nil:
				s.Facts = append(s.Facts, Fact{Name: FactMerge, Value: "could not compose the merge command: " + r.mergeErr.Error()})
			case r.merge.Form == FormNone:
				s.Facts = append(s.Facts, Fact{Name: FactMerge, Value: "nothing to merge yet: " + r.merge.Reason})
			default:
				a.Command = r.merge.Command
			}
		}
	}
	return out
}
