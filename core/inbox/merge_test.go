package inbox

import (
	"context"
	"errors"
	"reflect"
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

// fakePerformer is installed unless absent, composes compose, and records
// each URL it is asked to merge, answering with res.
type fakePerformer struct {
	absent  bool
	compose MergeCommand
	res     ActResult
	urls    []string
}

func (p *fakePerformer) Installed() bool { return !p.absent }

func (p *fakePerformer) Compose(context.Context, string) (MergeCommand, error) {
	if p.absent {
		return MergeCommand{}, errors.New("no merge performer is installed; run setup")
	}
	return p.compose, nil
}

func (p *fakePerformer) Merge(_ context.Context, url string) ActResult {
	p.urls = append(p.urls, url)
	return p.res
}

const mergePR = "https://github.com/o/r/pull/1"

func mergeLabel(t *testing.T, writer, kind, subject string) string {
	return labelJSON(t, AskLabel{Version: 1, Writer: writer, Pid: agentPid, Turn: 7, Ended: true, Asks: []LabelAsk{
		{Kind: kind, Text: "Merge it", Subject: subject, ID: "m"},
	}})
}

func mergeInbox(f *fakeHC, p Performer) *Inbox {
	in := f.inbox()
	in.Providers = []SubjectProvider{prProvider{}}
	in.Performer = p
	return in
}

// writer is any label writer: who asked never decides Merge.
const writer = "test"

func TestMergeOffered(t *testing.T) {
	cases := []struct {
		name, writer, kind, subject string
		absent                      bool
		want                        bool
	}{
		{"merge ask about a PR", writer, KindMerge, mergePR, false, true},
		{"dnbg's merge ask about a PR", "dnbg", KindMerge, mergePR, false, true},
		{"no performer installed", writer, KindMerge, mergePR, true, false},
		{"another kind", writer, KindCheck, mergePR, false, false},
		{"a URL that is not a PR", writer, KindMerge, "https://github.com/o/r/issues/1", false, false},
		{"no subject", writer, KindMerge, "", false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeHC(agent("t1", StateDone, 7, map[string]string{AskLabelKey: mergeLabel(t, c.writer, c.kind, c.subject)}))
			p := &fakePerformer{absent: c.absent, compose: MergeCommand{Form: "plain", Command: "gh pr merge"}}
			its := withFacts(t, mergeInbox(f, p))
			if len(its) != 1 {
				t.Fatalf("items = %+v", its)
			}
			_, merge := its[0].button("m", ActMerge)
			if (merge != nil) != c.want {
				t.Fatalf("merge offered = %v, want %v", merge != nil, c.want)
			}
			if merge != nil && !reflect.DeepEqual(*merge, Action{ID: ActMerge, Label: "Merge", Kind: ActionEffect}) {
				t.Errorf("merge = %+v", *merge)
			}
		})
	}
}

// Merge stays on an ask whose pull request has nothing to merge yet, with the
// reason as a fact, and pressing it gives the performer's reason.
func TestMergeNotReady(t *testing.T) {
	refused := ActResult{Version: ProtocolVersion, Result: ResultError, Message: "Not merged: not-approved"}
	p := &fakePerformer{compose: MergeCommand{Form: FormNone, Reason: "not-approved"}, res: refused}
	f := newFakeHC(agent("t1", StateDone, 7, map[string]string{AskLabelKey: mergeLabel(t, writer, KindMerge, mergePR)}))
	in := mergeInbox(f, p)
	a := withFacts(t, in)[0].Asks[0]
	if want := []Fact{{Name: FactMerge, Value: "nothing to merge yet: not-approved"}}; !reflect.DeepEqual(a.Subject.Facts, want) || a.Command != "" {
		t.Errorf("facts = %+v, command %q, want %+v and none", a.Subject.Facts, a.Command, want)
	}
	if got := actionIDs(a.Actions); !reflect.DeepEqual(got, []string{ActMerge}) {
		t.Errorf("actions = %v, want Merge", got)
	}
	if res := in.Act(t.Context(), Press{ItemID: id("t1", "w7", askCardKey), Ask: "m", ActionID: ActMerge}); !reflect.DeepEqual(res, refused) {
		t.Errorf("result = %+v, want %+v", res, refused)
	}
}

// Without a performer, whether absent or never set, a merge ask shows why in
// place of its command and is not offered Merge, so a press on it is
// stale.
func TestMergeWithoutPerformer(t *testing.T) {
	for name, p := range map[string]Performer{"absent": &fakePerformer{absent: true}, "nil": nil} {
		t.Run(name, func(t *testing.T) {
			label := labelJSON(t, AskLabel{Version: 1, Writer: writer, Pid: agentPid, Turn: 7, Ended: true, Asks: []LabelAsk{
				{Kind: KindMerge, Text: "Merge it", Subject: mergePR, Command: "$(rm -rf ~)", ID: "m"},
			}})
			f := newFakeHC(agent("t1", StateDone, 7, map[string]string{AskLabelKey: label}))
			in := mergeInbox(f, p)
			a := withFacts(t, in)[0].Asks[0]
			if len(a.Actions) != 0 || a.Command != "" {
				t.Errorf("actions %+v, command %q, want neither", a.Actions, a.Command)
			}
			if f := a.Subject.Facts; len(f) == 0 || f[len(f)-1].Name != FactMerge || !strings.Contains(f[len(f)-1].Value, "no merge performer is installed") {
				t.Errorf("facts = %+v, want a merge fact saying no performer is installed", f)
			}
			if res := in.Act(t.Context(), Press{ItemID: id("t1", "w7", askCardKey), Ask: "m", ActionID: ActMerge}); res.Result != ResultStale {
				t.Errorf("result = %+v, want stale", res)
			}
		})
	}
}

func TestMergePress(t *testing.T) {
	want := ActResult{Version: ProtocolVersion, Result: ResultOK, Message: "Merged."}
	m := &fakePerformer{res: want}
	f := newFakeHC(agent("t1", StateDone, 7, map[string]string{AskLabelKey: mergeLabel(t, writer, KindMerge, mergePR)}))
	res := mergeInbox(f, m).Act(t.Context(), Press{ItemID: id("t1", "w7", askCardKey), Ask: "m", ActionID: ActMerge})
	if !reflect.DeepEqual(res, want) {
		t.Errorf("result = %+v, want the performer's %+v", res, want)
	}
	if !reflect.DeepEqual(m.urls, []string{mergePR}) {
		t.Errorf("merged %q, want %s alone", m.urls, mergePR)
	}
	if w := f.writes(); len(w) != 0 {
		t.Errorf("merge wrote %q to Herdr", w)
	}
}

func TestMergeStaleRunsNothing(t *testing.T) {
	m := &fakePerformer{}
	f := newFakeHC(agent("t1", StateDone, 7, map[string]string{AskLabelKey: mergeLabel(t, writer, KindMerge, mergePR)}))
	res := mergeInbox(f, m).Act(t.Context(), Press{ItemID: id("t1", "w6", askCardKey), Ask: "m", ActionID: ActMerge})
	if res.Result != ResultStale || len(m.urls) != 0 {
		t.Errorf("result = %+v, merged %q", res, m.urls)
	}
}
