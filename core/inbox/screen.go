package inbox

import "strings"

// ReadPicker returns the single-select picker at the bottom of a blocked
// agent's screen, or false when its harness has no picker reader or the
// screen shows no picker the reader recognises.
func ReadPicker(app, screen string) (Picker, bool) {
	l := harnessOf(app).picker()
	if l == nil {
		return Picker{}, false
	}
	return l.read(screen)
}

func isRule(line string) bool {
	line = strings.TrimSpace(line)
	return line != "" && strings.Trim(line, "─") == ""
}
