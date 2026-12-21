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
	"slices"
	"strconv"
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
	if e.instruct && env.Instruct {
		if err := h.instruct(env.Out, instruction); err != nil {
			return err
		}
	}
	if e.moment == noMoment {
		return nil
	}
	pid, err := strconv.Atoi(args[1])
	if err != nil {
		return err
	}
	return write(ctx, env, env.Group(pid), e)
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
	value, err := encode(next(current(t.Labels[inbox.LabelKey]), e, group, env.Now()))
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

// next is the label that follows last at e, for the agent whose process is
// pid.
func next(last inbox.Label, e event, pid int, now time.Time) inbox.Label {
	own := last.Pid == pid
	l := inbox.Label{
		Version: inbox.LabelVersion, Writer: name, Time: now.UnixMilli(), Pid: pid,
		Turn: last.Turn + 1, Asks: []inbox.LabelAsk{},
	}
	switch e.moment {
	case sessionStarted:
		l.Ended = true
	case turnEnded:
		if own && !last.Ended {
			l.Turn = last.Turn
		}
		l.Ended, l.Asks = true, append(l.Asks, e.asks...)
	case promptShown:
		if own {
			l.Turn, l.Ended, l.Asks = last.Turn, last.Ended, last.Asks
		}
		l.Prompt = e.prompt
	}
	return l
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
