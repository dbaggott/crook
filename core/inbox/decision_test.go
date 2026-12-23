package inbox

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/dbaggott/crook/core/store"
)

// asks has the agent in t1 put d to the operator, and returns its id.
func asks(t *testing.T, in *Inbox, d store.Decision) string {
	t.Helper()
	d.Asker.Pid = 1
	id, err := in.Ask(t.Context(), in.Asking(t.Context(), []int{99999, pidOf(t, in)}), d, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// askingTerm is an agent in t1 whose turn ended with asks.
func askingTerm() term {
	return inTerm("t1", StateDone, 7, `{"version":8,"writer":"w","time":1,"turn":7,"ended":true,"asks":[{"kind":"check","text":"Look"}]}`)
}

// pidOf is the pid of the one agent with a record.
func pidOf(t *testing.T, in *Inbox) int {
	t.Helper()
	all, err := in.Store.All()
	if err != nil || len(all) != 1 {
		t.Fatalf("records = %v, %v", all, err)
	}
	for a := range all {
		return a.Pid
	}
	return 0
}

// decisionCard is the one card of a decision that in lists.
func decisionCard(t *testing.T, in *Inbox) Item {
	t.Helper()
	l, err := in.Items(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var found []Item
	for _, it := range l.Items {
		if IsDecision(it) {
			found = append(found, it)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d decision cards in %+v", len(found), l.Items)
	}
	return found[0]
}

func TestADecisionHasACardBesideItsAgents(t *testing.T) {
	hc := newFakeHC(t, askingTerm())
	in := hc.inbox()
	before, err := in.Items(t.Context())
	if err != nil || len(before.Items) != 1 {
		t.Fatalf("%+v, %v", before, err)
	}
	asks(t, in, store.Decision{Question: "Which store?", About: "the cache", Options: []string{"SQLite", "Files"}, Recommended: "Files", GoingAhead: true})
	l, err := in.Items(t.Context())
	if err != nil || len(l.Items) != 2 || l.Items[0].ID != before.Items[0].ID {
		t.Fatalf("%+v, %v", l, err)
	}
	it := decisionCard(t, in)
	if it.Agent.Integration != "herdr" || it.Agent.Title != "the cache" || it.button("", ActJump) == nil || !strings.Contains(it.Asks[0].Text, "Recommended: Files. The agent goes ahead") {
		t.Errorf("card %+v", it)
	}
	data, err := json.Marshal(ItemList{ProtocolVersion: ProtocolVersion, CrookVersion: "dev", Items: l.Items})
	if err != nil {
		t.Fatal(err)
	}
	if err := validate(t, schema(t, "item-list"), data); err != nil {
		t.Error(err)
	}
}

func TestADecisionOutlivesItsAgent(t *testing.T) {
	hc := newFakeHC(t, askingTerm())
	in := hc.inbox()
	id := asks(t, in, store.Decision{Question: "Which?", About: "https://example.com/1", Options: []string{"A", "B"}})
	clear(hc.terms)
	it := decisionCard(t, in)
	if it.button("", ActJump) != nil || it.Asks[0].Subject.URL != "https://example.com/1" || it.Agent.Integration != "herdr" {
		t.Errorf("card %+v", it)
	}
	press := Press{ItemID: it.ID, ActionID: ActReply, Answers: []Answer{{Ask: it.Asks[0].Key, Options: []string{"B"}}}}
	if res := in.Act(t.Context(), press); res.Result != ResultOK {
		t.Fatalf("reply: %+v", res)
	}
	d, err := in.Store.Decision(id, time.Now())
	if err != nil || d.State != store.Answered || d.Answer != "B" || d.SettledBy != store.ByOperator {
		t.Errorf("%+v, %v", d, err)
	}
	if res := in.Act(t.Context(), press); res.Result != ResultStale {
		t.Errorf("a second reply: %+v", res)
	}
	if l, err := in.Items(t.Context()); err != nil || len(l.Items) != 0 {
		t.Errorf("still listed: %+v, %v", l, err)
	}
}

func TestDismissingADecisionWithdrawsIt(t *testing.T) {
	in := newFakeHC(t, askingTerm()).inbox()
	id := asks(t, in, store.Decision{Question: "Which?", About: "x"})
	if res := in.Act(t.Context(), Press{ItemID: decisionCard(t, in).ID, ActionID: ActDismiss}); res.Result != ResultOK {
		t.Fatalf("%+v", res)
	}
	if d, err := in.Store.Decision(id, time.Now()); err != nil || d.State != store.Withdrawn || d.SettledBy != store.ByOperator {
		t.Errorf("%+v, %v", d, err)
	}
}

func TestPressesOnADecisionThatSettleNothing(t *testing.T) {
	in := newFakeHC(t, askingTerm()).inbox()
	asks(t, in, store.Decision{Question: "Which?", About: "x", Options: []string{"A"}})
	it := decisionCard(t, in)
	for name, c := range map[string]struct {
		press Press
		want  string
	}{
		"no answer":     {Press{ItemID: it.ID, ActionID: ActReply}, ResultError},
		"no option":     {Press{ItemID: it.ID, ActionID: ActReply, Answers: []Answer{{Ask: decisionKey, Options: []string{"Z"}}}}, ResultError},
		"another ask":   {Press{ItemID: it.ID, ActionID: ActReply, Answers: []Answer{{Ask: "z", Text: "a"}}}, ResultStale},
		"no such press": {Press{ItemID: it.ID, ActionID: ActExit}, ResultStale},
		"another card":  {Press{ItemID: "0-1:0:decision", ActionID: ActDismiss}, ResultStale},
	} {
		if res := in.Act(t.Context(), c.press); res.Result != c.want {
			t.Errorf("%s: %+v, want %s", name, res, c.want)
		}
	}
	decisionCard(t, in)
}

func TestADecisionThatDoesNotAddUpIsRefused(t *testing.T) {
	in := newFakeHC(t).inbox()
	for name, d := range map[string]store.Decision{
		"no question":             {About: "x"},
		"about nothing":           {Question: "Which?"},
		"recommends no option":    {Question: "Which?", About: "x", Options: []string{"A"}, Recommended: "B"},
		"goes ahead with nothing": {Question: "Which?", About: "x", GoingAhead: true},
		"an option that is empty": {Question: "Which?", About: "x", Options: []string{""}},
	} {
		if _, err := in.Ask(t.Context(), Reporter{}, d, time.Now()); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
}

// An agent that crook does not know can ask too.
func TestAnUnknownAgentsDecision(t *testing.T) {
	in := newFakeHC(t).inbox()
	id, err := in.Ask(t.Context(), Reporter{}, store.Decision{Question: "Which?", About: "x", Asker: store.Asker{Pid: 7, Folder: "/w"}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if it := decisionCard(t, in); it.Agent.Folder != "/w" || it.Agent.Integration != "" {
		t.Errorf("%+v", it)
	}
	if err := in.Withdraw(t.Context(), Reporter{}, id, time.Now()); err != nil {
		t.Fatal(err)
	}
	if d, _ := in.Store.Decision(id, time.Now()); d.State != store.Withdrawn || d.SettledBy != store.ByUnknownAgent {
		t.Errorf("%+v", d)
	}
}
