package inbox

import (
	"context"
	"fmt"
	"strconv"
	"strings"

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
}

// AskResolver says what a stopped (done or idle) agent asks. Resolvers run in
// order and the first to claim the agent decides its items; a claim with no
// asks means the agent owes nothing.
type AskResolver interface {
	Name() string
	Resolve(ctx context.Context, s Snapshot) (asks []ResolvedAsk, claimed bool, err error)
}

// SubjectProvider adds facts and actions to an item whose subject URL it
// recognises.
type SubjectProvider interface {
	Name() string
	Describe(ctx context.Context, item Item) (kind string, facts []Fact, actions []Action, ok bool, err error)
}

// Inbox computes items from Herdr's terminals.
type Inbox struct {
	Herdr     herdr.Client
	Resolvers []AskResolver
	Providers []SubjectProvider
}

// New returns the inbox with its resolvers in their fixed order: the
// `inbox.ask` label, then the generic fallback.
func New(client herdr.Client) *Inbox {
	return &Inbox{
		Herdr:     client,
		Resolvers: []AskResolver{LabelResolver{}, GenericResolver{}},
	}
}

// Items returns the items of every live terminal, leaving out those
// dismissed or snoozed for the current turn. A terminal that fails is left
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
	return items, errs, nil
}

// TerminalItems returns every item of one terminal, hidden ones included.
func (in *Inbox) TerminalItems(ctx context.Context, t herdr.Terminal) ([]Item, error) {
	if t.Status == nil || t.Status.App == "" {
		return nil, nil
	}
	var asks []ResolvedAsk
	source := ""
	switch t.Status.State {
	case StateBlocked:
		asks, source = []ResolvedAsk{blockedAsk(t.Status)}, GenericResolver{}.Name()
	case StateDone, StateIdle:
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
			ID: ItemID(t.Address, t.Turn, a.Position),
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
			position: a.Position,
		}
		if a.SubjectURL != "" {
			it.Subject = &Subject{URL: a.SubjectURL}
			if err := in.describe(ctx, &it); err != nil {
				return nil, err
			}
		}
		items = append(items, it)
	}
	return items, nil
}

func (in *Inbox) describe(ctx context.Context, it *Item) error {
	for _, p := range in.Providers {
		kind, facts, actions, ok, err := p.Describe(ctx, *it)
		if err != nil {
			return fmt.Errorf("%s provider on %s: %w", p.Name(), it.Subject.URL, err)
		}
		if ok {
			it.Subject.Kind, it.Subject.Facts = kind, facts
			it.Actions = append(it.Actions, actions...)
			return nil
		}
	}
	return nil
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

// ItemID builds an item's id from its agent's address and turn and the ask's
// position.
func ItemID(address string, turn uint64, position string) string {
	return address + ":" + strconv.FormatUint(turn, 10) + ":" + position
}

// ParseItemID splits an item id into address, turn and position. The address
// may itself hold a colon, so it splits from the right.
func ParseItemID(id string) (address string, turn uint64, position string, err error) {
	i := strings.LastIndex(id, ":")
	if i < 0 {
		return "", 0, "", fmt.Errorf("item id %q has no position", id)
	}
	position = id[i+1:]
	rest := id[:i]
	j := strings.LastIndex(rest, ":")
	if j <= 0 || position == "" {
		return "", 0, "", fmt.Errorf("item id %q is not <address>:<turn>:<position>", id)
	}
	turn, err = strconv.ParseUint(rest[j+1:], 10, 64)
	if err != nil {
		return "", 0, "", fmt.Errorf("item id %q: turn: %w", id, err)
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

func blockedAsk(s *herdr.Status) ResolvedAsk {
	text := s.Msg
	if text == "" {
		text = "Needs you"
		if s.Kind != "" {
			text += " (" + s.Kind + ")"
		}
	}
	return ResolvedAsk{Position: GenericPosition, Ask: Ask{Kind: KindBlocked, Text: text}}
}

// LabelResolver reads the `inbox.ask` label. It claims the agent when the
// label is for the current turn, and when the label cannot be read, in which
// case the agent gets an idle item saying so.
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
	if l.Turn != s.Terminal.Turn {
		return nil, false, nil
	}
	asks := make([]ResolvedAsk, len(l.Asks))
	for i, a := range l.Asks {
		asks[i] = ResolvedAsk{
			Position:   strconv.Itoa(i),
			Ask:        Ask{Kind: a.Kind, Text: a.Text, Options: a.Options, Command: a.Command},
			SubjectURL: a.Subject,
		}
	}
	return asks, true, nil
}

// GenericResolver claims every stopped agent with an idle item showing the
// last lines of its screen, after its harness's own interface (AgentOutput).
type GenericResolver struct{}

func (GenericResolver) Name() string { return "generic" }

func (GenericResolver) Resolve(_ context.Context, s Snapshot) ([]ResolvedAsk, bool, error) {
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
