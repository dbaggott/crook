package inbox

import (
	"fmt"
	"slices"
	"strings"
)

// antigravity is Antigravity CLI's definition. Send fills in every question of
// its prompt.
type antigravity struct{ noHarness }

func (antigravity) ownsCommands() bool { return true }

func (antigravity) picker() *pickerLayout { return &antigravityPicker }

func (antigravity) fills(PromptQuestion) bool { return true }

func (antigravity) keys() promptKeys {
	return promptKeys{back: "left", up: "up", down: "down", clear: antigravityClear, leave: antigravityPicker.leaveBox, confirm: "enter"}
}

// antigravityClear takes 50 lines out of Antigravity CLI's text box, more than
// the four it draws, so that the box changes even where it held blank lines or
// text scrolled out of view. The keys do nothing in an empty box.
var antigravityClear = slices.Repeat([]string{"ctrl+u", "backspace"}, 50)

// antigravityKept is what Antigravity CLI draws before an answer it keeps: the
// option chosen of a question that takes one answer, and a written answer,
// which takes the place of the typed option's label.
const antigravityKept = "✓"

// page reads a page as Antigravity CLI draws it, "Question 1/2: " and the
// question above its options, where white space counts nowhere, since a narrow
// terminal wraps what it draws (observed with 1.6.4).
func (antigravity) page(screen string, qs []PromptQuestion) (promptPage, bool) {
	for i, q := range qs {
		layout := antigravityPicker
		layout.typed = func(labels []string, _ string) int {
			if len(labels) != len(q.Options)+1 {
				return 0
			}
			return len(labels)
		}
		d, ok := layout.scan(screen)
		if !ok || d.typed == 0 || (d.ticks != nil) != q.MultiSelect ||
			squash(strings.Join(d.question, "")) != squash(fmt.Sprintf("Question %d/%d: %s", i+1, len(qs), q.Text)) {
			continue
		}
		for o, option := range q.Options {
			drawn := squash(d.labels[o] + strings.Join(d.drawn[o][1:], ""))
			if drawn != squash(option.Label) && (q.MultiSelect || drawn != antigravityKept+squash(option.Label)) {
				return promptPage{}, false
			}
		}
		return promptPage{at: i, kept: strings.HasPrefix(d.labels[d.typed-1], antigravityKept), drawnPicker: d}, true
	}
	return promptPage{}, false
}
