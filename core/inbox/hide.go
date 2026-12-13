package inbox

import (
	"strconv"
	"strings"

	"github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/herdr"
)

// Dismiss and snooze live in labels on the agent's terminal, each keyed to
// the turn it was pressed in, so a new turn brings the cards back.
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

// DismissedValue is a dismiss label's value: the turn it was pressed in.
func DismissedValue(turn uint64) string { return strconv.FormatUint(turn, 10) }

// SnoozedValue is a snooze label's value: the turn it was pressed in and the
// time, in Unix milliseconds, it lasts until.
func SnoozedValue(turn uint64, untilMs int64) string {
	return strconv.FormatUint(turn, 10) + ":" + strconv.FormatInt(untilMs, 10)
}

// Visible returns the items of terminal t that are neither dismissed nor
// snoozed for its current turn at nowMs.
func Visible(items []Item, t herdr.Terminal, nowMs int64) []Item {
	agentSnoozed := snoozed(t.Labels[SnoozedAgentKey], t.Turn, nowMs)
	out := []Item{}
	for _, it := range items {
		pos := it.position
		if agentSnoozed || snoozed(t.Labels[SnoozedKey(pos)], t.Turn, nowMs) {
			continue
		}
		if dismissed, ok := t.Labels[DismissedKey(pos)]; ok && dismissed == DismissedValue(t.Turn) {
			continue
		}
		out = append(out, it)
	}
	return out
}

// snoozed reports whether a snooze value hides its item at nowMs on turn. A
// value for another turn, or one that does not parse, hides nothing.
func snoozed(value string, turn uint64, nowMs int64) bool {
	t, until, ok := strings.Cut(value, ":")
	if !ok || t != strconv.FormatUint(turn, 10) {
		return false
	}
	u, err := strconv.ParseInt(until, 10, 64)
	return err == nil && nowMs < u
}
