// Package inbox computes what each agent under Herdr asks of the operator,
// and carries out the operator's presses on those asks.
//
// The JSON shapes here are the ones in protocol/, and the tests
// decode every example file there into them.
package inbox

import (
	"encoding/json"
	"io"
)

// ProtocolVersion is the version of the JSON shapes in protocol/
// that the core and its surfaces exchange.
const ProtocolVersion = 6

// LabelVersion is the version of the `crook` label, which is the contract's
// version: a change to any part of the label changes it.
const LabelVersion = 7

// ItemList is what `crook ls --json` prints and the server answers.
type ItemList struct {
	ProtocolVersion int `json:"protocolVersion"`
	// CrookVersion is the release version of the crook that made the list,
	// "dev" for an unreleased build.
	CrookVersion string `json:"crookVersion"`
	Items        []Item `json:"items"`
	// Pressed are the ids of the cards with a press this list does not
	// reflect yet. Only the server sets it.
	Pressed []string `json:"pressed,omitempty"`
	// ObservedAtMs is when the server began to compute the list, in Unix
	// milliseconds, on the clock of its events. Only the server sets it.
	ObservedAtMs int64 `json:"observedAtMs,omitempty"`
}

// Item is one agent's card.
type Item struct {
	// ID is ItemID's "<address>:<pid>:<turn>:<key>".
	ID    string `json:"id"`
	Agent Agent  `json:"agent"`
	// Asks are what the card asks, at least one.
	Asks []Ask `json:"asks"`
	// Actions are the card's own buttons.
	Actions []Action `json:"actions"`
	// Source is SourceLabel or SourceStatus.
	Source string `json:"source"`
	// Unread marks a blocked agent's card whose screen could not be read, so it
	// may be any of the agent's prompts.
	Unread bool `json:"unread,omitempty"`
	// Report is what the core made of the agent's `crook` label.
	Report *Report `json:"report,omitempty"`
	// Request, on a card made from a turn's asks, names the request its asks
	// belong to, which their repeats keep: "<address>:<pid>:w<turn>", the
	// turn being the one that first raised them. Digest is a short hash of
	// its asks.
	Request string `json:"request,omitempty"`
	Digest  string `json:"digest,omitempty"`

	// picker is the picker whose options are the ask's actions, if any.
	picker *Picker
	// prompt are the questions of the prompt the card answers as a whole, in
	// the order of its asks, if it does.
	prompt []PromptQuestion
}

// Report is what the core made of an agent's `crook` label to decide its
// card, shown to the operator looking into a card that is not what they
// expect. No decision reads it.
type Report struct {
	// Raw is the label as read, also when it is not valid or is another pid's,
	// and Error why it is not valid.
	Raw   string `json:"raw,omitempty"`
	Error string `json:"error,omitempty"`
	// State is what the decision made of the label: none, refused, otherAgent,
	// started or ended.
	State string `json:"state"`
}

// Agent is the terminal an item belongs to, as the agent's host reports it.
type Agent struct {
	Address string `json:"address"`
	Where   string `json:"where"`
	Title   string `json:"title"`
	Harness string `json:"harness"`
	Status  string `json:"status"`
	// Pid is the terminal's foreground pid, and Turn the host's turn count.
	Pid  int    `json:"pid"`
	Turn uint64 `json:"turn"`
	// Message is the host's status message.
	Message string `json:"message,omitempty"`
}

// Item sources: a card made from the asks of the agent's label, or from
// Herdr's status.
const (
	SourceLabel  = "label"
	SourceStatus = "status"
)

// Ask kinds. Blocked, error and stopped are the status cards'; the rest come
// from a label.
const (
	KindBlocked  = "blocked"
	KindError    = "error"
	KindStopped  = "stopped"
	KindQuestion = "question"
	KindCheck    = "check"
	KindMerge    = "merge"
	// KindDone says the task the agent was given is complete.
	KindDone = "done"
	// KindLimited says the turn stopped at the account's usage limit.
	KindLimited = "limited"
)

// Ask is one thing the operator is asked.
type Ask struct {
	// Key names the ask on its card.
	Key     string   `json:"key"`
	Kind    string   `json:"kind"`
	Text    string   `json:"text"`
	Options []Option `json:"options,omitempty"`
	// MultiSelect is whether an answer can be several of Options, and a text
	// with them.
	MultiSelect bool `json:"multiSelect,omitempty"`
	// Command is shown to the operator, never run.
	Command string   `json:"command,omitempty"`
	Subject *Subject `json:"subject,omitempty"`
	// Actions are the buttons of this ask alone.
	Actions []Action `json:"actions"`
	// pin is what the label names of its merge, which Merge keeps to.
	pin MergePin
}

// Option is one of the answers to choose from.
type Option struct {
	Label string `json:"label"`
	// Description is what its author says of it, if anything.
	Description string `json:"description,omitempty"`
}

// SubjectGitHubPR is the subject kind of a GitHub pull request.
const SubjectGitHubPR = "github-pr"

// Subject is what an ask is about. A subject provider that recognises the URL
// fills in Kind and Facts.
type Subject struct {
	URL   string `json:"url"`
	Kind  string `json:"kind,omitempty"`
	Facts []Fact `json:"facts,omitempty"`
}

// Fact is one named fact about a subject, shown on the card.
type Fact struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Action kinds: a surface runs a navigate action itself; `act` runs an
// effect.
const (
	ActionNavigate = "navigate"
	ActionEffect   = "effect"
)

// Inputs an effect takes from the operator at the press.
const (
	// InputText is one text, passed to `act` as --text.
	InputText = "text"
	// InputAnswers is a text for each ask the operator answers, passed to `act`
	// as --answer.
	InputAnswers = "answers"
	// InputChoices is an answer to every ask, one of its options, passed to
	// `act` as --choose, or a text, passed as --answer, and for an ask with
	// MultiSelect one or more of either together.
	InputChoices = "choices"
)

// Action is a button of a card or of one of its asks.
type Action struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	// Description is what the author of a prompt says of the option this is.
	Description string `json:"description,omitempty"`
	Kind        string `json:"kind"`
	// Input names what the press needs from the operator, if anything.
	Input string `json:"input,omitempty"`
	// Target is where a navigate action goes.
	Target *Target `json:"target,omitempty"`
	// TellLater is whether `crook act` takes --tell-later for the press.
	TellLater bool `json:"tellLater,omitempty"`
}

// Target is where a navigate action goes: one of its fields is set.
type Target struct {
	Terminal string `json:"terminal,omitempty"`
	URL      string `json:"url,omitempty"`
}

// Label is the JSON an agent's workflow writes to the `crook` label.
type Label struct {
	Version int    `json:"version"`
	Writer  string `json:"writer"`
	// Time is when the writer wrote the label, in Unix milliseconds.
	Time int64 `json:"time"`
	// Pid is the terminal's foreground pid when the writer wrote the label:
	// the agent's process. A label with another pid is another agent's.
	Pid int `json:"pid"`
	// Turn is the writer's own turn number, and Ended whether that turn has
	// ended.
	Turn  uint64     `json:"turn"`
	Ended bool       `json:"ended"`
	Asks  []LabelAsk `json:"asks"`
	// Prompt is the prompt the agent's harness showed in turn Turn, if any.
	Prompt *Prompt `json:"prompt,omitempty"`
	// Request, on an ended label with asks, is the turn that first raised
	// them. Nil means Turn.
	Request *uint64 `json:"request,omitempty"`
	// Open, on a started label, is the asks the operator has not answered,
	// carried from the ended label before it, for the writer alone.
	Open *Open `json:"open,omitempty"`
}

// RequestTurn is the turn that first raised the asks of an ended label.
func (l Label) RequestTurn() uint64 {
	if l.Request != nil {
		return *l.Request
	}
	return l.Turn
}

// Open is the asks of an earlier turn that the operator has not answered, and
// the turn that first raised them.
type Open struct {
	Request uint64     `json:"request"`
	Asks    []LabelAsk `json:"asks"`
}

// Merge methods.
const (
	MethodSquash = "squash"
	MethodMerge  = "merge"
	MethodRebase = "rebase"
)

// IsMethod reports whether s is a merge method.
func IsMethod(s string) bool {
	return s == MethodSquash || s == MethodMerge || s == MethodRebase
}

// LabelAsk is one ask in a `crook` label.
type LabelAsk struct {
	Kind    string   `json:"kind"`
	Text    string   `json:"text"`
	Options []string `json:"options,omitempty"`
	Subject string   `json:"subject,omitempty"`
	Command string   `json:"command,omitempty"`
	// Head is the SHA of the pull request head the writer judged ready to
	// merge, on a merge ask.
	Head string `json:"head,omitempty"`
	// Method is how to merge it, on a merge ask: MethodSquash, MethodMerge or
	// MethodRebase.
	Method string `json:"method,omitempty"`
	// ID is the writer's own key for the ask, if it gave one.
	ID string `json:"id,omitempty"`
}

// Prompt is a prompt's questions, which a writer puts in its label just before
// its harness shows the prompt.
type Prompt struct {
	// ID is the harness's id of the tool call that shows the prompt.
	ID        string           `json:"id"`
	Questions []PromptQuestion `json:"questions"`
}

// PromptQuestion is one question of a prompt.
type PromptQuestion struct {
	Text string `json:"text"`
	// Header is the short name the harness draws for the question.
	Header string `json:"header"`
	// Options are the options its author gave.
	Options []Option `json:"options"`
	// MultiSelect is whether it takes several answers.
	MultiSelect bool `json:"multiSelect"`
}

// Results of `act`.
const (
	ResultOK    = "ok"
	ResultStale = "stale"
	ResultError = "error"
)

// ActRequest is a press sent to the server.
type ActRequest struct {
	Item   string `json:"item"`
	Action string `json:"action"`
	// Ask is the key of the ask whose button it is, empty for a button of the
	// card.
	Ask string `json:"ask,omitempty"`
	// Text is the text of an action whose input is InputText.
	Text string `json:"text,omitempty"`
	// Answers are those of an action whose input is InputAnswers or
	// InputChoices.
	Answers []Answer `json:"answers,omitempty"`
}

// Answer is the operator's answer to one ask of a card: a text or, where the
// input is InputChoices, one of the ask's options, or both and several where
// the ask has MultiSelect.
type Answer struct {
	// Ask is the ask's key.
	Ask  string `json:"ask"`
	Text string `json:"text,omitempty"`
	// Options are the labels of the options chosen.
	Options []string `json:"options,omitempty"`
}

// ActResult is what `crook act` prints and the server answers a press
// with.
type ActResult struct {
	ProtocolVersion int    `json:"protocolVersion"`
	Result          string `json:"result"`
	Message         string `json:"message,omitempty"`
	// Untold is what the agent has yet to be told of a press with TellLater.
	Untold string `json:"untold,omitempty"`
}

// RegisterRequest is a phone asking the server for this machine's events.
type RegisterRequest struct {
	// Phone is the id the app made for itself.
	Phone string `json:"phone"`
	// Token is the phone's push token with Firebase.
	Token string `json:"token"`
	// PublicKey is what its events are sealed for, a Tink public keyset.
	PublicKey []byte `json:"publicKey"`
}

// RegisterResult is the server's answer to a registration it took: an
// ActResult with this machine's identity.
type RegisterResult struct {
	ActResult
	// ID is this machine's id among the operator's machines.
	ID string `json:"id"`
	// PublicKey verifies what this machine signs, a Tink public keyset.
	PublicKey []byte `json:"publicKey"`
}

// PeerIdentity is one of the operator's machines as another knows it.
type PeerIdentity struct {
	ID string `json:"id"`
	// PublicKey verifies what the machine signs, a Tink public keyset.
	PublicKey []byte `json:"publicKey"`
	// Address is where the other machines reach its server.
	Address string `json:"address"`
}

// PeerIntroduceRequest is another machine's `crook peer add`, with the secret
// of this machine's invite.
type PeerIntroduceRequest struct {
	Secret string `json:"secret"`
	PeerIdentity
}

// PeerIntroduceResult is the server's answer to an introduction it took: an
// ActResult with this machine's identity, at the address its invite gave.
type PeerIntroduceResult struct {
	ActResult
	PeerIdentity
}

// PeerConfirmRequest is another machine confirming the introduction it made
// with the secret of this machine's invite, signed with its key.
type PeerConfirmRequest struct {
	Secret string `json:"secret"`
	ID     string `json:"id"`
	// Signature is the machine's key's over the confirm's message.
	Signature []byte `json:"signature"`
}

// PeerPresenceRequest is a peer's presence report, signed with its key.
type PeerPresenceRequest struct {
	// From is the sending machine's id.
	From string `json:"from"`
	// Report is a PresenceEntry of the sending machine, with no machine or
	// address, as the JSON that Signature covers.
	Report json.RawMessage `json:"report"`
	// Signature is the sending machine's key's over the report's message.
	Signature []byte `json:"signature"`
}

// UnregisterRequest is a phone that no longer wants this machine's events.
type UnregisterRequest struct {
	Phone string `json:"phone"`
}

// Event kinds.
const (
	// EventCard is an agent's card that is another one than before.
	EventCard = "card"
	// EventGone is an agent that has no card any more.
	EventGone = "gone"
	// EventCurrent names the agents that have a card, after the server starts.
	EventCurrent = "current"
	// EventFacts is a change in what was read from GitHub for an agent's card.
	EventFacts = "facts"
	// EventPresence says whether someone is at the machine.
	EventPresence = "presence"
)

// Event is what a push holds: one change to a machine's cards.
type Event struct {
	ProtocolVersion int `json:"protocolVersion"`
	// Machine is the machine's tailnet name.
	Machine string `json:"machine"`
	// ObservedAtMs is when the server began to compute the list the event came
	// from, or for EventPresence, when it read the machine's input, in Unix
	// milliseconds. Within a run of the server it never goes back.
	ObservedAtMs int64  `json:"observedAtMs"`
	Kind         string `json:"kind"`
	// Card is the agent's card, its texts cut short to fit a push, for
	// EventCard.
	Card *Item `json:"card,omitempty"`
	// Agent is the agent's address, for EventGone and EventFacts.
	Agent string `json:"agent,omitempty"`
	// Agents are those with a card, and Unread those that could not be read,
	// for EventCurrent.
	Agents []string `json:"agents,omitempty"`
	Unread []string `json:"unread,omitempty"`
	// Present is whether someone is at the machine, PresentUntilMs when that
	// ends unless renewed, LastInputAtMs when the last input was, and Locked
	// whether nobody is because the screen is locked, for EventPresence. The
	// times are Unix milliseconds.
	Present        *bool `json:"present,omitempty"`
	PresentUntilMs int64 `json:"presentUntilMs,omitempty"`
	LastInputAtMs  int64 `json:"lastInputAtMs,omitempty"`
	Locked         bool  `json:"locked,omitempty"`
	// Presence is, for EventCard, the latest presence reports the server
	// holds, its own and its peers', which the phone applies before it
	// decides whether the card sounds.
	Presence []PresenceEntry `json:"presence,omitempty"`
}

// PresenceEntry is a presence report that rides on a card event: the fields
// of an EventPresence, as of ObservedAtMs.
type PresenceEntry struct {
	Present        bool  `json:"present"`
	PresentUntilMs int64 `json:"presentUntilMs,omitempty"`
	LastInputAtMs  int64 `json:"lastInputAtMs"`
	Locked         bool  `json:"locked,omitempty"`
	ObservedAtMs   int64 `json:"observedAtMs"`
	// Machine is the crook id of the peer the report is of, and Address
	// where the event's machine reaches that peer. Both are empty for the
	// event's own machine.
	Machine string `json:"machine,omitempty"`
	Address string `json:"address,omitempty"`
}

// WriteJSON writes v as one line of JSON, as `ls --json` and `act` print it.
func WriteJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

// IsBlocked reports whether it is a blocked agent's card, which answers a
// prompt on its screen.
func IsBlocked(it Item) bool { return len(it.Asks) > 0 && it.Asks[0].Kind == KindBlocked }
