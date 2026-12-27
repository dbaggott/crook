package inbox

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dbaggott/crook/core/store"
)

// awaited is an agent in no integration whose turn ended with report, and whose
// harness takes a reply to it, with its card.
func awaited(t *testing.T, f *fakeHC, report string) (store.Agent, string) {
	t.Helper()
	name := f.aloneAt(300, store.Record{Report: report, Turn: store.Stopped, Reports: 3, Listening: []store.Listener{{ID: "turn-3"}}, Session: store.Session{ID: "s"}})
	return name, ItemID(name.String(), "w7", askCardKey)
}

// hook starts what awaits the reply, and returns what gives the reply it took.
func hook(t *testing.T, f *fakeHC, name store.Agent) func() string {
	t.Helper()
	ctx, stop := context.WithCancel(t.Context())
	in, took := New(f.store, nil), make(chan string, 1)
	go func() {
		text, err := in.Listen(ctx, Reporter{agent: agent{name: name}}, func(r store.Record) string { return r.TurnListener() }, func() bool { return true })
		if err != nil {
			t.Error(err)
		}
		took <- text
	}()
	t.Cleanup(stop)
	return func() string {
		select {
		case text := <-took:
			return text
		case <-time.After(time.Second):
			stop()
			return <-took
		}
	}
}

func TestMergeTellsTheWaitingHook(t *testing.T) {
	for _, later := range []bool{false, true} {
		f := newFakeHC(t)
		// The hook takes it also while Herdr can't be read.
		f.down = errors.New("down")
		name, card := awaited(t, f, mergeReport(t, writer, KindMerge, mergePR, head1))
		in := mergeInbox(f, &fakeMerger{res: MergeResult{State: MergeDone, Base: "main"}})
		took := hook(t, f, name)
		res := in.Act(t.Context(), Press{ItemID: card, Ask: "m", ActionID: ActMerge, TellLater: later})
		if later {
			if res.Untold == "" {
				t.Fatalf("merge = %+v, want what is untold", res)
			}
			res.Result = in.Tell(t.Context(), card, res.Untold).Result
		}
		if text := took(); res.Result != ResultOK || res.Message != "Merged into main." || text != "I merged "+mergePR+"." {
			t.Errorf("merge = %+v, and the agent was told %q", res, text)
		}
	}
}

// movingMerger is a merge during which the agent starts its next turn.
type movingMerger struct {
	fakeMerger
	move func()
}

func (m *movingMerger) Merge(ctx context.Context, url string, pin MergePin, standing *Standing) (MergeResult, error) {
	m.move()
	return m.fakeMerger.Merge(ctx, url, pin, standing)
}

func TestAMergeThatOutlastsTheWaitingHookIsUntold(t *testing.T) {
	f := newFakeHC(t)
	name, card := awaited(t, f, mergeReport(t, writer, KindMerge, mergePR, head1))
	in := mergeInbox(f, &movingMerger{
		fakeMerger{res: MergeResult{State: MergeDone, Base: "main"}},
		func() { f.reportAs(name, "", writerReport(t, 8, false)); f.movesOn(name) },
	})
	res := in.Act(t.Context(), Press{ItemID: card, Ask: "m", ActionID: ActMerge})
	if res.Result != ResultOK || !strings.HasPrefix(res.Message, "Merged into main, and the agent was not told") {
		t.Errorf("merge = %+v, want ok, saying the agent was not told", res)
	}
}

// movesOn has no hook listen for the agent with name any more.
func (f *fakeHC) movesOn(name store.Agent) {
	f.t.Helper()
	if err := f.store.Update(name, func(r *store.Record, _ bool) error { r.Listening = nil; return nil }); err != nil {
		f.t.Fatal(err)
	}
}

func TestOfTwoRepliesAtOnceOneIsDelivered(t *testing.T) {
	for range 20 {
		f := newFakeHC(t)
		name, card := awaited(t, f, doneReport(t, 7))
		key := items(t, f)[0].Asks[0].Key
		took := hook(t, f, name)
		texts := []string{"red", "blue"}
		results := make([]chan ActResult, len(texts))
		for i, text := range texts {
			results[i] = make(chan ActResult, 1)
			in := New(f.store, nil)
			in.Processes = f
			go func() {
				results[i] <- in.Act(t.Context(), Press{ItemID: card, ActionID: ActReply, Answers: []Answer{{Ask: key, Text: text}}})
			}()
		}
		var delivered []string
		for i, text := range texts {
			if res := <-results[i]; res.Result == ResultOK {
				delivered = append(delivered, text)
			}
		}
		if text := took(); !slices.Equal(delivered, []string{text}) {
			t.Fatalf("said that %q were delivered, and %q was", delivered, text)
		}
	}
}

// The agent can start on a reply before the press sees that it was taken.
func TestAReplyTheAgentStartsOnAtOnceIsSent(t *testing.T) {
	f := newFakeHC(t)
	name, card := awaited(t, f, doneReport(t, 7))
	key := items(t, f)[0].Asks[0].Key
	result := make(chan ActResult, 1)
	go func() {
		in := New(f.store, nil)
		in.Processes = f
		result <- in.Act(t.Context(), Press{ItemID: card, ActionID: ActReply, Answers: []Answer{{Ask: key, Text: "x"}}})
	}()
	in := New(f.store, nil)
	for text, end := "", time.Now().Add(5*time.Second); text == ""; {
		var err error
		if text, err = in.take(name, "turn-3"); err != nil || time.Now().After(end) {
			t.Fatalf("no reply to take, %v", err)
		}
	}
	if err := in.Take(t.Context(), Reporter{agent: agent{name: name}}, func(store.Record) (Told, error) {
		return Told{Report: writerReport(t, 8, false), Turn: store.Running}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if res := <-result; res.Result != ResultOK {
		t.Errorf("the reply is %+v", res)
	}
}

// A reply that failed is not delivered later either.
func TestAReplyNothingTakesIsWithdrawn(t *testing.T) {
	for name, moves := range map[string]bool{"no hook waits": false, "the next turn starts": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFakeHC(t)
			alone, card := awaited(t, f, doneReport(t, 7))
			key := items(t, f)[0].Asks[0].Key
			result := make(chan ActResult, 1)
			go func() {
				in := New(f.store, nil)
				in.Processes = f
				result <- in.Act(t.Context(), Press{ItemID: card, ActionID: ActReply, Answers: []Answer{{Ask: key, Text: "x"}}})
			}()
			if moves {
				time.Sleep(200 * time.Millisecond)
				in := New(f.store, nil)
				if err := in.Take(t.Context(), Reporter{agent: agent{name: alone}}, func(store.Record) (Told, error) { return Told{Report: writerReport(t, 8, false)}, nil }); err != nil {
					t.Fatal(err)
				}
			}
			if res := <-result; res.Result != ResultError || !strings.Contains(res.Message, "it was not sent") {
				t.Errorf("the reply is %+v, want an error", res)
			}
			if r, _, _ := f.store.Get(alone); r.Listens("turn-3") == moves || r.Listener("turn-3") != nil && r.Listening[0].Answer != "" {
				t.Errorf("kept %+v", r)
			}
			if !moves {
				if text := hook(t, f, alone)(); text != "" {
					t.Errorf("a later hook took %q", text)
				}
			}
		})
	}
}

// Who left an answer can be gone before it took it back.
func TestAnAbandonedAnswerCountsNoLonger(t *testing.T) {
	f := newFakeHC(t)
	name, card := awaited(t, f, doneReport(t, 7))
	key := items(t, f)[0].Asks[0].Key
	if err := f.store.Update(name, func(r *store.Record, _ bool) error {
		r.Listening[0].Answer, r.Listening[0].UntilMs = "old", 1
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	took := hook(t, f, name)
	in := New(f.store, nil)
	in.Processes = f
	res := in.Act(t.Context(), Press{ItemID: card, ActionID: ActReply, Answers: []Answer{{Ask: key, Text: "new"}}})
	if text := took(); res.Result != ResultOK || text != "new" {
		t.Errorf("the reply is %+v, and the agent got %q", res, text)
	}
}

func TestOnlyWhatNoButtonAnswersPointsToTheTerminal(t *testing.T) {
	for kind, want := range map[string]bool{KindMerge: false, KindCheck: true} {
		f := newFakeHC(t)
		f.aloneAt(300, store.Record{Report: mergeReport(t, writer, kind, mergePR, ""), Turn: store.Stopped, Reports: 3})
		if text := listed(t, mergeInbox(f, &fakeMerger{}))[0].Asks[0].Text; strings.Contains(text, InTerminal) != want {
			t.Errorf("%s says %q", kind, text)
		}
	}
}

func TestTheFallbackCardSaysWhyAReportIsRefusedBesideTheLastWords(t *testing.T) {
	c := fallbackCard(reportRefused, errors.New("bad"), "Shall I?")
	if text := c.asks[0].Text; !strings.Contains(text, "not valid: bad") || !strings.HasSuffix(text, "Shall I?") {
		t.Errorf("it says %q", text)
	}
}
