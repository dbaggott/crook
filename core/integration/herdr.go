package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/dbaggott/crook/core/herdr"
)

// Runner runs Herdr's command, `hc`, and follows its events.
type Runner interface {
	herdr.Runner
	herdr.Streamer
}

// Herdr is the integration of Herdr, whose places are its terminals.
type Herdr struct {
	client herdr.Client
	events herdr.Streamer
}

// NewHerdr returns Herdr's integration through run.
func NewHerdr(run Runner) *Herdr { return &Herdr{herdr.Client{Runner: run}, run} }

func (*Herdr) Name() string  { return "herdr" }
func (*Herdr) Title() string { return "Herdr" }

func (*Herdr) Hosts(getenv func(string) string) bool { return getenv("HC_TERMINAL_ID") != "" }

// list returns the addresses of the terminals.
func (h *Herdr) list(ctx context.Context) ([]string, error) {
	addresses, err := h.client.List(ctx)
	return addresses, installed(err)
}

// installed is err, which running hc gave, as ErrNotInstalled when there is no
// hc to run.
func installed(err error) error {
	if errors.Is(err, exec.ErrNotFound) {
		return fmt.Errorf("%w: %w", ErrNotInstalled, err)
	}
	return err
}

func (h *Herdr) Agents(ctx context.Context) ([]Agent, []Unread, error) {
	addresses, err := h.list(ctx)
	if err != nil {
		return nil, nil, err
	}
	var agents []Agent
	var unread []Unread
	for _, address := range addresses {
		t, err := h.client.Get(ctx, address)
		switch {
		case herdr.IsNotFound(err):
			// It ended since the list was read.
		case err != nil:
			unread = append(unread, Unread{h.Name(), address, err})
		default:
			agents = append(agents, seenIn(address, t))
		}
	}
	return agents, unread, nil
}

// Find does not ask the environment's HC_TERMINAL_ID: a harness that runs
// every session's hooks in one shared server, as Codex's daemon does, passes on
// that of the terminal that started it. That server has a process group of its
// own, so it is found in no terminal.
func (h *Herdr) Find(ctx context.Context, pid int) (Agent, bool, error) {
	if pid <= 0 {
		return Agent{}, false, nil
	}
	addresses, err := h.list(ctx)
	if err != nil {
		return Agent{}, false, err
	}
	var failed error
	for _, address := range addresses {
		t, err := h.client.Get(ctx, address)
		switch {
		case herdr.IsNotFound(err):
		case err != nil:
			failed = errors.Join(failed, err)
		case t.Pid() == pid:
			return seenIn(address, t), true, nil
		}
	}
	return Agent{}, false, failed
}

func (h *Herdr) At(ctx context.Context, a Agent) (Agent, bool, error) {
	t, err := h.client.Get(ctx, a.Address)
	if herdr.IsNotFound(err) {
		return Agent{}, false, nil
	}
	return seenIn(a.Address, t), err == nil, err
}

// seenIn is what the terminal at address runs.
func seenIn(address string, t herdr.Terminal) Agent {
	a := Agent{
		Address: address, Where: t.Where(), Title: t.Title, Pid: t.Pid(), Turn: t.Turn,
		Can:    ReadScreen | SendText | PressKeys | ClosePlace | GoTo,
		Former: formerly(address, t),
	}
	if t.OverProgram() {
		a.Can |= EndAgent
	}
	if s := t.Status; s != nil {
		a.Harness, a.State, a.Kind, a.Message = s.App, s.State, s.Kind, s.Msg
	}
	return a
}

func (h *Herdr) Watch(ctx context.Context, changed func()) error {
	return installed(herdr.Watch(ctx, h.events, changed))
}

// changedLabel is the one label crook writes. Herdr tells its app, on every
// machine, and `hc events` of every change of a label. Its value says nothing,
// so that nothing can depend on it.
const changedLabel = "crook.changed"

func (h *Herdr) Changed(ctx context.Context, a Agent) error {
	return h.client.Label(ctx, a.Address, changedLabel, strconv.FormatInt(time.Now().UnixNano(), 10))
}

func (h *Herdr) Screen(ctx context.Context, a Agent) (string, error) {
	return h.client.Read(ctx, a.Address)
}

func (h *Herdr) Send(ctx context.Context, a Agent, text string) error {
	return h.client.Send(ctx, a.Address, text)
}

func (h *Herdr) Answer(ctx context.Context, a Agent, text string) error {
	return h.client.Answer(ctx, a.Address, text)
}

func (h *Herdr) Keys(ctx context.Context, a Agent, keys ...string) error {
	return h.client.Keys(ctx, a.Address, keys...)
}

const (
	// finishTimeout bounds how long Close waits for a killed terminal to
	// finish before it removes it.
	finishTimeout = 5 * time.Second
	finishPoll    = 50 * time.Millisecond
)

// Close waits for the terminal to finish, since Herdr removes no other.
func (h *Herdr) Close(ctx context.Context, a Agent) error {
	if err := h.client.Kill(ctx, a.Address); err != nil {
		return err
	}
	deadline := time.Now().Add(finishTimeout)
	for {
		now, there, err := h.At(ctx, a)
		if err != nil {
			return fmt.Errorf("the agent was ended, but its terminal could not be read: %w", err)
		}
		if !there {
			return nil
		}
		if now.Pid == 0 {
			break
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("the agent was ended, but its terminal did not finish within %s, so it was not removed", finishTimeout)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(finishPoll):
		}
	}
	if err := h.client.Remove(ctx, a.Address); err != nil {
		return fmt.Errorf("the agent was ended, but its terminal was not removed: %w", err)
	}
	return nil
}

// The labels that crook 6 and earlier kept an agent's state in: the contract's
// document, what names the dismissed card, and the card a press was refused on.
const (
	formerReport    = "crook"
	formerDismissed = "crook.hidden"
	formerRefused   = "crook.refused"
)

// formerVersion is the contract's version that crook 6.3 wrote to a label, and
// reportVersion that of the reports made of it.
const (
	formerVersion = 7
	reportVersion = 8
)

// formerly is what an earlier crook called the agent in t, and kept in t's
// labels.
func formerly(address string, t herdr.Terminal) *Former {
	prefix := func(pid int) string { return address + ":" + strconv.Itoa(pid) }
	f := &Former{Prefix: prefix(t.Pid())}
	label, dismissed, refused := t.Labels[formerReport], t.Labels[formerDismissed], t.Labels[formerRefused]
	if label == "" && dismissed == "" && refused == "" {
		return f
	}
	k := &Kept{Pid: t.Pid(), Dismissed: dismissed, Refused: refused}
	report, pid := reportOf(label)
	if pid == 0 {
		// The id of a card names the pid too.
		id, _ := strings.CutPrefix(dismissed, address+":")
		id, _, _ = strings.Cut(id, ":")
		pid, _ = strconv.Atoi(id)
	}
	if pid > 0 {
		k.Pid = pid
	}
	k.Report, k.Prefix = report, prefix(k.Pid)
	f.Kept = k
	return f
}

// reportOf is the report that label makes, and the pid it was written for. The
// contract's next version differs only in that a report's command names the
// agent. A label of another version, or one that can't be read, stays as it is,
// for the core to refuse, and names no pid. So does one that crook 6 refused and
// the next version would not: with no usable pid, or a field that was new.
func reportOf(label string) (report string, pid int) {
	var fields map[string]json.RawMessage
	var head struct{ Version, Pid int }
	if json.Unmarshal([]byte(label), &fields) != nil || json.Unmarshal([]byte(label), &head) != nil || head.Version != formerVersion || head.Pid <= 0 || head.Pid > math.MaxInt32 {
		return label, 0
	}
	for _, added := range []string{"harness", "title", "session"} {
		if _, ok := fields[added]; ok {
			return label, 0
		}
	}
	delete(fields, "pid")
	fields["version"] = json.RawMessage(strconv.Itoa(reportVersion))
	made, err := json.Marshal(fields)
	if err != nil {
		return label, 0
	}
	return string(made), head.Pid
}

func (h *Herdr) Forget(ctx context.Context, a Agent) error {
	var failed error
	for _, key := range []string{formerReport, formerDismissed, formerRefused} {
		failed = errors.Join(failed, h.client.Label(ctx, a.Address, key, ""))
	}
	return failed
}
