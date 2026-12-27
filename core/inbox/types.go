// Package inbox computes what each agent asks of the operator, takes the
// agents' reports of it, and carries out the operator's presses on those asks.
//
// The JSON shapes here are the ones in protocol/, and the tests
// decode every example file there into them.
package inbox

import (
	"encoding/json"
	"io"

	"github.com/dbaggott/crook/core/store"
)

// ProtocolVersion is the version of the JSON shapes in protocol/
// that the core and its surfaces exchange.
const ProtocolVersion = 7

// ReportVersion is the version of an agent's report, which is the contract's
// version: a change to any part of the report changes it.
const ReportVersion = 8

// ItemList is what `crook ls --json` prints and the server answers.
type ItemList struct {
	ProtocolVersion int `json:"protocolVersion"`
	// CrookVersion is the release version of the crook that made the list,
	// "dev" for an unreleased build.
	CrookVersion string `json:"crookVersion"`
	Items        []Item `json:"items"`
	// Reactions are those the core takes for a card.
	Reactions []Reaction `json:"reactions,omitempty"`
	// Pressed are the ids of the cards with a press this list does not
	// reflect yet. Only the server sets it.
	Pressed []string `json:"pressed,omitempty"`
	// ObservedAtMs is when the server began to compute the list, in Unix
	// milliseconds, on the clock of its events. Only the server sets it.
	ObservedAtMs int64 `json:"observedAtMs,omitempty"`
	// Unreadable are the integrations that could not be read. The items then
	// hold only what the records of their agents alone make.
	Unreadable []Unreadable `json:"unreadable,omitempty"`
}

// Unreadable is an integration that could not be read, and why.
type Unreadable struct {
	// Integration is its name as cards have it, and Title as the operator
	// knows it.
	Integration string `json:"integration"`
	Title       string `json:"title"`
	Error       string `json:"error"`
}

// Item is one agent's card.
type Item struct {
	// ID is ItemID's "<agent>:<turn>:<key>".
	ID    string `json:"id"`
	Agent Agent  `json:"agent"`
	// Asks are what the card asks, at least one.
	Asks []Ask `json:"asks"`
	// Actions are the card's own buttons.
	Actions []Action `json:"actions"`
	// Source is SourceReport or SourceStatus.
	Source string `json:"source"`
	// Unread marks a blocked agent's card whose screen could not be read, so it
	// may be any of the agent's prompts.
	Unread bool `json:"unread,omitempty"`
	// Context is what the agent said before it asked, when that says more than
	// the asks do, and for asks it repeated, what it said as it first raised
	// them with the latest beneath it. Without one, ContextRead tells an agent
	// that said nothing more from one whose words crook couldn't read. No
	// decision reads either.
	Context     string `json:"context,omitempty"`
	ContextRead bool   `json:"contextRead,omitempty"`
	// Report is what the core made of the agent's report.
	Report *ReportState `json:"report,omitempty"`
	// Request, on a card made from a turn's asks, names the request its asks
	// belong to, which their repeats keep: "<agent>:w<turn>", the turn being
	// the one that first raised them. Digest is a short hash of its asks.
	Request string `json:"request,omitempty"`
	Digest  string `json:"digest,omitempty"`
	// Former is what an earlier crook named the card, while a surface may
	// still know it by that.
	Former *Former `json:"former,omitempty"`

	// waitsUntilMs is when it is shown at the latest, if it waited for the
	// operator's assistant.
	waitsUntilMs int64
	// picker is the picker whose options are the ask's actions, if any.
	picker *Picker
	// prompt are the questions of the prompt the card answers as a whole, in
	// the order of its asks, if it does.
	prompt []PromptQuestion
	// listener is where a hook listens for the answer to prompt, whose id is
	// promptID, for an agent in no integration.
	listener, promptID string
	// inPane and waited are the card's.
	inPane bool
	waited string
	// replyInPane is whether Reply types in the agent's tmux pane.
	replyInPane bool
}

// Former is what crook 6 and earlier named a card: its id, or what that began
// with where the rest is not known, its agent, which
// was the address of its terminal, and its request, if it has one.
type Former struct {
	ID      string `json:"id"`
	Agent   string `json:"agent"`
	Request string `json:"request,omitempty"`
}

// ReportState is what the core made of an agent's report to decide its card,
// shown to the operator looking into a card that is not what they expect. No
// decision reads it.
type ReportState struct {
	// Raw is the report as written, also when it is not valid, and Error why
	// it is not valid.
	Raw   string `json:"raw,omitempty"`
	Error string `json:"error,omitempty"`
	// State is what the decision made of the report: none, refused, started or
	// ended.
	State string `json:"state"`
}

// Agent is the agent an item belongs to.
type Agent struct {
	// Name is its name everywhere, store.Agent's.
	Name string `json:"name"`
	// Integration names the integration the agent is in, and Address and Where
	// its place there. They are empty for an agent in none, and Address and
	// Where also while the integration can't be read.
	Integration string `json:"integration,omitempty"`
	Address     string `json:"address,omitempty"`
	Where       string `json:"where,omitempty"`
	// Folder is the one the agent's session works in, when it reported one.
	Folder  string `json:"folder,omitempty"`
	Title   string `json:"title"`
	Harness string `json:"harness"`
	Status  string `json:"status"`
	// Pid is the agent's process, and Turn how many turns its integration has
	// counted, or without one, how many reports crook has.
	Pid  int    `json:"pid"`
	Turn uint64 `json:"turn"`
	// Message is what the agent's status says, if anything.
	Message string `json:"message,omitempty"`
}

// Item sources: a card made from the asks of the agent's report, or from its
// status.
const (
	SourceReport = "report"
	SourceStatus = "status"
)

// Ask kinds. Blocked, error and stopped are the status cards'; the rest come
// from a report.
const (
	KindBlocked  = "blocked"
	KindError    = "error"
	KindStopped  = "stopped"
	KindQuestion = "question"
	KindCheck    = "check"
	KindMerge    = "merge"
	// KindDone says the agent has done or answered what it was asked.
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
	// Suggestions are replies that the operator's assistant suggests, which an
	// answer gives as its text.
	Suggestions []string `json:"suggestions,omitempty"`
	// Command is shown to the operator, never run.
	Command string   `json:"command,omitempty"`
	Subject *Subject `json:"subject,omitempty"`
	// Actions are the buttons of this ask alone.
	Actions []Action `json:"actions"`
	// pin is what the report names of its merge, which Merge keeps to.
	pin MergePin
}

// Option is one of the answers to choose from.
type Option = store.Option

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
	// Tick is whether a surface has the operator tick this action of an ask,
	// ticked at first, for the card's Reply to carry out as that ask's answer.
	Tick bool `json:"tick,omitempty"`
}

// Target is where a navigate action goes: one of its fields is set.
type Target struct {
	Terminal string `json:"terminal,omitempty"`
	URL      string `json:"url,omitempty"`
}

// Report is what an agent's workflow gives `crook report`, for the agent that
// the command names.
type Report struct {
	Version int    `json:"version"`
	Writer  string `json:"writer"`
	// Time is when the writer wrote the report, in Unix milliseconds.
	Time int64 `json:"time"`
	// Harness is the agent's harness, named as its status would name it, Title
	// what the agent is about, and Session the session it shows, each when the
	// writer knows it.
	Harness string         `json:"harness,omitempty"`
	Title   string         `json:"title,omitempty"`
	Session *store.Session `json:"session,omitempty"`
	// Turn is the writer's own turn number, and Ended whether that turn has
	// ended.
	Turn  uint64      `json:"turn"`
	Ended bool        `json:"ended"`
	Asks  []ReportAsk `json:"asks"`
	// Prompt is the prompt the agent's harness showed in turn Turn, if any.
	Prompt *Prompt `json:"prompt,omitempty"`
	// Request, on an ended report with asks, is the turn that first raised
	// them. Nil means Turn.
	Request *uint64 `json:"request,omitempty"`
	// Open, on a started report, is the asks the operator has not answered,
	// carried from the ended report before it, for the writer alone.
	Open *Open `json:"open,omitempty"`
}

// RequestTurn is the turn that first raised the asks of an ended report.
func (r Report) RequestTurn() uint64 {
	if r.Request != nil {
		return *r.Request
	}
	return r.Turn
}

// Open is the asks of an earlier turn that the operator has not answered, and
// the turn that first raised them.
type Open struct {
	Request uint64      `json:"request"`
	Asks    []ReportAsk `json:"asks"`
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

// ReportAsk is one ask in a report.
type ReportAsk struct {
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

// Prompt is a prompt's questions, which a writer puts in its report just before
// its harness shows the prompt.
type Prompt struct {
	// ID is the harness's id of the tool call that shows the prompt.
	ID        string           `json:"id"`
	Questions []PromptQuestion `json:"questions"`
}

// PromptQuestion is one question of a prompt.
type PromptQuestion = store.Question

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
	// Action is the id of the ask's action with Tick that was ticked, which is
	// then the whole answer.
	Action string `json:"action,omitempty"`
}

// ActResult is what `crook act` prints and the server answers a press
// with.
type ActResult struct {
	ProtocolVersion int    `json:"protocolVersion"`
	Result          string `json:"result"`
	Message         string `json:"message,omitempty"`
	// Untold is what the agent has yet to be told of a press with TellLater.
	Untold string `json:"untold,omitempty"`
	// merged is that a merge went through although the result is an error, since
	// the agent could not be told.
	merged bool
	// later is that a merge did not go through, or can't be confirmed, and
	// that the same press may work later.
	later bool
}

// Merged reports whether a merge went through although the result is an error.
func (r ActResult) Merged() bool { return r.merged }

// Later reports whether a merge that failed may work when pressed again later.
func (r ActResult) Later() bool { return r.later }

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

// PeerAssistantRequest is a peer giving its assistant's setting, signed with
// its key, and asking for this machine's.
type PeerAssistantRequest struct {
	// From is the sending machine's id.
	From string `json:"from"`
	// Nonce is made anew for each request, so that no other answer fits it.
	Nonce string `json:"nonce"`
	// Setting is an AssistantSetting, as the JSON that Signature covers.
	Setting json.RawMessage `json:"setting"`
	// Signature is the sending machine's key's over the setting's message.
	Signature []byte `json:"signature"`
}

// PeerAssistantResult is the server's answer to a setting it took.
type PeerAssistantResult struct {
	ActResult
	// Setting is this machine's AssistantSetting, with what was newer in the
	// peer's, as the JSON that Signature covers.
	Setting json.RawMessage `json:"setting"`
	// Signature is this machine's key's over the answer's message, which has the
	// request's nonce.
	Signature []byte `json:"signature"`
}

// UnregisterRequest is a phone that no longer wants this machine's events.
type UnregisterRequest struct {
	Phone string `json:"phone"`
}

// WebRegisterRequest is a browser that runs the web app asking for
// notifications of this machine's cards.
type WebRegisterRequest struct {
	// Browser is the id the page made for itself.
	Browser string `json:"browser"`
	// Endpoint is where its browser's push service takes its pushes.
	Endpoint string `json:"endpoint"`
	// PublicKey and Auth are what they are encrypted with, the subscription's
	// p256dh and auth.
	PublicKey []byte `json:"publicKey"`
	Auth      []byte `json:"auth"`
	// SigningKey is the private key the subscription was made for, a raw P-256
	// scalar. The page makes one and gives it to each machine, since a browser
	// has one subscription, for one key.
	SigningKey []byte `json:"signingKey"`
	// Quiet holds its notifications while someone is at a computer.
	Quiet bool `json:"quiet"`
	// SkipKinds are the kinds of ask it wants no notification of. A card with
	// an ask of any other kind still sends one.
	SkipKinds []string `json:"skipKinds,omitempty"`
}

// WebUnregisterRequest is a browser that no longer wants notifications.
type WebUnregisterRequest struct {
	Browser string `json:"browser"`
}

// MachineList is the machines whose cards the web app of one shows.
type MachineList struct {
	ProtocolVersion int `json:"protocolVersion"`
	// Machines are the server's own first, then its peers.
	Machines []Machine `json:"machines"`
}

// Machine is one machine's server.
type Machine struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// AssistantSetting is what the operator set for their assistant, as one machine
// has it.
type AssistantSetting struct {
	On bool `json:"on"`
	// SwitchedAtMs is when the operator last turned it on or off, 0 for never or
	// by a crook that did not keep it.
	SwitchedAtMs int64 `json:"switchedAtMs,omitempty"`
	// Instructions are the operator's words, on what it may answer for them.
	Instructions string `json:"instructions"`
	// MergeRepos are those, as owner/name, whose pull requests it may merge.
	MergeRepos []string `json:"mergeRepos"`
	// ChangedAtMs is when the operator last gave the instructions or repos, 0
	// for never. Turning it on or off alone makes no older ones the latest.
	ChangedAtMs int64 `json:"changedAtMs"`
	// WaitSeconds is how long a card that it may act on waits for it at most
	// before it is shown, and WaitChangedAtMs when the operator last set that, 0
	// for never or by a crook without it.
	WaitSeconds     int   `json:"waitSeconds"`
	WaitChangedAtMs int64 `json:"waitChangedAtMs,omitempty"`
}

// AssistantRequest is what a surface changes of the assistant's setting. What
// it leaves out stays as it is.
type AssistantRequest struct {
	On           *bool     `json:"on,omitempty"`
	Instructions *string   `json:"instructions,omitempty"`
	MergeRepos   *[]string `json:"mergeRepos,omitempty"`
	WaitSeconds  *int      `json:"waitSeconds,omitempty"`
}

// AssistantState is what a surface shows of the assistant on one machine.
type AssistantState struct {
	ProtocolVersion int              `json:"protocolVersion"`
	Setting         AssistantSetting `json:"setting"`
	// Problem is why it can't work here, on or off, or empty.
	Problem string `json:"problem,omitempty"`
	// Acts are the last things it did, the latest first.
	Acts []AssistantAct `json:"acts"`
}

// AssistantAct is one thing the assistant did with a decision.
type AssistantAct struct {
	// Decision is what the operator names the decision by.
	Decision string `json:"decision"`
	AtMs     int64  `json:"atMs"`
	// About is the work it is about.
	About string `json:"about"`
	// Asked are the texts of what was asked.
	Asked []string `json:"asked"`
	// Did is what it answered or merged, empty when it left the decision to the
	// operator.
	Did string `json:"did,omitempty"`
	Why string `json:"why"`
}

// Event kinds.
const (
	// EventCard is an agent's card that is another one than before.
	EventCard = "card"
	// EventGone is an agent that has no card any more.
	EventGone = "gone"
	// EventCurrent names the agents that have a card, once after the server
	// starts, when it has read every agent.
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
	// Agent is the agent's name, for EventGone and EventFacts.
	Agent string `json:"agent,omitempty"`
	// Agents are the names of those with a card, for EventCurrent.
	Agents []string `json:"agents,omitempty"`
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
