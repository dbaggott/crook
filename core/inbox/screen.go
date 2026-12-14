package inbox

import "strings"

// harness is what the inbox knows of how one agent harness draws its
// screen.
type harness struct {
	// output removes the interface the harness draws below the agent's
	// output. Nil keeps every line.
	output func(lines []string) []string
	// picker is how the harness draws a picker. Nil reads none.
	picker *pickerLayout
}

// harnesses is keyed by the app an agent's status names. A harness not
// listed keeps every line and has no picker read.
var harnesses = map[string]harness{
	"claude-code": {output: claudeCodeOutput, picker: &claudeCodePicker},
	"codex":       {picker: &codexPicker},
	"antigravity": {picker: &antigravityPicker},
	"opencode":    {picker: &openCodePicker},
}

// ReadsPickers reports whether the inbox reads the pickers of an app's
// harness.
func ReadsPickers(app string) bool { return harnesses[app].picker != nil }

// ReadPicker returns the single-select picker at the bottom of a blocked
// agent's screen, or false when its harness has no picker reader or the
// screen shows no picker the reader recognises.
func ReadPicker(app, screen string) (Picker, bool) {
	l := harnesses[app].picker
	if l == nil {
		return Picker{}, false
	}
	return l.read(screen)
}

// AgentOutput returns the screen text with the interface the agent's harness
// draws below its output removed, or the text unchanged for a harness it
// does not know.
func AgentOutput(app, text string) string {
	trim := harnesses[app].output
	if trim == nil {
		return text
	}
	return strings.Join(trim(strings.Split(text, "\n")), "\n")
}

// claudeCodeOutput cuts Claude Code's screen at the top rule of its input
// box (a line of ─ whose next line is the ❯ prompt), which drops the box and
// the footer under it, then drops what Claude Code draws between the
// transcript and the box: blank lines, the turn's "✻ … for 5s" line, the
// [-] marker, and status lines, which start at the left edge where every
// transcript line but a ⏺ entry is indented. A screen without the input box
// is left whole, since what is on it is not known.
func claudeCodeOutput(lines []string) []string {
	box := -1
	for i := len(lines) - 2; i >= 0; i-- {
		if isRule(lines[i]) && strings.HasPrefix(strings.TrimSpace(lines[i+1]), "❯") {
			box = i
			break
		}
	}
	if box < 0 {
		return lines
	}
	end := box
	for end > 0 && isClaudeCodeChrome(lines[end-1]) {
		end--
	}
	return lines[:end]
}

func isRule(line string) bool {
	line = strings.TrimSpace(line)
	return line != "" && strings.Trim(line, "─") == ""
}

func isClaudeCodeChrome(line string) bool {
	trimmed := strings.TrimSpace(line)
	switch {
	case trimmed == "", trimmed == "[-]", trimmed == "[+]", strings.HasPrefix(trimmed, "✻"):
		return true
	case strings.HasPrefix(line, " "), strings.HasPrefix(line, "⏺"):
		return false
	}
	return true
}
