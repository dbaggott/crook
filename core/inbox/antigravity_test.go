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

// The prompts that the screen-antigravity-form-*.txt pages were recorded from.
var (
	agyColour   = PromptQuestion{Text: "Which colour?", Options: named("Red", "Green")}
	agyToppings = PromptQuestion{Text: "Which toppings?", Options: named("Cheese", "Olives", "Basil"), MultiSelect: true}
	agySize     = PromptQuestion{Text: "Which size?", Options: named("Small", "Large")}
	agyForm     = []PromptQuestion{agyColour, agyToppings, agySize}
	agyNarrow   = []PromptQuestion{{
		Text: "After weighing the migration risk and the staffing plan for January, which of the release trains should carry the database change?",
		Options: named("The early January train, even though the on-call rota is thin that week and rollback needs the vendor",
			"The late January train"),
		MultiSelect: true,
	}, agySize}
)

// agyModel is Antigravity CLI's prompt, as it was seen to take keys on 1.6.4.
// TestAgyModel holds what it draws to the recorded pages.
type agyModel struct {
	qs         []PromptQuestion
	at, cursor int
	open       bool
	draft      string
	// ticks are the options ticked, or the one chosen, of each question, and
	// kept the text sent for it.
	ticks [][]bool
	kept  []string
	// gone is after the prompt was submitted, and skipped whether "esc" did it.
	gone, skipped bool
	// stuck is a key that does nothing.
	stuck string
}

func newAgy(qs []PromptQuestion) *agyModel {
	m := &agyModel{qs: qs, cursor: 1, kept: make([]string, len(qs)), ticks: make([][]bool, len(qs))}
	for i, q := range qs {
		m.ticks[i] = make([]bool, len(q.Options))
	}
	return m
}

func (m *agyModel) typed() int { return len(m.qs[m.at].Options) + 1 }

func (m *agyModel) goTo(at int) {
	if at == len(m.qs) {
		m.gone = true
		return
	}
	m.at, m.open, m.cursor = at, false, 1
	if i := slices.Index(m.ticks[at], true); i >= 0 {
		m.cursor = i + 1
	} else if m.kept[at] != "" {
		m.cursor = m.typed()
	}
}

func (m *agyModel) take(cmd, input string) string {
	switch {
	case m.gone || input == m.stuck:
	case cmd == "send":
		if m.open {
			m.draft += input
			m.key("enter")
		}
	default:
		m.key(input)
	}
	return m.draw()
}

func (m *agyModel) key(key string) {
	several := m.qs[m.at].MultiSelect
	if m.open {
		switch key {
		case "ctrl+u":
			m.draft = m.draft[:strings.LastIndex(m.draft, "\n")+1]
		case "backspace":
			m.draft = m.draft[:max(0, len(m.draft)-1)]
		case "esc":
			m.open = false
		case "enter":
			m.kept[m.at] = m.draft
			if !several {
				clear(m.ticks[m.at])
			}
			m.goTo(m.at + 1)
		default:
			m.draft += key
		}
		return
	}
	choose := func(n int) {
		m.cursor = n
		switch {
		case n == m.typed():
			m.open, m.draft = true, m.kept[m.at]
		case several:
			m.ticks[m.at][n-1] = !m.ticks[m.at][n-1]
		default:
			clear(m.ticks[m.at])
			m.ticks[m.at][n-1], m.kept[m.at] = true, ""
			m.goTo(m.at + 1)
		}
	}
	n, err := strconv.Atoi(key)
	switch {
	case err == nil && n >= 1 && n <= m.typed():
		choose(n)
	case key == "up":
		m.cursor = max(1, m.cursor-1)
	case key == "down":
		m.cursor = min(m.typed(), m.cursor+1)
	case key == "left":
		m.goTo(max(0, m.at-1))
	case key == "enter" && several && m.cursor < m.typed():
		m.goTo(m.at + 1)
	case key == "enter":
		choose(m.cursor)
	case key == "esc":
		m.gone, m.skipped = true, true
	}
}

// answers are what the agent gets.
func (m *agyModel) answers() []string {
	var out []string
	for i, q := range m.qs {
		var got []string
		for o, on := range m.ticks[i] {
			if on {
				got = append(got, q.Options[o].Label)
			}
		}
		if m.kept[i] != "" {
			got = append(got, m.kept[i])
		}
		out = append(out, strings.Join(got, ", "))
	}
	return out
}

func (m *agyModel) draw() string {
	if m.gone {
		return "────\n>\n────\n? for shortcuts\n"
	}
	q := m.qs[m.at]
	var b strings.Builder
	fmt.Fprintf(&b, "Question\n%s\n\nQuestion %d/%d: %s\n\n", strings.Repeat("─", 200), m.at+1, len(m.qs), q.Text)
	line := func(n int, label string) {
		cursor := " "
		if n == m.cursor {
			cursor = ">"
		}
		fmt.Fprintf(&b, "%s %d. %s\n", cursor, n, label)
	}
	for i, o := range q.Options {
		mark := ""
		switch on := m.ticks[m.at][i]; {
		case q.MultiSelect && on:
			mark = "[x] "
		case q.MultiSelect:
			mark = "[ ] "
		case on:
			mark = "✓ "
		}
		line(i+1, mark+o.Label)
	}
	if kept := m.kept[m.at]; kept == "" {
		line(m.typed(), "Write-in...")
	} else {
		line(m.typed(), "✓ "+strings.ReplaceAll(kept, "\n", " "))
	}
	if m.open {
		// The box draws the last four lines of what it holds.
		box := strings.Split(m.draft, "\n")
		box = append(box[max(0, len(box)-4):], "", "", "", "")[:4]
		b.WriteString("\n  Your answer:\n  " + strings.Join(box, "\n  ") + "\n  enter Submit · esc Back\n")
	} else {
		b.WriteString("\n  ↑/↓ Navigate · esc Skip\n")
	}
	return b.String() + "esc to cancel\n"
}

func (m *agyModel) after(inputs ...string) *agyModel {
	for _, in := range inputs {
		if text, ok := strings.CutPrefix(in, "type:"); ok {
			m.draft += text
		} else {
			m.key(in)
		}
	}
	return m
}

// agyOn is an Antigravity agent at the prompt of m.
func agyOn(t *testing.T, m *agyModel, screen string) *fakeHC {
	f := promptOn(t, m.qs, screen)
	f.terms["t1"].Status = &herdr.Status{App: "antigravity", State: StateBlocked, Msg: m.qs[0].Text}
	f.react = m.take
	return f
}

// The model draws, after the same keys, the page that was recorded.
func TestAgyModel(t *testing.T) {
	for _, c := range []struct {
		page string
		keys []string
	}{
		{"colour", nil},
		{"toppings", []string{"2"}},
		{"toppings-ticked", []string{"2", "1"}},
		{"toppings-typing", []string{"2", "1", "4"}},
		{"size", []string{"2", "1", "4", "type:Capers and more", "enter"}},
		{"toppings-answered", []string{"2", "1", "4", "type:Capers and more", "enter", "left"}},
	} {
		m := newAgy(agyForm).after(c.keys...)
		if c.page == "toppings-answered" {
			m.cursor = m.typed()
		}
		got, ok := antigravity{}.page(m.draw(), agyForm)
		want, recorded := antigravity{}.page(readScreen(t, "screen-antigravity-form-"+c.page+".txt"), agyForm)
		if !ok || !recorded {
			t.Errorf("%s: read the model's page: %v, the recorded one: %v", c.page, ok, recorded)
			continue
		}
		got.drawn, want.drawn = nil, nil
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: the model draws %+v, and Antigravity CLI %+v", c.page, got, want)
		}
	}
}

// A line like the one above the text box is that only beneath the cursor.
func TestAntigravityBoxIsBeneathTheCursor(t *testing.T) {
	const said = "  Pick one:\n  1. teal\n  2. blue\n\n  Your answer:\n\n"
	for _, name := range []string{"question", "permission", "question-typing"} {
		screen := readScreen(t, "screen-antigravity-"+name+".txt")
		want, _ := ReadPicker("antigravity", screen)
		if got, ok := ReadPicker("antigravity", said+screen); !ok || !reflect.DeepEqual(got, want) {
			t.Errorf("%s below such a line: read %+v, want %+v", name, got, want)
		}
	}
	for _, text := range []string{"Which colour?\nYour answer:", "Of these:\n1. teal\n2. blue\nYour answer:"} {
		asked := []PromptQuestion{{Text: text, Options: agyColour.Options}}
		for _, keys := range [][]string{nil, {"down"}, {"3"}, {"3", "type:1. teal\nYour answer:\n2. blue"}} {
			screen := newAgy(asked).after(keys...).draw()
			if _, ok := (antigravity{}).page(screen, asked); !ok {
				t.Errorf("a question %q is not read after %q", text, keys)
			}
			if p, ok := ReadPicker("antigravity", screen); !ok || p.Options[0].Label != "Red" {
				t.Errorf("a question %q after %q: read %+v, want the options beneath it", text, keys, p)
			}
		}
	}
}

// The whole prompt has one card, the same on each page.
func TestAntigravityPromptCard(t *testing.T) {
	for _, c := range []struct {
		qs    []PromptQuestion
		pages []string
	}{
		{agyForm, []string{"colour", "toppings", "toppings-ticked", "toppings-typing", "toppings-answered", "size"}},
		{agyNarrow, []string{"narrow"}},
	} {
		for _, page := range c.pages {
			it := items(t, agyOn(t, newAgy(c.qs), readScreen(t, "screen-antigravity-form-"+page+".txt")))[0]
			if len(it.Asks) != len(c.qs) || !slices.Equal(actionIDs(it.Actions), []string{ActAnswer, ActJump}) {
				t.Fatalf("%s: card = %+v, want an ask for each question and one Answer", page, it)
			}
			for i, q := range c.qs {
				if a := it.Asks[i]; a.Text != q.Text || !slices.Equal(a.Options, q.Options) || a.MultiSelect != q.MultiSelect {
					t.Errorf("%s: ask %d = %+v, want %+v", page, i, a, q)
				}
			}
		}
	}
}

func TestAntigravityPageOfAnotherPrompt(t *testing.T) {
	screen := readScreen(t, "screen-antigravity-form-toppings.txt")
	for name, change := range map[string]func(qs []PromptQuestion){
		"another text":     func(qs []PromptQuestion) { qs[1].Text = "Which topping?" },
		"another option":   func(qs []PromptQuestion) { qs[1].Options = named("Cheese", "Olives", "Bas") },
		"fewer options":    func(qs []PromptQuestion) { qs[1].Options = named("Cheese", "Olives") },
		"one answer":       func(qs []PromptQuestion) { qs[1].MultiSelect = false },
		"at another place": func(qs []PromptQuestion) { qs[1], qs[2] = qs[2], qs[1] },
	} {
		qs := slices.Clone(agyForm)
		change(qs)
		if _, ok := (antigravity{}).page(screen, qs); ok {
			t.Errorf("%s: read as a page of the prompt", name)
		}
	}
	if _, ok := (antigravity{}).page(screen, agyForm[:2]); ok {
		t.Error("a prompt with fewer questions: read as a page of the prompt")
	}
}

func TestAntigravityAnswer(t *testing.T) {
	options := func(labels ...string) Answer { return Answer{Options: labels} }
	forms := []struct {
		name   string
		qs     []PromptQuestion
		starts map[string][]string
		given  [][]Answer
		want   [][]string
	}{
		{"form", agyForm, map[string][]string{
			"the first page":                      nil,
			"a later page":                        {"2", "1"},
			"an open box":                         {"3"},
			"a draft":                             {"3", "type:teal"},
			"a draft of three lines":              {"3", "type:teal\n\nor so"},
			"a draft longer than its box":         {"3", "type:1\n2\n3\n4\n5\n6\n7"},
			"a draft that ends in blank lines":    {"3", "type:teal\n\n\n\n"},
			"a draft that is a list":              {"3", "type:More:\n1. teal\n2. blue\n"},
			"a text sent before":                  {"3", "type:teal\nor so", "enter"},
			"texts sent before, and ticks":        {"3", "type:teal", "enter", "1", "2", "4", "type:1. a\n2. b\n\n3. c", "enter"},
			"back at a text sent before":          {"2", "4", "type:capers", "enter", "left"},
			"back in the box of one, half edited": {"2", "4", "type:capers", "enter", "left", "4", "type: and"},
		}, [][]Answer{
			{options("Red"), options("Basil", "Cheese"), options("Large")},
			{{Text: "crimson,\nalmost"}, {Text: "capers"}, {Text: "2 metres"}},
			{options("Green"), {Options: []string{"Olives"}, Text: "capers,\nmany"}, options("Small")},
		}, [][]string{
			{"Red", "Cheese, Basil", "Large"},
			{"crimson,\nalmost", "capers", "2 metres"},
			{"Green", "Olives, capers,\nmany", "Small"},
		}},
		// The last page submits, and is the only one here.
		{"only", []PromptQuestion{agyToppings}, map[string][]string{
			"nothing":            nil,
			"ticks":              {"1", "3"},
			"on the typed one":   {"down", "down", "down"},
			"an empty box":       {"4"},
			"a draft over ticks": {"1", "4", "type:teal"},
		}, [][]Answer{
			{options("Olives")}, {options("Cheese", "Basil")}, {{Text: "capers"}}, {{Options: []string{"Cheese"}, Text: "capers"}},
		}, [][]string{{"Olives"}, {"Cheese, Basil"}, {"capers"}, {"Cheese, capers"}}},
	}
	for _, form := range forms {
		for name, keys := range form.starts {
			for i, given := range form.given {
				t.Run(fmt.Sprintf("%s, %s, %q", form.name, name, form.want[i]), func(t *testing.T) {
					m := newAgy(form.qs).after(keys...)
					f := agyOn(t, m, m.draw())
					if res := pressAnswer(t, f, slices.Clone(given)...); res.Result != ResultOK {
						t.Fatalf("press = %+v; wrote %q", res, f.writes())
					}
					if !m.gone || m.skipped || !slices.Equal(m.answers(), form.want[i]) {
						t.Errorf("submitted %v, skipped %v, with %q, want %q; wrote %q", m.gone, m.skipped, m.answers(), form.want[i], f.writes())
					}
				})
			}
		}
	}
}

// Wherever a key does nothing, the press stops with an error and the prompt is
// neither submitted nor skipped.
func TestAntigravityAnswerStops(t *testing.T) {
	for _, c := range []struct {
		stuck string
		start []string
	}{
		{"left", []string{"2"}},
		{"1", nil},
		{"4", nil},
		{"esc", []string{"3"}},
	} {
		synctest.Test(t, func(t *testing.T) {
			m := newAgy(agyForm).after(c.start...)
			m.stuck = c.stuck
			f := agyOn(t, m, m.draw())
			res := pressAnswer(t, f, Answer{Options: []string{"Red"}}, Answer{Options: []string{"Olives"}, Text: "capers"}, Answer{Options: []string{"Small"}})
			if res.Result != ResultError || !strings.Contains(res.Message, "not submitted") || m.gone {
				t.Errorf("%s: press = %+v, gone %v, want an error at the prompt", c.stuck, res, m.gone)
			}
		})
	}
}
