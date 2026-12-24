package inbox

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dbaggott/crook/core/store"
)

// reactionTo is a reaction to it, as a surface sends one.
func reactionTo(it Item) ReactRequest {
	r := ReactRequest{Item: it.ID, Request: it.Request, Reaction: "context", On: true}
	r.Card.Title = it.Agent.Title
	for _, a := range it.Asks {
		r.Card.Asks = append(r.Card.Asks, ReactedAsk{Key: a.Key, Kind: a.Kind, Text: a.Text, Options: labels(a.Options)})
	}
	return r
}

func reacted(t *testing.T, r ReactRequest) store.Event {
	t.Helper()
	e, err := r.Event(time.UnixMilli(1))
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// A reaction is found again only under the name its decision was asked by.
func TestAReactionIsOfTheDecisionThatWaited(t *testing.T) {
	want := func(t *testing.T, f *fakeHC) {
		t.Helper()
		ds := waiting(nameAt("t1"), f.record("t1"))
		it := listed(t, f.inbox())[0]
		if got := reacted(t, reactionTo(it)).Decision; len(ds) != 1 || got != ds[0].Decision {
			t.Errorf("a reaction to %s is of %s, want that of %+v", it.ID, got, ds)
		}
	}
	t.Run("a turn's asks", func(t *testing.T) { want(t, newFakeHC(t, askingTerm())) })
	t.Run("a prompt", func(t *testing.T) {
		want(t, promptOn(t, []PromptQuestion{{Text: "Which fruit do you prefer?", Header: "Fruit", Options: named("Apple", "Banana", "Cherry")}},
			readScreen(t, "screen-claude-code-ask.txt")))
	})
	t.Run("a turn that stopped", func(t *testing.T) {
		f := newFakeHC(t, inTerm("t1", StateDone, 7, reportJSON(t, Report{Version: ReportVersion, Writer: writer, Turn: 7, Asks: []ReportAsk{}})))
		if err := f.store.Update(f.nameOf("t1"), func(r *store.Record, _ bool) error { r.Turn = store.Stopped; return nil }); err != nil {
			t.Fatal(err)
		}
		want(t, f)
	})
	t.Run("a crook ask", func(t *testing.T) {
		in := newFakeHC(t, askingTerm()).inbox()
		asks(t, in, store.Decision{Question: "Which?", About: "the cache"})
		items := listed(t, in)
		i := slices.IndexFunc(items, IsDecision)
		if got, asked := reacted(t, reactionTo(items[i])).Decision, loggedBy(t, in)[0].Decision; got != asked {
			t.Errorf("of %s, want %s", got, asked)
		}
	})
	t.Run("a permission outside an integration", func(t *testing.T) {
		r := ReactRequest{Item: nameAt("t1") + ":3:blocked-0a1b2c3d", Reaction: "unneeded", Card: ReactedCard{Asks: []ReactedAsk{{Key: "permission-5-ab", Kind: KindBlocked, Text: "rm"}}}}
		if got := reacted(t, r).Decision; got != promptID(nameAt("t1"), "permission-5-ab") {
			t.Errorf("of %s", got)
		}
	})
}

// A press refused as stale ends a request, which would bring a dismissed card
// back. A reaction to a card that left must not.
func TestAReactionChangesNoRecord(t *testing.T) {
	f := newFakeHC(t, askingTerm())
	in := f.inbox()
	it := listed(t, in)[0]
	if res := in.Act(t.Context(), Press{ItemID: it.ID, ActionID: ActDismiss}); res.Result != ResultOK {
		t.Fatalf("%+v", res)
	}
	before := f.record("t1")
	if err := in.Store.Append(reacted(t, reactionTo(it))); err != nil {
		t.Fatal(err)
	}
	if after := f.record("t1"); !reflect.DeepEqual(before, after) || len(listed(t, in)) != 0 {
		t.Errorf("the record became %+v, from %+v", after, before)
	}
}

func TestAReactionIsChecked(t *testing.T) {
	for name, change := range map[string]func(*ReactRequest){
		"item id":     func(r *ReactRequest) { r.Item = "t1" },
		"no reaction": func(r *ReactRequest) { r.Reaction = "love" },
		"asks":        func(r *ReactRequest) { r.Card.Asks = nil },
		"no kind":     func(r *ReactRequest) { r.Card.Asks[0].Kind = "" },
		"request":     func(r *ReactRequest) { r.Request = "1-2:w3" },
	} {
		var r ReactRequest
		if err := json.Unmarshal(example(t, "react-request.json"), &r); err != nil {
			t.Fatal(err)
		}
		reacted(t, r)
		change(&r)
		if _, err := r.Event(time.Now()); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
