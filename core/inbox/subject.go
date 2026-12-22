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

// Merger is the core's merge of a pull request, ARCHITECTURE.md's "The
// merge". head is the commit the ask names, empty when it names none.
type Merger interface {
	// Compose returns the merge command for a pull request as GitHub's state
	// stands, pinned to head, or to the pull request's own when head is empty.
	Compose(ctx context.Context, prURL, head string) (MergeCommand, error)
	// Merge merges head of a pull request when the operator presses Merge,
	// if the merge works now, and returns what came of it. It fails when it
	// could not tell whether the pull request merged.
	Merge(ctx context.Context, prURL, head string) (MergeResult, error)
}

// MergeState is what came of a merge, as GitHub has it.
type MergeState int

const (
	// MergeNone is a merge that did not go through.
	MergeNone MergeState = iota
	// MergeDone is a pull request the press merged.
	MergeDone
	// MergeAlready is a pull request that was merged before the press.
	MergeAlready
	// MergeAuto is a pull request GitHub merges once its checks pass.
	MergeAuto
	// MergeAccepted is a merge GitHub took that is not seen merged, as one in
	// a merge queue.
	MergeAccepted
)

// MergeResult is what came of a merge: its state, the branch the pull request
// merges into, and for MergeNone, why.
type MergeResult struct {
	State MergeState
	Base  string
	Why   string
}

// MergeCommand is what the Merger composes for a pull request: its form, the
// reason for a FormNone, and otherwise the command. Head is the commit it is
// pinned to.
type MergeCommand struct {
	Form, Reason, Command, Head string
}

// FormNone is the form of a pull request with nothing to merge.
const FormNone = "none"

// FactMerge is the fact a merge ask gets when it has no command: why.
const FactMerge = "merge"

// FactCommit is the fact a merge ask gets with its Merge when it names no
// commit: which one Merge merges, and that crook chose it.
const FactCommit = "commit"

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
// ask shows a composed command or why it has none, and offers Merge once the
// commit to merge is known: the head it names, or else the pull request's own
// when its command was composed.
func (a *Ask) isMerge() bool {
	return a.Kind == KindMerge && a.Subject != nil && a.Subject.Kind == SubjectGitHubPR
}

// SubjectRef names what there is to read about one card's subject: its facts,
// and its merge command when one of the card's asks is for its merge, pinned
// to that ask's head.
type SubjectRef struct {
	ItemID, URL string
	Merge       bool
	Head        string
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
	ref := SubjectRef{ItemID: it.ID, URL: a.Subject.URL, Merge: a.isMerge()}
	if ref.Merge {
		ref.Head = a.head
	}
	return ref, true
}

// Reading is what Read found about a subject.
type Reading struct {
	facts []Fact
	merge MergeCommand
	// mergeErr is why the Merger composed no command, if it failed.
	mergeErr error
}

// Read reads the facts of every subject in refs, and composes the command of
// every merge, reading each distinct URL's facts once and composing each
// distinct merge once, all at the same time, within the read timeout.
func (in *Inbox) Read(ctx context.Context, refs []SubjectRef) map[SubjectRef]Reading {
	timeout := in.ReadTimeout
	if timeout == 0 {
		timeout = FactsTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	type merge struct{ url, head string }
	type composed struct {
		cmd MergeCommand
		err error
	}
	facts := map[string]*[]Fact{}
	merges := map[merge]*composed{}
	var wg sync.WaitGroup
	for _, ref := range refs {
		if facts[ref.URL] == nil {
			var f []Fact
			facts[ref.URL] = &f
			if _, p, _ := in.provider(ref.URL); p != nil {
				wg.Go(func() { f = p.Facts(ctx, ref.URL) })
			}
		}
		if m := (merge{ref.URL, ref.Head}); ref.Merge && merges[m] == nil {
			c := &composed{}
			merges[m] = c
			wg.Go(func() { c.cmd, c.err = in.compose(ctx, m.url, m.head) })
		}
	}
	wg.Wait()
	out := make(map[SubjectRef]Reading, len(refs))
	for _, ref := range refs {
		r := Reading{facts: *facts[ref.URL]}
		if c := merges[merge{ref.URL, ref.Head}]; ref.Merge {
			r.merge, r.mergeErr = c.cmd, c.err
		}
		out[ref] = r
	}
	return out
}

// errNoMerger is why an inbox with no Merger composes nothing.
var errNoMerger = errors.New("this inbox has no merge")

// compose asks the Merger for prURL's merge command, pinned to head.
func (in *Inbox) compose(ctx context.Context, prURL, head string) (MergeCommand, error) {
	if in.Merger == nil {
		return MergeCommand{}, errNoMerger
	}
	return in.Merger.Compose(ctx, prURL, head)
}

// WithReadings returns a copy of items in which every subject that readings
// has shows its facts, and every merge ask its composed command, or a fact
// saying why it has none. One that names no commit gets Merge at the commit
// its command was composed for. It leaves items as they are.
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
				s.Facts = append(s.Facts, Fact{Name: FactMerge, Value: "nothing to merge: " + r.merge.Reason})
			default:
				a.Command = r.merge.Command
			}
			if a.head == "" && r.merge.Head != "" {
				s.Facts = append(s.Facts, Fact{Name: FactCommit, Value: r.merge.Head[:min(7, len(r.merge.Head))] + ", the latest when read: the agent named none"})
				a.Actions = append(slices.Clone(a.Actions), mergeAction(mergePrefix+r.merge.Head))
			}
		}
	}
	return out
}
