package inbox

import (
	"context"
	"testing"
	"time"

	"github.com/dbaggott/crook/core/store"
)

func TestOutsideMarksTheCardsHerdrTellsNothingOf(t *testing.T) {
	const pid = 300
	f := newFakeHC(t, askingTerm())
	in := f.inbox()
	items(t, f)
	mark := func() string {
		t.Helper()
		m, err := in.Outside(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	last := mark()
	step := func(what string, changes bool, do func()) {
		t.Helper()
		do()
		now := mark()
		if (now != last) != changes {
			t.Errorf("%s: the mark changed: %v, want %v", what, now != last, changes)
		}
		last = now
	}
	decide := func(d store.Decision) string {
		t.Helper()
		id, err := in.Store.Ask(d, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	inHerdr := store.Asker{Agent: f.nameOf("t1").String(), Integration: "herdr"}

	step("an agent in Herdr reports", false, func() {
		f.report("t1", `{"version":8,"writer":"w","time":2,"turn":8,"ended":true,"asks":[{"kind":"check","text":"Again"}]}`)
	})
	step("an agent in Herdr asks a decision", false, func() { decide(store.Decision{Question: "Red?", About: "it", Asker: inHerdr}) })
	step("an agent outside starts its turn", false, func() {
		f.aloneAt(pid, store.Record{Report: writerReport(t, 7, false), Turn: store.Running, Reports: 1})
	})
	step("it ends its turn", true, func() {
		f.aloneAt(pid, store.Record{Report: doneReport(t, 7), Turn: store.Stopped, Reports: 2})
	})
	step("nothing happens", false, func() {})
	waiting := store.Record{Report: doneReport(t, 7), Turn: store.Stopped, Reports: 2, WaitsUntilMs: time.Now().Add(time.Minute).UnixMilli()}
	step("its card waits for the assistant", true, func() { f.aloneAt(pid, waiting) })
	waiting.Turn, waiting.Message = store.Failed, "it broke"
	step("it fails meanwhile", true, func() { f.aloneAt(pid, waiting) })
	step("its process ends", true, func() { f.running[pid] = false })
	var id string
	step("a decision is asked outside", true, func() { id = decide(store.Decision{Question: "Blue?", About: "it"}) })
	step("it is answered", true, func() {
		if err := in.Store.Settle(id, store.Settlement{State: store.Answered, Answer: "Yes", SettledBy: store.ByOperator}, time.Now()); err != nil {
			t.Fatal(err)
		}
	})
	for name, until := range map[string]int64{"is shown at once": 0, "has waited its time": time.Now().UnixMilli()} {
		wait := func(until int64) {
			t.Helper()
			if err := in.Store.Update(f.nameOf("t1"), func(r *store.Record, _ bool) error { r.WaitsUntilMs = until; return nil }); err != nil {
				t.Fatal(err)
			}
		}
		step("a card in Herdr waits for the assistant", true, func() { wait(time.Now().Add(time.Minute).UnixMilli()) })
		step("it "+name, true, func() { wait(until) })
	}
	step("the agent in Herdr with a decision ends", true, func() { f.exit(f.terms["t1"]) })
}

func TestAwaitOutside(t *testing.T) {
	f := newFakeHC(t)
	in := f.inbox()
	was, err := in.AwaitOutside(t.Context(), "")
	if err != nil || was == "" {
		t.Fatalf("the first mark = %q, %v", was, err)
	}
	soon, stop := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer stop()
	if now, err := in.AwaitOutside(soon, was); now != was || err != nil {
		t.Errorf("with nothing changed = %q, %v, want %q", now, err, was)
	}
	got := make(chan string, 1)
	go func() {
		now, _ := in.AwaitOutside(t.Context(), was)
		got <- now
	}()
	f.aloneAt(300, store.Record{Report: doneReport(t, 7), Turn: store.Stopped, Reports: 1})
	select {
	case now := <-got:
		if now == was {
			t.Error("it ended with nothing changed")
		}
	case <-time.After(10 * time.Second):
		t.Error("it did not see the card")
	}
}
