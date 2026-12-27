package inbox

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/dbaggott/crook/core/integration"
	"github.com/dbaggott/crook/core/process"
	"github.com/dbaggott/crook/core/store"
)

// agent is one agent as the core reads it: its record, and what the
// integration it is in says of it. The two are the same agent when they are the
// same process, which each read finds anew.
type agent struct {
	name     store.Agent
	record   store.Record
	recorded bool
	// in is the integration that sees the agent, and seen what it says. in is
	// nil for an agent in none, and for one whose integration can't be read.
	in   integration.Integration
	seen integration.Agent
	// pane, for an agent in no integration, is what reads and types at the tmux
	// pane it runs in, which seen then names, or nil.
	pane integration.Terminal
	// unreadable is whether the integration it was last seen in can't be read.
	unreadable bool
	// overShell is whether a shell keeps the agent's terminal once the agent
	// ends, known only of one in no integration, whose card is being made.
	overShell bool
}

// left reports whether the agent was last seen in an integration that can be
// read and no longer has it: it is suspended, or behind another program.
func (a agent) left() bool { return a.in == nil && a.record.Integration != "" && !a.unreadable }

// status is the agent's status and what it says of it: its integration's, or
// for an agent in none, what crook was told of its turn.
func (a agent) status() (state, message string) {
	if a.in != nil {
		return a.seen.State, a.seen.Message
	}
	if len(a.record.Shown()) > 0 {
		return StateBlocked, ""
	}
	switch a.record.Turn {
	case store.Running:
		return StateWorking, ""
	case store.Stopped:
		return StateIdle, ""
	case store.Failed:
		return StateError, a.record.Message
	}
	return "", ""
}

// harness is the app that the agent's status names, or its report.
func (a agent) harness() string {
	if a.in != nil {
		return a.seen.Harness
	}
	return a.record.Harness
}

// turns is how many turns the agent's integration has counted, or had when it
// could last be read, or for an agent in none, how many reports crook has.
func (a agent) turns() uint64 {
	switch {
	case a.in != nil:
		return a.seen.Turn
	case a.record.Integration != "":
		return a.record.Turns
	}
	return a.record.Reports
}

// saw puts in r, a's record, what the cards made while a's integration can't be
// read take from when it could, and reports whether that changes r. The turn
// names only the card of a report that crook refused.
func (a agent) saw(r *store.Record) bool {
	was, turns := *r, uint64(0)
	if state, _, _ := readReport(*r); state == reportRefused {
		turns = a.seen.Turn
	}
	r.Integration, r.Turns = a.in.Name(), turns
	return was.Integration != r.Integration || was.Turns != r.Turns
}

// wire is the agent as its card has it.
func (a agent) wire() Agent {
	state, message := a.status()
	w := Agent{
		Name: a.name.String(), Integration: a.record.Integration, Folder: a.record.Session.Folder,
		Title: a.record.Title, Harness: a.harness(), Status: state, Message: message, Pid: a.name.Pid, Turn: a.turns(),
	}
	if a.in != nil {
		w.Integration, w.Address, w.Where, w.Title = a.in.Name(), a.seen.Address, a.seen.Where, a.seen.Title
	}
	return w
}

// answered reports whether the agent took a reply to the turn that its last
// report ended, and has yet to start on it.
func (a agent) answered() bool {
	l := a.record.Listener(a.record.TurnListener())
	return l != nil && l.Taken
}

// terminal is what reads and types at the agent's terminal, for an agent that
// can has one of those abilities for.
func (a agent) terminal() integration.Terminal {
	if a.in != nil {
		return a.in
	}
	return a.pane
}

// Panes are the tmux panes that agents may run in.
type Panes interface {
	integration.Terminal
	// At returns the agent that pid names in the pane at address, or false when
	// it is not in the foreground there or can't be answered there.
	At(ctx context.Context, address string, pid int) (integration.Agent, bool)
}

// seat finds a in the tmux pane that it runs in, if it is in no integration.
func (in *Inbox) seat(ctx context.Context, a *agent) {
	if in.Panes == nil || !a.outside() || a.record.Pane == "" {
		return
	}
	if seen, ok := in.Panes.At(ctx, a.record.Pane, a.name.Pid); ok {
		a.pane, a.seen = in.Panes, seen
	}
}

// former is what an earlier crook began the ids of the agent's cards with, or
// empty once no surface needs it: from the agent's first report on, only its
// record says so.
func (a agent) former() string {
	if a.in != nil && !a.record.Reported() && a.seen.Former != nil {
		return a.seen.Former.Prefix
	}
	return a.record.Former
}

// can reports whether ability can be carried out for the agent: by the
// integration it is in, or else by its tmux pane, for text also by what listens
// for a reply, and for its end, by SIGTERM where that leaves its terminal in order and crook can
// tell that it ends no command of the operator's.
func (a agent) can(ability integration.Ability) bool {
	if a.in != nil {
		return a.seen.Can&ability == ability
	}
	if a.pane != nil && a.seen.Can&ability == ability && (ability != integration.SendText || !a.answered()) {
		return true
	}
	switch ability {
	case integration.SendText:
		return a.record.Listens(a.record.TurnListener())
	case integration.EndAgent:
		h := harnessOf(a.harness())
		return a.overShell && h.quitKey() == "" && h.ownsCommands()
	}
	return false
}

// outside reports whether a is in no integration, and is a process of its own
// rather than one session of a shared one.
func (a agent) outside() bool {
	return a.in == nil && a.record.Integration == "" && a.name.Session == ""
}

// nameOf returns the name of the agent that is session of the process with pid,
// or false when no such process runs. The process may lead a group that it has
// ended before: records says what the agent was called while it ran.
func (in *Inbox) nameOf(pid int, session string, records map[store.Agent]store.Record) (store.Agent, bool, error) {
	p, ok := in.Processes.Of(pid)
	if !ok {
		return store.Agent{}, false, nil
	}
	if p.Start == process.Unknown {
		for a := range records {
			if a.Pid == pid && a.Session == session && in.Processes.Runs(a.Process) {
				return a, true, nil
			}
		}
	}
	a, err := store.Name(p, session)
	return a, err == nil, err
}

// inherit gives what an earlier crook kept at a's place to the agent it is of,
// where that has no record, and removes it from there. That agent is a, or one
// that is behind a for now. What can't be written stays where it is, and each
// read starts from it again.
func (in *Inbox) inherit(ctx context.Context, a *agent) {
	if a.seen.Former == nil || a.seen.Former.Kept == nil {
		return
	}
	k := a.seen.Former.Kept
	of := a
	if k.Pid != a.name.Pid {
		of = nil
		// One that has ended has nothing to keep.
		if p, ok := in.Processes.Of(k.Pid); ok {
			of = &agent{name: store.Agent{Process: p}}
			var err error
			if of.record, of.recorded, err = in.Store.Get(of.name); err != nil {
				return
			}
		}
	}
	if of != nil && !of.recorded {
		if begun := begin(of.name, a.in.Name(), k); begun.Report != "" || begun.Dismissed != "" {
			err := in.Store.Update(of.name, func(r *store.Record, exists bool) error {
				if !exists {
					*r = begun
				}
				begun = *r
				return nil
			})
			of.record, of.recorded = begun, true
			if err != nil {
				return
			}
		}
	}
	// What stays is removed at the next read.
	_ = a.in.Forget(ctx, a.seen)
}

// begin is the first record of the agent with name, seen in the integration in,
// from what an earlier crook kept of it there, which may be nil.
func begin(name store.Agent, in string, k *integration.Kept) store.Record {
	r := store.Record{Integration: in}
	if k == nil || k.Pid != name.Pid {
		return r
	}
	renamed := func(id string) string {
		if rest, ok := strings.CutPrefix(id, k.Prefix+":"); ok {
			return name.String() + ":" + rest
		}
		return ""
	}
	r.Dismissed, r.Refused = renamed(k.Dismissed), renamed(k.Refused)
	if k.Report != "" {
		refused := take(&r, k.Report)
		r.Former = k.Prefix
		if agent, turn, key, err := ParseItemID(r.Dismissed); refused != nil && err == nil && strings.HasPrefix(key, fallbackPrefix) {
			// The same card, whose text says "report" now for "label".
			r.Dismissed = ItemID(agent.String(), turn, fallbackCard(reportRefused, refused, "").key)
		}
	}
	return r
}

// first is the record that a, which has none, starts from.
func (a agent) first() store.Record {
	if a.in == nil {
		return store.Record{}
	}
	var k *integration.Kept
	if a.seen.Former != nil {
		k = a.seen.Former.Kept
	}
	return begin(a.name, a.in.Name(), k)
}

// together reads a's record again, and its status with it whenever the record
// changed since, so that the two are of one moment: a report is made just
// before or after the status that goes with it.
func (in *Inbox) together(ctx context.Context, a *agent) {
	for range togetherTries {
		record, recorded, err := in.Store.Get(a.name)
		if err != nil || recorded == a.recorded && reflect.DeepEqual(record, a.record) {
			return
		}
		a.record, a.recorded = record, recorded
		if seen, there, err := a.in.At(ctx, a.seen); err == nil && there && seen.Pid == a.seen.Pid {
			a.seen = seen
		}
	}
}

// togetherTries bounds together. An agent that reports faster than this is read
// again for the change.
const togetherTries = 3

// uninstalled reports whether err, which kept g from being read, is that g is
// not on this machine, and no agent was seen in it either: seen says whether
// one was. A g that had agents is only not found.
func uninstalled(err error, seen bool) bool {
	return errors.Is(err, integration.ErrNotInstalled) && !seen
}

// find reads the agent with name: its record, and the integration it is in. It
// fails when an integration that may have the agent can't be read, and a is
// then what the record alone says.
func (in *Inbox) find(ctx context.Context, name store.Agent) (agent, error) {
	a := agent{name: name}
	var err error
	if a.record, a.recorded, err = in.Store.Get(name); err != nil {
		return a, err
	}
	// A process that runs several sessions at once is at no place of theirs.
	if name.Session != "" {
		return a, nil
	}
	var failed error
	for _, g := range in.Integrations {
		seen, ok, err := g.Find(ctx, name.Pid)
		if err != nil && !uninstalled(err, g.Name() == a.record.Integration) {
			failed = errors.Join(failed, err)
			a.unreadable = a.unreadable || g.Name() == a.record.Integration
		}
		if ok {
			a.in, a.seen, a.unreadable = g, seen, false
			in.together(ctx, &a)
			in.inherit(ctx, &a)
			return a, nil
		}
	}
	return a, failed
}

// changed tells the integration that a is in that its record changed. A surface
// there that misses it lists again within a minute, and the server follows the
// store, so a failure is no failure of the change.
func (in *Inbox) changed(ctx context.Context, a agent) {
	if a.in != nil {
		_ = a.in.Changed(ctx, a.seen)
	}
}

// Absent reports whether err, which kept g from being read or followed, is that
// g is not on this machine and has had none of its agents, so that nothing is
// wrong.
func (in *Inbox) Absent(g integration.Integration, err error) bool {
	records, _ := in.Store.All()
	return uninstalled(err, had(records, g))
}

// had reports whether an agent of records was last seen in g.
func had(records map[store.Agent]store.Record, g integration.Integration) bool {
	return slices.ContainsFunc(slices.Collect(maps.Values(records)), func(r store.Record) bool { return r.Integration == g.Name() })
}

// Hosted reports whether getenv is that of a program started in a place of an
// integration.
func (in *Inbox) Hosted(getenv func(string) string) bool {
	return slices.ContainsFunc(in.Integrations, func(g integration.Integration) bool { return g.Hosts(getenv) })
}

// Reporter is an agent that reports to crook.
type Reporter struct {
	agent
	at string
}

// In returns r as an agent that says it runs in the tmux pane at address, or in
// none when that is empty.
func (r Reporter) In(address string) Reporter {
	r.at = address
	return r
}

// Reporter returns the agent that is session of the process with pid, session
// being empty but in a process that runs several at once. It fails when no
// such process runs, and, with the agent, when an integration that it may be in
// can't be read.
func (in *Inbox) Reporter(ctx context.Context, pid int, session string) (Reporter, error) {
	records, err := in.Store.All()
	if records == nil && err != nil {
		return Reporter{}, err
	}
	name, ok, err := in.nameOf(pid, session, records)
	if err != nil {
		return Reporter{}, err
	}
	if !ok {
		return Reporter{}, fmt.Errorf("no process with pid %d runs", pid)
	}
	a, err := in.find(ctx, name)
	return Reporter{agent: a}, err
}

// Name is the agent's name, empty when no such agent was found.
func (r Reporter) Name() string {
	if r.name.Pid == 0 {
		return ""
	}
	return r.name.String()
}

// Record is what crook had of the agent when it was found.
func (r Reporter) Record() store.Record { return r.record }

// Integrated reports whether the agent is in an integration, or was when that
// could last be read.
func (r Reporter) Integrated() bool { return r.in != nil || r.unreadable }

// Told is what a writer tells crook of its agent.
type Told struct {
	// Report is the agent's report, unless Keep has the last one stay.
	Report string
	Keep   bool
	// Turn, unless it is empty, is what became of the agent's turn where the
	// report does not say it, and Message what a failed one said.
	Turn    store.Turn
	Message string
	// Said is what the operator started the turn with, and Final what the
	// agent ended it on, for the log of decisions. Either may be empty.
	Said, Final string
	// Context is what the agent said in the turn that ended, when that says more
	// than what it asks, and otherwise empty. ContextRead is whether that is
	// known to be all it said.
	Context     string
	ContextRead bool
	// ByAgent is whether the agent's own work started the turn.
	ByAgent bool
	// Undeclared is whether Final said nothing of what the agent needs.
	Undeclared bool
	// Listener is what listens for a reply to the turn that ended, or nil.
	Listener *store.Listener
	// Over holds for the prompts that wait no longer. Nil is none.
	Over func(store.Waiting) bool
}

// nothing reports whether t leaves the agent's record as it is.
func (t Told) nothing() bool { return t.Keep && t.Turn == "" && !t.Undeclared }

// Take keeps what write tells, given the agent's record as it is then, with no
// other write of the record in between. It keeps a report that is not valid
// too, so that the operator learns that the agent stopped, and fails with why.
// It keeps nothing when write fails.
func (in *Inbox) Take(ctx context.Context, r Reporter, write func(last store.Record) (Told, error)) error {
	var refused error
	var told Told
	var before, after store.Record
	err := in.Store.Update(r.name, func(rec *store.Record, exists bool) error {
		last := *rec
		if !exists {
			last = r.first()
		}
		var err error
		if told, err = write(last); err != nil || told.nothing() {
			return err
		}
		*rec = last
		// Who tells this has crook on, whoever ran in the process before.
		rec.Off, rec.Pane = false, r.at
		if !told.Keep {
			refused = take(rec, told.Report)
			rec.Context = contextAfter(last, *rec, told.Context, told.ContextRead)
		}
		if told.Turn != "" {
			rec.Turn, rec.Message = told.Turn, told.Message
		}
		if told.Over != nil {
			rec.Settle(told.Over)
		}
		switch {
		case !told.Undeclared:
			rec.Final = ""
		case rec.Final == "":
			rec.Final = told.Final
		case told.Final != "" && told.Final != rec.Final:
			// It was asked, and still didn't say.
			rec.Final += "\n\n" + told.Final
		}
		// A reply is to the turn that ended last. An answer that was taken stays
		// until the turn ends, for who left it to see that it was.
		rec.Listening = slices.DeleteFunc(rec.Listening, func(l store.Listener) bool {
			if l.Taken {
				return rec.Turn != store.Running
			}
			return !slices.ContainsFunc(rec.Waiting, func(w store.Waiting) bool { return w.ID == l.ID })
		})
		if told.Listener != nil {
			l := *told.Listener
			l.ID = rec.TurnListener()
			rec.Listening = append(rec.Listening, l)
		}
		if r.in != nil {
			r.saw(rec)
			// For the card while the integration can't be read.
			rec.Title, rec.Harness = cmp.Or(r.seen.Title, rec.Title), cmp.Or(r.seen.Harness, rec.Harness)
		}
		if !told.Keep {
			now := r.agent
			now.record = *rec
			rec.WaitsUntilMs = in.waitAfter(now, last, time.Now())
			rec.Suggested = suggestedAfter(*rec, last)
		}
		before, after = last, *rec
		return nil
	})
	if err != nil || told.nothing() {
		return err
	}
	in.logTold(r.agent, before, after, told)
	in.changed(ctx, r.agent)
	return refused
}

// TurnOff keeps that crook is off for the agent, which is in an integration,
// in place of all it had of it.
func (in *Inbox) TurnOff(ctx context.Context, r Reporter) error {
	if r.record.Off {
		return nil
	}
	err := in.Store.Update(r.name, func(rec *store.Record, _ bool) error {
		*rec = store.Record{Off: true, Integration: cmp.Or(r.first().Integration, rec.Integration)}
		return nil
	})
	if err == nil {
		in.changed(ctx, r.agent)
	}
	return err
}

// take puts report in r, and returns why it is not valid, if it is not. Such a
// one stops the turn, since whoever made it can't say that it runs.
func take(r *store.Record, report string) error {
	last, lastErr := ParseReport(r.Report)
	now, err := ParseReport(report)
	r.Report, r.Turn, r.Message = report, store.Stopped, ""
	r.Reports++
	if err != nil {
		r.Former = ""
		return err
	}
	if !now.Ended {
		r.Turn = store.Running
	}
	if lastErr != nil || !goesOn(last, now) {
		r.Former = ""
	}
	if now.Harness != "" {
		r.Harness = now.Harness
	}
	if now.Title != "" {
		r.Title = now.Title
	}
	if now.Session != nil {
		if r.Session.ID != "" && now.Session.ID != r.Session.ID {
			r.Waiting, r.Listening, r.Preludes, r.Dismissed, r.Refused = nil, nil, nil, "", ""
			r.Title = now.Title
		}
		r.Session = *now.Session
	}
	return nil
}

// contextAfter is the context of the asks in now, the record after last, whose
// turn said said, or nothing that explains them, which read says is all of it.
func contextAfter(last, now store.Record, said string, read bool) store.Context {
	_, was, wasErr := readReport(last)
	state, is, _ := readReport(now)
	if _, asks := is.unanswered(); state == reportRefused || state == reportEnded && !asks {
		return store.Context{}
	}
	on := last.Context
	if wasErr != nil || !goesOn(was, is) {
		on = store.Context{}
	}
	if state == reportStarted {
		return on
	}
	switch said = cutContext(said); {
	case said == "":
		return store.Context{First: on.First, Latest: on.Latest, Read: read}
	case strings.Contains(said, on.First):
		return store.Context{First: said, Read: read}
	}
	return store.Context{First: on.First, Latest: said, Read: read}
}

// contextLength is how many characters of what an agent said a card's context
// keeps, the last ones, which are the nearest to what it asks:
// every list a surface reads carries it.
const contextLength = 16000

func cutContext(text string) string {
	text = strings.TrimSpace(text)
	if r := []rune(text); len(r) > contextLength {
		cut := len(r) - contextLength
		return "(The start is in the agent's terminal.)\n\n" + openFence(string(r[:cut])) + "…" + string(r[cut:])
	}
	return text
}

var fence = regexp.MustCompile("^\\s*(`{3,}|~{3,})([^`]*)$")

// openFence is a line that opens the code block that Markdown text ends within,
// or nothing, so that what follows the text can stand without it.
func openFence(text string) string {
	open := ""
	for _, line := range strings.Split(text, "\n") {
		m := fence.FindStringSubmatch(line)
		switch {
		case m == nil:
		case open == "":
			open = m[1]
		case strings.HasPrefix(m[1], open) && strings.TrimSpace(m[2]) == "":
			open = ""
		}
	}
	if open == "" {
		return ""
	}
	return open + "\n"
}

// contextText is c as a card shows it.
func contextText(c store.Context) string {
	if c.Latest == "" {
		return c.First
	}
	return c.First + "\n\n— Since then —\n\n" + c.Latest
}

// goesOn reports whether now, the report after last, has the request that last
// had, or for a last without one, is of the same turn.
func goesOn(last, now Report) bool {
	request, had := last.unanswered()
	if !had {
		return now.Turn == last.Turn
	}
	on, has := now.unanswered()
	return has && on == request
}

// unanswered is the request of the asks that r says the operator has not
// answered, if there are any.
func (r Report) unanswered() (uint64, bool) {
	switch {
	case r.Ended && len(r.Asks) > 0:
		return r.RequestTurn(), true
	case !r.Ended && r.Open != nil:
		return r.Open.Request, true
	}
	return 0, false
}

// waiting are the asks that r says the operator has not answered.
func (r Report) waiting() []ReportAsk {
	if !r.Ended && r.Open != nil {
		return r.Open.Asks
	}
	return r.Asks
}
