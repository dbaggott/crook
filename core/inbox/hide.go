package inbox

import (
	"strconv"
	"strings"

	"github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/herdr"
)

// Dismiss and snooze live in labels on the agent's terminal, each keyed to
// the turn key (HerdrTurn or WriterTurn) it was pressed in, so a new turn
// brings the cards back. A dismiss label's value is that turn key.
const (
	dismissedPrefix = "inbox.dismissed."
	snoozedPrefix   = "inbox.snoozed."
	// SnoozedAgentKey snoozes every item of the agent.
	SnoozedAgentKey = "inbox.snoozed"
)

// DismissedKey is the label that dismisses the ask at position.
func DismissedKey(position string) string { return dismissedPrefix + position }

// SnoozedKey is the label that snoozes the ask at position.
func SnoozedKey(position string) string { return snoozedPrefix + position }

// SnoozedValue is a snooze label's value: the turn key it was pressed in and
// the time, in Unix milliseconds, it lasts until.
func SnoozedValue(turn string, untilMs int64) string {
	return turn + ":" + strconv.FormatInt(untilMs, 10)
}

// Visible returns the items of terminal t that are neither dismissed nor
// snoozed for their turn at nowMs.
func Visible(items []Item, t herdr.Terminal, nowMs int64) []Item {
	out := []Item{}
	for _, it := range items {
		pos := it.position
		if snoozed(t.Labels[SnoozedAgentKey], it.turn, nowMs) || snoozed(t.Labels[SnoozedKey(pos)], it.turn, nowMs) {
			continue
		}
		if dismissed, ok := t.Labels[DismissedKey(pos)]; ok && dismissed == it.turn {
			continue
		}
		out = append(out, it)
	}
	return out
}

// snoozed reports whether a snooze value hides its item at nowMs on turn. A
// value for another turn, or one that does not parse, hides nothing.
func snoozed(value, turn string, nowMs int64) bool {
	t, until, ok := strings.Cut(value, ":")
	if !ok || t != turn {
		return false
	}
	u, err := strconv.ParseInt(until, 10, 64)
	return err == nil && nowMs < u
}
