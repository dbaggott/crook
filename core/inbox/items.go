package inbox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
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

// FactsTimeout bounds the fetching of every subject's facts in one Items
// call, so a slow subject source costs cards their facts rather than holding
// up `ls`.
const FactsTimeout = 10 * time.Second

// Merger merges a pull request when the operator presses Merge.
type Merger interface {
	Merge(ctx context.Context, prURL string) ActResult
}

// Inbox computes items from Herdr's terminals.
type Inbox struct {
	Herdr     herdr.Client
	Providers []SubjectProvider
	// Merger runs Merge; with none, pressing it is an error.
	Merger Merger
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
	in.addFacts(ctx, items)
	return items, errs, nil
}

// addFacts fills in the facts of every claimed subject, reading each distinct
// URL once, all at the same time, within FactsTimeout.
func (in *Inbox) addFacts(ctx context.Context, items []Item) {
	ctx, cancel := context.WithTimeout(ctx, FactsTimeout)
	defer cancel()
	facts := map[string][]Fact{}
	seen := map[string]bool{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, it := range items {
		if it.provider == nil || seen[it.Subject.URL] {
			continue
		}
		url := it.Subject.URL
		seen[url] = true
		wg.Add(1)
		go func(p SubjectProvider) {
			defer wg.Done()
			got := p.Facts(ctx, url)
			mu.Lock()
			facts[url] = got
			mu.Unlock()
		}(it.provider)
	}
	wg.Wait()
	for i := range items {
		if items[i].provider != nil {
			items[i].Subject.Facts = facts[items[i].Subject.URL]
		}
	}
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
	// writer is the writer of the label an ask's card came from.
	writer string
	// picker is the picker a blocked agent's screen shows, if its harness's
	// reader recognised one.
	picker *Picker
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
	items := make([]Item, len(cards))
	for i, c := range cards {
		items[i] = in.item(t, turn, c)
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
			writer:     l.Writer,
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
// options of the picker on its screen when its harness's reader recognises
// one, and the picker's question when it has one. The screen is read only for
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
		return statusCard(KindBlocked, text, nil)
	}
	p, ok := ReadPicker(s.App, screen)
	if !ok {
		return statusCard(KindBlocked, text, nil)
	}
	if p.Question != "" {
		text = p.Question
	}
	c := statusCard(KindBlocked, text, &p)
	for _, o := range p.Options {
		c.ask.Options = append(c.ask.Options, o.Label)
	}
	return c
}

// item is card c of terminal t at turn, with its subject claimed and its
// buttons.
func (in *Inbox) item(t herdr.Terminal, turn string, c card) Item {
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
	}
	var provided []Action
	if c.subjectURL != "" {
		it.Subject = &Subject{URL: c.subjectURL}
		provided = in.claim(&it)
	}
	it.Actions, it.optionKeys = actions(t, c, it.Subject, provided)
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

// actions builds every card's buttons, per ARCHITECTURE.md's card decision,
// from the card, its claimed subject and the actions that subject's provider
// adds. It returns the keys each picker option's action presses, by action id.
func actions(t herdr.Terminal, c card, subject *Subject, provided []Action) ([]Action, map[string][]string) {
	jump := Action{ID: ActJump, Label: "Jump", Kind: ActionNavigate, Scope: ScopeAgent, Target: &Target{Terminal: t.Address}}
	dismiss := Action{ID: ActDismiss, Label: "Dismiss", Kind: ActionEffect, Scope: ScopeItem}
	snooze := Action{ID: ActSnooze, Label: "Snooze", Kind: ActionEffect, Scope: ScopeItem, Input: InputDuration}
	snoozeAgent := Action{ID: ActSnoozeAgent, Label: "Snooze agent", Kind: ActionEffect, Scope: ScopeAgent, Input: InputDuration}
	switch {
	case c.source == SourceLabel:
		reply := Action{ID: ActReply, Label: "Reply", Kind: ActionEffect, Scope: ScopeItem, Input: InputText}
		out := append([]Action{reply, jump, dismiss, snooze, snoozeAgent}, provided...)
		if offersMerge(c, subject) {
			out = append(out, Action{ID: ActMerge, Label: "Merge", Kind: ActionEffect, Scope: ScopeItem})
		}
		return out, nil
	case c.ask.Kind == KindBlocked:
		// No Dismiss: hiding a blocked card leaves the agent stuck unseen.
		out, keys := optionActions(c.picker)
		return append(out, jump, snooze, snoozeAgent), keys
	}
	return []Action{jump, dismiss, snooze, snoozeAgent}, nil
}

// offersMerge reports whether an ask's card gets Merge: a merge ask about a
// pull request, written by dnbg, whose merge script it runs.
func offersMerge(c card, s *Subject) bool {
	return c.writer == WriterDnbg && c.ask.Kind == KindMerge && s != nil && s.Kind == SubjectGitHubPR
}

// optionActions returns one action per option of picker p, if any, each with
// the id option-<n>-<digest>, where n is the number the harness draws, so
// that a press names the exact picker it was made on, and the keys that
// select each one by its id.
func optionActions(p *Picker) ([]Action, map[string][]string) {
	if p == nil {
		return nil, nil
	}
	keys := make(map[string][]string, len(p.Options))
	out := make([]Action, 0, len(p.Options))
	for _, o := range p.Options {
		id := "option-" + strconv.Itoa(o.Number) + "-" + p.Digest
		keys[id] = o.Keys
		out = append(out, Action{ID: id, Label: o.Label, Kind: ActionEffect, Scope: ScopeItem})
	}
	return out, keys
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
