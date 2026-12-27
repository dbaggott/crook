// Package herdr reads and writes Herdr terminals through the `hc` command.
//
// Every call goes through a Runner, so a test substitutes one that answers
// from fixtures and records the argv each call would have run.
package herdr

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/dbaggott/crook/core/process"
)

// Runner runs `hc` with args and returns what it printed on stdout.
type Runner interface {
	Run(ctx context.Context, args ...string) ([]byte, error)
}

// Error is a failed `hc` call. Kind is the error kind `hc --json` reports,
// such as not_found, or empty when it reported none.
type Error struct {
	Command string
	Kind    string
	Message string
	// Err is why hc could not be run or how it exited, or nil.
	Err error
}

func (e *Error) Unwrap() error { return e.Err }

func (e *Error) Error() string {
	if e.Kind == "" {
		return "hc " + e.Command + ": " + e.Message
	}
	return "hc " + e.Command + ": " + e.Kind + ": " + e.Message
}

// NotFound is the error kind of a terminal hc does not know.
const NotFound = "not_found"

// IsNotFound reports whether err is hc saying the terminal does not exist.
func IsNotFound(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Kind == NotFound
}

// ExecRunner runs the `hc` found on PATH.
type ExecRunner struct{}

func (ExecRunner) Run(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "hc", args...)
	process.Place(ctx, cmd)
	// A child hc leaves holding the pipes open would otherwise keep Output
	// waiting past ctx's end.
	cmd.WaitDelay = time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		e := &Error{Command: args[0], Message: err.Error() + ": " + strings.TrimSpace(stderr.String()), Err: err}
		var report struct {
			Error struct {
				Kind    string `json:"kind"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(stderr.Bytes(), &report) == nil && report.Error.Kind != "" {
			e.Kind, e.Message = report.Error.Kind, report.Error.Message
		}
		return nil, e
	}
	return out, nil
}

// Streamer runs `hc` with args and passes each line it prints to line, until
// it exits or ctx ends.
type Streamer interface {
	Stream(ctx context.Context, line func([]byte), args ...string) error
}

func (ExecRunner) Stream(ctx context.Context, line func([]byte), args ...string) error {
	cmd := exec.CommandContext(ctx, "hc", args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	// Not a Scanner, which caps a line's length: a snapshot of many terminals
	// is one long line.
	r := bufio.NewReader(out)
	for {
		l, err := r.ReadBytes('\n')
		if err != nil {
			break
		}
		line(l)
	}
	if err := cmd.Wait(); err != nil {
		return &Error{Command: args[0], Message: err.Error() + ": " + strings.TrimSpace(stderr.String())}
	}
	return nil
}

// cardEvents are the types of `hc events` events that can change an agent's
// cards: its status, turn or labels changed, or its terminal ended.
var cardEvents = map[string]bool{
	"status": true, "turn": true, "labels": true,
	"finished": true, "removed": true, "lost": true, "restarted": true,
}

// Watch follows `hc events` through s and calls changed whenever the cards of
// an agent on this machine may have changed, until the stream or ctx ends. The
// stream opens with a snapshot, which counts: anything may have changed before
// it. A working agent reports its status again and again as it goes, with a new
// message at most, which changes no card.
func Watch(ctx context.Context, s Streamer, changed func()) error {
	statuses := map[string]Status{}
	return s.Stream(ctx, func(l []byte) {
		var e struct {
			Method string `json:"method"`
			Params struct {
				Type     string `json:"type"`
				Terminal string `json:"terminal"`
				Data     struct {
					Status Status `json:"status"`
				} `json:"data"`
			} `json:"params"`
		}
		if json.Unmarshal(l, &e) != nil || e.Method == "heartbeat" {
			return
		}
		if e.Method == "event" {
			// Another machine's terminal is <machine>/<id>.
			if !cardEvents[e.Params.Type] || strings.Contains(e.Params.Terminal, "/") {
				return
			}
			if e.Params.Type == "status" {
				st := e.Params.Data.Status
				if st.State == "working" {
					st.Msg = ""
				}
				last, seen := statuses[e.Params.Terminal]
				if seen && last == st {
					return
				}
				statuses[e.Params.Terminal] = st
			}
		}
		changed()
	}, "events", "--json")
}

// Status is the agent status a program reports over OSC 7501. It is absent
// on a terminal whose program is not an agent.
type Status struct {
	App   string `json:"app"`
	State string `json:"state"`
	// Kind is permission, question or auth, on a blocked status when the
	// program said.
	Kind string `json:"kind"`
	Msg  string `json:"msg"`
}

// Foreground is the process a terminal runs in the foreground.
type Foreground struct {
	// Pid is the leader of the terminal's foreground process group.
	Pid int `json:"pid"`
}

// Terminal is the part of `hc get --json` the inbox reads.
type Terminal struct {
	Address string            `json:"address"`
	Title   string            `json:"title"`
	Turn    uint64            `json:"turn"`
	Labels  map[string]string `json:"labels"`
	Status  *Status           `json:"status"`
	// Program is the pid of the program the terminal was started with, such as
	// a shell. The terminal finishes when it ends.
	Program int `json:"pid"`
	// Foreground is nil once the terminal's program has finished.
	Foreground *Foreground `json:"foreground"`
}

// Pid is the terminal's foreground pid, or 0 when nothing runs in it.
func (t Terminal) Pid() int {
	if t.Foreground == nil {
		return 0
	}
	return t.Foreground.Pid
}

// OverProgram reports whether another program, such as a shell, started what
// the terminal runs in the foreground, and stays when that ends.
func (t Terminal) OverProgram() bool {
	return t.Program != 0 && t.Pid() != 0 && t.Pid() != t.Program
}

// Where is the terminal's place in Herdr ("project / 1"), which Herdr keeps
// as the `where` label.
func (t Terminal) Where() string { return t.Labels["where"] }

// Client is the set of `hc` calls the inbox makes.
type Client struct {
	Runner Runner
}

// List returns the address of every live terminal on this machine. `hc ls`
// also lists the terminals of each machine added to this one, as
// `<machine>/<id>`; those are left out, since that machine answers for its own.
func (c Client) List(ctx context.Context) ([]string, error) {
	out, err := c.Runner.Run(ctx, "ls", "--json")
	if err != nil {
		return nil, err
	}
	var resp struct {
		Machines []struct {
			Name string `json:"name"`
		} `json:"machines"`
		Terminals []struct {
			Address string `json:"address"`
		} `json:"terminals"`
	}
	if err := json.Unmarshal(out, &resp); err != nil {
		return nil, fmt.Errorf("hc ls: %w", err)
	}
	addrs := []string{}
	for _, t := range resp.Terminals {
		remote := false
		for _, m := range resp.Machines {
			remote = remote || strings.HasPrefix(t.Address, m.Name+"/")
		}
		if !remote {
			addrs = append(addrs, t.Address)
		}
	}
	return addrs, nil
}

// Get returns one terminal.
func (c Client) Get(ctx context.Context, address string) (Terminal, error) {
	var t Terminal
	out, err := c.Runner.Run(ctx, "get", "--json", "--", address)
	if err != nil {
		return t, err
	}
	if err := json.Unmarshal(out, &t); err != nil {
		return t, fmt.Errorf("hc get %s: %w", address, err)
	}
	return t, nil
}

// Read returns the text on a terminal's screen.
func (c Client) Read(ctx context.Context, address string) (string, error) {
	out, err := c.Runner.Run(ctx, "read", "--json", "--", address)
	if err != nil {
		return "", err
	}
	var resp struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(out, &resp); err != nil {
		return "", fmt.Errorf("hc read %s: %w", address, err)
	}
	return resp.Text, nil
}

// Label sets one label on a terminal; an empty value removes it.
func (c Client) Label(ctx context.Context, address, key, value string) error {
	_, err := c.Runner.Run(ctx, "label", "--json", "--", address, key+"="+value)
	return err
}

// Send pastes text into a terminal and presses Enter. The `--` keeps text
// that starts with a dash from being read as a flag.
func (c Client) Send(ctx context.Context, address, text string) error {
	_, err := c.Runner.Run(ctx, "send", "--json", "--", address, text)
	return err
}

// Answer is Send into a blocked terminal, which hc otherwise refuses since
// the text may answer the dialog it is blocked on. Call it only once that
// dialog is seen waiting for this text.
func (c Client) Answer(ctx context.Context, address, text string) error {
	_, err := c.Runner.Run(ctx, "send", "--json", "--force", "--", address, text)
	return err
}

// Keys presses named keys, such as enter or 2, in a terminal.
func (c Client) Keys(ctx context.Context, address string, keys ...string) error {
	_, err := c.Runner.Run(ctx, append([]string{"keys", "--json", "--", address}, keys...)...)
	return err
}

// Kill ends a terminal's program.
func (c Client) Kill(ctx context.Context, address string) error {
	_, err := c.Runner.Run(ctx, "kill", "--json", "--", address)
	return err
}

// Remove removes a finished terminal.
func (c Client) Remove(ctx context.Context, address string) error {
	_, err := c.Runner.Run(ctx, "rm", "--json", "--", address)
	return err
}
