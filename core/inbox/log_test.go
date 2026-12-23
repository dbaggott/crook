package inbox

import (
	"os"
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
