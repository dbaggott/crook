// Package inbox computes what each agent under Herdr asks of the operator,
// and carries out the operator's presses on those asks.
//
// The JSON shapes here are the ones in dnbg-inbox/protocol/, and the tests
// decode every example file there into them.
package inbox

// ProtocolVersion is the version of every JSON shape in dnbg-inbox/protocol/.
const ProtocolVersion = 1

// ItemList is what `dnbg-inbox ls --json` prints.
type ItemList struct {
	Version int    `json:"version"`
	Items   []Item `json:"items"`
}

// Item is one ask of one agent's current turn.
type Item struct {
	// ID is "<address>:<turn>:<position>", where turn is the item's turn key
	// (HerdrTurn or WriterTurn) and position is the ask's index in its label, or "g" for an
	// item no label wrote.
	ID      string   `json:"id"`
	Agent   Agent    `json:"agent"`
	Ask     Ask      `json:"ask"`
	Subject *Subject `json:"subject,omitempty"`
	Actions []Action `json:"actions"`
	// Source names the resolver that produced the item.
	Source string `json:"source"`

	// turn is the item's turn key, the middle part of ID.
	turn string
	// position is the ask's position, the last part of ID.
	position string
	// provider is the subject provider that claimed Subject, if any.
	provider SubjectProvider
	// optionKeys are the keys each picker option's action presses, by
	// action id.
	optionKeys map[string][]string
}

// Agent is the terminal an item belongs to.
type Agent struct {
	Address string `json:"address"`
	Where   string `json:"where"`
	Title   string `json:"title"`
	Harness string `json:"harness"`
	Status  string `json:"status"`
}

// Ask kinds. Blocked and idle come from the generic fallback; the rest come
// from a label.
const (
	KindBlocked  = "blocked"
	KindIdle     = "idle"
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

// WriterDnbg is the `inbox.ask` writer of dnbg-workflow's turn-end hook.
const WriterDnbg = "dnbg"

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
	Turn    uint64 `json:"turn"`
	// Ended, when set, says the label counts turns itself: Turn is the
	// writer's own turn number, and Ended whether that turn has ended. Unset,
	// Turn is the terminal's turn as Herdr counts it.
	Ended *bool      `json:"ended,omitempty"`
	Asks  []LabelAsk `json:"asks"`
}

// LabelAsk is one ask in an `inbox.ask` label.
type LabelAsk struct {
	Kind    string   `json:"kind"`
	Text    string   `json:"text"`
	Options []string `json:"options,omitempty"`
	Subject string   `json:"subject,omitempty"`
	Command string   `json:"command,omitempty"`
}

// Results of `act`.
const (
	ResultOK    = "ok"
	ResultStale = "stale"
	ResultError = "error"
)

// ActResult is what `dnbg-inbox act` prints.
type ActResult struct {
	Version int    `json:"version"`
	Result  string `json:"result"`
	Message string `json:"message,omitempty"`
}
