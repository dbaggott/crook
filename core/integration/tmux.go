package integration

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/dbaggott/crook/core/process"
)

// Tmux reads and types in the panes of tmux. It is no Integration: tmux knows
// nothing of an agent, so what runs in a pane stays an agent in none.
type Tmux struct {
	// run runs tmux with stdin and args, and returns what it printed.
	run func(ctx context.Context, stdin string, args ...string) (string, error)
	// holds reports whether the agent that a pid names has the terminal that
	// another process runs in.
	holds func(agent, other int) bool
}

// NewTmux returns the panes of this machine's tmux servers.
func NewTmux() Tmux { return Tmux{runTmux, process.Holds} }

// tmuxTimeout bounds one call of tmux, which waits for as long as its server
// hangs.
const tmuxTimeout = 3 * time.Second

func runTmux(ctx context.Context, stdin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, tmuxTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "tmux", args...)
	cmd.Stdin, cmd.WaitDelay = strings.NewReader(stdin), time.Second
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return "", errSlow
	}
	if err != nil {
		return "", fmt.Errorf("tmux: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}

// errSlow is that tmux did not answer in time. It may still do what it was asked.
var errSlow = errors.New("tmux did not answer in time")

var paneID = regexp.MustCompile(`^%[0-9]+$`)

// PaneOf is the address of the pane that getenv's program was started in, its
// server's socket and its id after a comma, or empty when it was in none.
func PaneOf(getenv func(string) string) string {
	// TMUX is the socket, the server's pid and a session, between commas.
	parts, pane := strings.Split(getenv("TMUX"), ","), getenv("TMUX_PANE")
	if len(parts) < 3 || !paneID.MatchString(pane) {
		return ""
	}
	return strings.Join(parts[:len(parts)-2], ",") + "," + pane
}

// splitPane is the server's socket and the id of the pane at address.
func splitPane(address string) (socket, pane string) {
	i := strings.LastIndex(address, ",")
	return address[:max(i, 0)], address[i+1:]
}

// errLeft is why nothing is typed in a pane.
var errLeft = errors.New("the agent is no longer in the foreground of its tmux pane, or the pane takes no input")

// At returns the agent that pid names in the pane at address, or false when it
// is not in the foreground there, the pane takes no input, or gives what is
// typed in it to other panes too.
func (t Tmux) At(ctx context.Context, address string, pid int) (Agent, bool) {
	a := Agent{Address: address, Pid: pid, Can: ReadScreen | SendText | PressKeys}
	return a, t.check(ctx, a) == nil
}

// check fails unless a is still where it can be answered. No key goes to a pane
// without it, since the shell that an agent leaves there would run what it is
// sent.
func (t Tmux) check(ctx context.Context, a Agent) error {
	socket, pane := splitPane(a.Address)
	// For a pane that is gone, tmux prints blanks.
	out, err := t.run(ctx, "", "-S", socket, "display-message", "-p", "-t", pane, "#{pane_id} #{pane_pid} #{pane_dead}#{pane_input_off}#{pane_synchronized}")
	if err != nil {
		return err
	}
	said := strings.Fields(out)
	if len(said) < 2 || said[0] != pane || len(said) > 2 && strings.Contains(said[2], "1") {
		return errLeft
	}
	if first, err := strconv.Atoi(said[1]); err != nil || !t.holds(a.Pid, first) {
		return errLeft
	}
	return nil
}

// Screen returns what the agent shows, also while the pane is in copy mode.
func (t Tmux) Screen(ctx context.Context, a Agent) (string, error) {
	if err := t.check(ctx, a); err != nil {
		return "", err
	}
	socket, pane := splitPane(a.Address)
	return t.run(ctx, "", "-S", socket, "capture-pane", "-p", "-t", pane)
}

// Send pastes text and presses Enter. A draft in the agent's input box goes
// with it.
func (t Tmux) Send(ctx context.Context, a Agent, text string) error {
	if err := t.check(ctx, a); err != nil {
		return fmt.Errorf("it was not sent: %w", err)
	}
	socket, pane := splitPane(a.Address)
	buffer := "crook-" + rand.Text()
	// In copy mode, tmux would not mark it as a paste.
	_, err := t.run(ctx, typable(text), "-S", socket, "copy-mode", "-q", "-t", pane, ";", "load-buffer", "-b", buffer, "-", ";", "paste-buffer", "-d", "-p", "-r", "-b", buffer, "-t", pane)
	if err != nil {
		_, _ = t.run(context.WithoutCancel(ctx), "", "-S", socket, "delete-buffer", "-b", buffer)
		if errors.Is(err, errSlow) {
			return fmt.Errorf("it may have been typed in the agent's tmux pane, but was not sent, so look there: %w", err)
		}
		return fmt.Errorf("it was not sent: %w", err)
	}
	// A shell holds a paste until Enter, so this keeps one that the agent just
	// left from running it.
	if err := t.Keys(ctx, a, "enter"); err != nil {
		return fmt.Errorf("it was typed in the agent's tmux pane, but not sent, so look there: %w", err)
	}
	return nil
}

// Answer is Send, as tmux knows of no agent that it is blocked.
func (t Tmux) Answer(ctx context.Context, a Agent, text string) error { return t.Send(ctx, a, text) }

// Keys presses keys once the pane has left copy mode, or any other mode of
// tmux, which would take them.
func (t Tmux) Keys(ctx context.Context, a Agent, keys ...string) error {
	socket, pane := splitPane(a.Address)
	args := []string{"-S", socket, "copy-mode", "-q", "-t", pane, ";", "send-keys", "-t", pane}
	for _, k := range keys {
		args = append(args, tmuxKey(k))
	}
	if err := t.check(ctx, a); err != nil {
		return err
	}
	_, err := t.run(ctx, "", args...)
	return err
}

// tmuxKey is tmux's name for the key that Herdr, and so the core, calls name.
func tmuxKey(name string) string {
	switch name {
	case "enter":
		return "Enter"
	case "esc":
		return "Escape"
	case "backspace":
		return "BSpace"
	case "up", "down", "left", "right":
		return strings.ToUpper(name[:1]) + name[1:]
	}
	if letter, ok := strings.CutPrefix(name, "ctrl+"); ok {
		return "C-" + letter
	}
	return name
}

// typable is text without the control characters that could end its paste or be
// keys.
func typable(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, text)
}
