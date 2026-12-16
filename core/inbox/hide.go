package inbox

import "github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/herdr"

// HiddenKey is the label on an agent's terminal that holds the id of the card
// the operator dismissed. The id holds the agent's pid and turn, so the
// dismissal ends with the turn.
const HiddenKey = "inbox.hidden"

// hidden reports whether the operator dismissed it, the card of terminal t.
func hidden(t herdr.Terminal, it Item) bool { return t.Labels[HiddenKey] == it.ID }
