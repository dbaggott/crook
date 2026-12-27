package inbox

import (
	"context"
	"slices"
	"time"

	"github.com/dbaggott/crook/core/store"
)

// MaxWait is the longest that a card can wait for the operator's assistant. A
// time further away is of a clock that was set back, and holds nothing.
const MaxWait = 10 * time.Minute

// waits reports whether what is shown at untilMs at the latest still waits for
// the assistant.
func waits(untilMs int64, now time.Time) bool {
	left := untilMs - now.UnixMilli()
	return left > 0 && left <= MaxWait.Milliseconds()
}

// waitUntil is until when item, asked now, waits, or 0 when it doesn't.
func (in *Inbox) waitUntil(item Item, now time.Time) int64 {
	if in.WaitFor == nil {
		return 0
	}
	if d := in.WaitFor(item); d > 0 {
		return now.Add(d).UnixMilli()
	}
	return 0
}

// waitAfter is until when the asks in a's record wait, which it had after last.
// Asks that an agent repeats don't wait anew, nor do those already shown.
func (in *Inbox) waitAfter(a agent, last store.Record, now time.Time) int64 {
	_, was, wasErr := readReport(last)
	state, is, err := readReport(a.record)
	if _, asks := is.unanswered(); err != nil || !asks {
		return 0
	}
	if _, had := was.unanswered(); wasErr == nil && had &&
		(goesOn(was, is) || was.Ended && AsksDigest(was.Asks) == AsksDigest(is.Asks)) {
		return last.WaitsUntilMs
	}
	if state != reportEnded {
		return 0
	}
	return in.waitUntil(in.item(a, WriterTurn(is.Turn), turnCard(a.record, is)), now)
}

// EndWait has item shown, if it is still what its agent asks and waits for the
// assistant.
func (in *Inbox) EndWait(ctx context.Context, item Item) error {
	if item.waitsUntilMs == 0 {
		return nil
	}
	name, _, _, err := ParseItemID(item.ID)
	if err != nil {
		return err
	}
	if id, ok := decisionOf(name); ok {
		if err := in.Store.EndWait(id); err != nil {
			return err
		}
		if d, err := in.Store.Decision(id, time.Now()); err == nil {
			in.changed(ctx, in.asker(ctx, d))
		}
		return nil
	}
	ended, err := in.waitTo(name, item, func(int64) int64 { return 0 })
	if ended && err == nil {
		// One that can't be read is in no integration that could be told.
		a, _ := in.find(ctx, name)
		in.changed(ctx, a)
	}
	return err
}

// startsWithin is how long an agent that was answered may take to start its
// turn, which takes its card away.
const startsWithin = 10 * time.Second

// Answered keeps item, which the assistant settled while it still waited, from
// being shown before its agent has had time to go on.
func (in *Inbox) Answered(item Item) error {
	name, _, _, err := ParseItemID(item.ID)
	if err != nil {
		return err
	}
	if _, ok := decisionOf(name); ok {
		return nil
	}
	_, err = in.waitTo(name, item, func(until int64) int64 {
		now := time.Now()
		if !waits(until, now) {
			return until
		}
		return max(until, now.Add(startsWithin).UnixMilli())
	})
	return err
}

// waitTo changes until when item waits, if it is still what the agent with name
// asks, and reports whether that is another time.
func (in *Inbox) waitTo(name store.Agent, item Item, to func(until int64) int64) (changed bool, err error) {
	err = in.Store.Update(name, func(r *store.Record, _ bool) error {
		_, rep, _ := readReport(*r)
		if request, asks := rep.unanswered(); asks && RequestID(name.String(), request) == item.Request {
			was := r.WaitsUntilMs
			r.WaitsUntilMs = to(was)
			changed = r.WaitsUntilMs != was
		}
		return nil
	})
	return changed, err
}

// AnyWaits reports whether an ask waits for the assistant, by what the store
// alone has. One that can't be read counts for none.
func (in *Inbox) AnyWaits(now time.Time) bool {
	records, _ := in.Store.All()
	for _, r := range records {
		if waits(r.WaitsUntilMs, now) {
			return true
		}
	}
	asked, _, _ := in.Store.OpenDecisions(now)
	return slices.ContainsFunc(asked, func(d store.Decision) bool { return waits(d.WaitsUntilMs, now) })
}

// WaitsPast reports whether item would still wait for the assistant at t.
func (it Item) WaitsPast(t time.Time) bool { return waits(it.waitsUntilMs, t) }

// NextShown is when the first of the cards that wait is shown at the latest, or
// the zero time when none waits.
func (l Listing) NextShown() time.Time {
	var next time.Time
	for _, it := range l.Waiting {
		if at := time.UnixMilli(it.waitsUntilMs); next.IsZero() || at.Before(next) {
			next = at
		}
	}
	return next
}
