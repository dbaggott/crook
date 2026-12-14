package inbox

import (
	"context"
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

// fakeMerger records each URL it is asked to merge and answers with res.
type fakeMerger struct {
	res  ActResult
	urls []string
}

func (m *fakeMerger) Merge(_ context.Context, url string) ActResult {
	m.urls = append(m.urls, url)
	return m.res
}

const mergePR = "https://github.com/o/r/pull/1"

func mergeLabel(t *testing.T, writer, kind, subject string) string {
	return labelJSON(t, AskLabel{Version: 1, Writer: writer, Pid: agentPid, Turn: 7, Ended: true, Asks: []LabelAsk{
		{Kind: kind, Text: "Merge it", Subject: subject, ID: "m"},
	}})
}

func mergeInbox(f *fakeHC, m Merger) *Inbox {
	in := f.inbox()
	in.Providers = []SubjectProvider{prProvider{}}
	in.Merger = m
	return in
}

func TestMergeOffered(t *testing.T) {
	cases := []struct {
		name, writer, kind, subject string
		want                        bool
	}{
		{"dnbg merge ask about a PR", WriterDnbg, KindMerge, mergePR, true},
		{"another writer", "test", KindMerge, mergePR, false},
		{"another kind", WriterDnbg, KindCheck, mergePR, false},
		{"a URL that is not a PR", WriterDnbg, KindMerge, "https://github.com/o/r/issues/1", false},
		{"no subject", WriterDnbg, KindMerge, "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeHC(agent("t1", StateDone, 7, map[string]string{AskLabelKey: mergeLabel(t, c.writer, c.kind, c.subject)}))
			its, _, err := mergeInbox(f, &fakeMerger{}).Items(t.Context(), now)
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

func TestMergePress(t *testing.T) {
	want := ActResult{Version: ProtocolVersion, Result: ResultOK, Message: "Merged."}
	m := &fakeMerger{res: want}
	f := newFakeHC(agent("t1", StateDone, 7, map[string]string{AskLabelKey: mergeLabel(t, WriterDnbg, KindMerge, mergePR)}))
	res := mergeInbox(f, m).Act(t.Context(), Press{ItemID: id("t1", "w7", "m"), ActionID: ActMerge}, time.UnixMilli(now))
	if !reflect.DeepEqual(res, want) {
		t.Errorf("result = %+v, want the merger's %+v", res, want)
	}
	if !reflect.DeepEqual(m.urls, []string{mergePR}) {
		t.Errorf("merged %q, want %s alone", m.urls, mergePR)
	}
	if w := f.writes(); len(w) != 0 {
		t.Errorf("merge wrote %q to Herdr", w)
	}
}

func TestMergeStaleRunsNothing(t *testing.T) {
	m := &fakeMerger{}
	f := newFakeHC(agent("t1", StateDone, 7, map[string]string{AskLabelKey: mergeLabel(t, WriterDnbg, KindMerge, mergePR)}))
	res := mergeInbox(f, m).Act(t.Context(), Press{ItemID: id("t1", "w6", "m"), ActionID: ActMerge}, time.UnixMilli(now))
	if res.Result != ResultStale || len(m.urls) != 0 {
		t.Errorf("result = %+v, merged %q", res, m.urls)
	}
}

func TestMergeWithoutMerger(t *testing.T) {
	f := newFakeHC(agent("t1", StateDone, 7, map[string]string{AskLabelKey: mergeLabel(t, WriterDnbg, KindMerge, mergePR)}))
	in := f.inbox()
	in.Providers = []SubjectProvider{prProvider{}}
	if res := in.Act(t.Context(), Press{ItemID: id("t1", "w7", "m"), ActionID: ActMerge}, time.UnixMilli(now)); res.Result != ResultError {
		t.Errorf("result = %+v, want error", res)
	}
}
