package decisions

import (
	"bytes"
	"context"
	"errors"
	"strings"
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

func TestTheOutcomeSaysOnlyWhatWasSeen(t *testing.T) {
	question := store.LoggedAsk{Kind: "question", Text: "Which?"}
	said := later(store.EventSaid, 2, func(e *store.Event) { e.Said = "B" })
	reply := later(store.EventPressed, 1, func(e *store.Event) {
		e.Button, e.Answers = "Reply", []store.LoggedAnswer{{Ask: "Which?", Text: "B"}}
	})
	for name, c := range map[string]struct {
		from  string
		after []store.Event
		want  string
		wait  int64
	}{
		"nothing":               {store.FromTurn, nil, "no answer seen", 0},
		"a message":             {store.FromTurn, []store.Event{said}, "the next message to the agent: B", 2},
		"a message not told":    {store.FromTurn, []store.Event{later(store.EventSaid, 2, nil)}, "the agent was sent a message, which crook wasn't told", 2},
		"a press, logged after": {store.FromTurn, []store.Event{said, reply}, "pressed Reply on its card: B", 1},
		"left":                  {store.FromTurn, []store.Event{later(store.EventLeft, 3, nil)}, "no answer seen, and the agent no longer asks", 0},
		"a permission":          {store.FromPermission, nil, "answer not known: the harness doesn't tell crook", 0},
		"time": {store.FromAsk, []store.Event{later(store.EventSettled, 5, func(e *store.Event) {
			e.Settlement = &store.Settlement{State: store.Expired, SettledBy: store.ByTime}
		})}, "expired", 5},
		"an agent": {store.FromAsk, []store.Event{later(store.EventSettled, 5, func(e *store.Event) {
			e.Settlement = &store.Settlement{State: store.Withdrawn, SettledBy: "1-2"}
		})}, "withdrawn by agent 1-2", 5},
	} {
		ds := From(append([]store.Event{askedOf("d", c.from, question)}, c.after...))
		if len(ds) != 1 || ds[0].Outcome != c.want {
			t.Errorf("%s: %+v, want %q", name, ds, c.want)
			continue
		}
		if settled := ds[0].SettledAtMs; c.wait == 0 && settled != 0 || c.wait != 0 && settled != asked1+c.wait*minute {
			t.Errorf("%s: settled at %d", name, settled)
		}
	}
}

func TestAnEventOfNoKnownDecisionIsLeftOut(t *testing.T) {
	if ds := From([]store.Event{later(store.EventSaid, 1, nil)}); len(ds) != 0 {
		t.Errorf("%+v", ds)
	}
}

type merger struct {
	inbox.Merger
	at    time.Time
	err   error
	asked int
}

func (m *merger) Merged(context.Context, string) (string, time.Time, error) {
	m.asked++
	return "octo", m.at, m.err
}

func TestAMergeOffTheCardIsReadFromGitHub(t *testing.T) {
	ask := askedOf("d", store.FromTurn, store.LoggedAsk{Kind: inbox.KindMerge, Text: "Merge it", Subject: pr})
	left := later(store.EventLeft, 9, nil)
	pressed := later(store.EventPressed, 1, func(e *store.Event) { e.Button, e.Result = "Merge", "Merged into main: "+pr })
	for name, c := range map[string]struct {
		events []store.Event
		m      merger
		want   string
		asked  int
	}{
		"merged":     {[]store.Event{ask, left}, merger{at: time.UnixMilli(asked1 + 4*minute)}, "merged on GitHub by octo", 1},
		"not merged": {[]store.Event{ask}, merger{}, "no answer seen", 1},
		"unreadable": {[]store.Event{ask}, merger{err: errors.New("offline")}, "no answer seen", 1},
		"pressed":    {[]store.Event{ask, pressed}, merger{}, "pressed Merge on its card: Merged into main: " + pr, 0},
	} {
		ds := From(c.events)
		ReadMerges(t.Context(), &c.m, ds)
		if ds[0].Outcome != c.want || c.m.asked != c.asked {
			t.Errorf("%s: %q, asked GitHub %d times", name, ds[0].Outcome, c.m.asked)
		}
		if unread := len(ds[0].MergesUnread) > 0; unread != (c.m.err != nil) {
			t.Errorf("%s: unread = %v", name, ds[0].MergesUnread)
		}
	}
}

func TestWhatIsNotKnownIsSaid(t *testing.T) {
	ds := From([]store.Event{askedOf("d", store.FromTurn, store.LoggedAsk{Kind: "check", Text: "Look\x1b[2J"})})
	var out bytes.Buffer
	Show(&out, ds[0])
	for _, want := range []string{"Recommended  not said", "Why you      not stated", "Outcome      no answer seen", "Folder       not known"} {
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
