package writer

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/integration"
	"github.com/dbaggott/crook/core/store"
)

// newPlain is a fakeHC whose agent runs in an ordinary terminal.
func newPlain(t *testing.T) *fakeHC {
	f := newHC(t, "")
	f.addresses = nil
	return f
}

// cards are the cards crook lists.
func (f *fakeHC) cards(t *testing.T) []inbox.Item {
	t.Helper()
	in := inbox.New(f.store, []integration.Integration{integration.NewHerdr(f)})
	in.Processes = f
	l, err := in.Items(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return l.Items
}

// wantCard holds that crook lists one card, whose ask has kind and text.
func (f *fakeHC) wantCard(t *testing.T, kind, text string) inbox.Item {
	t.Helper()
	cards := f.cards(t)
	if len(cards) != 1 || len(cards[0].Asks) != 1 || cards[0].Asks[0].Kind != kind || !strings.Contains(cards[0].Asks[0].Text, text) {
		t.Fatalf("cards %+v, want one, %s: %q", cards, kind, text)
	}
	return cards[0]
}

func (f *fakeHC) wantNoCard(t *testing.T) {
	t.Helper()
	if cards := f.cards(t); len(cards) != 0 {
		t.Errorf("cards %+v, want none", cards)
	}
}

func TestATurnInAnOrdinaryTerminalThatEndsOnAnAskMakesACard(t *testing.T) {
	eachHarness(t, func(t *testing.T, d driver) {
		f := newPlain(t)
		f.run(t, d.name, d.start)
		f.wantNoCard(t)
		f.run(t, d.name, d.end(t, "**Your move:** answer whether to go on?"))
		c := f.wantCard(t, "question", "answer whether to go on?")
		if c.Agent.Harness == "" || c.Agent.Integration != "" || c.Agent.Address != "" {
			t.Errorf("the agent is %+v", c.Agent)
		}
		f.run(t, d.name, d.start)
		f.run(t, d.name, d.end(t, "**Done:** the build runs."))
		f.wantNoCard(t)
	})
}

func TestATurnInAnOrdinaryTerminalThatDeclaresNothingMakesTheFallbackCard(t *testing.T) {
	eachHarness(t, func(t *testing.T, d driver) {
		for _, message := range []string{"**Your move:**", "Shall I go on?", ""} {
			// The turn's start may not have been seen, as where crook was installed
			// while it ran.
			for _, started := range []bool{true, false} {
				f := newPlain(t)
				if started {
					f.run(t, d.name, d.start)
				}
				f.run(t, d.name, goneOn(t, d.end(t, message)))
				fallback := "It last said:\n\n" + message
				if message == "" {
					fallback = "The agent stopped without declaring its next steps."
				}
				f.wantCard(t, inbox.KindStopped, fallback)
				f.run(t, d.name, d.start)
				f.wantNoCard(t)
			}
		}
	})
}

func TestAFailedTurnInAnOrdinaryTerminalMakesTheErrorCard(t *testing.T) {
	for harness, input := range map[string]string{
		"claude":   `{"hook_event_name":"StopFailure","session_id":"s1","error":"server_error","last_assistant_message":"API Error: 500"}`,
		"opencode": `{"moment":"turn-failed","message":"API Error: 500"}`,
	} {
		f := newPlain(t)
		f.run(t, harness, input)
		f.wantCard(t, inbox.KindError, "API Error: 500")
	}
}

func TestOnlyTheSessionTheRecordNamesEnds(t *testing.T) {
	for _, d := range drivers(t)[:2] {
		var started struct {
			ID string `json:"session_id"`
		}
		if err := json.Unmarshal([]byte(d.start), &started); err != nil {
			t.Fatal(err)
		}
		end := func(id string) string {
			return asJSON(t, map[string]string{"hook_event_name": "SessionEnd", "session_id": id, "transcript_path": "/t", "reason": "other"})
		}
		for _, f := range []*fakeHC{newPlain(t), newHC(t, "")} {
			f.run(t, d.name, end(started.ID))
			f.wantNothing(t)
			f.run(t, d.name, d.start)
			f.run(t, d.name, d.end(t, "**Your move:** merge."))
			before := f.record(t)
			f.run(t, d.name, end("another"))
			if now := f.record(t); now.Report != before.Report {
				t.Errorf("%s: another session's end reported %s", d.name, now.Report)
			}
			f.run(t, d.name, end(started.ID))
			if r := current(f.record(t).Report); !r.Ended || len(r.Asks) != 0 || r.Turn != 2 {
				t.Errorf("%s: its end reported %+v, want turn 2 ended with no asks", d.name, r)
			}
		}
	}
}

func TestANewSessionTakesTheOldOnesCardAway(t *testing.T) {
	eachHarness(t, func(t *testing.T, d driver) {
		if !d.sources {
			t.Skip("it tells no new session from a resumed one")
		}
		f := newPlain(t)
		f.run(t, d.name, d.end(t, "**Your move:** merge."))
		f.wantCard(t, "check", "merge.")
		f.run(t, d.name, d.session("clear"))
		f.wantNoCard(t)
	})
}

func TestTheTitle(t *testing.T) {
	prompt := func(id, text, title string) string {
		return asJSON(t, map[string]string{"hook_event_name": "UserPromptSubmit", "session_id": id, "prompt": text, "session_title": title})
	}
	f := newPlain(t)
	for _, c := range []struct{ name, input, want string }{
		{"a task's notification is no prompt", prompt("s1", taskNotification+"</task-notification>", ""), ""},
		{"the first prompt's first line", prompt("s1", "\n  Fix\tthe \x1b[31mlogin\nSoon.", ""), "Fix the [31mlogin"},
		{"a later prompt", prompt("s1", "Go on.", ""), "Fix the [31mlogin"},
		{"the operator's own", prompt("s1", "Go on.", "Login"), "Login"},
		{"another session", prompt("s2", strings.Repeat("é", 100), ""), strings.Repeat("é", titleLength-1) + "…"},
	} {
		f.run(t, "claude", c.input)
		if got := f.record(t).Title; got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	f = newPlain(t)
	f.run(t, "agy", with(t, invocation(0), map[string]any{"lastUserInput": "Fix it."}))
	if got := f.record(t).Title; got != "Fix it." {
		t.Errorf("agy: %q", got)
	}
	f = newPlain(t)
	for title, want := range map[string]string{"": "Fix it.", "Fixing": "Fixing"} {
		f = newPlain(t)
		f.run(t, "opencode", asJSON(t, map[string]any{"moment": "turn-start", "prompt": "Fix it.", "session": map[string]string{"id": "s1", "title": title}}))
		if got := f.record(t).Title; got != want {
			t.Errorf("opencode: %q, want %q", got, want)
		}
	}
}

// transcript is a Codex transcript whose first line says source.
func transcript(t *testing.T, source string) string {
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	if err := os.WriteFile(path, []byte(`{"type":"session_meta","payload":{"source":`+source+`}}`+"\n{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestASessionWithNoOperatorIsNotServedOutsideAnIntegration(t *testing.T) {
	ds := drivers(t)
	for _, c := range []struct {
		name    string
		d       driver
		env     map[string]string
		args    []string
		nothing bool
	}{
		{"claude", ds[0], map[string]string{"CLAUDE_CODE_ENTRYPOINT": "cli"}, nil, false},
		{"an entry point not known", ds[0], map[string]string{"CLAUDE_CODE_ENTRYPOINT": "claude-vscode"}, nil, false},
		{"claude -p", ds[0], map[string]string{"CLAUDE_CODE_ENTRYPOINT": "sdk-cli"}, nil, true},
		{"the Agent SDK", ds[0], map[string]string{"CLAUDE_CODE_ENTRYPOINT": "sdk-py"}, nil, true},
		{"codex", ds[1], nil, []string{"codex", "--no-daemon"}, false},
		{"codex exec", ds[1], nil, []string{"codex", "exec", "hi"}, true},
		{"agy", ds[2], nil, []string{"agy", "--model", "p"}, false},
		{"agy -p", ds[2], nil, []string{"agy", "-p", "hi"}, true},
		{"agy --print=hi", ds[2], nil, []string{"agy", "--print=hi"}, true},
	} {
		run := func(f *fakeHC) (out string) {
			f.env, f.args = c.env, c.args
			out = f.run(t, c.d.name, c.d.session("startup"))
			f.run(t, c.d.name, c.d.start)
			f.run(t, c.d.name, c.d.end(t, "**Your move:** merge."))
			return out
		}
		f := newPlain(t)
		if out := run(f); (out == "") != c.nothing || (f.record(t).Report == "") != c.nothing {
			t.Errorf("%s: printed %q and kept %+v", c.name, out, f.record(t))
		}
		f = newHC(t, "")
		if out := run(f); out == "" || f.record(t).Integration == "" {
			t.Errorf("%s in Herdr: printed %q and kept %+v", c.name, out, f.record(t))
		}
	}
}

// Each source is what the transcript was seen to say of such a run, which can be
// how the session was first started.
func TestACodexRunIsScriptedByItsArguments(t *testing.T) {
	d := drivers(t)[1]
	daemon := []string{"/x/codex", "app-server", "--listen", "unix://", "--managed-daemon"}
	for _, c := range []struct {
		name, source string
		args         []string
		detached     bool
		scripted     bool
	}{
		{"exec", "exec", []string{"codex", "exec", "hi"}, false, true},
		{"exec --ephemeral", "", []string{"codex", "exec", "--ephemeral", "hi"}, false, true},
		{"an option first, and the alias", "exec", []string{"codex", "-m", "exec", "e", "hi"}, false, true},
		{"an option with its value attached", "exec", []string{"codex", "--model=x", "exec", "hi"}, false, true},
		{"an image, then another option", "exec", []string{"codex", "-i", "a.png", "--search", "exec", "hi"}, false, true},
		{"exec resume of an interactive session", "cli", []string{"codex", "exec", "resume", "id", "hi"}, false, true},
		{"review", "exec", []string{"codex", "review", "--uncommitted"}, false, true},
		{"exec while the daemon runs", "exec", []string{"codex", "exec", "hi"}, false, true},
		{"exec in no terminal", "exec", []string{"codex", "exec", "hi"}, true, true},
		{"interactive", "cli", []string{"codex", "--no-daemon"}, false, false},
		{"resume of an exec session", "exec", []string{"codex", "--no-daemon", "resume", "id"}, false, false},
		{"resume with the prompt exec", "exec", []string{"codex", "resume", "--no-daemon", "id", "exec"}, false, false},
		{"the prompt exec", "cli", []string{"codex", "--no-daemon", "--", "exec"}, false, false},
		{"an option whose value is exec", "cli", []string{"codex", "-m", "exec"}, false, false},
		{"images, the last named exec", "cli", []string{"codex", "-i", "a.png", "exec"}, false, false},
		{"an option not known", "exec", []string{"codex", "--new", "value", "exec", "hi"}, false, false},
		{"arguments that can't be read", "exec", nil, false, false},
		{"in the daemon", "vscode", daemon, true, false},
		{"resume of an exec session in the daemon", "exec", daemon, true, false},
		{"exec --remote, in the daemon", "vscode", daemon, true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			fields := map[string]any{"transcript_path": nil}
			if c.source != "" {
				fields["transcript_path"] = transcript(t, `"`+c.source+`"`)
			}
			f := newPlain(t)
			f.args, f.detached = c.args, c.detached
			out := f.run(t, d.name, with(t, d.session("startup"), fields))
			f.run(t, d.name, with(t, d.end(t, "**Your move:** merge."), fields))
			if told := strings.Contains(out, "additionalContext"); told == c.scripted {
				t.Errorf("printed %q", out)
			}
			// A session in no terminal has no record either way.
			if kept := f.record(t).Report != ""; kept != (!c.scripted && !c.detached) {
				t.Errorf("kept %+v", f.record(t))
			}
		})
	}
}

func TestCrookOff(t *testing.T) {
	eachHarness(t, func(t *testing.T, d driver) {
		inputs := []string{d.session("startup"), d.start, d.end(t, "**Your move:** merge.")}
		f := newPlain(t)
		f.env = map[string]string{OffVariable: "0"}
		for _, input := range inputs {
			if out := f.run(t, d.name, input); out != "" {
				t.Errorf("printed %q", out)
			}
		}
		if _, kept, err := f.store.Get(agent); kept || err != nil {
			t.Errorf("a record is kept: %v", err)
		}
		// In an integration, from the first hook on.
		f = newHC(t, "")
		f.env = map[string]string{OffVariable: "1"}
		for _, input := range inputs {
			if out := f.run(t, d.name, input); out != "" {
				t.Errorf("in Herdr, printed %q", out)
			}
			if r := f.record(t); !r.Off || r.Report != "" {
				t.Errorf("in Herdr, kept %+v", r)
			}
			f.wantNoCard(t)
		}
		// An empty value is not off.
		f = newPlain(t)
		f.env = map[string]string{OffVariable: ""}
		f.run(t, d.name, d.start)
		f.written(t)
	})
}

// One process group can run an agent with crook off and then one with it on.
func TestAnAgentAfterOneThatCrookWasOffForHasItsCard(t *testing.T) {
	eachHarness(t, func(t *testing.T, d driver) {
		f := newHC(t, "")
		f.env = map[string]string{OffVariable: "1"}
		f.run(t, d.name, d.start)
		f.env = nil
		f.run(t, d.name, d.end(t, "**Your move:** merge."))
		if r := f.record(t); r.Off || len(current(r.Report).Asks) != 1 {
			t.Errorf("kept %+v", r)
		}
	})
}

// OpenCode's plugin can miss a turn's start. A card of the turn before, which
// the operator may have dismissed, is not that of the next.
func TestAnOpenCodeTurnWhoseStartWasMissedIsAnotherTurn(t *testing.T) {
	for _, end := range []string{`{"moment":"turn-end"}`, `{"moment":"turn-failed","message":"x"}`} {
		f := newPlain(t)
		f.run(t, "opencode", `{"moment":"turn-start"}`)
		f.run(t, "opencode", end)
		first := f.cards(t)
		f.run(t, "opencode", end)
		if second := f.cards(t); len(first) != 1 || len(second) != 1 || first[0].ID == second[0].ID {
			t.Errorf("%s: cards %+v, then %+v, want another", end, first, second)
		}
	}
}

func TestCrookLimitedToIntegrations(t *testing.T) {
	eachHarness(t, func(t *testing.T, d driver) {
		f := newPlain(t)
		f.limited, f.unhosted = true, true
		if out := f.run(t, d.name, d.session("startup")); out != "" {
			t.Errorf("printed %q", out)
		}
		f.run(t, d.name, d.start)
		f.wantNothing(t)
		// One in Herdr, also where the environment does not say so.
		for _, unhosted := range []bool{false, true} {
			f = newHC(t, "")
			f.limited, f.unhosted = true, unhosted
			if out := f.run(t, d.name, d.session("startup")); !sameOutput(out, d.told) {
				t.Errorf("in Herdr, printed %q", out)
			}
			f.run(t, d.name, d.start)
			if r := f.record(t); r.Turn != store.Running {
				t.Errorf("in Herdr, kept %+v", r)
			}
		}
	})
}
