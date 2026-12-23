// Package writer is crook's own contract writer, `crook hook`: an agent
// harness runs it at its hooks, and it reports the agent's turn as `crook
// report` does and tells the agent how to end a turn. When to write what is
// protocol/contract.md, and how a turn's end is read protocol/closing-line.md.
package writer

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/dbaggott/crook/core/config"
	"github.com/dbaggott/crook/core/inbox"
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
	// Group is a process's group, or 0 when it has none.
	Group func(pid int) int
	// Detached reports whether the process that leads a group is in no
	// terminal's foreground.
	Detached func(group int) bool
	// Settle is how long the first report of an agent waits for the integration
	// it runs in to know it.
	Settle time.Duration
	// Instruct is whether a session's start gives the instruction.
	Instruct bool
	Now      func() time.Time
}

// Instruct is Env's Instruct on a real run, closingLine being the config's and
// hosted whether the hook runs in an integration.
func Instruct(hosted bool, closingLine string) bool {
	return closingLine != config.InIntegrations || hosted
}

// Settle is Env's Settle on a real run: none outside an integration.
func Settle(hosted bool) time.Duration {
	if !hosted {
		return 0
	}
	return time.Second
}

// ProcessGroup is Env's Group on a real run.
func ProcessGroup(pid int) int {
	if pid <= 0 {
		return 0
	}
	group, err := syscall.Getpgid(pid)
	if err != nil {
		return 0
	}
	return group
}

// Detached is Env's Detached on a real run: the foreground group that ps
// gives for the group leader's terminal is another group, or none where it
// has no terminal. It is false when it can't be told.
func Detached(group int) bool {
	if group <= 0 {
		return false
	}
	out, err := exec.Command("ps", "-o", "tpgid=", "-p", strconv.Itoa(group)).Output()
	if err != nil {
		return false
	}
	foreground, err := strconv.Atoi(strings.TrimSpace(string(out)))
	return err == nil && foreground != group
}

// sharedNotice tells the operator that a session whose hooks run outside any
// terminal gets no cards, and how to start one that does. It claims no more
// than Detached tells, which is also true of a session that no terminal ran.
const sharedNotice = "crook can't tell which terminal this session is in, because its hooks run " +
	"outside any terminal, so the inbox will show no cards for it. " +
	"For its cards, start it in a terminal with `%s`."

// answersWithin is how long the notice waits on the integrations, which holds
// back the instruction it is printed with.
var answersWithin = 2 * time.Second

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

func hook(ctx context.Context, env Env, args []string) error {
	if len(args) != 2 {
		return errors.New("want a harness's name and its pid")
	}
	i := slices.IndexFunc(Harnesses, func(h Harness) bool { return h.Name == args[0] })
	if i < 0 {
		return fmt.Errorf("unknown harness %q", args[0])
	}
	h := Harnesses[i]
	input, err := io.ReadAll(env.In)
	if err != nil {
		return err
	}
	e, err := h.read(input)
	if err != nil {
		return err
	}
	var out sessionOutput
	if e.instruct && env.Instruct {
		out.instruction = instruction
	}
	group := 0
	if e.moment != noMoment {
		pid, err := strconv.Atoi(args[1])
		if err != nil {
			return errors.Join(say(env, h, out), err)
		}
		group = env.Group(pid)
	}
	if e.moment == sessionStarted && h.sharedFix != "" && env.Detached(group) {
		// Such a process is in no terminal, so no agent is waited for.
		if e.startup && inUse(ctx, env.Inbox) {
			out.notice = fmt.Sprintf(sharedNotice, h.sharedFix)
		}
		return say(env, h, out)
	}
	if err := say(env, h, out); err != nil || e.moment == noMoment {
		return err
	}
	return report(ctx, env, h, group, e)
}

// say prints out, if there is anything to hand on.
func say(env Env, h Harness, out sessionOutput) error {
	if out == (sessionOutput{}) {
		return nil
	}
	return h.output(env.Out, out)
}

// inUse reports whether an integration answers that it has a place here:
// without one, the notice's session would have had no card anyway.
func inUse(ctx context.Context, in *inbox.Inbox) bool {
	ctx, cancel := context.WithTimeout(ctx, answersWithin)
	defer cancel()
	return in.InUse(ctx)
}

// settlePoll is how often a session's start looks for its agent.
const settlePoll = 50 * time.Millisecond

// report makes e's report for the agent whose process leads group, or none for
// one in no integration.
func report(ctx context.Context, env Env, h Harness, group int, e event) error {
	r, err := env.Inbox.Reporter(ctx, group, "")
	if e.moment == sessionStarted || e.settle {
		// Herdr learns which process a terminal runs a moment after it
		// starts (0.2 s, observed), and a harness's first hook can be sooner.
		for deadline := time.Now().Add(env.Settle); !r.Integrated() && time.Now().Before(deadline); {
			time.Sleep(settlePoll)
			r, err = env.Inbox.Reporter(ctx, group, "")
		}
	}
	if !r.Integrated() {
		return err
	}
	return env.Inbox.Take(ctx, r, func(last store.Record) (string, error) {
		now := next(current(last.Report), e, env.Now(), spoken{dismissed: last.Dismissed, refused: last.Refused})
		now.Harness, now.Session = h.App, e.session
		return encode(now)
	})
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
	case sessionStarted:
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
