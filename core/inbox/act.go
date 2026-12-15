package inbox

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/herdr"
)

// DefaultSnooze is how long a snooze lasts when the press names no length.
const DefaultSnooze = time.Hour

// Press is one button press: an action on an item, with the operator's input.
type Press struct {
	ItemID   string
	ActionID string
	// Text is the text of an action whose input is InputText.
	Text string
	// For is a snooze's length.
	For time.Duration
}

// Press checks a request and returns the press it asks for.
func (r ActRequest) Press() (Press, error) {
	if _, _, _, _, err := ParseItemID(r.Item); err != nil {
		return Press{}, err
	}
	if r.Action == "" {
		return Press{}, errors.New("the press names no action")
	}
	p := Press{ItemID: r.Item, ActionID: r.Action, Text: r.Text, For: DefaultSnooze}
	if r.For != "" {
		var err error
		if p.For, err = time.ParseDuration(r.For); err != nil {
			return Press{}, err
		}
	}
	return p, nil
}

// Covers reports whether the press acts on item it: the pressed card, or for
// an agent action every card of the agent.
func (p Press) Covers(it Item) bool {
	if it.ID == p.ItemID {
		return true
	}
	address, pid, _, _, err := ParseItemID(p.ItemID)
	if err != nil {
		return false
	}
	a, d, _, _, err := ParseItemID(it.ID)
	return err == nil && a == address && d == pid && slices.ContainsFunc(it.Actions, func(act Action) bool {
		return act.ID == p.ActionID && act.Scope == ScopeAgent
	})
}

// StartsTurn reports whether the press types into the agent's terminal, so
// that its card goes only once the agent has started on what was typed.
func (p Press) StartsTurn() bool {
	return p.ActionID == ActReply || strings.HasPrefix(p.ActionID, optionPrefix)
}

// Failed is the result of a press that could not run or failed.
func Failed(err error) ActResult {
	return ActResult{Version: ProtocolVersion, Result: ResultError, Message: err.Error()}
}

// Act recomputes the pressed item and, if it and the action still exist,
// carries out the action's effect. Every command it runs is built from typed
// fields. Text an agent wrote reaches a command only as Merge's PR URL, which
// the performer checks against the PR URL pattern. Text typed into a terminal
// is the operator's own, and a picker option's key is the number its
// harness's reader read.
func (in *Inbox) Act(ctx context.Context, p Press, now time.Time) ActResult {
	address, _, _, _, err := ParseItemID(p.ItemID)
	if err != nil {
		return Failed(err)
	}
	switch p.ActionID {
	case ActDismiss, ActSnooze, ActSnoozeAgent:
		in.hiding.Lock()
		defer in.hiding.Unlock()
	default:
		if strings.HasPrefix(p.ActionID, optionPrefix) {
			in.picking.Lock()
			defer in.picking.Unlock()
		}
	}
	t, err := in.Herdr.Get(ctx, address)
	if herdr.IsNotFound(err) {
		return stale()
	}
	if err != nil {
		return Failed(err)
	}
	items := in.TerminalItems(ctx, t)
	var item *Item
	var action *Action
	visible := Visible(items, t, now.UnixMilli())
	for i := range visible {
		if visible[i].ID != p.ItemID {
			continue
		}
		for j := range visible[i].Actions {
			if visible[i].Actions[j].ID == p.ActionID {
				item, action = &visible[i], &visible[i].Actions[j]
			}
		}
	}
	if action == nil {
		return stale()
	}
	if action.Kind != ActionEffect {
		return Failed(fmt.Errorf("%s is a navigate action, which the surface runs", action.ID))
	}
	if (action.ID == ActSnooze || action.ID == ActSnoozeAgent) && p.For <= 0 {
		return Failed(fmt.Errorf("snooze length %s is not positive", p.For))
	}
	if action.Input == InputText && p.Text == "" {
		return Failed(fmt.Errorf("%s needs --text", action.Label))
	}
	switch action.ID {
	case ActReply:
		err = in.Herdr.Send(ctx, address, p.Text)
	case ActDismiss, ActSnooze, ActSnoozeAgent:
		err = in.hide(ctx, t, *item, action.ID, now.UnixMilli(), now.Add(p.For).UnixMilli())
	case ActMerge:
		return in.Performer.Merge(ctx, item.Subject.URL)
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
	return ActResult{Version: ProtocolVersion, Result: ResultOK}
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
	deadline := time.Now().Add(redrawTimeout)
	for {
		screen, err := in.Herdr.Read(ctx, t.Address)
		if err != nil {
			return err
		}
		if p, ok := ReadPicker(t.Status.App, screen); ok && p.Digest == digest && ready(p) {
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

func stale() ActResult {
	return ActResult{Version: ProtocolVersion, Result: ResultStale, Message: "the item or the action no longer exists"}
}
