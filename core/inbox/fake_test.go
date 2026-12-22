package inbox

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/dbaggott/crook/core/herdr"
)

// fakeHC answers `hc` calls from an in-memory set of terminals, applies
// labels to them, and records every argv it was given.
type fakeHC struct {
	terms   map[string]*herdr.Terminal
	screens map[string]string
	// redraws are the screens the agents show once a key is pressed, by key.
	redraws map[string]string
	// react, when set, is what the agent's screen shows once it gets a key
	// or a text, by the call's command and that key or text.
	react func(cmd, input string) string
	// afterReads are screens that replace the agent's once it was read that many
	// times.
	afterReads map[int]string
	reads      int
	// delay is how long each call takes.
	delay time.Duration
	calls [][]string
	// listed are addresses `ls` lists that `get` does not know: terminals
	// that ended between the two calls.
	listed []string
	// fail holds addresses whose every call fails.
	fail map[string]bool
	// unreadable holds addresses whose screen read fails with kind.
	unreadable map[string]string
	// slowKill is how many reads after a kill the terminal stays live.
	slowKill int
	// failRemove makes rm fail.
	failRemove bool
	// failAfterKill makes every call on a terminal fail once it is killed.
	failAfterKill bool
	// terminated are the pids SIGTERM was sent to, and stuck keeps the agent
	// running when it is.
	terminated []int
	stuck      bool
	// staleStatus keeps the status of an agent that ended.
	staleStatus bool
	// worksAfter makes the agent work once ctrl+c is pressed.
	worksAfter bool
	// quitAfter is how many presses of ctrl+c end the agent, if any do.
	quitAfter int
	// machines are the machines added to this one, which `ls` lists; with
	// none, `ls` leaves the key out, as hc does.
	machines []string
}

func newFakeHC(terms ...herdr.Terminal) *fakeHC {
	f := &fakeHC{terms: map[string]*herdr.Terminal{}, screens: map[string]string{}, fail: map[string]bool{}, unreadable: map[string]string{}}
	for i := range terms {
		t := terms[i]
		if t.Labels == nil {
			t.Labels = map[string]string{}
		}
		f.terms[t.Address] = &t
	}
	return f
}

func (f *fakeHC) Run(_ context.Context, args ...string) ([]byte, error) {
	time.Sleep(f.delay)
	f.calls = append(f.calls, append([]string(nil), args...))
	// Every call the client makes is `<cmd> --json -- <terminal> ...`, but ls,
	// and `send --json --force -- <terminal> <text>`.
	if args[0] == "ls" {
		addrs := make([]string, 0, len(f.terms))
		for a := range f.terms {
			addrs = append(addrs, a)
		}
		addrs = append(addrs, f.listed...)
		sort.Strings(addrs)
		var resp struct {
			Machines  []map[string]string `json:"machines,omitempty"`
			Terminals []map[string]string `json:"terminals"`
		}
		for _, m := range f.machines {
			resp.Machines = append(resp.Machines, map[string]string{"name": m, "state": "connected"})
		}
		for _, a := range addrs {
			resp.Terminals = append(resp.Terminals, map[string]string{"address": a})
		}
		return json.Marshal(resp)
	}
	if len(args) > 2 && args[0] == "send" && args[2] == "--force" {
		args = slices.Delete(slices.Clone(args), 2, 3)
	}
	if len(args) < 4 || args[1] != "--json" || args[2] != "--" {
		return nil, fmt.Errorf("fake hc: unexpected argv %q", args)
	}
	if f.fail[args[3]] {
		return nil, &herdr.Error{Command: args[0], Kind: "unavailable", Message: "fake failure"}
	}
	t, ok := f.terms[args[3]]
	if !ok {
		return nil, &herdr.Error{Command: args[0], Kind: herdr.NotFound, Message: "no terminal " + args[3]}
	}
	switch args[0] {
	case "get":
		if f.slowKill > 0 && t.Status == nil {
			f.slowKill--
			if f.slowKill == 0 {
				t.Foreground = nil
			}
		}
		return json.Marshal(t)
	case "read":
		if kind, ok := f.unreadable[t.Address]; ok {
			return nil, &herdr.Error{Command: args[0], Kind: kind, Message: "fake read failure"}
		}
		text := f.screens[t.Address]
		f.reads++
		if next, ok := f.afterReads[f.reads]; ok {
			f.screens[t.Address] = next
		}
		return json.Marshal(map[string]any{"complete": true, "how": "screen", "text": text})
	case "label":
		for _, kv := range args[4:] {
			k, v, _ := strings.Cut(kv, "=")
			if v == "" {
				delete(t.Labels, k)
			} else {
				t.Labels[k] = v
			}
		}
		return json.Marshal(t)
	case "send", "keys":
		if f.worksAfter {
			t.Status.State = StateWorking
		}
		if args[0] == "keys" && args[4] == "ctrl+c" && f.quitAfter > 0 {
			if f.quitAfter--; f.quitAfter == 0 {
				f.exit(t)
			}
		}
		if next, ok := f.redraws[args[4]]; ok && args[0] == "keys" {
			f.screens[t.Address] = next
		}
		if f.react != nil {
			f.screens[t.Address] = f.react(args[0], args[4])
		}
		return []byte(`{"started":null,"status":null,"turn":0}`), nil
	case "kill":
		f.fail[args[3]] = f.failAfterKill
		t.Status = nil
		if f.slowKill == 0 {
			t.Foreground = nil
		}
		return json.Marshal(t)
	case "rm":
		if f.failRemove || t.Foreground != nil {
			return nil, &herdr.Error{Command: args[0], Kind: "invalid", Message: "the terminal is still live"}
		}
		delete(f.terms, t.Address)
		return []byte(`{"removed":"` + t.Address + `"}`), nil
	}
	return nil, fmt.Errorf("fake hc: unknown command %q", args[0])
}

// writes returns the calls that change something: label, send, keys, kill
// and rm.
func (f *fakeHC) writes() [][]string {
	var out [][]string
	for _, c := range f.calls {
		if slices.Contains([]string{"label", "send", "keys", "kill", "rm"}, c[0]) {
			out = append(out, c)
		}
	}
	return out
}

// inbox is an inbox over f in which SIGTERM ends the agent whose pid it gets.
func (f *fakeHC) inbox() *Inbox {
	in := New(herdr.Client{Runner: f})
	in.terminate = func(pid int) error {
		f.terminated = append(f.terminated, pid)
		for _, t := range f.terms {
			if t.Pid() == pid && !f.stuck {
				f.exit(t)
			}
		}
		return nil
	}
	return in
}

// exit ends the agent in t, which leaves the shell that started it.
func (f *fakeHC) exit(t *herdr.Terminal) {
	t.Foreground = &herdr.Foreground{Pid: t.Program}
	if !f.staleStatus {
		t.Status = nil
	}
}

// inShell is t with its agent started from a shell.
func inShell(t herdr.Terminal) herdr.Terminal {
	t.Program = shellPid
	return t
}

// shellPid is the pid of the shell inShell gives a terminal.
const shellPid = 50

// agentPid is the foreground pid of every terminal agent makes, and the pid
// the tests' labels are written for.
const agentPid = 100

func agent(address, state string, turn uint64, labels map[string]string) herdr.Terminal {
	return herdr.Terminal{
		Address:    address,
		Title:      "title " + address,
		Turn:       turn,
		Labels:     labels,
		Status:     &herdr.Status{App: "claude-code", State: state},
		Foreground: &herdr.Foreground{Pid: agentPid},
	}
}

func items(t *testing.T, f *fakeHC) []Item {
	t.Helper()
	its, errs, err := f.inbox().Items(context.Background())
	if err != nil || len(errs) != 0 {
		t.Fatalf("Items: %v %v", err, errs)
	}
	return its
}

// withFacts lists the cards of in as `ls --json` does, with their facts.
func withFacts(t *testing.T, in *Inbox) []Item {
	t.Helper()
	its, errs, err := in.Items(t.Context())
	if err != nil || len(errs) != 0 {
		t.Fatalf("Items: %v %v", err, errs)
	}
	return WithReadings(its, in.Read(t.Context(), Subjects(its)))
}

func ids(its []Item) []string {
	out := make([]string, len(its))
	for i, it := range its {
		out[i] = it.ID
	}
	return out
}

func labelJSON(t *testing.T, l Label) string {
	t.Helper()
	if l.Time == 0 {
		l.Time = labelTime
	}
	b, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// labelTime is the time labelJSON gives a label that has none.
const labelTime = 1766246400000

// readScreen returns testdata/<name>, an `hc read` of an agent's screen
// captured from Herdr.
func readScreen(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
