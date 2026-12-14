package inbox

import "strings"

// pickers is how each agent harness draws a picker, keyed by the app an
// agent's status names. A harness not listed has no picker read.
var pickers = map[string]*pickerLayout{
	"claude-code": &claudeCodePicker,
	"codex":       &codexPicker,
	"antigravity": &antigravityPicker,
	"opencode":    &openCodePicker,
}

// ReadsPickers reports whether the inbox reads the pickers of an app's
// harness.
func ReadsPickers(app string) bool { return pickers[app] != nil }

// ReadPicker returns the single-select picker at the bottom of a blocked
// agent's screen, or false when its harness has no picker reader or the
// screen shows no picker the reader recognises.
func ReadPicker(app, screen string) (Picker, bool) {
	l := pickers[app]
	if l == nil {
		return Picker{}, false
	}
	return l.read(screen)
}

func isRule(line string) bool {
	line = strings.TrimSpace(line)
	return line != "" && strings.Trim(line, "─") == ""
}
