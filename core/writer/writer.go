// Package writer is crook's own contract writer, `crook hook`: an agent
// harness runs it at its hooks, and it writes the `crook` label on the agent's
// terminal and tells the agent how to end a turn. When to write what is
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
	"github.com/dbaggott/crook/core/herdr"
	"github.com/dbaggott/crook/core/inbox"
)

// name is what the label calls this writer.
const name = "crook"

// instruction tells an agent how to end a turn, for closingAsks to read.
//
//go:embed instruction.md
var instruction string

// Env is what a hook runs with, passed in so that a test can stand in for the
// harness and Herdr.
type Env struct {
	In       io.Reader
	Out, Err io.Writer
	Herdr    herdr.Client
	// Group is a process's group, or 0 when it has none.
	Group func(pid int) int
	// Detached reports whether the process that leads a group is in no
	// terminal's foreground.
	Detached func(group int) bool
	// Settle is how long the first write of an agent waits for Herdr to know
	// that the harness runs in one of its terminals.
	Settle time.Duration
	// Instruct is whether a session's start gives the instruction.
	Instruct bool
	Now      func() time.Time
}

// inHerdr reports whether getenv is that of a program in one of Herdr's
// terminals.
func inHerdr(getenv func(string) string) bool { return getenv("HC_TERMINAL_ID") != "" }

// Instruct is Env's Instruct on a real run, closingLine being the config's.
func Instruct(getenv func(string) string, closingLine string) bool {
	return closingLine != config.InHerdr || inHerdr(getenv)
}

// Settle is Env's Settle on a real run: none outside Herdr's terminals.
func Settle(getenv func(string) string) time.Duration {
	if !inHerdr(getenv) {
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

// herdrAnswersWithin is how long the notice waits on Herdr, which holds back
// the instruction it is printed with.
var herdrAnswersWithin = 2 * time.Second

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
		// Such a process is in no terminal, so none is waited for or written.
		if e.startup && herdrHasTerminals(ctx, env.Herdr) {
			out.notice = fmt.Sprintf(sharedNotice, h.sharedFix)
		}
		return say(env, h, out)
	}
	if err := say(env, h, out); err != nil || e.moment == noMoment {
		return err
	}
	return write(ctx, env, group, e)
}

// say prints out, if there is anything to hand on.
func say(env Env, h Harness, out sessionOutput) error {
	if out == (sessionOutput{}) {
		return nil
	}
	return h.output(env.Out, out)
}

// herdrHasTerminals reports whether Herdr answers with a terminal on this
// machine: without one, crook is not in use here.
func herdrHasTerminals(ctx context.Context, hc herdr.Client) bool {
	ctx, cancel := context.WithTimeout(ctx, herdrAnswersWithin)
	defer cancel()
	addresses, err := hc.List(ctx)
	return err == nil && len(addresses) > 0
}

// settlePoll is how often a session's start looks for its terminal.
const settlePoll = 50 * time.Millisecond

// write writes e's label on the agent's terminal, or nothing where the agent
// runs in none.
func write(ctx context.Context, env Env, group int, e event) error {
	t, ok, err := terminalOf(ctx, env.Herdr, group)
	if e.moment == sessionStarted || e.settle {
		// Herdr learns which process a terminal runs a moment after it
		// starts (0.2 s, observed), and a harness's first hook can be sooner.
		for deadline := time.Now().Add(env.Settle); !ok && time.Now().Before(deadline); {
			time.Sleep(settlePoll)
			t, ok, err = terminalOf(ctx, env.Herdr, group)
		}
	}
	if err != nil || !ok {
		return err
	}
	said := spoken{hidden: t.Labels[inbox.HiddenKey], refused: t.Labels[inbox.RefusedKey]}
	value, err := encode(next(current(t.Labels[inbox.LabelKey]), e, group, env.Now(), said))
	if err != nil {
		return err
	}
	return env.Herdr.Label(ctx, t.Address, inbox.LabelKey, value)
}

// terminalOf is the terminal on this machine whose foreground process group is
// group, which is false when there is none. The environment's HC_TERMINAL_ID
// is not asked: a harness that runs every session's hooks in one shared server,
// as Codex's daemon does, passes on that of the terminal that started it. That
// server has a process group of its own, so its hooks find no terminal.
func terminalOf(ctx context.Context, hc herdr.Client, group int) (herdr.Terminal, bool, error) {
	if group <= 0 {
		return herdr.Terminal{}, false, nil
	}
	addresses, err := hc.List(ctx)
	if err != nil {
		return herdr.Terminal{}, false, err
	}
	var failed error
	for _, a := range addresses {
		t, err := hc.Get(ctx, a)
		if err != nil {
			// It may have ended since the list was read.
			failed = errors.Join(failed, err)
			continue
		}
		if t.Pid() == group {
			t.Address = a
			return t, true, nil
		}
	}
	return herdr.Terminal{}, false, failed
}

// current is the label a terminal has, or the zero label when it has none
// that is valid.
func current(value string) inbox.Label {
	l, err := inbox.ParseLabel(value)
	if err != nil || l.Turn >= inbox.MaxTurn {
		return inbox.Label{}
	}
	return l
}

// spoken is what the operator's presses left on the agent's terminal: the
// dismissed card, as inbox.HiddenKey holds it, and the turn's card a press was
// refused on, as inbox.RefusedKey does.
type spoken struct{ hidden, refused string }

// next is the label that follows last at e, for the agent whose process is
// pid, with said on its terminal.
func next(last inbox.Label, e event, pid int, now time.Time, said spoken) inbox.Label {
	own := last.Pid == pid
	l := inbox.Label{
		Version: inbox.LabelVersion, Writer: name, Time: now.UnixMilli(), Pid: pid,
		Turn: last.Turn + 1, Asks: []inbox.LabelAsk{},
	}
	switch e.moment {
	case sessionStarted:
		l.Ended = true
	case turnStarted:
		if e.byAgent && own {
			l.Open = unanswered(last)
		}
	case turnEnded:
		var open *inbox.Open
		if own && !last.Ended {
			l.Turn, open = last.Turn, last.Open
		}
		l.Ended, l.Asks = true, append(l.Asks, e.asks...)
		// Without a request, a label's asks are its own turn's.
		if open != nil && len(l.Asks) > 0 && repeats(open.Asks, l.Asks) && !said.answered(open.Request, l.Asks, pid) {
			l.Request = &open.Request
		}
	case promptShown:
		// The turn goes on only once the operator has dealt with the prompt.
		if own {
			l.Turn, l.Ended, l.Asks, l.Request = last.Turn, last.Ended, last.Asks, last.Request
		}
		l.Prompt = e.prompt
	}
	return l
}

// unanswered is what last, the agent's own label, leaves the operator owing
// as a turn that the agent's own work started begins: the asks of the turn
// that ended, or what the turn that runs carries, if any.
func unanswered(last inbox.Label) *inbox.Open {
	switch {
	case last.Ended && len(last.Asks) > 0:
		return &inbox.Open{Request: last.RequestTurn(), Asks: last.Asks}
	case !last.Ended:
		return last.Open
	}
	return nil
}

// answered reports whether a press of the operator's on the agent whose
// process is pid makes asks, which repeat those of request, a new request: a
// press refused on a card of the request or a later one, or a dismissal of the
// request that asks would not keep hidden, since they say something else.
func (s spoken) answered(request uint64, asks []inbox.LabelAsk, pid int) bool {
	if _, p, turn, _, err := inbox.ParseItemID(s.refused); err == nil && p == pid {
		if n, ok := writerTurn(turn); ok && n >= request {
			return true
		}
	}
	_, p, turn, dismissed, err := inbox.ParseItemID(s.hidden)
	if err != nil || p != pid || turn != inbox.WriterTurn(request) {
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

// encode is l as the label's value, once crook itself can read it.
func encode(l inbox.Label) (string, error) {
	var b bytes.Buffer
	if err := inbox.WriteJSON(&b, l); err != nil {
		return "", err
	}
	value := string(bytes.TrimSpace(b.Bytes()))
	if _, err := inbox.ParseLabel(value); err != nil {
		return "", fmt.Errorf("the label to write is not valid: %w", err)
	}
	return value, nil
}
