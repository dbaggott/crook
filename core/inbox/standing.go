package inbox

import (
	"errors"
	"time"

	"github.com/dbaggott/crook/core/store"
)

// AssistantIntro precedes everything that the operator's assistant has an agent
// told, so that no agent takes it for the operator's own.
const AssistantIntro = "This is from the operator's assistant, through crook, and not from the operator. " +
	"They let it answer within limits they set, and have not seen this. " +
	"It approves nothing beyond what it names, and no merge: those it makes itself.\n\n"

// Standing is the permission the operator gave their assistant beforehand, as
// one press of its uses it.
type Standing struct {
	// Why is the assistant's reason for the press.
	Why string
	// Allows is asked right before the press takes effect, with the repo,
	// owner/name, of a merge, and an empty one for an answer. An error stops it.
	Allows func(repo string) error
}

// errNotStanding is why the assistant can't make a press.
var errNotStanding = errors.New("the assistant can only answer an agent and merge the one pull request a card asks for")

func (s *Standing) allows(repo string) error {
	if s == nil {
		return nil
	}
	return s.Allows(repo)
}

// sign is e, what a press on item did, as the assistant's when s is its
// permission.
func (s *Standing) sign(e store.Event, item Item) store.Event {
	if s != nil {
		e.By, e.Why, e.Card = store.ByAssistant, s.Why, item.Dismissed()
	}
	return e
}

// logged is what the log of decisions calls what the item asks, or empty when
// it has no name there.
func (it *Item) logged() string {
	if name, _, _, err := ParseItemID(it.ID); err == nil {
		if id, ok := decisionOf(name); ok {
			return store.LogName(id)
		}
	}
	return it.Request
}

// LogHeld logs that the assistant left what item asks to the operator, and why,
// with the replies that the card shows as its suggestions, by the asks' keys.
func (in *Inbox) LogHeld(item Item, held store.HeldFor, why string, replies map[string][]string, now time.Time) {
	if decision := item.logged(); decision != "" {
		var suggested []store.LoggedAnswer
		for _, a := range item.Asks {
			for _, text := range replies[a.Key] {
				suggested = append(suggested, store.LoggedAnswer{Ask: a.Text, Text: text})
			}
		}
		in.Store.Log(store.Event{TimeMs: now.UnixMilli(), Decision: decision, Kind: store.EventHeld, By: store.ByAssistant, Held: held, Card: item.Dismissed(), Why: why, Suggested: suggested})
	}
}

// Merge returns the action that merges the pull request the item asks to merge,
// with its ask, when that is all the item asks. It has one only once
// WithReadings gave the item what was read.
func (it *Item) Merge() (ask *Ask, action string, ok bool) {
	if len(it.Asks) != 1 || !it.Asks[0].isMerge() {
		return nil, "", false
	}
	for _, a := range it.Asks[0].Actions {
		if isMergeID(a.ID) {
			return &it.Asks[0], a.ID, true
		}
	}
	return &it.Asks[0], "", false
}

// AssistantReplies reports whether the item has a Reply that the assistant may
// press. In a tmux pane it may not: whatever the operator has typed there would
// go with its text.
func (it *Item) AssistantReplies() bool { return it.button("", ActReply) != nil && !it.replyInPane }

// errNoReply is why the assistant can't press anything on an item without such
// a Reply.
var errNoReply = errors.New("the assistant can't reply to this agent")
