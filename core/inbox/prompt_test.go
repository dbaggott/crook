package inbox

import (
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/dbaggott/crook/core/herdr"
)

// The prompt that the screen-claude-code-prompt-*.txt pages were recorded from.
var colourAndSize = []PromptQuestion{
	{
		Text:    "Which colour should the new settings page header have, given that the rest of the application is mostly grey?",
		Header:  "Colour",
		Options: []Option{{Label: "Red", Description: "Warm"}, {Label: "A quiet green that stays readable on a dark background and in print", Description: "Calm"}},
	},
	{Text: "Which size?", Header: "Size", Options: named("Small", "Large")},
}

// The prompts that the screen-claude-code-multi-*.txt pages were recorded
// from, with Claude Code 2.1.355.
var (
	toppings = PromptQuestion{Text: "Which toppings?", Header: "Toppings", MultiSelect: true, Options: []Option{{Label: "Cheese", Description: "Melted"}, {Label: "Olives", Description: "Green"}, {Label: "Basil", Description: "Fresh"}}}
	layout   = PromptQuestion{Text: "Which layout?", Header: "Layout", Options: []Option{{Label: "Side by side", Description: "Two columns"}, {Label: "Stacked", Description: "One column"}}}
	checks   = PromptQuestion{Text: "Which checks should run before every push to the main branch?", Header: "Checks", MultiSelect: true, Options: []Option{
		{Label: "Unit tests and the linter, on every package", Description: "About two minutes, and it catches most of what breaks"},
		{Label: "[x] Type checks", Description: "Fast"},
		{Label: "The end-to-end suite", Description: "Slow: it needs a browser"},
	}}
	sizes = PromptQuestion{Text: "Which size?", Header: "Size", MultiSelect: true, Options: []Option{{Label: "Small", Description: "Fits"}, {Label: "Large", Description: "Roomy"}}}

	toppingsFirst  = []PromptQuestion{toppings, layout}
	toppingsSecond = []PromptQuestion{layout, toppings}
	toppingsOnly   = []PromptQuestion{toppings}
)

// named are options with these labels and no description.
func named(labels ...string) []Option { return asOptions(labels) }

// promptCall is the id of the call that shows the prompt in a test.
const promptCall = "toolu_01"

func promptReport(t *testing.T, qs []PromptQuestion) string {
	t.Helper()
	return promptReportOf(t, promptCall, qs)
}

// promptTurn is the writer's turn in which a test's prompt is shown.
const promptTurn = 4

// promptReportOf is the label of turn promptTurn, still running, in which the
// tool call id shows the prompt of qs.
func promptReportOf(t *testing.T, id string, qs []PromptQuestion) string {
	t.Helper()
	return reportJSON(t, Report{Version: ReportVersion, Writer: "test", Turn: promptTurn, Asks: []ReportAsk{}, Prompt: &Prompt{ID: id, Questions: qs}})
}

// promptOn is an agent at the prompt of qs, whose terminal shows screen.
func promptOn(t *testing.T, qs []PromptQuestion, screen string) *fakeHC {
	t.Helper()
	f := blockedOn(t, screen)
	f.report("t1", promptReport(t, qs))
	return f
}

// changed is colourAndSize after change.
func changed(change func(qs []PromptQuestion)) []PromptQuestion {
	qs := slices.Clone(colourAndSize)
	for i := range qs {
		qs[i].Options = slices.Clone(qs[i].Options)
	}
	change(qs)
	return qs
}

func TestPromptCard(t *testing.T) {
	var first Item
	for _, page := range []string{
		"first", "typing", "draft", "draft-left", "answered", "second", "submit-unanswered", "submit", "narrow-first", "narrow-submit",
	} {
		t.Run(page, func(t *testing.T) {
			its := items(t, promptOn(t, colourAndSize, readScreen(t, "screen-claude-code-prompt-"+page+".txt")))
			if len(its) != 1 {
				t.Fatalf("got %d cards, want 1", len(its))
			}
			it := its[0]
			if first.ID == "" {
				first = it
			}
			if !reflect.DeepEqual(it, first) {
				t.Errorf("card = %+v, want the one of the first page, %+v", it, first)
			}
		})
	}
	if !strings.Contains(first.ID, ":"+KindBlocked+"-") || first.Source != SourceStatus || len(first.Asks) != 2 {
		t.Fatalf("card = %+v, want a blocked one with two asks", first)
	}
	for i, q := range colourAndSize {
		if a := first.Asks[i]; a.Kind != KindBlocked || a.Text != q.Text || !slices.Equal(a.Options, q.Options) || a.MultiSelect || len(a.Actions) != 0 {
			t.Errorf("ask %d = %+v, want %+v with no buttons", i, a, q)
		}
	}
	if got, want := actionIDs(first.Actions), []string{ActAnswer, ActJump}; !slices.Equal(got, want) || first.Actions[0].Input != InputChoices {
		t.Errorf("actions = %+v, want %q", first.Actions, want)
	}
	if !strings.HasSuffix(first.ID, ":"+KindBlocked+"-"+promptCall) {
		t.Errorf("id = %s, want the label's id to name the card", first.ID)
	}
	f := blockedOn(t, readScreen(t, "screen-claude-code-prompt-second.txt"))
	f.report("t1", promptReportOf(t, "toolu_02", colourAndSize))
	if its := items(t, f); its[0].ID == first.ID || len(its[0].Asks) != 2 {
		t.Errorf("the same prompt under another call has card %+v, want another one with both questions", its[0])
	}
}

// The label's id names the card of a prompt with one question too, the card
// that the screen makes but for the question's text, whatever the cursor and a
// draft do.
func TestPromptIDNamesTheScreensCard(t *testing.T) {
	colour := []PromptQuestion{{Text: "Which colour?", Header: "Colour", Options: named("Red", "Green")}}
	fruit := []PromptQuestion{{Text: "Which fruit do you prefer?", Header: "Fruit", Options: named("Apple", "Banana", "Cherry")}}
	for screen, qs := range map[string][]PromptQuestion{
		"ask": fruit, "ask-typing": colour, "ask-draft": colour, "ask-barred": {{
			Text:    "The inbox picker fix is a draft at https://github.com/dbaggott/dnbg-plugins/pull/298. Should I send it to review now?",
			Header:  "Review",
			Options: named("Send to review, and start the reviewer (Recommended)", "Send to review, you start the reviewer", "Not yet"),
		}},
	} {
		t.Run(screen, func(t *testing.T) {
			s := readScreen(t, "screen-claude-code-"+screen+".txt")
			want := items(t, blockedOn(t, s))[0]
			got := items(t, promptOn(t, qs, s))[0]
			if !strings.HasSuffix(got.ID, ":"+KindBlocked+"-"+promptCall) {
				t.Errorf("id = %s, want the label's id to name the card", got.ID)
			}
			// The two agents' labels differ, so what was read of them does.
			want.ID, got.ID = "", ""
			want.Report, got.Report = nil, nil
			want.Former, got.Former = nil, nil
			want.Asks[0].Text = qs[0].Text
			if !reflect.DeepEqual(got, want) {
				t.Errorf("card = %+v, want the screen's with the label's question, %+v", got, want)
			}
		})
	}
}

// A terminal so narrow that the line of tabs wraps too, with questions in
// markdown, which Claude Code draws as it is.
func TestPromptCardWithWrappedTabs(t *testing.T) {
	qs := []PromptQuestion{
		{Text: "Use `go test ./...` or **bold**?\n\nSecond paragraph with a_b_c and 1. a number.", Header: "First long h", Options: named("`code` option", "**Bold** option")},
		{Text: "Two?", Header: "Second one x", Options: named("A", "B")},
		{Text: "Three?", Header: "Third header", Options: named("A", "B")},
		{Text: "Four?", Header: "Fourth heads", Options: named("C", "D")},
	}
	for _, page := range []string{"narrow-tabs", "narrow-tabs-submit"} {
		its := items(t, promptOn(t, qs, readScreen(t, "screen-claude-code-prompt-"+page+".txt")))
		if len(its[0].Asks) != 4 {
			t.Errorf("%s: asks = %+v, want 4", page, its[0].Asks)
		}
	}
}

// Claude Code before 2.1.345 draws other tabs, and a "Chat about this".
func TestPromptCardOnAnOlderClaudeCode(t *testing.T) {
	qs := []PromptQuestion{
		{Text: "Which color?", Header: "Color", Options: named("Red", "Green")},
		{Text: "Which toppings?", Header: "Toppings", Options: named("Nuts", "Sprinkles", "Cream")},
	}
	its := items(t, promptOn(t, qs, readScreen(t, "screen-claude-code-form-first.txt")))
	if len(its[0].Asks) != 2 {
		t.Errorf("asks = %+v, want 2", its[0].Asks)
	}
}

// In each of these the card is the one the screen alone makes. Where the label
// holds this prompt, its id names the card, and otherwise the screen's digest.
// The turn in the card's id is the report's when that is valid, and Herdr's
// otherwise.
func TestPromptCardFromTheScreen(t *testing.T) {
	screen := readScreen(t, "screen-claude-code-prompt-first.txt")
	want := items(t, blockedOn(t, screen))[0]
	if len(want.Asks) != 1 || len(want.Asks[0].Actions) != 3 {
		t.Fatalf("the screen's own card = %+v, want one ask with its options as buttons", want)
	}
	notTheAgents := map[string]bool{"not valid": true, "no id": true, "an ask not valid": true}
	notThisPrompt := map[string]string{
		"not valid":        "{",
		"no id":            strings.Replace(promptReport(t, colourAndSize), `"id":"`+promptCall+`",`, "", 1),
		"an ask not valid": strings.Replace(promptReport(t, colourAndSize), `"asks":[]`, `"asks":[{"kind":"check","text":""}]`, 1),
		"no prompt":        reportJSON(t, Report{Version: ReportVersion, Writer: "test", Turn: promptTurn, Asks: []ReportAsk{}}),
		"one question":     promptReport(t, colourAndSize[:1]),
	}
	thisPrompt := map[string]string{
		"same texts": promptReport(t, changed(func(qs []PromptQuestion) { qs[1].Text = qs[0].Text })),
	}
	for name, change := range map[string]func(qs []PromptQuestion){
		"an earlier prompt, by its text":    func(qs []PromptQuestion) { qs[0].Text = "Which colour?" },
		"an earlier prompt, by its options": func(qs []PromptQuestion) { qs[0].Options[1].Label = "Blue" },
		"an earlier prompt, by its length":  func(qs []PromptQuestion) { qs[0].Options = qs[0].Options[:1] },
		"an earlier prompt, by its headers": func(qs []PromptQuestion) { qs[1].Header = "Weight" },
	} {
		notThisPrompt[name] = promptReport(t, changed(change))
	}
	for name, change := range map[string]func(qs []PromptQuestion){
		"several answers, where the screen has no check boxes": func(qs []PromptQuestion) { qs[0].MultiSelect = true },
	} {
		notThisPrompt[name] = promptReport(t, changed(change))
	}
	for named, labels := range map[bool]map[string]string{false: notThisPrompt, true: thisPrompt} {
		for name, label := range labels {
			t.Run(name, func(t *testing.T) {
				f := blockedOn(t, screen)
				f.report("t1", label)
				got, want := items(t, f)[0], want
				turn, key := WriterTurn(promptTurn), want.Asks[0].Key
				if notTheAgents[name] {
					turn = CountedTurn(7)
				}
				if named {
					key = KindBlocked + "-" + promptCall
				}
				want.ID = id("t1", turn, key)
				if named {
					// The label alone says what an option's author wrote of it,
					// and has the question without the screen's tabs.
					want.Asks = slices.Clone(want.Asks)
					want.Asks[0].Text = colourAndSize[0].Text
					want.Asks[0].Actions = slices.Clone(want.Asks[0].Actions)
					want.Asks[0].Actions[0].Description, want.Asks[0].Actions[1].Description = "Warm", "Calm"
				}
				got.Report, want.Report = nil, nil
				got.Former, want.Former = nil, nil
				if !reflect.DeepEqual(got, want) {
					t.Errorf("card = %+v, want %+v", got, want)
				}
			})
		}
	}
	t.Run("a permission prompt", func(t *testing.T) {
		f := promptOn(t, colourAndSize, readScreen(t, "screen-claude-code-permission.txt"))
		if got := items(t, f)[0]; len(got.Asks) != 1 || got.prompt != nil || strings.HasSuffix(got.ID, promptCall) {
			t.Errorf("card = %+v, want the screen's, named by its digest", got)
		}
	})
}

// A plain question's card has the question as its author wrote it, however the
// terminal wraps it.
func TestPlainQuestionIsNotWrapped(t *testing.T) {
	q := PromptQuestion{Text: "Which fruit do you prefer?", Header: "Fruit", Options: []Option{{Label: "Apple"}, {Label: "Banana"}, {Label: "Cherry"}}}
	drawn := readScreen(t, "screen-claude-code-ask.txt")
	wrapped := strings.Replace(drawn, "  "+q.Text, "  Which fruit do\n  you prefer?", 1)
	if wrapped == drawn {
		t.Fatal("the screen does not have the question")
	}
	got := items(t, promptOn(t, []PromptQuestion{q}, wrapped))[0]
	if len(got.Asks) != 1 || got.Asks[0].Text != q.Text || len(got.Asks[0].Actions) != 4 {
		t.Errorf("asks = %+v, want %q with a button for each option", got.Asks, q.Text)
	}
}

// A list typed into the text box of a plain question is not its options.
func TestTypedListIsNotOptions(t *testing.T) {
	drawn := readScreen(t, "screen-claude-code-ask-draft.txt")
	want, ok := ReadPicker("claude-code", drawn)
	at := strings.Index(drawn, "\n  ❯ 3. ")
	if !ok || at < 0 {
		t.Fatal("the screen does not have a draft in option 3")
	}
	end := at + 1 + strings.Index(drawn[at+1:], "\n")
	got, ok := ReadPicker("claude-code", drawn[:end]+"\n       1. capers\n       2. anchovies"+drawn[end:])
	if !ok || !reflect.DeepEqual(got, want) {
		t.Errorf("picker = %+v, %v, want %+v", got, ok, want)
	}
}

// Only a harness whose definition fills in a prompt gets its card, and a
// definition's answer alone decides which questions it fills in.
func TestPromptCardByHarness(t *testing.T) {
	screen := readScreen(t, "screen-claude-code-prompt-first.txt")
	for app := range harnesses {
		f := promptOn(t, colourAndSize, screen)
		f.terms["t1"].Status.App = app
		if got := items(t, f)[0]; (len(got.Asks) == 2) != (app == "claude-code") {
			t.Errorf("%s: card = %+v", app, got)
		}
	}
	f := promptOn(t, colourAndSize, screen)
	f.terms["t1"].Status.App = "unknown"
	if got := items(t, f)[0]; len(got.Asks) != 1 {
		t.Errorf("unknown: card = %+v", got)
	}

	harnesses["test-harness"] = noLongQuestions{}
	t.Cleanup(func() { delete(harnesses, "test-harness") })
	for _, c := range []struct {
		long bool
		want int
	}{{false, 2}, {true, 1}} {
		qs, s := colourAndSize, screen
		if !c.long {
			qs = changed(func(qs []PromptQuestion) { qs[0].Text = "Which colour?" })
			s = strings.Replace(s, colourAndSize[0].Text, qs[0].Text, 1)
		}
		f := promptOn(t, qs, s)
		f.terms["t1"].Status.App = "test-harness"
		if got := items(t, f)[0]; len(got.Asks) != c.want {
			t.Errorf("long question %v: asks = %+v, want %d", c.long, got.Asks, c.want)
		}
	}
}

// noLongQuestions is Claude Code's definition, except that Send fills in no
// question longer than a few words.
type noLongQuestions struct{ claudeCode }

func (noLongQuestions) fills(q PromptQuestion) bool { return len(q.Text) < 20 }

// formModel is Claude Code's prompt, as it was seen to take keys on 2.1.345.
// TestFormModel holds what it draws to the recorded pages.
type formModel struct {
	qs []PromptQuestion
	// at is the page, len(qs) the submit page, and gone is after it.
	// The cursor is past the typed option on the button of a question that
	// takes several answers.
	at, cursor int
	gone       bool
	// ticks are the ticked options of each question that takes several answers,
	// the typed one's last.
	ticks [][]bool
	// choice is each other question's answered option, the typed one's included, or
	// 0, and drafts what each text box holds.
	choice []int
	drafts []string
	// stuck is a key that does nothing.
	stuck string
}

func newForm(qs []PromptQuestion) *formModel {
	m := &formModel{qs: qs, cursor: 1, choice: make([]int, len(qs)), drafts: make([]string, len(qs)), ticks: make([][]bool, len(qs))}
	for i, q := range qs {
		m.ticks[i] = make([]bool, len(q.Options)+1)
	}
	return m
}

// answered reports whether question i has an answer.
func (m *formModel) answered(i int) bool {
	return m.choice[i] > 0 || slices.Contains(m.ticks[i], true)
}

// confirm goes on from the page's button.
func (m *formModel) confirm() {
	if len(m.qs) == 1 {
		m.gone = true
		return
	}
	m.open(m.at + 1)
}

func (m *formModel) typed() int { return len(m.qs[m.at].Options) + 1 }

func (m *formModel) open(at int) {
	m.at, m.cursor = at, 1
	if at < len(m.qs) && m.choice[at] > 0 && m.choice[at] < m.typed() {
		m.cursor = m.choice[at]
	}
}

func (m *formModel) take(cmd, input string) string {
	switch {
	case m.gone || input == m.stuck:
	case cmd == "send":
		if m.at < len(m.qs) && m.cursor == m.typed() {
			m.drafts[m.at] += input
			if m.qs[m.at].MultiSelect {
				m.ticks[m.at][m.typed()-1] = true
				m.cursor++
				break
			}
			m.choice[m.at] = m.typed()
			m.open(m.at + 1)
		}
	default:
		m.key(input)
	}
	return m.draw()
}

func (m *formModel) key(key string) {
	n, err := strconv.Atoi(key)
	if m.at == len(m.qs) {
		switch {
		case key == "left":
			m.open(m.at - 1)
		case err == nil && n <= 2:
			m.gone = true
		}
		return
	}
	inBox := m.cursor == m.typed()
	draft := &m.drafts[m.at]
	several := m.qs[m.at].MultiSelect
	last := m.typed()
	if several {
		last++
	}
	switch {
	case m.cursor > m.typed() && key != "up":
		if key == "enter" {
			m.confirm()
		}
	case key == "up":
		m.cursor = max(1, m.cursor-1)
	case key == "down":
		m.cursor = min(last, m.cursor+1)
	case inBox && key == "ctrl+u":
		// It takes a line's text, then the line break before it.
		if i := strings.LastIndex(*draft, "\n"); i == len(*draft)-1 && i >= 0 {
			*draft = (*draft)[:i]
		} else {
			*draft = (*draft)[:i+1]
		}
		if *draft == "" && m.choice[m.at] == m.typed() {
			m.choice[m.at] = 0
		}
		if *draft == "" {
			m.ticks[m.at][m.typed()-1] = false
		}
	case inBox && err == nil:
		*draft += key
	case inBox:
	case key == "left":
		m.open(max(0, m.at-1))
	case several && err == nil && n <= m.typed():
		m.ticks[m.at][n-1] = !m.ticks[m.at][n-1]
	case err == nil && n < m.typed(), err == nil && n == m.typed() && *draft != "":
		m.choice[m.at] = n
		m.open(m.at + 1)
	case err == nil && n == m.typed():
		m.cursor = n
	}
}

// answers are what the agent gets: each question's option or text, and its note.
func (m *formModel) answers() []string {
	var out []string
	for i, q := range m.qs {
		if q.MultiSelect {
			var ticked []string
			for o, on := range m.ticks[i] {
				switch {
				case on && o < len(q.Options):
					ticked = append(ticked, q.Options[o].Label)
				case on:
					ticked = append(ticked, m.drafts[i])
				}
			}
			out = append(out, strings.Join(ticked, " + "))
			continue
		}
		switch c := m.choice[i]; {
		case c == 0:
			out = append(out, "")
		case c <= len(q.Options) && m.drafts[i] != "":
			out = append(out, q.Options[c-1].Label+" note: "+m.drafts[i])
		case c <= len(q.Options):
			out = append(out, q.Options[c-1].Label)
		default:
			out = append(out, m.drafts[i])
		}
	}
	return out
}

func (m *formModel) draw() string {
	if m.gone {
		return "────\n❯ \n────\n"
	}
	var b strings.Builder
	b.WriteString(strings.Repeat("─", 200) + "\n  Ask ")
	if len(m.qs) == 1 {
		b.WriteString("· ")
	}
	mark := func(on bool) string {
		if on {
			return " ✔"
		}
		return ""
	}
	for i, q := range m.qs {
		b.WriteString(" " + q.Header + mark(len(m.qs) > 1 && m.answered(i)) + "  ")
	}
	if len(m.qs) > 1 {
		b.WriteString(" Submit")
	}
	b.WriteString("\n\n")
	line := func(n int, label string) {
		cursor := "  "
		if n == m.cursor {
			cursor = "❯ "
		}
		fmt.Fprintf(&b, "  %s%d. %s\n", cursor, n, label)
	}
	if m.at == len(m.qs) {
		for i, q := range m.qs {
			answer := m.answers()[i]
			if answer == "" {
				answer = "Not answered"
			}
			b.WriteString("  " + q.Header + ":  " + answer + "\n")
		}
		b.WriteString("\n")
		line(1, "Submit answers")
		line(2, "Cancel")
	} else {
		q := m.qs[m.at]
		b.WriteString("  " + q.Text + "\n")
		for i, o := range q.Options {
			line(i+1, m.box(i+1)+o.Label+mark(m.choice[m.at] == i+1))
			b.WriteString("       " + o.Description + "\n")
		}
		draft := m.drafts[m.at]
		if draft == "" {
			draft = "Type something else"
		}
		own, rest, more := strings.Cut(draft, "\n")
		line(m.typed(), m.box(m.typed())+own+mark(m.choice[m.at] == m.typed()))
		if more {
			b.WriteString("       " + strings.ReplaceAll(rest, "\n", "\n       ") + "\n")
		}
		if q.MultiSelect {
			button := "   Next"
			if len(m.qs) == 1 {
				button = "   Submit"
			}
			if m.cursor > m.typed() {
				button = "❯" + button[1:]
			}
			b.WriteString("  " + button + "\n")
		}
	}
	footer := "enter to select"
	switch several := m.at < len(m.qs) && m.qs[m.at].MultiSelect; {
	case several && m.cursor >= m.typed():
		footer = "enter to confirm"
	case several:
		footer = "space to toggle"
	case m.at < len(m.qs) && m.cursor == m.typed():
		footer = "enter to submit"
	}
	b.WriteString("\n  ↑/↓ to navigate · " + footer + " · esc to cancel\n")
	return b.String()
}

// box is the check box of option n of the page, if it has one.
func (m *formModel) box(n int) string {
	switch {
	case !m.qs[m.at].MultiSelect:
		return ""
	case m.ticks[m.at][n-1]:
		return "[✔] "
	}
	return "[ ] "
}

// after is the prompt after inputs, each a key, or "type:" and what is typed
// into the page's box.
func (m *formModel) after(inputs ...string) *formModel {
	for _, in := range inputs {
		if text, ok := strings.CutPrefix(in, "type:"); ok {
			m.drafts[m.at] = text
			m.cursor = m.typed()
			m.ticks[m.at][m.cursor-1] = m.qs[m.at].MultiSelect
		} else {
			m.key(in)
		}
	}
	return m
}

// The model draws, after the same keys, the page that was recorded.
func TestFormModel(t *testing.T) {
	cases := []struct {
		page string
		qs   []PromptQuestion
		keys []string
	}{
		{"prompt-first", colourAndSize, nil},
		{"prompt-typing", colourAndSize, []string{"3"}},
		{"prompt-draft", colourAndSize, []string{"type:teal"}},
		{"prompt-draft-left", colourAndSize, []string{"type:teal", "up"}},
		{"prompt-second", colourAndSize, []string{"1"}},
		{"prompt-answered", colourAndSize, []string{"type:teal", "up", "1", "2", "left", "left"}},
		{"prompt-submit", colourAndSize, []string{"type:teal", "up", "1", "2"}},
		{"multi-first", toppingsFirst, nil},
		{"multi-ticked", toppingsFirst, []string{"1", "3"}},
		{"multi-draft", toppingsFirst, []string{"1", "3", "type:capers"}},
		{"multi-draft-left", toppingsFirst, []string{"1", "3", "type:capers", "up"}},
		{"multi-next", toppingsFirst, []string{"1", "3", "type:capers", "down"}},
		{"multi-second", toppingsSecond, []string{"2", "2"}},
		{"multi-submit", toppingsSecond, []string{"2", "1", "down", "down", "down", "down", "enter"}},
		{"multi-only", toppingsOnly, nil},
		{"multi-only-box-ticked", toppingsOnly, []string{"2", "down", "down", "4"}},
		{"multi-only-draft-left", toppingsOnly, []string{"2", "type:x", "up"}},
		{"multi-only-submit", toppingsOnly, []string{"2", "type:x", "down"}},
		{"multi-only-list", toppingsOnly, []string{"2", "type:Some extras:\n1. capers\n2. anchovies", "down"}},
		{"multi-narrow-typing", toppingsFirst, []string{"4", "4", "down", "down", "down"}},
		{"multi-narrow-draft", []PromptQuestion{checks, sizes}, []string{"1", "2", "type:and a smoke test\non staging"}},
		{"multi-narrow-draft-left", []PromptQuestion{checks, sizes}, []string{"1", "2", "type:and a smoke test\non staging", "up"}},
	}
	for _, c := range cases {
		t.Run(c.page, func(t *testing.T) {
			m := newForm(c.qs).after(c.keys...)
			got, ok := claudeCode{}.page(m.draw(), c.qs)
			want, recorded := claudeCode{}.page(readScreen(t, "screen-claude-code-"+c.page+".txt"), c.qs)
			if !ok || !recorded {
				t.Fatalf("read the model's page: %v, the recorded one: %v", ok, recorded)
			}
			got.question, got.drawn, want.question, want.drawn = nil, nil, nil, nil
			if len(want.labels) == len(got.labels) && strings.Contains(c.page, "narrow") {
				// The narrow terminal wraps a label, and a description below it.
				got.labels, want.labels = nil, nil
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("the model draws %+v, and Claude Code %+v", got, want)
			}
		})
	}
}

// answerPrompt presses Answer on t1's card with an answer for each ask, an
// option of the ask by its name and anything else as a text.
func answerPrompt(t *testing.T, f *fakeHC, answers ...string) ActResult {
	t.Helper()
	it := items(t, f)[0]
	p := Press{ItemID: it.ID, ActionID: ActAnswer}
	for i, a := range answers {
		answer := Answer{Ask: it.Asks[i].Key}
		if slices.ContainsFunc(it.Asks[i].Options, func(o Option) bool { return o.Label == a }) {
			answer.Options = []string{a}
		} else {
			answer.Text = a
		}
		p.Answers = append(p.Answers, answer)
	}
	return f.inbox().Act(t.Context(), p)
}

func TestAnswerPrompt(t *testing.T) {
	starts := map[string][]string{
		"the first page":                         nil,
		"a later page with the first answered":   {"1"},
		"a later page with the first typed":      {"type:teal", "up", "3"},
		"a box open":                             {"3"},
		"a box open with a draft":                {"type:teal"},
		"a box open with a draft of three lines": {"type:teal\n\nor so"},
		"a later page's box open with a draft":   {"1", "type:huge"},
		"a draft left in a box":                  {"type:teal", "up"},
		"the submit page":                        {"1", "2"},
		"the submit page, with a note":           {"type:teal", "up", "1", "2"},
	}
	for name, keys := range starts {
		for _, want := range [][]string{{"Red", "Large"}, {"crimson,\nalmost", "Small"}, {"Red", "2 metres"}} {
			t.Run(name+", "+want[0]+", "+want[1], func(t *testing.T) {
				m := newForm(colourAndSize).after(keys...)
				f := promptOn(t, colourAndSize, m.draw())
				f.react = m.take
				if res := answerPrompt(t, f, want...); res.Result != ResultOK {
					t.Fatalf("press = %+v", res)
				}
				if !m.gone || !slices.Equal(m.answers(), want) {
					t.Errorf("submitted %v with %q, want %q; wrote %q", m.gone, m.answers(), want, f.writes())
				}
			})
		}
	}
}

func TestAnswerPromptRefused(t *testing.T) {
	f := promptOn(t, colourAndSize, newForm(colourAndSize).draw())
	it := items(t, f)[0]
	first, second := it.Asks[0].Key, it.Asks[1].Key
	cases := map[string]struct {
		answers []Answer
		err     string
	}{
		"none":                 {nil, "question 1 has no answer"},
		"one missing":          {[]Answer{{Ask: first, Options: []string{"Red"}}}, "question 2 has no answer"},
		"one blank":            {[]Answer{{Ask: first, Text: " \n"}, {Ask: second, Options: []string{"Small"}}}, "question 1 has no answer"},
		"an option and a text": {[]Answer{{Ask: first, Options: []string{"Red"}, Text: "ish"}, {Ask: second, Options: []string{"Small"}}}, "both"},
		"two options to a question that takes one": {[]Answer{{Ask: first, Options: []string{"Red", "A quiet green that stays readable on a dark background and in print"}}, {Ask: second, Options: []string{"Small"}}}, "takes one option"},
		"two to one question":                      {[]Answer{{Ask: first, Options: []string{"Red"}}, {Ask: first, Text: "ish"}, {Ask: second, Options: []string{"Small"}}}, "two answers"},
		"an option it has not":                     {[]Answer{{Ask: first, Options: []string{"Blue"}}, {Ask: second, Options: []string{"Small"}}}, "no option"},
		"another's option":                         {[]Answer{{Ask: first, Options: []string{"Small"}}, {Ask: second, Options: []string{"Small"}}}, "no option"},
		"an ask that is stale":                     {[]Answer{{Ask: "gone", Options: []string{"Red"}}, {Ask: second, Options: []string{"Small"}}}, ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			res := f.inbox().Act(t.Context(), Press{ItemID: it.ID, ActionID: ActAnswer, Answers: c.answers, Text: "Red"})
			if c.err == "" && res.Result != ResultStale || c.err != "" && (res.Result != ResultError || !strings.Contains(res.Message, c.err)) {
				t.Errorf("press = %+v, want %q", res, c.err)
			}
		})
	}
	if w := f.writes(); len(w) != 0 {
		t.Errorf("writes = %q, want none", w)
	}
}

func TestAnswerPromptStops(t *testing.T) {
	prompt := newForm(colourAndSize).draw()
	another := strings.Replace(prompt, "Which colour", "What colour", 1)
	const none = "Answered: none. Not answered: 1 ("
	const one = "Answered: 1 ("
	cases := []struct {
		name string
		// screen is what the terminal shows once the card is listed and the
		// press has found it, and stuck a key that does nothing.
		screen, stuck string
		start         []string
		writes        [][]string
		err           string
	}{
		{"another page before any key", another, "", nil, nil, none},
		{"no longer at the prompt", answered, "", nil, nil, none},
		{"going back does not redraw", "", "left", []string{"1"}, [][]string{keyPress("left")}, none},
		{"the first answer does not redraw", "", "1", nil, [][]string{keyPress("1")}, none},
		{"the second answer does not redraw", "", "2", nil, [][]string{keyPress("1"), keyPress("2")}, one},
		{"the box does not empty", "", "ctrl+u", []string{"type:teal"}, [][]string{keyPress("ctrl+u")}, none},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newForm(colourAndSize).after(c.start...)
				m.stuck = c.stuck
				f := promptOn(t, colourAndSize, m.draw())
				f.react = m.take
				if c.screen != "" {
					f.afterReads = map[int]string{2: c.screen}
				}
				res := answerPrompt(t, f, "Red", "Large")
				if res.Result != ResultError || !strings.Contains(res.Message, "not submitted") || !strings.Contains(res.Message, c.err) {
					t.Errorf("press = %+v, want an error with %q", res, c.err)
				}
				if got := f.writes(); !reflect.DeepEqual(got, c.writes) {
					t.Errorf("writes = %q, want %q", got, c.writes)
				}
			})
		})
	}
	t.Run("the prompt does not go", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := promptOn(t, colourAndSize, prompt)
			m := newForm(colourAndSize)
			f.react = func(cmd, input string) string {
				if m.at == 2 {
					return m.draw()
				}
				return m.take(cmd, input)
			}
			res := answerPrompt(t, f, "Red", "Large")
			if res.Result != ResultError || !strings.Contains(res.Message, "Not answered: none. ") {
				t.Errorf("press = %+v, want an error that says both were answered", res)
			}
		})
	})
}

// After a Send that stopped halfway, the card is still there and another starts
// again from the first question.
func TestAnswerPromptAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newForm(colourAndSize)
		m.stuck = "2"
		f := promptOn(t, colourAndSize, m.draw())
		f.react = m.take
		if res := answerPrompt(t, f, "Red", "Large"); res.Result != ResultError {
			t.Fatalf("first press = %+v, want an error", res)
		}
		m.stuck = ""
		if res := answerPrompt(t, f, "crimson", "Large"); res.Result != ResultOK || !slices.Equal(m.answers(), []string{"crimson", "Large"}) {
			t.Errorf("second press = %+v, answers %q", res, m.answers())
		}
	})
}

func TestPromptIsClaudeCodes(t *testing.T) {
	f := promptOn(t, colourAndSize, readScreen(t, "screen-claude-code-prompt-first.txt"))
	f.terms["t1"].Status = &herdr.Status{App: "codex", State: StateBlocked}
	if it := items(t, f)[0]; it.prompt != nil {
		t.Errorf("card = %+v, want none of the label's questions", it)
	}
}

// A prompt with a question that takes several answers has one card, the same on
// each page, also when that is its only question.
func TestPromptCardWithSeveralAnswers(t *testing.T) {
	for _, c := range []struct {
		qs    []PromptQuestion
		pages []string
	}{
		{toppingsFirst, []string{"first", "ticked", "draft", "draft-left", "next", "narrow-typing"}},
		{toppingsSecond, []string{"second", "submit"}},
		{toppingsOnly, []string{"only", "only-box-ticked", "only-draft-left", "only-submit"}},
		{[]PromptQuestion{checks, sizes}, []string{"narrow-draft", "narrow-draft-left"}},
	} {
		var first Item
		for _, page := range c.pages {
			it := items(t, promptOn(t, c.qs, readScreen(t, "screen-claude-code-multi-"+page+".txt")))[0]
			if first.ID == "" {
				first = it
			}
			if !reflect.DeepEqual(it, first) {
				t.Errorf("%s: card = %+v, want the one of the first page, %+v", page, it, first)
			}
		}
		if len(first.Asks) != len(c.qs) || !slices.Equal(actionIDs(first.Actions), []string{ActAnswer, ActJump}) {
			t.Fatalf("card = %+v, want an ask for each of %+v and one Answer", first, c.qs)
		}
		for i, q := range c.qs {
			if a := first.Asks[i]; a.Text != q.Text || !slices.Equal(a.Options, q.Options) || a.MultiSelect != q.MultiSelect || len(a.Actions) != 0 {
				t.Errorf("ask %d = %+v, want %+v with no buttons", i, a, q)
			}
		}
	}
}

// A page with check boxes that no label describes has no option buttons, and a
// prompt of a Claude Code whose buttons were not seen to work has no card of
// its own from its first page on.
func TestSeveralAnswersWithoutACard(t *testing.T) {
	if it := items(t, blockedOn(t, readScreen(t, "screen-claude-code-multi-first.txt")))[0]; len(it.Asks) != 1 || len(it.Asks[0].Actions) != 0 {
		t.Errorf("without a label: card = %+v, want no options", it)
	}
	color := PromptQuestion{Text: "Which color?", Header: "Color", Options: named("Red", "Green")}
	older := PromptQuestion{Text: "Which toppings?", Header: "Toppings", MultiSelect: true, Options: named("Nuts", "Sprinkles", "Cream")}
	for _, page := range []string{"form-first", "form-multi-select", "form-submit"} {
		if it := items(t, promptOn(t, []PromptQuestion{color, older}, readScreen(t, "screen-claude-code-"+page+".txt")))[0]; it.prompt != nil {
			t.Errorf("%s of an older Claude Code: card = %+v, want the screen's", page, it)
		}
	}
}

// Two prompts whose options differ in their descriptions alone are two cards,
// and a press on the first is stale at the second.
func TestPromptPressIsStaleAtAnotherCall(t *testing.T) {
	m := newForm(toppingsOnly)
	f := promptOn(t, toppingsOnly, m.draw())
	it := items(t, f)[0]
	other := toppings
	other.Options = []Option{{Label: "Cheese", Description: "Blue"}, {Label: "Olives", Description: "Black"}, {Label: "Basil", Description: "Dried"}}
	f.report("t1", promptReportOf(t, "toolu_02", []PromptQuestion{other}))
	f.screens["t1"] = newForm([]PromptQuestion{other}).draw()
	res := f.inbox().Act(t.Context(), Press{ItemID: it.ID, ActionID: ActAnswer, Answers: []Answer{{Ask: it.Asks[0].Key, Options: []string{"Cheese"}}}})
	if res.Result != ResultStale || len(f.writes()) != 0 {
		t.Errorf("press = %+v, wrote %q, want a stale one that presses nothing", res, f.writes())
	}
}

// pressAnswer presses Answer on t1's card with answers, one for each ask.
func pressAnswer(t *testing.T, f *fakeHC, answers ...Answer) ActResult {
	t.Helper()
	it := items(t, f)[0]
	for i := range answers {
		answers[i].Ask = it.Asks[i].Key
	}
	return f.inbox().Act(t.Context(), Press{ItemID: it.ID, ActionID: ActAnswer, Answers: answers})
}

func TestAnswerSeveral(t *testing.T) {
	several := []struct {
		answer Answer
		want   string
	}{
		{Answer{Options: []string{"Olives"}}, "Olives"},
		{Answer{Options: []string{"Basil", "Cheese"}}, "Cheese + Basil"},
		{Answer{Text: "capers,\nmany"}, "capers,\nmany"},
		{Answer{Options: []string{"Olives"}, Text: "capers"}, "Olives + capers"},
		{Answer{Text: "1. capers\n2. anchovies"}, "1. capers\n2. anchovies"},
		{Answer{Text: "\nMore:\n1. capers\n"}, "More:\n1. capers"},
	}
	prompts := []struct {
		name   string
		qs     []PromptQuestion
		starts map[string][]string
	}{
		{"first", toppingsFirst, map[string][]string{
			"the first page":               nil,
			"ticked":                       {"1", "3"},
			"every option ticked":          {"1", "2", "3", "4"},
			"a draft of two lines":         {"1", "type:teal\nor so"},
			"a draft left":                 {"2", "type:teal", "up"},
			"the button":                   {"1", "type:teal", "down"},
			"the button, with no draft":    {"1", "down", "down", "down", "down"},
			"the next page":                {"1", "type:teal", "down", "enter"},
			"the next page's box, a draft": {"down", "down", "down", "down", "enter", "type:wide"},
			"the submit page":              {"1", "3", "down", "down", "down", "down", "enter", "1"},
		}},
		{"second", toppingsSecond, map[string][]string{
			"the first page":  nil,
			"ticked":          {"2", "1", "3"},
			"the button":      {"2", "1", "type:teal", "down"},
			"the submit page": {"2", "1", "type:teal", "down", "enter"},
		}},
		{"only", toppingsOnly, map[string][]string{
			"the first page": nil,
			"ticked":         {"1", "3"},
			"a draft":        {"1", "type:teal"},
			"a list":         {"1", "type:Some:\n1. teal\n2. grey"},
			"the button":     {"1", "type:teal", "down"},
		}},
	}
	for _, p := range prompts {
		for start, keys := range p.starts {
			for _, c := range several {
				t.Run(p.name+", "+start+", "+c.want, func(t *testing.T) {
					m := newForm(p.qs).after(keys...)
					f := promptOn(t, p.qs, m.draw())
					f.react = m.take
					var answers []Answer
					var want []string
					for _, q := range p.qs {
						if q.MultiSelect {
							answers, want = append(answers, c.answer), append(want, c.want)
						} else {
							answers, want = append(answers, Answer{Options: []string{"Stacked"}}), append(want, "Stacked")
						}
					}
					if res := pressAnswer(t, f, answers...); res.Result != ResultOK {
						t.Fatalf("press = %+v, wrote %q", res, f.writes())
					}
					if !m.gone || !slices.Equal(m.answers(), want) {
						t.Errorf("submitted %v with %q, want %q; wrote %q", m.gone, m.answers(), want, f.writes())
					}
				})
			}
		}
	}
}

func TestAnswerSeveralRefused(t *testing.T) {
	f := promptOn(t, toppingsFirst, newForm(toppingsFirst).draw())
	stacked := Answer{Options: []string{"Stacked"}}
	for err, answers := range map[string][]Answer{
		"question 1 has no answer":           {{Text: " "}, stacked},
		`question 1 has no option "Stacked"`: {{Options: []string{"Cheese", "Stacked"}}, stacked},
		"question 2 takes one option, not 2": {{Options: []string{"Cheese"}}, {Options: []string{"Stacked", "Side by side"}}},
	} {
		if res := pressAnswer(t, f, answers...); res.Result != ResultError || !strings.Contains(res.Message, err) {
			t.Errorf("press = %+v, want %q", res, err)
		}
	}
	if w := f.writes(); len(w) != 0 {
		t.Errorf("writes = %q, want none", w)
	}
}

func TestAnswerSeveralStops(t *testing.T) {
	for stuck, c := range map[string]struct {
		writes [][]string
		err    string
	}{
		"2":     {[][]string{keyPress("1"), keyPress("2")}, "Answered: none. "},
		"down":  {[][]string{keyPress("1"), keyPress("2"), keyPress("down")}, "Answered: none. "},
		"enter": {[][]string{keyPress("1"), keyPress("2"), keyPress("down"), keyPress("down"), keyPress("down"), keyPress("down"), keyPress("enter")}, "Not answered: 1 (Which toppings?), 2 (Which layout?)"},
	} {
		t.Run(stuck, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				// Cheese is ticked and not chosen, and Olives the other way round.
				m := newForm(toppingsFirst).after("1")
				m.stuck = stuck
				f := promptOn(t, toppingsFirst, m.draw())
				f.react = m.take
				res := pressAnswer(t, f, Answer{Options: []string{"Olives"}}, Answer{Options: []string{"Stacked"}})
				if res.Result != ResultError || !strings.Contains(res.Message, "not submitted") || !strings.Contains(res.Message, c.err) {
					t.Errorf("press = %+v, want an error with %q", res, c.err)
				}
				if got := f.writes(); !reflect.DeepEqual(got, c.writes) {
					t.Errorf("writes = %q, want %q", got, c.writes)
				}
			})
		})
	}
}
