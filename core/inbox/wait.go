package inbox

import (
	"context"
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
	state, is, err := readReport(a.record)
	if _, asks := is.unanswered(); err != nil || !asks {
		return 0
	}
	if repeats(a.record, last) {
		return last.WaitsUntilMs
	}
	if state != reportEnded {
		return 0
	}
	return in.waitUntil(in.item(a, WriterTurn(is.Turn), turnCard(a.record, is)), now)
}

// suggestsBefore is how long before its time is up a card still takes
// suggestions: later, a surface may show it before they are written.
const suggestsBefore = time.Second

// repeats reports whether the asks that wait by now, the record after last,
// waited by last already: they belong to the same request, or a writer that
// names none gave the same ones again.
func repeats(now, last store.Record) bool {
	_, was, wasErr := readReport(last)
	_, is, err := readReport(now)
	_, had := was.unanswered()
	_, has := is.unanswered()
	return err == nil && wasErr == nil && had && has &&
		(goesOn(was, is) || was.Ended && AsksDigest(was.Asks) == AsksDigest(is.Asks))
}

// suggestedAfter are the replies suggested to the asks in now, which are those
// in last while it repeats the same asks.
func suggestedAfter(now, last store.Record) [][]string {
	_, was, _ := readReport(last)
	_, is, _ := readReport(now)
	if !repeats(now, last) || AsksDigest(was.waiting()) != AsksDigest(is.waiting()) {
		return nil
	}
	return last.Suggested
}

// EndWait has item shown, if it is still what its agent asks and waits for the
// assistant, with the replies suggested to its asks, by their keys. It reports
// whether the card shows those: one that may be shown already doesn't change.
func (in *Inbox) EndWait(ctx context.Context, item Item, replies map[string][]string) (suggested bool, err error) {
	if item.waitsUntilMs == 0 {
		return false, nil
	}
	name, _, _, err := ParseItemID(item.ID)
	if err != nil {
		return false, err
	}
	if id, ok := decisionOf(name); ok {
		if !item.WaitsPast(time.Now().Add(suggestsBefore)) {
			replies = nil
		}
		ended, err := in.Store.EndWait(id, replies[decisionKey])
		if err != nil {
			return false, err
		}
		if d, err := in.Store.Decision(id, time.Now()); err == nil {
			in.changed(ctx, in.asker(ctx, d))
		}
		return ended && len(replies) > 0, nil
	}
	ended, err := in.waitTo(name, item, func(r *store.Record) {
		_, rep, _ := readReport(*r)
		if len(replies) > 0 && AsksDigest(rep.waiting()) == item.Digest && waits(r.WaitsUntilMs, time.Now().Add(suggestsBefore)) {
			suggested, r.Suggested = true, nil
			for _, a := range item.Asks {
				r.Suggested = append(r.Suggested, replies[a.Key])
			}
		}
		r.WaitsUntilMs = 0
	})
	if ended && err == nil {
		// One that can't be read is in no integration that could be told.
		a, _ := in.find(ctx, name)
		in.changed(ctx, a)
	}
	return suggested && err == nil, err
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
	_, err = in.waitTo(name, item, func(r *store.Record) {
		if now := time.Now(); waits(r.WaitsUntilMs, now) {
			r.WaitsUntilMs = max(r.WaitsUntilMs, now.Add(startsWithin).UnixMilli())
		}
	})
	return err
}

// waitTo has to change until when item waits in its agent's record, if it is
// still what the agent with name asks, and reports whether that is another time.
func (in *Inbox) waitTo(name store.Agent, item Item, to func(*store.Record)) (changed bool, err error) {
	err = in.Store.Update(name, func(r *store.Record, _ bool) error {
		_, rep, _ := readReport(*r)
		if request, asks := rep.unanswered(); asks && RequestID(name.String(), request) == item.Request {
			was := r.WaitsUntilMs
			to(r)
			changed = r.WaitsUntilMs != was
		}
		return nil
	})
	return changed, err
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
