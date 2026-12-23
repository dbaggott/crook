package inbox

// Dismissed is what the agent's record holds as its Dismissed once the
// operator dismisses it: for a card made from a turn's asks, its request and
// digest, "<request>:<digest>", so that the dismissal holds while the agent
// repeats the same asks, and for any other card its id. Either holds a turn,
// so the dismissal ends with the agent's request or turn.
func (it Item) Dismissed() string {
	if it.Request != "" {
		return it.Request + ":" + it.Digest
	}
	return it.ID
}
