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

// MergePin is what a merge is held to: the commit it merges and its method.
// Each is empty where an ask leaves it open.
type MergePin struct{ Head, Method string }

// full reports whether p leaves nothing open.
func (p MergePin) full() bool { return p.Head != "" && p.Method != "" }

// Merger is the core's merge of a pull request, ARCHITECTURE.md's "The
// merge".
type Merger interface {
	// Merged returns who merged a pull request and when, a zero time for one
	// that is not merged.
	Merged(ctx context.Context, prURL string) (by string, at time.Time, err error)
	// Compose returns the merge command for a pull request as GitHub's state
	// stands, held to what pin names, and choosing what it leaves open.
	Compose(ctx context.Context, prURL string, pin MergePin) (MergeCommand, error)
	// Merge merges a pull request when the operator presses Merge, as pin
	// says, which leaves nothing open, if the merge works now, and returns
	// what came of it. It fails when it could not tell whether the pull
	// request merged. With a standing, which is nil when the operator pressed,
	// it merges only what GitHub calls clean, now, into the repo's default
	// branch, once the standing allows the repo.
	Merge(ctx context.Context, prURL string, pin MergePin, standing *Standing) (MergeResult, error)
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
// merges into, and for MergeNone, why, and whether the same merge may work
// later with nothing done to it but waiting.
type MergeResult struct {
	State MergeState
	Base  string
	Why   string
	Later bool
}

// MergeCommand is what the Merger composes for a pull request: its form, the
// reason for a FormNone, and otherwise the command. Pin is what it is held to,
// with nothing left open.
type MergeCommand struct {
	Form, Reason, Command string
	Pin                   MergePin
}

// FormNone is the form of a pull request with nothing to merge.
const FormNone = "none"

// FactMerge is the fact a merge ask gets when it has no command: why.
const FactMerge = "merge"

// FactCommit is the fact a merge ask gets with its Merge when it names no
// commit: which one Merge merges, and that crook chose it.
const FactCommit = "commit"

// FactMethod is the fact a merge ask gets with its Merge when it names no
// method: which one Merge uses, and that crook chose it.
const FactMethod = "method"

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
// ask shows a composed command or why it has none, and offers Merge once its
// commit and method are known: those it names, or else those its command was
// composed with.
func (a *Ask) isMerge() bool {
	return a.Kind == KindMerge && a.Subject != nil && a.Subject.Kind == SubjectGitHubPR
}

// SubjectRef names what there is to read about one card's subject: its facts,
// and its merge command when one of the card's asks is for its merge, held to
// what that ask names.
type SubjectRef struct {
	ItemID, URL string
	Merge       bool
	Pin         MergePin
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
		ref.Pin = a.pin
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
	type merge struct {
		url string
		pin MergePin
	}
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
		if m := (merge{ref.URL, ref.Pin}); ref.Merge && merges[m] == nil {
			c := &composed{}
			merges[m] = c
			wg.Go(func() { c.cmd, c.err = in.compose(ctx, m.url, m.pin) })
		}
	}
	wg.Wait()
	out := make(map[SubjectRef]Reading, len(refs))
	for _, ref := range refs {
		r := Reading{facts: *facts[ref.URL]}
		if c := merges[merge{ref.URL, ref.Pin}]; ref.Merge {
			r.merge, r.mergeErr = c.cmd, c.err
		}
		out[ref] = r
	}
	return out
}

// errNoMerger is why an inbox with no Merger composes nothing.
var errNoMerger = errors.New("this inbox has no merge")

// compose asks the Merger for prURL's merge command, held to pin.
func (in *Inbox) compose(ctx context.Context, prURL string, pin MergePin) (MergeCommand, error) {
	if in.Merger == nil {
		return MergeCommand{}, errNoMerger
	}
	return in.Merger.Compose(ctx, prURL, pin)
}

// WithReadings returns a copy of items in which every subject that readings
// has shows its facts, and every merge ask its composed command, or a fact
// saying why it has none. One that leaves its commit or its method open gets
// Merge as its command was composed. It leaves items as they are.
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
			if a.pin.full() || !r.merge.Pin.full() {
				continue
			}
			if a.pin.Head == "" {
				s.Facts = append(s.Facts, Fact{Name: FactCommit, Value: r.merge.Pin.Head[:min(7, len(r.merge.Pin.Head))] + ", the latest when read: the agent named none"})
			}
			if a.pin.Method == "" {
				s.Facts = append(s.Facts, Fact{Name: FactMethod, Value: r.merge.Pin.Method + ", chosen when read: the agent named none"})
			}
			merge := a.mergeAction(r.merge.Pin)
			merge.Tick = it.ticksMerges()
			a.Actions = append(slices.Clone(a.Actions), merge)
		}
	}
	return out
}
