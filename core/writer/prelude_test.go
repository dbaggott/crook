package writer

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/integration"
)

// Lines of a Claude Code transcript, as 2.1.358 writes them, without the fields
// that crook doesn't read.
func fromOperator(text string) string {
	return `{"type":"user","message":{"role":"user","content":` + quoted(text) + `}}`
}

func fromAgent(text string) string {
	return `{"type":"assistant","message":{"model":"claude-opus-5-6","content":[{"type":"text","text":` + quoted(text) + `}]}}`
}

func calls(tool, id string) string {
	return `{"type":"assistant","message":{"model":"claude-opus-5-6","content":[{"type":"tool_use","id":"` + id + `","name":"` + tool + `","input":{}}]}}`
}

const byTheTask = `{"type":"user","origin":{"kind":"task-notification"},"message":{"role":"user","content":"<task-notification>\n<task-id>x</task-id>"}}`

var throughCrook, byTheAssistant = crookSaid(replyIntro), crookSaid(inbox.AssistantIntro)

// crookSaid is a reply through crook that starts with intro.
func crookSaid(intro string) string {
	return `{"type":"user","origin":{"kind":"task-notification"},"message":{"role":"user","content":` + quoted("<task-notification>\n<summary>Stop hook feedback</summary>\n</task-notification>\n<system-reminder>\n"+
		`Stop hook blocking error from command "Stop": `+intro+"Red\n\n</system-reminder>") + `}}`
}

func result(id string, failed bool) string {
	is := ""
	if failed {
		is = `,"is_error":true`
	}
	return `{"type":"user","message":{"role":"user","content":[{"tool_use_id":"` + id + `","type":"tool_result","content":"ok"` + is + `}]}}`
}

func quoted(text string) string {
	data, _ := json.Marshal(text)
	return string(data)
}

// transcriptOf is a file with lines.
func transcriptOf(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "s1.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func in(t *testing.T, input, path string) string {
	return with(t, input, map[string]any{"session_id": "s1", "transcript_path": path})
}

// wantSaid checks the context of the agent's one card, and whether crook read
// all that the agent said.
func (f *fakeHC) wantSaid(t *testing.T, said string, read bool) {
	t.Helper()
	items := f.cards(t)
	if len(items) != 1 || items[0].Context != said || items[0].ContextRead != read {
		t.Errorf("cards = %+v, want one with the context %q, read: %v", items, said, read)
	}
}

func TestWhatTheOperatorHasNotAnsweredIsWhatWasSaid(t *testing.T) {
	picked, bash := &toolCall{tool: askTool, id: "p1"}, &toolCall{tool: "Bash"}
	for name, c := range map[string]struct {
		lines  []string
		before *toolCall
		want   string
		read   bool
	}{
		"text, a call, and more text":   {[]string{fromAgent("old"), fromOperator("go"), fromAgent("Red is louder."), calls("Bash", "b1"), result("b1", false), fromAgent("Blue is calmer.")}, nil, "Red is louder.\n\nBlue is calmer.", true},
		"nothing":                       {[]string{fromAgent("old"), fromOperator("go"), calls("Bash", "b1"), result("b1", false)}, nil, "", true},
		"no word of the operator's":     {[]string{fromAgent("Red is louder.")}, nil, "", false},
		"before a picker":               {[]string{fromOperator("go"), fromAgent("Red is louder."), calls(askTool, "p1")}, picked, "Red is louder.", true},
		"the picker is not there yet":   {[]string{fromOperator("go"), fromAgent("Red is louder.")}, picked, "", false},
		"another picker is":             {[]string{fromOperator("go"), fromAgent("Red is louder."), calls(askTool, "p0")}, picked, "", false},
		"before a permission":           {[]string{fromOperator("go"), fromAgent("This removes x."), calls("Bash", "b1"), calls("Read", "r1")}, bash, "This removes x.", true},
		"only an answered call is":      {[]string{fromOperator("go"), fromAgent("Look."), calls("Bash", "b1"), result("b1", false), fromAgent("This removes x.")}, bash, "", false},
		"through a task's notification": {[]string{fromOperator("go"), fromAgent("Red is louder."), byTheTask, fromAgent("Tests pass.")}, nil, "Red is louder.\n\nTests pass.", true},
		"after a reply through crook":   {[]string{fromOperator("go"), fromAgent("Red is louder."), throughCrook, fromAgent("Red it is.")}, nil, "Red it is.", true},
		"after the assistant's reply":   {[]string{fromOperator("go"), fromAgent("Red is louder."), byTheAssistant, fromAgent("Red it is.")}, nil, "Red it is.", true},
		"through a task that quotes one": {[]string{fromOperator("go"), fromAgent("Red is louder."),
			strings.Replace(throughCrook, "Stop hook feedback", "A search ended", 1)}, nil, "Red is louder.", true},
		"through a denied permission": {[]string{fromOperator("go"), fromAgent("This removes x."), calls("Bash", "b1"), result("b1", true), fromAgent("Then I'll keep it.")}, nil, "This removes x.\n\nThen I'll keep it.", true},
		"through what crook doesn't know": {[]string{fromOperator("go"), fromAgent("Red is louder."),
			`{"type":"user","origin":{"kind":"new"},"message":{"role":"user","content":"x"}}`}, nil, "Red is louder.", true},
		"after a message typed meanwhile": {[]string{fromOperator("go"), fromAgent("Plan A."), calls("Bash", "b1"),
			`{"type":"attachment","attachment":{"type":"queued_command","prompt":"drop A","commandMode":"prompt","origin":{"kind":"human"}}}`,
			fromAgent("Plan B.")}, nil, "Plan B.", true},
		"a call beside an answered picker": {[]string{fromOperator("go"), fromAgent("Red is louder."), calls(askTool, "p0"), calls("Bash", "b1"), result("p0", false)}, bash, "", true},
		"after an answered picker":         {[]string{fromOperator("go"), fromAgent("Red is louder."), calls(askTool, "p0"), result("p0", false), fromAgent("Red it is.")}, nil, "Red it is.", true},
		"after a picker a hook refused":    {[]string{fromOperator("go"), fromAgent("Red is louder."), calls(askTool, "p0"), result("p0", true), calls(askTool, "p1")}, picked, "Red is louder.", true},
		"what the harness put in": {[]string{fromOperator("go"), fromAgent("Red is louder."),
			`{"type":"user","isMeta":true,"message":{"role":"user","content":"a skill"}}`,
			`{"type":"user","isCompactSummary":true,"message":{"role":"user","content":"a summary"}}`,
			`{"type":"user","isSidechain":true,"message":{"role":"user","content":"a subagent's task"}}`,
			`{"type":"assistant","message":{"model":"<synthetic>","content":[{"type":"text","text":"No response requested."}]}}`,
		}, nil, "Red is louder.", true},
		"a turn longer than the first read": {[]string{fromOperator("go"), fromAgent("Red is louder."), calls("Bash", "b1"), fromAgent(strings.Repeat(" ", tailStart*2)), result("b1", false)}, nil, "Red is louder.", true},
	} {
		t.Run(name, func(t *testing.T) {
			said, read, err := claudeSaid(transcriptOf(t, c.lines...), c.before)
			if err != nil || said != c.want || read != c.read {
				t.Errorf("said %q, read: %v, %v; want %q, %v", said, read, err, c.want, c.read)
			}
		})
	}
}

func TestATurnsCardHasWhatWasSaidBeforeAToolCall(t *testing.T) {
	d := drivers(t)[0]
	before := []string{fromOperator("go"), fromAgent("Red is louder."), calls("Bash", "b1"), result("b1", false)}
	for name, c := range map[string]struct {
		lines []string
		want  string
		read  bool
	}{
		"without the closing line yet": {before, "Red is louder.\n\n" + asked, true},
		"with it":                      {append(before[:4:4], fromAgent(asked)), "Red is louder.\n\n" + asked, true},
		"nothing more":                 {[]string{fromOperator("go"), calls("Bash", "b1"), result("b1", false)}, "", true},
		"unreadable":                   {[]string{fromOperator("go"), `{"type":"assistant"`}, "", false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newPlain(t)
			path := transcriptOf(t, c.lines...)
			f.run(t, d.name, in(t, d.start, path))
			f.run(t, d.name, in(t, d.end(t, asked), path))
			f.wantSaid(t, c.want, c.read)
		})
	}
}

func TestWhatWasSaidInAnEarlierTurnIsShownOnceWithARepeat(t *testing.T) {
	d := drivers(t)[0]
	f := newPlain(t)
	first := []string{fromOperator("go"), fromAgent("Red is louder.\n\n" + asked)}
	path := transcriptOf(t, first...)
	f.run(t, d.name, in(t, byOperator, path))
	f.run(t, d.name, in(t, d.end(t, "Red is louder.\n\n"+asked), path))
	later := transcriptOf(t, append(first, byTheTask, fromAgent("Tests pass.\n\n"+asked))...)
	f.run(t, d.name, in(t, byTask, later))
	f.run(t, d.name, in(t, d.end(t, "Tests pass.\n\n"+asked), later))
	f.wantSaid(t, "Red is louder.\n\n"+asked+"\n\nTests pass.\n\n"+asked, true)
}

func TestASubagentsPromptLeavesTheAgentsOwn(t *testing.T) {
	path := transcriptOf(t, fromOperator("go"), fromAgent("This removes x."), calls("Bash", "b1"))
	long := strings.Repeat("y", permissionLength+1)
	f := newPlain(t)
	f.run(t, "claude", in(t, drivers(t)[0].start, path))
	f.run(t, "claude", in(t, permissionFor(long, "sub"), path))
	f.run(t, "claude", waits)
	f.wantSaid(t, "", false)
	f.run(t, "claude", in(t, permissionFor(long, ""), path))
	f.run(t, "claude", in(t, permissionFor(long, "sub"), path))
	f.run(t, "claude", waits)
	f.readPrelude(t, true)
	f.wantSaid(t, "This removes x.", true)
}

func TestOtherHarnessesNeverSayThatNothingMoreWasSaid(t *testing.T) {
	for _, d := range drivers(t)[1:] {
		t.Run(d.name, func(t *testing.T) {
			f := newPlain(t)
			f.run(t, d.name, d.start)
			f.run(t, d.name, d.end(t, asked))
			f.wantSaid(t, "", false)
		})
	}
}

// readPrelude runs the crook that the last hook started.
func (f *fakeHC) readPrelude(t *testing.T, alive bool) {
	t.Helper()
	if len(f.started) == 0 {
		t.Fatal("no hook started crook")
	}
	args := f.started[len(f.started)-1]
	box := inbox.New(f.store, []integration.Integration{integration.NewHerdr(f)})
	box.Processes = f
	env := Env{Inbox: box, Err: io.Discard, Agent: func(int) int { return group }, Lives: func(int) func() bool { return func() bool { return alive } }}
	if args[0] != PreludeCommand {
		t.Fatalf("started %q", args)
	}
	if err := ReadPrelude(t.Context(), env, args[1:]); err != nil {
		t.Error(err)
	}
}

func TestAPromptsCardGetsWhatWasSaidOnceTheTranscriptHasIt(t *testing.T) {
	lines := []string{fromOperator("go"), fromAgent("This removes x."), calls("Bash", "b1")}
	path := transcriptOf(t, lines[0])
	f := newPlain(t)
	f.run(t, "claude", in(t, drivers(t)[0].start, path))
	f.run(t, "claude", in(t, permissionFor("rm x", "sub"), path))
	if len(f.started) != 0 {
		t.Fatalf("a subagent's prompt started %q", f.started)
	}
	f.run(t, "claude", in(t, permissionFor(strings.Repeat("y", permissionLength+1), ""), path))
	f.run(t, "claude", waits)
	f.wantSaid(t, "", false)
	go func() {
		time.Sleep(3 * preludePoll)
		_ = os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600)
	}()
	f.readPrelude(t, true)
	f.wantSaid(t, "This removes x.", true)
}

func TestWhatWasSaidBeforeAPromptGoesWithIt(t *testing.T) {
	path := transcriptOf(t, fromOperator("go"), fromAgent("This removes x."), calls("Bash", "b1"))
	f := newPlain(t)
	f.run(t, "claude", in(t, drivers(t)[0].start, path))
	f.run(t, "claude", in(t, permissionFor(strings.Repeat("y", permissionLength+1), ""), path))
	f.run(t, "claude", `{"hook_event_name":"PostToolBatch","session_id":"s1"}`)
	f.readPrelude(t, true)
	if p := f.record(t).Preludes; len(p) != 0 {
		t.Errorf("a prompt that is over left %+v", p)
	}
}
