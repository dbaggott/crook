package inbox

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/dbaggott/crook/core/herdr"
)

// Press is one button press: an action on an item, with the operator's input.
type Press struct {
	ItemID   string
	ActionID string
	// Ask is the key of the ask whose button it is, empty for a button of the
	// card.
	Ask string
	// Text is the text of an action whose input is InputText.
	Text string
	// Answers are those of an action whose input is InputAnswers or
	// InputChoices.
	Answers []Answer
	// TellLater has a Merge that went through return at once, with what the
	// agent has yet to be told as the result's Untold, for Tell.
	TellLater bool
}

// Press checks a request and returns the press it asks for.
func (r ActRequest) Press() (Press, error) {
	if _, _, _, _, err := ParseItemID(r.Item); err != nil {
		return Press{}, err
	}
	if r.Action == "" {
		return Press{}, errors.New("the press names no action")
	}
	return Press{ItemID: r.Item, ActionID: r.Action, Ask: r.Ask, Text: r.Text, Answers: r.Answers}, nil
}

// StartsTurn reports whether the press types into the agent's terminal, so
// that its card goes only once the agent has started on what was typed.
func (p Press) StartsTurn() bool {
	return p.ActionID == ActReply || p.Merges() || p.drivesPicker()
}

// Merges reports whether the press merges a pull request.
func (p Press) Merges() bool {
	return p.ActionID == ActMerge || strings.HasPrefix(p.ActionID, mergePrefix)
}

// drivesPicker reports whether the press works a picker on the agent's screen.
func (p Press) drivesPicker() bool {
	return p.ActionID == ActAnswer || strings.HasPrefix(p.ActionID, optionPrefix)
}

// Failed is the result of a press that could not run or failed.
func Failed(err error) ActResult {
	return ActResult{ProtocolVersion: ProtocolVersion, Result: ResultError, Message: err.Error()}
}

// Act recomputes the pressed item and, if it and the action still exist,
// carries out the action's effect. Every command it runs is built from typed
// fields. Text an agent wrote reaches a command only as Merge's PR URL,
// head and method, which the Merger checks, as it does a head and a method from
// the press, as the same PR URL in what a Merge tells the agent, and as the
// asks that a Reply to several, or a Merge on a card of several, quotes back to
// the agent that wrote them. Other text typed
// into a terminal is the operator's own, and a picker option's key is the
// number its harness's reader read.
func (in *Inbox) Act(ctx context.Context, p Press) ActResult {
	address, _, _, _, err := ParseItemID(p.ItemID)
	if err != nil {
		return Failed(err)
	}
	if p.drivesPicker() {
		in.picking.Lock()
		defer in.picking.Unlock()
	}
	t, err := in.Herdr.Get(ctx, address)
	if herdr.IsNotFound(err) {
		return stale()
	}
	if err != nil {
		return Failed(err)
	}
	item, ok := in.TerminalItem(ctx, t)
	if !ok || item.ID != p.ItemID {
		return in.refuse(ctx, t, p, ok && hidden(t, item))
	}
	if hidden(t, item) {
		return in.refuse(ctx, t, p, true)
	}
	if ask := item.ask(p.Ask); ask != nil && in.Merger != nil {
		// Act reads no facts, so the recomputed ask lacks the Merge that
		// WithReadings adds.
		if pin, ok := ask.pressedMerge(p.ActionID); ok {
			return in.merge(ctx, t, item.Asks, *ask, pin, p.TellLater)
		}
	}
	action := item.button(p.Ask, p.ActionID)
	if action == nil {
		return in.refuse(ctx, t, p, false)
	}
	if action.Kind != ActionEffect {
		return Failed(fmt.Errorf("%s is a navigate action, which the surface runs", action.ID))
	}
	if action.Input == InputText && p.Text == "" {
		return Failed(fmt.Errorf("%s needs --text", action.Label))
	}
	for _, a := range p.Answers {
		if item.ask(a.Ask) == nil {
			return in.refuse(ctx, t, p, false)
		}
	}
	switch action.ID {
	case ActAnswer:
		var answers []promptAnswer
		if answers, err = promptAnswers(item, p.Answers); err == nil {
			err = in.fillPrompt(ctx, t, item.prompt, answers)
		}
	case ActReply:
		var text string
		if text, err = replyText(item.Asks, p.Answers); err == nil {
			err = in.Herdr.Send(ctx, address, text)
		}
	case ActDismiss:
		err = in.Herdr.Label(ctx, address, HiddenKey, item.Dismissed())
	case ActExit:
		err = in.exitAgent(ctx, t)
	case ActClose:
		err = in.closeTerminal(ctx, address)
	default:
		o, ok := item.option(action.ID)
		if !ok {
			return Failed(fmt.Errorf("no effect for action %s", action.ID))
		}
		err = in.pressOption(ctx, t, *item.picker, o, p.Text)
	}
	if err != nil {
		return Failed(err)
	}
	return ActResult{ProtocolVersion: ProtocolVersion, Result: ResultOK}
}

// merge merges the PR of ask as pin says, one of the asks on the card of the agent
// in t, and unless nothing merged, sends that agent what came of it as the
// operator's answer to ask, or with tellLater leaves that to the caller.
func (in *Inbox) merge(ctx context.Context, t herdr.Terminal, asks []Ask, ask Ask, pin MergePin, tellLater bool) ActResult {
	res, err := in.Merger.Merge(ctx, ask.Subject.URL, pin)
	if err != nil {
		return Failed(fmt.Errorf("could not confirm the merge: %w", err))
	}
	if res.State == MergeNone {
		return Failed(errors.New("Not merged: " + res.Why))
	}
	operator, agent := res.sentences(ask.Subject.URL)
	done := ActResult{ProtocolVersion: ProtocolVersion, Result: ResultOK, Message: operator + "."}
	text, err := replyText(asks, []Answer{{Ask: ask.Key, Text: agent}})
	if err == nil && tellLater {
		done.Untold = text
		return done
	}
	if err == nil {
		err = in.tell(ctx, t.Address, t.Pid(), text)
	}
	if err != nil {
		return Failed(fmt.Errorf("%s, but the agent could not be told: %w", operator, err))
	}
	return done
}

// sentences says what came of a merge that went through: to the operator,
// without its full stop, and to the agent that asked for the merge of prURL.
// The agent's names no base, a name crook has not checked.
func (r MergeResult) sentences(prURL string) (operator, agent string) {
	switch r.State {
	case MergeDone:
		return "Merged into " + r.Base, "I merged " + prURL + "."
	case MergeAlready:
		return "Already merged", prURL + " is already merged."
	case MergeAuto:
		return "Auto-merge is on: GitHub merges the PR once its required checks pass",
			"I turned on auto-merge for " + prURL + ". It is not merged yet: GitHub merges it once its required checks pass."
	}
	return "GitHub accepted the merge into " + r.Base + ", but crook has not seen it merged yet",
		"I asked GitHub to merge " + prURL + ". GitHub accepted, but it may not be merged yet, as when it waits in a merge queue."
}

// Tell sends the agent whose card was itemID the text that a press with
// TellLater left untold.
func (in *Inbox) Tell(ctx context.Context, itemID, text string) ActResult {
	address, pid, _, _, err := ParseItemID(itemID)
	if err == nil && text == "" {
		err = errors.New("there is no text to tell the agent")
	}
	if err == nil {
		err = in.tell(ctx, address, pid, text)
	}
	if err != nil {
		return Failed(err)
	}
	return ActResult{ProtocolVersion: ProtocolVersion, Result: ResultOK}
}

// tell sends text to the agent with pid at address, whatever its card is now.
// When that agent has gone, there is no one to tell.
func (in *Inbox) tell(ctx context.Context, address string, pid int, text string) error {
	now, err := in.Herdr.Get(ctx, address)
	if herdr.IsNotFound(err) || err == nil && now.Pid() != pid {
		return nil
	}
	if err != nil {
		return err
	}
	return in.Herdr.Send(ctx, address, text)
}

// ask returns the item's ask with key, or nil.
func (it *Item) ask(key string) *Ask {
	for i := range it.Asks {
		if it.Asks[i].Key == key {
			return &it.Asks[i]
		}
	}
	return nil
}

// button returns the item's action id: the card's own when askKey is empty,
// and otherwise the one of that ask. It is nil when there is none.
func (it *Item) button(askKey, id string) *Action {
	actions := it.Actions
	if askKey != "" {
		ask := it.ask(askKey)
		if ask == nil {
			return nil
		}
		actions = ask.Actions
	}
	for i := range actions {
		if actions[i].ID == id {
			return &actions[i]
		}
	}
	return nil
}

// option returns the option of the item's picker whose action is id.
func (it *Item) option(id string) (PickerOption, bool) {
	if it.picker != nil {
		for _, o := range it.picker.Options {
			if it.picker.optionID(o) == id {
				return o, true
			}
		}
	}
	return PickerOption{}, false
}

// pressOption selects option o of picker p, which t's screen shows, and types
// text into it when it is a typed option. What a number key does depends on
// the screen: it selects an option, unless a text box is open, which takes it
// as text.
func (in *Inbox) pressOption(ctx context.Context, t herdr.Terminal, p Picker, o PickerOption, text string) error {
	if p.Typing != 0 && p.Typing != o.Number {
		if err := in.Herdr.Keys(ctx, t.Address, p.leaveBox); err != nil {
			return err
		}
		if err := in.awaitPicker(ctx, t, p.Digest, func(now Picker) bool { return now.Typing == 0 }); err != nil {
			return fmt.Errorf("%q was not pressed, since the text box in the agent's terminal stayed open: %w", o.Label, err)
		}
		p.Typing = 0
	}
	if p.Typing == 0 {
		if err := in.Herdr.Keys(ctx, t.Address, o.key()); err != nil {
			return err
		}
	}
	if !o.Typed {
		return nil
	}
	// The text goes wherever the terminal's focus is, so only into the box.
	ready := func(now Picker) bool { return now.Typing == o.Number && slices.Contains(now.Options, o) }
	if err := in.awaitPicker(ctx, t, p.Digest, ready); err != nil {
		return fmt.Errorf("the answer was not typed, since the agent's terminal did not show an empty text box for it: %w", err)
	}
	return in.Herdr.Answer(ctx, t.Address, text)
}

const (
	// redrawTimeout bounds how long a harness may take to redraw its picker
	// after a key.
	redrawTimeout = 2 * time.Second
	redrawPoll    = 50 * time.Millisecond
)

// awaitPicker reads t's screen until it shows the picker digest names in the
// state ready wants, or fails once redrawTimeout has passed.
func (in *Inbox) awaitPicker(ctx context.Context, t herdr.Terminal, digest string, ready func(Picker) bool) error {
	return in.awaitScreen(ctx, t, func(screen string) bool {
		p, ok := ReadPicker(t.Status.App, screen)
		return ok && p.Digest == digest && ready(p)
	})
}

// awaitScreen reads t's screen until ready accepts it, or fails once
// redrawTimeout has passed.
func (in *Inbox) awaitScreen(ctx context.Context, t herdr.Terminal, ready func(screen string) bool) error {
	deadline := time.Now().Add(redrawTimeout)
	for {
		screen, err := in.Herdr.Read(ctx, t.Address)
		if err != nil {
			return err
		}
		if ready(screen) {
			return nil
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("not seen within %s", redrawTimeout)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(redrawPoll):
		}
	}
}

const (
	// finishTimeout bounds how long Close waits for a killed agent's terminal
	// to finish before it removes it, and Exit for the agent to end.
	finishTimeout = 5 * time.Second
	// quitPoll is how long Exit gives a harness to end on its quit key before
	// it presses the key again.
	quitPoll = 500 * time.Millisecond
)

// exitAgent ends the agent in t and leaves its terminal to the program that
// started it. It returns once Herdr no longer reports the agent, so that the
// next list has no card for it. SIGTERM goes to the whole foreground group,
// since its leader can be a script that started the agent.
func (in *Inbox) exitAgent(ctx context.Context, t herdr.Terminal) error {
	key := harnessOf(t.Status.App).quitKey()
	if key == "" {
		if err := in.terminate(t.Pid()); err != nil && !errors.Is(err, syscall.ESRCH) {
			return fmt.Errorf("the agent could not be ended: %w", err)
		}
	}
	deadline := time.Now().Add(finishTimeout)
	var pressed time.Time
	for {
		now, err := in.Herdr.Get(ctx, t.Address)
		if herdr.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("the agent was asked to exit, but its terminal could not be read: %w", err)
		}
		ended := now.Pid() != t.Pid()
		if ended && now.Status == nil {
			return nil
		}
		if !time.Now().Before(deadline) {
			if ended {
				return fmt.Errorf("the agent ended, but Herdr still reported one in its terminal after %s", finishTimeout)
			}
			return fmt.Errorf("the agent was asked to exit, but was still running after %s", finishTimeout)
		}
		if key != "" && !ended && now.Status != nil && time.Since(pressed) >= quitPoll {
			if !stopped(now) {
				return errors.New("the agent was not ended, since it started to work")
			}
			if err := in.Herdr.Keys(ctx, t.Address, key); err != nil {
				return fmt.Errorf("the agent could not be asked to exit: %w", err)
			}
			pressed = time.Now()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(redrawPoll):
		}
	}
}

// closeTerminal ends the agent at address and removes its terminal, once the
// terminal has finished.
func (in *Inbox) closeTerminal(ctx context.Context, address string) error {
	if err := in.Herdr.Kill(ctx, address); err != nil {
		return err
	}
	deadline := time.Now().Add(finishTimeout)
	for {
		t, err := in.Herdr.Get(ctx, address)
		if herdr.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("the agent was ended, but its terminal could not be read: %w", err)
		}
		if t.Pid() == 0 {
			break
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("the agent was ended, but its terminal did not finish within %s, so it was not removed", finishTimeout)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(redrawPoll):
		}
	}
	if err := in.Herdr.Remove(ctx, address); err != nil {
		return fmt.Errorf("the agent was ended, but its terminal was not removed: %w", err)
	}
	return nil
}

// refuse refuses press p as stale. On a turn's card, any press is the
// operator's word on its request, which they think is now off their hands, so
// it leaves the card's id in RefusedKey on t, for the writer to make what the
// agent asks next a new request. A Dismiss on a terminal whose current card is
// hidden leaves none: that dismissal already went through, and the next
// identical repeat stays hidden.
func (in *Inbox) refuse(ctx context.Context, t herdr.Terminal, p Press, currentHidden bool) ActResult {
	_, _, _, key, _ := ParseItemID(p.ItemID)
	if key != askCardKey || p.ActionID == ActDismiss && currentHidden {
		return stale()
	}
	result := stale()
	if err := in.Herdr.Label(ctx, t.Address, RefusedKey, p.ItemID); err != nil {
		result.Message += ", and the refused press could not be recorded on the agent's terminal: " + err.Error()
	}
	return result
}

func stale() ActResult {
	return ActResult{ProtocolVersion: ProtocolVersion, Result: ResultStale, Message: "the card, the ask or the button no longer exists"}
}
