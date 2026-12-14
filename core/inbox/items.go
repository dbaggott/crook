package inbox

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/herdr"
)

// ScreenLines is how many lines of the screen a generic idle item shows.
const ScreenLines = 15

// GenericPosition is the position of an item no label wrote. It is not a
// number, so its dismiss and snooze keys never collide with a label's asks.
const GenericPosition = "g"

// Agent states, as Herdr reports them.
const (
	StateWorking = "working"
	StateBlocked = "blocked"
	StateDone    = "done"
	StateIdle    = "idle"
	StateError   = "error"
)

// Snapshot is one stopped agent terminal as resolvers see it.
type Snapshot struct {
	Terminal herdr.Terminal
	// Screen returns the terminal's screen text, read on first call.
	Screen func() (string, error)
}

// ResolvedAsk is one ask a resolver found, at its position in the agent's
// list of asks.
type ResolvedAsk struct {
	Position string
	Ask      Ask
	// SubjectURL is what the ask is about, if anything.
	SubjectURL string
	// Writer is the writer of the label the ask came from, if any.
	Writer string
	// Picker is the picker a blocked agent's screen shows, if its harness's
	// reader recognised one.
	Picker *Picker
}

// AskResolver says what a stopped (done, idle or error) agent asks. Resolvers
// run in order and the first to claim the agent decides its items; a claim with
// no asks means the agent owes nothing.
type AskResolver interface {
	Name() string
	Resolve(ctx context.Context, s Snapshot) (asks []ResolvedAsk, claimed bool, err error)
}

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
	Resolvers []AskResolver
	Providers []SubjectProvider
	// Merger runs Merge; with none, pressing it is an error.
	Merger Merger
}

// New returns the inbox with its resolvers in their fixed order: the
// `inbox.ask` label, then the generic fallback.
func New(client herdr.Client) *Inbox {
	return &Inbox{
		Herdr:     client,
		Resolvers: []AskResolver{LabelResolver{}, GenericResolver{}},
	}
}

// Items returns the items of every live terminal on this machine, leaving
// out those dismissed or snoozed for the current turn, with their subjects'
// facts. A terminal that fails is left out too, with its error in errs, so it
// hides no other agent's items; a terminal that ended since the list was read
// is left out silently.
func (in *Inbox) Items(ctx context.Context, nowMs int64) (items []Item, errs []error, err error) {
	addrs, err := in.Herdr.List(ctx)
	if err != nil {
		return nil, nil, err
	}
	items = []Item{}
	for _, a := range addrs {
		t, err := in.Herdr.Get(ctx, a)
		if herdr.IsNotFound(err) {
			continue
		}
		if err == nil {
			var its []Item
			if its, err = in.TerminalItems(ctx, t); err == nil {
				items = append(items, Visible(its, t, nowMs)...)
			}
		}
		if err != nil {
			errs = append(errs, err)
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

// TerminalItems returns every item of one terminal, hidden ones included,
// with their subjects claimed but without their facts.
//
// An agent whose `inbox.ask` label counts turns itself and says its turn has
// ended gets that label's asks unless Herdr reports it blocked or in error,
// since a harness may go on reporting `working` after the turn ends, while
// background work it started runs. Any other agent gets items by Herdr's
// status and turn.
func (in *Inbox) TerminalItems(ctx context.Context, t herdr.Terminal) ([]Item, error) {
	if t.Status == nil || t.Status.App == "" {
		return nil, nil
	}
	var asks []ResolvedAsk
	source, turn := "", HerdrTurn(t.Turn)
	l, ended := endedLabel(t)
	switch {
	case t.Status.State == StateBlocked:
		asks, source = []ResolvedAsk{in.blockedAsk(ctx, t)}, GenericResolver{}.Name()
	case ended && t.Status.State != StateError:
		asks, source, turn = labelAsks(l), LabelResolver{}.Name(), WriterTurn(l.Turn)
	case t.Status.State == StateDone, t.Status.State == StateIdle, t.Status.State == StateError:
		snap := Snapshot{Terminal: t, Screen: in.screen(ctx, t.Address)}
		for _, r := range in.Resolvers {
			got, claimed, err := r.Resolve(ctx, snap)
			if err != nil {
				return nil, fmt.Errorf("%s resolver on %s: %w", r.Name(), t.Address, err)
			}
			if claimed {
				asks, source = got, r.Name()
				break
			}
		}
	default:
		return nil, nil
	}
	items := make([]Item, 0, len(asks))
	for _, a := range asks {
		it := Item{
			ID: ItemID(t.Address, turn, a.Position),
			Agent: Agent{
				Address: t.Address,
				Where:   t.Where(),
				Title:   t.Title,
				Harness: t.Status.App,
				Status:  t.Status.State,
			},
			Ask:      a.Ask,
			Actions:  actionsFor(t, a.Ask.Kind),
			Source:   source,
			turn:     turn,
			position: a.Position,
		}
		if a.Picker != nil {
			it.Actions, it.optionKeys = optionActions(*a.Picker, it.Actions)
		}
		if a.SubjectURL != "" {
			it.Subject = &Subject{URL: a.SubjectURL}
			in.claim(&it)
		}
		if offersMerge(a, it.Subject) {
			it.Actions = append(it.Actions, Action{ID: ActMerge, Label: "Merge", Kind: ActionEffect, Scope: ScopeItem})
		}
		items = append(items, it)
	}
	return items, nil
}

// endedLabel returns t's `inbox.ask` label when it counts turns itself and
// says its turn has ended.
func endedLabel(t herdr.Terminal) (AskLabel, bool) {
	raw, ok := t.Labels[AskLabelKey]
	if !ok {
		return AskLabel{}, false
	}
	l, err := ParseAskLabel(raw)
	return l, err == nil && l.Ended != nil && *l.Ended
}

// offersMerge reports whether an ask gets Merge: a merge ask about a pull
// request, written by dnbg, whose merge script it runs.
func offersMerge(a ResolvedAsk, s *Subject) bool {
	return a.Writer == WriterDnbg && a.Ask.Kind == KindMerge && s != nil && s.Kind == SubjectGitHubPR
}

// claim gives an item's subject to the first provider that recognises its
// URL.
func (in *Inbox) claim(it *Item) {
	for _, p := range in.Providers {
		if kind, actions, ok := p.Claim(it.Subject.URL); ok {
			it.Subject.Kind, it.provider = kind, p
			it.Actions = append(it.Actions, actions...)
			return
		}
	}
}

func (in *Inbox) screen(ctx context.Context, address string) func() (string, error) {
	var text string
	var err error
	read := false
	return func() (string, error) {
		if !read {
			text, err = in.Herdr.Read(ctx, address)
			read = true
		}
		return text, err
	}
}

// HerdrTurn is the turn key of Herdr's turn n.
func HerdrTurn(n uint64) string { return strconv.FormatUint(n, 10) }

// WriterTurn is the turn key of turn n of a label that counts turns itself.
// Its prefix keeps a dismiss or snooze recorded under one counter from
// matching a turn of the other.
func WriterTurn(n uint64) string { return "w" + strconv.FormatUint(n, 10) }

// ItemID builds an item's id from its agent's address, its turn key and the
// ask's position.
func ItemID(address, turn, position string) string {
	return address + ":" + turn + ":" + position
}

// itemTurn matches a turn key: Herdr's turn, or a writer's after its w.
var itemTurn = regexp.MustCompile(`^w?[0-9]+$`)

// ParseItemID splits an item id into address, turn key and position. The
// address may itself hold a colon, so it splits from the right.
func ParseItemID(id string) (address, turn, position string, err error) {
	i := strings.LastIndex(id, ":")
	if i < 0 {
		return "", "", "", fmt.Errorf("item id %q has no position", id)
	}
	position = id[i+1:]
	rest := id[:i]
	j := strings.LastIndex(rest, ":")
	if j <= 0 || position == "" {
		return "", "", "", fmt.Errorf("item id %q is not <address>:<turn>:<position>", id)
	}
	turn = rest[j+1:]
	if !itemTurn.MatchString(turn) {
		return "", "", "", fmt.Errorf("item id %q: turn %q is not a number or w and a number", id, turn)
	}
	return rest[:j], turn, position, nil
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

func actionsFor(t herdr.Terminal, kind string) []Action {
	jump := Action{ID: ActJump, Label: "Jump", Kind: ActionNavigate, Scope: ScopeAgent, Target: &Target{Terminal: t.Address}}
	snooze := Action{ID: ActSnooze, Label: "Snooze", Kind: ActionEffect, Scope: ScopeItem, Input: InputDuration}
	snoozeAgent := Action{ID: ActSnoozeAgent, Label: "Snooze agent", Kind: ActionEffect, Scope: ScopeAgent, Input: InputDuration}
	if kind == KindBlocked {
		// No dismiss: hiding a blocked card leaves the agent stuck unseen.
		return []Action{jump, snooze, snoozeAgent}
	}
	reply := Action{ID: ActReply, Label: "Reply", Kind: ActionEffect, Scope: ScopeItem, Input: InputText}
	dismiss := Action{ID: ActDismiss, Label: "Dismiss", Kind: ActionEffect, Scope: ScopeItem}
	return []Action{reply, jump, dismiss, snooze, snoozeAgent}
}

// blockedAsk is a blocked agent's ask: what its status says, with the
// options of the picker on its screen when its harness's reader recognises
// one, and the picker's question when it has one. The screen is read only for
// a harness with a reader. A screen that cannot be read costs the card its
// options, not the card: a blocked agent with no card is stuck unseen.
func (in *Inbox) blockedAsk(ctx context.Context, t herdr.Terminal) ResolvedAsk {
	s := t.Status
	text := s.Msg
	if text == "" {
		text = "Needs you"
		if s.Kind != "" {
			text += " (" + s.Kind + ")"
		}
	}
	ask := ResolvedAsk{Position: GenericPosition, Ask: Ask{Kind: KindBlocked, Text: text}}
	if !ReadsPickers(s.App) {
		return ask
	}
	screen, err := in.screen(ctx, t.Address)()
	if err != nil {
		return ask
	}
	p, ok := ReadPicker(s.App, screen)
	if !ok {
		return ask
	}
	if p.Question != "" {
		ask.Ask.Text = p.Question
	}
	for _, o := range p.Options {
		ask.Ask.Options = append(ask.Ask.Options, o.Label)
	}
	ask.Picker = &p
	return ask
}

// optionActions puts one action per picker option before actions, each
// with the id option-<n>-<digest>, where n is the number the harness draws,
// so that a press names the exact picker it was made on. It returns the keys
// that select each one by its id.
func optionActions(p Picker, actions []Action) ([]Action, map[string][]string) {
	keys := make(map[string][]string, len(p.Options))
	out := make([]Action, 0, len(p.Options)+len(actions))
	for _, o := range p.Options {
		id := "option-" + strconv.Itoa(o.Number) + "-" + p.Digest
		keys[id] = o.Keys
		out = append(out, Action{ID: id, Label: o.Label, Kind: ActionEffect, Scope: ScopeItem})
	}
	return append(out, actions...), keys
}

// LabelResolver reads the `inbox.ask` label. It claims the agent when the
// label is for the current turn, and when the label cannot be read, in which
// case the agent gets an idle item saying so. A label that counts turns itself
// and says a turn has started leaves the agent to the next resolver: its turn
// ended without the label being written, as an interrupted one does.
type LabelResolver struct{}

func (LabelResolver) Name() string { return "label" }

func (LabelResolver) Resolve(_ context.Context, s Snapshot) ([]ResolvedAsk, bool, error) {
	raw, ok := s.Terminal.Labels[AskLabelKey]
	if !ok {
		return nil, false, nil
	}
	l, err := ParseAskLabel(raw)
	if err != nil {
		return []ResolvedAsk{{
			Position: GenericPosition,
			Ask:      Ask{Kind: KindIdle, Text: "The " + AskLabelKey + " label could not be read: " + err.Error()},
		}}, true, nil
	}
	if l.Ended != nil || l.Turn != s.Terminal.Turn {
		return nil, false, nil
	}
	return labelAsks(l), true, nil
}

// labelAsks returns a label's asks, each at its index in the label.
func labelAsks(l AskLabel) []ResolvedAsk {
	asks := make([]ResolvedAsk, len(l.Asks))
	for i, a := range l.Asks {
		asks[i] = ResolvedAsk{
			Position:   strconv.Itoa(i),
			Ask:        Ask{Kind: a.Kind, Text: a.Text, Options: a.Options, Command: a.Command},
			SubjectURL: a.Subject,
			Writer:     l.Writer,
		}
	}
	return asks
}

// GenericResolver claims every stopped agent with an idle item showing the
// last lines of its screen, after its harness's own interface (AgentOutput).
// A done or idle agent at turn 0 has finished no turn in its terminal, as one
// just started has, so it gets no item: Herdr advances the turn when an agent
// stops. An error at turn 0 is an agent that failed to start, and gets one.
type GenericResolver struct{}

func (GenericResolver) Name() string { return "generic" }

func (GenericResolver) Resolve(_ context.Context, s Snapshot) ([]ResolvedAsk, bool, error) {
	if s.Terminal.Turn == 0 && s.Terminal.Status.State != StateError {
		return nil, true, nil
	}
	text, err := s.Screen()
	if err != nil {
		return nil, false, err
	}
	text = AgentOutput(s.Terminal.Status.App, text)
	return []ResolvedAsk{{Position: GenericPosition, Ask: Ask{Kind: KindIdle, Text: LastLines(text, ScreenLines)}}}, true, nil
}

// LastLines returns the last n lines of text that has had its trailing blank
// lines removed.
func LastLines(text string, n int) string {
	lines := strings.Split(strings.TrimRight(text, " \t\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
