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
	// Merges are the pull requests of its merge asks that GitHub says are
	// merged, and MergesUnread why any could not be read.
	Merges       []Merge  `json:"merges,omitempty"`
	MergesUnread []string `json:"mergesUnread,omitempty"`
	// Outcome is what is known of how it was settled, in words, and SettledAtMs
	// when, 0 when it is not known to be.
	Outcome     string `json:"outcome"`
	SettledAtMs int64  `json:"settledAtMs,omitempty"`
}

// Merge is a merged pull request.
type Merge struct {
	URL  string `json:"url"`
	By   string `json:"by"`
	AtMs int64  `json:"atMs"`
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
	for _, e := range events {
		i, known := at[e.Decision]
		if !known {
			if e.Asker == nil {
				continue
			}
			sum := sha256.Sum256([]byte(e.Decision))
			i, at[e.Decision] = len(out), len(out)
			out = append(out, Decision{
				ID: hex.EncodeToString(sum[:])[:idLength], AskedAtMs: e.TimeMs, From: e.From, Asker: *e.Asker,
				Asks: e.Asks, Message: e.Message,
			})
		}
		if e.Kind != store.EventAsked {
			out[i].Events = append(out[i].Events, e)
		}
	}
	for i := range out {
		out[i].settle()
	}
	slices.Reverse(out)
	return out
}

// settle works out d's Outcome from what is known of it.
func (d *Decision) settle() {
	d.Outcome, d.SettledAtMs = "", 0
	left := false
	for _, e := range d.Events {
		if e.Kind == store.EventLeft {
			left = true
			continue
		}
		d.Outcome, d.SettledAtMs = outcome(e), e.TimeMs
		break
	}
	if len(d.Merges) > 0 {
		last := slices.MaxFunc(d.Merges, func(a, b Merge) int { return cmp.Compare(a.AtMs, b.AtMs) })
		merged := "merged on GitHub by " + last.By
		if len(d.Merges) > 1 {
			merged = fmt.Sprintf("%d pull requests merged on GitHub, the last by %s", len(d.Merges), last.By)
		}
		if d.SettledAtMs == 0 || last.AtMs < d.SettledAtMs {
			d.Outcome, d.SettledAtMs = merged, last.AtMs
		} else {
			d.Outcome += "; " + merged
		}
	}
	switch {
	case d.Outcome != "":
	case d.From == store.FromPermission:
		d.Outcome = "answer not known: the harness doesn't tell crook"
	case left:
		d.Outcome = "no answer seen, and the agent no longer asks"
	default:
		d.Outcome = "no answer seen"
	}
}

// outcome is what e, the first thing that came of a decision, says of it.
func outcome(e store.Event) string {
	switch e.Kind {
	case store.EventAnswered:
		return "answered in its prompt: " + answers(e.Answers)
	case store.EventSaid:
		if e.Said == "" {
			return "the agent was sent a message, which crook wasn't told"
		}
		return "the next message to the agent: " + e.Said
	case store.EventSettled:
		s := e.Settlement
		by := s.SettledBy
		switch by {
		case store.ByOperator:
			by = "on its card"
		case store.ByTime:
			return "expired"
		default:
			by = "by agent " + by
		}
		if s.State == store.Answered {
			return "answered " + by + ": " + s.Answer
		}
		return string(s.State) + " " + by
	}
	text := "pressed " + e.Button + " on its card"
	switch {
	case len(e.Answers) > 0:
		return text + ": " + answers(e.Answers)
	case e.Result != "":
		return text + ": " + e.Result
	}
	return text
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
	return cmp.Or(d.Asker.Title, d.Asker.Folder, "work not known")
}

// Matches reports whether d has every one of words, in any case.
func (d Decision) Matches(words []string) bool {
	parts := []string{d.ID, d.about(), d.Asker.Folder, d.Message, d.Outcome}
	for _, a := range d.Asks {
		parts = append(append(parts, a.Text, a.Subject, a.Command), a.Options...)
	}
	text := strings.ToLower(strings.Join(parts, "\n"))
	return !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(text, strings.ToLower(w)) })
}

// mergeTimeout bounds asking GitHub about every merge at once.
const mergeTimeout = 10 * time.Second

// ReadMerges asks merger who merged the pull requests that each of ds asked
// for, unless a press on its card did.
func ReadMerges(ctx context.Context, merger inbox.Merger, ds []Decision) {
	ctx, cancel := context.WithTimeout(ctx, mergeTimeout)
	defer cancel()
	var wg sync.WaitGroup
	for i := range ds {
		wg.Go(func() { ds[i].readMerges(ctx, merger) })
	}
	wg.Wait()
}

func (d *Decision) readMerges(ctx context.Context, merger inbox.Merger) {
	for _, a := range d.Asks {
		pressed := func(e store.Event) bool { return e.Button == "Merge" && strings.HasSuffix(e.Result, a.Subject) }
		if a.Kind != inbox.KindMerge || a.Subject == "" || slices.ContainsFunc(d.Events, pressed) {
			continue
		}
		by, at, err := merger.Merged(ctx, a.Subject)
		if err != nil {
			d.MergesUnread = append(d.MergesUnread, fmt.Sprintf("%s: %v", a.Subject, err))
		} else if !at.IsZero() {
			d.Merges = append(d.Merges, Merge{URL: a.Subject, By: by, AtMs: at.UnixMilli()})
		}
	}
	d.settle()
}
