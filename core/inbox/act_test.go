package inbox

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestActStale(t *testing.T) {
	start := time.UnixMilli(now)
	cases := []struct{ name, item, action string }{
		{"turn moved on", id("t1", "w6", "m"), ActDismiss},
		{"no such key", id("t1", "w7", "zz"), ActDismiss},
		{"another agent in the terminal", ItemID("t1", agentPid+1, "w7", "m"), ActDismiss},
		{"no such action", id("t1", "w7", "m"), "merge"},
		{"agent working now", id("t2", "7", "stopped-00000000"), ActDismiss},
		{"terminal not an agent", id("t3", "7", "stopped-00000000"), ActDismiss},
		{"terminal gone", id("t9", "7", "stopped-00000000"), ActDismiss},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeHC(
				agent("t1", StateDone, 7, map[string]string{AskLabelKey: labelJSON(t, twoAsks(7))}),
				agent("t2", StateWorking, 7, nil),
			)
			plain := agent("t3", StateIdle, 7, map[string]string{})
			plain.Status = nil
			f.terms["t3"] = &plain
			res := f.inbox().Act(t.Context(), Press{ItemID: c.item, ActionID: c.action, Text: "hi", For: time.Hour}, start)
			if res.Result != ResultStale {
				t.Errorf("result = %+v, want stale", res)
			}
			if w := f.writes(); len(w) != 0 {
				t.Errorf("stale press wrote %q", w)
			}
		})
	}
}

func TestActRefusesNavigate(t *testing.T) {
	f := newFakeHC(agent("t1", StateIdle, 7, nil))
	res := f.inbox().Act(t.Context(), Press{ItemID: items(t, f, now)[0].ID, ActionID: ActJump}, time.UnixMilli(now))
	if res.Result != ResultError || len(f.writes()) != 0 {
		t.Errorf("jump = %+v, writes %q", res, f.writes())
	}
}

func TestReply(t *testing.T) {
	label := map[string]string{AskLabelKey: labelJSON(t, twoAsks(7))}
	f := newFakeHC(agent("t1", StateDone, 7, label))
	res := f.inbox().Act(t.Context(), Press{ItemID: id("t1", "w7", "q"), ActionID: ActReply, Text: "go ahead"}, time.UnixMilli(now))
	if res.Result != ResultOK {
		t.Fatalf("reply = %+v", res)
	}
	want := [][]string{{"send", "--json", "--", "t1", "go ahead"}}
	if got := f.writes(); !reflect.DeepEqual(got, want) {
		t.Errorf("writes = %q, want %q", got, want)
	}

	empty := newFakeHC(agent("t1", StateDone, 7, label))
	if res := empty.inbox().Act(t.Context(), Press{ItemID: id("t1", "w7", "q"), ActionID: ActReply}, time.UnixMilli(now)); res.Result != ResultError || len(empty.writes()) != 0 {
		t.Errorf("reply with no text = %+v, writes %q", res, empty.writes())
	}
}

// A blocked agent's dialog would take a reply as its answer, so one pressed as
// the agent blocks is stale, and Send, which only Reply uses, leaves hc to
// refuse one that still reaches it.
func TestReplyToABlockedAgent(t *testing.T) {
	f := newFakeHC(agent("t1", StateDone, 7, map[string]string{AskLabelKey: labelJSON(t, twoAsks(7))}))
	f.terms["t1"].Status.State = StateBlocked
	res := f.inbox().Act(t.Context(), Press{ItemID: id("t1", "w7", "q"), ActionID: ActReply, Text: "go ahead"}, time.UnixMilli(now))
	if res.Result != ResultStale || len(f.writes()) != 0 {
		t.Errorf("reply = %+v, writes %q, want stale and none", res, f.writes())
	}
	if err := f.inbox().Herdr.Send(t.Context(), "t1", "go ahead"); err != nil {
		t.Fatal(err)
	}
	if got, want := f.writes(), [][]string{{"send", "--json", "--", "t1", "go ahead"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("writes = %q, want %q", got, want)
	}
}

// Label and screen text is agent-written. Pressing every action of every
// item must pass it to no command, except as Reply's own text argument.
func TestAgentTextNeverReachesACommand(t *testing.T) {
	const evil = "$(touch /tmp/pwned); `id` | rm -rf ~ && echo"
	label := labelJSON(t, AskLabel{Version: 1, Writer: "test", Pid: agentPid, Turn: 7, Ended: true, Asks: []LabelAsk{{
		Kind:    KindMerge,
		Text:    "Merge " + evil,
		Options: []string{evil},
		Subject: "https://github.com/o/r/pull/1?x=" + evil,
		Command: evil,
	}}})
	const reply = "operator's reply"
	var all [][]string
	for _, action := range []string{ActReply, ActDismiss, ActSnooze, ActSnoozeAgent, ActJump} {
		f := newFakeHC(agent("t1", StateDone, 7, map[string]string{AskLabelKey: label}))
		f.screens["t1"] = evil
		f.inbox().Act(t.Context(), Press{ItemID: items(t, f, now)[0].ID, ActionID: action, Text: reply, For: time.Hour}, time.UnixMilli(now))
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
