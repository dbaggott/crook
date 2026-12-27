package inbox

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dbaggott/crook/core/integration"
	"github.com/dbaggott/crook/core/process"
	"github.com/dbaggott/crook/core/store"
)

// A stale press writes nothing, except that one on a turn's card leaves the
// card's id in the agent's record: the operator's word on its request, which
// the writer reads.
func TestActStale(t *testing.T) {
	cases := []struct {
		name  string
		press Press
		marks bool
	}{
		{"turn moved on", Press{ItemID: id("t1", "w6", askCardKey), ActionID: ActDismiss}, true},
		{"no such card", Press{ItemID: id("t1", "w7", "zz"), ActionID: ActDismiss}, false},
		{"another agent in the terminal", Press{ItemID: ItemID("101-5000", "w7", askCardKey), ActionID: ActDismiss}, false},
		{"no such action", Press{ItemID: id("t1", "w7", askCardKey), ActionID: "nope"}, true},
		{"an ask's action pressed on the card", Press{ItemID: id("t1", "w7", askCardKey), ActionID: ActMerge}, true},
		{"the card's action pressed on an ask", Press{ItemID: id("t1", "w7", askCardKey), Ask: "m", ActionID: ActDismiss}, true},
		{"no such ask", Press{ItemID: id("t1", "w7", askCardKey), Ask: "gone", ActionID: ActMerge}, true},
		{"merge of an earlier turn", Press{ItemID: id("t1", "w6", askCardKey), Ask: "m", ActionID: ActMerge}, true},
		{"an answer to an ask that is gone", Press{ItemID: id("t1", "w7", askCardKey), ActionID: ActReply, Answers: []Answer{{Ask: "q", Text: "a"}, {Ask: "gone", Text: "b"}}}, true},
		{"a reply to an earlier turn", Press{ItemID: id("t1", "w6", askCardKey), ActionID: ActReply, Answers: []Answer{{Ask: "q", Text: "a"}}}, true},
		{"agent working now", Press{ItemID: id("t2", "7", "stopped-00000000"), ActionID: ActDismiss}, false},
		{"terminal not an agent", Press{ItemID: id("t3", "7", "stopped-00000000"), ActionID: ActDismiss}, false},
		{"terminal gone", Press{ItemID: id("t9", "7", "stopped-00000000"), ActionID: ActDismiss}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeHC(t,
				inTerm("t1", StateDone, 7, reportJSON(t, twoAsks(7))),
				inTerm("t2", StateWorking, 7, ""),
			)
			plain := inTerm("t3", StateIdle, 7, "")
			plain.Status = nil
			f.terms["t3"] = &plain
			res := mergeInbox(f, &fakeMerger{}).Act(t.Context(), c.press)
			if res.Result != ResultStale {
				t.Errorf("result = %+v, want stale", res)
			}
			want := ""
			if c.marks {
				want = c.press.ItemID
			}
			if r, w := f.record("t1").Refused, f.writes(); r != want || len(w) != 0 {
				t.Errorf("stale press left %q and wrote %q, want %q and nothing", r, w, want)
			}
		})
	}
}

func TestActRefusesNavigate(t *testing.T) {
	f := newFakeHC(t, inTerm("t1", StateIdle, 7, ""))
	res := f.inbox().Act(t.Context(), Press{ItemID: items(t, f)[0].ID, ActionID: ActJump})
	if res.Result != ResultError || len(f.writes()) != 0 {
		t.Errorf("jump = %+v, writes %q", res, f.writes())
	}
}

// replyTo presses Reply with answers on a card with asks, and returns the
// result and the text it sent, if any.
func replyTo(t *testing.T, asks []ReportAsk, answers ...Answer) (ActResult, string) {
	t.Helper()
	l := Report{Version: ReportVersion, Writer: "test", Turn: 7, Ended: true, Asks: asks}
	f := newFakeHC(t, inTerm("t1", StateDone, 7, reportJSON(t, l)))
	res := f.inbox().Act(t.Context(), Press{ItemID: id("t1", "w7", askCardKey), ActionID: ActReply, Answers: answers})
	w := f.writes()
	if len(w) == 0 {
		return res, ""
	}
	if text := w[0][len(w[0])-1]; len(w) != 1 || !reflect.DeepEqual(w[0], []string{"send", "--json", "--", "t1", text}) {
		t.Errorf("writes = %q, want one send", w)
	}
	return res, w[0][len(w[0])-1]
}

func TestReply(t *testing.T) {
	a, b, c := ReportAsk{ID: "a", Kind: KindQuestion, Text: "Which colour?\nRed or green"}, ReportAsk{ID: "b", Kind: KindQuestion, Text: "Which size?"}, ReportAsk{ID: "c", Kind: KindCheck, Text: "Try it"}
	colour := ReportAsk{ID: "c", Kind: KindQuestion, Text: "Which?", Options: []string{"Red", "Blue"}}
	const intro = "These are the operator's answers to what you asked. Each one is beneath your own words, which are quoted with \">\"."
	const pr = "https://github.com/o/r/pull/"
	cases := []struct {
		name    string
		asks    []ReportAsk
		answers []Answer
		want    string
	}{
		{"one ask, as typed", []ReportAsk{a}, []Answer{{Ask: "a", Text: " go\nahead "}}, " go\nahead "},
		{"several, in the card's order, without the one that has no answer", []ReportAsk{a, b, c}, []Answer{{Ask: "c", Text: "Works"}, {Ask: "b", Text: " "}, {Ask: "a", Text: "Red,\nplease"}},
			intro + "\n\nYou asked:\n> Which colour?\n> Red or green\n\nThe operator's answer:\nRed,\nplease" +
				"\n\nYou asked:\n> Try it\n\nThe operator's answer:\nWorks"},
		{"several, one answered", []ReportAsk{a, b}, []Answer{{Ask: "b", Text: "Small"}},
			intro + "\n\nYou asked:\n> Which size?\n\nThe operator's answer:\nSmall"},
		{"asks that differ in their subject", []ReportAsk{{ID: "a", Kind: KindCheck, Text: "Try it", Subject: pr + "1"}, {ID: "b", Kind: KindCheck, Text: "Try it", Subject: pr + "2"}}, []Answer{{Ask: "b", Text: "Works"}},
			intro + "\n\nYou asked (check):\n> Try it\n> " + pr + "2\n\nThe operator's answer:\nWorks"},
		{"asks that differ in their kind and command", []ReportAsk{{ID: "a", Kind: KindQuestion, Text: "Try it"}, {ID: "b", Kind: KindCheck, Text: "Try it", Command: "make"}}, []Answer{{Ask: "b", Text: "Works"}},
			intro + "\n\nYou asked (check):\n> Try it\n> make\n\nThe operator's answer:\nWorks"},
		{"a choice, as its label", []ReportAsk{colour}, []Answer{{Ask: "c", Options: []string{"Red"}}}, "Red"},
		{"a choice with control characters", []ReportAsk{{ID: "c", Kind: KindQuestion, Text: "Which?", Options: []string{"Re\x1b[201~d"}}}, []Answer{{Ask: "c", Options: []string{"Re[201~d"}}}, "Re[201~d"},
		{"a text to an ask with choices", []ReportAsk{colour}, []Answer{{Ask: "c", Text: "Teal"}}, "Teal"},
		{"several, one a choice", []ReportAsk{colour, b}, []Answer{{Ask: "c", Options: []string{"Blue"}}, {Ask: "b", Text: "Small"}},
			intro + "\n\nYou asked:\n> Which?\n\nThe operator's answer:\nBlue\n\nYou asked:\n> Which size?\n\nThe operator's answer:\nSmall"},
		{"asks that differ in their choices", []ReportAsk{colour, {ID: "p", Kind: KindQuestion, Text: "Which?", Options: []string{"Cat", "Dog"}}}, []Answer{{Ask: "p", Options: []string{"Cat"}}},
			intro + "\n\nYou asked (question):\n> Which?\n> - Cat\n> - Dog\n\nThe operator's answer:\nCat"},
		{"control characters in an ask", []ReportAsk{{ID: "a", Kind: KindQuestion, Text: "Wh\x1b[201~ich\r?\n\tthis\u009b"}, b}, []Answer{{Ask: "a", Text: "Yes"}},
			intro + "\n\nYou asked:\n> Wh[201~ich?\n> \tthis\n\nThe operator's answer:\nYes"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if res, got := replyTo(t, c.asks, c.answers...); res.Result != ResultOK || got != c.want {
				t.Errorf("reply = %+v, sent\n%q\nwant\n%q", res, got, c.want)
			}
		})
	}
	for name, answers := range map[string][]Answer{
		"none": nil, "a blank one": {{Ask: "a", Text: " \n"}}, "two to one ask": {{Ask: "a", Text: "Red"}, {Ask: "a", Text: "Green"}},
		"an option it has not": {{Ask: "c", Options: []string{"Green"}}}, "two options": {{Ask: "c", Options: []string{"Red", "Blue"}}},
		"an option and a text": {{Ask: "c", Options: []string{"Red"}, Text: "ish"}},
	} {
		if res, got := replyTo(t, []ReportAsk{a, b, colour}, answers...); res.Result != ResultError || got != "" {
			t.Errorf("%s: reply = %+v, sent %q, want an error and nothing", name, res, got)
		}
	}
}

// A Reply to a fallback card is the agent's next prompt: the text alone, to
// the turn the card was made in.
func TestReplyToTheFallbackCard(t *testing.T) {
	const invalid = `{"version":2}`
	cases := []struct {
		name string
		term term
		// next is the terminal stopped again, a turn later.
		next term
	}{
		{"missing", inTerm("t1", StateDone, 7, ""), inTerm("t1", StateDone, 8, "")},
		{"started", inTerm("t1", StateIdle, 7, writerReport(t, 7, false)), inTerm("t1", StateIdle, 7, writerReport(t, 8, false))},
		{"invalid", inTerm("t1", StateIdle, 7, invalid), inTerm("t1", StateIdle, 8, invalid)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeHC(t, c.term)
			it := items(t, f)[0]
			p := Press{ItemID: it.ID, ActionID: ActReply, Answers: []Answer{{Ask: it.Asks[0].Key, Text: "continue"}}}
			want := [][]string{{"send", "--json", "--", "t1", "continue"}}
			if res := f.inbox().Act(t.Context(), p); res.Result != ResultOK || !reflect.DeepEqual(f.writes(), want) {
				t.Errorf("reply = %+v, writes %q, want ok and %q", res, f.writes(), want)
			}
			f = newFakeHC(t, c.next)
			if res := f.inbox().Act(t.Context(), p); res.Result != ResultStale || len(f.writes()) != 0 {
				t.Errorf("a turn later: reply = %+v, writes %q, want stale and none", res, f.writes())
			}
		})
	}
}

// A blocked agent's dialog would take a reply as its answer, so one pressed as
// the agent blocks is stale, sending nothing, and Send, which only Reply uses,
// leaves hc to refuse one that still reaches it.
func TestReplyToABlockedAgent(t *testing.T) {
	f := newFakeHC(t, inTerm("t1", StateDone, 7, reportJSON(t, twoAsks(7))))
	f.terms["t1"].Status.State = StateBlocked
	card := id("t1", "w7", askCardKey)
	res := f.inbox().Act(t.Context(), Press{ItemID: card, ActionID: ActReply, Answers: []Answer{{Ask: "q", Text: "go ahead"}}})
	if res.Result != ResultStale || len(f.writes()) != 0 || f.record("t1").Refused != card {
		t.Errorf("reply = %+v, writes %q, refused %q, want stale, none and the card", res, f.writes(), f.record("t1").Refused)
	}
	if err := f.inbox().Integrations[0].Send(t.Context(), integration.Agent{Address: "t1"}, "go ahead"); err != nil {
		t.Fatal(err)
	}
	if got, want := f.writes(), [][]string{{"send", "--json", "--", "t1", "go ahead"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("writes = %q, want %q", got, want)
	}
}

// Report and screen text is agent-written. Pressing every action of every
// card must pass it to no command, except as the operator's own answer.
func TestAgentTextNeverReachesACommand(t *testing.T) {
	const evil = "$(touch /tmp/pwned); `id` | rm -rf ~ && echo"
	label := reportJSON(t, Report{Version: ReportVersion, Writer: "test", Turn: 7, Ended: true, Asks: []ReportAsk{{
		Kind:    KindMerge,
		Text:    "Merge " + evil,
		Options: []string{evil},
		Subject: "https://github.com/o/r/pull/1?x=" + evil,
		Command: evil,
	}}})
	const reply = "operator's reply"
	var all [][]string
	for _, action := range []string{ActReply, ActDismiss, ActJump} {
		f := newFakeHC(t, inTerm("t1", StateDone, 7, label))
		f.screens["t1"] = evil
		it := items(t, f)[0]
		f.inbox().Act(t.Context(), Press{ItemID: it.ID, ActionID: action, Answers: []Answer{{Ask: it.Asks[0].Key, Text: reply}}})
		all = append(all, f.calls...)
	}
	sent := false
	for _, call := range all {
		for _, arg := range call {
			if strings.Contains(arg, "rm -rf") {
				t.Errorf("agent text reached argv %q", call)
			}
		}
		if call[0] == "send" {
			sent = true
			if call[len(call)-1] != reply {
				t.Errorf("send argv %q, want the operator's text last", call)
			}
		}
		for _, arg := range call {
			if arg == "--if" {
				t.Errorf("argv %q carries --if", call)
			}
		}
	}
	if !sent {
		t.Error("reply sent nothing")
	}
}

// Close ends and removes the terminal of a card that offers it, and is stale
// on every other card.
func TestClose(t *testing.T) {
	limited := reportJSON(t, Report{Version: ReportVersion, Writer: "test", Turn: 7, Ended: true, Asks: []ReportAsk{{Kind: KindLimited, Text: "limit"}}})
	offers := []struct {
		name string
		term func() term
	}{
		{"a done ask", func() term { return inTerm("t1", StateDone, 7, doneReport(t, 7)) }},
		{"a done ask of an idle agent", func() term { return inTerm("t1", StateIdle, 7, doneReport(t, 7)) }},
		{"the fallback card", func() term { return inTerm("t1", StateDone, 7, "") }},
	}
	for _, c := range offers {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeHC(t, c.term())
			it := items(t, f)[0]
			res := f.inbox().Act(t.Context(), Press{ItemID: it.ID, ActionID: ActClose})
			want := [][]string{{"kill", "--json", "--", "t1"}, {"rm", "--json", "--", "t1"}}
			if res.Result != ResultOK || !reflect.DeepEqual(f.writes(), want) {
				t.Errorf("close = %+v, writes %q, want ok and %q", res, f.writes(), want)
			}
			if _, ok := f.terms["t1"]; ok {
				t.Error("the terminal is still there")
			}
		})
	}
	refuses := []struct {
		name string
		term term
	}{
		{"a done ask of a working agent", inTerm("t1", StateWorking, 7, doneReport(t, 7))},
		{"a turn's card without a done ask", inTerm("t1", StateDone, 7, reportJSON(t, twoAsks(7)))},
		{"the error card", inTerm("t1", StateError, 7, "")},
		{"a limited ask", inTerm("t1", StateError, 7, limited)},
		// A turn cut off before its end, or a writer of another version.
		{"the fallback card of a started report", inTerm("t1", StateIdle, 7, writerReport(t, 7, false))},
		{"the fallback card of an invalid report", inTerm("t1", StateIdle, 7, `{"version":2}`)},
	}
	for _, c := range refuses {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeHC(t, c.term)
			it := items(t, f)[0]
			res := f.inbox().Act(t.Context(), Press{ItemID: it.ID, ActionID: ActClose})
			// A refused press on a turn's card is the operator's word on it.
			want := ""
			if strings.HasSuffix(it.ID, ":"+askCardKey) {
				want = it.ID
			}
			if r := f.record("t1").Refused; res.Result != ResultStale || len(f.writes()) != 0 || r != want {
				t.Errorf("close = %+v, writes %q, refused %q, want stale, none and %q", res, f.writes(), r, want)
			}
		})
	}
}

// Exit agent ends the agent, leaves its terminal, and takes its card away: by
// SIGTERM, or, for Codex, by its quit key until it ends.
func TestExit(t *testing.T) {
	codex := inShell(inTerm("t1", StateIdle, 7, doneReport(t, 7)))
	codex.Status.App = "codex"
	press := []string{"keys", "--json", "--", "t1", "ctrl+c"}
	for _, c := range []struct {
		name       string
		term       term
		writes     [][]string
		terminated []int
	}{
		{"a done ask", inShell(inTerm("t1", StateDone, 7, doneReport(t, 7))), nil, []int{agentPid}},
		{"the fallback card", inShell(inTerm("t1", StateDone, 7, "")), nil, []int{agentPid}},
		{"Codex", codex, [][]string{press, press}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeHC(t, c.term)
			f.quitAfter = 2
			res := f.inbox().Act(t.Context(), Press{ItemID: items(t, f)[0].ID, ActionID: ActExit})
			if res.Result != ResultOK || !reflect.DeepEqual(f.writes(), c.writes) || !reflect.DeepEqual(f.terminated, c.terminated) {
				t.Errorf("exit = %+v, writes %q, SIGTERM to %v, want ok, %q and %v", res, f.writes(), f.terminated, c.writes, c.terminated)
			}
			if term := f.terms["t1"]; term == nil || term.Pid() != shellPid {
				t.Errorf("the terminal is %+v, want it left to its shell", term)
			}
			if its := items(t, f); len(its) != 0 {
				t.Errorf("cards after the exit: %v", ids(its))
			}
		})
	}
}

// An agent that its terminal was started with has no Exit agent, since the
// terminal would finish with it.
func TestExitNeedsAShell(t *testing.T) {
	own := inTerm("t1", StateDone, 7, "")
	own.Program = agentPid
	f := newFakeHC(t, own)
	res := f.inbox().Act(t.Context(), Press{ItemID: items(t, f)[0].ID, ActionID: ActExit})
	if res.Result != ResultStale || f.terminated != nil {
		t.Errorf("exit = %+v, SIGTERM to %v, want stale and none", res, f.terminated)
	}
}

// An agent in no integration that is done has Exit agent, but no Close
// terminal, where its shell stays and SIGTERM leaves the terminal in order.
func TestExitOutside(t *testing.T) {
	const pid = 300
	done := store.Record{Report: doneReport(t, 7), Turn: store.Stopped, Reports: 1, Harness: "claude-code"}
	with := func(change func(*store.Record)) store.Record { r := done; change(&r); return r }
	for _, c := range []struct {
		name   string
		record store.Record
		fault  func(*fakeHC)
		offers bool
	}{
		{"a done ask", done, nil, true},
		{"it is its terminal's own program", done, func(f *fakeHC) { f.ownTerminal[pid] = true }, false},
		{"Codex, which SIGTERM ends with its terminal unusable", with(func(r *store.Record) { r.Harness = "codex" }), nil, false},
		{"Antigravity CLI", with(func(r *store.Record) { r.Harness = "antigravity" }), nil, true},
		{"OpenCode, whose server runs the operator's commands", with(func(r *store.Record) { r.Harness = "opencode" }), nil, false},
		{"a harness crook does not know", with(func(r *store.Record) { r.Harness = "other" }), nil, false},
		{"it works", with(func(r *store.Record) { r.Turn = store.Running }), nil, false},
		{"it failed", with(func(r *store.Record) { r.Turn = store.Failed }), nil, false},
		{"it asks something", with(func(r *store.Record) { r.Report = reportJSON(t, twoAsks(7)) }), nil, false},
		{"it was last seen in Herdr", with(func(r *store.Record) { r.Integration = "herdr" }), nil, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeHC(t)
			f.aloneAt(pid, c.record)
			if c.fault != nil {
				c.fault(f)
			}
			its := items(t, f)
			if len(its) == 0 {
				if c.offers {
					t.Fatal("no card")
				}
				return
			}
			if its[0].button("", ActClose) != nil || (its[0].button("", ActExit) != nil) != c.offers {
				t.Fatalf("actions %+v, want Exit agent: %v, and no Close terminal", its[0].Actions, c.offers)
			}
			res := f.inbox().Act(t.Context(), Press{ItemID: its[0].ID, ActionID: ActExit})
			if !c.offers {
				if res.Result != ResultStale || f.terminated != nil {
					t.Errorf("exit = %+v, SIGTERM to %v, want stale and none", res, f.terminated)
				}
				return
			}
			if res.Result != ResultOK || !slices.Equal(f.terminated, []int{pid}) || len(items(t, f)) != 0 {
				t.Errorf("exit = %+v, SIGTERM to %v, %d cards, want ok, %d and none", res, f.terminated, len(items(t, f)), pid)
			}
		})
	}
	// One session of a process that runs several.
	f := newFakeHC(t)
	f.running[pid] = true
	name := store.Agent{Process: process.Process{Pid: pid, Start: agentStart}, Session: "s1"}
	if err := f.store.Update(name, func(r *store.Record, _ bool) error { *r = done; return nil }); err != nil {
		t.Fatal(err)
	}
	if its := items(t, f); len(its) != 1 || its[0].button("", ActExit) != nil {
		t.Errorf("a session's cards are %+v, want one without Exit agent", its)
	}
}

// Exit agent ends no agent in which something still runs that was started after
// it was done, and says when one did not end.
func TestExitOutsideFails(t *testing.T) {
	const pid = 300
	for _, c := range []struct {
		name, want string
		fault      func(*fakeHC)
		terminated []int
	}{
		{"the operator runs a command in it", "started in it after it was done", func(f *fakeHC) { f.started[pid] = time.Now() }, nil},
		{"what runs in it can't be read", "can't be told", func(f *fakeHC) { f.untold = errors.New("no table") }, nil},
		{"it starts to work while a passing program is waited for", "started to work", func(f *fakeHC) {
			f.started[pid] = time.Now()
			f.afterStarted = func() {
				delete(f.started, pid)
				f.aloneAt(pid, store.Record{Report: doneReport(t, 7), Turn: store.Running, Reports: 2, Harness: "claude-code"})
			}
		}, nil},
		{"it still runs", "still running", func(f *fakeHC) { f.stuck = true }, []int{pid}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newFakeHC(t)
			f.aloneAt(pid, store.Record{Report: doneReport(t, 7), Turn: store.Stopped, Reports: 1, Harness: "claude-code"})
			c.fault(f)
			res := f.inbox().Act(t.Context(), Press{ItemID: items(t, f)[0].ID, ActionID: ActExit})
			if res.Result != ResultError || !strings.Contains(res.Message, c.want) || !slices.Equal(f.terminated, c.terminated) {
				t.Errorf("exit = %+v, SIGTERM to %v, want an error with %q and %v", res, f.terminated, c.want, c.terminated)
			}
		})
	}
}

// Exit agent is an error that says why when the agent is not gone.
func TestExitFails(t *testing.T) {
	for _, c := range []struct {
		name, app, want string
		fault           func(*fakeHC)
	}{
		{"it still runs", "claude-code", "still running", func(f *fakeHC) { f.stuck = true }},
		{"Herdr still reports it", "claude-code", "the agent ended, but", func(f *fakeHC) { f.staleStatus = true }},
		{"it starts to work between two presses", "codex", "started to work", func(f *fakeHC) { f.worksAfter = true }},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			term := inShell(inTerm("t1", StateDone, 7, ""))
			term.Status.App = c.app
			f := newFakeHC(t, term)
			c.fault(f)
			res := f.inbox().Act(t.Context(), Press{ItemID: items(t, f)[0].ID, ActionID: ActExit})
			if res.Result != ResultError || !strings.Contains(res.Message, c.want) {
				t.Errorf("exit = %+v, want an error with %q", res, c.want)
			}
			if c.app == "codex" && len(f.writes()) != 1 {
				t.Errorf("writes %q, want one press", f.writes())
			}
		})
	}
}

// Close removes the terminal only once it has finished, and says what is left
// when that fails.
func TestCloseWaitsForTheTerminal(t *testing.T) {
	f := newFakeHC(t, inTerm("t1", StateDone, 7, ""))
	it := items(t, f)[0]
	f.slowKill = 2
	res := f.inbox().Act(t.Context(), Press{ItemID: it.ID, ActionID: ActClose})
	if res.Result != ResultOK {
		t.Fatalf("close = %+v", res)
	}
	if _, ok := f.terms["t1"]; ok {
		t.Error("the terminal is still there")
	}

	f = newFakeHC(t, inTerm("t1", StateDone, 7, ""))
	f.failRemove = true
	res = f.inbox().Act(t.Context(), Press{ItemID: items(t, f)[0].ID, ActionID: ActClose})
	if res.Result != ResultError || !strings.Contains(res.Message, "the agent was ended") {
		t.Errorf("close = %+v, want an error saying the agent was ended", res)
	}

	f = newFakeHC(t, inTerm("t1", StateDone, 7, ""))
	f.failAfterKill = true
	res = f.inbox().Act(t.Context(), Press{ItemID: items(t, f)[0].ID, ActionID: ActClose})
	if res.Result != ResultError || !strings.Contains(res.Message, "could not be read") || !strings.Contains(res.Message, "fake failure") {
		t.Errorf("close = %+v, want hc's own error", res)
	}
}
