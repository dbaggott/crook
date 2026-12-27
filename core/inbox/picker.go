package inbox

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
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
	// draws, those without a button included. The option that types an answer
	// counts as that alone, since a draft can take its label's place.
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
	// footerLines is how many lines the hint line may wrap over. Zero means
	// one.
	footerLines int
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
	// indent is how many characters at most the harness draws before an
	// option's number. A number further in is an option's own text, such as a
	// list typed into the text box. Zero means any.
	indent int
	// top reports whether a line is the top of the picker's question. A run
	// of blank lines is a top too.
	top func(line string) bool
	// call returns what the question of a permission asks to run, all of it, or
	// empty for any other question. Nil means that no live run has shown how the
	// harness draws it.
	call func(question []string) string
	// labels turns the options' texts into their labels. Nil keeps them.
	labels func(texts []string) []string
	// typed returns the number of the option that types an answer, or 0 when
	// the picker with these labels and this footer has none.
	typed func(labels []string, footer string) int
	// plainTyped is whether the typed option has no check box where the others
	// have one.
	plainTyped bool
	// leaves reports whether an option leaves the picker without answering
	// it, which gets no button. Nil means none does.
	leaves func(label string) bool
	// box reports whether the typed option, with the given label, the cursor on
	// it or not, and the screen lines from below it through the footer, has its
	// text box open, and whether the box holds a draft. Nil means the screen
	// does not tell, or that no live run has shown a typed answer to work, and
	// then a typed option gets no button.
	box func(label string, selected bool, below []string) (open, draft bool)
	// boxTop is the line that an open text box starts with, beneath which no
	// line is an option, or empty when the box is in the typed option itself.
	boxTop string
	// leaveBox is the key name that leaves an open text box for the options.
	leaveBox string
}

// pickerScan is how far above the footer a picker's first option may be.
const pickerScan = 40

// blankTop is how many blank lines in a row end a picker's question.
const blankTop = 3

var optionLine = regexp.MustCompile(`^(\d+)\. (.+)$`)

// multiSelectBox matches the check box a multi-select picker draws before each
// option, with what is in it as its group.
var multiSelectBox = regexp.MustCompile(`^\[(.)\] `)

// drawnPicker is a picker as a screen draws it.
type drawnPicker struct {
	// question are the lines above the options, without the blank ones.
	question []string
	// labels are the options' labels, and drawn each option's lines, from its
	// own to the next one's.
	labels []string
	drawn  [][]string
	// ticks are whether each option's check box is ticked, or nil in a picker
	// that takes one answer. The labels are without their boxes. The typed
	// option, always the last, has no tick where the harness draws it no box.
	ticks []bool
	// cursor is the number of the option the cursor is on, and typed that of
	// the one that types an answer, or 0 for none.
	cursor, typed int
	// open is whether the typed option's text box is open, and draft whether
	// the box holds a draft.
	open, draft bool
}

// scan finds the picker at the bottom of a screen: numbered options 1 to n
// above the footer, with the question above them. It reports false for any
// other screen, including one with a check box before some options only.
func (l pickerLayout) scan(screen string) (drawnPicker, bool) {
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
	footer, hint := l.findFooter(lines)
	if footer < 0 {
		return drawnPicker{}, false
	}

	end := l.boxAt(lines, footer)
	first := -1
	for i := end - 1; i >= 0 && i >= footer-pickerScan; i-- {
		if n, _, _, ok := l.option(lines[i]); ok && n == 1 {
			first = i
			break
		}
	}
	if first < 0 {
		return drawnPicker{}, false
	}

	var d drawnPicker
	var lineOf []int
	for i, line := range lines[first:end] {
		n, text, selected, ok := l.option(line)
		if !ok {
			continue
		}
		if n != len(d.labels)+1 || n > 9 {
			return drawnPicker{}, false
		}
		if box := multiSelectBox.FindStringSubmatch(text); box != nil {
			d.ticks = append(d.ticks, box[1] != " ")
			text = text[len(box[0]):]
		}
		d.labels = append(d.labels, text)
		lineOf = append(lineOf, first+i)
		if selected {
			d.cursor = n
		}
	}
	if len(d.labels) < 2 {
		return drawnPicker{}, false
	}
	for i, from := range lineOf {
		to := footer
		if i+1 < len(lineOf) {
			to = lineOf[i+1]
		}
		d.drawn = append(d.drawn, lines[from:to])
	}
	if l.labels != nil {
		d.labels = l.labels(d.labels)
	}
	d.typed = l.typed(d.labels, hint)
	boxes := len(d.labels)
	if l.plainTyped && d.typed == boxes {
		boxes--
	}
	if d.ticks != nil && len(d.ticks) != boxes {
		return drawnPicker{}, false
	}
	if d.typed > 0 && l.box != nil {
		d.open, d.draft = l.box(d.labels[d.typed-1], d.cursor == d.typed, lines[lineOf[d.typed-1]+1:footer+1])
	}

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
		d.question = append([]string{line}, d.question...)
	}
	return d, true
}

// boxAt returns the index of the line that starts the open text box of the
// picker above footer, or footer when none is open. Text typed in the box can
// look like an option, and text above the options like the start of a box, so
// it is the first such line beneath the option of this picker that the cursor
// is on, which is the typed one while its box is open.
func (l pickerLayout) boxAt(lines []string, footer int) int {
	if l.boxTop == "" {
		return footer
	}
	from := footer
	for from > 0 && from > footer-pickerScan && !l.top(strings.TrimSpace(lines[from-1])) {
		from--
	}
	beneath := false
	for i, line := range lines[from:footer] {
		if _, _, selected, ok := l.option(line); ok {
			beneath = beneath || selected
		} else if beneath && strings.TrimSpace(line) == l.boxTop {
			return from + i
		}
	}
	return footer
}

// findFooter returns the index of the first line of the hint at the end of
// lines, and its text on one line, or -1 when there is none. The hint is the
// last paragraph when that is short enough to be one wrapped line, as the end
// of a wrapped hint can read like a hint of its own. Otherwise it is the
// shortest end of the lines that reads like one.
func (l pickerLayout) findFooter(lines []string) (int, string) {
	hint, found, at := "", "", -1
	for i := len(lines) - 1; i >= 0; i-- {
		if lines[i] == "" {
			if at >= 0 {
				return i + 1, hint
			}
			break
		}
		if len(lines)-i > max(1, l.footerLines) {
			break
		}
		hint = strings.TrimSpace(strings.TrimSpace(lines[i]) + " " + hint)
		if at < 0 && l.footer(hint) {
			at, found = i, hint
		}
	}
	return at, found
}

// read finds the picker at the bottom of a screen, as scan does, but for a
// multi-select one, which one press cannot answer. What counts
// down is not in the digest, so the picker stays the same one while the number
// changes.
func (l pickerLayout) read(screen string) (Picker, bool) {
	d, ok := l.scan(screen)
	if !ok || d.ticks != nil {
		return Picker{}, false
	}
	p := Picker{Question: strings.Join(d.question, "\n")}
	p.asked = p.Question
	if l.countdown != nil {
		p.asked = strings.Trim(l.countdown.ReplaceAllString(p.Question, "\n"), "\n")
		p.Question = strings.TrimSpace(l.countdown.ReplaceAllString(p.Question, "${1}soon${2}"))
	}
	if d.open {
		p.Typing, p.leaveBox = d.typed, l.leaveBox
	}
	named := slices.Clone(d.labels)
	if d.typed > 0 {
		// No option's own label is empty.
		named[d.typed-1] = ""
	}
	p.Digest = digest(append([]string{p.asked}, named...)...)
	for i, label := range d.labels {
		o := PickerOption{Number: i + 1, Label: label, Typed: i+1 == d.typed}
		switch {
		case l.leaves != nil && l.leaves(label):
		case o.Typed && (l.box == nil || d.draft):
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
	full := line
	line = strings.TrimSpace(line)
	if l.cursor != "" {
		var rest string
		if rest, selected = strings.CutPrefix(line, l.cursor); selected {
			line = strings.TrimSpace(rest)
		}
	}
	m := optionLine.FindStringSubmatch(line)
	if m == nil || l.indent > 0 && utf8.RuneCountInString(full[:strings.Index(full, line)]) > l.indent {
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

// typedLabel finds the typed option of a harness that keeps one of these
// labels on it while it holds a draft.
func typedLabel(own ...string) func([]string, string) int {
	is := isLabel(own...)
	return func(labels []string, _ string) int { return slices.IndexFunc(labels, is) + 1 }
}

const timeUnit = `(?:h|m|s|hours?|min(?:ute)?s?|sec(?:ond)?s?)`

// claudeCodePicker is the picker Claude Code draws in place of its input
// box, under a rule, for a question and for a permission prompt alike. Its
// footer says "Esc to cancel", or from 2.1.345 "esc to cancel". From 2.1.345
// it may draw a "│" bar before a question's lines. "Chat about this" leaves
// the picker. It can count down to blocking a permission prompt or,
// with its askUserQuestionTimeout setting, to ending a question.
var claudeCodePicker = pickerLayout{
	line:   claudeCodeLine,
	footer: func(last string) bool { return strings.Contains(strings.ToLower(last), "esc to cancel") },
	// "ctrl+g to edit in <editor>" wraps it at 60 columns.
	footerLines: 3,
	timer:       regexp.MustCompile(`^auto-continue in .+ · any key to stay$`),
	// The sentence may wrap anywhere. Its time is "1:59" in Claude Code's docs.
	countdown: regexp.MustCompile(
		strings.ReplaceAll(`(\s*Claude Code will automatically block this request )in `, " ", `\s+`) +
			`\d+(?::\d\d|\s?` + timeUnit + `(?:\s\d+\s?` + timeUnit + `)?)` +
			strings.ReplaceAll(`(, to avoid holding up an unattended session\.?\s*)`, " ", `\s+`)),
	cursor:   "❯",
	indent:   4,
	top:      isRule,
	typed:    claudeCodeTyped,
	leaves:   claudeCodeLeaves,
	box:      claudeCodeBox,
	leaveBox: "up",
}

var claudeCodeLeaves = isLabel("Chat about this")

// claudeCodeQuestion matches the footer of a question, which a permission
// prompt does not have.
var claudeCodeQuestion = regexp.MustCompile(`(?i)enter to (?:select|submit)`)

// claudeCodeTyped finds the typed option by its place, since a draft takes the
// place of its label: a question's last, after the two or more options its
// author gave. The page that submits a form has a question's footer and only
// two options, neither of them typed.
func claudeCodeTyped(labels []string, footer string) int {
	n := len(labels)
	if claudeCodeLeaves(labels[n-1]) {
		n--
	}
	if n < 3 || !claudeCodeQuestion.MatchString(footer) {
		return 0
	}
	return n
}

// claudeCodeEmpty are the typed option's labels while it holds no draft, the
// second from 2.1.345.
var claudeCodeEmpty = isLabel("Type something.", "Type something else")

// claudeCodeBox reads Claude Code's text box, which is the typed option
// itself, open whenever the cursor is on it.
func claudeCodeBox(label string, selected bool, _ []string) (open, draft bool) {
	return selected, !claudeCodeEmpty(label)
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
	call:   codexCall,
	top:    func(line string) bool { return strings.HasPrefix(line, "•") },
	labels: codexLabels,
	typed:  typedLabel("Other"),
}

// codexCall is the command beneath the heading of a permission, which starts
// with "$" (observed with Codex 0.180.0).
func codexCall(question []string) string {
	at := slices.Index(question, "Would you like to run the following command?")
	if at < 0 {
		return ""
	}
	for i, line := range question[at:] {
		if command, ok := strings.CutPrefix(line, "$ "); ok {
			return strings.Join(append([]string{command}, question[at+i+1:]...), "\n")
		}
	}
	return ""
}

// antigravityCall is the command between the two lines of a permission's
// question (observed with 1.6.4).
func antigravityCall(question []string) string {
	n := len(question)
	if n < 3 || question[0] != "Requesting permission for:" || question[n-1] != "Run this command?" {
		return ""
	}
	return strings.Join(question[1:n-1], "\n")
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
	footer:     func(last string) bool { return strings.HasPrefix(last, "esc to cancel") },
	cursor:     ">",
	call:       antigravityCall,
	top:        isRule,
	typed:      typedLabel("Write-in..."),
	box:        antigravityBox,
	plainTyped: true,
	boxTop:     antigravityBoxTop,
	leaveBox:   "esc",
}

// antigravityBoxTop is the line above Antigravity CLI's text box.
const antigravityBoxTop = "Your answer:"

// antigravityBox reads Antigravity CLI's text box, which it draws under the
// options once "Write-in..." is selected, between "Your answer:" and a line
// of hints. The cursor alone does not open it.
func antigravityBox(_ string, selected bool, below []string) (open, draft bool) {
	if !selected {
		return false, false
	}
	for _, line := range below {
		line = strings.TrimSpace(line)
		switch {
		case line == antigravityBoxTop:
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
	typed:  typedLabel("Type your own answer"),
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
