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
	"time"

	"github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/herdr"
)

// Agent states, as Herdr reports them.
const (
	StateWorking = "working"
	StateBlocked = "blocked"
	StateDone    = "done"
	StateIdle    = "idle"
	StateError   = "error"
)

// SubjectProvider adds a kind, actions and facts to an item whose subject URL
// it recognises. Claim reads nothing, so computing items for `act` costs no
// fetch; only `ls` asks for Facts.
type SubjectProvider interface {
	// Claim reports whether the provider recognises url, and if so the
	// subject's kind and the actions it adds.
	Claim(url string) (kind string, actions []Action, ok bool)
	// Facts reads the facts about a URL the provider claimed. It returns by
	// ctx's deadline, and a fact it could not read becomes a fact saying so.
	Facts(ctx context.Context, url string) []Fact
}

// FactsTimeout bounds the reading of every subject's facts and merge command
// in one Items call, so a slow subject source costs cards their facts rather
// than holding up `ls`.
const FactsTimeout = 10 * time.Second

// Performer is the installed merge performer, ARCHITECTURE.md's "The merge
// performer".
type Performer interface {
	// Installed reports whether a performer is installed.
	Installed() bool
	// Compose returns the merge command for a pull request as GitHub's state
	// stands.
	Compose(ctx context.Context, prURL string) (MergeCommand, error)
	// Merge merges a pull request when the operator presses Merge.
	Merge(ctx context.Context, prURL string) ActResult
}

// MergeCommand is what the performer composes for a pull request: its form,
// the reason for a FormNone, and otherwise the command.
type MergeCommand struct {
	Form, Reason, Command string
}

// FormNone is the form of a pull request with nothing to merge yet.
const FormNone = "none"

// FactMerge is the fact a merge card gets when it has no command: why.
const FactMerge = "merge"

// Inbox computes items from Herdr's terminals.
type Inbox struct {
	Herdr     herdr.Client
	Providers []SubjectProvider
	// Performer offers and runs Merge; with none, no card offers it.
	Performer Performer
	// ReadTimeout bounds the subject reads of one Items call; zero means
	// FactsTimeout.
	ReadTimeout time.Duration

	// hiding is held by a press that hides, from reading the agent's one
	// `inbox.hidden` label to writing it, so that two at once in this process
	// both count.
	hiding sync.Mutex
	// picking is held by a press of a picker option, from reading the screen
	// to the last key or text it sends, so that another one in this process
	// goes by the screen this one left.
	picking sync.Mutex
}

// New returns the inbox that reads and writes Herdr through client.
func New(client herdr.Client) *Inbox {
	return &Inbox{Herdr: client}
}

// Items returns the items of every live terminal on this machine, leaving
// out hidden ones, with their subjects' facts. A terminal that fails is left
// out too, with its error in errs, so it hides no other agent's items; a
// terminal that ended since the list was read is left out silently.
func (in *Inbox) Items(ctx context.Context, nowMs int64) (items []Item, errs []error, err error) {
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
			errs = append(errs, err)
		default:
			items = append(items, Visible(in.TerminalItems(ctx, t), t, nowMs)...)
		}
	}
	in.readSubjects(ctx, items)
	return items, errs, nil
}

// composed is a merge command the performer composed, or why it could not.
type composed struct {
	mc  MergeCommand
	err error
}

// readSubjects fills in the facts of every claimed subject, and composes the
// command of every merge card, reading each distinct URL once, all at the
// same time, within the read timeout.
func (in *Inbox) readSubjects(ctx context.Context, items []Item) {
	timeout := in.ReadTimeout
	if timeout == 0 {
		timeout = FactsTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	facts := map[string][]Fact{}
	commands := map[string]composed{}
	factsSeen, commandsSeen := map[string]bool{}, map[string]bool{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, it := range items {
		if it.Subject == nil {
			continue
		}
		url := it.Subject.URL
		if it.provider != nil && !factsSeen[url] {
			factsSeen[url] = true
			wg.Go(func() {
				got := it.provider.Facts(ctx, url)
				mu.Lock()
				facts[url] = got
				mu.Unlock()
			})
		}
		if isMergeCard(it.Source, it.Ask.Kind, it.Subject) && !commandsSeen[url] {
			commandsSeen[url] = true
			wg.Go(func() {
				mc, err := in.compose(ctx, url)
				mu.Lock()
				commands[url] = composed{mc, err}
				mu.Unlock()
			})
		}
	}
	wg.Wait()
	for i := range items {
		it := &items[i]
		if it.Subject == nil {
			continue
		}
		if it.provider != nil {
			it.Subject.Facts = facts[it.Subject.URL]
		}
		if c, ok := commands[it.Subject.URL]; ok && isMergeCard(it.Source, it.Ask.Kind, it.Subject) {
			it.showComposed(c)
		}
	}
}

// errNoPerformer is why an inbox with no Performer composes nothing.
var errNoPerformer = errors.New("no merge performer is installed")

// compose asks the performer for prURL's merge command.
func (in *Inbox) compose(ctx context.Context, prURL string) (MergeCommand, error) {
	if in.Performer == nil {
		return MergeCommand{}, errNoPerformer
	}
	return in.Performer.Compose(ctx, prURL)
}

// showComposed puts the composed merge command on a merge card, in place of
// its ask's command. A card with no command to show gets why as a fact, and
// no Merge.
func (it *Item) showComposed(c composed) {
	switch {
	case c.err != nil:
		it.noMerge("could not compose the merge command: " + c.err.Error())
	case c.mc.Form == FormNone:
		it.noMerge("nothing to merge yet: " + c.mc.Reason)
	default:
		it.Ask.Command = c.mc.Command
	}
}

func (it *Item) noMerge(why string) {
	it.Ask.Command = ""
	// Cards about one URL share its facts, so the append must not write into
	// their array.
	it.Subject.Facts = append(slices.Clip(it.Subject.Facts), Fact{Name: FactMerge, Value: why})
	out := it.Actions[:0]
	for _, a := range it.Actions {
		if a.ID != ActMerge {
			out = append(out, a)
		}
	}
	it.Actions = out
}

// offers reports whether the item has the action id.
func (it *Item) offers(id string) bool {
	for _, a := range it.Actions {
		if a.ID == id {
			return true
		}
	}
	return false
}

// labelState is the state of an agent's `inbox.ask` label, as the card
// decision reads it.
type labelState int

const (
	labelMissing labelState = iota
	labelInvalid
	labelStarted
	labelEnded
)

// readLabel returns the state of t's `inbox.ask` label, with the label when it
// is valid and the validation error when it is not. A label whose pid is not
// the terminal's foreground pid is another agent's, so it counts as missing.
func readLabel(t herdr.Terminal) (labelState, AskLabel, error) {
	raw, ok := t.Labels[AskLabelKey]
	if !ok {
		return labelMissing, AskLabel{}, nil
	}
	l, err := ParseAskLabel(raw)
	switch {
	case err != nil:
		return labelInvalid, AskLabel{}, err
	case l.Pid != t.Pid():
		return labelMissing, AskLabel{}, nil
	case !l.Ended:
		return labelStarted, l, nil
	}
	return labelEnded, l, nil
}

// card is one card the decision made, before its buttons.
type card struct {
	source string
	ask    Ask
	key    string
	// subjectURL is what an ask's card is about, if anything.
	subjectURL string
	// picker is the picker a blocked agent's screen shows, if its harness's
	// reader recognised one.
	picker *Picker
	// screenErr is why a blocked agent's screen could not be read, if it
	// could not.
	screenErr error
}

// TerminalItems is the card decision in ARCHITECTURE.md, "The card decision",
// for one terminal: its cards from its Herdr status and the state of its
// `inbox.ask` label, as items with their buttons and claimed subjects, hidden
// ones included, without their facts. `ls` and `act` both decide through it.
func (in *Inbox) TerminalItems(ctx context.Context, t herdr.Terminal) []Item {
	if t.Status == nil || t.Status.App == "" {
		return nil
	}
	state, l, labelErr := readLabel(t)
	turn := HerdrTurn(t.Turn)
	if state == labelStarted || state == labelEnded {
		turn = WriterTurn(l.Turn)
	}
	var cards []card
	switch s := t.Status.State; {
	case s == StateBlocked:
		cards = []card{in.blockedCard(ctx, t)}
	case s == StateError:
		cards = []card{errorCard(t.Status.Msg)}
	case state == labelEnded:
		cards = askCards(l)
	case s != StateDone && s != StateIdle:
		// Working, with no ended turn: nothing to show yet.
	case state == labelMissing && t.Turn == 0:
		// No turn has run, as in an agent just started.
	default:
		cards = []card{fallbackCard(labelErr)}
	}
	installed := sync.OnceValue(in.performerInstalled)
	items := make([]Item, len(cards))
	for i, c := range cards {
		items[i] = in.item(t, turn, c, installed)
	}
	return items
}

// askCards returns one card per distinct ask of a label, in the label's
// order. Asks identical in what they ask are one card, whatever their ids.
// An ask's key is its id, or a digest of what it asks. An id an earlier ask
// took gives way to the digest, so a writer that repeats an id loses no ask.
func askCards(l AskLabel) []card {
	cards := []card{}
	sameAsk := map[string]bool{}
	taken := map[string]bool{}
	for _, a := range l.Asks {
		content := digest(a.Kind, a.Subject, a.Text, a.Command)
		if sameAsk[content] {
			continue
		}
		sameAsk[content] = true
		key := a.ID
		if key == "" || taken[key] {
			key = content
		}
		taken[key] = true
		cards = append(cards, card{
			source:     SourceLabel,
			ask:        Ask{Kind: a.Kind, Text: a.Text, Options: a.Options, Command: a.Command},
			key:        key,
			subjectURL: a.Subject,
		})
	}
	return cards
}

// statusCard is a card made from Herdr's status. Its key is its kind and a
// digest of what it shows, so a status card of another kind, or one showing
// something else, is another card.
func statusCard(kind, text string, p *Picker) card {
	shown := []string{text}
	if p != nil {
		shown = append(shown, p.Digest)
	}
	return card{source: SourceStatus, ask: Ask{Kind: kind, Text: text}, key: kind + "-" + digest(shown...), picker: p}
}

// errorCard is a failed agent's card, showing Herdr's status message.
func errorCard(msg string) card {
	if msg == "" {
		msg = "The agent reported an error"
	}
	return statusCard(KindError, msg, nil)
}

// fallbackCard is the card of an agent that stopped without declaring its
// next steps, with its label's validation error when the label was invalid.
func fallbackCard(labelErr error) card {
	text := "The agent stopped without declaring its next steps."
	if labelErr != nil {
		text += " Its " + AskLabelKey + " label is not valid: " + labelErr.Error()
	}
	return statusCard(KindStopped, text, nil)
}

// blockedCard is a blocked agent's card: what its status says, with the
// picker on its screen when its harness's reader recognises one, and the
// picker's question when it has one. The picker's options are its buttons
// alone, never also the ask's options, so a surface shows each once. The screen is read only for
// a harness with a reader. A screen that cannot be read costs the card its
// options, not the card: a blocked agent with no card is stuck unseen.
func (in *Inbox) blockedCard(ctx context.Context, t herdr.Terminal) card {
	s := t.Status
	text := s.Msg
	if text == "" {
		text = "Needs you"
		if s.Kind != "" {
			text += " (" + s.Kind + ")"
		}
	}
	if !ReadsPickers(s.App) {
		return statusCard(KindBlocked, text, nil)
	}
	screen, err := in.Herdr.Read(ctx, t.Address)
	if err != nil {
		c := statusCard(KindBlocked, text, nil)
		c.screenErr = err
		return c
	}
	p, ok := ReadPicker(s.App, screen)
	if !ok {
		return statusCard(KindBlocked, text, nil)
	}
	if p.asked == "" {
		return statusCard(KindBlocked, text, &p)
	}
	// Keyed without the countdown, which can stop while the prompt stays.
	c := statusCard(KindBlocked, p.asked, &p)
	c.ask.Text = p.Question
	return c
}

// item is card c of terminal t at turn, with its subject claimed and its
// buttons, offering Merge only if installed reports a performer.
func (in *Inbox) item(t herdr.Terminal, turn string, c card, installed func() bool) Item {
	it := Item{
		ID: ItemID(t.Address, t.Pid(), turn, c.key),
		Agent: Agent{
			Address: t.Address,
			Where:   t.Where(),
			Title:   t.Title,
			Harness: t.Status.App,
			Status:  t.Status.State,
		},
		Ask:    c.ask,
		Source: c.source,
		turn:   turn,
		key:    c.key,
		picker: c.picker,

		screenErr: c.screenErr,
	}
	var provided []Action
	if c.subjectURL != "" {
		it.Subject = &Subject{URL: c.subjectURL}
		provided = in.claim(&it)
	}
	it.Actions = actions(t, c, it.Subject, provided, installed)
	return it
}

// claim gives an item's subject to the first provider that recognises its
// URL, and returns the actions that provider adds.
func (in *Inbox) claim(it *Item) []Action {
	for _, p := range in.Providers {
		if kind, actions, ok := p.Claim(it.Subject.URL); ok {
			it.Subject.Kind, it.provider = kind, p
			return actions
		}
	}
	return nil
}

// Action ids.
const (
	ActJump        = "jump"
	ActReply       = "reply"
	ActDismiss     = "dismiss"
	ActSnooze      = "snooze"
	ActSnoozeAgent = "snooze-agent"
	ActMerge       = "merge"
)

// optionPrefix starts the id of every picker option's action.
const optionPrefix = "option-"

// actions builds every card's buttons, per ARCHITECTURE.md's card decision,
// from the card, its claimed subject, the actions that subject's provider
// adds, and whether a merge performer is installed.
func actions(t herdr.Terminal, c card, subject *Subject, provided []Action, performer func() bool) []Action {
	jump := Action{ID: ActJump, Label: "Jump", Kind: ActionNavigate, Scope: ScopeAgent, Target: &Target{Terminal: t.Address}}
	dismiss := Action{ID: ActDismiss, Label: "Dismiss", Kind: ActionEffect, Scope: ScopeItem}
	snooze := Action{ID: ActSnooze, Label: "Snooze", Kind: ActionEffect, Scope: ScopeItem, Input: InputDuration}
	snoozeAgent := Action{ID: ActSnoozeAgent, Label: "Snooze agent", Kind: ActionEffect, Scope: ScopeAgent, Input: InputDuration}
	switch {
	case c.source == SourceLabel:
		reply := Action{ID: ActReply, Label: "Reply", Kind: ActionEffect, Scope: ScopeItem, Input: InputText}
		out := append([]Action{reply, jump, dismiss, snooze, snoozeAgent}, provided...)
		if isMergeCard(c.source, c.ask.Kind, subject) && performer() {
			out = append(out, Action{ID: ActMerge, Label: "Merge", Kind: ActionEffect, Scope: ScopeItem})
		}
		return out
	case c.ask.Kind == KindBlocked:
		// No Dismiss: hiding a blocked card leaves the agent stuck unseen.
		return append(optionActions(c.picker), jump, snooze, snoozeAgent)
	}
	return []Action{jump, dismiss, snooze, snoozeAgent}
}

// isMergeCard reports whether a card is a merge card: a `merge` ask whose
// subject is a GitHub PR. Every merge card shows a composed command or why it
// has none, and offers Merge when a performer is installed.
func isMergeCard(source, kind string, subject *Subject) bool {
	return source == SourceLabel && kind == KindMerge && subject != nil && subject.Kind == SubjectGitHubPR
}

func (in *Inbox) performerInstalled() bool {
	return in.Performer != nil && in.Performer.Installed()
}

// optionID is the id of option o's action on picker p,
// option-<n>-<digest>, where n is the number the harness draws, so that a
// press names the exact picker it was made on.
func (p *Picker) optionID(o PickerOption) string {
	return optionPrefix + strconv.Itoa(o.Number) + "-" + p.Digest
}

// optionActions returns one action per option of picker p, if any. A typed
// option's takes the text to type.
func optionActions(p *Picker) []Action {
	if p == nil {
		return nil
	}
	out := make([]Action, 0, len(p.Options))
	for _, o := range p.Options {
		a := Action{ID: p.optionID(o), Label: o.Label, Kind: ActionEffect, Scope: ScopeItem}
		if o.Typed {
			a.Input = InputText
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
