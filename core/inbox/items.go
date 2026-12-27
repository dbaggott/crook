package inbox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/dbaggott/crook/core/integration"
	"github.com/dbaggott/crook/core/process"
	"github.com/dbaggott/crook/core/store"
)

// Agent states.
const (
	StateWorking = "working"
	StateBlocked = "blocked"
	StateDone    = "done"
	StateIdle    = "idle"
	StateError   = "error"
)

// Inbox computes the agents' cards and carries out presses on them.
type Inbox struct {
	// Store holds the agents' records, and Integrations what they may run in,
	// each bounded.
	Store        *store.Store
	Integrations []integration.Integration
	// Panes are the tmux panes that agents in no integration may run in; with
	// none, none is answered there.
	Panes Panes
	// Processes says which of the agents' processes run.
	Processes process.Table
	Providers []SubjectProvider
	// Merger composes and runs Merge; with none, no card offers it.
	Merger Merger
	// WaitFor is how long a card that is new waits for the operator's assistant
	// before it is shown; 0 or a nil WaitFor is not at all.
	WaitFor func(Item) time.Duration
	// ReadTimeout bounds one Read call; zero means FactsTimeout.
	ReadTimeout time.Duration

	// picking is held by a press of a picker option, from reading the screen
	// to the last key or text it sends, so that another one in this process
	// goes by the screen this one left.
	picking sync.Mutex

	// terminate asks the processes of a group to end.
	terminate func(group int) error
}

// New returns the inbox of the agents of this machine, whose records are in s
// and which may run in integrations.
func New(s *store.Store, integrations []integration.Integration) *Inbox {
	var in []integration.Integration
	for _, g := range integrations {
		in = append(in, bounded{g})
	}
	return &Inbox{
		Store: s, Integrations: in, Processes: process.System{},
		terminate: func(group int) error { return syscall.Kill(-group, syscall.SIGTERM) },
	}
}

// Listing is the agents' cards as read once.
type Listing struct {
	// Items are the cards to show, leaving out dismissed ones, with no facts.
	Items []Item
	// Waiting are the cards that wait for the operator's assistant, which no
	// surface shows yet.
	Waiting []Item
	// Unread are the places, the records and the decisions that could not be
	// read, whose cards are left out.
	Unread []integration.Unread
	// Unreadable are the integrations that could not be read at all. Items has
	// the cards that the records of their agents alone make.
	Unreadable []Unreadable
}

// Whole reports whether every agent was read, and its screen where its card
// needs it.
func (l Listing) Whole() bool {
	return len(l.Unread) == 0 && len(l.Unreadable) == 0 && !slices.ContainsFunc(l.Items, func(it Item) bool { return it.Unread })
}

// Items returns the card of every agent on this machine that has one, and then
// of every open decision. One that can't be read hides no other's. It drops the records of the agents whose
// process has ended.
func (in *Inbox) Items(ctx context.Context) (Listing, error) {
	l := Listing{Items: []Item{}}
	records, err := in.Store.All()
	if records == nil && err != nil {
		return l, err
	}
	if err != nil {
		l.Unread = append(l.Unread, integration.Unread{Address: "crook's store", Err: err})
	}
	ended := func(name store.Agent) bool { return !in.Processes.Runs(name.Process) }
	maps.DeleteFunc(records, func(name store.Agent, _ store.Record) bool { return ended(name) })
	// What can't be removed is left out all the same.
	_ = in.Store.Prune(ended)
	asked, unread, err := in.Store.OpenDecisions(time.Now())
	if err != nil {
		return l, err
	}
	for _, err := range unread {
		// No agent is in an integration of that name, so none is taken for it.
		l.Unread = append(l.Unread, integration.Unread{Integration: "decisions", Address: "crook's store", Err: err})
	}
	list := func(it Item) {
		if it.WaitsPast(time.Now()) {
			l.Waiting = append(l.Waiting, it)
		} else {
			l.Items = append(l.Items, it)
		}
	}
	live := map[string]agent{}
	add := func(a agent) {
		live[a.name.String()] = a
		if it, ok := in.card(ctx, a); ok {
			list(it)
		}
	}
	failed := map[string]bool{}
	for _, g := range in.Integrations {
		agents, unread, err := g.Agents(ctx)
		if uninstalled(err, had(records, g)) {
			continue
		}
		if err != nil {
			failed[g.Name()] = true
			l.Unreadable = append(l.Unreadable, Unreadable{Integration: g.Name(), Title: g.Title(), Error: err.Error()})
			continue
		}
		l.Unread = append(l.Unread, unread...)
		for _, seen := range agents {
			name, ok, err := in.nameOf(seen.Pid, "", records)
			if !ok || err != nil {
				continue
			}
			a := agent{name: name, in: g, seen: seen}
			a.record, a.recorded = records[name]
			delete(records, name)
			in.together(ctx, &a)
			in.inherit(ctx, &a)
			if now := a.record; a.recorded && a.saw(&now) {
				// It counts only once g can't be read, and the next read tries
				// again.
				_ = in.Store.Update(name, func(r *store.Record, exists bool) error {
					if exists {
						a.saw(r)
					}
					return nil
				})
			}
			add(a)
		}
	}
	var outside []agent
	for _, name := range slices.SortedFunc(maps.Keys(records), func(a, b store.Agent) int { return strings.Compare(a.String(), b.String()) }) {
		r := records[name]
		outside = append(outside, agent{name: name, record: r, recorded: true, unreadable: failed[r.Integration]})
	}
	// At once, since a tmux server that hangs holds up each of its own.
	var seating sync.WaitGroup
	for i := range outside {
		seating.Go(func() { in.seat(ctx, &outside[i]) })
	}
	seating.Wait()
	for _, a := range outside {
		add(a)
	}
	for _, d := range asked {
		list(in.decisionItem(d, live[d.Asker.Agent]))
	}
	return l, nil
}

// card returns a's card unless it has none or the operator dismissed it.
func (in *Inbox) card(ctx context.Context, a agent) (Item, bool) {
	it, ok := in.AgentItem(ctx, a)
	return it, ok && a.record.Dismissed != it.Dismissed()
}

// Ended reports whether an agent with a record has ended that no integration
// reports the end of: one in none, or in one of unreadable.
func (in *Inbox) Ended(unreadable []Unreadable) bool {
	records, _ := in.Store.All()
	for name, r := range records {
		told := r.Integration != "" && !slices.ContainsFunc(unreadable, func(u Unreadable) bool { return u.Integration == r.Integration })
		if !told && !in.Processes.Runs(name.Process) {
			return true
		}
	}
	return false
}

// MayBe reports whether the agent of it, a card listed before, may still have
// it: its process runs, and it is in one of unreadable, which a later list may
// read.
func (in *Inbox) MayBe(it Item, unreadable []Unreadable) bool {
	if !slices.ContainsFunc(unreadable, func(u Unreadable) bool { return u.Integration == it.Agent.Integration }) {
		return false
	}
	a, _, _, err := ParseItemID(it.ID)
	return err == nil && in.Processes.Runs(a.Process)
}

// reportState is the state of an agent's report, as the card decision reads
// it.
type reportState int

const (
	reportMissing reportState = iota
	reportRefused
	reportStarted
	reportEnded
)

// wire is the state as ReportState's State names it.
func (s reportState) wire() string {
	return [...]string{"none", "refused", "started", "ended"}[s]
}

// readReport returns the state of the agent's report, with the report when it
// is valid, and the validation error when it is not.
func readReport(r store.Record) (reportState, Report, error) {
	if !r.Reported() {
		return reportMissing, Report{}, nil
	}
	rep, err := ParseReport(r.Report)
	switch {
	case err != nil:
		return reportRefused, Report{}, err
	case !rep.Ended:
		return reportStarted, rep, nil
	}
	return reportEnded, rep, nil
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
	// them, when the agent's report has them.
	options []Option
	// prompt are the questions of the prompt the card answers as a whole.
	prompt []PromptQuestion
	// unread marks a blocked agent whose screen could not be read.
	unread bool
	// finished marks the card of an agent with nothing left to do, which
	// offers Exit agent and Close terminal while the agent is stopped.
	finished bool
	// decision marks the card of a decision, whose Reply types to no agent.
	decision bool
	// listener is where a hook or a window listens for the answer to prompt, and promptID the
	// prompt's id.
	listener, promptID string
	// inPane is whether the card of an agent in no integration is of the prompt
	// on its pane's screen, where the answer goes, and waited the id of that
	// prompt.
	inPane bool
	waited string
	// request is the turn that first raised the asks of a card made from a
	// turn's asks, and digest a digest of them; a status card has neither.
	request uint64
	digest  string
	// context is what the agent said beyond what the card's asks show, and
	// contextRead whether crook read all that it said.
	context     string
	contextRead bool
}

// AgentItem is the card decision in ARCHITECTURE.md, "The card decision", for
// one agent: its card, if it has one, from its status and the state of its
// report, as an item with its buttons and claimed subjects, also when it is
// dismissed, without facts. `ls` and `act` both decide through it.
func (in *Inbox) AgentItem(ctx context.Context, a agent) (Item, bool) {
	if a.record.Off || a.left() || a.in != nil && a.seen.Harness == "" {
		return Item{}, false
	}
	state, r, reportErr := readReport(a.record)
	turn := CountedTurn(a.turns())
	if state == reportStarted || state == reportEnded {
		turn = WriterTurn(r.Turn)
	}
	made := func(c card) (Item, bool) {
		it := in.item(a, turn, c)
		it.Report = &ReportState{Raw: a.record.Report, State: state.wire()}
		if reportErr != nil {
			it.Report.Error = reportErr.Error()
		}
		return it, true
	}
	ofTurn := func(c card) (Item, bool) {
		it, ok := made(c)
		it.waitsUntilMs = a.record.WaitsUntilMs
		for i := range min(len(it.Asks), len(a.record.Suggested)) {
			it.Asks[i].Suggestions = a.record.Suggested[i]
		}
		return it, ok
	}
	switch s, message := a.status(); {
	case s == StateBlocked:
		c := in.blockedCard(ctx, a, r.Prompt)
		if p := preludeOf(a, r.Prompt, c); p != nil {
			c.context, c.contextRead = quotable(p.Said), p.Read
		}
		return made(c)
	case s == StateError && state == reportEnded && hasAsk(r.Asks, KindLimited):
		// Only the writer knows the failure was the usage limit.
		return ofTurn(turnCard(a.record, r))
	case s == StateError:
		return made(errorCard(message))
	case state == reportEnded && len(r.Asks) > 0:
		return ofTurn(turnCard(a.record, r))
	case state == reportEnded:
		return Item{}, false
	case s != StateDone && s != StateIdle:
		// Working, with no ended turn: nothing to show yet.
		return Item{}, false
	case state == reportMissing && a.turns() == 0:
		// No turn has run, as in an agent just started.
		return Item{}, false
	}
	c := fallbackCard(state, reportErr, a.record.Final)
	// A started or refused report is the contract's: a turn that was cut off,
	// or a writer of another version, may still owe work.
	c.finished = state == reportMissing
	return made(c)
}

// turnCard is the card of the ended report r, which record has.
func turnCard(record store.Record, r Report) card {
	c := askCard(r)
	c.context, c.contextRead = quotable(contextText(record.Context)), record.Context.Read
	c.finished = hasAsk(r.Asks, KindDone)
	return c
}

// hasAsk reports whether asks has one of kind.
func hasAsk(asks []ReportAsk, kind string) bool {
	return slices.ContainsFunc(asks, func(a ReportAsk) bool { return a.Kind == kind })
}

// fallbackPrefix starts the key of every fallback card.
const fallbackPrefix = KindStopped + "-"

// askCardKey is the key of a card made from asks. The turn in the card's id
// names it already, since a writer gives every turn end a number of its own.
const askCardKey = "turn"

// askCard returns the card of an ended report: its distinct asks, in the
// report's order. An ask's key is its id, or a digest of what it asks. An id an
// earlier ask took gives way to the digest, so a writer that repeats an id
// loses no ask. Its command and options are without control characters, since
// the operator copies the one into a terminal and Reply types the other there.
func askCard(r Report) card {
	c := card{source: SourceReport, key: askCardKey, request: r.RequestTurn(), digest: AsksDigest(r.Asks)}
	taken := map[string]bool{}
	for _, a := range DistinctAsks(r.Asks) {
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
func askDigest(a ReportAsk) string {
	return digest(append([]string{a.Kind, a.Subject, a.Text, a.Command, a.Head, a.Method}, a.Options...)...)
}

// DistinctAsks are asks with each ask that is identical to an earlier one in
// what it asks left out, whatever their ids: the asks of the card they make.
func DistinctAsks(asks []ReportAsk) []ReportAsk {
	seen := map[string]bool{}
	var out []ReportAsk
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
func AsksDigest(asks []ReportAsk) string {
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

// statusCard is a card made from the agent's status, with one ask. Its key, and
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

// errorCard is a failed agent's card, showing what its status says.
func errorCard(msg string) card {
	if msg == "" {
		msg = "The agent reported an error"
	}
	return statusCard(KindError, msg, nil)
}

// fallbackCard is the card of an agent that waits for a prompt with no ended
// report. When it has none, the text claims neither a finished turn nor that
// the agent can't report: it may have just started, or resumed, where another
// agent ran a turn. A refused one's says why it could not be read: which side to
// update for a report of another version, or its validation error. final is what
// the agent ended the turn on, when that is known.
func fallbackCard(state reportState, reportErr error, final string) card {
	if state == reportMissing {
		return statusCard(KindStopped, "The agent is waiting for a prompt. It hasn't reported any next steps.", nil)
	}
	text := "The agent stopped without declaring its next steps."
	var version *VersionError
	switch {
	case errors.As(reportErr, &version):
		text += " " + version.Error()
	case reportErr != nil:
		text += " Its report is not valid: " + reportErr.Error()
	}
	if final != "" {
		text += " It last said:\n\n" + ending(quotable(final))
	}
	c := statusCard(KindStopped, text, nil)
	if len([]rune(strings.TrimSpace(final))) > finalLength {
		c.context = quotable(cutContext(final))
	}
	return c
}

// finalLength is how many characters of an agent's last words its card shows. A
// phone's notification has room for them.
const finalLength = 900

// ending is the end of text, where an agent puts what it asks.
func ending(text string) string {
	r := []rune(strings.TrimSpace(text))
	if len(r) <= finalLength {
		return string(r)
	}
	return "…" + string(r[len(r)-finalLength:])
}

// blockedCard is a blocked agent's card: what its status says, with the
// picker on its screen when its harness's reader recognises one. When the
// screen shows a page of prompt, the prompt in the agent's own report, the card
// is of the whole prompt if Send can answer its questions together, and
// otherwise the picker's, with the report's question. Either is named by the
// prompt's id, whatever the card shows. For any other picker the question is
// the screen's, when it has one. A picker's options are its buttons
// alone, never also the ask's options, so a surface shows each once. The
// screen is read only for a harness with a reader. A screen that cannot be
// read costs the card its options, not the card: a blocked agent with no card
// is stuck unseen. Outside an integration, the card is of the prompts that
// wait.
func (in *Inbox) blockedCard(ctx context.Context, a agent, prompt *Prompt) card {
	if a.in == nil {
		c := waitingCard(a.record, prompt)
		if a.pane != nil && !slices.ContainsFunc(a.record.Shown(), func(w store.Waiting) bool { return a.record.Listens(w.ID) }) {
			c = in.paneCard(ctx, a, c)
		}
		return c
	}
	text := a.seen.Message
	if text == "" {
		text = "Needs you"
		if a.seen.Kind != "" {
			text += " (" + a.seen.Kind + ")"
		}
	}
	h := harnessOf(a.harness())
	if h.picker() == nil || !a.can(integration.ReadScreen) {
		return statusCard(KindBlocked, text, nil)
	}
	screen, err := a.terminal().Screen(ctx, a.seen)
	if err != nil {
		c := statusCard(KindBlocked, text, nil)
		c.unread = true
		return c
	}
	page, reported := shownPrompt(h, prompt, screen)
	if reported && a.can(fillsPrompt) && fillable(h, prompt.Questions) {
		return promptCard(*prompt)
	}
	c := screenCard(h, screen, text)
	if reported {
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

// paneCard is c, the card of what waits on the operator in a, with the buttons
// that answer it in a's tmux pane. It has them only while the screen shows a
// prompt that crook was told of, and all that this asks for: there may be
// others, and what doesn't fit the screen is not on it.
func (in *Inbox) paneCard(ctx context.Context, a agent, c card) card {
	h := harnessOf(a.harness())
	layout := h.picker()
	if layout == nil {
		return c
	}
	screen, err := a.pane.Screen(ctx, a.seen)
	if err != nil {
		c.unread = true
		return c
	}
	if c.prompt != nil {
		if _, shown := h.page(screen, c.prompt); !shown {
			return c
		}
		if fillable(h, c.prompt) {
			c.inPane = true
			return c
		}
		p, ok := layout.read(screen)
		if !ok || len(c.prompt) > 1 {
			return c
		}
		q := c.prompt[0]
		c.asks = []Ask{{Key: c.asks[0].Key, Kind: KindBlocked, Text: q.Text}}
		c.picker, c.options, c.prompt, c.inPane = &p, q.Options, nil, true
		return c
	}
	p, ok := layout.read(screen)
	if !ok || layout.call == nil {
		return c
	}
	call := squash(layout.call(strings.Split(p.Question, "\n")))
	for _, w := range a.record.Waiting {
		if call == "" || squash(w.Call) != call {
			continue
		}
		text := w.Text
		if !strings.Contains(squash(text), call) {
			// The hook cut it.
			text = p.Question
		}
		c.asks = []Ask{{Key: w.ID, Kind: KindBlocked, Text: text}}
		c.picker, c.inPane, c.waited = &p, true, w.ID
		return c
	}
	return c
}

// waitingCard is the card of an agent in no integration, whose record is r, with
// what waits on the operator there. A prompt of questions, prompt, is a card of
// its own, before any permission, since one Answer is for all its questions.
// What nothing listens for has no buttons.
func waitingCard(r store.Record, prompt *Prompt) card {
	c := card{source: SourceStatus}
	var shown []string
	for _, w := range r.Shown() {
		prompt := prompt
		if len(w.Questions) > 0 {
			prompt = &Prompt{ID: w.ID, Questions: w.Questions}
		}
		if prompt != nil && (w.Prompt == prompt.ID || len(w.Questions) > 0) {
			c = promptCard(*prompt)
			c.waited = w.ID
			if r.Listens(w.ID) && distinct(prompt.Questions) {
				c.listener, c.promptID = w.ID, prompt.ID
			}
			return c
		}
		ask := Ask{Key: w.ID, Kind: KindBlocked, Text: w.Text}
		if r.Listens(w.ID) {
			ask.Actions = permissionActions(w.ID)
		}
		shown, c.asks = append(shown, w.ID), append(c.asks, ask)
	}
	c.key = KindBlocked + "-" + digest(shown...)
	return c
}

// preludeOf is what a said before the prompt of its blocked card c, or nil when
// the prompt is a subagent's or may be. prompt is the one in a's report.
func preludeOf(a agent, prompt *Prompt, c card) *store.Prelude {
	own, others := a.record.Prelude()
	switch {
	case own == nil:
		return nil
	case a.in == nil:
		if !slices.ContainsFunc(a.record.Shown(), func(w store.Waiting) bool { return w.Subagent == "" }) {
			return nil
		}
	case others && (prompt == nil || c.key != promptKey(*prompt)):
		return nil
	}
	return own
}

// The options of a permission, which the ids of their actions start with.
const (
	optionAllow = optionPrefix + "1-"
	optionDeny  = optionPrefix + "2-"
	optionWhy   = optionPrefix + "3-"
)

// permissionActions are the answers to the permission with id.
func permissionActions(id string) []Action {
	d := digest(id)
	return []Action{
		{ID: optionAllow + d, Label: "Allow", Kind: ActionEffect},
		{ID: optionDeny + d, Label: "Deny", Kind: ActionEffect},
		{ID: optionWhy + d, Label: "Deny and say why", Kind: ActionEffect, Input: InputText},
	}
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

// item is card c of agent a at turn, with its subjects claimed and its buttons.
// Its asks' texts are quotable, since the operator copies from them into a
// terminal.
func (in *Inbox) item(a agent, turn string, c card) Item {
	if c.asks[0].Kind == KindBlocked && !c.inPane {
		// What its pane could do is for another prompt than the card's.
		a.pane = nil
	}
	for i := range c.asks {
		ask := &c.asks[i]
		ask.Text = quotable(ask.Text)
		options := append([]Action{}, ask.Actions...)
		if c.picker != nil && !a.can(integration.PressKeys) {
			ask.Options = c.pickerOptions()
		} else if c.picker != nil {
			options = optionActions(c.picker, c.options, a.can(integration.SendText))
		}
		ask.Actions = append(options, in.claim(ask)...)
		if ask.isMerge() {
			// Only a composed command is shown.
			ask.Command = ""
			if ask.pin.full() && in.Merger != nil {
				ask.Actions = append(ask.Actions, ask.mergeAction(ask.pin))
			}
		}
	}
	a.overShell = a.outside() && in.Processes.OverShell(a.name.Pid)
	own := cardActions(a, c)
	if a.in == nil && !slices.ContainsFunc(own, func(o Action) bool { return o.Input == InputAnswers || o.Input == InputChoices }) {
		for i := range c.asks {
			if ask := &c.asks[i]; ask.waits() {
				ask.Text += "\n\n" + InTerminal
			}
		}
	}
	name := a.name.String()
	it := Item{
		ID:      ItemID(name, turn, c.key),
		Agent:   a.wire(),
		Asks:    c.asks,
		Actions: own,
		Source:  c.source,
		Unread:  c.unread,
		Context: c.context, ContextRead: c.contextRead,
		picker: c.picker,
		prompt: c.prompt,

		listener: c.listener, promptID: c.promptID, inPane: c.inPane, waited: c.waited,
		replyInPane: a.pane != nil && !a.record.Listens(a.record.TurnListener()) && !c.decision,
	}
	it.tickMerges()
	if c.digest != "" {
		it.Request, it.Digest = RequestID(name, c.request), c.digest
	}
	if was := a.former(); was != "" {
		address, _, _ := cutLast(was, ":")
		key := c.key
		if state, _, _ := readReport(a.record); state == reportRefused && strings.HasPrefix(key, fallbackPrefix) {
			// What crook 6 said of a label it refused is not known, and an
			// agent has one such card for a turn.
			key = fallbackPrefix
		}
		it.Former = &Former{ID: ItemID(was, turn, key), Agent: address}
		if c.digest != "" {
			it.Former.Request = RequestID(was, c.request)
		}
	}
	return it
}

// InTerminal ends an ask that no surface can answer.
const InTerminal = "Answer it in the agent's terminal."

// waits reports whether the ask wants an answer that no button of its own
// gives. A merge may get its button once its pull request is read.
func (a Ask) waits() bool {
	return a.Kind != KindDone && a.Kind != KindError && !a.isMerge() &&
		!slices.ContainsFunc(a.Actions, func(o Action) bool { return o.Kind == ActionEffect })
}

// pickerOptions are the options of the card's picker as answers that nothing
// here can give, with the description their author gave them. One that types an
// answer is none.
func (c card) pickerOptions() []Option {
	var out []Option
	for _, o := range c.picker.Options {
		if o.Typed {
			continue
		}
		shown := Option{Label: o.Label}
		if o.Number <= len(c.options) {
			shown.Description = c.options[o.Number-1].Description
		}
		out = append(out, shown)
	}
	return out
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

// ticksMerges reports whether the operator ticks the item's merges and makes
// them with its Reply: when it asks for a merge and for anything else, since
// the agent goes on, and the card goes, as soon as it is told of one answer.
func (it *Item) ticksMerges() bool {
	merges, wanted := 0, 0
	for i := range it.Asks {
		ask := &it.Asks[i]
		if ask.isMerge() {
			merges++
		}
		if ask.Kind != KindDone && ask.Kind != KindLimited {
			wanted++
		}
	}
	return merges > 0 && wanted > 1 && it.button("", ActReply) != nil
}

// tickMerges marks the merges that the item's Reply makes, if it makes any.
func (it *Item) tickMerges() {
	if !it.ticksMerges() {
		return
	}
	it.button("", ActReply).TellLater = true
	for i := range it.Asks {
		for j := range it.Asks[i].Actions {
			if a := &it.Asks[i].Actions[j]; isMergeID(a.ID) {
				a.Tick = true
			}
		}
	}
}

// isMergeID reports whether an action id is a Merge's.
func isMergeID(id string) bool { return id == ActMerge || strings.HasPrefix(id, mergePrefix) }

// pressedMerge is how action id merges for ask a. It is false when a has no
// such action: id must carry what a leaves open, and nothing else.
func (a *Ask) pressedMerge(id string) (MergePin, bool) {
	m := mergeID.FindStringSubmatch(id)
	if !a.isMerge() || m == nil || (m[1] == "") != (a.pin.Head != "") || (m[2] == "") != (a.pin.Method != "") {
		return MergePin{}, false
	}
	return MergePin{Head: a.pin.Head + m[1], Method: a.pin.Method + m[2]}, true
}

// stopped reports whether an agent with this status is at its prompt, so that
// ending it ends no work.
func stopped(state string) bool { return state == StateDone || state == StateIdle }

// fillsPrompt is what filling in a prompt on the agent's screen takes.
const fillsPrompt = integration.ReadScreen | integration.PressKeys | integration.SendText

// cardActions builds a card's own buttons, per ARCHITECTURE.md's card
// decision, leaving out each that nothing can carry out for the agent.
func cardActions(a agent, c card) []Action {
	actions := []Action{}
	add := func(ability integration.Ability, action Action) {
		if a.can(ability) {
			actions = append(actions, action)
		}
	}
	jump := func() {
		add(integration.GoTo, Action{ID: ActJump, Label: "Jump", Kind: ActionNavigate, Target: &Target{Terminal: a.seen.Address}})
	}
	reply := Action{ID: ActReply, Label: "Reply", Kind: ActionEffect, Input: InputAnswers}
	dismiss := Action{ID: ActDismiss, Label: "Dismiss", Kind: ActionEffect}
	switch {
	case c.decision:
		actions = append(actions, reply)
		jump()
		actions = append(actions, dismiss)
	case c.prompt != nil:
		answer := Action{ID: ActAnswer, Label: "Answer", Kind: ActionEffect, Input: InputChoices}
		if c.listener != "" {
			actions = append(actions, answer)
		}
		add(fillsPrompt, answer)
		jump()
		return actions
	case c.source == SourceReport || c.asks[0].Kind == KindStopped:
		add(integration.SendText, reply)
		jump()
		actions = append(actions, dismiss)
	case c.asks[0].Kind == KindBlocked:
		// No Dismiss: hiding a blocked card leaves the agent stuck unseen.
		jump()
		return actions
	default:
		jump()
		actions = append(actions, dismiss)
	}
	if state, _ := a.status(); c.finished && stopped(state) {
		add(integration.EndAgent, Action{ID: ActExit, Label: "Exit agent", Kind: ActionEffect})
		add(integration.ClosePlace, Action{ID: ActClose, Label: "Close terminal", Kind: ActionEffect})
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
// type, and is left out unless typed is set.
func optionActions(p *Picker, options []Option, typed bool) []Action {
	out := []Action{}
	if p == nil {
		return out
	}
	for _, o := range p.Options {
		if o.Typed && !typed {
			continue
		}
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

// CountedTurn is the turn key of turn n as an agent's integration counts them,
// or for one in none, of its report n.
func CountedTurn(n uint64) string { return strconv.FormatUint(n, 10) }

// WriterTurn is the turn key of a report's turn n.
// Its prefix keeps a dismissal recorded under one counter from matching a
// turn of the other.
func WriterTurn(n uint64) string { return "w" + strconv.FormatUint(n, 10) }

// ItemID builds an item's id from its agent's name, its turn key and its
// card's key.
func ItemID(agent, turn, key string) string { return agent + ":" + turn + ":" + key }

// RequestID names the request of agent that turn first raised:
// "<agent>:w<turn>".
func RequestID(agent string, turn uint64) string { return agent + ":" + WriterTurn(turn) }

// itemTurn matches a turn key: an integration's turn, or a writer's after its
// w.
var itemTurn = regexp.MustCompile(`^w?[0-9]+$`)

// ParseItemID splits an item id into its agent, its turn key and its key.
func ParseItemID(id string) (agent store.Agent, turn, key string, err error) {
	rest, key, ok := cutLast(id, ":")
	name, turn, ok2 := cutLast(rest, ":")
	if !ok || !ok2 || key == "" {
		return agent, "", "", fmt.Errorf("item id %q is not <agent>:<turn>:<key>", id)
	}
	if !itemTurn.MatchString(turn) {
		return agent, "", "", fmt.Errorf("item id %q: turn %q is not a number or w and a number", id, turn)
	}
	if agent, err = store.ParseAgent(name); err != nil {
		return agent, "", "", fmt.Errorf("item id %q: %w", id, err)
	}
	return agent, turn, key, nil
}

// cutLast is strings.Cut around the last sep.
func cutLast(s, sep string) (before, after string, found bool) {
	if i := strings.LastIndex(s, sep); i >= 0 {
		return s[:i], s[i+len(sep):], true
	}
	return s, "", false
}
