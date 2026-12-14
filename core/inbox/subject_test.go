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
	return "fake", []Action{{ID: "open", Label: "Open", Kind: ActionNavigate, Scope: ScopeItem, Target: &Target{URL: url}}}, true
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

func subjectLabel(t *testing.T, turn uint64, subjects ...string) string {
	t.Helper()
	l := AskLabel{Version: 1, Writer: "test", Pid: agentPid, Turn: turn, Ended: true}
	for i, s := range subjects {
		l.Asks = append(l.Asks, LabelAsk{Kind: KindCheck, Text: "look", Subject: s, ID: "s" + strconv.Itoa(i)})
	}
	return labelJSON(t, l)
}

// ls reads each distinct claimed URL's facts once, all at the same time,
// under one deadline, and none for an unclaimed URL or a hidden item.
func TestItemsFetchFactsOncePerURL(t *testing.T) {
	hidden := map[string]string{
		AskLabelKey: subjectLabel(t, 4, "https://p/a", "https://p/hidden"),
		HiddenKey:   `{"pid":100,"dismissed":{"s1":"w4"}}`,
	}
	f := newFakeHC(
		agent("t1", StateDone, 7, map[string]string{AskLabelKey: subjectLabel(t, 7, "https://p/a", "https://p/b", "https://other/c")}),
		agent("t2", StateIdle, 4, hidden),
	)
	p := newFakeProvider(2)
	in := f.inbox()
	in.Providers = []SubjectProvider{p}
	its, errs, err := in.Items(t.Context(), now)
	if err != nil || len(errs) != 0 {
		t.Fatalf("Items: %v %v", err, errs)
	}
	sort.Strings(p.urls)
	if want := []string{"https://p/a", "https://p/b"}; !reflect.DeepEqual(p.urls, want) {
		t.Errorf("Facts calls = %v, want %v", p.urls, want)
	}
	if p.timedOut {
		t.Error("Facts calls ran one after another")
	}
	for _, it := range its {
		url := it.Subject.URL
		if strings.HasPrefix(url, "https://p/") {
			want := []Fact{{Name: "url", Value: url}}
			if it.Subject.Kind != "fake" || !reflect.DeepEqual(it.Subject.Facts, want) {
				t.Errorf("%s: subject = %+v, want kind fake and facts %v", it.ID, it.Subject, want)
			}
			if last := it.Actions[len(it.Actions)-1]; last.ID != "open" {
				t.Errorf("%s: actions = %+v, want the provider's open last", it.ID, it.Actions)
			}
		} else if it.Subject.Kind != "" || it.Subject.Facts != nil {
			t.Errorf("%s: unclaimed subject = %+v", it.ID, it.Subject)
		}
	}
}

// A press recomputes its item with subjects claimed, so it sees their kind
// and actions, but reads no facts.
func TestActReadsNoFacts(t *testing.T) {
	f := newFakeHC(agent("t1", StateDone, 7, map[string]string{AskLabelKey: subjectLabel(t, 7, "https://p/a")}))
	p := newFakeProvider(1)
	in := f.inbox()
	in.Providers = []SubjectProvider{p}
	if res := in.Act(t.Context(), Press{ItemID: id("t1", "w7", "s0"), ActionID: "open"}, time.UnixMilli(now)); res.Result != ResultError || !strings.Contains(res.Message, "navigate") {
		t.Errorf("open = %+v, want the navigate refusal, which means the press saw the provider's action", res)
	}
	if res := in.Act(t.Context(), Press{ItemID: id("t1", "w7", "s0"), ActionID: ActDismiss}, time.UnixMilli(now)); res.Result != ResultOK {
		t.Fatalf("dismiss = %+v", res)
	}
	if len(p.urls) != 0 {
		t.Errorf("act read facts for %v", p.urls)
	}
}
