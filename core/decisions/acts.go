package decisions

import (
	"cmp"
	"slices"

	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/store"
)

// Acts are the last most things that the operator's assistant did, by events,
// the latest first.
func Acts(events []store.Event, most int) []inbox.AssistantAct {
	out := []inbox.AssistantAct{}
	for _, d := range From(events) {
		asked := []string{}
		for _, a := range d.Asks {
			asked = append(asked, a.Text)
		}
		for _, e := range d.Events {
			a := inbox.AssistantAct{Decision: d.ID, AtMs: e.TimeMs, About: d.about(), Asked: asked, Why: e.Why}
			switch s := e.Settlement; {
			case s != nil && s.SettledBy == store.ByAssistant:
				a.Did, a.Why = s.Answer, s.Why
			case e.By != store.ByAssistant:
				continue
			case len(e.Answers) > 0:
				a.Did = answers(e.Answers)
			case e.Kind != store.EventHeld:
				a.Did = cmp.Or(e.Result, e.Button)
			}
			out = append(out, a)
		}
	}
	slices.SortStableFunc(out, func(a, b inbox.AssistantAct) int { return cmp.Compare(b.AtMs, a.AtMs) })
	return out[:min(len(out), most)]
}
