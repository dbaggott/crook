package inbox

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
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
			its, _, err := mergeInbox(f, p).Items(t.Context(), now)
			if err != nil || len(its) != 1 {
				t.Fatalf("items = %+v, %v", its, err)
			}
			var merge *Action
			for i := range its[0].Actions {
				if its[0].Actions[i].ID == ActMerge {
					merge = &its[0].Actions[i]
				}
			}
			if (merge != nil) != c.want {
				t.Fatalf("merge offered = %v, want %v", merge != nil, c.want)
			}
			if merge != nil && !reflect.DeepEqual(*merge, Action{ID: ActMerge, Label: "Merge", Kind: ActionEffect, Scope: ScopeItem}) {
				t.Errorf("merge = %+v", *merge)
			}
		})
	}
}

// Without a performer, whether absent or never set, a merge card shows why in
// place of its ask's command and is not offered Merge, so a press on it is
// stale.
func TestMergeWithoutPerformer(t *testing.T) {
	for name, p := range map[string]Performer{"absent": &fakePerformer{absent: true}, "nil": nil} {
		t.Run(name, func(t *testing.T) {
			label := labelJSON(t, AskLabel{Version: 1, Writer: writer, Pid: agentPid, Turn: 7, Ended: true, Asks: []LabelAsk{
				{Kind: KindMerge, Text: "Merge it", Subject: mergePR, Command: "$(rm -rf ~)", ID: "m"},
			}})
			f := newFakeHC(agent("t1", StateDone, 7, map[string]string{AskLabelKey: label}))
			in := mergeInbox(f, p)
			its, _, err := in.Items(t.Context(), now)
			if err != nil || len(its) != 1 {
				t.Fatalf("items = %+v, %v", its, err)
			}
			it := its[0]
			if it.offers(ActMerge) || it.Ask.Command != "" {
				t.Errorf("merge offered %v, command %q, want neither", it.offers(ActMerge), it.Ask.Command)
			}
			if f := it.Subject.Facts; len(f) == 0 || f[len(f)-1].Name != FactMerge || !strings.Contains(f[len(f)-1].Value, "no merge performer is installed") {
				t.Errorf("facts = %+v, want a merge fact saying no performer is installed", f)
			}
			if res := in.Act(t.Context(), Press{ItemID: id("t1", "w7", "m"), ActionID: ActMerge}, time.UnixMilli(now)); res.Result != ResultStale {
				t.Errorf("result = %+v, want stale", res)
			}
		})
	}
}

func TestMergePress(t *testing.T) {
	want := ActResult{Version: ProtocolVersion, Result: ResultOK, Message: "Merged."}
	m := &fakePerformer{res: want}
	f := newFakeHC(agent("t1", StateDone, 7, map[string]string{AskLabelKey: mergeLabel(t, writer, KindMerge, mergePR)}))
	res := mergeInbox(f, m).Act(t.Context(), Press{ItemID: id("t1", "w7", "m"), ActionID: ActMerge}, time.UnixMilli(now))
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
	res := mergeInbox(f, m).Act(t.Context(), Press{ItemID: id("t1", "w6", "m"), ActionID: ActMerge}, time.UnixMilli(now))
	if res.Result != ResultStale || len(m.urls) != 0 {
		t.Errorf("result = %+v, merged %q", res, m.urls)
	}
}
