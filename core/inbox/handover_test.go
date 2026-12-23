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
	name := f.aloneAt(300, store.Record{Report: report, Turn: store.Stopped, Reports: 3, TakesReply: true, Session: store.Session{ID: "s"}})
	return name, ItemID(name.String(), "w7", askCardKey)
}

// hook starts what awaits the reply, and returns what gives the reply it took.
func hook(t *testing.T, f *fakeHC, name store.Agent) func() string {
	t.Helper()
	ctx, stop := context.WithCancel(t.Context())
	in, took := New(f.store, nil), make(chan string, 1)
	go func() {
		text, err := in.AwaitReply(ctx, Reporter{agent{name: name}}, "s", func() bool { return true })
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

func (m *movingMerger) Merge(ctx context.Context, url string, pin MergePin) (MergeResult, error) {
	m.move()
	return m.fakeMerger.Merge(ctx, url, pin)
}

func TestAMergeThatOutlastsTheWaitingHookIsUntold(t *testing.T) {
	f := newFakeHC(t)
	name, card := awaited(t, f, mergeReport(t, writer, KindMerge, mergePR, head1))
	in := mergeInbox(f, &movingMerger{
		fakeMerger{res: MergeResult{State: MergeDone, Base: "main"}},
		func() { f.reportAs(name, "", writerReport(t, 8, false)); f.takes(name, false) },
	})
	res := in.Act(t.Context(), Press{ItemID: card, Ask: "m", ActionID: ActMerge})
	if res.Result != ResultOK || !strings.HasPrefix(res.Message, "Merged into main, and the agent was not told") {
		t.Errorf("merge = %+v, want ok, saying the agent was not told", res)
	}
}

// takes sets whether a hook takes a reply for the agent with name.
func (f *fakeHC) takes(name store.Agent, takes bool) {
	f.t.Helper()
	if err := f.store.Update(name, func(r *store.Record, _ bool) error { r.TakesReply = takes; return nil }); err != nil {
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
				if err := in.Take(t.Context(), Reporter{agent{name: alone}}, func(store.Record) (Told, error) { return Told{Report: writerReport(t, 8, false)}, nil }); err != nil {
					t.Fatal(err)
				}
			}
			if res := <-result; res.Result != ResultError || !strings.Contains(res.Message, "it was not sent") {
				t.Errorf("the reply is %+v, want an error", res)
			}
			if r, _, _ := f.store.Get(alone); r.Reply != "" || r.TakesReply == moves {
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
