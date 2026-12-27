package inbox

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/dbaggott/crook/core/store"
)

// An agent in no integration can be answered while a hook of its harness
// listens for the answer. Whoever answers leaves it in the agent's record, and
// the hook takes it from there, each under the record's lock. Where a window of
// the harness listens instead, it is given the answer directly (window.go).

const (
	// ListenFor is how long a hook listens for an answer.
	ListenFor = 24 * time.Hour
	// takeTimeout bounds how long an answer waits for the hook to take it. The
	// card can be there before the hook listens.
	takeTimeout = 5 * time.Second
	takePoll    = 50 * time.Millisecond
	// listenTimeout bounds how long a hook waits for the record to have what it
	// listens for, which another hook may write beside it.
	listenTimeout = 10 * time.Second
	// livesPoll is how often a listening hook looks whether its harness runs.
	livesPoll = 2 * time.Second
)

// errMovedOn is why an agent can't be given an answer.
var errMovedOn = errors.New("the agent no longer waits for it")

// Verdict is the operator's answer to a prompt, as the hook that listens for it
// takes it.
type Verdict struct {
	// Allow is whether what a permission is asked for may run, and Why what the
	// agent is told when it may not.
	Allow bool   `json:"allow"`
	Why   string `json:"why,omitempty"`
	// Answers are those to a prompt of questions, by the question's text.
	Answers map[string]string `json:"answers,omitempty"`
	// Chosen are the same, for each question in order all that it got.
	Chosen [][]string `json:"chosen,omitempty"`
}

// send gives text to an agent that can take it.
func (in *Inbox) send(ctx context.Context, a agent, text string) error {
	if a.in != nil {
		return a.terminal().Send(ctx, a.seen, text)
	}
	if a.pane == nil || a.record.Listens(a.record.TurnListener()) {
		return in.give(ctx, a.name, a.record.TurnListener(), text)
	}
	return in.sendInPane(ctx, a, text)
}

// errPrompted is why a text is not typed, which would answer the prompt.
var errPrompted = errors.New("it was not sent, since the agent's terminal shows a prompt")

// sendInPane gives text to an agent in its tmux pane, where tmux knows of
// nothing else that would take it: a prompt, or an editor that the operator
// opened in the agent. Of two replies to one turn it sends the first.
func (in *Inbox) sendInPane(ctx context.Context, a agent, text string) error {
	// Neither the hooks nor the screen reader know of every prompt.
	if len(a.record.Waiting) > 0 {
		return errPrompted
	}
	screen, err := a.pane.Screen(ctx, a.seen)
	if err != nil {
		return fmt.Errorf("it was not sent, since the agent's tmux pane could not be read: %w", err)
	}
	if layout := harnessOf(a.harness()).picker(); layout != nil {
		if _, asks := layout.scan(screen); asks {
			return errPrompted
		}
	}
	if a.record.Turn != store.Stopped {
		return a.pane.Send(ctx, a.seen, text)
	}
	if busy, err := in.busySinceTurn(ctx, a); err != nil {
		return fmt.Errorf("it was not sent, since %w", err)
	} else if busy {
		return errors.New("it was not sent, since something was started in the agent after its turn, such as an editor, which still runs; look in its terminal")
	}
	id := a.record.TurnListener()
	err = in.Store.Update(a.name, func(r *store.Record, _ bool) error {
		if r.Reports != a.record.Reports || r.Listener(id) != nil {
			return fmt.Errorf("it was not sent, since %w", errMovedOn)
		}
		r.Listening = append(r.Listening, store.Listener{ID: id, Answer: text, Taken: true})
		return nil
	})
	if err != nil {
		return err
	}
	if err := a.pane.Send(ctx, a.seen, text); err != nil {
		_ = in.Store.Update(a.name, func(r *store.Record, _ bool) error { r.StopListening(id); return nil })
		return err
	}
	return nil
}

// give has what listens at id take answer, and fails, with nothing given to the
// agent, when it does not in time, unless the error says otherwise.
func (in *Inbox) give(ctx context.Context, name store.Agent, id, answer string) error {
	r, _, err := in.Store.Get(name)
	if err != nil {
		return err
	}
	if l := r.Listener(id); l != nil && l.Window != "" {
		return in.giveWindow(ctx, name, *l, answer)
	}
	err = in.Store.Update(name, func(r *store.Record, _ bool) error {
		l := r.Listener(id)
		switch {
		case l == nil || l.Taken:
			return fmt.Errorf("it was not sent, since %w", errMovedOn)
		case l.Holds():
			return errors.New("it was not sent, since another answer is on its way to the agent")
		}
		// Past the wait, so that it is this function that takes it back.
		l.Answer, l.UntilMs = answer, time.Now().Add(2*takeTimeout).UnixMilli()
		return nil
	})
	if err != nil {
		return err
	}
	timeout := time.NewTimer(takeTimeout)
	defer timeout.Stop()
	for waiting := true; waiting; {
		if r, _, err := in.Store.Get(name); err == nil {
			if l := r.Listener(id); l == nil || l.Taken {
				break
			}
		}
		select {
		case <-ctx.Done():
			waiting = false
		case <-timeout.C:
			waiting = false
		case <-time.After(takePoll):
		}
	}
	why := error(nil)
	err = in.Store.Update(name, func(r *store.Record, _ bool) error {
		switch l := r.Listener(id); {
		case l == nil:
			why = errMovedOn
		case !l.Taken:
			l.Answer = ""
			why = fmt.Errorf("nothing took it for the agent within %s; if this goes on, run `crook setup` and start the agent again", takeTimeout)
		}
		return nil
	})
	switch {
	case err != nil:
		return fmt.Errorf("the agent may still get it: %w", err)
	case why != nil:
		return fmt.Errorf("it was not sent, since %w", why)
	}
	return nil
}

// Listen waits for an answer to what the agent r waits on, and takes it. which
// says where it listens, once the agent's record has that, and is empty until
// then. It returns an empty answer when there is none to wait for any more: the
// agent moved on, lives says that its harness has ended, or ctx or ListenFor
// has.
func (in *Inbox) Listen(ctx context.Context, r Reporter, which func(store.Record) string, lives func() bool) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, ListenFor)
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
	began, id := time.Now(), ""
	for {
		rec, _, err := in.Store.Get(r.name)
		if err != nil {
			return "", err
		}
		l, starting := rec.Listener(id), time.Since(began) < listenTimeout
		if l == nil && starting {
			// The one it found may be of the turn before.
			if now := which(rec); now != id {
				id, l = now, rec.Listener(now)
			}
		}
		switch {
		case ctx.Err() != nil || !lives():
			// The harness stops a hook whose prompt was refused. One that only
			// waited long enough leaves the prompt waiting.
			return "", in.stopListening(ctx, r, id, !errors.Is(ctx.Err(), context.DeadlineExceeded))
		case l == nil && id == "" && starting:
		case l == nil || l.Taken:
			return "", nil
		case l.Holds():
			if answer, err := in.take(r.name, id); answer != "" || err != nil {
				return answer, err
			}
		}
		select {
		case <-ctx.Done():
		case <-changed:
		case <-look.C:
		}
	}
}

// take takes the answer left at id, or an empty one when it is there no more. A
// prompt that got one waits no longer.
func (in *Inbox) take(name store.Agent, id string) (answer string, err error) {
	err = in.Store.Update(name, func(r *store.Record, _ bool) error {
		if l := r.Listener(id); l != nil && l.Holds() {
			answer, l.Taken = l.Answer, true
			r.Waiting = without(r.Waiting, id)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return answer, nil
}

// stopListening keeps that no hook listens at id any more, and when over is
// set, that the prompt there waits no longer either.
func (in *Inbox) stopListening(ctx context.Context, r Reporter, id string, over bool) error {
	if id == "" {
		return nil
	}
	err := in.Store.Update(r.name, func(rec *store.Record, _ bool) error {
		rec.StopListening(id)
		if over {
			rec.Waiting = without(rec.Waiting, id)
		}
		return nil
	})
	in.changed(context.WithoutCancel(ctx), r.agent)
	return err
}

func without(waiting []store.Waiting, id string) []store.Waiting {
	var out []store.Waiting
	for _, w := range waiting {
		if w.ID != id {
			out = append(out, w)
		}
	}
	return out
}

// PromptAsked keeps that the harness of r is about to show the prompt w, for
// which a hook listens when listened is set. It has no card until
// PromptsWait says that it waits.
func (in *Inbox) PromptAsked(r Reporter, w store.Waiting, listened bool) error {
	return in.Store.Update(r.name, func(rec *store.Record, exists bool) error {
		if !exists {
			*rec = r.first()
		}
		rec.Waiting = append(rec.Waiting, w)
		if listened {
			rec.Listening = append(rec.Listening, store.Listener{ID: w.ID})
		}
		return nil
	})
}

// PromptsWait keeps that the operator has left the prompts of r that these holds
// for unanswered for a while.
func (in *Inbox) PromptsWait(r Reporter, these func(store.Waiting) bool) error {
	return in.Store.Update(r.name, func(rec *store.Record, _ bool) error {
		for i := range rec.Waiting {
			if these(rec.Waiting[i]) {
				rec.Waiting[i].Shown = true
			}
		}
		return nil
	})
}

// PromptsAre keeps that waiting are all the prompts of r that wait, and
// listening what listens for answers to them.
func (in *Inbox) PromptsAre(r Reporter, waiting []store.Waiting, listening []store.Listener) error {
	return in.Store.Update(r.name, func(rec *store.Record, exists bool) error {
		if !exists {
			*rec = r.first()
		}
		for _, w := range rec.Waiting {
			rec.StopListening(w.ID)
		}
		rec.Waiting, rec.Listening = waiting, append(rec.Listening, listening...)
		return nil
	})
}

// Prompt returns the prompt of r with id as it is now, or false once it waits no
// longer.
func (in *Inbox) Prompt(r Reporter, id string) (store.Waiting, bool, error) {
	rec, _, err := in.Store.Get(r.name)
	if err != nil {
		return store.Waiting{}, false, err
	}
	for _, w := range rec.Waiting {
		if w.ID == id {
			return w, true, nil
		}
	}
	return store.Waiting{}, false, nil
}

// PromptsOver keeps that the prompts of r that over holds for wait no longer.
func (in *Inbox) PromptsOver(r Reporter, over func(store.Waiting) bool) error {
	return in.Store.Update(r.name, func(rec *store.Record, _ bool) error {
		rec.Settle(over)
		return nil
	})
}

// PromptShows keeps that the harness of r is about to show the prompt with id,
// subagent's unless that is empty, and that what the agent said before it is not
// read yet.
func (in *Inbox) PromptShows(r Reporter, id, subagent string) error {
	return in.Store.Update(r.name, func(rec *store.Record, exists bool) error {
		if !exists {
			*rec = r.first()
		}
		rec.Preludes = slices.DeleteFunc(rec.Preludes, func(p store.Prelude) bool { return p.Subagent == subagent })
		rec.Preludes = append(rec.Preludes, store.Prelude{Prompt: id, Subagent: subagent})
		return nil
	})
}

// PromptExplained keeps said, all that the agent r said before the prompt with
// id, unless another of its own has followed or that one is over.
func (in *Inbox) PromptExplained(ctx context.Context, r Reporter, id, said string) error {
	kept := false
	err := in.Store.Update(r.name, func(rec *store.Record, _ bool) error {
		p, _ := rec.Prelude()
		if kept = p != nil && p.Prompt == id; kept {
			p.Said, p.Read = cutContext(said), true
		}
		return nil
	})
	if err == nil && kept {
		in.changed(ctx, r.agent)
	}
	return err
}

// Waits reports whether a prompt may wait in the process with pid, by its
// record alone.
func (in *Inbox) Waits(pid int) bool {
	records, _ := in.Store.All()
	for a, r := range records {
		if a.Pid == pid && (len(r.Waiting) > 0 || len(r.Preludes) > 0) {
			return true
		}
	}
	return false
}

// answerPrompt gives what listens at a's prompt what the press of action on
// item says, and returns what to tell the operator, if anything.
func (in *Inbox) answerPrompt(ctx context.Context, a agent, item Item, action Action, p Press) (said string, err error) {
	at, name := time.Now(), a.name.String()
	e := store.Event{TimeMs: at.UnixMilli(), Kind: store.EventPressed, Button: action.Label}
	var v Verdict
	id := p.Ask
	if action.ID == ActAnswer {
		given, err := promptAnswers(item, p.Answers)
		if err != nil {
			return "", err
		}
		v.Allow, v.Answers = true, map[string]string{}
		for i, g := range given {
			// Claude Code joins several answers so.
			v.Answers[item.prompt[i].Text] = g.joined(item.Asks[i], ", ")
			v.Chosen = append(v.Chosen, g.parts(item.Asks[i]))
		}
		id, e.Decision, e.Answers = item.listener, promptID(name, promptKey(Prompt{ID: item.promptID})), loggedAnswers(item.Asks, given)
	} else {
		v.Allow, v.Why = strings.HasPrefix(action.ID, optionAllow), p.Text
		e.Decision = promptID(name, id)
		ask := *item.ask(id)
		item.Asks = []Ask{ask}
		e.Answers = []store.LoggedAnswer{{Ask: ask.Text, Text: cmp.Or(p.Text, action.Label)}}
		if !v.Allow && inWindow(a.record, id) {
			if refusedWith(a.record, id) {
				said = "Denied, and OpenCode refused the agent's other waiting permissions with it."
			}
		} else if !v.Allow {
			// "Yes" in the terminal reaches no hook, so crook can't tell that it
			// came first.
			said = "Denied, unless it was already allowed in the terminal."
		}
	}
	data, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	if err := in.give(ctx, a.name, id, string(data)); err != nil {
		return "", err
	}
	if inWindow(a.record, id) {
		in.logPress(a, item, at, action.Label, e.Answers, store.Event{})
		return said, nil
	}
	in.Store.Log(e)
	return said, nil
}
