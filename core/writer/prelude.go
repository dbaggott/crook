package writer

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dbaggott/crook/core/inbox"
)

// PreludeCommand is the subcommand of crook that reads, in a process of its own,
// what an agent said before a prompt. Claude Code writes that to its transcript
// only a moment after the prompt's hooks start (about 0.1 s, observed with
// 2.1.358), and once after they had ended, so no hook can wait for it.
const PreludeCommand = "read-prelude"

const (
	preludePoll    = 50 * time.Millisecond
	preludeTimeout = 10 * time.Second
)

// toolCall is a call of a tool: the tool's name, its id, or empty where a hook
// doesn't give it, and there what the call does, such as its command.
type toolCall struct{ tool, id, does string }

// said is what the agent said in the turn whose end is the session's event, and
// whether that is known to be all of it.
func (s session) said() (said string, all bool, err error) {
	e := s.event
	if e.moment != turnEnded || e.final == "" || s.harness.said == nil || e.session == nil || e.session.Transcript == "" {
		return e.final, false, nil
	}
	said, all, err = s.harness.said(e.session.Transcript, nil)
	if err != nil || !all {
		return e.final, false, err
	}
	// The transcript may have the final message already.
	if strings.HasSuffix(said, strings.TrimSpace(e.final)) {
		return said, true, nil
	}
	return strings.TrimSpace(said + "\n\n" + e.final), true, nil
}

// readPrelude has crook read what the agent r said before the prompt with id,
// which the session's event is about to show.
func (s session) readPrelude(r inbox.Reporter, id string) error {
	e := s.event
	if s.harness.said == nil {
		return nil
	}
	if err := s.env.Inbox.PromptShows(r, id, e.subagent); err != nil {
		return err
	}
	// A subagent's words are in a transcript of its own.
	if e.subagent != "" || e.session == nil || e.session.Transcript == "" {
		return nil
	}
	return s.env.Detach(PreludeCommand, s.harness.Name, strconv.Itoa(s.pid), id, e.session.Transcript, e.call.tool, e.call.id)
}

// ReadPrelude waits until the transcript has the tool call that shows a prompt,
// and tells crook what the agent said before it. args are readPrelude's.
func ReadPrelude(ctx context.Context, env Env, args []string) error {
	if len(args) != 6 {
		return errors.New("want a harness, its pid, a prompt, a transcript, a tool and its call's id")
	}
	i := slices.IndexFunc(Harnesses, func(h Harness) bool { return h.Name == args[0] && h.said != nil })
	if i < 0 {
		return fmt.Errorf("no transcript of harness %q can be read", args[0])
	}
	pid, err := strconv.Atoi(args[1])
	if err != nil {
		return fmt.Errorf("the harness's pid: %w", err)
	}
	id, transcript, before := args[2], args[3], &toolCall{tool: args[4], id: args[5]}
	lives, seen := env.Lives(pid), int64(-1)
	for deadline := time.Now().Add(preludeTimeout); time.Now().Before(deadline) && lives(); time.Sleep(preludePoll) {
		fi, err := os.Stat(transcript)
		if err != nil || fi.Size() == seen {
			continue
		}
		seen = fi.Size()
		said, all, err := Harnesses[i].said(transcript, before)
		if err != nil {
			return err
		}
		if !all {
			continue
		}
		r, err := env.Inbox.Reporter(ctx, env.Agent(pid), "")
		if r.Name() == "" {
			return err
		}
		return env.Inbox.PromptExplained(ctx, r, id, said)
	}
	return nil
}

// How much of a transcript's end is read at first, and at most: a long turn's
// tool results can be many megabytes.
const (
	tailStart = 1 << 20
	tailLimit = 1 << 26
)

// claudeSaid is Claude Code's said.
func claudeSaid(path string, before *toolCall) (string, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", false, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", false, err
	}
	for length := int64(tailStart); ; length *= 4 {
		from := max(0, fi.Size()-length)
		data := make([]byte, fi.Size()-from)
		if _, err := f.ReadAt(data, from); err != nil {
			return "", false, err
		}
		if from > 0 {
			// It starts within a line.
			_, data, _ = bytes.Cut(data, []byte("\n"))
		}
		t := claudeTail{}
		if err := t.read(data); err != nil {
			return "", false, err
		}
		if t.spoken {
			said, ok := t.before(before)
			return strings.Join(said, "\n\n"), ok, nil
		}
		if from == 0 || length >= tailLimit {
			return "", false, nil
		}
	}
}

// claudeTail is what the end of a Claude Code transcript holds since the
// operator last sent a message or answered a picker.
type claudeTail struct {
	// spoken is whether they did in it.
	spoken bool
	said   []string
	// open are the tool calls with no result yet.
	open []openCall
}

// openCall is a call, and how much had been said before it.
type openCall struct {
	toolCall
	said int
}

// crookReply matches the start of a reply through crook, the operator's or their
// assistant's, which
// Claude Code takes from the hook that awaits it as it does a task's
// notification (observed with 2.1.357).
var crookReply = regexp.MustCompile(`^<task-notification>\s*<summary>Stop hook feedback</summary>\s*</task-notification>\s*` +
	`<system-reminder>\s*Stop hook blocking error from command "Stop": ` + `(?:` + regexp.QuoteMeta(strings.TrimSpace(replyIntro)) + `|` + regexp.QuoteMeta(strings.TrimSpace(inbox.AssistantIntro)) + `)`)

// answered has what was said until now count no more, since the operator sent a
// message or answered a picker after it. Calls made before that can still wait.
// What read doesn't know as such is none: it is better to show words they
// answered than to hide some they haven't read. A permission they denied is none
// either, since one they allowed leaves no trace.
func (t *claudeTail) answered() {
	t.spoken, t.said = true, nil
	for i := range t.open {
		t.open[i].said = 0
	}
}

// tailLines are in the lines that claudeTail reads: a quick look, since the
// others can be long.
var tailLines = [][]byte{[]byte(`"user"`), []byte(`"assistant"`), []byte(`"queued_command"`)}

// origin is where Claude Code says that a message came from.
type origin struct {
	Kind string `json:"kind"`
}

// operator reports whether that may be the operator: nothing is said of what
// they type at some places, such as a command.
func (o origin) operator() bool { return o.Kind == "" || o.Kind == "human" }

// read reads the transcript's whole lines in data. A line is a message or part
// of one, or a record of another kind.
func (t *claudeTail) read(data []byte) error {
	data = data[:bytes.LastIndexByte(data, '\n')+1]
	for line := range bytes.Lines(data) {
		var l struct {
			Type string `json:"type"`
			// Meta marks what the harness put in, Summary a compaction's, and
			// Sidechain a subagent's.
			Meta      bool   `json:"isMeta"`
			Summary   bool   `json:"isCompactSummary"`
			Sidechain bool   `json:"isSidechain"`
			Origin    origin `json:"origin"`
			// Attachment is what was put in while a turn ran.
			Attachment struct {
				Type   string `json:"type"`
				Mode   string `json:"commandMode"`
				Origin origin `json:"origin"`
			} `json:"attachment"`
			Message struct {
				Model   string          `json:"model"`
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if !slices.ContainsFunc(tailLines, func(mark []byte) bool { return bytes.Contains(line, mark) }) {
			continue
		}
		if err := json.Unmarshal(line, &l); err != nil {
			return fmt.Errorf("a line of the transcript: %w", err)
		}
		if a := l.Attachment; l.Type == "attachment" && a.Type == "queued_command" && a.Mode == "prompt" && a.Origin.operator() && !l.Sidechain {
			t.answered()
			continue
		}
		if l.Sidechain || l.Type != "user" && l.Type != "assistant" {
			continue
		}
		var blocks []struct {
			Type  string `json:"type"`
			Text  string `json:"text"`
			ID    string `json:"id"`
			Name  string `json:"name"`
			Of    string `json:"tool_use_id"`
			Error bool   `json:"is_error"`
		}
		// The content is text alone where the operator typed no more than that.
		if err := json.Unmarshal(l.Message.Content, &blocks); err != nil && l.Type == "assistant" {
			return fmt.Errorf("a message of the transcript: %w", err)
		}
		results := false
		for _, b := range blocks {
			switch b.Type {
			case "text":
				// The harness's own words, such as an error, are from no model.
				if text := strings.TrimSpace(b.Text); l.Type == "assistant" && text != "" && l.Message.Model != "<synthetic>" {
					t.said = append(t.said, text)
				}
			case "tool_use":
				t.open = append(t.open, openCall{toolCall{tool: b.Name, id: b.ID}, len(t.said)})
			case "tool_result":
				results = true
				i := slices.IndexFunc(t.open, func(c openCall) bool { return c.id == b.Of })
				if i < 0 {
					continue
				}
				picked := t.open[i].tool == askTool && !b.Error
				t.open = slices.Delete(t.open, i, i+1)
				if picked {
					t.answered()
				}
			}
		}
		var text string
		_ = json.Unmarshal(l.Message.Content, &text)
		typed := l.Origin.operator() && !strings.HasPrefix(text, taskNotification)
		if l.Type == "user" && !results && !l.Meta && !l.Summary && (typed || crookReply.MatchString(text)) {
			t.open = nil
			t.answered()
		}
	}
	return nil
}

// before is what was said before c, or all for none, and whether c is there.
func (t *claudeTail) before(c *toolCall) ([]string, bool) {
	if c == nil {
		return t.said, true
	}
	for _, o := range slices.Backward(t.open) {
		if o.id == cmp.Or(c.id, o.id) && o.tool == c.tool {
			return t.said[:o.said], true
		}
	}
	return nil, false
}
