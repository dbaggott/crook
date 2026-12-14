package inbox

import (
	"context"
	"fmt"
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

// Act recomputes the pressed item and, if it and the action still exist,
// carries out the action's effect. Every command it runs is built from typed
// fields. Text an agent wrote reaches a command only as Reply's text argument
// and as Merge's PR URL, which the merger checks against the PR URL pattern.
// A picker option presses keys its harness's reader built from the option's
// number.
func (in *Inbox) Act(ctx context.Context, p Press, now time.Time) ActResult {
	address, _, position, err := ParseItemID(p.ItemID)
	if err != nil {
		return failed(err)
	}
	t, err := in.Herdr.Get(ctx, address)
	if herdr.IsNotFound(err) {
		return stale()
	}
	if err != nil {
		return failed(err)
	}
	items, err := in.TerminalItems(ctx, t)
	if err != nil {
		return failed(err)
	}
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
		return failed(fmt.Errorf("%s is a navigate action, which the surface runs", action.ID))
	}
	if (action.ID == ActSnooze || action.ID == ActSnoozeAgent) && p.For <= 0 {
		return failed(fmt.Errorf("snooze length %s is not positive", p.For))
	}
	until := now.Add(p.For).UnixMilli()
	switch action.ID {
	case ActReply:
		if p.Text == "" {
			return failed(fmt.Errorf("reply needs --text"))
		}
		err = in.Herdr.Send(ctx, address, p.Text)
	case ActDismiss:
		err = in.Herdr.Label(ctx, address, DismissedKey(position), DismissedValue(t.Turn))
	case ActSnooze:
		err = in.Herdr.Label(ctx, address, SnoozedKey(position), SnoozedValue(t.Turn, until))
	case ActSnoozeAgent:
		err = in.Herdr.Label(ctx, address, SnoozedAgentKey, SnoozedValue(t.Turn, until))
	case ActMerge:
		if in.Merger == nil {
			return failed(fmt.Errorf("this inbox has no merger"))
		}
		return in.Merger.Merge(ctx, item.Subject.URL)
	default:
		keys, ok := item.optionKeys[action.ID]
		if !ok {
			return failed(fmt.Errorf("no effect for action %s", action.ID))
		}
		err = in.Herdr.Keys(ctx, address, keys...)
	}
	if err != nil {
		return failed(err)
	}
	return ActResult{Version: ProtocolVersion, Result: ResultOK}
}

func stale() ActResult {
	return ActResult{Version: ProtocolVersion, Result: ResultStale, Message: "the item or the action no longer exists"}
}

func failed(err error) ActResult {
	return ActResult{Version: ProtocolVersion, Result: ResultError, Message: err.Error()}
}
