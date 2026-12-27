package inbox

import (
	"slices"
	"strings"
)

// claudeCode is Claude Code's definition. Send fills in every question of its
// prompt.
type claudeCode struct{ noHarness }

func (claudeCode) picker() *pickerLayout { return &claudeCodePicker }

func (claudeCode) fills(PromptQuestion) bool { return true }

func (claudeCode) ownsCommands() bool { return true }

func (claudeCode) keys() promptKeys {
	return promptKeys{back: "left", up: "up", down: "down", clear: []string{"ctrl+u"}, leave: claudeCodePicker.leaveBox, confirm: "enter", submit: "1", button: true}
}

// page reads a page as Claude Code draws it, where white space counts nowhere,
// since a narrow terminal wraps what it draws. A question's page has the line
// of tabs above its question: "Ask · <header>" for a prompt with one question,
// and otherwise "Ask", each question's header, and "Submit". A question that
// takes several answers has a check box before each option, the typed one
// included, and a button beneath them: "Submit" when it is the only question,
// and otherwise "Next" (observed with 2.1.345 and 2.1.355).
//
// Claude Code before 2.1.345 draws no "Ask", and other buttons, so of a prompt
// with a question that takes several answers it has no page here.
func (claudeCode) page(screen string, qs []PromptQuestion) (promptPage, bool) {
	several := slices.ContainsFunc(qs, func(q PromptQuestion) bool { return q.MultiSelect })
	if d, ok := claudeCodePicker.scan(screen); !ok || several && !strings.HasPrefix(squash(strings.Join(d.question, "")), "Ask") {
		return promptPage{}, false
	} else if len(qs) > 1 && isSubmitPage(d, qs) {
		return promptPage{at: len(qs), drawnPicker: d}, true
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
		if !ok || d.typed == 0 || (d.ticks != nil) != q.MultiSelect || !drawsOptions(d, q.Options) {
			continue
		}
		if q.MultiSelect {
			label := "Next"
			if len(qs) == 1 {
				label = "Submit"
			}
			if d, ok = withButton(d, label); !ok {
				continue
			}
		}
		above, ok := strings.CutSuffix(squash(strings.Join(d.question, "")), squash(q.Text))
		above = squashTabs(above)
		if ok && (above == tabs || "Ask"+above == tabs) {
			return promptPage{at: i, drawnPicker: d}, true
		}
	}
	return promptPage{}, false
}

// withButton is d with the cursor past the typed option when it is on the
// button that Claude Code draws beneath a question's check boxes, as the last
// line of the typed option. It is false when that line is not label.
func withButton(d drawnPicker, label string) (drawnPicker, bool) {
	lines := trimBlankEnd(d.drawn[d.typed-1])
	button, on := strings.CutPrefix(strings.TrimSpace(lines[len(lines)-1]), claudeCodePicker.cursor)
	if len(lines) < 2 || strings.TrimSpace(button) != label {
		return d, false
	}
	if on {
		d.cursor = d.typed + 1
	}
	return d, true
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
func drawsOptions(d drawnPicker, options []Option) bool {
	for i, o := range options {
		if !strings.HasPrefix(squash(d.labels[i]+strings.Join(d.drawn[i][1:], "")), squash(o.Label)) {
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
