// Package decisions is `crook decisions`: it looks back at the decisions that
// reached the operator, as the log that core/store keeps tells of them. What the
// log does not say it says is not known, and it takes nothing for an answer that
// may not be one.
package decisions

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/store"
)

// Decision is one decision, and everything the log has of it.
type Decision struct {
	// ID is what the operator names it by.
	ID        string            `json:"id"`
	AskedAtMs int64             `json:"askedAtMs"`
	From      string            `json:"from"`
	Asker     store.Asker       `json:"asker"`
	Asks      []store.LoggedAsk `json:"asks,omitempty"`
	// Message is what the agent said as it asked: the nearest there is to why
	// the decision needed the operator, which no agent states.
	Message string `json:"message,omitempty"`
	// Events are what came after, in the order it happened.
	Events []store.Event `json:"events,omitempty"`
	// Reactions are the ids of the operator's reactions to its card, in the
	// order they are offered.
	Reactions []string `json:"reactions,omitempty"`
	// Merges are what GitHub says of the pull requests it asks to merge, but
	// those that a press on its card merged.
	Merges []Merge `json:"merges,omitempty"`
}

// Merge is what GitHub says of a pull request.
type Merge struct {
	URL string `json:"url"`
	// By and AtMs are who merged it and when, and AtMs is 0 for one that is not
	// merged.
	By   string `json:"by,omitempty"`
	AtMs int64  `json:"atMs,omitempty"`
	// Error is why GitHub could not be asked.
	Error string `json:"error,omitempty"`
}

// idLength is how many characters of a hash name a decision.
const idLength = 7

// From puts events together as decisions, the last asked first. An event of a
// decision that the log does not have the asking of is left out.
func From(events []store.Event) []Decision {
	events = slices.Clone(events)
	// A press is logged once it is done, after what it led to.
	slices.SortStableFunc(events, func(a, b store.Event) int { return cmp.Compare(a.TimeMs, b.TimeMs) })
	at := map[string]int{}
	var out []Decision
	var reactions []store.Event
	for _, e := range events {
		if e.Kind == store.EventReacted {
			reactions = append(reactions, e)
			continue
		}
		i, known := at[e.Decision]
		if !known {
			if e.Asker == nil {
				continue
			}
			i, at[e.Decision] = len(out), len(out)
			out = append(out, begin(e.Decision, e))
		}
		if e.Kind != store.EventAsked {
			out[i].Events = append(out[i].Events, e)
		}
	}
	out = react(out, at, events, reactions)
	slices.SortStableFunc(out, func(a, b Decision) int { return cmp.Compare(a.AskedAtMs, b.AskedAtMs) })
	slices.Reverse(out)
	return out
}

// begin is the decision that the log calls name, as e, its first event, has it.
func begin(name string, e store.Event) Decision {
	sum := sha256.Sum256([]byte(name))
	return Decision{
		ID: hex.EncodeToString(sum[:])[:idLength], AskedAtMs: e.TimeMs, From: e.From, Asker: *e.Asker,
		Asks: e.Asks, Message: e.Message,
	}
}

// reactionDelay is how long a reaction can take to reach the log, with a
// surface sending it a second time.
const reactionDelay = time.Minute

// react puts reactions, in the order they were made, with the decisions they
// are about: out, by the names in at, which events tell of. One about a card
// that the log knows no decision of is a decision of its own.
func react(out []Decision, at map[string]int, events, reactions []store.Event) []Decision {
	// A press names its prompt by when it was pressed, so what ties a reaction
	// to it is the card. An answered card takes no reactions, so its press is the
	// next one, unless the reaction was still on its way when the card was pressed.
	pressed := func(r store.Event) (int, bool) {
		found := ""
		for _, e := range events {
			if e.From == store.FromScreen && e.Card == r.Card && e.TimeMs >= r.TimeMs-reactionDelay.Milliseconds() {
				found = e.Decision
				break
			}
		}
		i, ok := at[found]
		return i, ok
	}
	on := map[int]map[string]bool{}
	for _, r := range reactions {
		i, known := at[r.Decision]
		if !known {
			i, known = pressed(r)
		}
		if !known {
			// The same prompt can be shown again in a later turn.
			name := r.Decision
			if r.Asks[0].Kind == inbox.KindBlocked {
				name = r.Card
			}
			if i, known = at[name]; !known {
				i, at[name] = len(out), len(out)
				out = append(out, begin(name, r))
			}
		}
		if on[i] == nil {
			on[i] = map[string]bool{}
		}
		on[i][r.Reaction] = r.On
	}
	for i, set := range on {
		for _, r := range inbox.Reactions {
			if set[r.ID] {
				out[i].Reactions = append(out[i].Reactions, r.ID)
			}
		}
	}
	// A card known only from a reaction since taken back tells nothing.
	return slices.DeleteFunc(out, func(d Decision) bool { return d.From == store.FromReaction && len(d.Reactions) == 0 })
}

// reacted are the labels of d's reactions.
func (d Decision) reacted() []string {
	var out []string
	for _, r := range inbox.Reactions {
		if slices.Contains(d.Reactions, r.ID) {
			out = append(out, r.Label)
		}
	}
	return out
}

// Came is one thing that came of a decision, in words, and when, 0 for what has
// no time.
type Came struct {
	AtMs int64
	What string
}

// Came are the things that came of d, in the order they happened, and otherwise
// what is known of why there are none. None is said to be the answer: a
// dismissal and a message can both follow a question.
func (d Decision) Came() []Came {
	var out []Came
	// What a press sent the agent, its harness reports as said too.
	sent := func(said string) bool {
		return said != "" && slices.ContainsFunc(d.Events, func(e store.Event) bool {
			return slices.Equal(strings.Fields(e.Sent), strings.Fields(said))
		})
	}
	left := false
	for _, e := range d.Events {
		switch {
		case e.Kind == store.EventLeft:
			left = true
		case e.Kind != store.EventSaid || !sent(e.Said):
			out = append(out, Came{e.TimeMs, outcome(e) + d.suggested(e)})
		}
	}
	var untimed []Came
	for _, m := range d.Merges {
		switch {
		case m.Error != "":
			untimed = append(untimed, Came{0, "GitHub could not be asked who merged " + m.URL + ": " + m.Error})
		case m.AtMs == 0:
			untimed = append(untimed, Came{0, "not merged on GitHub: " + m.URL})
		default:
			out = append(out, Came{m.AtMs, "merged on GitHub by " + m.By + ": " + m.URL})
		}
	}
	slices.SortStableFunc(out, func(a, b Came) int { return cmp.Compare(a.AtMs, b.AtMs) })
	if len(out) == 0 {
		none := "no answer seen"
		switch {
		case d.From == store.FromReaction && d.Asks[0].Kind == inbox.KindBlocked:
			none = "not known: crook has this prompt from your reaction to its card, and a permission that the harness asked for is listed apart"
		case d.From == store.FromReaction:
			none = "not known: crook has this card only from your reaction to it"
		case d.From == store.FromPermission:
			none = "answer not known: the harness doesn't say, and one given on a card is listed apart"
		case left:
			none += ", and the agent no longer asks"
		}
		out = append(out, Came{0, none})
	}
	return append(out, untimed...)
}

// suggested says that an answer of the operator's in e is one that their
// assistant had suggested, or nothing.
func (d Decision) suggested(e store.Event) string {
	if e.By == store.ByAssistant {
		return ""
	}
	given := e.Answers
	if s := e.Settlement; s != nil && s.SettledBy == store.ByOperator && s.State == store.Answered {
		// It has one ask, whose card says more than the ask does.
		given = []store.LoggedAnswer{{Text: s.Answer}}
	}
	n := 0
	for _, a := range given {
		if slices.ContainsFunc(d.Events, func(h store.Event) bool {
			return slices.ContainsFunc(h.Suggested, func(s store.LoggedAnswer) bool { return s.Text == a.Text && (a.Ask == "" || s.Ask == a.Ask) })
		}) {
			n++
		}
	}
	switch {
	case n == 0:
		return ""
	case n == len(given):
		return " (suggested by your assistant)"
	}
	return fmt.Sprintf(" (%d of these suggested by your assistant)", n)
}

// outcome is what e says came of its decision.
func outcome(e store.Event) string {
	switch e.Kind {
	case store.EventAnswered:
		return "answered in its prompt: " + answers(e.Answers)
	case store.EventSaid:
		if e.Said == "" {
			return "the agent was sent a message, which crook wasn't told"
		}
		return "the next message to the agent: " + e.Said
	case store.EventHeld:
		text := "your assistant left it to you" + because(e.Why)
		if len(e.Suggested) > 0 {
			text += ", and suggested: " + answers(e.Suggested)
		}
		return text
	case store.EventSettled:
		s := e.Settlement
		by := s.SettledBy
		switch by {
		case store.ByOperator:
			by = "on its card"
		case store.ByTime:
			return "expired"
		case store.ByAssistant:
			return "answered by your assistant: " + s.Answer + because(s.Why)
		default:
			by = "by agent " + by
		}
		if s.State == store.Answered {
			return "answered " + by + ": " + s.Answer
		}
		return string(s.State) + " " + by
	}
	text := "pressed " + e.Button + " on its card"
	if e.By == store.ByAssistant {
		text = "your assistant " + text
	}
	switch {
	case len(e.Answers) > 0:
		text += ": " + answers(e.Answers)
	case e.Result != "":
		text += ": " + e.Result
	}
	return text + because(e.Why)
}

// because is why the operator's assistant did something, to go after what.
func because(why string) string {
	if why == "" {
		return ""
	}
	return " (why: " + why + ")"
}

// answers are given as one text, each with its question when there are several.
func answers(given []store.LoggedAnswer) string {
	if len(given) == 0 {
		return "nothing crook could read"
	}
	if len(given) == 1 {
		return given[0].Text
	}
	var parts []string
	for _, a := range given {
		parts = append(parts, fmt.Sprintf("%q: %s", a.Ask, a.Text))
	}
	return strings.Join(parts, "; ")
}

// about is the work that d is about, as far as it is known.
func (d Decision) about() string {
	if d.From == store.FromAsk {
		return d.Asks[0].Subject
	}
	return cmp.Or(d.Asker.Title, d.Asker.Folder, "work not known")
}

// Matches reports whether d has every one of words, in any case.
func (d Decision) Matches(words []string) bool {
	parts := append([]string{d.ID, d.about(), d.Asker.Folder, d.Message}, d.reacted()...)
	for _, c := range d.Came() {
		parts = append(parts, c.What)
	}
	for _, a := range d.Asks {
		parts = append(append(parts, a.Text, a.Subject, a.Command), a.Options...)
	}
	text := strings.ToLower(strings.Join(parts, "\n"))
	return !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(text, strings.ToLower(w)) })
}

const (
	// mergeTimeout bounds asking GitHub about one pull request.
	mergeTimeout = 10 * time.Second
	// mergesAtOnce is how many it is asked about at the same time.
	mergesAtOnce = 8
)

// ReadMerges asks merger what became of the pull requests that ds ask to merge,
// but those that a press on their card merged.
func ReadMerges(ctx context.Context, merger inbox.Merger, ds []Decision) {
	read := map[string]*Merge{}
	of := make([][]*Merge, len(ds))
	for i, d := range ds {
		for _, a := range d.Asks {
			pressed := func(e store.Event) bool { return e.Merged == a.Subject }
			if a.Kind != inbox.KindMerge || a.Subject == "" || slices.ContainsFunc(d.Events, pressed) {
				continue
			}
			if read[a.Subject] == nil {
				read[a.Subject] = &Merge{URL: a.Subject}
			}
			of[i] = append(of[i], read[a.Subject])
		}
	}
	var wg sync.WaitGroup
	free := make(chan struct{}, mergesAtOnce)
	for _, m := range read {
		wg.Go(func() {
			free <- struct{}{}
			defer func() { <-free }()
			ctx, cancel := context.WithTimeout(ctx, mergeTimeout)
			defer cancel()
			by, at, err := merger.Merged(ctx, m.URL)
			if err != nil {
				m.Error = err.Error()
			} else if !at.IsZero() {
				m.By, m.AtMs = by, at.UnixMilli()
			}
		})
	}
	wg.Wait()
	for i := range ds {
		for _, m := range of[i] {
			ds[i].Merges = append(ds[i].Merges, *m)
		}
	}
}
