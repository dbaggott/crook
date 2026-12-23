package inbox

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/dbaggott/crook/core/store"
)

// Reaction is something the operator can say of a card, to crook alone.
type Reaction struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// Reactions are the ones a surface offers on a card, more than one at a time,
// in this order.
var Reactions = []Reaction{
	{ID: "unneeded", Label: "Didn't need me"},
	{ID: "context", Label: "Needed more context"},
	{ID: "format", Label: "Card format could be improved"},
}

// ReactRequest is one reaction to a card, set or taken back. It says what the
// card was, since the card may have left, and the log may hold no decision of
// it.
type ReactRequest struct {
	// Item is the card's id, and Request its request, if it has one.
	Item     string      `json:"item"`
	Request  string      `json:"request,omitempty"`
	Reaction string      `json:"reaction"`
	On       bool        `json:"on"`
	Card     ReactedCard `json:"card"`
}

// ReactedCard is the card reacted to, as the operator saw it.
type ReactedCard struct {
	Title       string       `json:"title,omitempty"`
	Folder      string       `json:"folder,omitempty"`
	Harness     string       `json:"harness,omitempty"`
	Integration string       `json:"integration,omitempty"`
	Asks        []ReactedAsk `json:"asks"`
}

// ReactedAsk is one of its asks. Options are their labels, and Subject its
// subject's URL.
type ReactedAsk struct {
	Key     string   `json:"key"`
	Kind    string   `json:"kind"`
	Text    string   `json:"text"`
	Options []string `json:"options,omitempty"`
	Subject string   `json:"subject,omitempty"`
}

// Event checks the request and returns the event to log, at now. It goes by the
// request alone, since the card may have left.
func (r ReactRequest) Event(now time.Time) (store.Event, error) {
	name, turn, key, err := ParseItemID(r.Item)
	if err != nil {
		return store.Event{}, err
	}
	if !slices.ContainsFunc(Reactions, func(k Reaction) bool { return k.ID == r.Reaction }) {
		return store.Event{}, fmt.Errorf("no reaction %q", r.Reaction)
	}
	if len(r.Card.Asks) == 0 {
		return store.Event{}, errors.New("the reaction says nothing of its card's asks")
	}
	if slices.ContainsFunc(r.Card.Asks, func(a ReactedAsk) bool { return a.Key == "" || a.Kind == "" }) {
		return store.Event{}, errors.New("an ask of the reaction's card has no key or no kind")
	}
	agent := name.String()
	if r.Request != "" && !strings.HasPrefix(r.Request, agent+":") {
		return store.Event{}, fmt.Errorf("the request %q is not of the card %q", r.Request, r.Item)
	}
	e := store.Event{
		TimeMs: now.UnixMilli(), Kind: store.EventReacted, From: store.FromReaction, Card: r.Item,
		Reaction: r.Reaction, On: r.On,
		Asker: &store.Asker{
			Agent: agent, Pid: name.Pid, Integration: r.Card.Integration, Folder: r.Card.Folder,
			Title: r.Card.Title, Harness: r.Card.Harness,
		},
	}
	for _, a := range r.Card.Asks {
		l := loggedAsk(a.Kind, a.Text, a.Options)
		l.Subject = a.Subject
		e.Asks = append(e.Asks, l)
	}
	first := r.Card.Asks[0]
	id, isDecision := decisionOf(name)
	switch {
	case isDecision:
		e.Decision = store.LogName(id)
	case r.Request != "":
		e.Decision = r.Request
	case strings.HasPrefix(key, fallbackPrefix) && strings.HasPrefix(turn, "w"):
		e.Decision = agent + ":" + turn + ":" + KindStopped
	case strings.HasPrefix(first.Key, permissionPrefix):
		// A card of several permissions is reacted to as one, by its first.
		e.Decision = promptID(agent, first.Key)
	case first.Kind == KindBlocked:
		e.Decision = promptID(agent, key)
	default:
		e.Decision = r.Item
	}
	return e, nil
}
