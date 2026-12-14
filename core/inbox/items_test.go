package inbox

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/herdr"
)

const now = int64(1_800_000_000_000)

// twoAsks is an ended label of two asks, each with an id, at turn.
func twoAsks(turn uint64) AskLabel {
	return AskLabel{Version: 1, Writer: "test", Pid: agentPid, Turn: turn, Ended: true, Asks: []LabelAsk{
		{Kind: KindMerge, Text: "Merge it", Subject: "https://github.com/o/r/pull/1", Command: "gh pr merge 1", ID: "m"},
		{Kind: KindQuestion, Text: "Which?", Options: []string{"a", "b"}, ID: "q"},
	}}
}

// writerLabel is twoAsks at turn n, ended or started.
func writerLabel(t *testing.T, n uint64, ended bool) string {
	l := twoAsks(n)
	l.Ended = ended
	return labelJSON(t, l)
}

func id(address string, turn, key string) string { return ItemID(address, agentPid, turn, key) }

func kinds(its []Item) []string {
	out := make([]string, len(its))
	for i, it := range its {
		out[i] = it.Ask.Kind
	}
	return out
}

// TestCardDecision has one case per row of ARCHITECTURE.md's card decision
// table, run through TerminalItems, which `ls` and `act` both decide through.
func TestCardDecision(t *testing.T) {
	const screen = "SCREEN TEXT"
	ended := writerLabel(t, 5, true)
	nothingOwed := labelJSON(t, AskLabel{Version: 1, Writer: "test", Pid: agentPid, Turn: 5, Ended: true, Asks: []LabelAsk{}})
	started := writerLabel(t, 5, false)
	const invalid = `{"version":1,"writer":`
	otherPid := twoAsks(5)
	otherPid.Pid = agentPid + 1

	cases := []struct {
		name  string
		state string
		turn  uint64
		label string
		// kinds are the cards' kinds, and turn the turn key of their ids.
		kinds   []string
		turnKey string
	}{
		{"blocked, any label", StateBlocked, 3, ended, []string{KindBlocked}, "w5"},
		{"blocked, no label", StateBlocked, 0, "", []string{KindBlocked}, "0"},
		{"error, any label", StateError, 3, ended, []string{KindError}, "w5"},
		{"error, no label at turn 0", StateError, 0, "", []string{KindError}, "0"},
		{"done, ended with asks", StateDone, 3, ended, []string{KindMerge, KindQuestion}, "w5"},
		{"idle, ended with asks", StateIdle, 3, ended, []string{KindMerge, KindQuestion}, "w5"},
		{"working, ended with asks", StateWorking, 3, ended, []string{KindMerge, KindQuestion}, "w5"},
		{"done, ended, no asks", StateDone, 3, nothingOwed, nil, ""},
		{"working, ended, no asks", StateWorking, 3, nothingOwed, nil, ""},
		{"done, started", StateDone, 3, started, []string{KindStopped}, "w5"},
		{"idle, invalid", StateIdle, 3, invalid, []string{KindStopped}, "3"},
		{"done, missing, above turn 0", StateDone, 3, "", []string{KindStopped}, "3"},
		{"idle, missing, at turn 0", StateIdle, 0, "", nil, ""},
		{"done, another pid's label, above turn 0", StateDone, 3, labelJSON(t, otherPid), []string{KindStopped}, "3"},
		{"idle, another pid's label, at turn 0", StateIdle, 0, labelJSON(t, otherPid), nil, ""},
		{"working, started", StateWorking, 3, started, nil, ""},
		{"working, missing", StateWorking, 3, "", nil, ""},
		{"working, invalid", StateWorking, 3, invalid, nil, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			labels := map[string]string{}
			if c.label != "" {
				labels[AskLabelKey] = c.label
			}
			term := agent("t1", c.state, c.turn, labels)
			term.Status.Msg = "the status message"
			f := newFakeHC(term)
			f.screens["t1"] = screen
			got := f.inbox().TerminalItems(t.Context(), term)
			if len(got) != len(c.kinds) || (len(got) > 0 && !reflect.DeepEqual(kinds(got), c.kinds)) {
				t.Fatalf("kinds = %v, want %v", kinds(got), c.kinds)
			}
			for _, it := range got {
				if !strings.HasPrefix(it.ID, id("t1", c.turnKey, "")) {
					t.Errorf("id %s, want turn %s", it.ID, c.turnKey)
				}
				if strings.Contains(it.Ask.Text, screen) {
					t.Errorf("%s shows the screen: %q", it.ID, it.Ask.Text)
				}
			}
			for _, call := range f.calls {
				if call[0] == "read" && c.state != StateBlocked {
					t.Errorf("read the screen of a %s agent", c.state)
				}
			}
		})
	}
}

func TestNotAnAgent(t *testing.T) {
	plain := herdr.Terminal{Address: "t1", Turn: 3, Labels: map[string]string{}}
	noApp := herdr.Terminal{Address: "t2", Turn: 3, Status: &herdr.Status{State: StateIdle}}
	if got := items(t, newFakeHC(plain, noApp), now); len(got) != 0 {
		t.Errorf("ids = %v, want none", ids(got))
	}
}

func TestStatusCards(t *testing.T) {
	t.Run("blocked shows the status message, or what it needs", func(t *testing.T) {
		withMsg := agent("t1", StateBlocked, 3, nil)
		withMsg.Status.App, withMsg.Status.Msg = "pi", "Pick one\n1. yes\n2. no"
		bare := agent("t2", StateBlocked, 3, nil)
		bare.Status.App, bare.Status.Kind = "pi", "permission"
		got := items(t, newFakeHC(withMsg, bare), now)
		if len(got) != 2 || got[0].Ask.Text != "Pick one\n1. yes\n2. no" || got[1].Ask.Text != "Needs you (permission)" {
			t.Fatalf("items = %+v", got)
		}
		if got[0].Source != SourceStatus {
			t.Errorf("source = %q, want %s", got[0].Source, SourceStatus)
		}
	})

	t.Run("error shows the status message, or the default", func(t *testing.T) {
		withMsg := agent("t1", StateError, 3, nil)
		withMsg.Status.Msg = "API Error: overloaded"
		got := items(t, newFakeHC(withMsg, agent("t2", StateError, 3, nil)), now)
		if len(got) != 2 || got[0].Ask.Text != "API Error: overloaded" || got[1].Ask.Text != "The agent reported an error" {
			t.Fatalf("items = %+v", got)
		}
	})

	t.Run("the fallback card says the label's validation error", func(t *testing.T) {
		got := items(t, newFakeHC(
			agent("t1", StateDone, 3, nil),
			agent("t2", StateDone, 3, map[string]string{AskLabelKey: `{"version":1,"writer":"w","pid":100,"turn":3,"asks":[]}`}),
		), now)
		if len(got) != 2 {
			t.Fatalf("items = %+v", got)
		}
		if got[0].Ask.Text != "The agent stopped without declaring its next steps." {
			t.Errorf("missing label: text = %q", got[0].Ask.Text)
		}
		if !strings.HasPrefix(got[1].Ask.Text, got[0].Ask.Text) || !strings.Contains(got[1].Ask.Text, "ended is missing") {
			t.Errorf("invalid label: text = %q, want the fallback with the validation error", got[1].Ask.Text)
		}
	})
}

// Every card has Jump and Snooze agent; each source's other buttons follow
// ARCHITECTURE.md's card decision.
func TestButtons(t *testing.T) {
	blocked := agent("t1", StateBlocked, 3, nil)
	blocked.Status.App = "pi"
	f := newFakeHC(
		blocked,
		agent("t2", StateError, 3, nil),
		agent("t3", StateDone, 3, nil),
		agent("t4", StateDone, 3, map[string]string{AskLabelKey: writerLabel(t, 3, true)}),
	)
	want := map[string][]string{
		"t1": {ActJump, ActSnooze, ActSnoozeAgent},
		"t2": {ActJump, ActDismiss, ActSnooze, ActSnoozeAgent},
		"t3": {ActJump, ActDismiss, ActSnooze, ActSnoozeAgent},
		"t4": {ActReply, ActJump, ActDismiss, ActSnooze, ActSnoozeAgent},
	}
	got := items(t, f, now)
	if len(got) != 5 {
		t.Fatalf("ids = %v", ids(got))
	}
	for _, it := range got {
		if a := actionIDs(it.Actions); !reflect.DeepEqual(a, want[it.Agent.Address]) {
			t.Errorf("%s (%s): actions = %v, want %v", it.ID, it.Ask.Kind, a, want[it.Agent.Address])
		}
	}
}

func TestAgentActionsAreTheSameOnEveryItem(t *testing.T) {
	f := newFakeHC(agent("t1", StateIdle, 7, map[string]string{AskLabelKey: labelJSON(t, twoAsks(7))}))
	its := items(t, f, now)
	agentActions := func(it Item) []Action {
		var out []Action
		for _, a := range it.Actions {
			if a.Scope == ScopeAgent {
				out = append(out, a)
			}
		}
		return out
	}
	first := agentActions(its[0])
	if got, want := actionIDs(first), []string{ActJump, ActSnoozeAgent}; !reflect.DeepEqual(got, want) {
		t.Fatalf("agent-scope actions = %v, want %v", got, want)
	}
	for _, it := range its[1:] {
		if !reflect.DeepEqual(agentActions(it), first) {
			t.Errorf("%s agent actions %+v differ from %+v", it.ID, agentActions(it), first)
		}
	}
}

func TestAskCards(t *testing.T) {
	f := newFakeHC(agent("t1", StateDone, 7, map[string]string{AskLabelKey: labelJSON(t, twoAsks(7))}))
	its := items(t, f, now)
	if want := []string{id("t1", "w7", "m"), id("t1", "w7", "q")}; !reflect.DeepEqual(ids(its), want) {
		t.Fatalf("ids = %v, want %v", ids(its), want)
	}
	if !reflect.DeepEqual(its[0].Ask, Ask{Kind: KindMerge, Text: "Merge it", Command: "gh pr merge 1"}) {
		t.Errorf("ask 0 = %+v", its[0].Ask)
	}
	if its[0].Subject == nil || its[0].Subject.URL != "https://github.com/o/r/pull/1" {
		t.Errorf("subject 0 = %+v", its[0].Subject)
	}
	if !reflect.DeepEqual(its[1].Ask.Options, []string{"a", "b"}) || its[1].Subject != nil {
		t.Errorf("item 1 = %+v", its[1])
	}
	for _, it := range its {
		if it.Source != SourceLabel {
			t.Errorf("source = %q, want %s", it.Source, SourceLabel)
		}
	}
}

// A card's key comes from what it shows, never where it sits in the label.
func TestCardKeys(t *testing.T) {
	cardsOf := func(t *testing.T, asks ...LabelAsk) []Item {
		t.Helper()
		l := AskLabel{Version: 1, Writer: "test", Pid: agentPid, Turn: 7, Ended: true, Asks: asks}
		return items(t, newFakeHC(agent("t1", StateDone, 7, map[string]string{AskLabelKey: labelJSON(t, l)})), now)
	}
	a := LabelAsk{Kind: KindCheck, Text: "Try it", Subject: "https://x.y/1"}
	b := LabelAsk{Kind: KindQuestion, Text: "Which?"}

	t.Run("reordered asks keep their ids", func(t *testing.T) {
		ab, ba := cardsOf(t, a, b), cardsOf(t, b, a)
		if ab[0].ID != ba[1].ID || ab[1].ID != ba[0].ID || ab[0].ID == ab[1].ID {
			t.Errorf("ids %v and %v", ids(ab), ids(ba))
		}
	})

	t.Run("an ask with an id keeps it when its text changes", func(t *testing.T) {
		withID := a
		withID.ID = "try"
		changed := withID
		changed.Text = "Try it again"
		before, after := cardsOf(t, withID), cardsOf(t, changed)
		if before[0].ID != id("t1", "w7", "try") || after[0].ID != before[0].ID {
			t.Errorf("ids %v then %v", ids(before), ids(after))
		}
		other := a
		other.Text = "Try it again"
		if cardsOf(t, a)[0].ID == cardsOf(t, other)[0].ID {
			t.Error("an ask without an id kept its id through a change of text")
		}
	})

	t.Run("an ask reusing an earlier ask's id gets a card of its own", func(t *testing.T) {
		first, second := a, b
		first.ID, second.ID = "x", "x"
		got := cardsOf(t, first, second)
		if len(got) != 2 || got[0].ID != id("t1", "w7", "x") || got[1].ID == got[0].ID || got[1].Ask.Text != "Which?" {
			t.Errorf("items = %+v, want both asks, the second keyed on its content", got)
		}
	})

	t.Run("identical asks are one card", func(t *testing.T) {
		if got := cardsOf(t, a, b, a); len(got) != 2 {
			t.Errorf("ids = %v, want two", ids(got))
		}
		x, y := b, b
		x.ID, y.ID = "x", "y"
		for _, pair := range [][2]LabelAsk{{x, x}, {x, y}} {
			if got := cardsOf(t, pair[0], pair[1]); len(got) != 1 || got[0].ID != id("t1", "w7", "x") {
				t.Errorf("ids %q, %q: ids = %v, want one keyed on x", pair[0].ID, pair[1].ID, ids(got))
			}
		}
	})

	t.Run("card ids carry the foreground pid", func(t *testing.T) {
		if got := cardsOf(t, b)[0].ID; !strings.HasPrefix(got, "t1:100:w7:") {
			t.Errorf("id = %s", got)
		}
	})
}

// On one turn, a status card of another kind is another card: dismissing the
// first leaves the second shown.
func TestStatusCardKinds(t *testing.T) {
	f := newFakeHC(agent("t1", StateDone, 4, nil))
	stopped := items(t, f, now)
	if len(stopped) != 1 || stopped[0].Ask.Kind != KindStopped {
		t.Fatalf("items = %+v", stopped)
	}
	if res := f.inbox().Act(t.Context(), Press{ItemID: stopped[0].ID, ActionID: ActDismiss}, time.UnixMilli(now)); res.Result != ResultOK {
		t.Fatalf("dismiss = %+v", res)
	}
	if got := items(t, f, now); len(got) != 0 {
		t.Fatalf("after dismissing: ids = %v", ids(got))
	}
	f.terms["t1"].Status.State = StateError
	got := items(t, f, now)
	if len(got) != 1 || got[0].Ask.Kind != KindError || got[0].ID == stopped[0].ID {
		t.Errorf("error card = %+v, want one shown with another id than %s", got, stopped[0].ID)
	}
}

func TestOneTerminalDoesNotHideTheRest(t *testing.T) {
	f := newFakeHC(agent("t1", StateBlocked, 1, nil), agent("t2", StateIdle, 1, nil), agent("t3", StateBlocked, 1, nil))
	f.listed = []string{"t0"}
	f.fail["t2"] = true
	its, errs, err := f.inbox().Items(t.Context(), now)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(its); got != 2 || its[0].Agent.Address != "t1" || its[1].Agent.Address != "t3" {
		t.Errorf("ids = %v", ids(its))
	}
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "fake failure") {
		t.Errorf("errs = %v, want t2's failure alone", errs)
	}
}

func TestAddedMachinesTerminalsAreLeftToThatMachine(t *testing.T) {
	f := newFakeHC(agent("t1", StateBlocked, 1, nil), agent("cremini/t1m", StateBlocked, 3, nil))
	f.machines = []string{"cremini"}
	if got := items(t, f, now); len(got) != 1 || got[0].Agent.Address != "t1" {
		t.Errorf("ids = %v, want the local terminal's alone", ids(got))
	}
	for _, c := range f.calls {
		if c[0] != "ls" && c[3] == "cremini/t1m" {
			t.Errorf("call %q reads the added machine's terminal", c)
		}
	}
}

func hiddenLabel(t *testing.T, f *fakeHC) Hidden {
	t.Helper()
	var h Hidden
	if err := json.Unmarshal([]byte(f.terms["t1"].Labels[HiddenKey]), &h); err != nil {
		t.Fatalf("%s = %q: %v", HiddenKey, f.terms["t1"].Labels[HiddenKey], err)
	}
	return h
}

func TestHiding(t *testing.T) {
	start := time.UnixMilli(now)
	hour := now + time.Hour.Milliseconds()
	press := func(t *testing.T, f *fakeHC, item, action string, d time.Duration, at time.Time) {
		t.Helper()
		if d == 0 {
			d = DefaultSnooze
		}
		res := f.inbox().Act(t.Context(), Press{ItemID: item, ActionID: action, For: d}, at)
		if res.Result != ResultOK {
			t.Fatalf("act %s %s = %+v", item, action, res)
		}
	}
	atTurn := func(n uint64) map[string]string {
		return map[string]string{AskLabelKey: writerLabel(t, n, true)}
	}

	t.Run("a dismissal hides its card for its turn, and the same ask shows again on the next", func(t *testing.T) {
		f := newFakeHC(agent("t1", StateDone, 7, atTurn(7)))
		press(t, f, id("t1", "w7", "m"), ActDismiss, 0, start)
		if got, want := ids(items(t, f, now)), []string{id("t1", "w7", "q")}; !reflect.DeepEqual(got, want) {
			t.Errorf("ids = %v, want %v", got, want)
		}
		if h := hiddenLabel(t, f); !reflect.DeepEqual(h, Hidden{Pid: agentPid, Dismissed: map[string]string{"m": "w7"}}) {
			t.Errorf("hidden = %+v", h)
		}
		f.terms["t1"].Labels[AskLabelKey] = writerLabel(t, 8, true)
		if got, want := ids(items(t, f, now)), []string{id("t1", "w8", "m"), id("t1", "w8", "q")}; !reflect.DeepEqual(got, want) {
			t.Errorf("next turn: ids = %v, want %v", got, want)
		}
	})

	t.Run("a snooze hides its card across turns until its deadline", func(t *testing.T) {
		f := newFakeHC(agent("t1", StateDone, 7, atTurn(7)))
		press(t, f, id("t1", "w7", "m"), ActSnooze, 15*time.Minute, start)
		until := now + 15*time.Minute.Milliseconds()
		if h := hiddenLabel(t, f); h.Snoozed["m"] != until {
			t.Errorf("hidden = %+v, want m snoozed until %d", h, until)
		}
		f.terms["t1"].Labels[AskLabelKey] = writerLabel(t, 8, true)
		if got, want := ids(items(t, f, until-1)), []string{id("t1", "w8", "q")}; !reflect.DeepEqual(got, want) {
			t.Errorf("next turn, before the deadline: ids = %v, want %v", got, want)
		}
		if got := items(t, f, until); len(got) != 2 {
			t.Errorf("at the deadline: ids = %v, want both", ids(got))
		}
	})

	t.Run("an agent snooze hides every card across turns until its deadline", func(t *testing.T) {
		f := newFakeHC(agent("t1", StateDone, 7, atTurn(7)))
		press(t, f, id("t1", "w7", "q"), ActSnoozeAgent, 0, start)
		if h := hiddenLabel(t, f); h.Agent != hour {
			t.Errorf("hidden = %+v, want the agent snoozed until %d", h, hour)
		}
		f.terms["t1"].Labels[AskLabelKey] = writerLabel(t, 8, true)
		if got := items(t, f, hour-1); len(got) != 0 {
			t.Errorf("before the deadline: ids = %v, want none", ids(got))
		}
		if got := items(t, f, hour); len(got) != 2 {
			t.Errorf("at the deadline: ids = %v, want both", ids(got))
		}
	})

	t.Run("a write drops dismissals from other turns and ended snoozes", func(t *testing.T) {
		f := newFakeHC(agent("t1", StateDone, 8, atTurn(8)))
		f.terms["t1"].Labels[HiddenKey] = `{"pid":100,"dismissed":{"old":"w7","m":"w8"},"snoozed":{"gone":` +
			strconv.FormatInt(now-1, 10) + `,"kept":` + strconv.FormatInt(hour, 10) + `},"agent":` + strconv.FormatInt(now-1, 10) + `}`
		press(t, f, id("t1", "w8", "q"), ActDismiss, 0, start)
		want := Hidden{Pid: agentPid, Dismissed: map[string]string{"m": "w8", "q": "w8"}, Snoozed: map[string]int64{"kept": hour}}
		if h := hiddenLabel(t, f); !reflect.DeepEqual(h, want) {
			t.Errorf("hidden = %+v, want %+v", h, want)
		}
	})

	t.Run("hiding written for another pid hides nothing and is dropped on write", func(t *testing.T) {
		f := newFakeHC(agent("t1", StateDone, 7, atTurn(7)))
		f.terms["t1"].Labels[HiddenKey] = `{"pid":99,"dismissed":{"m":"w7"},"agent":` + strconv.FormatInt(hour, 10) + `}`
		if got := items(t, f, now); len(got) != 2 {
			t.Errorf("ids = %v, want both", ids(got))
		}
		press(t, f, id("t1", "w7", "q"), ActDismiss, 0, start)
		if h := hiddenLabel(t, f); !reflect.DeepEqual(h, Hidden{Pid: agentPid, Dismissed: map[string]string{"q": "w7"}}) {
			t.Errorf("hidden = %+v", h)
		}
	})

	t.Run("a dismissal under one counter does not hide a turn of the other", func(t *testing.T) {
		f := newFakeHC(agent("t1", StateDone, 5, nil))
		stopped := items(t, f, now)[0]
		f.terms["t1"].Labels[HiddenKey] = `{"pid":100,"dismissed":{"` + stopped.key + `":"w5"}}`
		if got := items(t, f, now); len(got) != 1 {
			t.Errorf("ids = %v, want the fallback card", ids(got))
		}
	})

	t.Run("a hidden label that does not parse hides nothing", func(t *testing.T) {
		f := newFakeHC(agent("t1", StateDone, 7, atTurn(7)))
		f.terms["t1"].Labels[HiddenKey] = `{"pid":100,"dismissed":{"m":7}}`
		if got := items(t, f, now); len(got) != 2 {
			t.Errorf("ids = %v, want both", ids(got))
		}
	})

	t.Run("a blocked card has no dismiss", func(t *testing.T) {
		f := newFakeHC(agent("t1", StateBlocked, 7, nil))
		it := items(t, f, now)[0]
		res := f.inbox().Act(t.Context(), Press{ItemID: it.ID, ActionID: ActDismiss}, start)
		if res.Result != ResultStale || len(f.writes()) != 0 {
			t.Errorf("dismiss on blocked = %+v, writes %v", res, f.writes())
		}
	})
}

func TestItemID(t *testing.T) {
	for _, s := range []string{"t1:100:7:m", "cremini/t8:4:22:error-1a2b3c4d", "a:b/t3:0:0:x.y_z-9", "t1:100:w7:0"} {
		addr, pid, turn, key, err := ParseItemID(s)
		if err != nil {
			t.Fatalf("ParseItemID(%q): %v", s, err)
		}
		if back := ItemID(addr, pid, turn, key); back != s {
			t.Errorf("round trip %q -> %q", s, back)
		}
	}
	for _, bad := range []string{"", "t1", "t1:7:0", "t1:100:x:0", ":100:7:0", "t1:100:7:", "t1:100:w:0", "t1:x:7:0", "t1:-1:7:0", "t1:+1:7:0", "t1::7:0"} {
		if _, _, _, _, err := ParseItemID(bad); err == nil {
			t.Errorf("ParseItemID(%q) accepted", bad)
		}
	}
}
