package inbox

import (
	"encoding/json"
	"errors"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dbaggott/crook/core/herdr"
	"github.com/dbaggott/crook/core/process"
	"github.com/dbaggott/crook/core/store"
)

// aloneAt is an agent with pid in no integration, whose record is r.
func (f *fakeHC) aloneAt(pid int, r store.Record) store.Agent {
	f.t.Helper()
	f.running[pid] = true
	name := store.Agent{Process: process.Process{Pid: pid, Start: agentStart}}
	if err := f.store.Update(name, func(now *store.Record, _ bool) error { *now = r; return nil }); err != nil {
		f.t.Fatal(err)
	}
	return name
}

// The card of an agent in no integration comes from its record alone, and has
// the buttons that take none.
func TestAgentsInNoIntegration(t *testing.T) {
	const pid = 300
	merge := mergeReport(t, writer, KindMerge, mergePR, head1)
	started := writerReport(t, 7, false)
	for _, c := range []struct {
		name    string
		record  store.Record
		status  string
		kinds   []string
		turnKey string
		buttons []string
		asks    [][]string
	}{
		{"ended with a merge", store.Record{Report: merge, Turn: store.Stopped, Reports: 2}, StateIdle, []string{KindMerge}, "w7", []string{ActDismiss}, [][]string{{ActMerge}}},
		{"ended with a done ask", store.Record{Report: doneReport(t, 7), Turn: store.Stopped, Reports: 2}, StateIdle, []string{KindDone}, "w7", []string{ActDismiss}, [][]string{{}}},
		{"working after an ended turn", store.Record{Report: merge, Turn: store.Running, Reports: 2}, StateWorking, []string{KindMerge}, "w7", []string{ActDismiss}, [][]string{{ActMerge}}},
		{"started and running", store.Record{Report: started, Turn: store.Running, Reports: 1}, "", nil, "", nil, nil},
		{"started, and its turn stopped", store.Record{Report: started, Turn: store.Stopped, Reports: 1}, StateIdle, []string{KindStopped}, "w7", []string{ActDismiss}, [][]string{{}}},
		{"no valid report", store.Record{Report: "{", Turn: store.Stopped, Reports: 4}, StateIdle, []string{KindStopped}, "4", []string{ActDismiss}, [][]string{{}}},
		{"a failed turn", store.Record{Report: started, Turn: store.Failed, Message: "API Error", Reports: 1}, StateError, []string{KindError}, "w7", []string{ActDismiss}, [][]string{{}}},
		{"no report and no turn", store.Record{}, "", nil, "", nil, nil},
		{"two prompts", store.Record{Report: started, Turn: store.Running, Waiting: []store.Waiting{{ID: "p1", Text: "Run make?", Shown: true}, {ID: "p2", Text: "Run it again?", Shown: true}, {ID: "p3", Text: "Just asked"}}},
			StateBlocked, []string{KindBlocked, KindBlocked}, "w7", []string{}, [][]string{{}, {}}},
		{"the same prompt twice", store.Record{Waiting: []store.Waiting{{ID: "p1", Text: "Run make?", Shown: true}, {ID: "p2", Text: "Run make?", Shown: true}}},
			StateBlocked, []string{KindBlocked, KindBlocked}, "0", []string{}, [][]string{{}, {}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeHC(t)
			c.record.Title, c.record.Harness, c.record.Session = "The API", "codex", store.Session{ID: "s", Folder: "/src/api"}
			name := f.aloneAt(pid, c.record)
			its := listed(t, mergeInbox(f, &fakeMerger{}))
			if c.kinds == nil {
				if len(its) != 0 {
					t.Errorf("items = %+v, want none", its)
				}
				return
			}
			if len(its) != 1 {
				t.Fatalf("items = %+v, want one", its)
			}
			it := its[0]
			asks, keys := [][]string{}, map[string]bool{}
			for _, a := range it.Asks {
				asks = append(asks, actionIDs(a.Actions))
				keys[a.Key] = true
			}
			if !slices.Equal(askKinds(it), c.kinds) || !strings.HasPrefix(it.ID, ItemID(name.String(), c.turnKey, "")) || len(keys) != len(it.Asks) {
				t.Errorf("card %s with keys %v of kinds %q, want turn %s and %q", it.ID, keys, askKinds(it), c.turnKey, c.kinds)
			}
			if got := actionIDs(it.Actions); !reflect.DeepEqual(got, c.buttons) || !reflect.DeepEqual(asks, c.asks) {
				t.Errorf("buttons %q and %q, want %q and %q", got, asks, c.buttons, c.asks)
			}
			want := Agent{
				Name: name.String(), Folder: "/src/api", Title: "The API", Harness: "codex",
				Status: c.status, Message: c.record.Message, Pid: pid, Turn: c.record.Reports,
			}
			if it.Agent != want || it.Former != nil {
				t.Errorf("agent %+v, former %+v, want %+v and none", it.Agent, it.Former, want)
			}
		})
	}
}

// Presses on the card of an agent that nothing can tell: a merge that went
// through is a success that says so.
func TestPressesInNoIntegration(t *testing.T) {
	for _, later := range []bool{false, true} {
		f := newFakeHC(t)
		name := f.aloneAt(300, store.Record{Report: mergeReport(t, writer, KindMerge, mergePR, head1), Turn: store.Stopped})
		in := mergeInbox(f, &fakeMerger{res: MergeResult{State: MergeDone, Base: "main"}})
		card := ItemID(name.String(), "w7", askCardKey)
		res := in.Act(t.Context(), Press{ItemID: card, Ask: "m", ActionID: ActMerge, TellLater: later})
		if res.Result != ResultOK || res.Untold != "" || !strings.HasPrefix(res.Message, "Merged into main, and the agent was not told") {
			t.Errorf("merge = %+v, want ok, saying the agent was not told", res)
		}
		if res := in.Act(t.Context(), Press{ItemID: card, ActionID: ActReply, Answers: []Answer{{Ask: "m", Text: "x"}}}); res.Result != ResultStale {
			t.Errorf("reply = %+v, want stale", res)
		}
		if res := in.Act(t.Context(), Press{ItemID: card, ActionID: ActDismiss}); res.Result != ResultOK {
			t.Errorf("dismiss = %+v", res)
		}
		if its := listed(t, f.inbox()); len(its) != 0 || len(f.writes()) != 0 {
			t.Errorf("after it: %q, wrote %q, want none", ids(its), f.writes())
		}
	}
}

// An agent goes from the list, and its record from the store, with its process.
func TestEndedAgentsGo(t *testing.T) {
	f := newFakeHC(t, inTerm("t1", StateDone, 7, writerReport(t, 7, true)))
	in := f.inbox()
	alone := f.aloneAt(300, store.Record{Report: doneReport(t, 1), Turn: store.Stopped})
	if its := listed(t, in); len(its) != 2 || in.Ended(nil) {
		t.Fatalf("ids = %q, ended %v", ids(its), in.Ended(nil))
	}
	f.running[300] = false
	if !in.Ended(nil) {
		t.Error("nothing says that the agent in no integration ended")
	}
	if its := listed(t, in); len(its) != 1 {
		t.Errorf("ids = %q, want t1's", ids(its))
	}
	if _, ok, _ := f.store.Get(alone); ok || in.Ended(nil) {
		t.Error("the record is still there")
	}
	inHerdr := f.nameOf("t1")
	f.terms["t1"].Foreground = nil
	f.down = errors.New("no hc")
	unreadable := []Unreadable{{Integration: "herdr"}}
	if in.Ended(nil) || !in.Ended(unreadable) {
		t.Error("Herdr reports the end of its agents while it can be read, and only then")
	}
	if l, err := in.Items(t.Context()); err != nil || len(l.Items) != 0 {
		t.Errorf("list = %+v, %v, want no card", l, err)
	}
	if _, ok, _ := f.store.Get(inHerdr); ok {
		t.Error("the record of Herdr's agent is still there")
	}
}

// While Herdr can't be read, the records of its agents make their cards, with
// the buttons that take no integration, and the list says why.
func TestUnreadableIntegration(t *testing.T) {
	f := newFakeHC(t,
		inTerm("t1", StateDone, 7, mergeReport(t, writer, KindMerge, mergePR, head1)),
		inTerm("t2", StateDone, 7, ""),
		inTerm("t3", StateDone, 7, doneReport(t, 7)),
	)
	in := mergeInbox(f, &fakeMerger{res: MergeResult{State: MergeDone, Base: "main"}})
	before := listed(t, in)
	if len(before) != 3 {
		t.Fatalf("ids = %q", ids(before))
	}
	if res := in.Act(t.Context(), Press{ItemID: before[2].ID, ActionID: ActDismiss}); res.Result != ResultOK {
		t.Fatalf("dismiss = %+v", res)
	}
	f.down = errors.New("no such file: hc")
	l, err := in.Items(t.Context())
	if err != nil || l.Whole() || !reflect.DeepEqual(l.Unreadable, []Unreadable{{"herdr", "Herdr", "no such file: hc"}}) {
		t.Fatalf("list = %+v, %v, want Herdr named", l, err)
	}
	if !slices.Equal(ids(l.Items), []string{before[0].ID}) {
		t.Fatalf("ids = %q, want the card of the report that is not dismissed", ids(l.Items))
	}
	it := l.Items[0]
	if a := it.Agent; a.Integration != "herdr" || a.Address != "" || a.Harness != "" && a.Harness != "claude-code" {
		t.Errorf("agent = %+v, want it in Herdr with no address", a)
	}
	if got := append(actionIDs(it.Actions), actionIDs(it.Asks[0].Actions)...); !slices.Equal(got, []string{ActDismiss, ActMerge}) {
		t.Errorf("buttons = %q, want Dismiss and Merge", got)
	}
	if !in.MayBe(before[1], l.Unreadable) || in.MayBe(before[1], nil) {
		t.Error("t2 may have its card only while Herdr can't be read")
	}
	// Whether the agent can be told is not known, so it is no success.
	res := in.Act(t.Context(), Press{ItemID: it.ID, Ask: "m", ActionID: ActMerge})
	if res.Result != ResultError || !strings.Contains(res.Message, "could not be told: no such file: hc") {
		t.Errorf("merge = %+v, want an error with why", res)
	}
	// Neither is whether the button is there.
	for _, p := range []Press{{ItemID: before[1].ID, ActionID: ActDismiss}, {ItemID: it.ID, ActionID: ActReply, Answers: []Answer{{Ask: "m", Text: "x"}}}} {
		if res := in.Act(t.Context(), p); res.Result != ResultError || !strings.Contains(res.Message, "no such file: hc") {
			t.Errorf("%s = %+v, want an error with why", p.ActionID, res)
		}
	}
	if res := in.Act(t.Context(), Press{ItemID: it.ID, ActionID: ActDismiss}); res.Result != ResultOK {
		t.Errorf("dismiss = %+v", res)
	}
	f.down = nil
	if its := listed(t, in); !slices.Equal(ids(its), []string{before[1].ID}) {
		t.Errorf("ids = %q once Herdr is back, want t2's", ids(its))
	}
}

// An integration that hangs is one that can't be read, for the list, a press and
// a report alike, in less time than a harness gives a hook.
func TestHangingIntegration(t *testing.T) {
	const hook = 10 * time.Second
	synctest.Test(t, func(t *testing.T) {
		f := newFakeHC(t, inTerm("t1", StateDone, 7, mergeReport(t, writer, KindMerge, mergePR, head1)))
		in := mergeInbox(f, &fakeMerger{res: MergeResult{State: MergeDone, Base: "main"}})
		card := listed(t, in)[0].ID
		f.running[300] = true
		f.hang = true
		timed := func(what string, do func()) {
			t.Helper()
			began := time.Now()
			do()
			if took := time.Since(began); took >= hook {
				t.Errorf("%s took %s, want less than %s", what, took, hook)
			}
		}
		timed("the list", func() {
			l, err := in.Items(t.Context())
			if err != nil || !slices.Equal(ids(l.Items), []string{card}) || !reflect.DeepEqual(l.Unreadable, []Unreadable{{"herdr", "Herdr", "no answer within 3s"}}) {
				t.Errorf("list = %+v, %v, want the record's card, and Herdr named", l, err)
			}
		})
		timed("a merge", func() {
			res := in.Act(t.Context(), Press{ItemID: card, Ask: "m", ActionID: ActMerge})
			if !strings.HasPrefix(res.Message, "Merged into main, but the agent could not be told: no answer") {
				t.Errorf("merge = %+v, want it merged, and the agent not told", res)
			}
		})
		timed("a dismissal", func() {
			if res := in.Act(t.Context(), Press{ItemID: card, ActionID: ActDismiss}); res.Result != ResultOK {
				t.Errorf("dismiss = %+v", res)
			}
		})
		for _, pid := range []int{agentPid, 300} {
			timed("a report", func() {
				r, _ := in.Reporter(t.Context(), pid, "")
				if err := in.Take(t.Context(), r, func(store.Record) (Told, error) { return Told{Report: doneReport(t, 8)}, nil }); err != nil {
					t.Errorf("the report of %d: %v", pid, err)
				}
			})
			if r, _, _ := f.store.Get(store.Agent{Process: process.Process{Pid: pid, Start: agentStart}}); r.Report != doneReport(t, 8) {
				t.Errorf("the record of %d = %+v, want its report", pid, r)
			}
		}
	})
}

// An integration that stops answering between two calls holds nothing up
// either: neither a screen, nor what crook writes there.
func TestIntegrationThatHangsMidway(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeHC(t, inTerm("t1", StateBlocked, 7, ""))
		in := f.inbox()
		f.terms["t1"].Labels["crook"] = label(t, writerReport(t, 7, true), agentPid)
		f.afterGet = func(string) { f.hang = true }
		began := time.Now()
		l, err := in.Items(t.Context())
		if err != nil || len(l.Items) != 1 || !l.Items[0].Unread {
			t.Errorf("list = %+v, %v, want a card whose screen was not read", l, err)
		}
		if took := time.Since(began); took > 10*time.Second {
			t.Errorf("the list took %s", took)
		}
	})
}

// An agent that its integration no longer has is suspended, or behind another
// program, and has no card until it is back.
func TestSuspendedAgentHasNoCard(t *testing.T) {
	f := newFakeHC(t, inTerm("t1", StateDone, 7, writerReport(t, 7, true)))
	card := items(t, f)[0]
	f.running[agentPid] = true
	f.terms["t1"].Foreground.Pid = shellPid
	f.terms["t1"].Status = nil
	if its := items(t, f); len(its) != 0 {
		t.Errorf("ids = %q, want none", ids(its))
	}
	if res := f.inbox().Act(t.Context(), Press{ItemID: card.ID, ActionID: ActDismiss}); res.Result != ResultStale {
		t.Errorf("dismiss = %+v, want stale", res)
	}
	f.terms["t1"].Foreground.Pid = agentPid
	f.terms["t1"].Status = inTerm("t1", StateDone, 7, "").Status
	if its := items(t, f); len(its) != 1 {
		t.Errorf("ids = %q, want its card back", ids(its))
	}
}

// A turn that starts or ends while its agent is read makes no card of the old
// report with the new status, or the other way round.
func TestReportDuringARead(t *testing.T) {
	turn := func(state, report string) func(f *fakeHC) {
		return func(f *fakeHC) { f.terms["t1"].Status.State = state; f.report("t1", report) }
	}
	for _, c := range []struct {
		name, state, report string
		change              func(f *fakeHC)
		// early has the change come before the status is read, and otherwise after.
		early bool
	}{
		{"ends before its status is read", StateWorking, writerReport(t, 7, false), turn(StateDone, reportJSON(t, Report{Version: ReportVersion, Writer: "w", Turn: 7, Ended: true, Asks: []ReportAsk{}})), true},
		{"starts after its status is read", StateDone, reportJSON(t, Report{Version: ReportVersion, Writer: "w", Turn: 7, Ended: true, Asks: []ReportAsk{}}), turn(StateWorking, writerReport(t, 8, false)), false},
	} {
		// t0 is read before t1.
		f := newFakeHC(t, inTerm("t0", StateWorking, 1, ""), inTerm("t1", c.state, 7, c.report))
		at := map[bool]string{true: "t0", false: "t1"}[c.early]
		f.afterGet = func(address string) {
			if address == at {
				f.afterGet = nil
				c.change(f)
			}
		}
		if its := items(t, f); len(its) != 0 {
			t.Errorf("%s: ids = %q, want none", c.name, ids(its))
		}
	}
}

// Where Herdr is not installed it has no agents, unless one was seen in it.
func TestHerdrNotInstalled(t *testing.T) {
	missing := &herdr.Error{Command: "ls", Message: "not found", Err: exec.ErrNotFound}
	f := newFakeHC(t)
	f.aloneAt(300, store.Record{Report: doneReport(t, 1), Turn: store.Stopped})
	f.down = missing
	if l, err := f.inbox().Items(t.Context()); err != nil || !l.Whole() || len(l.Items) != 1 {
		t.Errorf("list = %+v, %v, want a whole one with a card", l, err)
	}
	f.down = nil
	f.terms["t1"] = new(inTerm("t1", StateDone, 7, ""))
	f.terms["t1"].Labels = map[string]string{}
	f.report("t1", writerReport(t, 7, true))
	f.down = missing
	if l, err := f.inbox().Items(t.Context()); err != nil || len(l.Unreadable) != 1 || len(l.Items) != 2 {
		t.Errorf("list = %+v, %v, want Herdr named and both cards", l, err)
	}
}

// The card of a refused report is the same card while Herdr can't be read, so
// its dismissal holds.
func TestRefusedReportWhileUnreadable(t *testing.T) {
	f := newFakeHC(t, inTerm("t1", StateDone, 9, `{"version":1}`), inTerm("t2", StateDone, 4, ""))
	f.report("t2", "")
	in := f.inbox()
	before := listed(t, in)
	if len(before) != 2 || !strings.Contains(before[1].Asks[0].Text, "Its report is not valid") {
		t.Fatalf("items = %+v, want two, that of the empty report saying so", before)
	}
	if res := in.Act(t.Context(), Press{ItemID: before[0].ID, ActionID: ActDismiss}); res.Result != ResultOK {
		t.Fatalf("dismiss = %+v", res)
	}
	f.down = errors.New("no hc")
	if l, err := in.Items(t.Context()); err != nil || !slices.Equal(ids(l.Items), []string{before[1].ID}) {
		t.Errorf("ids = %q, %v, want %s", ids(l.Items), err, before[1].ID)
	}
}

// An agent whose record holds none reports as one with none does.
func TestBrokenRecordIsWrittenAnew(t *testing.T) {
	f := newFakeHC(t, inTerm("t1", StateDone, 7, ""))
	name := f.aloneAt(agentPid, store.Record{Title: "x"})
	if err := os.WriteFile(filepath.Join(f.dir, name.String()+".json"), []byte(`{"rep`), 0o600); err != nil {
		t.Fatal(err)
	}
	in := f.inbox()
	if l, err := in.Items(t.Context()); err != nil || !l.Whole() {
		t.Errorf("list = %+v, %v, want a whole one", l, err)
	}
	r, err := in.Reporter(t.Context(), agentPid, "")
	if err != nil || !r.Integrated() {
		t.Fatalf("reporter = %+v, %v", r, err)
	}
	if err := in.Take(t.Context(), r, func(store.Record) (Told, error) { return Told{Report: writerReport(t, 7, true)}, nil }); err != nil {
		t.Fatal(err)
	}
	if its := listed(t, in); len(its) != 1 || its[0].Source != SourceReport {
		t.Errorf("items = %+v, want what it asks", its)
	}
}

// label is a report as crook 6 kept it, in the label of the agent with pid.
func label(t *testing.T, report string, pid int) string {
	t.Helper()
	var fields map[string]any
	if err := json.Unmarshal([]byte(report), &fields); err != nil {
		t.Fatal(err)
	}
	fields["version"], fields["pid"] = 7, pid
	b, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The five kinds of agent that crook 6 leaves: each has the card it had, under
// its new name with the old one beside it, or stays dismissed, and the old
// labels go.
func TestUpgradeFromLabels(t *testing.T) {
	request := func(address string, turn string) string {
		return address + ":" + strconv.Itoa(pidAt(address)) + ":" + turn
	}
	open := reportJSON(t, Report{Version: ReportVersion, Writer: "w", Turn: 7, Asks: []ReportAsk{}, Open: &Open{Request: 5, Asks: twoAsks(5).Asks}})
	f := newFakeHC(t,
		inTerm("t1", StateDone, 9, ""), inTerm("t2", StateDone, 9, ""), inTerm("t3", StateDone, 9, ""),
		inTerm("t4", StateWorking, 9, ""), inTerm("t5", StateDone, 9, ""), inTerm("t6", StateDone, 9, ""), inTerm("t7", StateDone, 9, ""),
	)
	set := func(address, key, value string) { f.terms[address].Labels[key] = value }
	set("t1", "crook", label(t, writerReport(t, 7, true), pidAt("t1")))
	set("t1", "crook.refused", request("t1", "w7:turn"))
	set("t2", "crook", label(t, reportJSON(t, repeatAt(7, 5)), pidAt("t2")))
	set("t2", "crook.hidden", request("t2", "w5:")+AsksDigest(twoAsks(5).Asks))
	// t3 has none. t4 works on, carrying what it asked. t5's is of an agent
	// that ran there before, t6's can't be read, and t7's card is a status
	// card dismissed.
	set("t4", "crook", label(t, open, pidAt("t4")))
	set("t5", "crook", label(t, writerReport(t, 7, true), 77))
	set("t5", "crook.hidden", "t5:77:w7:x")
	set("t6", "crook", `{"version":6,"writer":"w"}`)
	in := f.inbox()

	was := listed(t, newFakeHC(t, inTerm("t7", StateDone, 9, "")).inbox())[0]
	set("t7", "crook.hidden", was.Former.ID)

	check := func(what string) {
		t.Helper()
		its := listed(t, in)
		want := []Former{
			{ID: request("t1", "w7:turn"), Agent: "t1", Request: request("t1", "w7")},
			{ID: request("t3", "9:"), Agent: "t3"}, {ID: request("t5", "9:"), Agent: "t5"}, {ID: request("t6", "9:"), Agent: "t6"},
		}
		if len(its) != len(want) {
			t.Fatalf("%s: ids = %q", what, ids(its))
		}
		for i, it := range its {
			f := it.Former
			if f == nil || !strings.HasPrefix(f.ID, want[i].ID) || f.Agent != want[i].Agent || f.Request != want[i].Request {
				t.Errorf("%s: card %s was %+v, want %+v", what, it.ID, f, want[i])
				continue
			}
			rest := strings.TrimPrefix(f.ID, request(f.Agent, ""))
			// What crook 6 said of the label it refused is not known.
			if same := it.ID == nameAt(f.Agent)+":"+rest; !same && f.Agent != "t6" || f.Agent == "t6" && (rest != "9:stopped-" || !strings.HasPrefix(it.ID, nameAt("t6")+":"+rest)) {
				t.Errorf("%s: card %s was %s, want the same but for the agent", what, it.ID, f.ID)
			}
		}
	}
	check("the first read")
	for address, term := range f.terms {
		for key := range term.Labels {
			if key != "crook.changed" {
				t.Errorf("%s still has the label %s", address, key)
			}
		}
	}
	check("the second read")
	if got, want := f.record("t1").Refused, id("t1", "w7", askCardKey); got != want {
		t.Errorf("refused = %q, want %q", got, want)
	}

	// The old request lasts as long as the agent repeats it: over the turns
	// of t2, and for t4 through the turn it ran at the upgrade.
	report := func(address string, r Report) *Former {
		t.Helper()
		f.terms[address].Status.State = StateDone
		who, err := in.Reporter(t.Context(), pidAt(address), "")
		if err != nil {
			t.Fatal(err)
		}
		if err := in.Take(t.Context(), who, func(store.Record) (Told, error) { return Told{Report: reportJSON(t, r)}, nil }); err != nil {
			t.Fatal(err)
		}
		for _, it := range listed(t, in) {
			if it.Agent.Address == address {
				return it.Former
			}
		}
		return nil
	}
	for _, c := range []struct {
		address string
		report  Report
		request string
	}{
		{"t4", repeatAt(7, 5), "w5"}, {"t4", repeatAt(8, 5), "w5"}, {"t4", twoAsks(9), ""}, {"t4", repeatAt(10, 9), ""},
		{"t1", twoAsks(8), ""}, {"t3", twoAsks(1), ""},
	} {
		got, want := report(c.address, c.report), ""
		if c.request != "" {
			want = request(c.address, c.request)
		}
		if (got == nil) != (want == "") || got != nil && (got.Request != want || got.ID != request(c.address, WriterTurn(c.report.Turn)+":turn")) {
			t.Errorf("%s at turn %d was %+v, want request %q", c.address, c.report.Turn, got, want)
		}
	}
	// A repeat stays dismissed, as it would have.
	if got := report("t2", repeatAt(8, 5)); got != nil || f.record("t2").Dismissed != RequestID(nameAt("t2"), 5)+":"+AsksDigest(twoAsks(5).Asks) {
		t.Errorf("t2 shows a card that was %+v, dismissed %q", got, f.record("t2").Dismissed)
	}
}

// A press can be the first to see an agent since the upgrade.
func TestPressAdoptsLabels(t *testing.T) {
	f := newFakeHC(t, inTerm("t1", StateDone, 9, ""))
	f.terms["t1"].Labels["crook"] = label(t, writerReport(t, 7, true), agentPid)
	if res := f.inbox().Act(t.Context(), Press{ItemID: id("t1", "w7", askCardKey), ActionID: ActDismiss}); res.Result != ResultOK {
		t.Fatalf("dismiss = %+v", res)
	}
	if its := items(t, f); len(its) != 0 || f.record("t1").Former != "t1:100" {
		t.Errorf("ids = %q, record %+v, want none, and its old name", ids(its), f.record("t1"))
	}
}

// A dismissed card of a label that crook 6 refused stays dismissed, whatever it
// said of that, and only for the turn it was of.
func TestUpgradeOfARefusedLabel(t *testing.T) {
	valid := label(t, writerReport(t, 7, true), agentPid)
	for name, raw := range map[string]string{
		"not JSON":      `{"version":7,`,
		"another field": strings.Replace(valid, `"ended"`, `"title":"x","ended"`, 1),
		"no pid":        strings.Replace(valid, `"pid"`, `"pod"`, 1),
		"a pid of 0":    label(t, writerReport(t, 7, true), 0),
		"an old one":    `{"version":6,"writer":"w"}`,
		"no writer":     strings.Replace(valid, `"writer":"`, `"writer":"","writer":"`, 1) + "x",
	} {
		for turn, want := range map[string]int{"9": 0, "8": 1} {
			f := newFakeHC(t, inTerm("t1", StateDone, 9, ""))
			f.terms["t1"].Labels = map[string]string{"crook": raw, "crook.hidden": "t1:100:" + turn + ":stopped-0123abcd"}
			its := items(t, f)
			if len(its) != want {
				t.Errorf("%s, dismissed at turn %s: ids = %q, want %d", name, turn, ids(its), want)
			}
			if want == 1 && (its[0].Asks[0].Kind != KindStopped || its[0].Former.ID != "t1:100:9:stopped-") {
				t.Errorf("%s: card %+v, former %+v", name, its[0], its[0].Former)
			}
		}
	}
}

// What crook 6 kept of an agent that is suspended at the upgrade is there when
// it is back, and what it kept of one that has ended goes.
func TestUpgradeOfASuspendedAgent(t *testing.T) {
	for _, runs := range []bool{true, false} {
		f := newFakeHC(t, inTerm("t1", StateDone, 9, ""))
		f.terms["t1"].Labels["crook"] = label(t, writerReport(t, 7, true), agentPid)
		status := f.terms["t1"].Status
		f.running[agentPid] = runs
		f.terms["t1"].Foreground.Pid, f.terms["t1"].Status = shellPid, nil
		if its := items(t, f); len(its) != 0 || len(f.terms["t1"].Labels) != 0 {
			t.Errorf("runs %v: ids = %q, labels %v, want neither", runs, ids(its), f.terms["t1"].Labels)
		}
		f.terms["t1"].Foreground.Pid, f.terms["t1"].Status = agentPid, status
		its := items(t, f)
		if fromReport := len(its) == 1 && its[0].Source == SourceReport && its[0].Former != nil && its[0].Former.ID == "t1:100:w7:turn"; fromReport != runs {
			t.Errorf("runs %v: items = %+v", runs, its)
		}
	}
}

func TestTake(t *testing.T) {
	f := newFakeHC(t, inTerm("t1", StateDone, 7, ""))
	in := f.inbox()
	take := func(pid int, report string) error {
		t.Helper()
		r, err := in.Reporter(t.Context(), pid, "")
		if err != nil {
			t.Fatal(err)
		}
		return in.Take(t.Context(), r, func(store.Record) (Told, error) { return Told{Report: report}, nil })
	}
	if err := take(agentPid, "{"); err == nil {
		t.Error("a report that is not valid was no error")
	}
	its := items(t, f)
	if len(its) != 1 || its[0].Report.State != "refused" || !strings.Contains(its[0].Asks[0].Text, "Its report is not valid") {
		t.Errorf("items = %+v, want the card that says why", its)
	}
	f.calls = nil
	if err := take(agentPid, writerReport(t, 8, true)); err != nil {
		t.Error(err)
	}
	told := f.calls[len(f.calls)-1]
	if told[0] != "label" || !strings.HasPrefix(told[len(told)-1], "crook.changed=") {
		t.Errorf("the last call is %q, want the label that says it changed", told)
	}
	if r := f.record("t1"); r.Integration != "herdr" || r.Reports != 2 {
		t.Errorf("record = %+v", r)
	}
	if _, err := in.Reporter(t.Context(), 4242, ""); err == nil {
		t.Error("a process that does not run reports")
	}
	failed := errors.New("no")
	r, _ := in.Reporter(t.Context(), agentPid, "")
	if err := in.Take(t.Context(), r, func(store.Record) (Told, error) { return Told{Report: "x"}, failed }); err != failed || f.record("t1").Reports != 2 {
		t.Errorf("err = %v, record %+v, want the failure and nothing kept", err, f.record("t1"))
	}
}

// What became of a turn is kept beside a report that stays, and keeping
// neither writes nothing.
func TestTakeKeepsWhatATurnCameTo(t *testing.T) {
	f := newFakeHC(t)
	name := f.aloneAt(agentPid, store.Record{Report: writerReport(t, 7, false), Turn: store.Running, Reports: 1})
	in := f.inbox()
	record := func() store.Record {
		t.Helper()
		r, _, err := f.store.Get(name)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	take := func(told Told) store.Record {
		t.Helper()
		r, err := in.Reporter(t.Context(), agentPid, "")
		if err != nil {
			t.Fatal(err)
		}
		if err := in.Take(t.Context(), r, func(store.Record) (Told, error) { return told, nil }); err != nil {
			t.Fatal(err)
		}
		return record()
	}
	before := record()
	if now := take(Told{Keep: true}); !reflect.DeepEqual(now, before) {
		t.Errorf("record = %+v, want it as it was", now)
	}
	if now := take(Told{Keep: true, Turn: store.Failed, Message: "API Error"}); now.Report != before.Report || now.Reports != 1 || now.Turn != store.Failed || now.Message != "API Error" {
		t.Errorf("record = %+v, want the report and a failed turn", now)
	}
	if now := take(Told{Report: writerReport(t, 8, false)}); now.Turn != store.Running || now.Message != "" {
		t.Errorf("record = %+v, want a turn that runs", now)
	}
}

// Its status alone would give it a card in each of these.
func TestAnAgentCrookIsOffForHasNoCard(t *testing.T) {
	for _, state := range []string{StateDone, StateBlocked, StateError} {
		f := newFakeHC(t, inTerm("t1", state, 9, writerReport(t, 7, true)))
		in := f.inbox()
		r, err := in.Reporter(t.Context(), agentPid, "")
		if err != nil {
			t.Fatal(err)
		}
		if err := in.TurnOff(t.Context(), r); err != nil {
			t.Fatal(err)
		}
		if its := listed(t, in); len(its) != 0 {
			t.Errorf("%s: items = %+v, want none", state, its)
		}
		f.down = errors.New("no hc")
		if l, err := in.Items(t.Context()); err != nil || len(l.Items) != 0 {
			t.Errorf("%s, while Herdr can't be read: %+v, %v", state, l.Items, err)
		}
	}
}

// Another session in the agent's process is owed nothing of the last one's.
func TestAnotherSessionStartsAfresh(t *testing.T) {
	f := newFakeHC(t, inTerm("t1", StateDone, 7, ""))
	in := func(id string, turn uint64) string {
		r := twoAsks(turn)
		r.Session = &store.Session{ID: id, Folder: "/src/" + id}
		return reportJSON(t, r)
	}
	f.report("t1", in("a", 7))
	f.inbox().Act(t.Context(), Press{ItemID: id("t1", "w7", askCardKey), ActionID: ActDismiss})
	f.report("t1", in("a", 8))
	if f.record("t1").Dismissed == "" {
		t.Error("a later turn of the session forgot what was dismissed")
	}
	f.report("t1", in("b", 9))
	if r := f.record("t1"); r.Dismissed != "" || r.Session.Folder != "/src/b" {
		t.Errorf("record = %+v, want b's folder and nothing dismissed", r)
	}
}

// Sessions that one process runs at once are an agent each, in no integration,
// also when one shows the process.
func TestSessionsOfOneProcess(t *testing.T) {
	f := newFakeHC(t, inTerm("t1", StateDone, 7, ""))
	in := f.inbox()
	for _, session := range []string{"a", "b-1"} {
		r, err := in.Reporter(t.Context(), agentPid, session)
		if err != nil {
			t.Fatal(err)
		}
		if err := in.Take(t.Context(), r, func(store.Record) (Told, error) { return Told{Report: writerReport(t, 3, true)}, nil }); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := ids(items(t, f)), []string{id("t1", "7", "stopped-c1982a96"), "100-5000-a:w3:turn", "100-5000-b-1:w3:turn"}; !slices.Equal(got, want) {
		t.Errorf("ids = %q, want %q", got, want)
	}
	if _, err := in.Reporter(t.Context(), agentPid, "a:b"); err == nil {
		t.Error("a session that no name can hold was taken")
	}
}

// Only Herdr's own parts know Herdr: its integration, and what installs crook
// in it.
func TestOnlyHerdrsPartsKnowHerdr(t *testing.T) {
	const root = "../.."
	may := map[string]bool{"core/integration": true, "core/setup": true}
	seen := 0
	err := filepath.WalkDir(filepath.Join(root, "core"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		dir, err := filepath.Rel(root, filepath.Dir(path))
		if err != nil {
			return err
		}
		for _, i := range file.Imports {
			if strings.HasSuffix(i.Path.Value, `/core/herdr"`) {
				seen++
				if !may[filepath.ToSlash(dir)] {
					t.Errorf("%s uses Herdr's client", path)
				}
			}
		}
		return nil
	})
	if err != nil || seen == 0 {
		t.Errorf("read %d uses, %v", seen, err)
	}
}

func TestAContextCutWithinACodeBlockOpensItAgain(t *testing.T) {
	rest := strings.Repeat("x", contextLength)
	for before, want := range map[string]string{
		"Run:\n```sh\nmake\n":               "```\n…",
		"- a\n  ````\n  ```\n":              "````\n…",
		"Run:\n```sh\nmake\n```\nthen ":     "…",
		"```make``` is no code block\n so ": "…",
	} {
		if got := cutContext(before + rest); got != "(The start is in the agent's terminal.)\n\n"+want+rest {
			t.Errorf("after %q the rest starts with %q, want %q", before, got[:60], want)
		}
	}
}
