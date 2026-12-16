package inbox

import (
	"context"
	"encoding/json"

	"github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/herdr"
)

// HiddenKey is the label on an agent's terminal that holds its hidden cards.
const HiddenKey = "inbox.hidden"

// Hidden is the value of the `inbox.hidden` label: what the operator hid of
// the agent whose foreground pid is Pid.
type Hidden struct {
	Pid int `json:"pid"`
	// Dismissed maps a card's key to the turn key it was dismissed in.
	Dismissed map[string]string `json:"dismissed,omitempty"`
	// Snoozed maps a card's key to the Unix milliseconds its snooze lasts
	// until.
	Snoozed map[string]int64 `json:"snoozed,omitempty"`
	// Blocked is the Unix milliseconds until which a snooze of any of the
	// agent's blocked cards lasts, or 0.
	Blocked int64 `json:"blocked,omitempty"`
	// Agent is the Unix milliseconds the agent's snooze lasts until, or 0.
	Agent int64 `json:"agent,omitempty"`
}

// hidden reads terminal t's `inbox.hidden` label. A value that does not parse,
// or one written for another pid, hides nothing.
func hidden(t herdr.Terminal) Hidden {
	var h Hidden
	if json.Unmarshal([]byte(t.Labels[HiddenKey]), &h) != nil || h.Pid != t.Pid() {
		h = Hidden{Pid: t.Pid()}
	}
	return h
}

// hides reports whether h hides item it at nowMs: a dismissal on the item's
// own turn, or a snooze of the item or the agent that has not ended. A blocked
// card whose screen could not be read may be any of the agent's prompts, so a
// snooze of one of them hides it.
func (h Hidden) hides(it Item, nowMs int64) bool {
	if it.screenErr != nil && nowMs < h.Blocked {
		return true
	}
	turn, dismissed := h.Dismissed[it.key]
	return (dismissed && turn == it.turn) || nowMs < h.Snoozed[it.key] || nowMs < h.Agent
}

// pruned returns h without dismissals from turns other than turn, or snoozes
// that have ended by nowMs.
func (h Hidden) pruned(turn string, nowMs int64) Hidden {
	out := Hidden{Pid: h.Pid, Dismissed: map[string]string{}, Snoozed: map[string]int64{}}
	for k, t := range h.Dismissed {
		if t == turn {
			out.Dismissed[k] = t
		}
	}
	for k, until := range h.Snoozed {
		if nowMs < until {
			out.Snoozed[k] = until
		}
	}
	if nowMs < h.Blocked {
		out.Blocked = h.Blocked
	}
	if nowMs < h.Agent {
		out.Agent = h.Agent
	}
	return out
}

// Visible returns the items of terminal t that are not hidden at nowMs.
func Visible(items []Item, t herdr.Terminal, nowMs int64) []Item {
	h := hidden(t)
	out := []Item{}
	for _, it := range items {
		if !h.hides(it, nowMs) {
			out = append(out, it)
		}
	}
	return out
}

// hide carries out a Dismiss, Snooze or Snooze agent press on item it of
// terminal t, a snooze lasting until untilMs, and writes `inbox.hidden` pruned
// at nowMs.
func (in *Inbox) hide(ctx context.Context, t herdr.Terminal, it Item, action string, nowMs, untilMs int64) error {
	h := hidden(t).pruned(it.turn, nowMs)
	switch action {
	case ActDismiss:
		h.Dismissed[it.key] = it.turn
	case ActSnooze:
		h.Snoozed[it.key] = untilMs
		if it.Ask.Kind == KindBlocked {
			h.Blocked = max(h.Blocked, untilMs)
		}
	case ActSnoozeAgent:
		h.Agent = untilMs
	}
	value, err := json.Marshal(h)
	if err != nil {
		return err
	}
	return in.Herdr.Label(ctx, t.Address, HiddenKey, string(value))
}
