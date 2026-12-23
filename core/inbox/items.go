package inbox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/dbaggott/crook/core/herdr"
)

// Agent states, as Herdr reports them.
const (
	StateWorking = "working"
	StateBlocked = "blocked"
	StateDone    = "done"
	StateIdle    = "idle"
	StateError   = "error"
)

// Inbox computes items from Herdr's terminals.
type Inbox struct {
	Herdr     herdr.Client
	Providers []SubjectProvider
	// Merger composes and runs Merge; with none, no card offers it.
	Merger Merger
	// ReadTimeout bounds one Read call; zero means FactsTimeout.
	ReadTimeout time.Duration

	// picking is held by a press of a picker option, from reading the screen
	// to the last key or text it sends, so that another one in this process
	// goes by the screen this one left.
	picking sync.Mutex

	// terminate asks the processes of a group to end.
	terminate func(group int) error
}

// New returns the inbox that reads and writes Herdr through client.
func New(client herdr.Client) *Inbox {
	return &Inbox{Herdr: client, terminate: func(group int) error { return syscall.Kill(-group, syscall.SIGTERM) }}
}

// UnreadTerminal is a terminal that could not be read, and why.
type UnreadTerminal struct {
	Address string
	Err     error
}

func (u UnreadTerminal) Error() string { return u.Address + ": " + u.Err.Error() }

func (u UnreadTerminal) Unwrap() error { return u.Err }

// Items returns the card of every live terminal on this machine that has one,
// leaving out hidden ones, with no facts. A terminal that fails is left out
// too, and is in unread, so it hides no other agent's card; a terminal that
// ended since the list was read is left out silently.
func (in *Inbox) Items(ctx context.Context) (items []Item, unread []UnreadTerminal, err error) {
	addrs, err := in.Herdr.List(ctx)
	if err != nil {
		return nil, nil, err
	}
	items = []Item{}
	for _, a := range addrs {
		t, err := in.Herdr.Get(ctx, a)
		switch {
		case herdr.IsNotFound(err):
		case err != nil:
			unread = append(unread, UnreadTerminal{a, err})
		default:
			if it, ok := in.TerminalItem(ctx, t); ok && !hidden(t, it) {
				items = append(items, it)
			}
		}
	}
	return items, unread, nil
}

// labelState is the state of an agent's `crook` label, as the card
// decision reads it.
type labelState int

const (
	labelMissing labelState = iota
	labelInvalid
	// labelOther is a valid label whose pid is not the terminal's foreground
	// pid: another agent's, which the decision counts as missing.
	labelOther
	labelStarted
	labelEnded
)

// wire is the state as Report's State names it.
func (s labelState) wire() string {
	return [...]string{"none", "refused", "otherAgent", "started", "ended"}[s]
}

// missing reports whether the decision counts the label as missing.
func (s labelState) missing() bool { return s == labelMissing || s == labelOther }

// readLabel returns the state of t's `crook` label, with the label when it is
// valid and its pid is t's, and the validation error when it is not valid.
func readLabel(t herdr.Terminal) (labelState, Label, error) {
	raw, ok := t.Labels[LabelKey]
	if !ok {
		return labelMissing, Label{}, nil
	}
	l, err := ParseLabel(raw)
	switch {
	case err != nil:
		return labelInvalid, Label{}, err
	case l.Pid != t.Pid():
		return labelOther, Label{}, nil
	case !l.Ended:
		return labelStarted, l, nil
	}
	return labelEnded, l, nil
}

// card is the card the decision made, before its buttons.
type card struct {
	source string
	// key is the last part of the card's id.
	key string
	// asks are without their actions, and their subjects unclaimed.
	asks []Ask
	// picker is the picker a blocked agent's screen shows, if its harness's
	// reader recognised one.
	picker *Picker
	// options are the options of the picker's question as their author gave
	// them, when the agent's label has them.
	options []Option
	// prompt are the questions of the prompt the card answers as a whole.
	prompt []PromptQuestion
	// unread marks a blocked agent whose screen could not be read.
	unread bool
	// finished marks the card of an agent with nothing left to do, which
	// offers Exit agent and Close terminal while the agent is stopped.
	finished bool
	// request is the turn that first raised the asks of a card made from a
	// turn's asks, and digest a digest of them; a status card has neither.
	request uint64
	digest  string
}

// TerminalItem is the card decision in ARCHITECTURE.md, "The card decision",
// for one terminal: its card, if it has one, from its Herdr status and the
// state of its `crook` label, as an item with its buttons and claimed
// subjects, also when it is hidden, without facts. `ls` and `act` both decide
// through it.
func (in *Inbox) TerminalItem(ctx context.Context, t herdr.Terminal) (Item, bool) {
	if t.Status == nil || t.Status.App == "" {
		return Item{}, false
	}
	state, l, labelErr := readLabel(t)
	turn := HerdrTurn(t.Turn)
	if state == labelStarted || state == labelEnded {
		turn = WriterTurn(l.Turn)
	}
	made := func(c card) (Item, bool) {
		it := in.item(t, turn, c)
		it.Report = reportOf(t, state, labelErr)
		return it, true
	}
	switch s := t.Status.State; {
	case s == StateBlocked:
		return made(in.blockedCard(ctx, t, l.Prompt))
	case s == StateError && state == labelEnded && hasAsk(l.Asks, KindLimited):
		// Only the writer knows the failure was the usage limit.
		return made(askCard(l))
	case s == StateError:
		return made(errorCard(t.Status.Msg))
	case state == labelEnded && len(l.Asks) > 0:
		c := askCard(l)
		c.finished = hasAsk(l.Asks, KindDone)
		return made(c)
	case state == labelEnded:
		return Item{}, false
	case s != StateDone && s != StateIdle:
		// Working, with no ended turn: nothing to show yet.
		return Item{}, false
	case state.missing() && t.Turn == 0:
		// No turn has run, as in an agent just started.
		return Item{}, false
	}
	c := fallbackCard(state, labelErr)
	// A started or invalid label is the contract's: a turn that was cut off,
	// or a writer of another version, may still owe work.
	c.finished = state.missing()
	return made(c)
}

// reportOf is what the decision made of t's label: state, its state, and
// labelErr, its validation error.
func reportOf(t herdr.Terminal, state labelState, labelErr error) *Report {
	r := &Report{Raw: t.Labels[LabelKey], State: state.wire()}
	if labelErr != nil {
		r.Error = labelErr.Error()
	}
	return r
}

// hasAsk reports whether asks has one of kind.
func hasAsk(asks []LabelAsk, kind string) bool {
	return slices.ContainsFunc(asks, func(a LabelAsk) bool { return a.Kind == kind })
}

// askCardKey is the key of a card made from asks. The turn in the card's id
// names it already, since a writer gives every turn end a number of its own.
const askCardKey = "turn"

// askCard returns the card of an ended label: its distinct asks, in the
// label's order. An ask's key is its id, or a digest of what it asks. An id an
// earlier ask took gives way to the digest, so a writer that repeats an id
// loses no ask. Its command and options are without control characters, since
// the operator copies the one into a terminal and Reply types the other there.
func askCard(l Label) card {
	c := card{source: SourceLabel, key: askCardKey, request: l.RequestTurn(), digest: AsksDigest(l.Asks)}
	taken := map[string]bool{}
	for _, a := range DistinctAsks(l.Asks) {
		key := a.ID
		if key == "" || taken[key] {
			key = askDigest(a)
		}
		taken[key] = true
		ask := Ask{Key: key, Kind: a.Kind, Text: a.Text, Options: asOptions(a.Options), Command: quotable(a.Command), pin: MergePin{Head: a.Head, Method: a.Method}}
		if a.Subject != "" {
			ask.Subject = &Subject{URL: a.Subject}
		}
		c.asks = append(c.asks, ask)
	}
	return c
}

// asOptions are the options with labels, quotable, which have no description.
func asOptions(labels []string) []Option {
	var out []Option
	for _, l := range labels {
		out = append(out, Option{Label: quotable(l)})
	}
	return out
}

// askDigest is a digest of what a asks.
func askDigest(a LabelAsk) string {
	return digest(append([]string{a.Kind, a.Subject, a.Text, a.Command, a.Head, a.Method}, a.Options...)...)
}

// DistinctAsks are asks with each ask that is identical to an earlier one in
// what it asks left out, whatever their ids: the asks of the card they make.
func DistinctAsks(asks []LabelAsk) []LabelAsk {
	seen := map[string]bool{}
	var out []LabelAsk
	for _, a := range asks {
		if d := askDigest(a); !seen[d] {
			seen[d] = true
			out = append(out, a)
		}
	}
	return out
}

// AsksDigest is the digest of the card that asks make: of its distinct asks,
// each with its every run of whitespace as one space, so that the same asks
// laid out again have the same one.
func AsksDigest(asks []LabelAsk) string {
	var parts []string
	for _, a := range DistinctAsks(asks) {
		parts = append(parts, a.Kind, a.Subject, spaced(a.Text), spaced(a.Command), a.Head, a.Method, strconv.Itoa(len(a.Options)))
		for _, o := range a.Options {
			parts = append(parts, spaced(o))
		}
	}
	return digest(parts...)
}

// spaced is s with its every run of whitespace as one space, and none at
// either end.
func spaced(s string) string { return strings.Join(strings.Fields(s), " ") }

// statusCard is a card made from Herdr's status, with one ask. Its key, and
// its ask's, is its kind and a digest of what it shows, so a status card of
// another kind, or one showing something else, is another card.
func statusCard(kind, text string, p *Picker) card {
	shown := []string{text}
	if p != nil {
		shown = append(shown, p.Digest)
	}
	key := kind + "-" + digest(shown...)
	return card{source: SourceStatus, key: key, asks: []Ask{{Key: key, Kind: kind, Text: text}}, picker: p}
}

// errorCard is a failed agent's card, showing Herdr's status message.
func errorCard(msg string) card {
	if msg == "" {
		msg = "The agent reported an error"
	}
	return statusCard(KindError, msg, nil)
}

// fallbackCard is the card of an agent that waits for a prompt with no ended
// label. When the label counts as missing, the text claims neither a finished
// turn nor that the agent can't report: it may have just started, or resumed,
// in a terminal where another agent ran a turn. An invalid label's says why it
// could not be read: which side to update for a label of another version, or
// its validation error.
func fallbackCard(state labelState, labelErr error) card {
	if state.missing() {
		return statusCard(KindStopped, "The agent is waiting for a prompt. It hasn't reported any next steps.", nil)
	}
	text := "The agent stopped without declaring its next steps."
	var version *VersionError
	switch {
	case errors.As(labelErr, &version):
		text += " " + version.Error()
	case labelErr != nil:
		text += " Its " + LabelKey + " label is not valid: " + labelErr.Error()
	}
	return statusCard(KindStopped, text, nil)
}

// blockedCard is a blocked agent's card: what its status says, with the
// picker on its screen when its harness's reader recognises one. When the
// screen shows a page of prompt, the prompt in the agent's own label, the card
// is of the whole prompt if Send can answer its questions together, and
// otherwise the picker's, with the label's question. Either is named by the
// prompt's id, whatever the card shows. For any other picker the question is
// the screen's, when it has one. A picker's options are its buttons
// alone, never also the ask's options, so a surface shows each once. The
// screen is read only for a harness with a reader. A screen that cannot be
// read costs the card its options, not the card: a blocked agent with no card
// is stuck unseen.
func (in *Inbox) blockedCard(ctx context.Context, t herdr.Terminal, prompt *Prompt) card {
	s := t.Status
	text := s.Msg
	if text == "" {
		text = "Needs you"
		if s.Kind != "" {
			text += " (" + s.Kind + ")"
		}
	}
	h := harnessOf(s.App)
	if h.picker() == nil {
		return statusCard(KindBlocked, text, nil)
	}
	screen, err := in.Herdr.Read(ctx, t.Address)
	if err != nil {
		c := statusCard(KindBlocked, text, nil)
		c.unread = true
		return c
	}
	page, labelled := shownPrompt(h, prompt, screen)
	if labelled && fillable(h, prompt.Questions) {
		return promptCard(*prompt)
	}
	c := screenCard(h, screen, text)
	if labelled {
		c.key = promptKey(*prompt)
		if page.at < len(prompt.Questions) {
			q := prompt.Questions[page.at]
			// The screen's text is broken into lines at the terminal's width.
			c.asks[0].Text = q.Text
			c.options = q.Options
		}
	}
	return c
}

// screenCard is the card of a blocked agent whose screen shows what h reads,
// and whose status says text.
func screenCard(h harness, screen, text string) card {
	p, ok := h.picker().read(screen)
	if !ok {
		return statusCard(KindBlocked, text, nil)
	}
	if p.asked == "" {
		return statusCard(KindBlocked, text, &p)
	}
	// Keyed without the countdown, which can stop while the prompt stays.
	c := statusCard(KindBlocked, p.asked, &p)
	c.asks[0].Text = p.Question
	return c
}

// item is card c of terminal t at turn, with its subjects claimed and its
// buttons.
func (in *Inbox) item(t herdr.Terminal, turn string, c card) Item {
	for i := range c.asks {
		a := &c.asks[i]
		a.Actions = append(optionActions(c.picker, c.options), in.claim(a)...)
		if a.isMerge() {
			// Only a composed command is shown.
			a.Command = ""
			if a.pin.full() && in.Merger != nil {
				a.Actions = append(a.Actions, a.mergeAction(a.pin))
			}
		}
	}
	it := Item{
		ID: ItemID(t.Address, t.Pid(), turn, c.key),
		Agent: Agent{
			Address: t.Address,
			Where:   t.Where(),
			Title:   t.Title,
			Harness: t.Status.App,
			Status:  t.Status.State,
			Pid:     t.Pid(),
			Turn:    t.Turn,
			Message: t.Status.Msg,
		},
		Asks:    c.asks,
		Actions: cardActions(t, c),
		Source:  c.source,
		Unread:  c.unread,
		picker:  c.picker,
		prompt:  c.prompt,
	}
	if c.digest != "" {
		it.Request, it.Digest = RequestID(t.Address, t.Pid(), c.request), c.digest
	}
	return it
}

// Action ids.
const (
	ActJump    = "jump"
	ActReply   = "reply"
	ActAnswer  = "answer"
	ActDismiss = "dismiss"
	ActMerge   = "merge"
	ActExit    = "exit"
	ActClose   = "close"
)

// optionPrefix starts the id of every picker option's action.
const optionPrefix = "option-"

// mergePrefix starts the id of Merge on an ask that leaves its commit, its
// method or both open. The id goes on with what the ask leaves open, so that a
// press merges as its card was read: merge-<commit>, merge-<method> or
// merge-<commit>-<method>. On an ask that names both, the id is ActMerge.
const mergePrefix = ActMerge + "-"

// mergeID matches the id of Merge: its groups are the commit and the method it
// carries.
var mergeID = regexp.MustCompile(`^` + ActMerge + `(?:-([0-9a-f]{40}))?(?:-(` + MethodSquash + `|` + MethodMerge + `|` + MethodRebase + `))?$`)

// mergeAction is Merge on ask a, merging as pin says.
func (a *Ask) mergeAction(pin MergePin) Action {
	id := ActMerge
	if a.pin.Head == "" {
		id += "-" + pin.Head
	}
	if a.pin.Method == "" {
		id += "-" + pin.Method
	}
	return Action{ID: id, Label: "Merge", Kind: ActionEffect, TellLater: true}
}

// pressedMerge is how action id merges for ask a. It is false when a has no
// such action: id must carry what a leaves open, and nothing else.
func (a *Ask) pressedMerge(id string) (MergePin, bool) {
	m := mergeID.FindStringSubmatch(id)
	if !a.isMerge() || m == nil || (m[1] == "") != (a.pin.Head != "") || (m[2] == "") != (a.pin.Method != "") {
		return MergePin{}, false
	}
	return MergePin{Head: a.pin.Head + m[1], Method: a.pin.Method + m[2]}, true
}

// stopped reports whether the agent in t is at its prompt, so that ending it
// ends no work.
func stopped(t herdr.Terminal) bool {
	return t.Status != nil && (t.Status.State == StateDone || t.Status.State == StateIdle)
}

// cardActions builds a card's own buttons, per ARCHITECTURE.md's card
// decision.
func cardActions(t herdr.Terminal, c card) []Action {
	jump := Action{ID: ActJump, Label: "Jump", Kind: ActionNavigate, Target: &Target{Terminal: t.Address}}
	dismiss := Action{ID: ActDismiss, Label: "Dismiss", Kind: ActionEffect}
	var actions []Action
	switch {
	case c.prompt != nil:
		return []Action{{ID: ActAnswer, Label: "Answer", Kind: ActionEffect, Input: InputChoices}, jump}
	case c.source == SourceLabel || c.asks[0].Kind == KindStopped:
		actions = []Action{{ID: ActReply, Label: "Reply", Kind: ActionEffect, Input: InputAnswers}, jump, dismiss}
	case c.asks[0].Kind == KindBlocked:
		// No Dismiss: hiding a blocked card leaves the agent stuck unseen.
		return []Action{jump}
	default:
		actions = []Action{jump, dismiss}
	}
	if c.finished && stopped(t) {
		if t.OverProgram() {
			actions = append(actions, Action{ID: ActExit, Label: "Exit agent", Kind: ActionEffect})
		}
		actions = append(actions, Action{ID: ActClose, Label: "Close terminal", Kind: ActionEffect})
	}
	return actions
}

// optionID is the id of option o's action on picker p,
// option-<n>-<digest>, where n is the number the harness draws, so that a
// press names the exact picker it was made on.
func (p *Picker) optionID(o PickerOption) string {
	return optionPrefix + strconv.Itoa(o.Number) + "-" + p.Digest
}

// optionActions returns one action per option of picker p, none without one,
// with the description options has of it. A typed option's takes the text to
// type.
func optionActions(p *Picker, options []Option) []Action {
	out := []Action{}
	if p == nil {
		return out
	}
	for _, o := range p.Options {
		a := Action{ID: p.optionID(o), Label: o.Label, Kind: ActionEffect}
		if o.Typed {
			a.Input = InputText
		} else if o.Number <= len(options) {
			a.Description = options[o.Number-1].Description
		}
		out = append(out, a)
	}
	return out
}

// digest is a short hash of parts, which it keeps apart, so that moving text
// from one part to the next changes it.
func digest(parts ...string) string {
	h := sha256.New()
	for i, p := range parts {
		if i > 0 {
			h.Write([]byte{0})
		}
		h.Write([]byte(p))
	}
	return hex.EncodeToString(h.Sum(nil))[:8]
}

// HerdrTurn is the turn key of Herdr's turn n.
func HerdrTurn(n uint64) string { return strconv.FormatUint(n, 10) }

// WriterTurn is the turn key of a label's turn n.
// Its prefix keeps a dismissal recorded under one counter from matching a
// turn of the other.
func WriterTurn(n uint64) string { return "w" + strconv.FormatUint(n, 10) }

// ItemID builds an item's id from its agent's address and foreground pid, its
// turn key and its card's key.
func ItemID(address string, pid int, turn, key string) string {
	return address + ":" + strconv.Itoa(pid) + ":" + turn + ":" + key
}

// RequestID names the request of the agent at address with pid that turn
// first raised: "<address>:<pid>:w<turn>".
func RequestID(address string, pid int, turn uint64) string {
	return address + ":" + strconv.Itoa(pid) + ":" + WriterTurn(turn)
}

// itemTurn matches a turn key: Herdr's turn, or a writer's after its w.
var itemTurn = regexp.MustCompile(`^w?[0-9]+$`)

// itemPid matches a pid as ItemID writes it.
var itemPid = regexp.MustCompile(`^[0-9]+$`)

// ParseItemID splits an item id into address, pid, turn key and key. The
// address may itself hold a colon, so it splits from the right.
func ParseItemID(id string) (address string, pid int, turn, key string, err error) {
	parts := strings.Split(id, ":")
	n := len(parts)
	if n < 4 {
		return "", 0, "", "", fmt.Errorf("item id %q is not <address>:<pid>:<turn>:<key>", id)
	}
	address, key, turn = strings.Join(parts[:n-3], ":"), parts[n-1], parts[n-2]
	if address == "" || key == "" {
		return "", 0, "", "", fmt.Errorf("item id %q is not <address>:<pid>:<turn>:<key>", id)
	}
	if !itemTurn.MatchString(turn) {
		return "", 0, "", "", fmt.Errorf("item id %q: turn %q is not a number or w and a number", id, turn)
	}
	pid, err = strconv.Atoi(parts[n-3])
	if err != nil || !itemPid.MatchString(parts[n-3]) {
		return "", 0, "", "", fmt.Errorf("item id %q: pid %q is not a number", id, parts[n-3])
	}
	return address, pid, turn, key, nil
}
