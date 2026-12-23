package inbox

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/dbaggott/crook/core/store"
)

// An agent that no integration can send text to may have a harness that takes
// it from a hook which waits for one. Whoever sends leaves the text in the
// agent's record, and the hook takes it from there, each under the record's
// lock.

const (
	// ReplyWait is how long a hook waits for the operator's reply to a turn.
	ReplyWait = 24 * time.Hour
	// takeTimeout bounds how long a sent text waits for the hook to take it. The
	// card can be there before the hook waits.
	takeTimeout = 5 * time.Second
	takePoll    = 50 * time.Millisecond
	// turnEndTimeout bounds how long a hook waits for the end of its turn to be
	// kept, which another hook does beside it.
	turnEndTimeout = 10 * time.Second
	// livesPoll is how often a waiting hook looks whether its harness runs.
	livesPoll = 2 * time.Second
)

// errMovedOn is why an agent can't be given a reply to the turn it was for.
var errMovedOn = errors.New("the agent no longer waits for a reply")

// handOver has the hook that waits for a's reply take text, and fails, with
// nothing given to the agent, when none does in time.
func (in *Inbox) handOver(ctx context.Context, a agent, text string) error {
	// It is for the turn that a's record had ended.
	turn := a.record.Reports
	err := in.Store.Update(a.name, func(r *store.Record, _ bool) error {
		switch {
		case r.Reports != turn || !r.TakesReply:
			return fmt.Errorf("it was not sent, since %w", errMovedOn)
		case r.Reply != "":
			return errors.New("it was not sent, since another reply is on its way to the agent")
		}
		r.Reply, r.Replied = text, 0
		return nil
	})
	if err != nil {
		return err
	}
	timeout := time.NewTimer(takeTimeout)
	defer timeout.Stop()
	why := fmt.Errorf("nothing took it for the agent within %s; if this goes on, run `crook setup` and start the agent again", takeTimeout)
	for waiting := true; waiting; {
		if r, _, err := in.Store.Get(a.name); err == nil && r.Replied == turn {
			return nil
		} else if err == nil && r.Reports != turn {
			why = errMovedOn
			break
		}
		select {
		case <-ctx.Done():
			waiting = false
		case <-timeout.C:
			waiting = false
		case <-time.After(takePoll):
		}
	}
	taken := false
	err = in.Store.Update(a.name, func(r *store.Record, _ bool) error {
		if taken = r.Replied == turn; !taken && r.Reports == turn {
			r.Reply = ""
		}
		return nil
	})
	switch {
	case taken:
		return nil
	case err != nil:
		return fmt.Errorf("the agent may still get it: %w", err)
	}
	return fmt.Errorf("it was not sent, since %w", why)
}

// AwaitReply waits for the operator's reply to the turn that session, the one
// r shows, has just ended, and takes it. It returns an empty one when there is
// none to wait for any more: the next turn or another session started, lives
// says that the harness has ended, or ctx or ReplyWait has. In the last three
// cases the agent's card offers no reply from then on.
func (in *Inbox) AwaitReply(ctx context.Context, r Reporter, session string, lives func() bool) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, ReplyWait)
	defer cancel()
	changed := make(chan struct{}, 1)
	// What it misses, or all when it fails, the next look at lives finds.
	go in.Store.Watch(ctx, func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	})
	look := time.NewTicker(livesPoll)
	defer look.Stop()
	ended := time.Now().Add(turnEndTimeout)
	// turn is the ended one's, once it is known to have ended.
	var turn uint64
	for {
		rec, _, err := in.Store.Get(r.name)
		if err != nil {
			return "", err
		}
		awaited := rec.TakesReply && rec.Session.ID == session
		if awaited {
			turn = rec.Reports
		}
		switch {
		case ctx.Err() != nil || !lives():
			return "", in.stopReplies(r.name, turn)
		case awaited && rec.Reply != "":
			if text, err := in.takeReply(r.name, session, lives); text != "" || err != nil {
				return text, err
			}
		case !awaited && (turn != 0 || time.Now().After(ended)):
			return "", nil
		}
		select {
		case <-ctx.Done():
		case <-changed:
		case <-look.C:
		}
	}
}

// takeReply takes the reply left for the agent with name, or an empty one when
// it is there no more.
func (in *Inbox) takeReply(name store.Agent, session string, lives func() bool) (text string, err error) {
	err = in.Store.Update(name, func(r *store.Record, _ bool) error {
		if !r.TakesReply || r.Session.ID != session || !lives() {
			return nil
		}
		text = r.Reply
		if text != "" {
			r.TakesReply, r.Reply, r.Replied = false, "", r.Reports
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return text, nil
}

// stopReplies keeps that nothing takes a reply to turn of the agent with name
// any more.
func (in *Inbox) stopReplies(name store.Agent, turn uint64) error {
	return in.Store.Update(name, func(r *store.Record, _ bool) error {
		if r.Reports == turn {
			r.TakesReply, r.Reply = false, ""
		}
		return nil
	})
}
