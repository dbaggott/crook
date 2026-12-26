package inbox

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

// twoAsks is an ended label of two asks, each with an id, at turn.
func twoAsks(turn uint64) Report {
	return Report{Version: ReportVersion, Writer: "test", Turn: turn, Ended: true, Asks: []ReportAsk{
		{Kind: KindMerge, Text: "Merge it", Subject: "https://github.com/o/r/pull/1", Command: "gh pr merge 1", Head: head1, Method: MethodSquash, ID: "m"},
		{Kind: KindQuestion, Text: "Which?", Options: []string{"a", "b"}, ID: "q"},
	}}
}

// writerReport is twoAsks at turn n, ended or started.
func writerReport(t *testing.T, n uint64, ended bool) string {
	l := twoAsks(n)
	l.Ended = ended
	return reportJSON(t, l)
}

func id(address string, turn, key string) string { return ItemID(nameAt(address), turn, key) }

func kinds(its []Item) []string {
	out := make([]string, len(its))
	for i, it := range its {
		out[i] = it.Asks[0].Kind
	}
	return out
}

func askKinds(it Item) []string {
	out := make([]string, len(it.Asks))
	for i, a := range it.Asks {
		out[i] = a.Kind
	}
	return out
}

// doneReport is an ended label at turn with one done ask, about a merged PR.
func doneReport(t *testing.T, turn uint64) string {
	return reportJSON(t, Report{Version: ReportVersion, Writer: "test", Turn: turn, Ended: true, Asks: []ReportAsk{
		{Kind: KindDone, Text: "The work is complete", Subject: "https://github.com/o/r/pull/1"},
	}})
}

// TestCardDecision has one case per row of ARCHITECTURE.md's card decision
// table, run through AgentItem, which `ls` and `act` both decide through.
func TestCardDecision(t *testing.T) {
	const screen = "SCREEN TEXT"
	ended := writerReport(t, 5, true)
	nothingOwed := reportJSON(t, Report{Version: ReportVersion, Writer: "test", Turn: 5, Ended: true, Asks: []ReportAsk{}})
	started := writerReport(t, 5, false)
	const invalid = `{"version":1,"writer":`
	limited := reportJSON(t, Report{Version: ReportVersion, Writer: "test", Turn: 5, Ended: true, Asks: []ReportAsk{
		{Kind: KindLimited, Text: "You've hit your limit · resets 3pm"},
	}})
	done := reportJSON(t, Report{Version: ReportVersion, Writer: "test", Turn: 5, Ended: true, Asks: []ReportAsk{
		{Kind: KindDone, Text: "The work is complete", Subject: "https://github.com/o/r/pull/1"},
	}})

	cases := []struct {
		name   string
		state  string
		turn   uint64
		report string
		// kinds are the kinds of the card's asks, none without a card, and
		// turnKey the turn key of its id.
		kinds   []string
		turnKey string
	}{
		{"blocked, any report", StateBlocked, 3, ended, []string{KindBlocked}, "w5"},
		{"blocked, no report", StateBlocked, 0, "", []string{KindBlocked}, "0"},
		{"error, any report", StateError, 3, ended, []string{KindError}, "w5"},
		{"error, no report at turn 0", StateError, 0, "", []string{KindError}, "0"},
		{"error, ended with a limited ask", StateError, 3, limited, []string{KindLimited}, "w5"},
		{"done, ended with a done ask", StateDone, 3, done, []string{KindDone}, "w5"},
		{"done, ended with asks", StateDone, 3, ended, []string{KindMerge, KindQuestion}, "w5"},
		{"idle, ended with asks", StateIdle, 3, ended, []string{KindMerge, KindQuestion}, "w5"},
		{"working, ended with asks", StateWorking, 3, ended, []string{KindMerge, KindQuestion}, "w5"},
		{"done, ended, no asks", StateDone, 3, nothingOwed, nil, ""},
		{"working, ended, no asks", StateWorking, 3, nothingOwed, nil, ""},
		{"done, started", StateDone, 3, started, []string{KindStopped}, "w5"},
		{"idle, invalid", StateIdle, 3, invalid, []string{KindStopped}, "3"},
		{"done, missing, above turn 0", StateDone, 3, "", []string{KindStopped}, "3"},
		{"idle, missing, at turn 0", StateIdle, 0, "", nil, ""},
		{"working, started", StateWorking, 3, started, nil, ""},
		{"working, missing", StateWorking, 3, "", nil, ""},
		{"working, invalid", StateWorking, 3, invalid, nil, ""},
	}
	onEach(t, func(t *testing.T, madeUp bool) {
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				one := inTerm("t1", c.state, c.turn, c.report)
				one.Status.Msg = "the status message"
				f := newFakeHC(t, one)
				f.madeUp = madeUp
				f.screens["t1"] = screen
				in := f.inbox()
				a, err := in.find(t.Context(), f.nameOf("t1"))
				if err != nil {
					t.Fatal(err)
				}
				it, ok := in.AgentItem(t.Context(), a)
				if ok != (c.kinds != nil) || (ok && !reflect.DeepEqual(askKinds(it), c.kinds)) {
					t.Fatalf("card %v of kinds %v, want %v", ok, askKinds(it), c.kinds)
				}
				if ok && !strings.HasPrefix(it.ID, id("t1", c.turnKey, "")) {
					t.Errorf("id %s, want turn %s", it.ID, c.turnKey)
				}
				for _, a := range it.Asks {
					if strings.Contains(a.Text, screen) {
						t.Errorf("%s shows the screen: %q", it.ID, a.Text)
					}
				}
				for _, call := range f.calls {
					if call[0] == "read" && c.state != StateBlocked {
						t.Errorf("read the screen of a %s agent", c.state)
					}
				}
			})
		}
	})
}

func TestNotAnAgent(t *testing.T) {
	plain := inTerm("t1", StateIdle, 3, "")
	plain.Status = nil
	noApp := inTerm("t2", StateIdle, 3, "")
	noApp.Status.App = ""
	if got := items(t, newFakeHC(t, plain, noApp)); len(got) != 0 {
		t.Errorf("ids = %v, want none", ids(got))
	}
}

func TestStatusCards(t *testing.T) {
	t.Run("blocked shows the status message, or what it needs", func(t *testing.T) {
		withMsg := inTerm("t1", StateBlocked, 3, "")
		withMsg.Status.App, withMsg.Status.Msg = "pi", "Pick one\n1. yes\n2. no"
		bare := inTerm("t2", StateBlocked, 3, "")
		bare.Status.App, bare.Status.Kind = "pi", "permission"
		got := items(t, newFakeHC(t, withMsg, bare))
		if len(got) != 2 || got[0].Asks[0].Text != "Pick one\n1. yes\n2. no" || got[1].Asks[0].Text != "Needs you (permission)" {
			t.Fatalf("items = %+v", got)
		}
		if got[0].Source != SourceStatus {
			t.Errorf("source = %q, want %s", got[0].Source, SourceStatus)
		}
	})

	t.Run("error shows the status message, or the default", func(t *testing.T) {
		withMsg := inTerm("t1", StateError, 3, "")
		withMsg.Status.Msg = "API Error: overloaded"
		got := items(t, newFakeHC(t, withMsg, inTerm("t2", StateError, 3, "")))
		if len(got) != 2 || got[0].Asks[0].Text != "API Error: overloaded" || got[1].Asks[0].Text != "The agent reported an error" {
			t.Fatalf("items = %+v", got)
		}
	})

	t.Run("the fallback card says what the report's state tells of the agent", func(t *testing.T) {
		got := items(t, newFakeHC(t,
			inTerm("t1", StateDone, 3, ""),
			inTerm("t3", StateDone, 3, writerReport(t, 3, false)),
			inTerm("t4", StateDone, 3, `{"version":8,"writer":"w","time":1766246400000,"turn":3,"asks":[]}`),
		))
		const waiting = "The agent is waiting for a prompt. It hasn't reported any next steps."
		const stopped = "The agent stopped without declaring its next steps."
		want := []string{waiting, stopped, stopped + " Its report is not valid: ended is missing"}
		if len(got) != len(want) {
			t.Fatalf("items = %+v", got)
		}
		for i, name := range []string{"missing", "started", "invalid"} {
			if got[i].Asks[0].Text != want[i] {
				t.Errorf("%s report: text = %q, want %q", name, got[i].Asks[0].Text, want[i])
			}
		}
	})

	// A newer report has fields an older crook does not know, and an older one
	// may lack this one's: either way the card says which side to update.
	t.Run("the fallback card says which side to update for a report of another version", func(t *testing.T) {
		older := `{"version":7,"writer":"crook","time":1,"pid":100,"turn":3,"ended":true,"asks":[]}`
		newer := `{"version":9,"writer":"crook","time":1,"turn":3,"ended":true,"asks":[],"since":2}`
		got := items(t, newFakeHC(t,
			inTerm("t1", StateDone, 3, older),
			inTerm("t2", StateDone, 3, newer),
		))
		const stopped = "The agent stopped without declaring its next steps. "
		for i, want := range []string{
			stopped + "Its hooks (crook) write an older version of the crook contract than this crook reads: update them.",
			stopped + "Its hooks (crook) write a newer version of the crook contract than this crook reads: update crook on this machine with crook self-upgrade.",
		} {
			if got[i].Asks[0].Text != want {
				t.Errorf("%s: text = %q, want %q", got[i].Agent.Address, got[i].Asks[0].Text, want)
			}
		}
	})
}

// Each card carries what the host reported of its agent, and what the core
// made of its report, the report as written even when it is refused.
func TestReport(t *testing.T) {
	refused := `{"version":8,"writer":"w","time":1766246400000,"turn":3,"asks":[]}`
	failed := inTerm("t1", StateError, 4, "")
	failed.Status.Msg = "API Error: overloaded"
	got := items(t, newFakeHC(t,
		failed,
		inTerm("t2", StateDone, 5, refused),
		inTerm("t4", StateDone, 7, writerReport(t, 7, false)),
		inTerm("t5", StateDone, 8, doneReport(t, 8)),
	))
	if len(got) != 4 {
		t.Fatalf("ids = %v", ids(got))
	}
	for i, want := range []struct {
		turn    uint64
		message string
		report  ReportState
	}{
		{4, "API Error: overloaded", ReportState{State: "none"}},
		{5, "", ReportState{Raw: refused, Error: "ended is missing", State: "refused"}},
		{7, "", ReportState{Raw: writerReport(t, 7, false), State: "started"}},
		{8, "", ReportState{Raw: doneReport(t, 8), State: "ended"}},
	} {
		a := got[i].Agent
		if a.Pid != pidAt(a.Address) || a.Turn != want.turn || a.Message != want.message {
			t.Errorf("%s: agent pid %d turn %d message %q, want %d %d %q", a.Address, a.Pid, a.Turn, a.Message, pidAt(a.Address), want.turn, want.message)
		}
		if got[i].Report == nil || *got[i].Report != want.report {
			t.Errorf("%s: report = %+v, want %+v", a.Address, got[i].Report, want.report)
		}
	}
}

// Each card's buttons, and those of its asks, follow ARCHITECTURE.md's card
// decision.
func TestButtons(t *testing.T) { onEach(t, testButtons) }

func testButtons(t *testing.T, madeUp bool) {
	blocked := inTerm("t1", StateBlocked, 3, "")
	blocked.Status.App = "pi"
	f := newFakeHC(t,
		blocked,
		inTerm("t2", StateError, 3, ""),
		inTerm("t3", StateDone, 3, ""),
		inTerm("t4", StateDone, 3, writerReport(t, 3, true)),
		inTerm("t5", StateIdle, 3, doneReport(t, 3)),
		inTerm("t6", StateWorking, 3, doneReport(t, 3)),
		inTerm("t7", StateError, 3, reportJSON(t, Report{Version: ReportVersion, Writer: "test", Turn: 3, Ended: true, Asks: []ReportAsk{{Kind: KindLimited, Text: "limit"}}})),
		inTerm("t8", StateDone, 3, writerReport(t, 3, false)),
		inTerm("t9", StateIdle, 3, `{"version":2}`),
		inShell(inTerm("ta", StateDone, 3, doneReport(t, 3))),
	)
	f.madeUp = madeUp
	its := listed(t, mergeInbox(f, &fakeMerger{}))
	if len(its) != 10 {
		t.Fatalf("ids = %v", ids(its))
	}
	for i, want := range []struct {
		card []string
		asks [][]string
	}{
		{[]string{ActJump}, [][]string{{}}},
		{[]string{ActJump, ActDismiss}, [][]string{{}}},
		{[]string{ActReply, ActJump, ActDismiss, ActClose}, [][]string{{}}},
		{[]string{ActReply, ActJump, ActDismiss}, [][]string{{ActMerge}, {}}},
		{[]string{ActReply, ActJump, ActDismiss, ActClose}, [][]string{{}}},
		// Working on background work it started: closing would end it.
		{[]string{ActReply, ActJump, ActDismiss}, [][]string{{}}},
		{[]string{ActReply, ActJump, ActDismiss}, [][]string{{}}},
		// The fallback card of a started label, and of an invalid one.
		{[]string{ActReply, ActJump, ActDismiss}, [][]string{{}}},
		{[]string{ActReply, ActJump, ActDismiss}, [][]string{{}}},
		// Started from a shell, which Exit agent leaves.
		{[]string{ActReply, ActJump, ActDismiss, ActExit, ActClose}, [][]string{{}}},
	} {
		it := its[i]
		if madeUp {
			want.card = slices.DeleteFunc(want.card, func(a string) bool { return a == ActJump || a == ActExit || a == ActClose })
		}
		var asks [][]string
		for _, a := range it.Asks {
			asks = append(asks, actionIDs(a.Actions))
		}
		if got := actionIDs(it.Actions); !reflect.DeepEqual(got, want.card) || !reflect.DeepEqual(asks, want.asks) {
			t.Errorf("%s: actions = %v, asks' %v, want %v and %v", it.ID, got, asks, want.card, want.asks)
		}
	}
}

// A turn that ends with several asks makes one card with all of them, which
// the blocked card takes the place of while the agent is blocked.
func TestAskCard(t *testing.T) {
	f := newFakeHC(t, inTerm("t1", StateDone, 7, reportJSON(t, twoAsks(7))))
	its := items(t, f)
	if want := []string{"100-5000:w7:turn"}; !reflect.DeepEqual(ids(its), want) {
		t.Fatalf("ids = %v, want %v", ids(its), want)
	}
	it := its[0]
	want := []Ask{
		{Key: "m", Kind: KindMerge, Text: "Merge it", Command: "gh pr merge 1", Subject: &Subject{URL: "https://github.com/o/r/pull/1"}, Actions: []Action{}, pin: pin1},
		{Key: "q", Kind: KindQuestion, Text: "Which?", Options: named("a", "b"), Actions: []Action{}},
	}
	if !reflect.DeepEqual(it.Asks, want) || it.Source != SourceReport {
		t.Errorf("source %s, asks = %+v, want %+v", it.Source, it.Asks, want)
	}

	f.terms["t1"].Status.State = StateBlocked
	if got := items(t, f); len(got) != 1 || !reflect.DeepEqual(kinds(got), []string{KindBlocked}) || got[0].ID == it.ID {
		t.Errorf("blocked: items = %+v, want the blocked card alone", got)
	}
	f.terms["t1"].Status.State = StateDone
	if got := ids(items(t, f)); !reflect.DeepEqual(got, []string{it.ID}) {
		t.Errorf("no longer blocked: ids = %v, want %s", got, it.ID)
	}
	f.report("t1", writerReport(t, 8, true))
	if got := ids(items(t, f)); !reflect.DeepEqual(got, []string{"100-5000:w8:turn"}) {
		t.Errorf("next turn: ids = %v", got)
	}
}

func TestAskCommandHasNoControlCharacters(t *testing.T) {
	l := Report{Asks: []ReportAsk{{Kind: KindCheck, Text: "Try it", Command: "make a\x1b[201~\r\n\tmake b\u009b"}}}
	if got, want := askCard(l).asks[0].Command, "make a[201~\n\tmake b"; got != want {
		t.Errorf("command = %q, want %q", got, want)
	}
}

func TestAskTextHasNoControlCharacters(t *testing.T) {
	l := Report{Version: ReportVersion, Writer: "test", Turn: 7, Ended: true, Asks: []ReportAsk{{Kind: KindCheck, Text: "Run `make a\x1b[201~\u009b`\nnow"}}}
	its := items(t, newFakeHC(t, inTerm("t1", StateDone, 7, reportJSON(t, l))))
	if got, want := its[0].Asks[0].Text, "Run `make a[201~`\nnow"; got != want {
		t.Errorf("text = %q, want %q", got, want)
	}
}

// An ask's key comes from what it asks, never where it sits in the label.
func TestAskKeys(t *testing.T) {
	asksOf := func(t *testing.T, asks ...ReportAsk) []string {
		t.Helper()
		l := Report{Version: ReportVersion, Writer: "test", Turn: 7, Ended: true, Asks: asks}
		its := items(t, newFakeHC(t, inTerm("t1", StateDone, 7, reportJSON(t, l))))
		if len(its) != 1 || its[0].ID != id("t1", "w7", askCardKey) {
			t.Fatalf("ids = %v, want the turn's card", ids(its))
		}
		var keys []string
		for _, a := range its[0].Asks {
			keys = append(keys, a.Key)
		}
		return keys
	}
	a := ReportAsk{Kind: KindCheck, Text: "Try it", Subject: "https://x.y/1"}
	b := ReportAsk{Kind: KindQuestion, Text: "Which?"}

	t.Run("reordered asks keep their keys", func(t *testing.T) {
		ab, ba := asksOf(t, a, b), asksOf(t, b, a)
		if ab[0] != ba[1] || ab[1] != ba[0] || ab[0] == ab[1] {
			t.Errorf("keys %v and %v", ab, ba)
		}
	})

	t.Run("an ask with an id keeps it when its text changes", func(t *testing.T) {
		withID := a
		withID.ID = "try"
		changed := withID
		changed.Text = "Try it again"
		if before, after := asksOf(t, withID), asksOf(t, changed); before[0] != "try" || after[0] != "try" {
			t.Errorf("keys %v then %v", before, after)
		}
		other := a
		other.Text = "Try it again"
		if asksOf(t, a)[0] == asksOf(t, other)[0] {
			t.Error("an ask without an id kept its key through a change of text")
		}
	})

	t.Run("an ask reusing an earlier ask's id gets a key of its own", func(t *testing.T) {
		first, second := a, b
		first.ID, second.ID = "x", "x"
		if got := asksOf(t, first, second); len(got) != 2 || got[0] != "x" || got[1] != asksOf(t, b)[0] {
			t.Errorf("keys = %v, want both asks, the second keyed on its content", got)
		}
	})

	t.Run("identical asks are one ask", func(t *testing.T) {
		if got := asksOf(t, a, b, a); len(got) != 2 {
			t.Errorf("keys = %v, want two", got)
		}
		x, y := b, b
		x.ID, y.ID = "x", "y"
		for _, pair := range [][2]ReportAsk{{x, x}, {x, y}} {
			if got := asksOf(t, pair[0], pair[1]); !reflect.DeepEqual(got, []string{"x"}) {
				t.Errorf("ids %q, %q: keys = %v, want x alone", pair[0].ID, pair[1].ID, got)
			}
		}
	})
}

func TestOneTerminalDoesNotHideTheRest(t *testing.T) {
	f := newFakeHC(t, inTerm("t1", StateBlocked, 1, ""), inTerm("t2", StateIdle, 1, ""), inTerm("t3", StateBlocked, 1, ""))
	f.listed = []string{"t0"}
	f.fail["t2"] = true
	l, err := f.inbox().Items(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if its := l.Items; len(its) != 2 || its[0].Agent.Address != "t1" || its[1].Agent.Address != "t3" {
		t.Errorf("ids = %v", ids(its))
	}
	if len(l.Unread) != 1 || l.Unread[0].Address != "t2" || !strings.Contains(l.Unread[0].Error(), "fake failure") || l.Whole() {
		t.Errorf("unread = %v, want t2's failure alone", l.Unread)
	}
}

func TestAddedMachinesTerminalsAreLeftToThatMachine(t *testing.T) {
	f := newFakeHC(t, inTerm("t1", StateBlocked, 1, ""), inTerm("cremini/t1m", StateBlocked, 3, ""))
	f.machines = []string{"cremini"}
	if got := items(t, f); len(got) != 1 || got[0].Agent.Address != "t1" {
		t.Errorf("ids = %v, want the local terminal's alone", ids(got))
	}
	for _, c := range f.calls {
		if c[0] != "ls" && c[3] == "cremini/t1m" {
			t.Errorf("call %q reads the added machine's terminal", c)
		}
	}
}

func TestDismiss(t *testing.T) { onEach(t, testDismiss) }

func testDismiss(t *testing.T, madeUp bool) {
	fake := func(t *testing.T, one term) *fakeHC {
		f := newFakeHC(t, one)
		f.madeUp = madeUp
		return f
	}
	dismiss := func(t *testing.T, f *fakeHC, item string) ActResult {
		t.Helper()
		return f.inbox().Act(t.Context(), Press{ItemID: item, ActionID: ActDismiss})
	}
	asking := func(t *testing.T, turn uint64) *fakeHC {
		return fake(t, inTerm("t1", StateDone, turn, writerReport(t, turn, true)))
	}

	t.Run("a dismissal hides its card for its request, and the next request's shows", func(t *testing.T) {
		f := asking(t, 7)
		it := items(t, f)[0]
		card := id("t1", "w7", askCardKey)
		if res := dismiss(t, f, card); res.Result != ResultOK {
			t.Fatalf("dismiss = %+v", res)
		}
		if got, want := f.record("t1").Dismissed, RequestID(nameAt("t1"), 7)+":"+it.Digest; got != want {
			t.Errorf("dismissed = %q, want the card's request and digest, %q", got, want)
		}
		if got := items(t, f); len(got) != 0 {
			t.Errorf("ids = %v, want none", ids(got))
		}
		// A second Dismiss of a dismissed card, as from a surface that has not
		// read the list since, is no new word from the operator.
		written := len(f.writes())
		if res := dismiss(t, f, card); res.Result != ResultStale || len(f.writes()) != written {
			t.Errorf("dismissing it again = %+v, writes %q, want stale and nothing more", res, f.writes()[written:])
		}
		f.report("t1", writerReport(t, 8, true))
		if got, want := ids(items(t, f)), []string{id("t1", "w8", askCardKey)}; !reflect.DeepEqual(got, want) {
			t.Errorf("next turn: ids = %v, want %v", got, want)
		}
	})

	t.Run("another agent in the terminal, at the same turn, shows its card", func(t *testing.T) {
		f := asking(t, 7)
		dismiss(t, f, id("t1", "w7", askCardKey))
		f.terms["t1"].Foreground.Pid = agentPid + 1
		f.report("t1", writerReport(t, 7, true))
		if got := items(t, f); len(got) != 1 {
			t.Errorf("ids = %v, want its card", ids(got))
		}
	})

	t.Run("a status card of another kind shows on the same turn", func(t *testing.T) {
		f := fake(t, inTerm("t1", StateDone, 4, ""))
		stopped := items(t, f)[0]
		dismiss(t, f, stopped.ID)
		if got := items(t, f); len(got) != 0 {
			t.Fatalf("after dismissing: ids = %v", ids(got))
		}
		f.terms["t1"].Status.State = StateError
		if got := items(t, f); len(got) != 1 || got[0].Asks[0].Kind != KindError {
			t.Errorf("items = %+v, want the error card", got)
		}
	})

	t.Run("a blocked card has no dismiss", func(t *testing.T) {
		f := fake(t, inTerm("t1", StateBlocked, 7, ""))
		if res := dismiss(t, f, items(t, f)[0].ID); res.Result != ResultStale || len(f.writes()) != 0 {
			t.Errorf("dismiss on blocked = %+v, writes %v", res, f.writes())
		}
	})
}

func TestItemID(t *testing.T) {
	for _, s := range []string{"100-5:7:m", "4-1766246400123456:22:error-1a2b3c4d", "100-0:0:x.y_z-9", "100-5-0199f2d4-aa_b.c:w7:0"} {
		name, turn, key, err := ParseItemID(s)
		if err != nil {
			t.Fatalf("ParseItemID(%q): %v", s, err)
		}
		if back := ItemID(name.String(), turn, key); back != s {
			t.Errorf("round trip %q -> %q", s, back)
		}
	}
	for _, bad := range []string{"", "100-5", "100-5:7", ":7:0", "t1:100:7:0", "100-5:x:0", "100-5:7:", "100-5:w:0", "100:7:0", "-1-5:7:0", "100-5-:7:0", "100-5-a/b:7:0", "../100-5:7:0"} {
		if _, _, _, err := ParseItemID(bad); err == nil {
			t.Errorf("ParseItemID(%q) accepted", bad)
		}
	}
}
