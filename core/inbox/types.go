// Package inbox computes what each agent under Herdr asks of the operator,
// and carries out the operator's presses on those asks.
//
// The JSON shapes here are the ones in dnbg-inbox/protocol/, and the tests
// decode every example file there into them.
package inbox

import (
	"encoding/json"
	"io"
)

// ProtocolVersion is the version of every JSON shape in dnbg-inbox/protocol/.
const ProtocolVersion = 1

// ItemList is what `dnbg-inbox ls --json` prints and the server answers.
type ItemList struct {
	Version int    `json:"version"`
	Items   []Item `json:"items"`
	// Pressed are the ids of the cards with a press this list does not
	// reflect yet. Only the server sets it.
	Pressed []string `json:"pressed,omitempty"`
}

// Item is one ask of one agent's current turn.
type Item struct {
	// ID is ItemID's "<address>:<pid>:<turn>:<key>".
	ID      string   `json:"id"`
	Agent   Agent    `json:"agent"`
	Ask     Ask      `json:"ask"`
	Subject *Subject `json:"subject,omitempty"`
	Actions []Action `json:"actions"`
	// Source is SourceLabel or SourceStatus.
	Source string `json:"source"`

	// turn is the item's turn key, HerdrTurn or WriterTurn, a part of ID.
	turn string
	// key names what the item shows, the last part of ID.
	key string
	// provider is the subject provider that claimed Subject, if any.
	provider SubjectProvider
	// picker is the picker whose options are among Actions, if any.
	picker *Picker
	// screenErr is why the agent's screen could not be read, if it could not.
	screenErr error
}

// Agent is the terminal an item belongs to.
type Agent struct {
	Address string `json:"address"`
	Where   string `json:"where"`
	Title   string `json:"title"`
	Harness string `json:"harness"`
	Status  string `json:"status"`
}

// Item sources: an ask from the agent's label, or a card made from Herdr's
// status.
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
)

// Ask is what the operator is asked.
type Ask struct {
	Kind    string   `json:"kind"`
	Text    string   `json:"text"`
	Options []string `json:"options,omitempty"`
	// Command is shown to the operator, never run.
	Command string `json:"command,omitempty"`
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

// Action scopes: an item action acts on its own card, an agent action on
// every card of the agent and is the same on each of them.
const (
	ScopeItem  = "item"
	ScopeAgent = "agent"
)

// Inputs an effect takes from the operator at the press, passed to `act` as
// --text or --for.
const (
	InputText     = "text"
	InputDuration = "duration"
)

// Action is a button on a card.
type Action struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Kind  string `json:"kind"`
	Scope string `json:"scope"`
	// Input names what the press needs from the operator, if anything.
	Input string `json:"input,omitempty"`
	// Target is where a navigate action goes.
	Target *Target `json:"target,omitempty"`
}

// Target is where a navigate action goes: one of its fields is set.
type Target struct {
	Terminal string `json:"terminal,omitempty"`
	URL      string `json:"url,omitempty"`
}

// AskLabel is the JSON an agent's workflow writes to the `inbox.ask` label.
type AskLabel struct {
	Version int    `json:"version"`
	Writer  string `json:"writer"`
	// Pid is the terminal's foreground pid when the writer wrote the label:
	// the agent's process. A label with another pid is another agent's.
	Pid int `json:"pid"`
	// Turn is the writer's own turn number, and Ended whether that turn has
	// ended.
	Turn  uint64     `json:"turn"`
	Ended bool       `json:"ended"`
	Asks  []LabelAsk `json:"asks"`
}

// LabelAsk is one ask in an `inbox.ask` label.
type LabelAsk struct {
	Kind    string   `json:"kind"`
	Text    string   `json:"text"`
	Options []string `json:"options,omitempty"`
	Subject string   `json:"subject,omitempty"`
	Command string   `json:"command,omitempty"`
	// ID is the writer's own key for the ask, if it gave one.
	ID string `json:"id,omitempty"`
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
	// Text is the text of an action whose input is InputText.
	Text string `json:"text,omitempty"`
	// For is a snooze's length in Go duration syntax; empty means
	// DefaultSnooze.
	For string `json:"for,omitempty"`
}

// ActResult is what `dnbg-inbox act` prints and the server answers a press
// with.
type ActResult struct {
	Version int    `json:"version"`
	Result  string `json:"result"`
	Message string `json:"message,omitempty"`
}

// WriteJSON writes v as one line of JSON, as `ls --json` and `act` print it.
func WriteJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}
