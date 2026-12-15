package inbox

import (
	"regexp"
	"strconv"
	"strings"
)

// Picker is a single-select picker a harness draws on a blocked agent's
// screen.
type Picker struct {
	// Question is the text the harness draws above the options.
	Question string
	// Options are the options a button can answer, in order.
	Options []PickerOption
	// Digest names this exact picker: its question and every option it
	// draws, those without a button included.
	Digest string
}

// PickerOption is one option of a picker.
type PickerOption struct {
	// Number is the number the harness draws before the option.
	Number int
	Label  string
	// Keys are the key names `hc keys` presses to select the option.
	Keys []string
}

// pickerLayout is how a harness draws a numbered picker. Every harness the
// inbox knows selects an option by pressing its number, wherever the cursor
// is, so an option's keys are its number alone and never screen text.
type pickerLayout struct {
	// line turns one screen line into the harness's own text, such as by
	// dropping a frame drawn around it. Nil keeps the line.
	line func(string) string
	// footer reports whether the screen's last non-blank line is the hint
	// line the harness draws under a picker. A picker is only read there.
	footer func(last string) bool
	// cursor is the glyph that marks the selected option.
	cursor string
	// top reports whether a line is the top of the picker's question. A run
	// of blank lines is a top too.
	top func(line string) bool
	// labels turns the options' texts into their labels. Nil keeps them.
	labels func(texts []string) []string
	// noButton reports whether an option gets no button: one that types an
	// answer, or one that leaves the picker without answering it.
	noButton func(label string) bool
}

// pickerScan is how far above the footer a picker's first option may be.
const pickerScan = 40

// blankTop is how many blank lines in a row end a picker's question.
const blankTop = 3

var optionLine = regexp.MustCompile(`^(\d+)\. (.+)$`)

// multiSelectBox is the check box a multi-select picker draws before each
// option.
var multiSelectBox = regexp.MustCompile(`^\[.\] `)

// read finds the picker at the bottom of a screen: numbered options 1 to n
// above the footer, with the question above them. It reports false for any
// other screen, including a multi-select picker, which one press cannot
// answer.
func (l pickerLayout) read(screen string) (Picker, bool) {
	lines := strings.Split(screen, "\n")
	for i, line := range lines {
		if l.line != nil {
			line = l.line(line)
		}
		lines[i] = strings.TrimRight(line, " \t")
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 0 || !l.footer(strings.TrimSpace(lines[len(lines)-1])) {
		return Picker{}, false
	}
	footer := len(lines) - 1

	first := -1
	for i := footer - 1; i >= 0 && i >= footer-pickerScan; i-- {
		if n, _, ok := l.option(lines[i]); ok && n == 1 {
			first = i
			break
		}
	}
	if first < 0 {
		return Picker{}, false
	}

	var labels []string
	for _, line := range lines[first:footer] {
		n, text, ok := l.option(line)
		if !ok {
			continue
		}
		if n != len(labels)+1 || n > 9 || multiSelectBox.MatchString(text) {
			return Picker{}, false
		}
		labels = append(labels, text)
	}
	if len(labels) < 2 {
		return Picker{}, false
	}
	if l.labels != nil {
		labels = l.labels(labels)
	}

	var question []string
	blank := 0
	for i := first - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			if blank++; blank == blankTop {
				break
			}
			continue
		}
		blank = 0
		if l.top(line) {
			break
		}
		if isRule(line) || strings.Trim(line, "╌") == "" {
			continue
		}
		question = append([]string{line}, question...)
	}

	p := Picker{Question: strings.Join(question, "\n")}
	p.Digest = digest(append([]string{p.Question}, labels...)...)
	for i, label := range labels {
		if l.noButton != nil && l.noButton(label) {
			continue
		}
		n := i + 1
		p.Options = append(p.Options, PickerOption{Number: n, Label: label, Keys: []string{strconv.Itoa(n)}})
	}
	if len(p.Options) == 0 {
		return Picker{}, false
	}
	return p, true
}

// option parses an option line: its number and text, after the cursor if
// the line has it.
func (l pickerLayout) option(line string) (int, string, bool) {
	line = strings.TrimSpace(line)
	if l.cursor != "" {
		if rest, ok := strings.CutPrefix(line, l.cursor); ok {
			line = strings.TrimSpace(rest)
		}
	}
	m := optionLine.FindStringSubmatch(line)
	if m == nil {
		return 0, "", false
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return 0, "", false
	}
	return n, strings.TrimSpace(m[2]), true
}

func isLabel(labels ...string) func(string) bool {
	return func(label string) bool {
		for _, l := range labels {
			if label == l {
				return true
			}
		}
		return false
	}
}

// claudeCodePicker is the picker Claude Code draws in place of its input
// box, under a rule, for a question and for a permission prompt alike. Its
// footer says "Esc to cancel", or from 2.1.345 "esc to cancel". From 2.1.345
// it may draw a "│" bar before a question's lines. "Type something." and,
// from 2.1.345, "Type something else" type an answer, and "Chat about this"
// leaves the picker.
var claudeCodePicker = pickerLayout{
	line:     claudeCodeLine,
	footer:   func(last string) bool { return strings.Contains(strings.ToLower(last), "esc to cancel") },
	cursor:   "❯",
	top:      isRule,
	noButton: isLabel("Type something.", "Type something else", "Chat about this"),
}

// claudeCodeLine returns a screen line without the "│" bar Claude Code draws
// before a question's lines.
func claudeCodeLine(line string) string {
	trimmed := strings.TrimLeft(line, " ")
	if rest, ok := strings.CutPrefix(trimmed, "│"); ok {
		return strings.TrimPrefix(rest, " ")
	}
	return line
}

// codexPicker is the picker Codex draws above its footer. Above a question
// it draws a "•" heading.
var codexPicker = pickerLayout{
	footer: func(last string) bool {
		return strings.HasPrefix(last, "Press enter to confirm") || strings.HasPrefix(last, "enter submit")
	},
	cursor:   "›",
	top:      func(line string) bool { return strings.HasPrefix(line, "•") },
	labels:   codexLabels,
	noButton: isLabel("Other"),
}

var codexShortcut = regexp.MustCompile(` \((?:[a-z]|esc)\)$`)

// codexLabels drops the shortcut key Codex draws after each option of a
// permission prompt, as in "Yes, proceed (y)". It drops none unless every
// option has one, so an option a question's author ended in "(b)" keeps it.
func codexLabels(texts []string) []string {
	for _, t := range texts {
		if !codexShortcut.MatchString(t) {
			return texts
		}
	}
	out := make([]string, len(texts))
	for i, t := range texts {
		out[i] = codexShortcut.ReplaceAllString(t, "")
	}
	return out
}

// antigravityPicker is the picker Antigravity CLI draws under a rule, with
// "esc to cancel" as the screen's last line.
var antigravityPicker = pickerLayout{
	footer:   func(last string) bool { return strings.HasPrefix(last, "esc to cancel") },
	cursor:   ">",
	top:      isRule,
	noButton: isLabel("Write-in..."),
}

// openCodePicker is the picker OpenCode draws in its session pane, behind
// a "┃" frame and beside its sidebar. It marks the selected option by color
// alone, and heads a question "Questions".
var openCodePicker = pickerLayout{
	line:     openCodePane,
	footer:   func(last string) bool { return strings.HasPrefix(last, "↑↓ select") },
	top:      isLabel("Questions"),
	noButton: isLabel("Type your own answer"),
}

// openCodeSidebarGap is the run of spaces between OpenCode's session pane
// and its sidebar on the same screen line.
const openCodeSidebarGap = "     "

// openCodePane returns the session pane's text of one OpenCode screen line:
// the line after its "┃" frame, without the sidebar beside it.
func openCodePane(line string) string {
	_, rest, ok := strings.Cut(line, "┃")
	if !ok {
		rest = line
	}
	rest = strings.TrimPrefix(rest, "  ")
	if i := strings.Index(rest, openCodeSidebarGap); i >= 0 {
		rest = rest[:i]
	}
	return rest
}
