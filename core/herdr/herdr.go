// Package herdr reads and writes Herdr terminals through the `hc` command.
//
// Every call goes through a Runner, so a test substitutes one that answers
// from fixtures and records the argv each call would have run.
package herdr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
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
}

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
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		e := &Error{Command: args[0], Message: err.Error() + ": " + strings.TrimSpace(stderr.String())}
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

// Keys presses named keys, such as enter or 2, in a terminal.
func (c Client) Keys(ctx context.Context, address string, keys ...string) error {
	_, err := c.Runner.Run(ctx, append([]string{"keys", "--json", "--", address}, keys...)...)
	return err
}
