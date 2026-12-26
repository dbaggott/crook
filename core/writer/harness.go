package writer

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/store"
)

// Harness is the definition of one agent harness: which of its hooks run
// `crook hook`, and how to read what it sends them.
type Harness struct {
	// Name is the harness's command, which `crook hook` takes, and App what an
	// agent's status calls it.
	Name, App string
	// Hooks are the hooks that run `crook hook <Name>`: none in a harness where
	// a plugin of crook's own runs it.
	Hooks []Hook
	// read is what the hook event input asks for.
	read func(input []byte) (event, error)
	// output prints what a session-start hook hands on, in the form the
	// harness takes it.
	output func(w io.Writer, o sessionOutput) error
	// unattended reports whether the harness says that no operator is waiting on
	// s, as in a script. It is nil in a harness that never says.
	unattended func(s session) bool
	// ask prints what has the agent go on with its turn, and tells it text. It
	// is nil in a harness that can't.
	ask func(w io.Writer, text string) error
	// answer prints the operator's verdict on the prompt that a tool call with
	// input shows. It is nil in a harness that shows a prompt only once its
	// hooks have ended, or takes no answer from them.
	answer func(w io.Writer, input json.RawMessage, v inbox.Verdict) error
	// said is what the agent has said since the operator last sent a message or
	// answered a picker, by the session's transcript: before call, or up to now for none. It is false when
	// the transcript doesn't show all of that, or not yet. It is nil in a harness
	// whose transcript crook doesn't read.
	said func(transcript string, before *toolCall) (string, bool, error)
	// silent marks a harness that tells no hook that a prompt was left waiting,
	// so that crook watches each prompt itself.
	silent bool
	// settled reports whether the harness, whose process is pid, shows w no
	// more, where no hook of its says so. It is nil in a harness that gives no
	// such sign.
	settled func(env Env, pid int, w watched) bool
	// sharedFix, in a harness that can run every session's hooks in one
	// process shared between them and in no terminal, is how to start a
	// session that runs its own; it is empty in any other.
	sharedFix string
}

// sessionOutput is what a session-start hook hands on: the instruction, to the
// agent, and a notice, to the operator. Either may be empty.
type sessionOutput struct{ instruction, notice string }

// Hook is one hook of a harness.
type Hook struct {
	// Event is the harness's name for when it runs.
	Event string
	// Matcher is what the event must be of for the hook to run, such as a tool's
	// name, or empty.
	Matcher string
	// Timeout is how many seconds the harness lets the hook run, or 0 for
	// what is right for most.
	Timeout int
	// AwaitsReply marks the hook that runs `crook await-reply <Name>` instead,
	// in the background, and wakes the agent when that exits with ReplyExit.
	AwaitsReply bool
}

// listenTimeout is the Timeout of a hook that listens for an answer, which ends
// before that by itself.
const listenTimeout = int((inbox.ListenFor + time.Minute) / time.Second)

// sessionEndTimeout is the Timeout of a session's end: the most Codex allows,
// and more than the 1.5 seconds that Claude Code gives it unasked.
const sessionEndTimeout = 3

// Harnesses are the harnesses crook reports for.
var Harnesses = []Harness{claudeCode, codex, antigravity, openCode}

// moment is what a hook event says of the agent's turn.
type moment int

const (
	// noMoment is one that makes no report.
	noMoment moment = iota
	turnStarted
	turnEnded
	// sessionStarted is a new or cleared session, whose agent owes nothing
	// yet.
	sessionStarted
	// promptShown is a prompt of questions about to be shown.
	promptShown
	// turnStopped is a turn that ended with nothing declared that crook can
	// read, which does not say that nothing is owed, and turnFailed one that an
	// error ended. The report stays that of the started turn.
	turnStopped
	turnFailed
	// sessionEnded is the end of a session, whose asks nobody can answer.
	sessionEnded
	// promptAnswered is a prompt of questions the operator answered, for the log
	// of decisions.
	promptAnswered
	// promptAsked is a prompt the harness is about to show, promptsWait that the
	// operator has left the prompts shown for a while, and promptsOver that those
	// of one agent, the main one or a subagent, wait no longer.
	promptAsked
	promptsWait
	promptsOver
	// promptsAre is which prompts were left waiting for a while, all of them.
	promptsAre
)

// event is a harness's hook event, as every harness's is read.
type event struct {
	moment moment
	// asks are those of a turn that ended.
	asks []inbox.ReportAsk
	// failure is what the error says that ended a turn.
	failure string
	// prompt is the one about to be shown.
	prompt *inbox.Prompt
	// answered is the id of the prompt that was answered, and answers what it
	// got.
	answered string
	answers  []store.LoggedAnswer
	// permission is what one is asked for, or empty for a prompt of questions,
	// and cut whether that leaves some of it out. input is the tool call's.
	permission string
	cut        bool
	input      json.RawMessage
	// call is the tool call that shows the prompt, or whose prompt waits no
	// longer.
	call toolCall
	// at is where in the transcript the call is, by the id of its turn or the
	// number of its step, and waiting the prompts of promptsAre.
	at string
	// unsure is whether the tool call may need no permission, as where the
	// harness runs its hook for every call.
	unsure  bool
	waiting []store.Waiting
	// listening is what listens for answers to those.
	listening []store.Listener
	// subagent is the id of the subagent whose prompt it is, or empty, and
	// stopped the ids of those that a turn's start tells have stopped.
	subagent string
	stopped  []string
	// unaskable is whether there is no use in asking the agent what it needs at
	// this turn's end, as when a hook had the turn go on already, and awaitsReply
	// whether something awaits the operator's reply: a hook that the harness runs
	// beside this one, or listener, a window of its.
	unaskable, awaitsReply bool
	listener               store.Listener
	// final is the final message of a turn that ended.
	final string
	// message is what the operator started a turn with, and title what the
	// harness calls the session. Either may be empty.
	message, title string
	// session is the session it is of, when the hook names one.
	session *store.Session
	// settle is whether an integration may not know the agent yet.
	settle bool
	// skips is whether the harness may have told nothing of the turn's start, so
	// that the last report can be an earlier turn's.
	skips bool
	// byAgent marks a turn that the agent's own background work started, such
	// as a task's notification, and not the operator.
	byAgent bool
	// instruct is whether the agent is to be told how to end a turn.
	instruct bool
	// startup marks a session's start that is a new session, not one cleared,
	// resumed, compacted or forked.
	startup bool
}

// turn is what e says of the turn where its report does not.
func (e event) turn() store.Turn {
	switch e.moment {
	case turnStopped:
		return store.Stopped
	case turnFailed:
		return store.Failed
	}
	return ""
}

// staysOn reports whether last, the agent's report, stays at e, the end of a
// turn that declared nothing: it is that of the turn's start. One that may be
// of an earlier turn or another session does not stay, since neither its asks
// nor its card is this turn's. Having none stays only in an integration, whose own status makes
// the card.
func (e event) staysOn(last store.Record, integrated bool) bool {
	if !last.Reported() {
		return integrated
	}
	return e.of(last) && (!e.skips || last.Turn == store.Running)
}

// of reports whether e may be of the session last is of.
func (e event) of(last store.Record) bool {
	return e.session == nil || last.Session.ID == "" || e.session.ID == last.Session.ID
}

// titleLength is how many characters of a message make a title.
const titleLength = 80

// titleAfter is the title that e's report gives the agent, whose record is last:
// the harness's own, or for a session with none yet, the first line of the
// operator's message. It is empty when the agent keeps what it has.
func (e event) titleAfter(last store.Record) string {
	if e.title != "" || last.Title != "" && e.of(last) {
		return oneLine(e.title)
	}
	return oneLine(e.message)
}

// oneLine is the first line of text that has any, shortened, without control
// characters.
func oneLine(text string) string {
	for line := range strings.Lines(text) {
		line = strings.Join(strings.FieldsFunc(line, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
		if runes := []rune(line); len(runes) > titleLength {
			return strings.TrimSpace(string(runes[:titleLength-1])) + "…"
		}
		if line != "" {
			return line
		}
	}
	return ""
}

// endedOn is the end of a turn whose final message is message.
func endedOn(message string) event {
	asks, ok := closingAsks(message)
	if !ok {
		return event{moment: turnStopped, final: message}
	}
	return event{moment: turnEnded, asks: asks, final: message}
}

// sessionFrom is the start of a session from source: startup, clear, resume,
// compact or fork. A turn of a session that goes on may still be running.
func sessionFrom(source string) event {
	e := event{instruct: true, startup: source == "startup"}
	if source == "startup" || source == "clear" {
		e.moment = sessionStarted
	}
	return e
}

// plainText is the output of a harness that gives the agent what its
// session-start hook prints, and has no notice to give.
func plainText(w io.Writer, o sessionOutput) error {
	_, err := io.WriteString(w, o.instruction)
	return err
}

// claudeInput is the hook input of Claude Code, and of Codex, which took its
// shape.
type claudeInput struct {
	Event      string `json:"hook_event_name"`
	Session    string `json:"session_id"`
	Folder     string `json:"cwd"`
	Transcript string `json:"transcript_path"`
	Turn       string `json:"turn_id"`
	// AgentID is a subagent's, and empty in the main session.
	AgentID string `json:"agent_id"`
	Source  string `json:"source"`
	// Prompt is what started a turn: the operator's message, or what the
	// harness sends in their place.
	Prompt string `json:"prompt"`
	// Title is a session's own, when the operator gave it one.
	Title string `json:"session_title"`
	// Message is the turn's final message, or at StopFailure the error as
	// shown, whose kind Error is.
	Message   string          `json:"last_assistant_message"`
	Error     string          `json:"error"`
	Tool      string          `json:"tool_name"`
	ToolUseID string          `json:"tool_use_id"`
	ToolInput json.RawMessage `json:"tool_input"`
	// Response is what the tool gave, after it ran.
	Response json.RawMessage `json:"tool_response"`
	// Continued is whether a Stop hook had the turn go on already.
	Continued bool `json:"stop_hook_active"`
}

// of is e as an event of the session that in names.
func (in claudeInput) of(e event, err error) (event, error) {
	e.session = sessionOf(in.Session, in.Folder, in.Transcript)
	return e, err
}

// sessionOf is the session with id, or nil when that is empty.
func sessionOf(id, folder, transcript string) *store.Session {
	if id == "" {
		return nil
	}
	return &store.Session{ID: id, Folder: folder, Transcript: transcript}
}

const askTool = "AskUserQuestion"

// taskNotification starts the prompt of a turn that Claude Code starts when a
// background task the agent started ends, or a hook wakes the agent. Its
// UserPromptSubmit hook runs for it, and for a message the operator types while a turn runs.
const taskNotification = "<task-notification>"

// taskID is where such a prompt names a task that ended, a subagent by its id.
var taskID = regexp.MustCompile(`<task-id>([^<]+)</task-id>`)

var claudeCode = Harness{
	Name: "claude", App: "claude-code",
	Hooks: []Hook{
		{Event: "SessionStart"}, {Event: "UserPromptSubmit"}, {Event: "Stop"}, {Event: "StopFailure"},
		{Event: "Stop", Timeout: listenTimeout, AwaitsReply: true},
		{Event: "PreToolUse", Matcher: askTool}, {Event: "PostToolUse", Matcher: askTool},
		{Event: "PermissionRequest", Timeout: listenTimeout}, {Event: "Notification", Matcher: "permission_prompt"},
		{Event: "PostToolBatch"}, {Event: "SubagentStop"}, {Event: "Interrupt"},
		{Event: "SessionEnd", Timeout: sessionEndTimeout},
	},
	output: plainText,
	// It is cli in an interactive session, sdk-cli under claude -p, and sdk-ts
	// or sdk-py under the Agent SDK (observed with Claude Code 2.1.356).
	said:       claudeSaid,
	unattended: func(s session) bool { return strings.HasPrefix(s.env.Getenv("CLAUDE_CODE_ENTRYPOINT"), "sdk-") },
	read: func(input []byte) (event, error) {
		var in claudeInput
		// A subagent's permission is asked of the operator too.
		of := []string{"PermissionRequest", "PostToolBatch", "SubagentStop"}
		if err := json.Unmarshal(input, &in); err != nil || in.AgentID != "" && !slices.Contains(of, in.Event) {
			return event{}, err
		}
		return in.of(claudeEvent(in))
	},
	ask: func(w io.Writer, text string) error {
		return hookOutput(w, map[string]any{"hookEventName": "Stop", "additionalContext": text})
	},
	answer: func(w io.Writer, input json.RawMessage, v inbox.Verdict) error {
		decision := map[string]any{"behavior": "deny", "message": v.Why}
		if v.Allow {
			decision = map[string]any{"behavior": "allow"}
		}
		if v.Answers != nil {
			var call map[string]any
			if err := json.Unmarshal(input, &call); err != nil {
				return err
			}
			call["answers"] = v.Answers
			decision["updatedInput"] = call
		}
		return hookOutput(w, map[string]any{"hookEventName": "PermissionRequest", "decision": decision})
	},
}

// hookOutput prints what is specific to one of Claude Code's hooks.
func hookOutput(w io.Writer, specific map[string]any) error {
	return inbox.WriteJSON(w, map[string]any{"hookSpecificOutput": specific})
}

func claudeEvent(in claudeInput) (event, error) {
	switch in.Event {
	case "SessionStart":
		e := sessionFrom(in.Source)
		e.title = in.Title
		return e, nil
	case "UserPromptSubmit":
		if strings.HasPrefix(in.Prompt, taskNotification) {
			e := event{moment: turnStarted, byAgent: true, title: in.Title}
			for _, id := range taskID.FindAllStringSubmatch(in.Prompt, -1) {
				e.stopped = append(e.stopped, id[1])
			}
			return e, nil
		}
		return event{moment: turnStarted, message: in.Prompt, title: in.Title}, nil
	case "Stop":
		e := endedOn(in.Message)
		e.unaskable, e.awaitsReply = in.Continued, true
		return e, nil
	case "SessionEnd":
		return event{moment: sessionEnded}, nil
	case "StopFailure":
		if in.Error == "rate_limit" {
			return event{moment: turnEnded, asks: []inbox.ReportAsk{limitedAsk(in.Message)}}, nil
		}
		return event{moment: turnFailed, failure: strings.TrimSpace(in.Message)}, nil
	case "PreToolUse":
		if in.Tool == askTool {
			return claudePrompt(in)
		}
	case "PostToolUse":
		if in.Tool == askTool {
			return claudeAnswers(in)
		}
	case "PermissionRequest":
		e := event{moment: promptAsked, subagent: in.AgentID, input: in.ToolInput, call: toolCall{tool: in.Tool}}
		if in.Tool != askTool {
			e.permission, e.cut = claudePermission(in)
			return e, nil
		}
		asked, err := claudePrompt(in)
		e.prompt = asked.prompt
		return e, err
	case "Notification":
		return event{moment: promptsWait}, nil
	case "PostToolBatch", "SubagentStop", "Interrupt":
		return event{moment: promptsOver, subagent: in.AgentID}, nil
	}
	return event{}, nil
}

// claudeAnswers are the answers an AskUserQuestion call got.
func claudeAnswers(in claudeInput) (event, error) {
	var call struct {
		Questions []struct {
			Question string `json:"question"`
		} `json:"questions"`
	}
	var response struct {
		Answers map[string]string `json:"answers"`
	}
	if err := errors.Join(json.Unmarshal(in.ToolInput, &call), json.Unmarshal(in.Response, &response)); err != nil {
		return event{}, fmt.Errorf("%s's answers: %w", askTool, err)
	}
	e := event{moment: promptAnswered, answered: in.ToolUseID}
	for _, q := range call.Questions {
		if a := response.Answers[q.Question]; a != "" {
			e.answers = append(e.answers, store.LoggedAnswer{Ask: q.Question, Text: a})
		}
	}
	return e, nil
}

// permissionLength is how many characters of a tool's input the operator is
// shown: enough for a command, and not the whole of a written file.
const permissionLength = 2000

// claudePermission says what a permission is asked for: the tool, and the
// command it runs, or else its input as JSON, and whether that is cut. A
// command stands alone only when the rest of the input changes nothing about
// what it may do.
func claudePermission(in claudeInput) (text string, cut bool) {
	text, cut = permissionInput(in)
	return in.Tool + ": " + text, cut
}

// permissionInput is claudePermission's text without the tool.
func permissionInput(in claudeInput) (text string, cut bool) {
	return shortened(inputText(in.ToolInput))
}

// inputText is a tool call's input as the operator is shown it: its command, when
// it has one and nothing else that matters, or else all of it.
func inputText(raw json.RawMessage) string {
	var fields map[string]any
	_ = json.Unmarshal(raw, &fields)
	if command, ok := fields["command"].(string); ok && command != "" {
		for _, harmless := range []string{"command", "description", "timeout", "run_in_background"} {
			delete(fields, harmless)
		}
		if len(fields) == 0 {
			return command
		}
	}
	return string(raw)
}

// shortened is text, cut to what the operator is shown, and whether that cut any.
func shortened(text string) (string, bool) {
	if r := []rune(text); len(r) > permissionLength {
		return string(r[:permissionLength]) + "…", true
	}
	return text, false
}

// claudePrompt is the prompt an AskUserQuestion call shows. A call with a
// preview is no moment of the turn: Claude Code from 2.1.339 refuses it, and an
// earlier one draws its previews beside the options, where crook can't read
// the page.
func claudePrompt(in claudeInput) (event, error) {
	var call struct {
		Questions []struct {
			Question string `json:"question"`
			Header   string `json:"header"`
			Options  []struct {
				Label       string `json:"label"`
				Description string `json:"description"`
				Preview     string `json:"preview"`
			} `json:"options"`
			MultiSelect bool `json:"multiSelect"`
		} `json:"questions"`
	}
	if err := json.Unmarshal(in.ToolInput, &call); err != nil {
		return event{}, fmt.Errorf("%s's input: %w", askTool, err)
	}
	p := &inbox.Prompt{ID: in.ToolUseID}
	for i, q := range call.Questions {
		if q.Options == nil {
			return event{}, fmt.Errorf("%s's question %d has no options", askTool, i+1)
		}
		out := inbox.PromptQuestion{Text: q.Question, Header: q.Header, Options: []inbox.Option{}, MultiSelect: q.MultiSelect}
		for _, o := range q.Options {
			if o.Preview != "" {
				return event{}, nil
			}
			out.Options = append(out.Options, inbox.Option{Label: o.Label, Description: o.Description})
		}
		p.Questions = append(p.Questions, out)
	}
	return event{moment: promptShown, prompt: p, call: toolCall{tool: in.Tool, id: in.ToolUseID}}, nil
}

var codex = Harness{
	Name: "codex", App: "codex",
	Hooks: []Hook{
		{Event: "SessionStart"}, {Event: "UserPromptSubmit"}, {Event: "Stop"}, {Event: "SessionEnd", Timeout: sessionEndTimeout},
		{Event: "PermissionRequest"}, {Event: "PostToolUse"}, {Event: "SubagentStop"}, {Event: "Interrupt", Timeout: sessionEndTimeout},
	},
	silent:  true,
	settled: codexSettled,
	// Codex shows a hook's systemMessage to the operator and keeps it from the
	// agent, which gets the additionalContext (observed with Codex 0.179.0).
	output: func(w io.Writer, o sessionOutput) error {
		type specific struct {
			Event   string `json:"hookEventName"`
			Context string `json:"additionalContext"`
		}
		out := struct {
			Message  string    `json:"systemMessage,omitempty"`
			Specific *specific `json:"hookSpecificOutput,omitempty"`
		}{Message: o.notice}
		if o.instruction != "" {
			out.Specific = &specific{"SessionStart", o.instruction}
		}
		return inbox.WriteJSON(w, out)
	},
	unattended: codexUnattended,
	ask: func(w io.Writer, text string) error {
		return inbox.WriteJSON(w, map[string]string{"decision": "block", "reason": text})
	},
	// By default Codex runs every session's hooks in its daemon.
	sharedFix: "codex --no-daemon",
	read: func(input []byte) (event, error) {
		var in claudeInput
		// A subagent's permission is asked of the operator too.
		of := []string{"PermissionRequest", "PostToolUse", "SubagentStop"}
		if err := json.Unmarshal(input, &in); err != nil || in.AgentID != "" && !slices.Contains(of, in.Event) {
			return event{}, err
		}
		return in.of(codexEvent(in), nil)
	},
}

// codexTakesValue are the options of codex that take the argument after them,
// and codexImages those that take every one up to the next option (codex --help
// and observed, Codex 0.179.0).
var (
	codexTakesValue = []string{
		"-c", "--config", "--enable", "--disable", "--remote", "--remote-auth-token-env", "--env", "-m", "--model",
		"--local-provider", "-p", "--profile", "-s", "--sandbox", "-C", "--cd", "--add-dir", "-a", "--ask-for-approval",
	}
	codexImages = []string{"-i", "--image"}
)

// codexUnattended goes by the subcommand its process was started with, and not
// by the transcript, which says how the session was first started and not how it
// was resumed. The daemon's arguments say nothing of a session.
func codexUnattended(s session) bool {
	switch codexSubcommand(s.env.Args(s.pid)) {
	case "exec", "e", "review":
		return true
	}
	return false
}

// codexSubcommand is the first of args, codex's own, that is neither an option
// nor an option's value: its subcommand or its prompt, or "" when it has neither.
// After an option not known here to take a value, that value is taken for it.
func codexSubcommand(args []string) string {
	for i := 1; i < len(args); i++ {
		switch arg := args[i]; {
		case arg == "--":
			// Only a prompt can follow.
			return ""
		case slices.Contains(codexTakesValue, arg):
			i++
		case slices.Contains(codexImages, arg):
			for i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
			}
		case !strings.HasPrefix(arg, "-"):
			return arg
		}
	}
	return ""
}

func codexEvent(in claudeInput) event {
	switch in.Event {
	case "SessionStart":
		return sessionFrom(in.Source)
	case "UserPromptSubmit":
		return event{moment: turnStarted, message: in.Prompt}
	case "Stop":
		// A turn that ends on Codex's question tool has no final message.
		if in.Message == "" {
			return event{moment: turnStopped, unaskable: true}
		}
		e := endedOn(in.Message)
		e.unaskable = in.Continued
		return e
	case "SessionEnd":
		return event{moment: sessionEnded}
	case "PermissionRequest":
		e := event{moment: promptAsked, subagent: in.AgentID, at: in.Turn}
		e.call, e.permission, e.cut = codexPermission(in)
		return e
	case "PostToolUse":
		e := event{moment: promptsOver, subagent: in.AgentID}
		e.call, _, _ = codexPermission(in)
		return e
	case "SubagentStop", "Interrupt":
		return event{moment: promptsOver, subagent: in.AgentID}
	}
	return event{}
}

// codexPermission is the tool call in in, and what the operator is told of it
// when it asks for a permission. Only PermissionRequest has why the agent asks
// and what for, and neither hook of one call names the other's.
func codexPermission(in claudeInput) (call toolCall, text string, cut bool) {
	call = toolCall{tool: in.Tool, does: in.Tool + " " + string(in.ToolInput)}
	var fields map[string]json.RawMessage
	if json.Unmarshal(in.ToolInput, &fields) != nil {
		text, cut = permissionInput(in)
		return call, in.Tool + ": " + text, cut
	}
	var why, command string
	_ = json.Unmarshal(fields["description"], &why)
	_ = json.Unmarshal(fields["command"], &command)
	delete(fields, "description")
	delete(fields, "sandbox_permissions")
	var rest bytes.Buffer
	if inbox.WriteJSON(&rest, fields) == nil {
		in.ToolInput = bytes.TrimSpace(rest.Bytes())
	}
	call.does = cmp.Or(command, in.Tool+" "+string(in.ToolInput))
	text, cut = permissionInput(in)
	text = in.Tool + ": " + text
	if why != "" {
		text += "\n\n" + why
	}
	return call, text, cut
}

// codexSettled reports whether the operator answered w: Codex runs the command
// they allowed, or writes to a subagent's transcript that they refused its prompt, for which it
// runs no hook (observed with Codex 0.180.0).
func codexSettled(env Env, pid int, w watched) bool {
	return runs(env, pid, w) || w.Subagent != "" && codexAborted(w.transcript, w.at)
}

// runs reports whether the harness runs the command that w is for, and did not
// before w showed.
func runs(env Env, pid int, w watched) bool {
	return slices.ContainsFunc(running(env, pid, w.Call), func(p int) bool { return !slices.Contains(w.ran, p) })
}

// running are the processes that run command for the harness with pid, which has
// it as an argument of one that it starts (observed with Codex 0.180.0 and
// Antigravity CLI 1.6.4).
func running(env Env, pid int, command string) []int {
	if command == "" {
		return nil
	}
	return slices.DeleteFunc(env.Children(pid), func(child int) bool { return !slices.Contains(env.Args(child), command) })
}

// codexAborted reports whether the transcript at path ends the turn with id as
// aborted.
func codexAborted(path, turn string) bool {
	return hasLine(path, `"turn_aborted"`, func(entry struct {
		Payload struct {
			Type string `json:"type"`
			Turn string `json:"turn_id"`
		} `json:"payload"`
	}) bool {
		return entry.Payload.Type == "turn_aborted" && entry.Payload.Turn == turn
	})
}

// hasLine reports whether is holds for a line at the end of the transcript at
// path, of those with text in them.
func hasLine[T any](path, text string, is func(T) bool) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	if fi, err := f.Stat(); err == nil && fi.Size() > tailStart {
		if _, err := f.Seek(-tailStart, io.SeekEnd); err != nil {
			return false
		}
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return false
	}
	for line := range bytes.Lines(data) {
		var entry T
		if bytes.Contains(line, []byte(text)) && json.Unmarshal(line, &entry) == nil && is(entry) {
			return true
		}
	}
	return false
}

// agyPrint matches the flags with which Antigravity CLI answers one prompt and
// ends. Neither its hooks' input nor their environment says so.
var agyPrint = regexp.MustCompile(`^--?(p|print|prompt)(=.*)?$`)

// agyAskTool is the tool with which Antigravity's agent asks questions.
const agyAskTool = "ask_question"

// agyQuickTools are the tools that take no time once they are allowed, and
// agyRunTool the one that runs a command, for which it starts a process. Of any
// other tool, crook couldn't tell whether it runs or waits for a permission: the
// hooks before and after a call run whether or not it needs one.
var agyQuickTools = []string{"read_file", "write_file", "edit_file"}

const agyRunTool = "run_command"

var agyTools = strings.Join(append([]string{agyAskTool, agyRunTool}, agyQuickTools...), "|")

// agyPermission is the tool call that the call of the tool name with args is, and
// what the operator is told of the permission for it.
func agyPermission(id, name string, args json.RawMessage) (call toolCall, text string, cut bool) {
	var in struct {
		Command string `json:"CommandLine"`
		Path    string `json:"Path"`
	}
	_ = json.Unmarshal(args, &in)
	call = toolCall{tool: name, id: id, does: cmp.Or(in.Command, name+" "+string(args))}
	text, cut = shortened(cmp.Or(in.Command, in.Path, string(args)))
	return call, name + ": " + text, cut
}

// agySettled reports whether the call of w runs or is over: Antigravity writes the
// step that a call is to its transcript once it is done or was refused, and
// runs no hook when the operator refuses it (observed with 1.6.4).
func agySettled(env Env, pid int, w watched) bool {
	return runs(env, pid, w) || hasLine(w.transcript, `"step_index"`, func(step struct {
		Index *int `json:"step_index"`
	}) bool {
		return step.Index != nil && strconv.Itoa(*step.Index) == w.at
	})
}

var antigravity = Harness{
	Name: "agy", App: "antigravity",
	Hooks:   []Hook{{Event: "SessionStart"}, {Event: "PreInvocation"}, {Event: "PreToolUse", Matcher: agyTools}, {Event: "PostToolUse", Matcher: agyTools}, {Event: "Stop"}},
	silent:  true,
	settled: agySettled,
	unattended: func(s session) bool {
		return slices.ContainsFunc(s.env.Args(s.pid), func(arg string) bool { return agyPrint.MatchString(arg) })
	},
	output: func(w io.Writer, o sessionOutput) error {
		type message struct {
			Text string `json:"systemMessage"`
		}
		type step struct {
			Message message `json:"systemMessage"`
		}
		return inbox.WriteJSON(w, struct {
			Steps []step `json:"injectSteps"`
		}{[]step{{message{o.instruction}}}})
	},
	read: func(input []byte) (event, error) {
		var in struct {
			Event        string `json:"hookEventName"`
			Conversation string `json:"conversationId"`
			// Root is another conversation's in a dispatched agent.
			Root string `json:"rootConversationId"`
			// Invocation counts the turn's model calls.
			Invocation *int   `json:"invocationNum"`
			Transcript string `json:"transcriptPath"`
			Folder     string `json:"cwd"`
			Prompt     string `json:"lastUserInput"`
			Step       int    `json:"stepIdx"`
			Call       struct {
				ID   string          `json:"id"`
				Name string          `json:"name"`
				Args json.RawMessage `json:"args"`
			} `json:"toolCall"`
		}
		if err := json.Unmarshal(input, &in); err != nil || in.Root != "" && in.Root != in.Conversation {
			return event{}, err
		}
		session := sessionOf(in.Conversation, in.Folder, in.Transcript)
		switch in.Event {
		case "SessionStart":
			return event{instruct: true}, nil
		case "PreInvocation":
			if in.Invocation != nil && *in.Invocation == 0 {
				return event{moment: turnStarted, session: session, message: in.Prompt}, nil
			}
		case "PreToolUse":
			if in.Call.Name == agyAskTool {
				prompt, err := agyPrompt(in.Call.ID, in.Call.Args)
				if err != nil {
					return event{}, err
				}
				return event{moment: promptShown, session: session, prompt: prompt, at: strconv.Itoa(in.Step)}, nil
			}
			if in.Call.Name == agyRunTool || slices.Contains(agyQuickTools, in.Call.Name) {
				e := event{moment: promptAsked, session: session, unsure: true, at: strconv.Itoa(in.Step)}
				e.call, e.permission, e.cut = agyPermission(in.Call.ID, in.Call.Name, in.Call.Args)
				return e, nil
			}
		case "PostToolUse":
			// It runs also for questions the operator skipped.
			return event{moment: promptsOver, session: session, call: toolCall{tool: in.Call.Name, id: in.Call.ID}}, nil
		case "Stop":
			message, err := lastResponse(in.Transcript)
			e := event{moment: turnStopped}
			if message != "" {
				e = endedOn(message)
			}
			e.session = session
			return e, err
		}
		return event{}, nil
	},
}

// agyPrompt is the prompt that the agyAskTool call with id and args shows.
func agyPrompt(id string, args json.RawMessage) (*inbox.Prompt, error) {
	var call struct {
		Questions []struct {
			Question    string   `json:"question"`
			Options     []string `json:"options"`
			MultiSelect bool     `json:"is_multi_select"`
		} `json:"questions"`
	}
	if err := json.Unmarshal(args, &call); err != nil {
		return nil, fmt.Errorf("%s's input: %w", agyAskTool, err)
	}
	p := &inbox.Prompt{ID: id}
	for _, q := range call.Questions {
		out := inbox.PromptQuestion{Text: q.Question, Options: []inbox.Option{}, MultiSelect: q.MultiSelect}
		for _, label := range q.Options {
			out.Options = append(out.Options, inbox.Option{Label: label})
		}
		p.Questions = append(p.Questions, out)
	}
	return p, nil
}

// lastResponse is the final response that Antigravity's transcript at path
// ends on, one that calls no tool, or "" when it ends on anything else, as
// after a compaction or a turn cancelled in a tool call.
func lastResponse(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	data = bytes.TrimSuffix(data, []byte("\n"))
	var step struct {
		Source  string            `json:"source"`
		Type    string            `json:"type"`
		Status  string            `json:"status"`
		Calls   []json.RawMessage `json:"tool_calls"`
		Content string            `json:"content"`
	}
	if err := json.Unmarshal(data[bytes.LastIndexByte(data, '\n')+1:], &step); err != nil {
		return "", errors.New("the transcript's last step cannot be read")
	}
	if step.Source != "MODEL" || step.Type != "PLANNER_RESPONSE" || step.Status != "DONE" || len(step.Calls) != 0 {
		return "", nil
	}
	return step.Content, nil
}

// openCodeInput is what crook's own plugin for OpenCode sends
// (core/setup/opencode), which reports only the root session a window shows.
type openCodeInput struct {
	// Moment is turn-start, turn-end, turn-failed, session-start or prompts, or
	// empty.
	Moment string `json:"moment"`
	// Message is the final message of a turn that ended, empty for one that
	// ended with none, or what the error says that failed it.
	Message string `json:"message"`
	// Prompt is what the operator started the turn with.
	Prompt string `json:"prompt"`
	// Session is the one the window shows, with OpenCode's title of it.
	Session *struct {
		ID     string `json:"id"`
		Folder string `json:"folder"`
		Title  string `json:"title"`
	} `json:"session"`
	// Instruct asks for the instruction, which the plugin's part in OpenCode's
	// server gives each root session.
	Instruct bool `json:"instruct"`
	// Prompts are, at prompts, all that were left waiting for a while.
	Prompts []openCodePrompt `json:"prompts"`
	// Window is the socket on which the window takes answers, or empty, and End
	// what it calls the end of the turn.
	Window string `json:"window"`
	End    string `json:"end"`
}

// openCodePrompt is a permission, by its action and the resources that is for,
// or a prompt of questions.
type openCodePrompt struct {
	ID        string   `json:"id"`
	Subagent  string   `json:"subagent"`
	Action    string   `json:"action"`
	Resources []string `json:"resources"`
	// Input is that of the tool call that asks for the permission, or Patch what it
	// would change in files, where that and the resources are all it is for.
	Input     json.RawMessage `json:"input"`
	Patch     string          `json:"patch"`
	Questions []struct {
		Text     string   `json:"text"`
		Header   string   `json:"header"`
		Multiple bool     `json:"multiple"`
		Options  []string `json:"options"`
		// Descriptions are those of the options, in the same order.
		Descriptions []string `json:"descriptions"`
	} `json:"questions"`
	// Answerable is whether the window takes an answer to it.
	Answerable bool `json:"answerable"`
}

// asks is what the permission p is for.
func (p openCodePrompt) asks() string {
	parts := slices.Clone(p.Resources)
	if p.Patch != "" {
		parts = append(parts, p.Patch)
	} else if len(p.Input) > 0 {
		parts = append(parts, inputText(p.Input))
	}
	return strings.Join(parts, "\n")
}

// hides reports whether text has a character that can hide or reorder others as
// it is shown.
func hides(text string) bool {
	return strings.ContainsFunc(text, func(r rune) bool { return r != '\n' && r != '\t' && unicode.In(r, unicode.Cc, unicode.Cf) })
}

// waiting is p as the agent's record has it, with its questions apart when it is
// to be answered in window. That listens unless the listener it returns is nil:
// nobody can allow what they can't read whole.
func (p openCodePrompt) waiting(window string) (store.Waiting, *store.Listener) {
	w := store.Waiting{ID: p.ID, Subagent: p.Subagent, Text: question, Shown: true}
	answered := window != "" && p.Answerable
	if p.Action != "" {
		cut := false
		w.Text, cut = shortened(p.asks())
		w.Text = p.Action + ": " + w.Text
		answered = answered && !cut && !hides(w.Text)
	} else if answered {
		w.Text = ""
		for _, q := range p.Questions {
			out := store.Question{Text: q.Text, Header: q.Header, Options: []store.Option{}, MultiSelect: q.Multiple}
			if w.Subagent != "" {
				out.Text = forSubagent + out.Text
			}
			for i, label := range q.Options {
				o := store.Option{Label: label}
				if i < len(q.Descriptions) {
					o.Description = q.Descriptions[i]
				}
				out.Options = append(out.Options, o)
			}
			w.Questions = append(w.Questions, out)
		}
	} else if len(p.Questions) > 0 {
		var asked []string
		for _, q := range p.Questions {
			for _, o := range q.Options {
				q.Text += "\n- " + o
			}
			asked = append(asked, q.Text)
		}
		w.Text = strings.Join(asked, "\n\n")
	}
	if w.Subagent != "" && w.Text != "" {
		w.Text = forSubagent + w.Text
	}
	if !answered {
		return w, nil
	}
	return w, &store.Listener{ID: p.ID, Window: window, Key: p.ID}
}

var openCode = Harness{
	Name: "opencode", App: "opencode",
	output: plainText,
	read: func(input []byte) (event, error) {
		var in openCodeInput
		if err := json.Unmarshal(input, &in); err != nil {
			return event{}, err
		}
		e := event{}
		switch in.Moment {
		case "turn-start":
			e.moment = turnStarted
		case "turn-end":
			e.moment = turnStopped
			if in.Message != "" {
				e = endedOn(in.Message)
			}
			e.awaitsReply = in.Window != "" && in.End != ""
			e.listener = store.Listener{Window: in.Window, Key: in.End}
		case "turn-failed":
			e.moment, e.failure = turnFailed, in.Message
		case "session-start":
			e.moment = sessionStarted
		case "prompts":
			e.moment = promptsAre
			for _, p := range in.Prompts {
				w, l := p.waiting(in.Window)
				e.waiting = append(e.waiting, w)
				if l != nil {
					e.listening = append(e.listening, *l)
				}
			}
			return e, nil
		}
		if in.Session != nil {
			e.session, e.title = sessionOf(in.Session.ID, in.Session.Folder, ""), in.Session.Title
		}
		// A window can open on a session with turns.
		e.settle, e.skips = true, true
		e.message, e.instruct = in.Prompt, in.Instruct
		return e, nil
	},
}
