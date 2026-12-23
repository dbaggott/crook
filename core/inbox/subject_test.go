package inbox

import (
	"context"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dbaggott/crook/core/store"
)

// fakeProvider claims URLs under https://p/ and records each Facts call. Each
// call waits until want calls have started, or a second has passed; a call
// that waits out the second sets timedOut, which only happens when the calls
// run one after another.
type fakeProvider struct {
	want     int
	mu       sync.Mutex
	urls     []string
	timedOut bool
	release  chan struct{}
}

func newFakeProvider(want int) *fakeProvider {
	return &fakeProvider{want: want, release: make(chan struct{})}
}

func (*fakeProvider) Claim(url string) (string, []Action, bool) {
	if !strings.HasPrefix(url, "https://p/") {
		return "", nil, false
	}
	return "fake", []Action{{ID: "open", Label: "Open", Kind: ActionNavigate, Target: &Target{URL: url}}}, true
}

func (p *fakeProvider) Facts(ctx context.Context, url string) []Fact {
	p.mu.Lock()
	p.urls = append(p.urls, url)
	if len(p.urls) == p.want {
		close(p.release)
	}
	p.mu.Unlock()
	if d, ok := ctx.Deadline(); !ok || time.Until(d) > FactsTimeout {
		return []Fact{{Name: "deadline", Value: "missing"}}
	}
	select {
	case <-p.release:
	case <-time.After(time.Second):
		p.mu.Lock()
		p.timedOut = true
		p.mu.Unlock()
	}
	return []Fact{{Name: "url", Value: url}}
}

func subjectReport(t *testing.T, turn uint64, subjects ...string) string {
	t.Helper()
	l := Report{Version: ReportVersion, Writer: "test", Turn: turn, Ended: true}
	for i, s := range subjects {
		l.Asks = append(l.Asks, ReportAsk{Kind: KindCheck, Text: "look", Subject: s, ID: "s" + strconv.Itoa(i)})
	}
	return reportJSON(t, l)
}

// ls reads each distinct claimed URL's facts once, all at the same time,
// under one deadline, and none for an unclaimed URL or a hidden card.
func TestItemsFetchFactsOncePerURL(t *testing.T) {
	l, err := ParseReport(subjectReport(t, 4, "https://p/hidden"))
	if err != nil {
		t.Fatal(err)
	}
	f := newFakeHC(t,
		inTerm("t1", StateDone, 7, subjectReport(t, 7, "https://p/a", "https://p/b", "https://other/c")),
		inTerm("t2", StateIdle, 4, subjectReport(t, 4, "https://p/hidden")),
	)
	if err := f.store.Update(f.nameOf("t2"), func(r *store.Record, _ bool) error {
		r.Dismissed = RequestID(nameAt("t2"), 4) + ":" + AsksDigest(l.Asks)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	p := newFakeProvider(2)
	in := f.inbox()
	in.Providers = []SubjectProvider{p}
	its := withFacts(t, in)
	if len(its) != 1 || len(its[0].Asks) != 3 {
		t.Fatalf("items = %+v, want t1's with three asks", its)
	}
	sort.Strings(p.urls)
	if want := []string{"https://p/a", "https://p/b"}; !reflect.DeepEqual(p.urls, want) {
		t.Errorf("Facts calls = %v, want %v", p.urls, want)
	}
	if p.timedOut {
		t.Error("Facts calls ran one after another")
	}
	for _, a := range its[0].Asks {
		url := a.Subject.URL
		if strings.HasPrefix(url, "https://p/") {
			want := []Fact{{Name: "url", Value: url}}
			if a.Subject.Kind != "fake" || !reflect.DeepEqual(a.Subject.Facts, want) {
				t.Errorf("%s: subject = %+v, want kind fake and facts %v", a.Key, a.Subject, want)
			}
			if got := actionIDs(a.Actions); !reflect.DeepEqual(got, []string{"open"}) {
				t.Errorf("%s: actions = %v, want the provider's open", a.Key, got)
			}
		} else if a.Subject.Kind != "" || a.Subject.Facts != nil || len(a.Actions) != 0 {
			t.Errorf("%s: unclaimed subject = %+v, actions %+v", a.Key, a.Subject, a.Actions)
		}
	}
}

// Facts are put on a copy, so that a server can keep the cards without them.
func TestWithReadingsLeavesItsItems(t *testing.T) {
	f := newFakeHC(t, inTerm("t1", StateDone, 7, subjectReport(t, 7, "https://p/a", "https://p/b")))
	in := f.inbox()
	in.Providers = []SubjectProvider{newFakeProvider(1)}
	its := listed(t, in)
	refs := Subjects(its)
	if len(refs) != 2 {
		t.Fatalf("subjects = %+v, want two", refs)
	}
	got := WithReadings(its, in.Read(t.Context(), refs[:1]))
	if got[0].Asks[0].Subject.Facts == nil || got[0].Asks[1].Subject.Facts != nil {
		t.Errorf("asks = %+v, want facts on the first alone", got[0].Asks)
	}
	if its[0].Asks[0].Subject.Facts != nil {
		t.Error("the items given were changed")
	}
}

// A press recomputes its item with subjects claimed, so it sees their kind
// and actions, but reads no facts.
func TestActReadsNoFacts(t *testing.T) {
	f := newFakeHC(t, inTerm("t1", StateDone, 7, subjectReport(t, 7, "https://p/a")))
	p := newFakeProvider(1)
	in := f.inbox()
	in.Providers = []SubjectProvider{p}
	if res := in.Act(t.Context(), Press{ItemID: id("t1", "w7", askCardKey), Ask: "s0", ActionID: "open"}); res.Result != ResultError || !strings.Contains(res.Message, "navigate") {
		t.Errorf("open = %+v, want the navigate refusal, which means the press saw the provider's action", res)
	}
	if res := in.Act(t.Context(), Press{ItemID: id("t1", "w7", askCardKey), ActionID: ActDismiss}); res.Result != ResultOK {
		t.Fatalf("dismiss = %+v", res)
	}
	if len(p.urls) != 0 {
		t.Errorf("act read facts for %v", p.urls)
	}
}
