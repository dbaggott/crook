package inbox

import (
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// The screen-<app>-*.txt files are `hc read` of a blocked agent, captured
// from Herdr, with the working directory and account shortened.
func TestReadPicker(t *testing.T) {
	cases := []struct {
		app, screen, question string
		labels                []string
		// typed is the number of the option that types an answer, if it gets
		// a button, and typing the one whose text box is open.
		typed, typing int
	}{
		{
			"claude-code", "screen-claude-code-question.txt",
			"☐ Fruit\nWhich fruit do you prefer?",
			[]string{"Apple", "Banana", "Cherry", "Type something."}, 4, 0,
		},
		{
			"claude-code", "screen-claude-code-ask.txt",
			"Ask · Fruit\nWhich fruit do you prefer?",
			[]string{"Apple", "Banana", "Cherry", "Type something else"}, 4, 0,
		},
		{
			"claude-code", "screen-claude-code-ask-barred.txt",
			"Ask · Review\nThe inbox picker fix is a draft at https://github.com/dbaggott/dnbg-plugins/pull/298. Should I send it to review now?",
			[]string{"Send to review, and start the reviewer (Recommended)", "Send to review, you start the reviewer", "Not yet", "Type something else"}, 4, 0,
		},
		{
			"claude-code", "screen-claude-code-ask-countdown.txt",
			"Ask · Fruit\nWhich fruit should the sample use?",
			[]string{"Apple", "Banana", "Type something else"}, 3, 0,
		},
		{
			"claude-code", "screen-claude-code-ask-form.txt",
			"Ask  Toppings   Color   Submit\nWhich color?",
			[]string{"Red", "Green", "Type something else"}, 3, 0,
		},
		{
			"claude-code", "screen-claude-code-form-first.txt",
			"←  ☐ Color  ☐ Toppings  ✔ Submit  →\nWhich color?",
			[]string{"Red", "Green", "Type something."}, 3, 0,
		},
		{
			"claude-code", "screen-claude-code-permission.txt",
			"Bash command\nTip: auto mode handles these prompts for you — choose \"switch to auto mode\" below\nCreate empty file made-by-test.txt\ntouch made-by-test.txt && ls -l made-by-test.txt\nDo you want to proceed?",
			[]string{"Yes", "Yes, and always allow access to ~/project from this project", "Yes, and switch to auto mode · auto mode handles these prompts for you", "No"},
			0, 0,
		},
		{
			"codex", "screen-codex-question.txt",
			"Which fruit do you prefer?",
			[]string{"Apple", "Banana", "Cherry"}, 0, 0,
		},
		{
			"codex", "screen-codex-permission.txt",
			"Would you like to run the following command?\nEnvironment: local\nReason: May I create made-by-codex.txt in the workspace as requested?\n$ touch made-by-codex.txt",
			[]string{"Yes, proceed", "Yes, and don't ask again for commands that start with `touch made-by-codex.txt`", "No, and tell Codex what to do differently"},
			0, 0,
		},
		{
			"antigravity", "screen-antigravity-question.txt",
			"Question 1/1: Which fruit do you prefer?",
			[]string{"Apple", "Banana", "Cherry", "Write-in..."}, 4, 0,
		},
		{
			"antigravity", "screen-antigravity-permission.txt",
			"Requesting permission for:\ntouch made-by-agy.txt\nRun this command?",
			[]string{"Yes, run command", "Yes, and always allow in this conversation for commands that start with 'touch'", "Yes, and always allow for commands that start with 'touch' (Persist to settings.json)", "No, cancel"},
			0, 0,
		},
		{
			"opencode", "screen-opencode-question.txt",
			"Which fruit do you prefer?",
			[]string{"Apple", "Banana", "Cherry"}, 0, 0,
		},
		{
			"claude-code", "screen-claude-code-ask-typing.txt",
			"Ask · Colour\nWhich colour?",
			[]string{"Red", "Green", "Type something else"}, 3, 3,
		},
		{
			"claude-code", "screen-claude-code-ask-draft.txt",
			"Ask · Colour\nWhich colour?",
			[]string{"Red", "Green"}, 0, 3,
		},
		{
			"claude-code", "screen-claude-code-form-draft-left.txt",
			"Ask  Colour   Size   Submit\nWhich colour?",
			[]string{"Red", "Green"}, 0, 0,
		},
		{
			"claude-code", "screen-claude-code-form-submit.txt",
			"Ask  Colour ✔   Size ✔   Submit\nColour:  Red\nNote: teal\nSize:    Large",
			[]string{"Submit answers", "Cancel"}, 0, 0,
		},
		{
			"antigravity", "screen-antigravity-question-write-in-closed.txt",
			"Question 1/1: Which colour?",
			[]string{"Red", "Green", "Write-in..."}, 3, 0,
		},
		{
			"antigravity", "screen-antigravity-question-typing.txt",
			"Question 1/1: Which colour?",
			[]string{"Red", "Green", "Write-in..."}, 3, 3,
		},
		{
			"antigravity", "screen-antigravity-question-draft.txt",
			"Question 1/1: Which colour?",
			[]string{"Red", "Green"}, 0, 3,
		},
	}
	for _, c := range cases {
		t.Run(c.screen, func(t *testing.T) {
			p, ok := ReadPicker(c.app, readScreen(t, c.screen))
			if !ok {
				t.Fatal("no picker read")
			}
			if p.Question != c.question {
				t.Errorf("question = %q, want %q", p.Question, c.question)
			}
			var labels []string
			typed := 0
			for i, o := range p.Options {
				labels = append(labels, o.Label)
				if o.Number != i+1 {
					t.Errorf("option %q has number %d, want %d", o.Label, o.Number, i+1)
				}
				if o.Typed {
					typed = o.Number
				}
			}
			if !reflect.DeepEqual(labels, c.labels) {
				t.Errorf("labels = %q, want %q", labels, c.labels)
			}
			if typed != c.typed || p.Typing != c.typing {
				t.Errorf("typed option %d, text box of %d open, want %d and %d", typed, p.Typing, c.typed, c.typing)
			}
		})
	}
}

func TestReadPickerRecognisesNoOtherScreen(t *testing.T) {
	cases := []struct{ name, app, screen string }{
		// One press cannot choose a set.
		{"multi-select", "claude-code", readScreen(t, "screen-claude-code-form-multi-select.txt")},
		{"multi-select, from 2.1.345", "claude-code", readScreen(t, "screen-claude-code-ask-multi-select.txt")},
		// The trust prompt's options carry no numbers.
		{"unnumbered options", "claude-code", readScreen(t, "screen-claude-code-trust.txt")},
		{"an idle screen", "claude-code", readScreen(t, "screen-claude-code-done.txt")},
		{"a harness without a reader", "pi", readScreen(t, "screen-claude-code-question.txt")},
		{"another harness's picker", "codex", readScreen(t, "screen-claude-code-question.txt")},
		// An agent quoting a picker in its transcript, above the input box.
		{"a picker above the input box", "claude-code", strings.Replace(
			readScreen(t, "screen-claude-code-done.txt"), "⏺ ", "Pick one:\n❯ 1. Yes\n  2. No\nEsc to cancel\n⏺ ", 1)},
		{"options out of order", "claude-code", "────\nPick\n❯ 1. Yes\n  3. No\nEsc to cancel"},
		{"one option", "claude-code", "────\nPick\n❯ 1. Yes\nEsc to cancel"},
		{"more options than digits", "claude-code", "────\nPick\n" + tenOptions() + "Esc to cancel"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if p, ok := ReadPicker(c.app, c.screen); ok {
				t.Errorf("read a picker: %+v", p)
			}
		})
	}
}

func tenOptions() string {
	var b strings.Builder
	for i := 1; i <= 10; i++ {
		b.WriteString("  " + strconv.Itoa(i) + ". option\n")
	}
	return b.String()
}

func TestPickerDigest(t *testing.T) {
	read := func(screen string) Picker {
		t.Helper()
		p, ok := ReadPicker("claude-code", screen)
		if !ok {
			t.Fatalf("no picker read in %q", screen)
		}
		return p
	}
	const screen = "────\nWhich?\n❯ 1. a\n  2. b\n  3. Type something.\nEnter to select · Esc to cancel"
	p := read(screen)
	changed := map[string]string{
		"question":                 strings.Replace(screen, "Which?", "Which one?", 1),
		"order":                    strings.Replace(strings.Replace(screen, "1. a", "1. x", 1), "2. b", "2. a", 1),
		"an option added":          strings.Replace(screen, "3. Type something.", "3. c\n  4. Type something.", 1),
		"an option with no button": strings.Replace(screen, "\nEnter", "\n  4. Chat about this\nEnter", 1),
	}
	for name, c := range changed {
		if read(c).Digest == p.Digest {
			t.Errorf("%s: same digest as %q", name, screen)
		}
	}
}

// A digest names the picker wherever its cursor is and whatever its text box
// holds, so that a card stays the same one while the operator types, and a press
// that moved the cursor can still be told to be on the same picker.
func TestPickerDigestIsThePickersAlone(t *testing.T) {
	ask, left := readScreen(t, "screen-claude-code-ask.txt"), readScreen(t, "screen-claude-code-form-draft-left.txt")
	typing := strings.NewReplacer("❯ 1.", "  1.", "  4. Type", "❯ 4. Type", "enter to select", "enter to submit").Replace(ask)
	cases := map[string]struct {
		app     string
		screens []string
	}{
		"Claude Code": {"claude-code", []string{ask, typing,
			strings.Replace(typing, "Type something else", "a pear", 1),
			strings.Replace(ask, "Type something else", "a pear", 1)}},
		"Claude Code, recorded with a draft and the cursor elsewhere": {"claude-code", []string{left,
			strings.Replace(left, "3. teal", "3. Type something else", 1),
			strings.Replace(left, "3. teal", "3. tea", 1)}},
		"Claude Code, before 2.1.345": {"claude-code", []string{
			readScreen(t, "screen-claude-code-question.txt"),
			strings.Replace(readScreen(t, "screen-claude-code-question.txt"), "Type something.", "a pear", 1)}},
		"Antigravity": {"antigravity", []string{
			readScreen(t, "screen-antigravity-question-write-in-closed.txt"),
			readScreen(t, "screen-antigravity-question-typing.txt"),
			readScreen(t, "screen-antigravity-question-draft.txt")}},
	}
	for name, c := range cases {
		var first string
		for i, screen := range c.screens {
			p, ok := ReadPicker(c.app, screen)
			if !ok {
				t.Fatalf("%s: screen %d: no picker read", name, i)
			}
			if i == 0 {
				first = p.Digest
			}
			if p.Digest != first {
				t.Errorf("%s: screen %d: digest = %q, want %q", name, i, p.Digest, first)
			}
		}
	}
}

func TestCodexLabelsKeepAuthorsParentheses(t *testing.T) {
	p, ok := ReadPicker("codex", "  Which plan?\n\n  › 1. Use plan (b)\n    2. Skip\n\n  enter submit")
	if !ok {
		t.Fatal("no picker read")
	}
	if p.Options[0].Label != "Use plan (b)" {
		t.Errorf("label = %q, want the author's text", p.Options[0].Label)
	}
}
