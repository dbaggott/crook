// Package writer is crook's own contract writer, `crook hook`: an agent
// harness runs it at its hooks, and it reports the agent's turn as `crook
// report` does and tells the agent how to end a turn. When to write what is
// protocol/contract.md, and how a turn's end is read protocol/closing-line.md.
package writer

import (
	"bytes"
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/integration"
	"github.com/dbaggott/crook/core/process"
	"github.com/dbaggott/crook/core/store"
)

// name is what a report calls this writer.
const name = "crook"

// instruction tells an agent how to end a turn, for closingAsks to read.
//
//go:embed instruction.md
var instruction string

// Env is what a hook runs with, passed in so that a test can stand in for the
// harness and what it runs in.
type Env struct {
	In       io.Reader
	Out, Err io.Writer
	// Inbox takes the reports.
	Inbox *inbox.Inbox
	// Agent is the process that names the agent whose harness runs as pid, or 0
	// when that has ended.
	Agent func(pid int) int
	// Detached reports whether the agent that a process names is in no
	// terminal's foreground.
	Detached func(agent int) bool
	// Getenv reads the hook's environment, and Args the arguments of a process,
	// nil when they can't be told.
	Getenv func(string) string
	Args   func(pid int) []string
	// Children are the processes that the one with a pid started.
	Children func(pid int) []int
	// Settle is how long the first report of an agent waits for the integration
	// it runs in to know it.
	Settle time.Duration
	// Hosted is whether the hook runs in an integration by its environment,
	// which a process has too that only descends from one there.
	Hosted bool
	// Limited is whether crook serves only the agents in an integration.
	Limited bool
	Now     func() time.Time
	// Lives returns what reports whether the process with a pid still runs.
	Lives func(pid int) func() bool
	// Detach starts crook with args in a process that outlives the hook.
	Detach func(args ...string) error
}

// OffVariable is the environment variable that, set to anything, turns crook
// off for the agent it is set for.
const OffVariable = "CROOK_OFF"

// Settle is Env's Settle on a real run: none outside an integration.
func Settle(hosted bool) time.Duration {
	if !hosted {
		return 0
	}
	return time.Second
}

// AgentProcess is Env's Agent on a real run. In a terminal it is the leader of
// the harness's process group, which can be a script that started the harness,
// and is how an integration knows the agent. Elsewhere it is the harness
// itself: an editor runs every session in the editor's own group.
func AgentProcess(pid int) int {
	if pid <= 0 {
		return 0
	}
	group, err := syscall.Getpgid(pid)
	if err != nil {
		return 0
	}
	if !process.InTerminal(pid) {
		return pid
	}
	return group
}

// Detached is Env's Detached on a real run: another group is in the foreground
// of the agent's terminal, or it has none. It is false when no such process
// runs.
func Detached(agent int) bool {
	foreground, ok := process.Foreground(agent)
	return ok && foreground != agent
}

// sharedNotice tells the operator that a session whose hooks run outside any
// terminal gets no cards, and how to start one that does. It claims no more
// than Detached tells, which is also true of a session that no terminal ran.
const sharedNotice = "crook can't tell which terminal this session is in, because its hooks run " +
	"outside any terminal, so the inbox will not show what it asks. " +
	"For its cards, start it in a terminal with `%s`."

// Main runs one hook of the harness args names, by its name and its pid. It has no exit code to
// return, and no panic leaves it: to a harness, a hook's failure can mean that
// the turn may not end, or the prompt not be taken.
func Main(ctx context.Context, env Env, args []string) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(env.Err, "crook hook: %v\n", r)
		}
	}()
	if err := hook(ctx, env, args); err != nil {
		fmt.Fprintf(env.Err, "crook hook: %v\n", err)
	}
}

// sessionOn returns the session of the harness args names, by its name and its
// pid, that env's hook runs for, and as unread why its event could not be read,
// if it could not.
func sessionOn(env Env, args []string) (s session, unread, err error) {
	if len(args) != 2 {
		return s, nil, errors.New("want a harness's name and its pid")
	}
	i := slices.IndexFunc(Harnesses, func(h Harness) bool { return h.Name == args[0] })
	if i < 0 {
		return s, nil, fmt.Errorf("unknown harness %q", args[0])
	}
	pid, err := strconv.Atoi(args[1])
	if err != nil {
		return s, nil, fmt.Errorf("the harness's pid: %w", err)
	}
	input, err := io.ReadAll(env.In)
	if err != nil {
		return s, nil, err
	}
	h := Harnesses[i]
	e, unread := h.read(input)
	s = session{env: env, harness: h, event: e, pid: pid, agent: env.Agent(pid)}
	s.shared = h.sharedFix != "" && env.Detached(s.agent)
	s.attended = h.unattended == nil || !h.unattended(s)
	if !s.attended && e.moment == turnStopped {
		// A script's agent has no one to say anything to.
		s.event.moment, s.event.asks = turnEnded, nil
	}
	return s, unread, nil
}

func hook(ctx context.Context, env Env, args []string) error {
	s, unread, err := sessionOn(env, args)
	if err != nil {
		return err
	}
	h, e := s.harness, s.event
	if env.Getenv(OffVariable) != "" {
		if s.shared {
			return nil
		}
		return s.turnOff(ctx)
	}
	if e.moment == noMoment && !e.instruct {
		return unread
	}
	// This runs after every batch of tools, most of which asked for nothing.
	if e.moment == promptsOver && !env.Inbox.Waits(s.agent) {
		return unread
	}
	out := sessionOutput{}
	if e.instruct && s.instructed(ctx) {
		out.instruction = instruction
		if s.shared && e.startup {
			out.notice = fmt.Sprintf(sharedNotice, h.sharedFix)
		}
	}
	if out != (sessionOutput{}) {
		if err := h.output(env.Out, out); err != nil {
			return err
		}
	}
	// A shared process says nothing of which agent is meant.
	if e.moment == noMoment || s.shared {
		return unread
	}
	r, err := s.reporter(ctx)
	if r.Name() == "" || !s.counts(r) {
		return errors.Join(unread, err)
	}
	return errors.Join(unread, s.report(ctx, r))
}

// session is the session a hook runs for.
type session struct {
	env     Env
	harness Harness
	event   event
	// pid is the harness's process, and agent the process that names the agent.
	pid, agent int
	// attended is whether the session has an operator, as far as its harness
	// says, and shared whether its hooks run in a process shared between
	// sessions.
	attended, shared bool
}

// counts reports whether crook serves the session, whose agent is r: in an
// integration it does, and elsewhere where the session has an operator, unless
// they want crook only in an integration.
func (s session) counts(r inbox.Reporter) bool {
	return r.Integrated() || s.attended && !s.env.Limited
}

// instructed reports whether the session's agent is told how to end a turn. A
// session with an operator does not wait on an integration for it: its
// environment is enough, also of a process that serves many.
func (s session) instructed(ctx context.Context) bool {
	if s.attended && (!s.env.Limited || s.env.Hosted) {
		return true
	}
	if s.shared {
		return false
	}
	r, _ := s.reporter(ctx)
	return s.counts(r)
}

// turnOff keeps that crook is off for the session's agent where an integration
// has it, since that alone would give it a card. Elsewhere nothing is kept.
func (s session) turnOff(ctx context.Context) error {
	s.event.settle = s.event.settle || s.event.instruct
	r, err := s.reporter(ctx)
	if !r.Integrated() {
		return err
	}
	return s.env.Inbox.TurnOff(ctx, r)
}

// settlePoll is how often a session's start looks for its agent.
const settlePoll = 50 * time.Millisecond

// reporter is the session's agent, once an integration it may be in knows it.
func (s session) reporter(ctx context.Context) (r inbox.Reporter, err error) {
	r, err = s.env.Inbox.Reporter(ctx, s.agent, "")
	defer func() { r = r.In(integration.PaneOf(s.env.Getenv)) }()
	if s.event.moment == sessionStarted || s.event.settle {
		// Herdr learns which process a terminal runs a moment after it
		// starts (0.2 s, observed), and a harness's first hook can be sooner.
		for deadline := time.Now().Add(s.env.Settle); !r.Integrated() && time.Now().Before(deadline); {
			time.Sleep(settlePoll)
			r, err = s.env.Inbox.Reporter(ctx, s.agent, "")
		}
	}
	return r, err
}

// report tells crook what the session's event says of its agent, r.
func (s session) report(ctx context.Context, r inbox.Reporter) error {
	e := s.event
	switch e.moment {
	case promptAnswered:
		s.env.Inbox.LogAnswers(r, e.answered, e.answers)
		return nil
	case promptAsked:
		return s.prompt(ctx, r)
	case promptsWait:
		return s.env.Inbox.PromptsWait(r, func(store.Waiting) bool { return true })
	case promptsAre:
		if !s.plain(r, r.Record()) {
			return nil
		}
		return s.env.Inbox.PromptsAre(r, e.waiting, e.listening)
	case promptsOver:
		return s.env.Inbox.PromptsOver(r, s.over)
	}
	said, read, unread := s.said()
	asked := false
	err := s.env.Inbox.Take(ctx, r, func(last store.Record) (inbox.Told, error) {
		// The end of a session can be told long after the agent has moved on to
		// another.
		if e.moment == sessionEnded && (e.session == nil || e.session.ID != last.Session.ID) {
			return inbox.Told{Keep: true}, nil
		}
		told := inbox.Told{Turn: e.turn(), Message: e.failure, Said: e.message, Final: e.final, Context: explained(whole(last.Final, said), e.asks), ContextRead: read, ByAgent: e.byAgent, Undeclared: e.moment == turnStopped, Over: s.over}
		if asked = told.Undeclared && s.harness.ask != nil && !e.unaskable; asked {
			// The turn goes on.
			told.Keep, told.Turn = true, ""
			return told, nil
		}
		if s.listened(r, last) {
			told.Listener = &e.listener
		}
		if reply := last.Reply(); e.byAgent && reply != "" {
			// The harness takes the turn that a reply starts for the agent's own.
			e.byAgent, told.ByAgent, told.Said = false, false, reply
		}
		if told.Turn != "" && e.staysOn(last, r.Integrated()) {
			told.Keep = true
			return told, nil
		}
		now := next(current(last.Report), e, s.env.Now(), spoken{dismissed: last.Dismissed, refused: last.Refused})
		now.Harness, now.Session, now.Title = s.harness.App, e.session, e.titleAfter(last)
		var err error
		told.Report, err = encode(now)
		return told, err
	})
	if err = errors.Join(err, unread); err != nil {
		return err
	}
	if e.moment == promptShown {
		if s.harness.silent && s.plain(r, r.Record()) {
			if err := s.waits(r, store.Waiting{ID: e.prompt.ID, Prompt: e.prompt.ID, Text: question}, false); err != nil {
				return err
			}
		}
		return s.readPrelude(r, e.prompt.ID)
	}
	if !asked {
		return nil
	}
	return s.harness.ask(s.env.Out, undeclared)
}

// undeclared asks an agent that ended its turn with nothing declared to say
// what it needs. It holds for one that was never given the instruction.
const undeclared = "Your message had no closing line, so the operator can't see whether you need them. " +
	"Reply with the closing line alone, starting with one of these: " +
	"`**Your move:** ` and all that you need from them, with any question you asked above put again in full, or " +
	"`**Done:** nothing is running.` and then what you did or answered, ending in `; is there more to discuss or do?`, or `**Done:** ` and what still runs."

// over holds for the prompts that the session's event leaves waiting no longer.
func (s session) over(w store.Waiting) bool {
	switch s.event.moment {
	case promptShown:
		return false
	case turnStarted:
		// The terminal takes no message while it shows a prompt.
		return !s.event.byAgent || w.Subagent == "" || slices.Contains(s.event.stopped, w.Subagent)
	case sessionStarted, sessionEnded:
		return true
	}
	return w.Subagent == s.event.subagent && (s.event.call.id == "" || w.ID == s.event.call.id) && (s.event.call.does == "" || w.Call == s.event.call.does)
}

// question is what the card of a prompt of questions says when it can't show
// them.
const question = "The agent asks a question."

// promptID names a prompt that the log of decisions has no name for.
func (s session) promptID() string { return fmt.Sprintf("prompt-%d", s.env.Now().UnixNano()) }

// waits keeps that the harness is about to show the agent r's prompt w, for which
// the hook listens when listens is set, and has crook watch it where the harness
// doesn't say that it was left waiting.
func (s session) waits(r inbox.Reporter, w store.Waiting, listens bool) error {
	if err := s.env.Inbox.PromptAsked(r, w, listens); err != nil || !s.harness.silent {
		return err
	}
	return s.watch(w)
}

// prompt tells crook of the prompt that the session's harness is about to show,
// and where that shows it meanwhile, listens for the operator's answer.
func (s session) prompt(ctx context.Context, r inbox.Reporter) error {
	e, in := s.event, s.env.Inbox
	w := store.Waiting{ID: cmp.Or(e.call.id, s.promptID()), Subagent: e.subagent, Text: question, Call: e.call.does}
	if e.permission != "" {
		w.Text = e.permission
		if !e.unsure {
			w.ID = in.LogPermission(r, e.permission)
		}
	} else {
		w.Prompt = reportedAs(r.Record(), e.prompt)
	}
	if w.Subagent != "" {
		w.Text = forSubagent + w.Text
	}
	if e.permission != "" {
		if err := s.readPrelude(r, w.ID); err != nil {
			fmt.Fprintf(s.env.Err, "crook hook: what the agent said before the prompt: %v\n", err)
		}
	}
	if !s.plain(r, r.Record()) {
		return nil
	}
	// Claude Code shows a background subagent's prompt only once its hooks have
	// ended, and nobody can allow what they can't read whole.
	listens := s.harness.answer != nil && e.subagent == "" && !e.cut && (e.permission != "" || w.Prompt != "")
	if err := s.waits(r, w, listens); err != nil || !listens {
		return err
	}
	answer, err := in.Listen(ctx, r, func(store.Record) string { return w.ID }, s.env.Lives(s.pid))
	if err != nil || answer == "" {
		return err
	}
	var v inbox.Verdict
	if err := json.Unmarshal([]byte(answer), &v); err != nil {
		return err
	}
	if !v.Allow {
		v.Why = strings.TrimSpace(denyIntro + v.Why)
	}
	return s.harness.answer(s.env.Out, e.input, v)
}

// forSubagent precedes what a subagent's prompt asks for.
const forSubagent = "For a subagent, "

// reportedAs is the id that the report in rec gives the prompt with p's
// questions, or empty when it holds another or none, so that crook can't show
// what it would answer.
func reportedAs(rec store.Record, p *inbox.Prompt) string {
	last, err := inbox.ParseReport(rec.Report)
	if err != nil || p == nil || last.Prompt == nil || !reflect.DeepEqual(last.Prompt.Questions, p.Questions) {
		return ""
	}
	return last.Prompt.ID
}

// denyIntro precedes why the operator denied a permission.
const denyIntro = "The operator denied this through crook. "

// plain reports whether the agent r, of which crook has last, is in no
// integration, which would show its prompts and take its replies itself.
func (s session) plain(r inbox.Reporter, last store.Record) bool {
	return !r.Integrated() && last.Integration == ""
}

// listened reports whether a hook or a window awaits the operator's reply to the
// turn whose end is the session's event.
func (s session) listened(r inbox.Reporter, last store.Record) bool {
	return s.event.awaitsReply && s.event.session != nil && s.plain(r, last) && s.counts(r)
}

// current is the agent's last report, or the zero report when it made none
// that is valid.
func current(last string) inbox.Report {
	r, err := inbox.ParseReport(last)
	if err != nil || r.Turn >= inbox.MaxTurn {
		return inbox.Report{}
	}
	return r
}

// spoken is what the operator's presses left in the agent's record: the
// dismissed card, and the turn's card a press was refused on.
type spoken struct{ dismissed, refused string }

// next is the report that follows last at e, with said in the agent's record.
func next(last inbox.Report, e event, now time.Time, said spoken) inbox.Report {
	// A zero report is none.
	reported := last.Version != 0
	r := inbox.Report{
		Version: inbox.ReportVersion, Writer: name, Time: now.UnixMilli(),
		Turn: last.Turn + 1, Asks: []inbox.ReportAsk{},
	}
	switch e.moment {
	case sessionStarted, sessionEnded:
		r.Ended = true
	case turnStarted:
		if e.byAgent && reported {
			r.Open = unanswered(last)
		}
	case turnEnded:
		var open *inbox.Open
		if reported && !last.Ended {
			r.Turn, open = last.Turn, last.Open
		}
		r.Ended, r.Asks = true, append(r.Asks, e.asks...)
		// Without a request, a report's asks are its own turn's.
		if open != nil && len(r.Asks) > 0 && repeats(open.Asks, r.Asks) && !said.answered(open.Request, r.Asks) {
			r.Request = &open.Request
		}
	case promptShown:
		// The turn goes on only once the operator has dealt with the prompt.
		if reported {
			r.Turn, r.Ended, r.Asks, r.Request = last.Turn, last.Ended, last.Asks, last.Request
		}
		r.Prompt = e.prompt
	}
	return r
}

// unanswered is what last, the agent's report, leaves the operator owing
// as a turn that the agent's own work started begins: the asks of the turn
// that ended, or what the turn that runs carries, if any.
func unanswered(last inbox.Report) *inbox.Open {
	switch {
	case last.Ended && len(last.Asks) > 0:
		return &inbox.Open{Request: last.RequestTurn(), Asks: last.Asks}
	case !last.Ended:
		return last.Open
	}
	return nil
}

// answered reports whether a press of the operator's makes asks, which repeat those of request, a new request: a
// press refused on a card of the request or a later one, or a dismissal of the
// request that asks would not keep hidden, since they say something else.
func (s spoken) answered(request uint64, asks []inbox.ReportAsk) bool {
	if _, turn, _, err := inbox.ParseItemID(s.refused); err == nil {
		if n, ok := writerTurn(turn); ok && n >= request {
			return true
		}
	}
	_, turn, dismissed, err := inbox.ParseItemID(s.dismissed)
	if err != nil || turn != inbox.WriterTurn(request) {
		return false
	}
	return dismissed != inbox.AsksDigest(asks)
}

// writerTurn is the number of a writer's turn key, w and a number.
func writerTurn(key string) (uint64, bool) {
	digits, ok := strings.CutPrefix(key, "w")
	if !ok {
		return 0, false
	}
	n, err := strconv.ParseUint(digits, 10, 64)
	return n, err == nil
}

// encode is r as JSON, once crook itself can read it.
func encode(r inbox.Report) (string, error) {
	var b bytes.Buffer
	if err := inbox.WriteJSON(&b, r); err != nil {
		return "", err
	}
	value := string(bytes.TrimSpace(b.Bytes()))
	if _, err := inbox.ParseReport(value); err != nil {
		return "", fmt.Errorf("the report to make is not valid: %w", err)
	}
	return value, nil
}
