package writer

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/integration"
	"github.com/dbaggott/crook/core/process"
	"github.com/dbaggott/crook/core/store"
)

const (
	examples = "../../protocol/examples/closing-line"
	// group is the process that names the agent in these tests.
	group = 4242
	// written is when, as the fixtures' reports say.
	written = 1766246400000
	sha     = "0123456789abcdef0123456789abcdef01234567"
)

// fakeHC is a Herdr with two terminals of its own, t2 and t3, and another
// machine's m/t3. The agent runs in t3, and m/t3 has the same pid there. It is
// the table of the processes too: the agent's runs.
type fakeHC struct {
	// store holds the agent's record, which had made had reports.
	store *store.Store
	had   uint64
	// foreground is t3's foreground as JSON.
	foreground string
	// addresses are the terminals ls lists.
	addresses []string
	// late is how many times ls runs before foreground is known, and lists
	// how many times it has run.
	late, lists int
	settle      time.Duration
	// limited, env and args are Env's Limited, and what its Getenv and Args give.
	limited bool
	// unhosted is Env's Hosted, the other way.
	unhosted bool
	env      map[string]string
	args     []string
	// children is Env's Children for the harness.
	children []int
	// detached is Env's Detached for the agent.
	detached bool
	// fail is the hc command that fails.
	fail string
	// hang is the hc command that runs until it is stopped.
	hang string
	// labelled holds each label call's terminal and label.
	labelled []string
	// started holds the arguments of each crook that a hook started.
	started [][]string
}

// agent is the agent's name.
var agent = store.Agent{Process: process.Process{Pid: group, Start: "5000"}}

// newHC is a fakeHC whose agent's last report is last, if any.
func newHC(t *testing.T, last string) *fakeHC {
	t.Helper()
	f := &fakeHC{store: store.Open(t.TempDir()), foreground: `{"pid":4242}`, addresses: []string{"t2", "t3", "m/t3"}}
	if last != "" {
		f.set(t, func(r *store.Record) {
			r.Report, r.Integration, r.Turn = last, "herdr", store.Stopped
			if made, err := inbox.ParseReport(last); err == nil && !made.Ended {
				r.Turn = store.Running
			}
		})
	}
	return f
}

// set changes the agent's record.
func (f *fakeHC) set(t *testing.T, change func(r *store.Record)) {
	t.Helper()
	if err := f.store.Update(agent, func(r *store.Record, _ bool) error { change(r); return nil }); err != nil {
		t.Fatal(err)
	}
}

func (f *fakeHC) record(t *testing.T) store.Record {
	t.Helper()
	r, _, err := f.store.Get(agent)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func (f *fakeHC) Of(pid int) (process.Process, bool) { return agent.Process, pid == group }

func (f *fakeHC) Runs(p process.Process) bool { return p == agent.Process }

func (f *fakeHC) OverShell(int) bool { return false }

func (f *fakeHC) StartedSince(int, time.Time) (bool, error) { return false, nil }

func (f *fakeHC) Stream(context.Context, func([]byte), ...string) error { return nil }

func (f *fakeHC) Run(ctx context.Context, args ...string) ([]byte, error) {
	if args[0] == f.hang {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if args[0] == f.fail {
		return nil, errors.New("hc failed")
	}
	switch args[0] {
	case "ls":
		f.lists++
		var terminals []map[string]string
		for _, a := range f.addresses {
			terminals = append(terminals, map[string]string{"address": a})
		}
		return json.Marshal(map[string]any{"machines": []map[string]string{{"name": "m"}}, "terminals": terminals})
	case "get":
		t := map[string]any{"address": args[3], "turn": 6, "foreground": json.RawMessage(`{"pid":1}`)}
		switch args[3] {
		case "t3":
			t["foreground"] = json.RawMessage(f.foreground)
			if f.lists <= f.late {
				t["foreground"] = nil
			}
		case "m/t3":
			t["foreground"] = json.RawMessage(`{"pid":4242}`)
		}
		return json.Marshal(t)
	case "label":
		f.labelled = append(f.labelled, args[3]+" "+args[4])
		return nil, nil
	}
	return nil, fmt.Errorf("unexpected hc %v", args)
}

// run runs one hook of harness and returns what it printed for the harness.
func (f *fakeHC) run(t *testing.T, harness, input string) string {
	t.Helper()
	return f.runIn(t, group, harness, input)
}

func (f *fakeHC) runIn(t *testing.T, group int, harness, input string) string {
	t.Helper()
	var out bytes.Buffer
	in := inbox.New(f.store, []integration.Integration{integration.NewHerdr(f)})
	in.Processes = f
	Main(context.Background(), Env{
		In: strings.NewReader(input), Out: &out, Err: io.Discard,
		Inbox: in, Agent: func(int) int { return group }, Detached: func(int) bool { return f.detached }, Settle: f.settle, Hosted: !f.unhosted, Limited: f.limited, Getenv: func(k string) string { return f.env[k] }, Args: func(int) []string { return f.args }, Children: func(int) []int { return f.children }, Now: func() time.Time { return time.UnixMilli(written) },
		Lives:  func(int) func() bool { return func() bool { return true } },
		Detach: func(args ...string) error { f.started = append(f.started, args); return nil },
	}, []string{harness, "1"})
	return out.String()
}

// written is the one report made, held to the schema.
func (f *fakeHC) written(t *testing.T) inbox.Report {
	t.Helper()
	r := f.record(t)
	if r.Reports != f.had+1 {
		t.Fatalf("made %d reports, want one", r.Reports-f.had)
	}
	v, err := jsonschema.UnmarshalJSON(strings.NewReader(r.Report))
	if err != nil {
		t.Fatal(err)
	}
	if err := reportSchema(t).Validate(v); err != nil {
		t.Errorf("schema: %v\n%s", err, r.Report)
	}
	made, err := inbox.ParseReport(r.Report)
	if err != nil {
		t.Fatal(err)
	}
	return made
}

func (f *fakeHC) wantNothing(t *testing.T) {
	t.Helper()
	if r := f.record(t); r.Reports != f.had || len(f.labelled) != 0 {
		t.Errorf("reported %s and labelled %q, want nothing", r.Report, f.labelled)
	}
}

// wantTurn holds that no report was made, and what became of the turn kept.
func (f *fakeHC) wantTurn(t *testing.T, turn store.Turn, message string) {
	t.Helper()
	if r := f.record(t); r.Reports != f.had || r.Turn != turn || r.Message != message {
		t.Errorf("kept %+v, want no new report and the turn %s, %q", r, turn, message)
	}
}

func reportSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	s, err := jsonschema.NewCompiler().Compile("../../protocol/report.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func parsed(t *testing.T, path string) inbox.Report {
	t.Helper()
	l, err := inbox.ParseReport(read(t, path))
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return l
}

// wantReport compares two reports but for the harness, the session and the
// title, which TestAReportNamesItsHarnessAndSession and TestTheTitle hold.
func wantReport(t *testing.T, got, want inbox.Report) {
	t.Helper()
	got.Harness, got.Session, got.Title = "", nil, ""
	if !reflect.DeepEqual(got, want) {
		t.Errorf("wrote\n%+v\nwant\n%+v", got, want)
	}
}

func asJSON(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// with is input, a JSON object, with fields set, or taken out where nil.
func with(t *testing.T, input string, fields map[string]any) string {
	t.Helper()
	var o map[string]any
	if err := json.Unmarshal([]byte(input), &o); err != nil {
		t.Fatal(err)
	}
	for k, v := range fields {
		if v == nil {
			delete(o, k)
		} else {
			o[k] = v
		}
	}
	return asJSON(t, o)
}

func at(turn int, ended bool) string {
	return fmt.Sprintf(`{"version":8,"writer":"w","time":1766246400000,"turn":%d,"ended":%t,"asks":[]}`, turn, ended)
}

// driver sends one harness's events as the harness does.
type driver struct {
	name string
	// start and session are a turn's start and a session's, and end a turn's
	// end on a final message.
	start   string
	session func(source string) string
	end     func(t *testing.T, message string) string
	// dispatched is input as a subagent's hook has it, or nil where none runs.
	dispatched func(t *testing.T, input string) string
	// told is what a session start prints, unless it has no sources.
	told    string
	sources bool
}

func drivers(t *testing.T) []driver {
	subagent := func(t *testing.T, input string) string {
		return with(t, input, map[string]any{"agent_id": "a1", "agent_type": "general-purpose"})
	}
	codexSession := read(t, "testdata/codex-session-start.json")
	return []driver{
		{
			name:  "claude",
			start: `{"hook_event_name":"UserPromptSubmit","session_id":"s1","prompt":"go on"}`,
			session: func(source string) string {
				return `{"hook_event_name":"SessionStart","session_id":"s1","source":"` + source + `"}`
			},
			end: func(t *testing.T, message string) string {
				return with(t, `{"hook_event_name":"Stop","session_id":"s1","stop_hook_active":false}`, map[string]any{"last_assistant_message": message})
			},
			dispatched: subagent, told: instruction, sources: true,
		},
		{
			name:  "codex",
			start: read(t, "testdata/codex-prompt.json"),
			session: func(source string) string {
				return with(t, codexSession, map[string]any{"source": source})
			},
			end: func(t *testing.T, message string) string {
				return with(t, read(t, "testdata/codex-stop.json"), map[string]any{"last_assistant_message": message})
			},
			dispatched: subagent, sources: true,
			told: asJSON(t, map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": "SessionStart", "additionalContext": instruction}}),
		},
		{
			name:  "agy",
			start: invocation(0),
			session: func(string) string {
				return `{"hookEventName":"SessionStart","conversationId":"c1","rootConversationId":"c1"}`
			},
			end: func(t *testing.T, message string) string { return agyStop(t, agyResponse(t, message)) },
			dispatched: func(t *testing.T, input string) string {
				return with(t, input, map[string]any{"conversationId": "c2"})
			},
			told: asJSON(t, map[string]any{"injectSteps": []any{map[string]any{"systemMessage": map[string]any{"systemMessage": instruction}}}}),
		},
		{
			name:  "opencode",
			start: `{"moment":"turn-start"}`,
			session: func(source string) string {
				if source == "startup" || source == "clear" {
					return `{"moment":"session-start","instruct":true}`
				}
				return `{"instruct":true}`
			},
			end: func(t *testing.T, message string) string {
				return asJSON(t, map[string]any{"moment": "turn-end", "message": message})
			},
			told: instruction, sources: true,
		},
	}
}

// invocation is Antigravity's input before model call n of a turn.
func invocation(n int) string {
	return fmt.Sprintf(`{"hookEventName":"PreInvocation","conversationId":"c1","rootConversationId":"c1","invocationNum":%d,"initialNumSteps":4}`, n)
}

// agyStop is Antigravity's input at the end of a turn whose transcript ends on
// the step last.
func agyStop(t *testing.T, last string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "transcript.jsonl")
	if err := os.WriteFile(path, []byte(read(t, "testdata/agy-transcript.jsonl")+last+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return asJSON(t, map[string]any{
		"hookEventName": "Stop", "conversationId": "c1", "rootConversationId": "c1", "transcriptPath": path,
		"terminationReason": "NO_TOOL_CALL", "executionNum": 0, "fullyIdle": true,
	})
}

func agyResponse(t *testing.T, content string) string {
	return asJSON(t, map[string]any{"step_index": 6, "source": "MODEL", "type": "PLANNER_RESPONSE", "status": "DONE", "content": content})
}

func eachHarness(t *testing.T, test func(t *testing.T, d driver)) {
	for _, d := range drivers(t) {
		t.Run(d.name, func(t *testing.T) { test(t, d) })
	}
}

func TestEveryHarnessHasADriver(t *testing.T) {
	var names, driven []string
	for _, h := range Harnesses {
		names = append(names, h.Name)
	}
	for _, d := range drivers(t) {
		driven = append(driven, d.name)
	}
	if !slices.Equal(names, driven) {
		t.Errorf("harnesses %v, tested %v", names, driven)
	}
}

func TestATurnsStartIsTheNextTurnWithNoAsks(t *testing.T) {
	merge := parsed(t, filepath.Join(examples, "merge.json"))
	merge.Turn = 5
	eachHarness(t, func(t *testing.T, d driver) {
		for last, turn := range map[string]uint64{
			asJSON(t, merge): 6,
			// A turn started and never ended is passed over.
			at(6, false): 7,
			"":           1,
		} {
			f := newHC(t, last)
			if out := f.run(t, d.name, d.start); out != "" {
				t.Errorf("printed %q", out)
			}
			wantReport(t, f.written(t), inbox.Report{Version: 8, Writer: "crook", Time: written, Turn: turn, Asks: []inbox.ReportAsk{}})
		}
	})
}

func TestATurnsEndHasItsMessagesAsks(t *testing.T) {
	eachHarness(t, func(t *testing.T, d driver) {
		f := newHC(t, at(5, false))
		if out := f.run(t, d.name, d.end(t, "Ran it.\n**Your move:** answer whether to continue?")); out != "" {
			t.Errorf("printed %q", out)
		}
		wantReport(t, f.written(t), inbox.Report{Version: 8, Writer: "crook", Time: written, Turn: 5, Ended: true,
			Asks: []inbox.ReportAsk{{Kind: "question", Text: "answer whether to continue?"}}})
	})
}

func TestATurnsEndWithNoFinalMessage(t *testing.T) {
	eachHarness(t, func(t *testing.T, d driver) {
		for _, message := range []any{"", nil} {
			f := newHC(t, at(5, false))
			input := d.end(t, "")
			if message == nil && d.name != "agy" {
				input = with(t, input, map[string]any{"last_assistant_message": nil})
			}
			f.run(t, d.name, goneOn(t, input))
			f.wantTurn(t, store.Stopped, "")
		}
	})
	f := newHC(t, "")
	f.run(t, "codex", `{"hook_event_name":"Stop","last_assistant_message":null}`)
	f.wantTurn(t, store.Stopped, "")
}

func TestASessionsStart(t *testing.T) {
	eachHarness(t, func(t *testing.T, d driver) {
		for _, source := range []string{"startup", "clear", "resume", "compact", "fork"} {
			f := newHC(t, at(5, false))
			out := f.run(t, d.name, d.session(source))
			if !sameOutput(out, d.told) {
				t.Errorf("%s printed %q, want %q", source, out, d.told)
			}
			if !d.sources || source != "startup" && source != "clear" {
				f.wantNothing(t)
				continue
			}
			wantReport(t, f.written(t), inbox.Report{Version: 8, Writer: "crook", Time: written, Turn: 6, Ended: true, Asks: []inbox.ReportAsk{}})
		}
	})
}

// sameOutput reports whether a hook printed want, as JSON where it is JSON.
func sameOutput(out, want string) bool {
	var got, wanted any
	if json.Unmarshal([]byte(want), &wanted) != nil {
		return out == want
	}
	return json.Unmarshal([]byte(out), &got) == nil && reflect.DeepEqual(got, wanted)
}

// The instruction does not wait on Herdr: a session outside it gets it too.
func TestTheInstructionIsGivenWhereNoReportIsMade(t *testing.T) {
	eachHarness(t, func(t *testing.T, d driver) {
		f := newHC(t, "")
		f.fail = "ls"
		if out := f.run(t, d.name, d.session("startup")); out == "" {
			t.Error("printed nothing")
		}
	})
}

// The instruction's own examples are closing lines the parser reads as it
// says.
func TestTheInstructionsDoneLineIsADoneAsk(t *testing.T) {
	const done = "**Done:** nothing is running. I explained why the build fails; is there more to discuss or do?"
	if !strings.Contains(instruction, done) {
		t.Fatalf("the instruction does not give %q", done)
	}
	if asks, ok := closingAsks(done); !ok || len(asks) != 1 || asks[0].Kind != inbox.KindDone {
		t.Errorf("%q gives %+v", done, asks)
	}
}

func TestASubagentsHooksDoNothing(t *testing.T) {
	eachHarness(t, func(t *testing.T, d driver) {
		if d.dispatched == nil {
			t.Skip("crook's own plugin runs no hook for a subagent")
		}
		for _, input := range []string{d.start, d.session("startup"), d.end(t, "**Your move:** merge.")} {
			f := newHC(t, at(5, false))
			if out := f.run(t, d.name, d.dispatched(t, input)); out != "" {
				t.Errorf("printed %q", out)
			}
			f.wantNothing(t)
		}
	})
}

func TestInputThatCannotBeReadDoesNothing(t *testing.T) {
	eachHarness(t, func(t *testing.T, d driver) {
		for _, input := range []string{"", "{", "[]", "null", "5", `{"hook_event_name":5,"hookEventName":5}`, "{}", `{"hook_event_name":"Other","hookEventName":"Other"}`} {
			f := newHC(t, "")
			if out := f.run(t, d.name, input); out != "" {
				t.Errorf("%s: printed %q", input, out)
			}
			f.wantNothing(t)
		}
	})
	f := newHC(t, "")
	f.run(t, "nope", `{"hook_event_name":"Stop"}`)
	f.wantNothing(t)
}

// A panic would exit 2, with which a harness refuses the prompt or keeps the
// turn going.
func TestAPanicDoesNotLeaveTheHook(t *testing.T) {
	Main(context.Background(), Env{In: strings.NewReader(`{"hook_event_name":"UserPromptSubmit"}`), Out: io.Discard, Err: io.Discard}, []string{"claude", "1"})
}

// The record is joined to Herdr's agent by its process once Herdr answers.
func TestAFailingHerdrCostsNoReport(t *testing.T) {
	eachHarness(t, func(t *testing.T, d driver) {
		for _, fail := range []string{"ls", "get"} {
			for _, input := range []string{d.start, d.end(t, "**Your move:** merge.")} {
				f := newHC(t, "")
				f.fail = fail
				if out := f.run(t, d.name, input); out != "" {
					t.Errorf("printed %q", out)
				}
				f.written(t)
			}
		}
	})
}

func TestAnAgentReportsInHerdrAndOutsideIt(t *testing.T) {
	eachHarness(t, func(t *testing.T, d driver) {
		inputs := []string{d.start, d.end(t, "**Your move:** merge.")}
		if d.sources {
			inputs = append(inputs, d.session("startup"))
		}
		for _, input := range inputs {
			f := newHC(t, "")
			f.run(t, d.name, input)
			f.written(t)
			if len(f.labelled) != 1 || !strings.HasPrefix(f.labelled[0], "t3 crook.changed=") {
				t.Errorf("labelled %q, want t3 told of the change alone", f.labelled)
			}
			for _, foreground := range []string{`{"pid":31337}`, `null`, `{"pid":0}`, `{"pid":1.5}`, `{"pid":"7"}`, `{"pid":2147483648}`} {
				f := newHC(t, "")
				f.foreground = foreground
				f.run(t, d.name, input)
				f.written(t)
				if r := f.record(t); r.Integration != "" || len(f.labelled) != 0 {
					t.Errorf("with foreground %s: in %q, labelled %q", foreground, r.Integration, f.labelled)
				}
			}
			// Outside Herdr.
			f = newHC(t, "")
			f.addresses = nil
			f.run(t, d.name, input)
			f.written(t)
			// A group that is no pid matches no terminal, even one that
			// reports it.
			for _, group := range []int{0, -7} {
				f = newHC(t, "")
				f.foreground = fmt.Sprintf(`{"pid":%d}`, group)
				f.runIn(t, group, d.name, input)
				f.wantNothing(t)
			}
		}
	})
}

// Herdr can learn what a terminal runs after the harness's first hook.
func TestASessionsStartWaitsForHerdrToKnowItsTerminal(t *testing.T) {
	d := drivers(t)[0]
	f := newHC(t, "")
	f.late, f.settle = 2, 10*time.Second
	f.run(t, "claude", d.session("startup"))
	if l := f.written(t); l.Turn != 1 || !l.Ended {
		t.Errorf("wrote %+v", l)
	}
	// It gives up, and no other hook waits.
	f = newHC(t, "")
	f.late, f.settle = 1<<30, 60*time.Millisecond
	f.run(t, "claude", d.session("startup"))
	f.written(t)
	f = newHC(t, "")
	f.late, f.settle = 1<<30, time.Hour
	f.run(t, "claude", d.start)
	f.written(t)
	if f.lists != 1 {
		t.Errorf("a turn's start looked %d times", f.lists)
	}
}

// OpenCode's plugin reports a session its window opens on, or moves to, which
// may have had turns.
func TestOpenCodesFirstReportCanBeOfAnyMoment(t *testing.T) {
	for _, input := range []string{`{"moment":"turn-start"}`, `{"moment":"turn-end","message":"**Done:** ran it."}`} {
		f := newHC(t, "")
		f.late, f.settle = 2, 10*time.Second
		f.run(t, "opencode", input)
		if l := f.written(t); l.Turn != 1 {
			t.Errorf("%s wrote %+v", input, l)
		}
	}
}

func TestAnOpenCodeTurnThatNamesNoActionTakesAnotherSessionsAsksAway(t *testing.T) {
	f := newHC(t, at(5, true))
	f.run(t, "opencode", `{"moment":"turn-end","message":"**Your move:**"}`)
	if l := f.written(t); l.Turn != 6 || l.Ended || len(l.Asks) != 0 {
		t.Errorf("wrote %+v, want turn 6 started", l)
	}
}

func TestOnlyAHarnessInAnIntegrationWaits(t *testing.T) {
	if Settle(false) != 0 || Settle(true) <= 0 {
		t.Error("want a wait only in an integration")
	}
}

// What an agent in Herdr says is not lost while Herdr can't be read.
func TestAnAgentKnownToBeInHerdrReportsWhileThatFails(t *testing.T) {
	eachHarness(t, func(t *testing.T, d driver) {
		f := newHC(t, at(5, false))
		f.fail = "ls"
		f.run(t, d.name, d.end(t, "**Your move:** merge."))
		if r := f.written(t); r.Turn != 5 || !r.Ended {
			t.Errorf("reported %+v, want turn 5 ended", r)
		}
	})
}

// A label that can't be written costs only the news that the record changed.
func TestAReportOutlivesAFailedLabel(t *testing.T) {
	f := newHC(t, "")
	f.fail = "label"
	f.run(t, "claude", drivers(t)[0].start)
	f.written(t)
}

func TestAReportNamesItsHarnessAndSession(t *testing.T) {
	want := map[string]struct {
		harness string
		session *store.Session
	}{
		"claude":   {"claude-code", &store.Session{ID: "s1", Folder: "/src/api", Transcript: "/t/s1.jsonl"}},
		"codex":    {"codex", &store.Session{ID: "s1", Folder: "/src/api", Transcript: "/t/s1.jsonl"}},
		"agy":      {"antigravity", &store.Session{ID: "c1", Folder: "/src/api", Transcript: "/t/s1.jsonl"}},
		"opencode": {"opencode", &store.Session{ID: "s1", Folder: "/src/api"}},
	}
	eachHarness(t, func(t *testing.T, d driver) {
		f := newHC(t, "")
		f.run(t, d.name, with(t, d.start, map[string]any{
			"session_id": "s1", "cwd": "/src/api", "transcript_path": "/t/s1.jsonl", "transcriptPath": "/t/s1.jsonl",
			"session": map[string]string{"id": "s1", "folder": "/src/api"},
		}))
		if r := f.written(t); r.Harness != want[d.name].harness || !reflect.DeepEqual(r.Session, want[d.name].session) {
			t.Errorf("reported %q and %+v, want %+v", r.Harness, r.Session, want[d.name])
		}
	})
}

func TestAgentProcess(t *testing.T) {
	// Each script starts two sessions as an editor or a wrapper does, in its own
	// process group, and prints its pid and theirs.
	const script = "sleep 60 & a=$!; sleep 60 & echo pids $$ $a $!; wait"
	started := func(cmd *exec.Cmd) (leader, one, two int) {
		t.Helper()
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if leader > 0 {
				syscall.Kill(-leader, syscall.SIGKILL)
			}
			cmd.Process.Kill()
			cmd.Wait()
		})
		// A terminal can echo something before the line.
		line, _ := bufio.NewReader(out).ReadString('\n')
		_, pids, _ := strings.Cut(line, "pids ")
		if _, err := fmt.Sscan(pids, &leader, &one, &two); err != nil {
			t.Fatalf("%q: %v", line, err)
		}
		return leader, one, two
	}

	alone := exec.Command("sh", "-c", script)
	alone.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if _, one, two := started(alone); AgentProcess(one) != one || AgentProcess(two) != two {
		t.Errorf("in no terminal, %d and %d are named by %d and %d, want each by itself", one, two, AgentProcess(one), AgentProcess(two))
	}

	args := []string{"-q", "/dev/null", "sh", "-c", script}
	if runtime.GOOS == "linux" {
		args = []string{"-q", "-c", script, "/dev/null"}
	}
	if leader, one, _ := started(exec.Command("script", args...)); AgentProcess(one) != leader || AgentProcess(leader) != leader {
		t.Errorf("in a terminal, %d is named by %d, want the leader of its group, %d", one, AgentProcess(one), leader)
	}

	ended := exec.Command("true")
	if err := ended.Run(); err != nil {
		t.Fatal(err)
	}
	for _, pid := range []int{ended.Process.Pid, 0, -1} {
		if got := AgentProcess(pid); got != 0 {
			t.Errorf("%d is named by %d, want none", pid, got)
		}
	}
}

func TestATurnsEndIsTheTurnItsReportStartedOrElseTheNext(t *testing.T) {
	end := drivers(t)[0].end(t, "**Your move:** merge.")
	for _, c := range []struct {
		last string
		turn uint64
	}{
		{at(4, false), 4},
		{at(5, true), 6},
		{"", 1},
		// A report that is not valid starts the count again.
		{`{"version":8,"writer":"w","time":1766246400000,"turn":7,"asks":[]}`, 1},
		{`{`, 1}, {`5`, 1}, {`[]`, 1}, {`"x"`, 1},
		{strings.Replace(at(2, true), `"turn":2`, `"turn":2.5`, 1), 1},
		{`{"version":1,"writer":"w","turn":4,"ended":true,"asks":[]}`, 1},
		{`{"version":3,"writer":"w","pid":4242,"turn":4,"ended":true,"asks":[]}`, 1},
		{strings.Replace(at(4, true), `"w"`, `""`, 1), 1},
		{strings.Replace(at(4, true), `,"asks":[]`, ``, 1), 1},
		{at(inbox.MaxTurn, true), 1},
		// The schema reads these as the integer 3.
		{strings.Replace(at(3, true), `"turn":3`, `"turn":3.0`, 1), 4},
		{strings.Replace(at(3, true), `"turn":3`, `"turn":3e0`, 1), 4},
	} {
		f := newHC(t, c.last)
		f.run(t, "claude", end)
		if l := f.written(t); l.Turn != c.turn || !l.Ended || len(l.Asks) != 1 {
			t.Errorf("after %s wrote %+v, want turn %d ended with one ask", c.last, l, c.turn)
		}
	}
}

func TestTheUsageLimitEndsTheTurnWithALimitedAsk(t *testing.T) {
	failure := func(kind, message string) string {
		return asJSON(t, map[string]string{"hook_event_name": "StopFailure", "session_id": "s1", "error": kind, "last_assistant_message": message})
	}
	limit := failure("rate_limit", "You've hit your limit · resets 3pm (America/Los_Angeles)\n")
	want := parsed(t, "testdata/limited.json")
	for last, turn := range map[string]uint64{"": 1, at(4, false): 4, at(4, true): 5} {
		f := newHC(t, last)
		f.run(t, "claude", limit)
		want.Turn = turn
		wantReport(t, f.written(t), want)
	}
	f := newHC(t, "")
	f.run(t, "claude", failure("rate_limit", " "))
	if l := f.written(t); l.Asks[0].Text != "The account reached its usage limit." {
		t.Errorf("wrote %+v", l)
	}
	f = newHC(t, "")
	f.run(t, "claude", failure("server_error", "API Error: 500"))
	f.wantTurn(t, store.Failed, "API Error: 500")
}

func TestOnlyATurnsFirstModelCallStartsItOnAntigravity(t *testing.T) {
	for _, input := range []string{invocation(1), with(t, invocation(0), map[string]any{"invocationNum": nil})} {
		f := newHC(t, "")
		f.run(t, "agy", input)
		f.wantNothing(t)
	}
}

func TestAnAntigravityTurnThatEndsOnNoFinalResponseLeavesTheReport(t *testing.T) {
	for _, last := range []string{
		`{"step_index":4,"source":"SYSTEM","type":"CHECKPOINT","content":"# Resuming from a compaction"}`,
		with(t, agyResponse(t, "Let me run the tests."), map[string]any{"tool_calls": []any{map[string]any{"name": "run_command"}}}),
		with(t, agyResponse(t, "Half a rep"), map[string]any{"status": "RUNNING"}),
		`{"step_index":6,"source":"MODEL","type":"PLANNER_RES`,
	} {
		f := newHC(t, at(4, false))
		f.run(t, "agy", agyStop(t, last))
		f.wantTurn(t, store.Stopped, "")
	}
	f := newHC(t, "")
	f.run(t, "agy", `{"hookEventName":"Stop","conversationId":"c","transcriptPath":"/nonexistent"}`)
	f.wantTurn(t, store.Stopped, "")
}

// ask runs the hook before an AskUserQuestion call, change having edited its
// input, for an agent whose last report is last.
func ask(t *testing.T, last string, change func(input map[string]any)) *fakeHC {
	t.Helper()
	var input map[string]any
	if err := json.Unmarshal([]byte(read(t, "testdata/prompt-hook.json")), &input); err != nil {
		t.Fatal(err)
	}
	if change != nil {
		change(input)
	}
	f := newHC(t, last)
	if out := f.run(t, "claude", asJSON(t, input)); out != "" {
		t.Errorf("printed %q", out)
	}
	return f
}

func questions(input map[string]any) []any {
	return input["tool_input"].(map[string]any)["questions"].([]any)
}

func TestThePromptIsWrittenBeforeItIsShown(t *testing.T) {
	want := parsed(t, "testdata/prompt-report.json")
	wantReport(t, ask(t, "", nil).written(t), want)

	one := ask(t, "", func(in map[string]any) {
		in["tool_input"].(map[string]any)["questions"] = questions(in)[:1]
		in["tool_use_id"] = "toolu_02"
	}).written(t)
	if one.Prompt.ID != "toolu_02" || len(one.Prompt.Questions) != 1 || one.Prompt.Questions[0].Text != "Which colour?" {
		t.Errorf("wrote %+v", one.Prompt)
	}

	ask(t, "", func(in map[string]any) {
		questions(in)[1].(map[string]any)["options"].([]any)[1].(map[string]any)["preview"] = "+-+-+"
	}).wantNothing(t)
}

func TestThePromptLeavesTheRestOfTheReport(t *testing.T) {
	want := parsed(t, "testdata/prompt-report.json")
	old := want
	old.Turn, old.Prompt = 4, &inbox.Prompt{ID: "toolu_00", Questions: want.Prompt.Questions[:1]}
	ended := parsed(t, filepath.Join(examples, "merge.json"))
	ended.Turn = 7
	for _, last := range []inbox.Report{old, ended} {
		wrote := ask(t, asJSON(t, last), nil).written(t)
		last.Writer, last.Prompt = "crook", want.Prompt
		wantReport(t, wrote, last)
	}
}

func TestThePromptOnAReportThatIsNotValidStartsATurn(t *testing.T) {
	want := parsed(t, "testdata/prompt-report.json")
	for last, turn := range map[string]uint64{`{`: 1, `{"version":1,"writer":"w","pid":4242,"turn":4,"ended":false,"asks":[]}`: 1} {
		want.Turn = turn
		wantReport(t, ask(t, last, nil).written(t), want)
	}
}

func TestAPromptEndsWithItsTurn(t *testing.T) {
	prompted := read(t, "testdata/prompt-report.json")
	d := drivers(t)[0]
	for input, turn := range map[string]uint64{d.end(t, "**Your move:** merge."): 1, d.start: 2} {
		f := newHC(t, prompted)
		f.run(t, "claude", input)
		if l := f.written(t); l.Turn != turn || l.Prompt != nil {
			t.Errorf("wrote %+v, want turn %d and no prompt", l, turn)
		}
	}
}

func TestAPromptThatCannotBeWrittenIsPassedOver(t *testing.T) {
	for name, change := range map[string]func(map[string]any){
		"no input":           func(in map[string]any) { delete(in, "tool_input") },
		"questions a string": func(in map[string]any) { in["tool_input"].(map[string]any)["questions"] = "x" },
		"no options":         func(in map[string]any) { questions(in)[0].(map[string]any)["options"] = nil },
		"no call id":         func(in map[string]any) { delete(in, "tool_use_id") },
		"a bad call id":      func(in map[string]any) { in["tool_use_id"] = "a:b" },
		"a subagent":         func(in map[string]any) { in["agent_id"] = "a1" },
		"another tool":       func(in map[string]any) { in["tool_name"] = "Bash" },
	} {
		t.Run(name, func(t *testing.T) { ask(t, "", change).wantNothing(t) })
	}
}

func TestWhichHarnessesHooksWriteThePrompt(t *testing.T) {
	for _, h := range Harnesses {
		tools := slices.ContainsFunc(h.Hooks, func(k Hook) bool { return k.Matcher != "" })
		if tools != (h.Name == "claude" || h.Name == "agy") {
			t.Errorf("%s has a tool's hook: %t", h.Name, tools)
		}
		f := newHC(t, "")
		f.run(t, h.Name, read(t, "testdata/prompt-hook.json"))
		if wrote := f.record(t).Reports > 0; wrote != (h.Name == "claude") {
			t.Errorf("%s writes the prompt of Claude Code's input: %t", h.Name, wrote)
		}
	}
}

// An agent whose question has a card of its own owes nothing at the turn's end.
func TestTheInstructionsLineForAnOpenDecisionMakesNoCard(t *testing.T) {
	const waiting = "**Done:** waiting for the answer to decision <id>."
	if !strings.Contains(instruction, waiting) {
		t.Fatalf("the instruction does not give %q", waiting)
	}
	if asks, ok := closingAsks(waiting); !ok || len(asks) != 0 {
		t.Errorf("%q gives %+v, %v", waiting, asks, ok)
	}
}

// agyAsk is Antigravity's input before a call of its question tool.
func agyAsk(t *testing.T, call map[string]any) string {
	return asJSON(t, map[string]any{
		"hookEventName": "PreToolUse", "conversationId": "c1", "rootConversationId": "c1", "cwd": "/src/api",
		"transcriptPath": "/t/c1.jsonl", "stepIdx": 5, "toolCall": call,
	})
}

func TestAntigravitysQuestionsAreTheReportsPrompt(t *testing.T) {
	// The arguments as Antigravity CLI 1.6.4 sent them.
	args := json.RawMessage(`{"questions":[
		{"is_multi_select":false,"options":["Red","Green","Blue"],"question":"Which colour do you prefer?"},
		{"is_multi_select":true,"options":["Cheese","Olives"],"question":"Which toppings do you want?"}]}`)
	ask := agyAsk(t, map[string]any{"id": "call_6766294379818330268", "name": "ask_question", "args": args})
	f := newHC(t, at(5, false))
	if out := f.run(t, "agy", ask); out != "" {
		t.Errorf("printed %q", out)
	}
	wantReport(t, f.written(t), inbox.Report{Version: 8, Writer: "crook", Time: written, Turn: 5, Asks: []inbox.ReportAsk{},
		Prompt: &inbox.Prompt{ID: "call_6766294379818330268", Questions: []inbox.PromptQuestion{
			{Text: "Which colour do you prefer?", Options: []inbox.Option{{Label: "Red"}, {Label: "Green"}, {Label: "Blue"}}},
			{Text: "Which toppings do you want?", Options: []inbox.Option{{Label: "Cheese"}, {Label: "Olives"}}, MultiSelect: true},
		}}})

	for name, input := range map[string]string{
		"another tool": agyAsk(t, map[string]any{"id": "call_1", "name": "run_command", "args": map[string]any{"CommandLine": "ls"}}),
		"a subagent's": with(t, ask, map[string]any{"rootConversationId": "c0"}),
	} {
		f := newHC(t, at(5, false))
		f.run(t, "agy", input)
		t.Run(name, f.wantNothing)
	}
}
