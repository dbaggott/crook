package inbox

import (
	"slices"
	"strings"
)

// claudeCode is Claude Code's definition. Send fills in a question of its
// prompt that takes one answer and shows no preview: a question that takes
// several answers is ticked option by option, and previews are drawn beside
// the options.
type claudeCode struct{ noHarness }

func (claudeCode) picker() *pickerLayout { return &claudeCodePicker }

func (claudeCode) fills(q PromptQuestion) bool { return !q.MultiSelect && !q.Preview }

func (claudeCode) keys() promptKeys {
	return promptKeys{back: "left", up: "up", down: "down", clear: "ctrl+u", leave: claudeCodePicker.leaveBox, submit: "1"}
}

// page reads a page as Claude Code draws it, where white space counts nowhere,
// since a narrow terminal wraps what it draws. A question's page has the line
// of tabs above its question: "Ask · <header>" for a prompt with one question,
// and otherwise "Ask", each question's header, and "Submit".
func (claudeCode) page(screen string, qs []PromptQuestion) (promptPage, bool) {
	if d, ok := claudeCodePicker.scan(screen); !ok {
		return promptPage{}, false
	} else if len(qs) > 1 && isSubmitPage(d, qs) {
		return promptPage{len(qs), d}, true
	}
	tabs := squashTabs("Ask")
	if len(qs) == 1 {
		tabs += "·" + squashTabs(qs[0].Header)
	} else {
		for _, q := range qs {
			tabs += squashTabs(q.Header)
		}
		tabs += squashTabs("Submit")
	}
	for i, q := range qs {
		d, ok := promptPicker(len(q.Options)).scan(screen)
		if !ok || d.typed == 0 || !drawsOptions(d, q.Options) {
			continue
		}
		above, ok := strings.CutSuffix(squash(strings.Join(d.question, "")), squash(q.Text))
		// Claude Code before 2.1.345 draws no "Ask".
		above = squashTabs(above)
		if ok && (above == tabs || "Ask"+above == tabs) {
			return promptPage{i, d}, true
		}
	}
	return promptPage{}, false
}

// promptPicker is claudeCodePicker for a question known to have n options
// before the typed one, so that it needs no footer to tell the typed one, which
// a very narrow terminal cuts short.
func promptPicker(n int) pickerLayout {
	l := claudeCodePicker
	l.typed = func(labels []string, _ string) int {
		if len(labels) == n+1 || len(labels) == n+2 && claudeCodeLeaves(labels[n+1]) {
			return n + 1
		}
		return 0
	}
	return l
}

// drawsOptions reports whether d's first options are options. A label is only
// the start of what is drawn, since its description and the mark of an answered
// option follow it.
func drawsOptions(d drawnPicker, options []string) bool {
	for i, o := range options {
		if !strings.HasPrefix(squash(d.labels[i]+strings.Join(d.drawn[i][1:], "")), squash(o)) {
			return false
		}
	}
	return true
}

// isSubmitPage reports whether d is the page that submits the prompt, which
// lists each question's header with its answer.
func isSubmitPage(d drawnPicker, qs []PromptQuestion) bool {
	return slices.Equal(d.labels, []string{"Submit answers", "Cancel"}) && !slices.ContainsFunc(qs, func(q PromptQuestion) bool {
		return !slices.ContainsFunc(d.question, func(line string) bool { return strings.HasPrefix(squash(line), squash(q.Header)+":") })
	})
}

// squashTabs is s without white space and the marks Claude Code draws on the
// line of tabs above a question.
func squashTabs(s string) string {
	return strings.Map(func(r rune) rune {
		if strings.ContainsRune("←→☐☒✔", r) {
			return -1
		}
		return r
	}, squash(s))
}
