package writer

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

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
	// Tool, on a hook that runs before a tool, is the tool's name.
	Tool string
}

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
)

// event is a harness's hook event, as every harness's is read.
type event struct {
	moment moment
	// asks are those of a turn that ended.
	asks []inbox.ReportAsk
	// prompt is the one about to be shown.
	prompt *inbox.Prompt
	// session is the session it is of, when the hook names one.
	session *store.Session
	// settle is whether an integration may not know the agent yet.
	settle bool
	// byAgent marks a turn that the agent's own background work started, such
	// as a task's notification, and not the operator.
	byAgent bool
	// instruct is whether the agent is to be told how to end a turn.
	instruct bool
	// startup marks a session's start that is a new session, not one cleared,
	// resumed, compacted or forked.
	startup bool
}

// endedOn is the end of a turn whose final message is message.
func endedOn(message string) event {
	asks, ok := closingAsks(message)
	if !ok {
		return event{}
	}
	return event{moment: turnEnded, asks: asks}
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
	// AgentID is a subagent's, and empty in the main session.
	AgentID string `json:"agent_id"`
	Source  string `json:"source"`
	// Prompt is what started a turn: the operator's message, or what the
	// harness sends in their place.
	Prompt string `json:"prompt"`
	// Message is the turn's final message, or at StopFailure the error as
	// shown, whose kind Error is.
	Message   string          `json:"last_assistant_message"`
	Error     string          `json:"error"`
	Tool      string          `json:"tool_name"`
	ToolUseID string          `json:"tool_use_id"`
	ToolInput json.RawMessage `json:"tool_input"`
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
// background task the agent started ends. Its UserPromptSubmit hook runs for
// it, and for a message the operator types while a turn runs.
const taskNotification = "<task-notification>"

var claudeCode = Harness{
	Name: "claude", App: "claude-code",
	Hooks: []Hook{
		{Event: "SessionStart"}, {Event: "UserPromptSubmit"}, {Event: "Stop"}, {Event: "StopFailure"},
		{Event: "PreToolUse", Tool: askTool},
	},
	output: plainText,
	read: func(input []byte) (event, error) {
		var in claudeInput
		if err := json.Unmarshal(input, &in); err != nil || in.AgentID != "" {
			return event{}, err
		}
		return in.of(claudeEvent(in))
	},
}

func claudeEvent(in claudeInput) (event, error) {
	switch in.Event {
	case "SessionStart":
		return sessionFrom(in.Source), nil
	case "UserPromptSubmit":
		return event{moment: turnStarted, byAgent: strings.HasPrefix(in.Prompt, taskNotification)}, nil
	case "Stop":
		return endedOn(in.Message), nil
	case "StopFailure":
		if in.Error == "rate_limit" {
			return event{moment: turnEnded, asks: []inbox.ReportAsk{limitedAsk(in.Message)}}, nil
		}
	case "PreToolUse":
		if in.Tool == askTool {
			return claudePrompt(in)
		}
	}
	return event{}, nil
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
	return event{moment: promptShown, prompt: p}, nil
}

var codex = Harness{
	Name: "codex", App: "codex",
	Hooks: []Hook{{Event: "SessionStart"}, {Event: "UserPromptSubmit"}, {Event: "Stop"}},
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
	// By default Codex runs every session's hooks in its daemon.
	sharedFix: "codex --no-daemon",
	read: func(input []byte) (event, error) {
		var in claudeInput
		if err := json.Unmarshal(input, &in); err != nil || in.AgentID != "" {
			return event{}, err
		}
		return in.of(codexEvent(in), nil)
	},
}

func codexEvent(in claudeInput) event {
	switch in.Event {
	case "SessionStart":
		return sessionFrom(in.Source)
	case "UserPromptSubmit":
		return event{moment: turnStarted}
	case "Stop":
		// A turn that ends on Codex's question tool has no final message:
		// it declared nothing, which does not say that nothing is owed.
		if in.Message != "" {
			return endedOn(in.Message)
		}
	}
	return event{}
}

var antigravity = Harness{
	Name: "agy", App: "antigravity",
	Hooks: []Hook{{Event: "SessionStart"}, {Event: "PreInvocation"}, {Event: "Stop"}},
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
		}
		if err := json.Unmarshal(input, &in); err != nil || in.Root != "" && in.Root != in.Conversation {
			return event{}, err
		}
		switch in.Event {
		case "SessionStart":
			return event{instruct: true}, nil
		case "PreInvocation":
			if in.Invocation != nil && *in.Invocation == 0 {
				return event{moment: turnStarted, session: sessionOf(in.Conversation, "", in.Transcript)}, nil
			}
		case "Stop":
			message, err := lastResponse(in.Transcript)
			if err != nil || message == "" {
				return event{}, err
			}
			e := endedOn(message)
			e.session = sessionOf(in.Conversation, "", in.Transcript)
			return e, nil
		}
		return event{}, nil
	},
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
	// Moment is turn-start, turn-end or session-start, or empty.
	Moment string `json:"moment"`
	// Message is the final message of a turn that ended.
	Message string `json:"message"`
	// Instruct asks for the instruction, which the plugin's part in OpenCode's
	// server gives each root session.
	Instruct bool `json:"instruct"`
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
			if in.Message == "" {
				break
			}
			e = endedOn(in.Message)
			if e.moment == noMoment {
				// The last report may be another session's, so it can't be left as it is.
				e.moment = turnStarted
			}
		case "session-start":
			e.moment = sessionStarted
		}
		// A window can open on a session with turns.
		e.settle, e.instruct = true, in.Instruct
		return e, nil
	},
}
