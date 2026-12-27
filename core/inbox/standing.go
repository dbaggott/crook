package inbox

import (
	"cmp"
	"errors"
	"strings"
	"time"

	"github.com/dbaggott/crook/core/store"
)

// AssistantIntro precedes everything that the operator's assistant has an agent
// told, so that no agent takes it for the operator's own.
const AssistantIntro = "This is from the operator's assistant, through crook, and not from the operator. " +
	"They are away, let it answer within limits they set, and have not seen this. " +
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

// sign is e, what a press did, as the assistant's when s is its permission.
func (s *Standing) sign(e store.Event) store.Event {
	if s != nil {
		e.By, e.Why = store.ByAssistant, s.Why
	}
	return e
}

// LogHeld logs that the assistant left what item asks to the operator, and why.
func (in *Inbox) LogHeld(item Item, why string, now time.Time) {
	decision := item.Request
	if name, _, _, err := ParseItemID(item.ID); err == nil {
		if id, ok := decisionOf(name); ok {
			decision = store.LogName(id)
		}
	}
	if decision != "" {
		in.Store.Log(store.Event{TimeMs: now.UnixMilli(), Decision: decision, Kind: store.EventHeld, By: store.ByAssistant, Why: why})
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

// Replies reports whether the item has Reply.
func (it *Item) Replies() bool { return it.button("", ActReply) != nil }

// About is the work the item is about, on one line.
func (it *Item) About() string {
	return strings.Join(strings.Fields(cmp.Or(it.Agent.Title, it.Agent.Folder, it.Agent.Where, it.Agent.Name)), " ")
}
