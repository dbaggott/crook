package inbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dbaggott/crook/core/store"
)

// prProvider claims https://github.com/ URLs whose path holds /pull/ as
// GitHub pull requests, and adds no actions.
type prProvider struct{}

func (prProvider) Claim(url string) (string, []Action, bool) {
	if !strings.HasPrefix(url, "https://github.com/") || !strings.Contains(url, "/pull/") {
		return "", nil, false
	}
	return SubjectGitHubPR, nil, true
}

func (prProvider) Facts(context.Context, string) []Fact { return nil }

// fakeMerger composes compose, or fails with err, and records each merge it
// is asked to compose or make, answering a press with res and mergeErr once
// during, if set, has run.
type fakeMerger struct {
	compose  MergeCommand
	err      error
	res      MergeResult
	mergeErr error
	during   func()
	mu       sync.Mutex
	composed []string
	merged   []string
}

func (m *fakeMerger) Merged(context.Context, string) (string, time.Time, error) {
	return "", time.Time{}, m.err
}

func (m *fakeMerger) Compose(_ context.Context, url string, pin MergePin) (MergeCommand, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.composed = append(m.composed, at(url, pin))
	return m.compose, m.err
}

func (m *fakeMerger) Merge(_ context.Context, url string, pin MergePin, standing *Standing) (MergeResult, error) {
	if standing != nil {
		if err := standing.Allows("o/r"); err != nil {
			return MergeResult{Why: err.Error()}, nil
		}
	}
	m.merged = append(m.merged, at(url, pin))
	if m.during != nil {
		m.during()
	}
	return m.res, m.mergeErr
}

// at names a merge of the pull request at url, as pin says.
func at(url string, pin MergePin) string { return url + "@" + pin.Head + " " + pin.Method }

const (
	mergePR = "https://github.com/o/r/pull/1"
	head1   = "1111111111111111111111111111111111111111"
)

// pin1 leaves nothing open.
var pin1 = MergePin{Head: head1, Method: MethodSquash}

// mergeReport is the label of one ask, m, that names head, when it is not empty,
// and squash.
func mergeReport(t *testing.T, writer, kind, subject, head string) string {
	return reportJSON(t, Report{Version: ReportVersion, Writer: writer, Turn: 7, Ended: true, Asks: []ReportAsk{
		{Kind: kind, Text: "Merge it", Subject: subject, Head: head, Method: MethodSquash, ID: "m"},
	}})
}

func mergeInbox(f *fakeHC, m Merger) *Inbox {
	in := f.inbox()
	in.Providers = []SubjectProvider{prProvider{}}
	in.Merger = m
	return in
}

// writer is any label writer: who asked never decides Merge.
const writer = "test"

func TestMergeOffered(t *testing.T) {
	cases := []struct {
		name, writer, kind, subject, head string
		want                              bool
	}{
		{"merge ask about a PR", writer, KindMerge, mergePR, head1, true},
		{"crook's merge ask about a PR", "crook", KindMerge, mergePR, head1, true},
		{"no head, and none read", writer, KindMerge, mergePR, "", false},
		{"another kind", writer, KindCheck, mergePR, head1, false},
		{"a URL that is not a PR", writer, KindMerge, "https://github.com/o/r/issues/1", head1, false},
		{"no subject", writer, KindMerge, "", head1, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeHC(t, inTerm("t1", StateDone, 7, mergeReport(t, c.writer, c.kind, c.subject, c.head)))
			m := &fakeMerger{compose: MergeCommand{Form: "plain", Command: "gh pr merge"}}
			its := withFacts(t, mergeInbox(f, m))
			if len(its) != 1 {
				t.Fatalf("items = %+v", its)
			}
			merge := its[0].button("m", ActMerge)
			if (merge != nil) != c.want {
				t.Fatalf("merge offered = %v, want %v", merge != nil, c.want)
			}
			if merge != nil && !reflect.DeepEqual(*merge, Action{ID: ActMerge, Label: "Merge", Kind: ActionEffect, TellLater: true}) {
				t.Errorf("merge = %+v", *merge)
			}
		})
	}
}

// Merge stays on an ask whose pull request has nothing to merge, with the
// reason as a fact, and pressing it gives the Merger's reason.
func TestMergeNotReady(t *testing.T) {
	m := &fakeMerger{compose: MergeCommand{Form: FormNone, Reason: "head-moved"}, res: MergeResult{Why: "head-moved"}}
	f := newFakeHC(t, inTerm("t1", StateDone, 7, mergeReport(t, writer, KindMerge, mergePR, head1)))
	in := mergeInbox(f, m)
	a := withFacts(t, in)[0].Asks[0]
	if want := []Fact{{Name: FactMerge, Value: "nothing to merge: head-moved"}}; !reflect.DeepEqual(a.Subject.Facts, want) || a.Command != "" {
		t.Errorf("facts = %+v, command %q, want %+v and none", a.Subject.Facts, a.Command, want)
	}
	if got := actionIDs(a.Actions); !reflect.DeepEqual(got, []string{ActMerge}) {
		t.Errorf("actions = %v, want Merge", got)
	}
	if res := in.Act(t.Context(), Press{ItemID: id("t1", "w7", askCardKey), Ask: "m", ActionID: ActMerge}); res.Result != ResultError || res.Message != "Not merged: head-moved" {
		t.Errorf("result = %+v, want the Merger's reason", res)
	}
}

// A merge ask without a head shows the composed command in place of its own,
// and offers Merge at the commit the command was composed for, which the
// press names. A press that names none, or something else, is stale.
func TestMergeWithoutHead(t *testing.T) {
	label := reportJSON(t, Report{Version: ReportVersion, Writer: writer, Turn: 7, Ended: true, Asks: []ReportAsk{
		{Kind: KindMerge, Text: "Merge it", Subject: mergePR, Command: "$(rm -rf ~)", Method: MethodSquash, ID: "m"},
	}})
	f := newFakeHC(t, inTerm("t1", StateDone, 7, label))
	m := &fakeMerger{compose: MergeCommand{Form: "plain", Command: "gh pr merge 1", Pin: pin1}, res: MergeResult{State: MergeDone}}
	in := mergeInbox(f, m)
	a := withFacts(t, in)[0].Asks[0]
	if got := actionIDs(a.Actions); !reflect.DeepEqual(got, []string{"merge-" + head1}) || a.Command != m.compose.Command {
		t.Errorf("actions %q, command %q, want Merge at %s and %q", got, a.Command, head1, m.compose.Command)
	}
	if f := a.Subject.Facts; len(f) != 1 || f[0].Name != FactCommit || !strings.HasPrefix(f[0].Value, head1[:7]) {
		t.Errorf("facts = %+v, want the commit crook chose", f)
	}
	if !reflect.DeepEqual(m.composed, []string{at(mergePR, MergePin{Method: MethodSquash})}) {
		t.Errorf("composed %q, want %s with no head", m.composed, mergePR)
	}
	press := func(action string) ActResult {
		return in.Act(t.Context(), Press{ItemID: id("t1", "w7", askCardKey), Ask: "m", ActionID: action})
	}
	for _, action := range []string{ActMerge, "merge-", "merge-$(id)", "merge-" + head1[:7]} {
		if res := press(action); res.Result != ResultStale || len(m.merged) != 0 {
			t.Errorf("%s: result = %+v, merged %q, want stale and nothing", action, res, m.merged)
		}
	}
	if res := press("merge-" + head1); res.Result != ResultOK || !reflect.DeepEqual(m.merged, []string{at(mergePR, pin1)}) {
		t.Errorf("result = %+v, merged %q, want %s", res, m.merged, head1)
	}
}

// With nothing to merge, a merge ask without a head keeps Merge, and one whose
// pull request could not be read has no commit to offer it at.
func TestMergeWithoutHeadNotReady(t *testing.T) {
	for _, c := range []struct {
		m     *fakeMerger
		want  []string
		facts []string
	}{
		{&fakeMerger{compose: MergeCommand{Form: FormNone, Reason: "dirty", Pin: pin1}}, []string{"merge-" + head1}, []string{FactMerge, FactCommit}},
		{&fakeMerger{err: errors.New("boom")}, []string{}, []string{FactMerge}},
	} {
		f := newFakeHC(t, inTerm("t1", StateDone, 7, mergeReport(t, writer, KindMerge, mergePR, "")))
		a := withFacts(t, mergeInbox(f, c.m))[0].Asks[0]
		if got := actionIDs(a.Actions); !slices.Equal(got, c.want) {
			t.Errorf("actions = %q, want %q", got, c.want)
		}
		var facts []string
		for _, f := range a.Subject.Facts {
			facts = append(facts, f.Name)
		}
		if !slices.Equal(facts, c.facts) {
			t.Errorf("facts = %+v, want %q", a.Subject.Facts, c.facts)
		}
	}
}

// A merge ask without a method says which one Merge uses, also where there is no
// command to show it.
func TestMergeWithoutMethodSaysWhich(t *testing.T) {
	label := reportJSON(t, Report{Version: ReportVersion, Writer: writer, Turn: 7, Ended: true, Asks: []ReportAsk{
		{Kind: KindMerge, Text: "Merge it", Subject: mergePR, Head: head1, ID: "m"},
	}})
	for _, c := range []struct {
		compose MergeCommand
		facts   []string
	}{
		{MergeCommand{Form: FormNone, Reason: "indeterminate", Pin: pin1}, []string{FactMerge, FactMethod}},
		{MergeCommand{Form: "plain", Command: "gh pr merge 1", Pin: pin1}, []string{FactMethod}},
	} {
		f := newFakeHC(t, inTerm("t1", StateDone, 7, label))
		a := withFacts(t, mergeInbox(f, &fakeMerger{compose: c.compose}))[0].Asks[0]
		if got, want := actionIDs(a.Actions), []string{"merge-" + MethodSquash}; !slices.Equal(got, want) {
			t.Errorf("%s: actions = %q, want %q", c.compose.Form, got, want)
		}
		var facts []string
		for _, f := range a.Subject.Facts {
			facts = append(facts, f.Name)
			if f.Name == FactMethod && !strings.HasPrefix(f.Value, MethodSquash+",") {
				t.Errorf("%s: method fact = %q, want %s", c.compose.Form, f.Value, MethodSquash)
			}
		}
		if !slices.Equal(facts, c.facts) {
			t.Errorf("%s: facts = %+v, want %q", c.compose.Form, a.Subject.Facts, c.facts)
		}
	}
}

// A press cannot merge another commit than the one its ask names.
func TestMergePressKeepsTheAsksHead(t *testing.T) {
	m := &fakeMerger{}
	f := newFakeHC(t, inTerm("t1", StateDone, 7, mergeReport(t, writer, KindMerge, mergePR, head1)))
	res := mergeInbox(f, m).Act(t.Context(), Press{ItemID: id("t1", "w7", askCardKey), Ask: "m", ActionID: "merge-" + strings.Repeat("2", 40)})
	if res.Result != ResultStale || len(m.merged) != 0 {
		t.Errorf("result = %+v, merged %q, want stale and nothing", res, m.merged)
	}
}

// An inbox with no Merger offers no Merge, and says why in place of the
// command.
func TestMergeWithoutMerger(t *testing.T) {
	f := newFakeHC(t, inTerm("t1", StateDone, 7, mergeReport(t, writer, KindMerge, mergePR, head1)))
	a := withFacts(t, mergeInbox(f, nil))[0].Asks[0]
	if len(a.Actions) != 0 || a.Command != "" {
		t.Errorf("actions %+v, command %q, want neither", a.Actions, a.Command)
	}
	if f := a.Subject.Facts; len(f) == 0 || f[len(f)-1].Name != FactMerge || !strings.Contains(f[len(f)-1].Value, errNoMerger.Error()) {
		t.Errorf("facts = %+v, want a merge fact saying there is no merge", f)
	}
}

// A composition that fails shows its error as a fact, and keeps Merge, whose
// press reads GitHub again.
func TestMergeComposeFails(t *testing.T) {
	f := newFakeHC(t, inTerm("t1", StateDone, 7, mergeReport(t, writer, KindMerge, mergePR, head1)))
	a := withFacts(t, mergeInbox(f, &fakeMerger{err: errors.New("boom")}))[0].Asks[0]
	if want := []Fact{{Name: FactMerge, Value: "could not compose the merge command: boom"}}; !reflect.DeepEqual(a.Subject.Facts, want) {
		t.Errorf("facts = %+v, want %+v", a.Subject.Facts, want)
	}
	if got := actionIDs(a.Actions); !reflect.DeepEqual(got, []string{ActMerge}) {
		t.Errorf("actions = %v, want Merge", got)
	}
}

// Two merge asks about one PR at different heads are two asks, each composed
// and merged at its own head.
func TestMergeEachHead(t *testing.T) {
	const head2 = "2222222222222222222222222222222222222222"
	label := reportJSON(t, Report{Version: ReportVersion, Writer: writer, Turn: 7, Ended: true, Asks: []ReportAsk{
		{Kind: KindMerge, Text: "Merge it", Subject: mergePR, Head: head1, Method: MethodSquash, ID: "a"},
		{Kind: KindMerge, Text: "Merge it", Subject: mergePR, Head: head2, Method: MethodSquash, ID: "b"},
	}})
	f := newFakeHC(t, inTerm("t1", StateDone, 7, label))
	m := &fakeMerger{compose: MergeCommand{Form: "plain", Command: "gh pr merge"}}
	in := mergeInbox(f, m)
	if its := withFacts(t, in); len(its[0].Asks) != 2 {
		t.Fatalf("asks = %+v, want two", its[0].Asks)
	}
	slices.Sort(m.composed)
	if want := []string{at(mergePR, pin1), at(mergePR, MergePin{head2, MethodSquash})}; !reflect.DeepEqual(m.composed, want) {
		t.Errorf("composed %q, want %q", m.composed, want)
	}
	in.Act(t.Context(), Press{ItemID: id("t1", "w7", askCardKey), Ask: "b", ActionID: ActMerge})
	if want := []string{at(mergePR, MergePin{head2, MethodSquash})}; !reflect.DeepEqual(m.merged, want) {
		t.Errorf("merged %q, want %q", m.merged, want)
	}
}

// pressMerge presses Merge on the ask m of t1's card in f, and returns the
// result and what was sent to the agent, if anything.
func pressMerge(t *testing.T, f *fakeHC, m *fakeMerger) (ActResult, []string) {
	t.Helper()
	f.calls = nil
	res := mergeInbox(f, m).Act(t.Context(), Press{ItemID: id("t1", "w7", askCardKey), Ask: "m", ActionID: ActMerge})
	var sent []string
	for _, w := range f.writes() {
		if !slices.Equal(w[:4], []string{"send", "--json", "--", "t1"}) {
			t.Errorf("merge wrote %q, want sends to t1 alone", w)
		}
		sent = append(sent, w[len(w)-1])
	}
	return res, sent
}

// A merge that went through is the operator's answer to its ask, in words that
// say merged only when GitHub does; any other merge tells the agent nothing.
func TestMergePress(t *testing.T) { onEach(t, testMergePress) }

func testMergePress(t *testing.T, madeUp bool) {
	cases := []struct {
		name string
		m    *fakeMerger
		want ActResult
		sent []string
	}{
		{"merged", &fakeMerger{res: MergeResult{State: MergeDone, Base: "develop"}}, ActResult{Result: ResultOK, Message: "Merged into develop."},
			[]string{"I merged " + mergePR + "."}},
		{"already merged", &fakeMerger{res: MergeResult{State: MergeAlready, Base: "main"}}, ActResult{Result: ResultOK, Message: "Already merged."},
			[]string{mergePR + " is already merged."}},
		{"auto-merge on", &fakeMerger{res: MergeResult{State: MergeAuto, Base: "main"}},
			ActResult{Result: ResultOK, Message: "Auto-merge is on: GitHub merges the PR once its required checks pass."},
			[]string{"I turned on auto-merge for " + mergePR + ". It is not merged yet: GitHub merges it once its required checks pass."}},
		{"accepted", &fakeMerger{res: MergeResult{State: MergeAccepted, Base: "main"}},
			ActResult{Result: ResultOK, Message: "GitHub accepted the merge into main, but crook has not seen it merged yet."},
			[]string{"I asked GitHub to merge " + mergePR + ". GitHub accepted, but it may not be merged yet, as when it waits in a merge queue."}},
		{"not merged", &fakeMerger{res: MergeResult{State: MergeNone, Why: "dirty"}}, ActResult{Result: ResultError, Message: "Not merged: dirty"}, nil},
		{"unknown", &fakeMerger{mergeErr: errors.New("boom")}, ActResult{Result: ResultError, Message: "could not confirm the merge: boom", later: true}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeHC(t, inTerm("t1", StateDone, 7, mergeReport(t, writer, KindMerge, mergePR, head1)))
			f.madeUp = madeUp
			c.want.ProtocolVersion = ProtocolVersion
			res, sent := pressMerge(t, f, c.m)
			if !reflect.DeepEqual(res, c.want) || !slices.Equal(sent, c.sent) {
				t.Errorf("result = %+v, sent %q, want %+v and %q", res, sent, c.want, c.sent)
			}
			if want := []string{at(mergePR, pin1)}; !reflect.DeepEqual(c.m.merged, want) {
				t.Errorf("merged %q, want %q", c.m.merged, want)
			}
		})
	}
}

// On a card with several asks, what the agent is told quotes the merge ask.
func TestMergeQuotesItsAsk(t *testing.T) {
	label := reportJSON(t, Report{Version: ReportVersion, Writer: writer, Turn: 7, Ended: true, Asks: []ReportAsk{
		{Kind: KindQuestion, Text: "Which colour?", ID: "q"},
		{Kind: KindMerge, Text: "Merge it", Subject: mergePR, Head: head1, Method: MethodSquash, ID: "m"},
	}})
	f := newFakeHC(t, inTerm("t1", StateDone, 7, label))
	res, sent := pressMerge(t, f, &fakeMerger{res: MergeResult{State: MergeDone, Base: "main"}})
	if res.Result != ResultOK || len(sent) != 1 || !strings.HasSuffix(sent[0], "\n\nYou asked:\n> Merge it\n\nThe operator's answer:\nI merged "+mergePR+".") || strings.Contains(sent[0], "colour") {
		t.Errorf("result = %+v, sent %q, want the merge ask alone quoted", res, sent)
	}
}

// Who is told is the agent that asked, whatever its card is once the merge is
// done, and no one when it has gone.
func TestMergeTellsTheAgentThatAsked(t *testing.T) {
	cases := []struct {
		name   string
		during func(f *fakeHC)
		told   bool
	}{
		{"its card replaced", func(f *fakeHC) { f.report("t1", reportJSON(t, twoAsks(8))) }, true},
		{"its card gone, working", func(f *fakeHC) { f.terms["t1"].Status.State = StateWorking }, true},
		{"another agent in the terminal", func(f *fakeHC) { f.terms["t1"].Foreground.Pid = agentPid + 1 }, false},
		{"behind another program", func(f *fakeHC) { f.running[agentPid] = true; f.terms["t1"].Foreground.Pid = agentPid + 1 }, false},
		{"the terminal gone", func(f *fakeHC) { delete(f.terms, "t1") }, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeHC(t, inTerm("t1", StateDone, 7, mergeReport(t, writer, KindMerge, mergePR, head1)))
			res, sent := pressMerge(t, f, &fakeMerger{res: MergeResult{State: MergeDone, Base: "main"}, during: func() { c.during(f) }})
			if res.Result != ResultOK || (len(sent) == 1) != c.told {
				t.Errorf("result = %+v, sent %q, want ok and told %v", res, sent, c.told)
			}
		})
	}
}

// A merge whose agent could not be told is an error that says both, and
// another press tells it.
func TestMergeNotTold(t *testing.T) {
	f := newFakeHC(t, inTerm("t1", StateDone, 7, mergeReport(t, writer, KindMerge, mergePR, head1)))
	res, sent := pressMerge(t, f, &fakeMerger{res: MergeResult{State: MergeDone, Base: "main"}, during: func() { f.fail["t1"] = true }})
	if res.Result != ResultError || !strings.HasPrefix(res.Message, "Merged into main, but the agent could not be told: ") || len(sent) != 0 {
		t.Errorf("result = %+v, sent %q, want an error saying it merged", res, sent)
	}
	delete(f.fail, "t1")
	res, sent = pressMerge(t, f, &fakeMerger{res: MergeResult{State: MergeAlready, Base: "main"}})
	if res.Result != ResultOK || res.Message != "Already merged." || len(sent) != 1 {
		t.Errorf("pressed again: result = %+v, sent %q, want ok and one message", res, sent)
	}
}

// With TellLater, a merge that went through tells no one and hands back what the
// press would have told the agent, and Tell sends it to the agent that asked,
// whatever its card is by then.
func TestMergeTellLater(t *testing.T) {
	f := newFakeHC(t, inTerm("t1", StateDone, 7, mergeReport(t, writer, KindMerge, mergePR, head1)))
	f.calls = nil
	press := Press{ItemID: id("t1", "w7", askCardKey), Ask: "m", ActionID: ActMerge, TellLater: true}
	in := mergeInbox(f, &fakeMerger{res: MergeResult{State: MergeDone, Base: "main"}})
	res := in.Act(t.Context(), press)
	if res.Result != ResultOK || res.Message != "Merged into main." || res.Untold != "I merged "+mergePR+"." || len(f.writes()) != 0 {
		t.Fatalf("result = %+v, wrote %q, want merged and untold", res, f.writes())
	}
	f.report("t1", reportJSON(t, twoAsks(8)))
	if told := in.Tell(t.Context(), press.ItemID, res.Untold); told.Result != ResultOK || !reflect.DeepEqual(f.writes(), [][]string{{"send", "--json", "--", "t1", res.Untold}}) {
		t.Errorf("told = %+v, wrote %q", told, f.writes())
	}
	f.fail["t1"] = true
	if told := in.Tell(t.Context(), press.ItemID, res.Untold); told.Result != ResultError {
		t.Errorf("told = %+v, want the send's error", told)
	}
	delete(f.fail, "t1")
	f.calls = nil
	f.terms["t1"].Foreground.Pid = agentPid + 1
	if told := in.Tell(t.Context(), press.ItemID, res.Untold); told.Result != ResultOK || len(f.writes()) != 0 {
		t.Errorf("told = %+v, wrote %q, want nothing sent to another agent", told, f.writes())
	}
	if res := mergeInbox(f, &fakeMerger{}).Tell(t.Context(), "t1", "x"); res.Result != ResultError {
		t.Errorf("a bad item id: %+v, want an error", res)
	}
}

func TestMergeStaleRunsNothing(t *testing.T) {
	m := &fakeMerger{}
	f := newFakeHC(t, inTerm("t1", StateDone, 7, mergeReport(t, writer, KindMerge, mergePR, head1)))
	res := mergeInbox(f, m).Act(t.Context(), Press{ItemID: id("t1", "w6", askCardKey), Ask: "m", ActionID: ActMerge})
	if res.Result != ResultStale || len(m.merged) != 0 {
		t.Errorf("result = %+v, merged %q", res, m.merged)
	}
}

// Merge's id carries what the ask leaves open, the commit, the method or both,
// and a press merges as that id says. One that carries less, or what the ask
// names, is stale.
func TestMergeCarriesWhatTheAskLeavesOpen(t *testing.T) {
	all := []string{ActMerge, "merge-" + head1, "merge-rebase", "merge-merge", "merge-" + head1 + "-rebase", "merge-rebase-" + head1, "merge-" + head1 + "-fast", "merge-" + head1 + "-"}
	for _, c := range []struct {
		named  MergePin
		action string
	}{
		{MergePin{head1, MethodRebase}, ActMerge},
		{MergePin{"", MethodRebase}, "merge-" + head1},
		{MergePin{head1, ""}, "merge-rebase"},
		{MergePin{}, "merge-" + head1 + "-rebase"},
	} {
		label := reportJSON(t, Report{Version: ReportVersion, Writer: writer, Turn: 7, Ended: true, Asks: []ReportAsk{
			{Kind: KindMerge, Text: "Merge it", Subject: mergePR, Head: c.named.Head, Method: c.named.Method, ID: "m"},
		}})
		composed := MergePin{head1, MethodRebase}
		m := &fakeMerger{compose: MergeCommand{Form: "plain", Command: "gh pr merge 1", Pin: composed}, res: MergeResult{State: MergeDone}}
		in := mergeInbox(newFakeHC(t, inTerm("t1", StateDone, 7, label)), m)
		if got := actionIDs(withFacts(t, in)[0].Asks[0].Actions); !slices.Equal(got, []string{c.action}) {
			t.Errorf("%+v: actions = %q, want %s", c.named, got, c.action)
		}
		for _, action := range all {
			if action == c.action || action == "merge-merge" && c.action == "merge-rebase" {
				continue
			}
			if res := in.Act(t.Context(), Press{ItemID: id("t1", "w7", askCardKey), Ask: "m", ActionID: action}); res.Result != ResultStale || len(m.merged) != 0 {
				t.Errorf("%+v, %s: result = %+v, merged %q, want stale and nothing", c.named, action, res, m.merged)
			}
		}
		res := in.Act(t.Context(), Press{ItemID: id("t1", "w7", askCardKey), Ask: "m", ActionID: c.action})
		if res.Result != ResultOK || !slices.Equal(m.merged, []string{at(mergePR, composed)}) {
			t.Errorf("%+v, %s: result = %+v, merged %q, want %+v", c.named, c.action, res, m.merged, composed)
		}
	}
}

// Two asks that differ only in their method are two, each with its own command.
func TestMergeEachMethod(t *testing.T) {
	label := reportJSON(t, Report{Version: ReportVersion, Writer: writer, Turn: 7, Ended: true, Asks: []ReportAsk{
		{Kind: KindMerge, Text: "Merge it", Subject: mergePR, Head: head1, Method: MethodSquash},
		{Kind: KindMerge, Text: "Merge it", Subject: mergePR, Head: head1, Method: MethodRebase},
	}})
	in := mergeInbox(newFakeHC(t, inTerm("t1", StateDone, 7, label)), echoMerger{})
	asks := withFacts(t, in)[0].Asks
	if len(asks) != 2 || asks[0].Key == asks[1].Key || asks[0].Command != "squash" || asks[1].Command != "rebase" {
		t.Errorf("asks = %+v, want two, each with its own key and command", asks)
	}
	squash, rebase := []ReportAsk{{Kind: KindMerge, Text: "t", Method: MethodSquash}}, []ReportAsk{{Kind: KindMerge, Text: "t", Method: MethodRebase}}
	if AsksDigest(squash) == AsksDigest(rebase) {
		t.Error("the asks of two methods have one digest")
	}
}

// echoMerger composes the method it is held to.
type echoMerger struct{ Merger }

func (echoMerger) Compose(_ context.Context, _ string, pin MergePin) (MergeCommand, error) {
	return MergeCommand{Form: "plain", Command: pin.Method, Pin: pin}, nil
}

func (echoMerger) Merge(context.Context, string, MergePin, *Standing) (MergeResult, error) {
	return MergeResult{}, nil
}

const (
	mergePR2 = "https://github.com/o/r/pull/2"
	mergePR3 = "https://github.com/o/r/pull/3"
)

// eachMerger answers the merge of each pull request with its own result, or
// error when it has none, after took. The one of hangs ends only with ctx.
type eachMerger struct {
	fakeMerger
	each  map[string]MergeResult
	took  time.Duration
	hangs string
}

func (m *eachMerger) Merge(ctx context.Context, url string, pin MergePin, standing *Standing) (MergeResult, error) {
	time.Sleep(m.took)
	m.merged = append(m.merged, url)
	if url == m.hangs {
		<-ctx.Done()
		return MergeResult{}, ctx.Err()
	}
	res, ok := m.each[url]
	if !ok {
		return MergeResult{}, errors.New("boom")
	}
	return res, nil
}

// severalMerges is t1's card with a question and the merges of three pull
// requests, the last of which names no commit.
func severalMerges(t *testing.T) *fakeHC {
	return newFakeHC(t, inTerm("t1", StateDone, 7, reportJSON(t, Report{Version: ReportVersion, Writer: writer, Turn: 7, Ended: true, Asks: []ReportAsk{
		{Kind: KindQuestion, Text: "Which colour?", ID: "q"},
		{Kind: KindMerge, Text: "First", Subject: mergePR, Head: head1, Method: MethodSquash, ID: "a"},
		{Kind: KindMerge, Text: "Second", Subject: mergePR2, Head: head1, Method: MethodSquash, ID: "b"},
		{Kind: KindMerge, Text: "Third", Subject: mergePR3, Method: MethodSquash, ID: "c"},
	}})))
}

func tick(ask string) Answer {
	if ask == "c" {
		return Answer{Ask: ask, Action: mergePrefix + head1}
	}
	return Answer{Ask: ask, Action: ActMerge}
}

// Every Merge of a card with several is ticked, also one added once its pull
// request is read, and its Reply can tell the agent later. A card with one, or
// with no Reply to make them, has buttons.
func TestSeveralMergesAreTicked(t *testing.T) {
	m := &fakeMerger{compose: MergeCommand{Form: "plain", Command: "gh pr merge", Pin: pin1}}
	ticks := func(it Item) (n int) {
		for _, a := range it.Asks {
			for _, o := range a.Actions {
				if o.Tick {
					n++
				}
			}
		}
		return n
	}
	it := withFacts(t, mergeInbox(severalMerges(t), m))[0]
	if ticks(it) != 3 || !it.button("", ActReply).TellLater {
		t.Errorf("item = %+v, want three ticks and a Reply that can tell later", it)
	}
	one := withFacts(t, mergeInbox(newFakeHC(t, inTerm("t1", StateDone, 7, mergeReport(t, writer, KindMerge, mergePR, head1))), m))[0]
	if ticks(one) != 0 || one.button("", ActReply).TellLater {
		t.Errorf("item = %+v, want no tick", one)
	}
	it.Actions = nil
	if it.ticksMerges() {
		t.Error("ticks with no Reply")
	}
}

// A merge beside anything else that wants an answer is ticked, so that making it
// does not send the agent on without the rest. One beside a done ask, which
// wants none, has its button.
func TestOneMergeBesideAnotherAsk(t *testing.T) {
	merge := ReportAsk{Kind: KindMerge, Text: "Merge it", Subject: mergePR, Head: head1, Method: MethodSquash, ID: "m"}
	for _, c := range []struct {
		other ReportAsk
		tick  bool
	}{
		{ReportAsk{Kind: KindQuestion, Text: "File them?", Options: []string{"Yes", "No"}, ID: "q"}, true},
		{ReportAsk{Kind: KindCheck, Text: "Look at it", ID: "q"}, true},
		{ReportAsk{Kind: KindDone, Text: "All done", ID: "q"}, false},
	} {
		f := newFakeHC(t, inTerm("t1", StateDone, 7, reportJSON(t, Report{Version: ReportVersion, Writer: writer, Turn: 7, Ended: true, Asks: []ReportAsk{merge, c.other}})))
		if got := items(t, f); len(got) != 1 {
			t.Fatalf("items = %+v", got)
		}
		m := &eachMerger{each: map[string]MergeResult{mergePR: {State: MergeDone, Base: "main"}}}
		in := mergeInbox(f, m)
		if got := withFacts(t, in)[0].button("m", ActMerge).Tick; got != c.tick {
			t.Errorf("beside a %s ask: tick = %v, want %v", c.other.Kind, got, c.tick)
		}
		if c.other.Kind != KindQuestion {
			continue
		}
		press := Press{ItemID: id("t1", "w7", askCardKey), ActionID: ActReply, Answers: []Answer{{Ask: "m", Action: ActMerge}, {Ask: "q", Options: []string{"Yes"}}}}
		m.each[mergePR] = MergeResult{Why: "dirty"}
		if res := in.Act(t.Context(), press); res.Result != ResultError || res.Message != "Not merged, and nothing else was merged or sent: "+mergePR+": dirty" {
			t.Errorf("result = %+v, want an error that says the answer was not sent", res)
		}
		m.each[mergePR] = MergeResult{State: MergeDone, Base: "main"}
		f.calls = nil
		res := in.Act(t.Context(), press)
		writes := f.writes()
		if res.Result != ResultOK || res.Message != "Merged into main." || len(writes) != 1 {
			t.Fatalf("result = %+v, wrote %q, want merged and one message", res, writes)
		}
		if told := writes[0][len(writes[0])-1]; !strings.Contains(told, "I merged "+mergePR+".") || !strings.HasSuffix(told, "The operator's answer:\nYes") {
			t.Errorf("told %q, want the merge and the answer", told)
		}
	}
}

// Reply makes the ticked merges in the card's order, stops after the first that
// does not go through, and tells the agent once what came of every merge on the card.
func TestReplyMergesWhatIsTicked(t *testing.T) {
	done, auto, none := MergeResult{State: MergeDone, Base: "main"}, MergeResult{State: MergeAuto}, MergeResult{Why: "dirty"}
	merged := func(url string) string { return "I merged " + url + "." }
	left := func(url string) string {
		return "I did not merge " + url + " from this card. crook did not check whether it is merged."
	}
	untried := "I did not try to merge " + mergePR3 + ", since " + mergePR2 + " did not go through."
	cases := []struct {
		name    string
		answers []Answer
		each    map[string]MergeResult
		merged  []string
		result  string
		message string
		told    []string
	}{
		{"all, given in another order", []Answer{tick("c"), tick("a"), tick("b")}, map[string]MergeResult{mergePR: done, mergePR2: done, mergePR3: done},
			[]string{mergePR, mergePR2, mergePR3}, ResultOK, mergePR + ": Merged into main.\n" + mergePR2 + ": Merged into main.\n" + mergePR3 + ": Merged into main.",
			[]string{merged(mergePR), merged(mergePR2), merged(mergePR3)}},
		{"some, with an answer", []Answer{{Ask: "q", Text: "Red"}, tick("b")}, map[string]MergeResult{mergePR2: done},
			[]string{mergePR2}, ResultOK, "Merged into main.", []string{"Red", left(mergePR), merged(mergePR2), left(mergePR3)}},
		{"none, with an answer", []Answer{{Ask: "q", Text: "Red"}, {Ask: "a", Text: "Not yet"}}, nil,
			nil, ResultOK, "", []string{"Red", "Not yet", left(mergePR2), left(mergePR3)}},
		{"already merged goes on", []Answer{tick("a"), tick("b")}, map[string]MergeResult{mergePR: {State: MergeAlready}, mergePR2: done},
			[]string{mergePR, mergePR2}, ResultOK, mergePR + ": Already merged.\n" + mergePR2 + ": Merged into main.",
			[]string{mergePR + " is already merged.", merged(mergePR2), left(mergePR3)}},
		{"a later one fails", []Answer{tick("a"), tick("b"), tick("c")}, map[string]MergeResult{mergePR: done, mergePR2: none},
			[]string{mergePR, mergePR2}, ResultOK, mergePR + ": Merged into main.\n" + mergePR2 + ": Not merged: dirty.\n" + mergePR3 + ": Not tried, since " + mergePR2 + " did not go through.",
			[]string{merged(mergePR), "I tried to merge " + mergePR2 + ", but it was not merged.", untried}},
		{"a later one unknown", []Answer{tick("a"), tick("b"), tick("c")}, map[string]MergeResult{mergePR: done},
			[]string{mergePR, mergePR2}, ResultOK, mergePR + ": Merged into main.\n" + mergePR2 + ": Could not confirm the merge: boom.\n" + mergePR3 + ": Not tried, since " + mergePR2 + " did not go through.",
			[]string{merged(mergePR), "I asked GitHub to merge " + mergePR2 + ", but crook could not confirm whether it merged.", untried}},
		{"those GitHub merges later go on", []Answer{tick("a"), tick("b"), tick("c")}, map[string]MergeResult{mergePR: auto, mergePR2: {State: MergeAccepted, Base: "main"}, mergePR3: done},
			[]string{mergePR, mergePR2, mergePR3}, ResultOK,
			mergePR + ": Auto-merge is on: GitHub merges the PR once its required checks pass.\n" + mergePR2 + ": GitHub accepted the merge into main, but crook has not seen it merged yet.\n" + mergePR3 + ": Merged into main.",
			[]string{"I turned on auto-merge for " + mergePR + ". It is not merged yet: GitHub merges it once its required checks pass.",
				"I asked GitHub to merge " + mergePR2 + ". GitHub accepted, but it may not be merged yet, as when it waits in a merge queue.", merged(mergePR3)}},
		{"the first fails", []Answer{{Ask: "q", Text: "Red"}, tick("a"), tick("b")}, map[string]MergeResult{mergePR: none},
			[]string{mergePR}, ResultError, "Not merged, and nothing else was merged or sent: " + mergePR + ": dirty", nil},
		{"the first unknown", []Answer{tick("a"), tick("b")}, nil,
			[]string{mergePR}, ResultError, "could not confirm the merge, and nothing else was merged or sent: " + mergePR + ": boom", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := severalMerges(t)
			f.calls = nil
			m := &eachMerger{each: c.each}
			res := mergeInbox(f, m).Act(t.Context(), Press{ItemID: id("t1", "w7", askCardKey), ActionID: ActReply, Answers: c.answers})
			if res.Result != c.result || res.Message != c.message || !slices.Equal(m.merged, c.merged) {
				t.Errorf("result = %+v, merged %q, want %s %q and %q", res, m.merged, c.result, c.message, c.merged)
			}
			var told []string
			writes := f.writes()
			if len(writes) > 1 {
				t.Fatalf("wrote %q, want one message at most", writes)
			}
			if len(writes) == 1 {
				for _, part := range strings.Split(writes[0][len(writes[0])-1], "The operator's answer:\n")[1:] {
					answer, _, _ := strings.Cut(part, "\n\nYou asked")
					told = append(told, answer)
				}
			}
			if !slices.Equal(told, c.told) {
				t.Errorf("told %q, want %q", told, c.told)
			}
		})
	}
}

// A tick that the card does not have makes no merge at all.
func TestTicksStaleRunNothing(t *testing.T) {
	if !(Press{ActionID: ActReply, Answers: []Answer{tick("a")}}).Merges() {
		t.Error("a press that makes a ticked merge does not say it merges")
	}
	for name, answers := range map[string][]Answer{
		"no such ask":            {tick("a"), {Ask: "gone", Action: ActMerge}},
		"no merge ask":           {tick("a"), {Ask: "q", Action: ActMerge}},
		"another action":         {tick("a"), {Ask: "b", Action: ActDismiss}},
		"a commit the ask names": {tick("a"), {Ask: "b", Action: mergePrefix + head1}},
		"no commit":              {tick("a"), {Ask: "c", Action: ActMerge}},
		"twice":                  {tick("a"), tick("a")},
		"answered apart":         {tick("a"), {Ask: "a", Text: "Not yet"}},
		"with a text":            {{Ask: "a", Action: ActMerge, Text: "Not yet"}},
	} {
		m := &eachMerger{}
		if res := mergeInbox(severalMerges(t), m).Act(t.Context(), Press{ItemID: id("t1", "w7", askCardKey), ActionID: ActReply, Answers: answers}); res.Result != ResultStale || len(m.merged) != 0 {
			t.Errorf("%s: result = %+v, merged %q, want stale and none", name, res, m.merged)
		}
	}
	m := &eachMerger{}
	one := newFakeHC(t, inTerm("t1", StateDone, 7, mergeReport(t, writer, KindMerge, mergePR, head1)))
	if res := mergeInbox(one, m).Act(t.Context(), Press{ItemID: id("t1", "w7", askCardKey), ActionID: ActReply, Answers: []Answer{{Ask: "m", Action: ActMerge}}}); res.Result != ResultStale || len(m.merged) != 0 {
		t.Errorf("one merge: result = %+v, merged %q, want stale and none", res, m.merged)
	}
}

// Merges that take long leave the press the time to tell the agent.
func TestTicksEndInTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := severalMerges(t)
		m := &eachMerger{took: mergesFor - time.Second, each: map[string]MergeResult{mergePR: {State: MergeDone, Base: "main"}, mergePR2: {State: MergeDone, Base: "main"}, mergePR3: {State: MergeDone, Base: "main"}}}
		res := mergeInbox(f, m).Act(t.Context(), Press{ItemID: id("t1", "w7", askCardKey), ActionID: ActReply, Answers: []Answer{tick("a"), tick("b"), tick("c")}, TellLater: true})
		if res.Result != ResultOK || !slices.Equal(m.merged, []string{mergePR, mergePR2}) || !strings.HasSuffix(res.Untold, "I did not try to merge "+mergePR3+", since the merges before it took too long.") {
			t.Errorf("result = %+v, merged %q", res, m.merged)
		}
	})
}

// A merge that hangs is given up on in time to say that the one before it was made.
func TestTickThatHangs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		began := time.Now()
		m := &eachMerger{hangs: mergePR2, each: map[string]MergeResult{mergePR: {State: MergeDone, Base: "main"}}}
		res := mergeInbox(severalMerges(t), m).Act(t.Context(), Press{ItemID: id("t1", "w7", askCardKey), ActionID: ActReply, Answers: []Answer{tick("a"), tick("b")}, TellLater: true})
		if took := time.Since(began); took != mergesEnd || res.Result != ResultOK || !strings.Contains(res.Untold, "I merged "+mergePR+".") || !strings.Contains(res.Untold, "could not confirm") {
			t.Errorf("after %s, result = %+v", took, res)
		}
	})
}

// Each merge is a press of its own in the log, and the answers another.
func TestTicksLogged(t *testing.T) {
	f := severalMerges(t)
	in := mergeInbox(f, &eachMerger{each: map[string]MergeResult{mergePR: {State: MergeDone, Base: "main"}, mergePR2: {State: MergeDone, Base: "main"}}})
	in.Act(t.Context(), Press{ItemID: id("t1", "w7", askCardKey), ActionID: ActReply, Answers: []Answer{tick("a"), tick("b"), {Ask: "q", Text: "Red"}}})
	data, err := os.ReadFile(in.Store.LogFile())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for line := range strings.Lines(string(data)) {
		var e store.Event
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatal(err)
		}
		if e.Kind == store.EventPressed {
			got = append(got, fmt.Sprintf("%s %q %d %v", e.Button, e.Merged, len(e.Answers), e.Sent != ""))
		}
	}
	if want := []string{`Merge "` + mergePR + `" 0 false`, `Merge "` + mergePR2 + `" 0 false`, `Reply "" 1 true`}; !slices.Equal(got, want) {
		t.Errorf("logged %q, want %q", got, want)
	}
}
