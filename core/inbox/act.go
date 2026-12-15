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
	// Text is Reply's text.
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
// fields. Text an agent wrote reaches a command only as Reply's text argument
// and as Merge's PR URL, which the performer checks against the PR URL pattern.
// A picker option presses keys its harness's reader built from the option's
// number.
func (in *Inbox) Act(ctx context.Context, p Press, now time.Time) ActResult {
	address, _, _, _, err := ParseItemID(p.ItemID)
	if err != nil {
		return Failed(err)
	}
	switch p.ActionID {
	case ActDismiss, ActSnooze, ActSnoozeAgent:
		in.hiding.Lock()
		defer in.hiding.Unlock()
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
	switch action.ID {
	case ActReply:
		if p.Text == "" {
			return Failed(fmt.Errorf("reply needs --text"))
		}
		err = in.Herdr.Send(ctx, address, p.Text)
	case ActDismiss, ActSnooze, ActSnoozeAgent:
		err = in.hide(ctx, t, *item, action.ID, now.UnixMilli(), now.Add(p.For).UnixMilli())
	case ActMerge:
		return in.Performer.Merge(ctx, item.Subject.URL)
	default:
		keys, ok := item.optionKeys[action.ID]
		if !ok {
			return Failed(fmt.Errorf("no effect for action %s", action.ID))
		}
		err = in.Herdr.Keys(ctx, address, keys...)
	}
	if err != nil {
		return Failed(err)
	}
	return ActResult{Version: ProtocolVersion, Result: ResultOK}
}

func stale() ActResult {
	return ActResult{Version: ProtocolVersion, Result: ResultStale, Message: "the item or the action no longer exists"}
}
