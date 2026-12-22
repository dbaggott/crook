package inbox

import "github.com/dbaggott/crook/core/herdr"

// HiddenKey is the label on an agent's terminal that names the card the
// operator dismissed: for a card made from a turn's asks, its request and
// digest, "<request>:<digest>", so that the dismissal holds while the agent
// repeats the same asks, and for any other card its id. Either holds the
// agent's pid and a turn, so the dismissal ends with the agent's request or
// turn.
const HiddenKey = "crook.hidden"

// RefusedKey is the label on an agent's terminal that holds the id of the
// turn's card that a press other than Merge was last refused on as stale. A
// writer reads it as the operator's word on that turn's request.
const RefusedKey = "crook.refused"

// Dismissed is what HiddenKey holds once the operator dismisses it.
func (it Item) Dismissed() string {
	if it.Request != "" {
		return it.Request + ":" + it.Digest
	}
	return it.ID
}

// hidden reports whether the operator dismissed it, the card of terminal t.
func hidden(t herdr.Terminal, it Item) bool { return t.Labels[HiddenKey] == it.Dismissed() }
