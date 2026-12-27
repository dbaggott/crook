package inbox

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dbaggott/crook/core/herdr"
	"github.com/dbaggott/crook/core/integration"
	"github.com/dbaggott/crook/core/process"
	"github.com/dbaggott/crook/core/store"
)

// term is a terminal, and the last report of the agent in it.
type term struct {
	herdr.Terminal
	made string
}

// fakeHC answers `hc` calls from an in-memory set of terminals, applies
// labels to them, and records every argv it was given. It is the table of the
// processes too: those in its terminals run, and those in running.
type fakeHC struct {
	t     testing.TB
	terms map[string]*term
	store *store.Store
	dir   string
	// running are the agents in no terminal.
	running map[int]bool
	// ownTerminal are those of them that are their terminal's own program, or
	// not in the foreground of one, and started is when each last started a
	// program that still runs.
	ownTerminal map[int]bool
	started     map[int]time.Time
	// afterStarted, when set, runs once started was read.
	afterStarted func()
	// untold is why it can't be read, if it can't.
	untold error
	// down is why every call fails, if they do, and hang has every call last
	// until its caller gives up.
	down error
	hang bool
	// madeUp has the terminals be those of madeUp in place of Herdr.
	madeUp  bool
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
	// afterGet, when set, runs once a terminal was read.
	afterGet func(address string)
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

func newFakeHC(t testing.TB, terms ...term) *fakeHC {
	t.Helper()
	dir := t.TempDir()
	f := &fakeHC{
		t: t, terms: map[string]*term{}, dir: dir, store: store.Open(dir), running: map[int]bool{}, ownTerminal: map[int]bool{}, started: map[int]time.Time{},
		screens: map[string]string{}, fail: map[string]bool{}, unreadable: map[string]string{},
	}
	for i := range terms {
		one := terms[i]
		one.Labels = map[string]string{}
		f.terms[one.Address] = &one
		if one.made != "" {
			f.report(one.Address, one.made)
		}
	}
	return f
}

// report has the agent at address report raw.
func (f *fakeHC) report(address, raw string) {
	f.t.Helper()
	f.reportAs(f.nameOf(address), "herdr", raw)
}

func (f *fakeHC) reportAs(name store.Agent, integration, raw string) {
	f.t.Helper()
	err := f.store.Update(name, func(r *store.Record, _ bool) error {
		_ = take(r, raw)
		r.Integration = integration
		return nil
	})
	if err != nil {
		f.t.Fatal(err)
	}
}

// record is what crook has of the agent at address.
func (f *fakeHC) record(address string) store.Record {
	f.t.Helper()
	r, _, err := f.store.Get(f.nameOf(address))
	if err != nil {
		f.t.Fatal(err)
	}
	return r
}

func (f *fakeHC) nameOf(address string) store.Agent {
	return store.Agent{Process: process.Process{Pid: f.terms[address].Pid(), Start: agentStart}}
}

func (f *fakeHC) Of(pid int) (process.Process, bool) {
	for _, t := range f.terms {
		if pid > 0 && t.Pid() == pid {
			return process.Process{Pid: pid, Start: agentStart}, true
		}
	}
	return process.Process{Pid: pid, Start: agentStart}, f.running[pid]
}

func (f *fakeHC) Runs(p process.Process) bool {
	now, ok := f.Of(p.Pid)
	return ok && now == p
}

func (f *fakeHC) OverShell(pid int) bool { return f.running[pid] && !f.ownTerminal[pid] }

func (f *fakeHC) StartedSince(pid int, t time.Time) (bool, error) {
	since := f.started[pid].After(t)
	if f.afterStarted != nil {
		f.afterStarted()
	}
	return since, f.untold
}

// Stream sends no event.
func (f *fakeHC) Stream(ctx context.Context, _ func([]byte), _ ...string) error {
	<-ctx.Done()
	return ctx.Err()
}

func (f *fakeHC) Run(ctx context.Context, args ...string) ([]byte, error) {
	time.Sleep(f.delay)
	f.calls = append(f.calls, append([]string(nil), args...))
	if f.hang {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if f.down != nil {
		return nil, f.down
	}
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
		out, err := json.Marshal(t.Terminal)
		if f.afterGet != nil {
			f.afterGet(t.Address)
		}
		return out, err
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
			if old := k == "crook" || k == "crook.hidden" || k == "crook.refused"; k != "crook.changed" && (!old || v != "") {
				f.t.Errorf("wrote the label %q", kv)
			}
			if v == "" {
				delete(t.Labels, k)
			} else {
				t.Labels[k] = v
			}
		}
		return json.Marshal(t.Terminal)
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
			for _, input := range args[4:] {
				f.screens[t.Address] = f.react(args[0], input)
			}
		}
		return []byte(`{"started":null,"status":null,"turn":0}`), nil
	case "kill":
		f.fail[args[3]] = f.failAfterKill
		t.Status = nil
		if f.slowKill == 0 {
			t.Foreground = nil
		}
		return json.Marshal(t.Terminal)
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
// and rm, but not the label that says a record changed.
func (f *fakeHC) writes() [][]string {
	var out [][]string
	for _, c := range f.calls {
		if slices.Contains([]string{"label", "send", "keys", "kill", "rm"}, c[0]) && !strings.HasPrefix(c[len(c)-1], "crook.changed=") {
			out = append(out, c)
		}
	}
	return out
}

// inbox is an inbox over f in which SIGTERM ends the agent whose pid it gets.
func (f *fakeHC) inbox() *Inbox {
	var host integration.Integration = integration.NewHerdr(f)
	if f.madeUp {
		host = madeUp{host, f.t}
	}
	in := New(f.store, []integration.Integration{host})
	in.Processes = f
	in.terminate = func(pid int) error {
		f.terminated = append(f.terminated, pid)
		if !f.stuck {
			delete(f.running, pid)
		}
		for _, t := range f.terms {
			if t.Pid() == pid && !f.stuck {
				f.exit(t)
			}
		}
		return nil
	}
	return in
}

// madeUp is an integration that can do only one thing for an agent: give it a
// text.
type madeUp struct {
	integration.Integration
	t testing.TB
}

func (madeUp) Name() string  { return "made-up" }
func (madeUp) Title() string { return "Made Up" }

func (madeUp) seen(a integration.Agent) integration.Agent {
	a.Can, a.Former = integration.SendText, nil
	return a
}

func (m madeUp) Agents(ctx context.Context) ([]integration.Agent, []integration.Unread, error) {
	agents, unread, err := m.Integration.Agents(ctx)
	for i := range agents {
		agents[i] = m.seen(agents[i])
	}
	return agents, unread, err
}

func (m madeUp) At(ctx context.Context, a integration.Agent) (integration.Agent, bool, error) {
	a, ok, err := m.Integration.At(ctx, a)
	return m.seen(a), ok, err
}

func (m madeUp) Find(ctx context.Context, pid int) (integration.Agent, bool, error) {
	a, ok, err := m.Integration.Find(ctx, pid)
	return m.seen(a), ok, err
}

func (m madeUp) Screen(context.Context, integration.Agent) (string, error) {
	m.t.Error("read a screen it can't")
	return "", nil
}

func (m madeUp) Keys(context.Context, integration.Agent, ...string) error {
	m.t.Error("pressed a key it can't")
	return nil
}

func (m madeUp) Close(context.Context, integration.Agent) error {
	m.t.Error("closed a place it can't")
	return nil
}

// onEach runs test for agents in Herdr, and for ones in madeUp.
func onEach(t *testing.T, test func(t *testing.T, madeUp bool)) {
	t.Run("Herdr", func(t *testing.T) { test(t, false) })
	t.Run("made up", func(t *testing.T) { test(t, true) })
}

// exit ends the agent in t, which leaves the shell that started it.
func (f *fakeHC) exit(t *term) {
	t.Foreground = &herdr.Foreground{Pid: t.Program}
	if !f.staleStatus {
		t.Status = nil
	}
}

// inShell is t with its agent started from a shell.
func inShell(t term) term {
	t.Program = shellPid
	return t
}

// shellPid is the pid of the shell inShell gives a terminal.
const shellPid = 50

// agentPid is the pid of the agent at t1, and agentStart when every process
// started.
const (
	agentPid   = 100
	agentStart = "5000"
)

// pidAt is the pid of the agent that inTerm puts at address.
func pidAt(address string) int {
	if address == "t1" {
		return agentPid
	}
	h := fnv.New32a()
	h.Write([]byte(address))
	return 1000 + int(h.Sum32()%30000)
}

// nameAt is the name of the agent that inTerm puts at address.
func nameAt(address string) string { return strconv.Itoa(pidAt(address)) + "-" + agentStart }

// inTerm is a terminal with an agent that made the report made, or none.
func inTerm(address, state string, turn uint64, made string) term {
	return term{herdr.Terminal{
		Address:    address,
		Title:      "title " + address,
		Turn:       turn,
		Status:     &herdr.Status{App: "claude-code", State: state},
		Foreground: &herdr.Foreground{Pid: pidAt(address)},
	}, made}
}

// listed is what in lists, all of which it could read.
func listed(t *testing.T, in *Inbox) []Item {
	t.Helper()
	l, err := in.Items(context.Background())
	if err != nil || len(l.Unread) != 0 || len(l.Unreadable) != 0 {
		t.Fatalf("Items: %v, %+v", err, l)
	}
	return l.Items
}

func items(t *testing.T, f *fakeHC) []Item {
	t.Helper()
	return listed(t, f.inbox())
}

// withFacts lists the cards of in as `ls --json` does, with their facts.
func withFacts(t *testing.T, in *Inbox) []Item {
	t.Helper()
	its := listed(t, in)
	return WithReadings(its, in.Read(t.Context(), Subjects(its)))
}

func ids(its []Item) []string {
	out := make([]string, len(its))
	for i, it := range its {
		out[i] = it.ID
	}
	return out
}

func reportJSON(t *testing.T, l Report) string {
	t.Helper()
	if l.Time == 0 {
		l.Time = reportTime
	}
	b, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// reportTime is the time reportJSON gives a report that has none.
const reportTime = 1766246400000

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
