package inbox

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/dbaggott/crook/core/store"
)

// loggedBy is the log of in's decisions, less what t1's report itself logged.
func loggedBy(t *testing.T, in *Inbox) []store.Event {
	t.Helper()
	events, _, err := in.Store.Events()
	if err != nil {
		t.Fatal(err)
	}
	return events
}

func TestAPressIsLoggedWithItsAnswer(t *testing.T) {
	f := newFakeHC(t, askingTerm())
	in := f.inbox()
	it := listed(t, in)[0]
	if res := in.Act(t.Context(), Press{ItemID: it.ID, ActionID: ActReply, Answers: []Answer{{Ask: it.Asks[0].Key, Text: "Looks good"}}}); res.Result != ResultOK {
		t.Fatalf("%+v", res)
	}
	events := loggedBy(t, in)
	if len(events) != 1 || events[0].Decision != it.Request || events[0].Button != "Reply" ||
		len(events[0].Answers) != 1 || events[0].Answers[0] != (store.LoggedAnswer{Ask: "Look", Text: "Looks good"}) {
		t.Errorf("events = %+v", events)
	}
	if res := in.Act(t.Context(), Press{ItemID: it.ID, ActionID: "reply-no-more"}); res.Result != ResultStale || len(loggedBy(t, in)) != 1 {
		t.Errorf("a refused press: %+v, %+v", res, loggedBy(t, in))
	}
}

// A press is found again only under the name its decision was asked by.
func TestAPressIsOfTheDecisionThatWaited(t *testing.T) {
	waited := func(t *testing.T, f *fakeHC) string {
		t.Helper()
		ds := waiting(nameAt("t1"), f.record("t1"))
		if len(ds) != 1 {
			t.Fatalf("waiting = %+v", ds)
		}
		return ds[0].Decision
	}
	pressed := func(t *testing.T, in *Inbox, p Press, want string) store.Event {
		t.Helper()
		if res := in.Act(t.Context(), p); res.Result != ResultOK {
			t.Fatalf("%+v", res)
		}
		events := loggedBy(t, in)
		if len(events) != 1 || events[0].Decision != want {
			t.Fatalf("events = %+v, want one of %s", events, want)
		}
		return events[0]
	}
	t.Run("a prompt", func(t *testing.T) {
		f := promptOn(t, []PromptQuestion{{Text: "Which fruit do you prefer?", Header: "Fruit", Options: named("Apple", "Banana", "Cherry")}},
			readScreen(t, "screen-claude-code-ask.txt"))
		in := f.inbox()
		it := listed(t, in)[0]
		pressed(t, in, Press{ItemID: it.ID, Ask: it.Asks[0].Key, ActionID: it.Asks[0].Actions[0].ID}, waited(t, f))
	})
	t.Run("a turn that stopped", func(t *testing.T) {
		f := newFakeHC(t, inTerm("t1", StateDone, 7, reportJSON(t, Report{Version: ReportVersion, Writer: writer, Turn: 7, Asks: []ReportAsk{}})))
		err := f.store.Update(f.nameOf("t1"), func(r *store.Record, _ bool) error { r.Turn = store.Stopped; return nil })
		if err != nil {
			t.Fatal(err)
		}
		in := f.inbox()
		pressed(t, in, Press{ItemID: listed(t, in)[0].ID, ActionID: ActDismiss}, waited(t, f))
	})
	for state, merged := range map[MergeState]string{MergeDone: mergePR, MergeAuto: ""} {
		t.Run(fmt.Sprintf("a merge that came to %d", state), func(t *testing.T) {
			f := newFakeHC(t, inTerm("t1", StateDone, 7, mergeReport(t, writer, KindMerge, mergePR, head1)))
			in := mergeInbox(f, &fakeMerger{res: MergeResult{State: state, Base: "main"}})
			e := pressed(t, in, Press{ItemID: id("t1", "w7", askCardKey), Ask: "m", ActionID: ActMerge}, waited(t, f))
			if e.Merged != merged || !strings.Contains(e.Result, mergePR) || !strings.Contains(e.Sent, mergePR) {
				t.Errorf("event = %+v", e)
			}
		})
	}
}

func TestAPermissionsPressSaysWhatItWas(t *testing.T) {
	f := newFakeHC(t, inTerm("t1", StateBlocked, 7, ""))
	f.screens["t1"] = readScreen(t, "screen-claude-code-permission.txt")
	in := f.inbox()
	it := listed(t, in)[0]
	option := it.Asks[0].Actions[0]
	if res := in.Act(t.Context(), Press{ItemID: it.ID, ActionID: option.ID, Ask: it.Asks[0].Key}); res.Result != ResultOK {
		t.Fatalf("%+v", res)
	}
	events := loggedBy(t, in)
	if len(events) != 1 || events[0].From != store.FromScreen || events[0].Asker == nil || len(events[0].Asks) != 1 ||
		events[0].Asks[0].Text != it.Asks[0].Text || events[0].Answers[0].Text != option.Label {
		t.Errorf("events = %+v", events)
	}
}

func TestADecisionOutlivesItsFilesInTheLog(t *testing.T) {
	f := newFakeHC(t, askingTerm())
	in := f.inbox()
	id := asks(t, in, store.Decision{Question: "Which?", About: "the cache", Recommended: "A"})
	if err := in.settle(t.Context(), id, store.Settlement{State: store.Answered, Answer: "B", SettledBy: store.ByOperator}, time.Now()); err != nil {
		t.Fatal(err)
	}
	events := loggedBy(t, in)
	if len(events) != 2 || events[0].From != store.FromAsk || events[0].Asks[0].Recommended != "A" || events[0].Asker.Agent == "" ||
		events[1].Settlement.Answer != "B" || events[1].Decision != events[0].Decision {
		t.Errorf("events = %+v", events)
	}
}

// A decision matters more than its log.
func TestALogThatCannotBeWrittenStopsNothing(t *testing.T) {
	f := newFakeHC(t, askingTerm())
	in := f.inbox()
	it := listed(t, in)[0]
	if err := os.Mkdir(in.Store.LogFile(), 0o700); err != nil {
		t.Fatal(err)
	}
	if res := in.Act(t.Context(), Press{ItemID: it.ID, ActionID: ActDismiss}); res.Result != ResultOK {
		t.Errorf("%+v", res)
	}
}
