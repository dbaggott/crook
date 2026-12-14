package inbox

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/herdr"
)

const now = int64(1_800_000_000_000)

func twoAsks(turn uint64) AskLabel {
	return AskLabel{Version: 1, Writer: "test", Turn: turn, Asks: []LabelAsk{
		{Kind: KindMerge, Text: "Merge it", Subject: "https://github.com/o/r/pull/1", Command: "gh pr merge 1"},
		{Kind: KindQuestion, Text: "Which?", Options: []string{"a", "b"}},
	}}
}

func TestStatusGates(t *testing.T) {
	plain := herdr.Terminal{Address: "t1", Turn: 3, Labels: map[string]string{}}
	noApp := herdr.Terminal{Address: "t2", Turn: 3, Status: &herdr.Status{State: StateIdle}}
	working := agent("t3", StateWorking, 3, nil)
	blocked := agent("t4", StateBlocked, 3, map[string]string{AskLabelKey: labelJSON(t, twoAsks(3))})
	blocked.Status.Kind, blocked.Status.Msg = "question", "Pick one\n1. yes\n2. no"
	bare := agent("t5", StateBlocked, 3, nil)
	bare.Status.Kind = "permission"
	// A harness with no picker reader, whose blocked screen is never read.
	blocked.Status.App, bare.Status.App = "pi", "pi"

	f := newFakeHC(plain, noApp, working, blocked, bare)
	got := items(t, f, now)
	if want := []string{"t4:3:g", "t5:3:g"}; !reflect.DeepEqual(ids(got), want) {
		t.Fatalf("ids = %v, want %v", ids(got), want)
	}
	if a := got[0].Ask; a.Kind != KindBlocked || a.Text != "Pick one\n1. yes\n2. no" {
		t.Errorf("blocked with a label: ask = %+v, want the generic blocked ask carrying status.msg", a)
	}
	if got[0].Source != "generic" {
		t.Errorf("source = %q, want generic", got[0].Source)
	}
	if a := got[1].Ask; a.Kind != KindBlocked || a.Text != "Needs you (permission)" {
		t.Errorf("blocked without msg: ask = %+v", a)
	}
	for _, c := range f.calls {
		if c[0] == "read" {
			t.Errorf("read a screen for a terminal with no idle item: %q", c)
		}
	}
}

func TestAgentThatHasFinishedNoTurn(t *testing.T) {
	f := newFakeHC(
		agent("t1", StateIdle, 0, nil),
		agent("t2", StateDone, 0, nil),
		agent("t3", StateError, 0, nil),
		agent("t4", StateIdle, 0, map[string]string{AskLabelKey: labelJSON(t, twoAsks(0))}),
		agent("t5", StateIdle, 0, map[string]string{AskLabelKey: `{"version":1,"writer":`}),
	)
	f.screens["t3"] = "Error: could not start\n"
	got := items(t, f, now)
	if want := []string{"t3:0:g", "t4:0:0", "t4:0:1", "t5:0:g"}; !reflect.DeepEqual(ids(got), want) {
		t.Fatalf("ids = %v, want %v: the error agent and the labelled agents get cards, the screen of no other is read", ids(got), want)
	}
	for _, c := range f.calls {
		if c[0] == "read" && c[len(c)-1] != "t3" {
			t.Errorf("read a screen for an agent that has finished no turn: %q", c)
		}
	}
}

func TestDoneAgentWithLabel(t *testing.T) {
	var last []string
	for i := 1; i <= 15; i++ {
		last = append(last, fmt.Sprintf("line %d", i))
	}
	last15 := strings.Join(last, "\n")
	screen := strings.Repeat("old\n", 10) + last15 + "\n\n  \n"

	cases := []struct {
		name    string
		label   string
		wantIDs []string
		check   func(t *testing.T, its []Item)
	}{
		{
			name:    "current-turn label of two asks",
			label:   labelJSON(t, twoAsks(7)),
			wantIDs: []string{"t1:7:0", "t1:7:1"},
			check: func(t *testing.T, its []Item) {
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
					if it.Source != "label" {
						t.Errorf("source = %q, want label", it.Source)
					}
				}
			},
		},
		{
			name:  "empty asks list",
			label: labelJSON(t, AskLabel{Version: 1, Writer: "test", Turn: 7, Asks: []LabelAsk{}}),
		},
		{
			name:    "previous-turn label",
			label:   labelJSON(t, twoAsks(6)),
			wantIDs: []string{"t1:7:g"},
			check: func(t *testing.T, its []Item) {
				if its[0].Ask.Kind != KindIdle || its[0].Ask.Text != last15 || its[0].Source != "generic" {
					t.Errorf("item = %+v, want the generic idle item with the last 15 lines %q", its[0], last15)
				}
			},
		},
		{
			name:    "unparseable label",
			label:   `{"version":1,"writer":`,
			wantIDs: []string{"t1:7:g"},
			check: func(t *testing.T, its []Item) {
				if its[0].Ask.Kind != KindIdle || !strings.Contains(its[0].Ask.Text, "inbox.ask label could not be read") {
					t.Errorf("ask = %+v, want an idle ask saying the label could not be read", its[0].Ask)
				}
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeHC(agent("t1", StateDone, 7, map[string]string{AskLabelKey: c.label}))
			f.screens["t1"] = screen
			got := items(t, f, now)
			if len(got) != len(c.wantIDs) || (len(got) > 0 && !reflect.DeepEqual(ids(got), c.wantIDs)) {
				t.Fatalf("ids = %v, want %v", ids(got), c.wantIDs)
			}
			if c.check != nil {
				c.check(t, got)
			}
		})
	}
}

func TestErrorAgentGetsTheIdleItem(t *testing.T) {
	f := newFakeHC(agent("t1", StateError, 7, nil))
	f.screens["t1"] = "Error: request failed\n"
	got := items(t, f, now)
	if !reflect.DeepEqual(ids(got), []string{"t1:7:g"}) {
		t.Fatalf("ids = %v, want one generic item", ids(got))
	}
	it := got[0]
	if it.Agent.Status != StateError || it.Ask.Kind != KindIdle || it.Ask.Text != "Error: request failed" {
		t.Errorf("item = %+v, want an idle ask with the screen's last lines and status error", it)
	}
	var actions []string
	for _, a := range it.Actions {
		actions = append(actions, a.ID)
	}
	if want := []string{ActReply, ActJump, ActDismiss, ActSnooze, ActSnoozeAgent}; !reflect.DeepEqual(actions, want) {
		t.Errorf("actions = %v, want %v", actions, want)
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
	if got := ids(its); !reflect.DeepEqual(got, []string{"t1:1:g", "t3:1:g"}) {
		t.Errorf("ids = %v", got)
	}
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "fake failure") {
		t.Errorf("errs = %v, want t2's failure alone", errs)
	}
}

func TestAddedMachinesTerminalsAreLeftToThatMachine(t *testing.T) {
	f := newFakeHC(agent("t1", StateBlocked, 1, nil), agent("cremini/t1m", StateBlocked, 3, nil))
	f.machines = []string{"cremini"}
	if got := ids(items(t, f, now)); !reflect.DeepEqual(got, []string{"t1:1:g"}) {
		t.Errorf("ids = %v, want the local terminal's alone", got)
	}
	for _, c := range f.calls {
		if c[0] != "ls" && c[3] == "cremini/t1m" {
			t.Errorf("call %q reads the added machine's terminal", c)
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
	var gotIDs []string
	for _, a := range first {
		gotIDs = append(gotIDs, a.ID)
	}
	if want := []string{ActJump, ActSnoozeAgent}; !reflect.DeepEqual(gotIDs, want) {
		t.Fatalf("agent-scope actions = %v, want %v", gotIDs, want)
	}
	for _, it := range its[1:] {
		if !reflect.DeepEqual(agentActions(it), first) {
			t.Errorf("%s agent actions %+v differ from %+v", it.ID, agentActions(it), first)
		}
	}
}

func TestDismissAndSnooze(t *testing.T) {
	label := labelJSON(t, twoAsks(7))
	start := time.UnixMilli(now)
	press := func(t *testing.T, f *fakeHC, item, action string, d time.Duration) {
		t.Helper()
		if d == 0 {
			d = DefaultSnooze
		}
		res := f.inbox().Act(t.Context(), Press{ItemID: item, ActionID: action, For: d}, start)
		if res.Result != ResultOK {
			t.Fatalf("act %s %s = %+v", item, action, res)
		}
	}

	t.Run("dismissing position 0 hides only it", func(t *testing.T) {
		f := newFakeHC(agent("t1", StateDone, 7, map[string]string{AskLabelKey: label}))
		press(t, f, "t1:7:0", ActDismiss, 0)
		if got := ids(items(t, f, now)); !reflect.DeepEqual(got, []string{"t1:7:1"}) {
			t.Errorf("ids = %v", got)
		}
		if v := f.terms["t1"].Labels["inbox.dismissed.0"]; v != "7" {
			t.Errorf("inbox.dismissed.0 = %q, want 7", v)
		}
	})

	t.Run("agent snooze hides both until its time", func(t *testing.T) {
		f := newFakeHC(agent("t1", StateDone, 7, map[string]string{AskLabelKey: label}))
		press(t, f, "t1:7:1", ActSnoozeAgent, 0)
		until := now + time.Hour.Milliseconds()
		if v := f.terms["t1"].Labels[SnoozedAgentKey]; v != fmt.Sprintf("7:%d", until) {
			t.Errorf("inbox.snoozed = %q", v)
		}
		if got := items(t, f, until-1); len(got) != 0 {
			t.Errorf("before the time: ids = %v, want none", ids(got))
		}
		if got := ids(items(t, f, until)); !reflect.DeepEqual(got, []string{"t1:7:0", "t1:7:1"}) {
			t.Errorf("at the time: ids = %v", got)
		}
	})

	t.Run("item snooze length from --for", func(t *testing.T) {
		f := newFakeHC(agent("t1", StateDone, 7, map[string]string{AskLabelKey: label}))
		press(t, f, "t1:7:0", ActSnooze, 15*time.Minute)
		if v := f.terms["t1"].Labels["inbox.snoozed.0"]; v != fmt.Sprintf("7:%d", now+15*time.Minute.Milliseconds()) {
			t.Errorf("inbox.snoozed.0 = %q", v)
		}
		if got := ids(items(t, f, now)); !reflect.DeepEqual(got, []string{"t1:7:1"}) {
			t.Errorf("ids = %v", got)
		}
	})

	t.Run("a blocked item has no dismiss", func(t *testing.T) {
		f := newFakeHC(agent("t1", StateBlocked, 7, nil))
		its := items(t, f, now)
		for _, a := range its[0].Actions {
			if a.ID == ActDismiss {
				t.Fatalf("blocked item has dismiss: %+v", its[0].Actions)
			}
		}
		res := f.inbox().Act(t.Context(), Press{ItemID: "t1:7:g", ActionID: ActDismiss}, start)
		if res.Result != ResultStale || len(f.writes()) != 0 {
			t.Errorf("dismiss on blocked = %+v, writes %v", res, f.writes())
		}
	})

	t.Run("a generic item's keys use g", func(t *testing.T) {
		dismissed := newFakeHC(agent("t1", StateIdle, 7, nil))
		press(t, dismissed, "t1:7:g", ActDismiss, 0)
		snoozed := newFakeHC(agent("t1", StateIdle, 7, nil))
		press(t, snoozed, "t1:7:g", ActSnooze, 0)
		want := [][]string{
			{"label", "--json", "--", "t1", "inbox.dismissed.g=7"},
			{"label", "--json", "--", "t1", fmt.Sprintf("inbox.snoozed.g=7:%d", now+time.Hour.Milliseconds())},
		}
		if got := append(dismissed.writes(), snoozed.writes()...); !reflect.DeepEqual(got, want) {
			t.Errorf("writes = %q, want %q", got, want)
		}
	})

	t.Run("values for another turn are ignored", func(t *testing.T) {
		f := newFakeHC(agent("t1", StateDone, 8, map[string]string{
			AskLabelKey:          labelJSON(t, twoAsks(8)),
			"inbox.dismissed.0":  "7",
			"inbox.snoozed.1":    fmt.Sprintf("7:%d", now+time.Hour.Milliseconds()),
			SnoozedAgentKey:      fmt.Sprintf("7:%d", now+time.Hour.Milliseconds()),
			"inbox.dismissed.g":  "8",
			"inbox.snoozed.junk": "x",
		}))
		if got := ids(items(t, f, now)); !reflect.DeepEqual(got, []string{"t1:8:0", "t1:8:1"}) {
			t.Errorf("ids = %v", got)
		}
	})
}

func TestItemID(t *testing.T) {
	for _, id := range []string{"t1:7:0", "cremini/t8:22:g", "a:b/t3:0:12", "t1:w7:0"} {
		addr, turn, pos, err := ParseItemID(id)
		if err != nil {
			t.Fatalf("ParseItemID(%q): %v", id, err)
		}
		if back := ItemID(addr, turn, pos); back != id {
			t.Errorf("round trip %q -> %q", id, back)
		}
	}
	for _, bad := range []string{"", "t1", "t1:7", "t1:x:0", ":7:0", "t1:7:", "t1:w:0", "t1:x7:0", "t1:7w:0"} {
		if _, _, _, err := ParseItemID(bad); err == nil {
			t.Errorf("ParseItemID(%q) accepted", bad)
		}
	}
}

// writerLabel is twoAsks at turn n of a label that counts turns itself.
func writerLabel(t *testing.T, n uint64, ended bool) string {
	l := twoAsks(n)
	l.Ended = &ended
	return labelJSON(t, l)
}

// A harness can go on reporting working after its turn ends, while background
// work it started runs, and Herdr's turn moves only when it stops working. A
// label that counts turns itself carries the turn's end and identity instead.
func TestLabelThatCountsTurns(t *testing.T) {
	start := time.UnixMilli(now)
	hour := now + time.Hour.Milliseconds()

	t.Run("an ended turn gets its cards while the agent still reports working", func(t *testing.T) {
		f := newFakeHC(agent("t1", StateWorking, 3, map[string]string{AskLabelKey: writerLabel(t, 5, true)}))
		got := items(t, f, now)
		if want := []string{"t1:w5:0", "t1:w5:1"}; !reflect.DeepEqual(ids(got), want) {
			t.Fatalf("ids = %v, want %v", ids(got), want)
		}
		for _, it := range got {
			if it.Source != "label" || it.Agent.Status != StateWorking {
				t.Errorf("item = %+v, want source label and status working", it)
			}
		}
	})

	t.Run("a started turn gets no card from the previous turn's label", func(t *testing.T) {
		for _, state := range []string{StateWorking, StateDone} {
			f := newFakeHC(agent("t1", state, 3, map[string]string{AskLabelKey: writerLabel(t, 5, false)}))
			f.screens["t1"] = "screen\n"
			for _, it := range items(t, f, now) {
				if it.Source == "label" {
					t.Errorf("%s: label item %s from a started turn", state, it.ID)
				}
			}
		}
	})

	t.Run("an interrupted turn falls back to Herdr once it stops", func(t *testing.T) {
		f := newFakeHC(agent("t1", StateDone, 4, map[string]string{AskLabelKey: writerLabel(t, 5, false)}))
		f.screens["t1"] = "interrupted\n"
		got := items(t, f, now)
		if want := []string{"t1:4:g"}; !reflect.DeepEqual(ids(got), want) {
			t.Fatalf("ids = %v, want %v", ids(got), want)
		}
		if got[0].Ask.Kind != KindIdle || got[0].Source != "generic" {
			t.Errorf("item = %+v, want the generic idle item", got[0])
		}
	})

	t.Run("a blocked agent gets its blocked card", func(t *testing.T) {
		f := newFakeHC(agent("t1", StateBlocked, 3, map[string]string{AskLabelKey: writerLabel(t, 5, true)}))
		got := items(t, f, now)
		if len(got) != 1 || got[0].Ask.Kind != KindBlocked || got[0].ID != "t1:3:g" {
			t.Fatalf("items = %+v, want the one blocked card at Herdr's turn", got)
		}
	})

	t.Run("an agent in error gets its error card", func(t *testing.T) {
		f := newFakeHC(agent("t1", StateError, 3, map[string]string{AskLabelKey: writerLabel(t, 5, true)}))
		f.screens["t1"] = "API Error\n"
		got := items(t, f, now)
		if len(got) != 1 || got[0].ID != "t1:3:g" || got[0].Ask.Text != "API Error" {
			t.Fatalf("items = %+v, want the one generic card showing the error", got)
		}
	})

	t.Run("two turn ends with no Herdr turn between them are two turns", func(t *testing.T) {
		f := newFakeHC(agent("t1", StateWorking, 3, map[string]string{AskLabelKey: writerLabel(t, 5, true)}))
		res := f.inbox().Act(t.Context(), Press{ItemID: "t1:w5:0", ActionID: ActDismiss}, start)
		if res.Result != ResultOK {
			t.Fatalf("dismiss = %+v", res)
		}
		if v := f.terms["t1"].Labels[DismissedKey("0")]; v != "w5" {
			t.Errorf("%s = %q, want w5", DismissedKey("0"), v)
		}
		if got := ids(items(t, f, now)); !reflect.DeepEqual(got, []string{"t1:w5:1"}) {
			t.Errorf("after dismissing: ids = %v", got)
		}
		f.terms["t1"].Labels[AskLabelKey] = writerLabel(t, 6, true)
		if got, want := ids(items(t, f, now)), []string{"t1:w6:0", "t1:w6:1"}; !reflect.DeepEqual(got, want) {
			t.Errorf("next turn end: ids = %v, want %v", got, want)
		}
	})

	t.Run("a value under one counter does not hide a turn of the other", func(t *testing.T) {
		herdrValues := map[string]string{
			DismissedKey("0"): "5",
			SnoozedKey("1"):   fmt.Sprintf("5:%d", hour),
			SnoozedAgentKey:   fmt.Sprintf("5:%d", hour),
		}
		writerValues := map[string]string{
			DismissedKey("0"): "w5",
			SnoozedKey("1"):   fmt.Sprintf("w5:%d", hour),
			SnoozedAgentKey:   fmt.Sprintf("w5:%d", hour),
		}
		cases := []struct {
			name   string
			term   herdr.Terminal
			values map[string]string
			want   []string
		}{
			{"Herdr's values, a writer's turn", agent("t1", StateWorking, 5, map[string]string{AskLabelKey: writerLabel(t, 5, true)}), herdrValues, []string{"t1:w5:0", "t1:w5:1"}},
			{"a writer's values, Herdr's turn", agent("t1", StateDone, 5, map[string]string{AskLabelKey: labelJSON(t, twoAsks(5))}), writerValues, []string{"t1:5:0", "t1:5:1"}},
			{"a writer's values, its own turn", agent("t1", StateWorking, 5, map[string]string{AskLabelKey: writerLabel(t, 5, true)}), writerValues, []string{}},
		}
		for _, c := range cases {
			for k, v := range c.values {
				c.term.Labels[k] = v
			}
			if got := ids(items(t, newFakeHC(c.term), now)); !reflect.DeepEqual(got, c.want) {
				t.Errorf("%s: ids = %v, want %v", c.name, got, c.want)
			}
		}
	})
}
