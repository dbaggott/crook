package writer

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/integration"
)

// child is a process that the harness started.
const child = 77

// watch runs what the last hook started, until the prompt needs a card or
// waits no longer, in a harness that runs command, if any.
func (f *fakeHC) watch(t *testing.T, command string, patience time.Duration, lives func() bool) {
	t.Helper()
	if len(f.started) == 0 || f.started[len(f.started)-1][0] != WatchCommand {
		t.Fatalf("started %q, want a watch", f.started)
	}
	in := inbox.New(f.store, []integration.Integration{integration.NewHerdr(f)})
	in.Processes = f
	env := Env{
		Err: io.Discard, Inbox: in, Agent: func(int) int { return group }, Now: time.Now,
		Lives:    func(int) func() bool { return lives },
		Children: func(int) []int { return []int{child} },
		Args:     func(int) []string { return []string{"zsh", "-c", command} },
	}
	if err := watchPrompt(t.Context(), env, f.started[len(f.started)-1][1:], patience, time.Millisecond, time.Millisecond); err != nil {
		t.Fatal(err)
	}
}

// looks lives for n looks.
func looks(n int) func() bool {
	return func() bool { n--; return n >= 0 }
}

func forever() bool { return true }

func codexPrompt(t *testing.T, change map[string]any) string {
	return with(t, `{"hook_event_name":"PermissionRequest","session_id":"s1","turn_id":"u1","tool_name":"Bash",
		"tool_input":{"command":"rm x","description":"May I?","sandbox_permissions":"require_escalated"}}`, change)
}

func codexRan(t *testing.T, change map[string]any) string {
	return with(t, `{"hook_event_name":"PostToolUse","session_id":"s1","turn_id":"u1","tool_name":"Bash","tool_input":{"command":"rm x"},"tool_response":""}`, change)
}

func agyCall(t *testing.T, event, name string, args map[string]any) string {
	return with(t, agyAsk(t, map[string]any{"id": "call_1", "name": name, "args": args}), map[string]any{"hookEventName": event})
}

func TestASilentHarnesssPromptThatWaitsHasACard(t *testing.T) {
	questions := map[string]any{"questions": []any{map[string]any{"question": "Which?", "options": []string{"A", "B"}}}}
	command := map[string]any{"CommandLine": "rm x", "WaitMsBeforeAsync": 10000}
	for _, c := range []struct{ name, harness, prompt, over, text string }{
		{"Codex's permission", "codex", codexPrompt(t, nil), codexRan(t, nil), "Bash: rm x\n\nMay I?"},
		{"a Codex subagent's", "codex", codexPrompt(t, map[string]any{"agent_id": "a1"}), codexRan(t, map[string]any{"agent_id": "a1"}), "For a subagent, Bash: rm x"},
		{"Codex's refused", "codex", codexPrompt(t, nil), `{"hook_event_name":"Interrupt","session_id":"s1"}`, "Bash: rm x"},
		{"Antigravity's command", "agy", agyCall(t, "PreToolUse", "run_command", command), agyCall(t, "PostToolUse", "run_command", command), "run_command: rm x"},
		{"Antigravity's file", "agy", agyCall(t, "PreToolUse", "read_file", map[string]any{"Path": "/etc/x"}), agyCall(t, "PostToolUse", "read_file", map[string]any{"Path": "/etc/x"}), "read_file: /etc/x"},
		{"Antigravity's question", "agy", agyCall(t, "PreToolUse", "ask_question", questions), agyCall(t, "PostToolUse", "ask_question", questions), "Which?"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newPlain(t)
			for _, d := range drivers(t) {
				if d.name == c.harness {
					f.run(t, c.harness, d.start)
				}
			}
			f.run(t, c.harness, c.prompt)
			f.watch(t, "", time.Hour, looks(3))
			f.wantNoCard(t)
			f.watch(t, "", 0, looks(3))
			card := f.wantCard(t, inbox.KindBlocked, c.text)
			if !strings.HasSuffix(card.Asks[0].Text, inbox.InTerminal) || len(card.Actions)+len(card.Asks[0].Actions) > 0 {
				t.Errorf("the card %+v must have no button and say where to answer", card)
			}
			// Another call beside it says nothing of the prompt.
			if strings.Contains(c.over, "PostToolUse") {
				f.run(t, c.harness, strings.NewReplacer("rm x", "ls", "call_1", "call_9").Replace(c.over))
				f.wantCard(t, inbox.KindBlocked, c.text)
			}
			f.run(t, c.harness, c.over)
			f.wantNoCard(t)
			f.watch(t, "", 0, forever)
			f.wantNoCard(t)
		})
	}
}

func TestAnAllowedCommandThatRunsHasNoCard(t *testing.T) {
	for harness, prompt := range map[string]string{
		"codex": codexPrompt(t, nil),
		"agy":   agyCall(t, "PreToolUse", "run_command", map[string]any{"CommandLine": "rm x"}),
	} {
		f := newPlain(t)
		f.run(t, harness, prompt)
		f.watch(t, "rm x", 0, forever)
		f.wantNoCard(t)

		f.run(t, harness, prompt)
		f.watch(t, "", 0, looks(3))
		f.wantCard(t, inbox.KindBlocked, "rm x")
		f.watch(t, "rm x", 0, forever)
		f.wantNoCard(t)
	}
}

// Codex runs no hook when a subagent's prompt is refused.
func TestACodexSubagentsRefusalIsReadFromItsTranscript(t *testing.T) {
	transcript := filepath.Join(t.TempDir(), "t.jsonl")
	prompt := codexPrompt(t, map[string]any{"agent_id": "a1", "transcript_path": transcript})
	f := newPlain(t)
	f.run(t, "codex", prompt)
	aborted := func(turn string) {
		line := `{"type":"event_msg","payload":{"type":"turn_aborted","turn_id":"` + turn + `","reason":"interrupted"}}` + "\n"
		if err := os.WriteFile(transcript, []byte(line), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	aborted("u0")
	f.watch(t, "", 0, looks(3))
	f.wantCard(t, inbox.KindBlocked, "For a subagent")
	aborted("u1")
	f.watch(t, "", 0, forever)
	f.wantNoCard(t)
}

// Antigravity runs no hook when a permission is refused.
func TestAnAntigravityRefusalIsReadFromTheTranscript(t *testing.T) {
	transcript := filepath.Join(t.TempDir(), "t.jsonl")
	prompt := with(t, agyCall(t, "PreToolUse", "write_file", map[string]any{"Path": "/x"}), map[string]any{"transcriptPath": transcript})
	f := newPlain(t)
	f.run(t, "agy", prompt)
	lines := `{"step_index":4,"type":"PLANNER_RESPONSE","status":"DONE"}` + "\n"
	if err := os.WriteFile(transcript, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	f.watch(t, "", 0, looks(3))
	f.wantCard(t, inbox.KindBlocked, "write_file: /x")
	lines += `{"step_index":5,"type":"GENERIC","status":"CANCELED"}` + "\n"
	if err := os.WriteFile(transcript, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	f.watch(t, "", 0, forever)
	f.wantNoCard(t)
}

func TestACommandThatRanBeforeThePromptDoesNotAnswerIt(t *testing.T) {
	f := newPlain(t)
	f.children, f.args = []int{child}, []string{"zsh", "-c", "rm x"}
	f.run(t, "codex", codexPrompt(t, nil))
	f.watch(t, "rm x", 0, looks(3))
	f.wantCard(t, inbox.KindBlocked, "Bash: rm x")
}

func TestAnAntigravityCallSettlesItsOwnPromptAlone(t *testing.T) {
	question := agyCall(t, "PreToolUse", "ask_question", map[string]any{"questions": []any{map[string]any{"question": "Which?", "options": []string{"A"}}}})
	second := func(event string) string {
		return with(t, agyAsk(t, map[string]any{"id": "call_2", "name": "run_command", "args": map[string]any{"CommandLine": "rm x"}}), map[string]any{"hookEventName": event})
	}
	f := newPlain(t)
	f.run(t, "agy", question)
	f.run(t, "agy", second("PreToolUse"))
	f.watch(t, "", 0, looks(3))
	f.run(t, "agy", with(t, question, map[string]any{"hookEventName": "PostToolUse"}))
	f.wantCard(t, inbox.KindBlocked, "run_command: rm x")
	f.run(t, "agy", second("PostToolUse"))
	f.wantNoCard(t)
}

func TestACodexToolsInputIsShownAsItIs(t *testing.T) {
	f := newPlain(t)
	f.run(t, "codex", `{"hook_event_name":"PermissionRequest","session_id":"s1","tool_name":"mcp__db__query","tool_input":{"query":"a < b && c","id":12345678901234567890}}`)
	f.watch(t, "", 0, looks(3))
	f.wantCard(t, inbox.KindBlocked, `"a < b && c"`)
	f.wantCard(t, inbox.KindBlocked, "12345678901234567890")
}

// Its status there makes the card.
func TestAPromptInAnIntegrationIsNotWatched(t *testing.T) {
	for harness, prompt := range map[string]string{
		"codex": codexPrompt(t, nil),
		"agy":   agyCall(t, "PreToolUse", "run_command", map[string]any{"CommandLine": "rm x"}),
	} {
		f := newHC(t, at(5, false))
		f.run(t, harness, prompt)
		if len(f.started) > 0 || len(f.record(t).Waiting) > 0 {
			t.Errorf("%s: started %q and kept %+v", harness, f.started, f.record(t).Waiting)
		}
	}
}

func TestOpenCodesPromptsAreThoseItsWindowLists(t *testing.T) {
	f := newPlain(t)
	f.run(t, "opencode", `{"moment":"turn-start"}`)
	f.run(t, "opencode", `{"moment":"prompts","prompts":[
		{"id":"per_1","subagent":"ses_2","action":"shell","resources":["rm x"]},
		{"id":"frm_1","questions":[{"text":"Which?","options":["A","B"]},{"text":"Why?","options":[]}]}]}`)
	cards := f.cards(t)
	if len(cards) != 1 || len(cards[0].Asks) != 2 {
		t.Fatalf("cards %+v, want one with two asks", cards)
	}
	for i, want := range []string{"For a subagent, shell: rm x", "Which?\n- A\n- B\n\nWhy?"} {
		if got := cards[0].Asks[i].Text; got != want+"\n\n"+inbox.InTerminal {
			t.Errorf("ask %d is %q, want %q", i, got, want)
		}
	}
	f.run(t, "opencode", `{"moment":"prompts","prompts":[]}`)
	f.wantNoCard(t)

	f = newHC(t, at(5, false))
	f.run(t, "opencode", `{"moment":"prompts","prompts":[{"id":"per_1","action":"shell","resources":["rm x"]}]}`)
	if r := f.record(t); len(r.Waiting) > 0 {
		t.Errorf("kept %+v in an integration", r.Waiting)
	}
}
