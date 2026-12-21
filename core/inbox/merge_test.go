package inbox

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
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
// is asked to compose or make, answering a press with res.
type fakeMerger struct {
	compose  MergeCommand
	err      error
	res      ActResult
	composed []string
	merged   []string
}

func (m *fakeMerger) Compose(_ context.Context, url, head string) (MergeCommand, error) {
	m.composed = append(m.composed, url+"@"+head)
	return m.compose, m.err
}

func (m *fakeMerger) Merge(_ context.Context, url, head string) ActResult {
	m.merged = append(m.merged, url+"@"+head)
	return m.res
}

const (
	mergePR = "https://github.com/o/r/pull/1"
	head1   = "1111111111111111111111111111111111111111"
)

func mergeLabel(t *testing.T, writer, kind, subject, head string) string {
	return labelJSON(t, Label{Version: LabelVersion, Writer: writer, Pid: agentPid, Turn: 7, Ended: true, Asks: []LabelAsk{
		{Kind: kind, Text: "Merge it", Subject: subject, Head: head, ID: "m"},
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
			f := newFakeHC(agent("t1", StateDone, 7, map[string]string{LabelKey: mergeLabel(t, c.writer, c.kind, c.subject, c.head)}))
			m := &fakeMerger{compose: MergeCommand{Form: "plain", Command: "gh pr merge"}}
			its := withFacts(t, mergeInbox(f, m))
			if len(its) != 1 {
				t.Fatalf("items = %+v", its)
			}
			merge := its[0].button("m", ActMerge)
			if (merge != nil) != c.want {
				t.Fatalf("merge offered = %v, want %v", merge != nil, c.want)
			}
			if merge != nil && !reflect.DeepEqual(*merge, Action{ID: ActMerge, Label: "Merge", Kind: ActionEffect}) {
				t.Errorf("merge = %+v", *merge)
			}
		})
	}
}

// Merge stays on an ask whose pull request has nothing to merge, with the
// reason as a fact, and pressing it gives the Merger's reason.
func TestMergeNotReady(t *testing.T) {
	refused := ActResult{ProtocolVersion: ProtocolVersion, Result: ResultError, Message: "Not merged: head-moved"}
	m := &fakeMerger{compose: MergeCommand{Form: FormNone, Reason: "head-moved"}, res: refused}
	f := newFakeHC(agent("t1", StateDone, 7, map[string]string{LabelKey: mergeLabel(t, writer, KindMerge, mergePR, head1)}))
	in := mergeInbox(f, m)
	a := withFacts(t, in)[0].Asks[0]
	if want := []Fact{{Name: FactMerge, Value: "nothing to merge: head-moved"}}; !reflect.DeepEqual(a.Subject.Facts, want) || a.Command != "" {
		t.Errorf("facts = %+v, command %q, want %+v and none", a.Subject.Facts, a.Command, want)
	}
	if got := actionIDs(a.Actions); !reflect.DeepEqual(got, []string{ActMerge}) {
		t.Errorf("actions = %v, want Merge", got)
	}
	if res := in.Act(t.Context(), Press{ItemID: id("t1", "w7", askCardKey), Ask: "m", ActionID: ActMerge}); !reflect.DeepEqual(res, refused) {
		t.Errorf("result = %+v, want %+v", res, refused)
	}
}

// A merge ask without a head shows the composed command in place of its own,
// and offers Merge at the commit the command was composed for, which the
// press names. A press that names none, or something else, is stale.
func TestMergeWithoutHead(t *testing.T) {
	label := labelJSON(t, Label{Version: LabelVersion, Writer: writer, Pid: agentPid, Turn: 7, Ended: true, Asks: []LabelAsk{
		{Kind: KindMerge, Text: "Merge it", Subject: mergePR, Command: "$(rm -rf ~)", ID: "m"},
	}})
	f := newFakeHC(agent("t1", StateDone, 7, map[string]string{LabelKey: label}))
	m := &fakeMerger{compose: MergeCommand{Form: "plain", Command: "gh pr merge 1", Head: head1}, res: ActResult{Result: ResultOK}}
	in := mergeInbox(f, m)
	a := withFacts(t, in)[0].Asks[0]
	if got := actionIDs(a.Actions); !reflect.DeepEqual(got, []string{"merge-" + head1}) || a.Command != m.compose.Command {
		t.Errorf("actions %q, command %q, want Merge at %s and %q", got, a.Command, head1, m.compose.Command)
	}
	if f := a.Subject.Facts; len(f) != 1 || f[0].Name != FactCommit || !strings.HasPrefix(f[0].Value, head1[:7]) {
		t.Errorf("facts = %+v, want the commit crook chose", f)
	}
	if !reflect.DeepEqual(m.composed, []string{mergePR + "@"}) {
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
	if res := press("merge-" + head1); res.Result != ResultOK || !reflect.DeepEqual(m.merged, []string{mergePR + "@" + head1}) {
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
		{&fakeMerger{compose: MergeCommand{Form: FormNone, Reason: "dirty", Head: head1}}, []string{"merge-" + head1}, []string{FactMerge, FactCommit}},
		{&fakeMerger{err: errors.New("boom")}, []string{}, []string{FactMerge}},
	} {
		f := newFakeHC(agent("t1", StateDone, 7, map[string]string{LabelKey: mergeLabel(t, writer, KindMerge, mergePR, "")}))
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

// A press cannot merge another commit than the one its ask names.
func TestMergePressKeepsTheAsksHead(t *testing.T) {
	m := &fakeMerger{}
	f := newFakeHC(agent("t1", StateDone, 7, map[string]string{LabelKey: mergeLabel(t, writer, KindMerge, mergePR, head1)}))
	res := mergeInbox(f, m).Act(t.Context(), Press{ItemID: id("t1", "w7", askCardKey), Ask: "m", ActionID: "merge-" + strings.Repeat("2", 40)})
	if res.Result != ResultStale || len(m.merged) != 0 {
		t.Errorf("result = %+v, merged %q, want stale and nothing", res, m.merged)
	}
}

// An inbox with no Merger offers no Merge, and says why in place of the
// command.
func TestMergeWithoutMerger(t *testing.T) {
	f := newFakeHC(agent("t1", StateDone, 7, map[string]string{LabelKey: mergeLabel(t, writer, KindMerge, mergePR, head1)}))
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
	f := newFakeHC(agent("t1", StateDone, 7, map[string]string{LabelKey: mergeLabel(t, writer, KindMerge, mergePR, head1)}))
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
	label := labelJSON(t, Label{Version: LabelVersion, Writer: writer, Pid: agentPid, Turn: 7, Ended: true, Asks: []LabelAsk{
		{Kind: KindMerge, Text: "Merge it", Subject: mergePR, Head: head1, ID: "a"},
		{Kind: KindMerge, Text: "Merge it", Subject: mergePR, Head: head2, ID: "b"},
	}})
	f := newFakeHC(agent("t1", StateDone, 7, map[string]string{LabelKey: label}))
	m := &fakeMerger{compose: MergeCommand{Form: "plain", Command: "gh pr merge"}}
	in := mergeInbox(f, m)
	if its := withFacts(t, in); len(its[0].Asks) != 2 {
		t.Fatalf("asks = %+v, want two", its[0].Asks)
	}
	slices.Sort(m.composed)
	if want := []string{mergePR + "@" + head1, mergePR + "@" + head2}; !reflect.DeepEqual(m.composed, want) {
		t.Errorf("composed %q, want %q", m.composed, want)
	}
	in.Act(t.Context(), Press{ItemID: id("t1", "w7", askCardKey), Ask: "b", ActionID: ActMerge})
	if want := []string{mergePR + "@" + head2}; !reflect.DeepEqual(m.merged, want) {
		t.Errorf("merged %q, want %q", m.merged, want)
	}
}

func TestMergePress(t *testing.T) {
	want := ActResult{ProtocolVersion: ProtocolVersion, Result: ResultOK, Message: "Merged."}
	m := &fakeMerger{res: want}
	f := newFakeHC(agent("t1", StateDone, 7, map[string]string{LabelKey: mergeLabel(t, writer, KindMerge, mergePR, head1)}))
	res := mergeInbox(f, m).Act(t.Context(), Press{ItemID: id("t1", "w7", askCardKey), Ask: "m", ActionID: ActMerge})
	if !reflect.DeepEqual(res, want) {
		t.Errorf("result = %+v, want the Merger's %+v", res, want)
	}
	if want := []string{mergePR + "@" + head1}; !reflect.DeepEqual(m.merged, want) {
		t.Errorf("merged %q, want %q", m.merged, want)
	}
	if w := f.writes(); len(w) != 0 {
		t.Errorf("merge wrote %q to Herdr", w)
	}
}

func TestMergeStaleRunsNothing(t *testing.T) {
	m := &fakeMerger{}
	f := newFakeHC(agent("t1", StateDone, 7, map[string]string{LabelKey: mergeLabel(t, writer, KindMerge, mergePR, head1)}))
	res := mergeInbox(f, m).Act(t.Context(), Press{ItemID: id("t1", "w6", askCardKey), Ask: "m", ActionID: ActMerge})
	if res.Result != ResultStale || len(m.merged) != 0 {
		t.Errorf("result = %+v, merged %q", res, m.merged)
	}
}
