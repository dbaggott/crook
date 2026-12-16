package inbox

import (
	"regexp"
	"strconv"
	"strings"
)

// Picker is a single-select picker a harness draws on a blocked agent's
// screen.
type Picker struct {
	// Question is the text the harness draws above the options, with "soon" for
	// the time left when it counts down to the harness answering the picker.
	Question string
	// asked is Question without the sentence that counts down.
	asked string
	// Options are the options a button can answer, in order.
	Options []PickerOption
	// Digest names this exact picker: what it asks and every option it
	// draws, those without a button included.
	Digest string
	// Typing is the number of the option whose text box is open, so that a
	// key pressed goes into the box as text, or 0 when none is.
	Typing int
	// leaveBox is the key name that leaves the open text box for the options.
	leaveBox string
}

// PickerOption is one option of a picker.
type PickerOption struct {
	// Number is the number the harness draws before the option.
	Number int
	Label  string
	// Typed marks an option that types an answer: selecting it opens its text
	// box.
	Typed bool
}

// key is the key name `hc keys` presses to select the option while no text
// box is open: its number, never screen text.
func (o PickerOption) key() string { return strconv.Itoa(o.Number) }

// pickerLayout is how a harness draws a numbered picker. Every harness the
// inbox knows selects an option by pressing its number, except while a text
// box is open, which takes the number as text.
type pickerLayout struct {
	// line turns one screen line into the harness's own text, such as by
	// dropping a frame drawn around it. Nil keeps the line.
	line func(string) string
	// footer reports whether the last non-blank line above any timer is the hint
	// line the harness draws under a picker. A picker is only read there.
	footer func(last string) bool
	// timer matches the line the harness draws below the footer while it counts
	// down to answering the picker itself. Nil means it draws none.
	timer *regexp.Regexp
	// countdown matches the sentence of a question that counts down to the same,
	// with the text before and after the time as its groups. An agent can write
	// that sentence into a command it asks to run, so it matches nothing but a
	// time between them. Nil means the harness has no such sentence.
	countdown *regexp.Regexp
	// cursor is the glyph that marks the selected option.
	cursor string
	// top reports whether a line is the top of the picker's question. A run
	// of blank lines is a top too.
	top func(line string) bool
	// labels turns the options' texts into their labels. Nil keeps them.
	labels func(texts []string) []string
	// typed reports whether an option types an answer.
	typed func(label string) bool
	// leaves reports whether an option leaves the picker without answering
	// it, which gets no button. Nil means none does.
	leaves func(label string) bool
	// box reports whether the option under the cursor, with the given label
	// and the screen lines from below it through the footer, has its text box
	// open, and whether it holds a draft. Nil means the screen does not tell,
	// or that no live run has shown a typed answer to work, and then a typed
	// option gets no button.
	box func(label string, below []string) (open, draft bool)
	// leaveBox is the key name that leaves an open text box for the options.
	leaveBox string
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
// answer. What counts down is not in the digest, so the picker stays the same
// one while the number changes.
func (l pickerLayout) read(screen string) (Picker, bool) {
	lines := strings.Split(screen, "\n")
	for i, line := range lines {
		if l.line != nil {
			line = l.line(line)
		}
		lines[i] = strings.TrimRight(line, " \t")
	}
	lines = trimBlankEnd(lines)
	if n := len(lines); n > 0 && l.timer != nil && l.timer.MatchString(strings.TrimSpace(lines[n-1])) {
		lines = trimBlankEnd(lines[:n-1])
	}
	if len(lines) == 0 || !l.footer(strings.TrimSpace(lines[len(lines)-1])) {
		return Picker{}, false
	}
	footer := len(lines) - 1

	first := -1
	for i := footer - 1; i >= 0 && i >= footer-pickerScan; i-- {
		if n, _, _, ok := l.option(lines[i]); ok && n == 1 {
			first = i
			break
		}
	}
	if first < 0 {
		return Picker{}, false
	}

	var labels []string
	cursor, below := 0, 0
	for i, line := range lines[first:footer] {
		n, text, selected, ok := l.option(line)
		if !ok {
			continue
		}
		if n != len(labels)+1 || n > 9 || multiSelectBox.MatchString(text) {
			return Picker{}, false
		}
		labels = append(labels, text)
		if selected {
			cursor, below = n, first+i+1
		}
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
	p.asked = p.Question
	if l.countdown != nil {
		p.asked = strings.Trim(l.countdown.ReplaceAllString(p.Question, "\n"), "\n")
		p.Question = strings.TrimSpace(l.countdown.ReplaceAllString(p.Question, "${1}soon${2}"))
	}
	p.Digest = digest(append([]string{p.asked}, labels...)...)
	draft := false
	if l.box != nil && cursor > 0 {
		var open bool
		if open, draft = l.box(labels[cursor-1], lines[below:footer+1]); open {
			p.Typing, p.leaveBox = cursor, l.leaveBox
		}
	}
	for i, label := range labels {
		o := PickerOption{Number: i + 1, Label: label}
		o.Typed = l.typed(label) || o.Number == p.Typing
		switch {
		case l.leaves != nil && l.leaves(label):
		case o.Typed && l.box == nil:
		case o.Number == p.Typing && draft:
			// New text would join the draft.
		default:
			p.Options = append(p.Options, o)
		}
	}
	if len(p.Options) == 0 {
		return Picker{}, false
	}
	return p, true
}

func trimBlankEnd(lines []string) []string {
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// option parses an option line: its number and text, and whether the cursor
// is on it.
func (l pickerLayout) option(line string) (n int, text string, selected, ok bool) {
	line = strings.TrimSpace(line)
	if l.cursor != "" {
		var rest string
		if rest, selected = strings.CutPrefix(line, l.cursor); selected {
			line = strings.TrimSpace(rest)
		}
	}
	m := optionLine.FindStringSubmatch(line)
	if m == nil {
		return 0, "", false, false
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return 0, "", false, false
	}
	return n, strings.TrimSpace(m[2]), selected, true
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

const timeUnit = `(?:h|m|s|hours?|min(?:ute)?s?|sec(?:ond)?s?)`

// claudeCodePicker is the picker Claude Code draws in place of its input
// box, under a rule, for a question and for a permission prompt alike. Its
// footer says "Esc to cancel", or from 2.1.345 "esc to cancel". From 2.1.345
// it may draw a "│" bar before a question's lines. "Type something." and,
// from 2.1.345, "Type something else" type an answer, and "Chat about this"
// leaves the picker. It can count down to blocking a permission prompt or,
// with its askUserQuestionTimeout setting, to ending a question.
var claudeCodePicker = pickerLayout{
	line:   claudeCodeLine,
	footer: func(last string) bool { return strings.Contains(strings.ToLower(last), "esc to cancel") },
	timer:  regexp.MustCompile(`^auto-continue in .+ · any key to stay$`),
	// The sentence may wrap anywhere. Its time is "1:59" in Claude Code's docs.
	countdown: regexp.MustCompile(
		strings.ReplaceAll(`(\s*Claude Code will automatically block this request )in `, " ", `\s+`) +
			`\d+(?::\d\d|\s?` + timeUnit + `(?:\s\d+\s?` + timeUnit + `)?)` +
			strings.ReplaceAll(`(, to avoid holding up an unattended session\.?\s*)`, " ", `\s+`)),
	cursor:   "❯",
	top:      isRule,
	typed:    claudeCodeTyped,
	leaves:   isLabel("Chat about this"),
	box:      claudeCodeBox,
	leaveBox: "up",
}

var claudeCodeTyped = isLabel("Type something.", "Type something else")

// claudeCodeBox reads Claude Code's text box, which is the typed option
// itself, open whenever the cursor is on it. A draft takes the place of the
// label, and the footer, "enter to submit" from 2.1.345, still tells.
func claudeCodeBox(label string, below []string) (open, draft bool) {
	if claudeCodeTyped(label) {
		return true, false
	}
	open = strings.Contains(below[len(below)-1], "enter to submit")
	return open, open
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
// it draws a "•" heading. It reports working, not blocked, at a question, so
// a typed answer cannot be tried from a card.
var codexPicker = pickerLayout{
	footer: func(last string) bool {
		return strings.HasPrefix(last, "Press enter to confirm") || strings.HasPrefix(last, "enter submit")
	},
	cursor: "›",
	top:    func(line string) bool { return strings.HasPrefix(line, "•") },
	labels: codexLabels,
	typed:  isLabel("Other"),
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
	typed:    isLabel("Write-in..."),
	box:      antigravityBox,
	leaveBox: "esc",
}

// antigravityBox reads Antigravity CLI's text box, which it draws under the
// options once "Write-in..." is selected, between "Your answer:" and a line
// of hints. The cursor alone does not open it.
func antigravityBox(_ string, below []string) (open, draft bool) {
	for _, line := range below {
		line = strings.TrimSpace(line)
		switch {
		case line == "Your answer:":
			open = true
		case !open || line == "":
		default:
			return true, !strings.HasPrefix(line, "enter Submit")
		}
	}
	return open, false
}

// openCodePicker is the picker OpenCode draws in its session pane, behind
// a "┃" frame and beside its sidebar. It marks the selected option by color
// alone, and heads a question "Questions".
var openCodePicker = pickerLayout{
	line:   openCodePane,
	footer: func(last string) bool { return strings.HasPrefix(last, "↑↓ select") },
	top:    isLabel("Questions"),
	typed:  isLabel("Type your own answer"),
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
