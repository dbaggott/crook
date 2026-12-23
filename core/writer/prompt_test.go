package writer

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/integration"
	"github.com/dbaggott/crook/core/store"
)

const (
	waits = `{"hook_event_name":"Notification","session_id":"s1","notification_type":"permission_prompt"}`
	batch = `{"hook_event_name":"PostToolBatch","session_id":"s1"}`
)

func permissionFor(command, subagent string) string {
	in := map[string]any{"hook_event_name": "PermissionRequest", "session_id": "s1", "tool_name": "Bash", "tool_input": map[string]any{"command": command}}
	if subagent != "" {
		in["agent_id"] = subagent
	}
	b, _ := json.Marshal(in)
	return string(b)
}

// prompting is the hook of a prompt, which listens.
type prompting struct {
	done chan struct{}
	out  bytes.Buffer
	stop context.CancelFunc
	*waiting
}

func (f *fakeHC) prompt(t *testing.T, input string) *prompting {
	t.Helper()
	had := len(f.recordOr(t).Waiting)
	own := *f
	in := inbox.New(own.store, []integration.Integration{integration.NewHerdr(&own)})
	in.Processes = &own
	ctx, stop := context.WithCancel(t.Context())
	p := &prompting{done: make(chan struct{}), stop: stop, waiting: &waiting{}}
	env := Env{
		In: strings.NewReader(input), Out: &p.out, Err: io.Discard, Inbox: in,
		Group: func(int) int { return group }, Detached: func(int) bool { return false },
		Getenv: func(k string) string { return own.env[k] }, Args: func(int) []string { return nil }, Now: time.Now,
		Lives: func(int) func() bool { return func() bool { return !p.dead.Load() } },
	}
	go func() {
		defer close(p.done)
		Main(ctx, env, []string{"claude", "1"})
	}()
	t.Cleanup(func() { stop(); <-p.done })
	for end := time.Now().Add(5 * time.Second); len(f.recordOr(t).Waiting) == had; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the prompt is not kept")
		}
	}
	return p
}

func (f *fakeHC) recordOr(t *testing.T) store.Record {
	t.Helper()
	records, err := f.store.All()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range records {
		return r
	}
	return store.Record{}
}

// printed is what the hook told its harness, once it ended.
func (p *prompting) printed(t *testing.T) string {
	t.Helper()
	select {
	case <-p.done:
	case <-time.After(20 * time.Second):
		t.Fatal("the hook goes on")
	}
	return p.out.String()
}

func (f *fakeHC) press(t *testing.T, c inbox.Item, label, text string) inbox.ActResult {
	t.Helper()
	in := inbox.New(f.store, []integration.Integration{integration.NewHerdr(f)})
	in.Processes = f
	for _, a := range c.Asks[0].Actions {
		if a.Label == label {
			return in.Act(t.Context(), inbox.Press{ItemID: c.ID, Ask: c.Asks[0].Key, ActionID: a.ID, Text: text})
		}
	}
	t.Fatalf("no %s on %+v", label, c)
	return inbox.ActResult{}
}

func TestAPermissionIsAnsweredFromItsCard(t *testing.T) {
	start, _, _ := claude(t)
	for label, c := range map[string]struct{ text, want string }{
		"Allow":            {"", `{"behavior":"allow"}`},
		"Deny":             {"", `{"behavior":"deny","message":"The operator denied this through crook."}`},
		"Deny and say why": {"not that one", `{"behavior":"deny","message":"The operator denied this through crook. not that one"}`},
	} {
		t.Run(label, func(t *testing.T) {
			f := newPlain(t)
			f.run(t, "claude", start)
			p := f.prompt(t, permissionFor("rm x", ""))
			// One answered at once alerts no one.
			f.wantNoCard(t)
			f.run(t, "claude", waits)
			card := f.wantCard(t, inbox.KindBlocked, "Bash: rm x")
			if res := f.press(t, card, label, c.text); res.Result != inbox.ResultOK {
				t.Fatalf("the press is %+v", res)
			}
			want := `{"hookSpecificOutput":{"decision":` + c.want + `,"hookEventName":"PermissionRequest"}}`
			var got, expected any
			json.Unmarshal([]byte(p.printed(t)), &got)
			json.Unmarshal([]byte(want), &expected)
			if asJSON(t, got) != asJSON(t, expected) {
				t.Errorf("printed %s, want %s", p.out.String(), want)
			}
			f.wantNoCard(t)
			if res := f.press(t, card, label, c.text); res.Result != inbox.ResultStale {
				t.Errorf("a second press is %+v", res)
			}
		})
	}
}

func TestAPromptLeavesWithoutAnAnswer(t *testing.T) {
	start, _, end := claude(t)
	for name, then := range map[string]func(t *testing.T, f *fakeHC, p *prompting){
		"its tools are done":    func(t *testing.T, f *fakeHC, _ *prompting) { f.run(t, "claude", batch) },
		"the turn ends":         func(t *testing.T, f *fakeHC, _ *prompting) { f.run(t, "claude", end("**Done:** it runs.")) },
		"the operator types":    func(t *testing.T, f *fakeHC, _ *prompting) { f.run(t, "claude", start) },
		"it is refused":         func(_ *testing.T, _ *fakeHC, p *prompting) { p.stop() },
		"the harness is killed": func(_ *testing.T, _ *fakeHC, p *prompting) { p.dead.Store(true) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newPlain(t)
			f.run(t, "claude", start)
			p := f.prompt(t, permissionFor("rm x", ""))
			f.run(t, "claude", waits)
			f.wantCard(t, inbox.KindBlocked, "Bash: rm x")
			then(t, f, p)
			if out := p.printed(t); out != "" {
				t.Errorf("printed %q", out)
			}
			f.wantNoCard(t)
			if r := f.record(t); len(r.Waiting) > 0 {
				t.Errorf("kept %+v", r.Waiting)
			}
		})
	}
}

// Claude Code asks for the permissions of calls made together side by side.
func TestEachOfSeveralPermissionsIsAnsweredAlone(t *testing.T) {
	start, _, _ := claude(t)
	f := newPlain(t)
	f.run(t, "claude", start)
	first, second := f.prompt(t, permissionFor("one", "")), f.prompt(t, permissionFor("two", ""))
	f.run(t, "claude", waits)
	cards := f.cards(t)
	if len(cards) != 1 || len(cards[0].Asks) != 2 {
		t.Fatalf("cards %+v, want one with two asks", cards)
	}
	if res := f.press(t, cards[0], "Allow", ""); res.Result != inbox.ResultOK {
		t.Fatalf("the press is %+v", res)
	}
	if out := first.printed(t); !strings.Contains(out, "allow") {
		t.Errorf("printed %q", out)
	}
	f.wantCard(t, inbox.KindBlocked, "Bash: two")
	select {
	case <-second.done:
		t.Error("the other prompt was answered too")
	default:
	}
}

// Claude Code would not show a background subagent's prompt while a hook
// listens, and nobody can allow what they can't read whole.
func TestAPromptThatOnlyTheTerminalAnswersSaysSo(t *testing.T) {
	start, notified, _ := claude(t)
	for name, input := range map[string]string{
		"a subagent's":                  permissionFor("rm x", "sub"),
		"a long one":                    permissionFor("rm x "+strings.Repeat("y", permissionLength), ""),
		"a question crook has not read": `{"hook_event_name":"PermissionRequest","session_id":"s1","tool_name":"AskUserQuestion","tool_input":{"questions":[{"question":"Which?","options":[{"label":"A","preview":"x"}]}]}}`,
	} {
		f := newPlain(t)
		f.run(t, "claude", start)
		f.run(t, "claude", input)
		f.run(t, "claude", waits)
		c := f.wantCard(t, inbox.KindBlocked, "Answer it in the agent's terminal.")
		if len(c.Asks[0].Actions)+len(c.Actions) > 0 {
			t.Errorf("%s has buttons: %+v", name, c)
		}
		if !strings.HasPrefix(name, "a subagent") {
			continue
		}
		// The main agent goes on beside it.
		f.run(t, "claude", batch)
		f.run(t, "claude", notified)
		f.wantCard(t, inbox.KindBlocked, "For a subagent, Bash: rm x")
		f.run(t, "claude", with(t, batch, map[string]any{"agent_id": "sub"}))
		f.wantNoCard(t)
	}
}

func TestAQuestionPromptIsAnsweredFromItsCard(t *testing.T) {
	d := drivers(t)[0]
	f := newPlain(t)
	f.run(t, "claude", d.start)
	pre := read(t, "testdata/prompt-hook.json")
	f.run(t, "claude", pre)
	p := f.prompt(t, with(t, pre, map[string]any{"hook_event_name": "PermissionRequest"}))
	f.run(t, "claude", waits)
	cards := f.cards(t)
	if len(cards) != 1 || len(cards[0].Actions) != 1 || cards[0].Actions[0].ID != inbox.ActAnswer {
		t.Fatalf("cards %+v, want one with Answer", cards)
	}
	press := inbox.Press{ItemID: cards[0].ID, ActionID: inbox.ActAnswer}
	for _, a := range cards[0].Asks {
		press.Answers = append(press.Answers, inbox.Answer{Ask: a.Key, Text: "my own"})
	}
	in := inbox.New(f.store, []integration.Integration{integration.NewHerdr(f)})
	in.Processes = f
	if res := in.Act(t.Context(), press); res.Result != inbox.ResultOK {
		t.Fatalf("the press is %+v", res)
	}
	var out struct {
		HookSpecificOutput struct {
			Decision struct {
				Behavior     string
				UpdatedInput struct {
					Questions []any
					Answers   map[string]string
				}
			}
		}
	}
	if err := json.Unmarshal([]byte(p.printed(t)), &out); err != nil {
		t.Fatal(err)
	}
	got := out.HookSpecificOutput.Decision
	if got.Behavior != "allow" || len(got.UpdatedInput.Questions) != len(cards[0].Asks) || len(got.UpdatedInput.Answers) != len(cards[0].Asks) {
		t.Errorf("printed %s", p.out.String())
	}
	for _, a := range cards[0].Asks {
		if got.UpdatedInput.Answers[a.Text] != "my own" {
			t.Errorf("%q has the answer %q", a.Text, got.UpdatedInput.Answers[a.Text])
		}
	}
}

// Herdr shows the prompt and types the answer itself.
func TestNoHookListensAtAPromptInHerdr(t *testing.T) {
	f := newHC(t, at(7, false))
	if out := f.run(t, "claude", permissionFor("rm x", "")); out != "" {
		t.Errorf("printed %q", out)
	}
	if r := f.record(t); len(r.Waiting)+len(r.Listening) > 0 {
		t.Errorf("kept %+v", r)
	}
}

// A command can carry more than its text, such as leave to skip the sandbox.
func TestAPermissionShowsAllThatItAllows(t *testing.T) {
	for input, want := range map[string]string{
		`{"command":"make","description":"Build","timeout":5}`: "Bash: make",
		`{"command":"make","dangerouslyDisableSandbox":true}`:  `Bash: {"command":"make","dangerouslyDisableSandbox":true}`,
		`{"command":"write","path":"~/.ssh/config"}`:           `Bash: {"command":"write","path":"~/.ssh/config"}`,
	} {
		if got, cut := claudePermission(claudeInput{Tool: "Bash", ToolInput: json.RawMessage(input)}); got != want || cut {
			t.Errorf("%s shows %q, %t", input, got, cut)
		}
	}
}

// Otherwise an answer would go to a question that the card doesn't show.
func TestAnEarlierPromptIsNotShownForAnotherQuestion(t *testing.T) {
	f := newPlain(t)
	f.run(t, "claude", drivers(t)[0].start)
	f.run(t, "claude", read(t, "testdata/prompt-hook.json"))
	f.run(t, "claude", `{"hook_event_name":"PermissionRequest","session_id":"s1","tool_name":"AskUserQuestion","tool_input":{"questions":[{"question":"Another?","options":[{"label":"A"}]}]}}`)
	f.run(t, "claude", waits)
	if c := f.wantCard(t, inbox.KindBlocked, "The agent asks a question."); len(c.Asks[0].Actions)+len(c.Actions) > 0 {
		t.Errorf("it has buttons: %+v", c)
	}
}

// One that is stopped at its prompt runs no more tools.
func TestAStoppedSubagentsPromptLeaves(t *testing.T) {
	d := drivers(t)[0]
	for name, stopped := range map[string]string{
		"its hook":          `{"hook_event_name":"SubagentStop","session_id":"s1","agent_id":"sub"}`,
		"the agent is told": with(t, d.start, map[string]any{"prompt": taskNotification + "\n<task-id>sub</task-id>"}),
	} {
		t.Run(name, func(t *testing.T) {
			f := newPlain(t)
			f.run(t, "claude", d.start)
			f.run(t, "claude", permissionFor("rm x", "sub"))
			f.run(t, "claude", permissionFor("rm y", "other"))
			f.run(t, "claude", waits)
			f.run(t, "claude", stopped)
			f.wantCard(t, inbox.KindBlocked, "Bash: rm y")
		})
	}
}

// No hook listens at a long one, for Claude Code to stop.
func TestARefusedPromptThatNothingListensForLeaves(t *testing.T) {
	f := newPlain(t)
	f.run(t, "claude", drivers(t)[0].start)
	f.run(t, "claude", permissionFor(strings.Repeat("y", permissionLength+1), ""))
	f.run(t, "claude", waits)
	f.wantCard(t, inbox.KindBlocked, "yyy")
	f.run(t, "claude", `{"hook_event_name":"Interrupt","session_id":"s1"}`)
	f.wantNoCard(t)
}

func TestAnAnswerThatWasTakenGoesWithItsTurn(t *testing.T) {
	start, _, end := claude(t)
	f := newPlain(t)
	f.run(t, "claude", start)
	p := f.prompt(t, permissionFor("rm x", ""))
	f.run(t, "claude", waits)
	f.press(t, f.wantCard(t, inbox.KindBlocked, "rm x"), "Allow", "")
	p.printed(t)
	f.run(t, "claude", end("**Done:** it runs."))
	if r := f.record(t); len(r.Listening) != 1 || r.Listening[0].Taken {
		t.Errorf("kept %+v, want only what listens for a reply", r.Listening)
	}
}
