package decisions

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/store"
)

const (
	asked1 = int64(1766490000000)
	minute = int64(60_000)
	pr     = "https://github.com/o/r/pull/1"
)

func askedOf(id, from string, asks ...store.LoggedAsk) store.Event {
	return store.Event{TimeMs: asked1, Decision: id, Kind: store.EventAsked, From: from, Asker: &store.Asker{Title: "the cache"}, Asks: asks}
}

func later(kind store.EventKind, minutes int64, change func(*store.Event)) store.Event {
	e := store.Event{TimeMs: asked1 + minutes*minute, Decision: "d", Kind: kind}
	if change != nil {
		change(&e)
	}
	return e
}

// came is each thing that came of d as a list shows it.
func came(d Decision) []string {
	var out []string
	for _, c := range d.Came() {
		out = append(out, d.after(c)+c.What)
	}
	return out
}

func TestWhatCameIsOnlyWhatWasSeen(t *testing.T) {
	said := later(store.EventSaid, 2, func(e *store.Event) { e.Said = "B" })
	press := func(minutes int64, button string, answers ...store.LoggedAnswer) store.Event {
		return later(store.EventPressed, minutes, func(e *store.Event) { e.Button, e.Answers = button, answers })
	}
	sent := func(e store.Event, text string) store.Event { e.Sent = text; return e }
	settled := func(as store.Settlement) store.Event {
		return later(store.EventSettled, 5, func(e *store.Event) { e.Settlement = &as })
	}
	left := later(store.EventLeft, 3, nil)
	for name, c := range map[string]struct {
		from  string
		after []store.Event
		want  []string
	}{
		"nothing":            {store.FromTurn, nil, []string{"no answer seen"}},
		"a message":          {store.FromTurn, []store.Event{said}, []string{"after 2m, the next message to the agent: B"}},
		"a message not told": {store.FromTurn, []store.Event{later(store.EventSaid, 2, nil)}, []string{"after 2m, the agent was sent a message, which crook wasn't told"}},
		"a Reply, logged after its message": {store.FromTurn, []store.Event{said, sent(press(1, "Reply", store.LoggedAnswer{Text: "B"}), "B\n")},
			[]string{"after 1m, pressed Reply on its card: B"}},
		"a message after a Merge that told the agent nothing": {store.FromTurn, []store.Event{press(1, "Merge"), said},
			[]string{"after 1m, pressed Merge on its card", "after 2m, the next message to the agent: B"}},
		"another message than the press sent": {store.FromTurn, []store.Event{sent(press(1, "Merge"), "I merged it."), said},
			[]string{"after 1m, pressed Merge on its card", "after 2m, the next message to the agent: B"}},
		"a message after a dismissal": {store.FromTurn, []store.Event{press(1, "Dismiss"), said},
			[]string{"after 1m, pressed Dismiss on its card", "after 2m, the next message to the agent: B"}},
		"left":                          {store.FromTurn, []store.Event{left}, []string{"no answer seen, and the agent no longer asks"}},
		"a permission":                  {store.FromPermission, nil, []string{"answer not known: the harness doesn't say, and one given on a card is listed apart"}},
		"time":                          {store.FromAsk, []store.Event{settled(store.Settlement{State: store.Expired, SettledBy: store.ByTime})}, []string{"after 5m, expired"}},
		"the assistant":                 {store.FromAsk, []store.Event{settled(store.Settlement{State: store.Answered, Answer: "B", SettledBy: store.ByAssistant, Why: "naming"})}, []string{"after 5m, answered by your assistant: B (why: naming)"}},
		"an agent":                      {store.FromAsk, []store.Event{settled(store.Settlement{State: store.Withdrawn, SettledBy: "1-2"})}, []string{"after 5m, withdrawn by agent 1-2"}},
		"a prompt known from its press": {store.FromScreen, []store.Event{press(0, "Yes")}, []string{"pressed Yes on its card"}},
	} {
		ds := From(append([]store.Event{askedOf("d", c.from, store.LoggedAsk{Kind: "question", Text: "Which?"})}, c.after...))
		if len(ds) != 1 || !slices.Equal(came(ds[0]), c.want) {
			t.Errorf("%s: %q, want %q", name, came(ds[0]), c.want)
		}
	}
}

func TestAnEventOfNoKnownDecisionIsLeftOut(t *testing.T) {
	if ds := From([]store.Event{later(store.EventSaid, 1, nil)}); len(ds) != 0 {
		t.Errorf("%+v", ds)
	}
}

// merger has GitHub say that 1 was merged and that 2 was not.
type merger struct {
	inbox.Merger
	err   error
	asked atomic.Int32
}

func (m *merger) Merged(_ context.Context, url string) (string, time.Time, error) {
	m.asked.Add(1)
	if m.err != nil || url != pr {
		return "", time.Time{}, m.err
	}
	return "octo", time.UnixMilli(asked1 + 4*minute), nil
}

func TestAMergeOffTheCardIsReadFromGitHub(t *testing.T) {
	const other = "https://github.com/o/r/pull/2"
	merge := func(url string) store.LoggedAsk {
		return store.LoggedAsk{Kind: inbox.KindMerge, Text: "Merge it", Subject: url}
	}
	press := func(result, merged string) store.Event {
		return later(store.EventPressed, 1, func(e *store.Event) { e.Button, e.Result, e.Merged = "Merge", result, merged })
	}
	said := later(store.EventSaid, 6, func(e *store.Event) { e.Said = "Use B" })
	byOcto := "after 4m, merged on GitHub by octo: " + pr
	for name, c := range map[string]struct {
		events []store.Event
		err    error
		want   []string
		asked  int32
	}{
		"one of two, and a message": {[]store.Event{askedOf("d", store.FromTurn, merge(pr), merge(other)), said}, nil,
			[]string{byOcto, "after 6m, the next message to the agent: Use B", "not merged on GitHub: " + other}, 2},
		"unreadable": {[]store.Event{askedOf("d", store.FromTurn, merge(pr))}, errors.New("offline"),
			[]string{"no answer seen", "GitHub could not be asked who merged " + pr + ": offline"}, 1},
		"merged by a press": {[]store.Event{askedOf("d", store.FromTurn, merge(pr)), press("Merged", pr)}, nil,
			[]string{"after 1m, pressed Merge on its card: Merged"}, 0},
		"later, after a press": {[]store.Event{askedOf("d", store.FromTurn, merge(pr)), press("Auto-merge is on", "")}, nil,
			[]string{"after 1m, pressed Merge on its card: Auto-merge is on", byOcto}, 1},
	} {
		ds, m := From(c.events), &merger{err: c.err}
		ReadMerges(t.Context(), m, ds)
		if !slices.Equal(came(ds[0]), c.want) || m.asked.Load() != c.asked {
			t.Errorf("%s: %q, want %q; asked GitHub %d times", name, came(ds[0]), c.want, m.asked.Load())
		}
	}
	m := &merger{}
	twice := From([]store.Event{askedOf("d", store.FromTurn, merge(pr)), askedOf("e", store.FromTurn, merge(pr))})
	if ReadMerges(t.Context(), m, twice); m.asked.Load() != 1 || len(twice[0].Merges)+len(twice[1].Merges) != 2 {
		t.Errorf("one pull request asked of twice: GitHub asked %d times, %+v", m.asked.Load(), twice)
	}
}

func TestACrookAskIsAboutTheWorkItNames(t *testing.T) {
	d := From([]store.Event{askedOf("d", store.FromAsk, store.LoggedAsk{Kind: "question", Text: "Which?", Subject: "the parser"})})[0]
	var out bytes.Buffer
	if List(&out, []Decision{d}); !strings.Contains(out.String(), "the parser") {
		t.Errorf("%s", out.String())
	}
}

func TestWhatIsNotKnownIsSaid(t *testing.T) {
	ds := From([]store.Event{askedOf("d", store.FromTurn, store.LoggedAsk{Kind: "check", Text: "Look\x1b[2J"})})
	var out bytes.Buffer
	Show(&out, ds[0])
	for _, want := range []string{"Recommended  not said", "Why you      not stated", "What came    no answer seen", "Folder       not known"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %q in\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "\x1b") {
		t.Error("an agent's control character reaches the terminal")
	}
}

func TestMatches(t *testing.T) {
	d := From([]store.Event{askedOf("d", store.FromTurn, store.LoggedAsk{Kind: "question", Text: "Which one?"})})[0]
	if !d.Matches(nil) || !d.Matches([]string{"WHICH", "cache"}) || d.Matches([]string{"which", "other"}) {
		t.Error("matches by other than every word")
	}
}

func reaction(decision, card, id string, minutes int64, on bool) store.Event {
	return store.Event{
		TimeMs: asked1 + minutes*minute, Decision: decision, Kind: store.EventReacted, From: store.FromReaction, Card: card, Reaction: id, On: on,
		Asker: &store.Asker{Title: "the cache"}, Asks: []store.LoggedAsk{{Kind: "blocked", Text: "Which?"}},
	}
}

func TestReactionsAreShownWithTheirDecision(t *testing.T) {
	ds := From([]store.Event{
		askedOf("d", store.FromTurn, store.LoggedAsk{Kind: "question", Text: "Which one?"}),
		reaction("d", "c", "context", 1, true), reaction("d", "c", "unneeded", 2, true), reaction("d", "c", "format", 3, true),
		reaction("d", "c", "format", 4, false), reaction("d", "c", "context", 5, true),
	})
	if len(ds) != 1 || !slices.Equal(ds[0].Reactions, []string{"unneeded", "context"}) {
		t.Fatalf("%+v", ds)
	}
	if got := came(ds[0]); !slices.Equal(got, []string{"no answer seen"}) {
		t.Errorf("a reaction is taken for what came of it: %q", got)
	}
	if !ds[0].Matches([]string{"more context"}) {
		t.Error("not found by its reaction")
	}
	var out bytes.Buffer
	Show(&out, ds[0])
	List(&out, ds)
	for _, want := range []string{"Reactions    Didn't need me, Needed more context", "your reaction: Didn't need me, Needed more context"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %q in\n%s", want, out.String())
		}
	}
	if got := Counts(ds); !strings.Contains(got, "1  Didn't need me") || !strings.Contains(got, "0  Card format") {
		t.Errorf("counts:\n%s", got)
	}
}

func TestAReactionToWhatTheLogLacksIsItsOwn(t *testing.T) {
	ds := From([]store.Event{reaction("p", "c1", "context", 1, true), reaction("p", "c1", "format", 2, true), reaction("p", "c2", "context", 3, true), reaction("q", "c3", "context", 4, true), reaction("q", "c3", "context", 5, false)})
	if len(ds) != 2 || len(ds[0].Reactions) != 1 || len(ds[1].Reactions) != 2 || ds[0].ID == ds[1].ID {
		t.Fatalf("%+v", ds)
	}
	if got := came(ds[0]); !slices.Equal(got, []string{"not known: crook has this prompt from your reaction to its card, and a permission that the harness asked for is listed apart"}) {
		t.Errorf("%q", got)
	}
}

// A prompt known only from a press on its card has a name with the time of the
// press, which a reaction can't know.
func TestAReactionToAPromptKnownFromItsPress(t *testing.T) {
	press := func(name string, minutes int64) store.Event {
		return store.Event{TimeMs: asked1 + minutes*minute, Decision: name, Kind: store.EventPressed, From: store.FromScreen, Card: "c", Button: "Yes",
			Asker: &store.Asker{}, Asks: []store.LoggedAsk{{Text: "Run it?"}}}
	}
	ds := From([]store.Event{reaction("p", "c", "context", 1, true), press("p-1", 2), press("p-2", 10), reaction("p", "c", "format", 9, true), reaction("p", "c", "unneeded", 11, true)})
	if len(ds) != 2 || !slices.Equal(ds[1].Reactions, []string{"context"}) || !slices.Equal(ds[0].Reactions, []string{"unneeded", "format"}) {
		t.Errorf("%+v", ds)
	}
}
