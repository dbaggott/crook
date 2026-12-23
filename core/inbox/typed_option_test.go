package inbox

import (
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// The same Claude Code picker with the cursor on each of its options, and
// with a draft in its text box.
const (
	onRed    = "────\nWhich?\n❯ 1. Red\n  2. Green\n  3. Type something else\nenter to select · esc to cancel"
	onGreen  = "────\nWhich?\n  1. Red\n❯ 2. Green\n  3. Type something else\nenter to select · esc to cancel"
	onTyped  = "────\nWhich?\n  1. Red\n  2. Green\n❯ 3. Type something else\nenter to submit · esc to cancel"
	onDraft  = "────\nWhich?\n  1. Red\n  2. Green\n❯ 3. hm\nenter to submit · esc to cancel"
	offDraft = "────\nWhich?\n  1. Red\n❯ 2. Green\n  3. hm\nenter to select · esc to cancel"
	answered = "────\n❯ \n────\n"
)

// The operator's own text, with what a shell or a number key would act on.
const typedText = "2 parts \"teal\"\n$(echo one) part green"

func keyPress(key string) []string { return []string{"keys", "--json", "--", "t1", key} }

func answer(text string) []string {
	return []string{"send", "--json", "--force", "--", "t1", text}
}

// pressLabel presses the button label of t1's only card.
func pressLabel(t *testing.T, f *fakeHC, label, text string) ActResult {
	t.Helper()
	it := items(t, f)[0]
	for _, a := range it.Asks[0].Actions {
		if a.Label == label {
			return f.inbox().Act(t.Context(), Press{ItemID: it.ID, Ask: it.Asks[0].Key, ActionID: a.ID, Text: text})
		}
	}
	t.Fatalf("no button %q among %+v", label, it.Asks[0].Actions)
	return ActResult{}
}

func TestPressPickerOptions(t *testing.T) {
	const typed = "Type something else"
	otherPicker := strings.Replace(onTyped, "Which?", "Which one?", 1)
	cases := []struct {
		name, screen string
		redraws      map[string]string
		label, text  string
		// writes are the keys and text the agent gets; err is in the error's
		// message, or empty when the press succeeds.
		writes [][]string
		err    string
	}{
		{"typed", onRed, map[string]string{"3": onTyped}, typed, typedText,
			[][]string{keyPress("3"), answer(typedText)}, ""},
		{"typed, no text", onRed, nil, typed, "", nil, "needs --text"},
		{"typed, text box open", onTyped, nil, typed, typedText, [][]string{answer(typedText)}, ""},
		{"typed, text box not seen", onRed, nil, typed, typedText, [][]string{keyPress("3")}, "not typed"},
		{"typed, another picker seen", onRed, map[string]string{"3": otherPicker}, typed, typedText,
			[][]string{keyPress("3")}, "not typed"},
		{"typed, a draft seen", onRed, map[string]string{"3": onDraft}, typed, typedText,
			[][]string{keyPress("3")}, "not typed"},
		{"plain", onGreen, nil, "Red", "", [][]string{keyPress("1")}, ""},
		{"plain, text box open", onTyped, map[string]string{"up": onGreen}, "Red", "",
			[][]string{keyPress("up"), keyPress("1")}, ""},
		{"plain, draft in the text box", onDraft, map[string]string{"up": offDraft}, "Red", "",
			[][]string{keyPress("up"), keyPress("1")}, ""},
		{"plain, draft left in the text box", offDraft, nil, "Red", "", [][]string{keyPress("1")}, ""},
		{"plain, cursor stays", onTyped, nil, "Red", "", [][]string{keyPress("up")}, "not pressed"},
		{"plain, picker gone", onTyped, map[string]string{"up": answered}, "Red", "",
			[][]string{keyPress("up")}, "not pressed"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := blockedOn(t, c.screen)
				f.redraws = c.redraws
				res := pressLabel(t, f, c.label, c.text)
				if (c.err == "" && res.Result != ResultOK) || (c.err != "" && (res.Result != ResultError || !strings.Contains(res.Message, c.err))) {
					t.Errorf("press = %+v, want error %q", res, c.err)
				}
				if got := f.writes(); !reflect.DeepEqual(got, c.writes) {
					t.Errorf("writes = %q, want %q", got, c.writes)
				}
			})
		})
	}
}

// A slow redraw fails the first press with the text box left open. The second
// types the answer and no number.
func TestPressTypedOptionAgainAfterAFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := blockedOn(t, onRed)
		if res := pressLabel(t, f, "Type something else", typedText); res.Result != ResultError {
			t.Fatalf("first press = %+v, want an error", res)
		}
		f.screens["t1"] = onTyped
		if res := pressLabel(t, f, "Type something else", typedText); res.Result != ResultOK {
			t.Fatalf("second press = %+v", res)
		}
		if got, want := f.writes(), [][]string{keyPress("3"), answer(typedText)}; !reflect.DeepEqual(got, want) {
			t.Errorf("writes = %q, want %q", got, want)
		}
	})
}

// Antigravity's text box is left with its own key.
func TestPressPlainOptionWithAntigravityBoxOpen(t *testing.T) {
	f := blockedOn(t, readScreen(t, "screen-antigravity-question-typing.txt"))
	f.terms["t1"].Status.App = "antigravity"
	f.redraws = map[string]string{"esc": readScreen(t, "screen-antigravity-question-write-in-closed.txt")}
	if res := pressLabel(t, f, "Red", ""); res.Result != ResultOK {
		t.Fatalf("press = %+v", res)
	}
	if got, want := f.writes(), [][]string{keyPress("esc"), keyPress("1")}; !reflect.DeepEqual(got, want) {
		t.Errorf("writes = %q, want %q", got, want)
	}
}

// Of two presses at once, the second goes by the screen the first left, where
// another "esc" would skip Antigravity's question.
func TestPressesOfOnePickerTakeTurns(t *testing.T) {
	f := blockedOn(t, readScreen(t, "screen-antigravity-question-typing.txt"))
	f.terms["t1"].Status.App = "antigravity"
	f.redraws = map[string]string{"esc": readScreen(t, "screen-antigravity-question-write-in-closed.txt"), "1": answered}
	it := items(t, f)[0]
	f.delay = time.Millisecond
	in := f.inbox()
	results := make(chan string, 2)
	for range 2 {
		go func() {
			results <- in.Act(t.Context(), Press{ItemID: it.ID, Ask: it.Asks[0].Key, ActionID: it.Asks[0].Actions[0].ID}).Result
		}()
	}
	if a, b := <-results, <-results; a != ResultOK || b != ResultStale {
		t.Errorf("presses = %s and %s, want ok and stale", a, b)
	}
	if got, want := f.writes(), [][]string{keyPress("esc"), keyPress("1")}; !reflect.DeepEqual(got, want) {
		t.Errorf("writes = %q, want %q", got, want)
	}
}

func TestPressTypedOptionOfReplacedPicker(t *testing.T) {
	f := blockedOn(t, onRed)
	it := items(t, f)[0]
	f.screens["t1"] = strings.Replace(onTyped, "Which?", "Which one?", 1)
	res := f.inbox().Act(t.Context(), Press{ItemID: it.ID, Ask: it.Asks[0].Key, ActionID: it.Asks[0].Actions[2].ID, Text: typedText})
	if res.Result != ResultStale || len(f.writes()) != 0 {
		t.Errorf("press = %+v, writes %q, want stale and none", res, f.writes())
	}
}
