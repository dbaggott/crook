package inbox

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/herdr"
)

func blockedOn(screen string) *fakeHC {
	t := agent("t1", StateBlocked, 7, nil)
	t.Status.Kind, t.Status.Msg = "question", "answer: Which fruit do you prefer? (Apple · Banana · Cherry)"
	f := newFakeHC(t)
	f.screens["t1"] = screen
	return f
}

func actionIDs(actions []Action) []string {
	out := make([]string, len(actions))
	for i, a := range actions {
		out[i] = a.ID
	}
	return out
}

func TestBlockedPickerItem(t *testing.T) {
	f := blockedOn(readScreen(t, "screen-claude-code-question.txt"))
	its := items(t, f, now)
	if len(its) != 1 {
		t.Fatalf("got %d items, want 1", len(its))
	}
	it := its[0]
	if it.Ask.Kind != KindBlocked || it.Ask.Text != "☐ Fruit\nWhich fruit do you prefer?" {
		t.Errorf("ask = %+v, want the reader's question", it.Ask)
	}
	if it.Ask.Options != nil {
		t.Errorf("options = %q, want none: the buttons carry them", it.Ask.Options)
	}
	p, _ := ReadPicker("claude-code", readScreen(t, "screen-claude-code-question.txt"))
	d := p.Digest
	want := []string{"option-1-" + d, "option-2-" + d, "option-3-" + d, "option-4-" + d, ActJump, ActSnooze, ActSnoozeAgent}
	if got := actionIDs(it.Actions); !reflect.DeepEqual(got, want) {
		t.Fatalf("actions = %q, want %q", got, want)
	}
	for i, o := range p.Options {
		a := it.Actions[i]
		input := ""
		if o.Label == "Type something." {
			input = InputText
		}
		if a.Label != o.Label || a.Kind != ActionEffect || a.Scope != ScopeItem || a.Input != input {
			t.Errorf("option action %d = %+v", i+1, a)
		}
	}
}

func TestBlockedWithoutPicker(t *testing.T) {
	cases := []struct {
		name, app string
		reads     bool
	}{
		{"a harness without a reader", "pi", false},
		{"a screen its reader does not recognise", "claude-code", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := blockedOn(readScreen(t, "screen-claude-code-trust.txt"))
			f.terms["t1"].Status.App = c.app
			its := items(t, f, now)
			if len(its) != 1 {
				t.Fatalf("got %d items, want 1", len(its))
			}
			if a := its[0].Ask; a.Text != "answer: Which fruit do you prefer? (Apple · Banana · Cherry)" || a.Options != nil {
				t.Errorf("ask = %+v, want status.msg as today", a)
			}
			if got, want := actionIDs(its[0].Actions), []string{ActJump, ActSnooze, ActSnoozeAgent}; !reflect.DeepEqual(got, want) {
				t.Errorf("actions = %q, want %q", got, want)
			}
			read := false
			for _, call := range f.calls {
				read = read || call[0] == "read"
			}
			if read != c.reads {
				t.Errorf("read the screen = %v, want %v", read, c.reads)
			}
		})
	}
}

func TestPressOption(t *testing.T) {
	screen := readScreen(t, "screen-claude-code-question.txt")
	f := blockedOn(screen)
	it := items(t, f, now)[0]
	res := f.inbox().Act(t.Context(), Press{ItemID: it.ID, ActionID: it.Actions[1].ID}, time.UnixMilli(now))
	if res.Result != ResultOK {
		t.Fatalf("press = %+v", res)
	}
	want := [][]string{{"keys", "--json", "--", "t1", "2"}}
	if got := f.writes(); !reflect.DeepEqual(got, want) {
		t.Errorf("writes = %q, want %q", got, want)
	}
}

// A press names the picker it was made on, so one made before the picker
// changed, at the same turn, presses nothing.
func TestPressOptionOfChangedPicker(t *testing.T) {
	screen := readScreen(t, "screen-claude-code-question.txt")
	changes := map[string]string{
		"another question": strings.Replace(screen, "Which fruit do you prefer?", "Which fruit do you like least?", 1),
		"other options":    strings.Replace(screen, "2. Banana", "2. Mango", 1),
		"no picker":        readScreen(t, "screen-claude-code-trust.txt"),
	}
	for name, changed := range changes {
		t.Run(name, func(t *testing.T) {
			f := blockedOn(screen)
			it := items(t, f, now)[0]
			f.screens["t1"] = changed
			res := f.inbox().Act(t.Context(), Press{ItemID: it.ID, ActionID: it.Actions[0].ID}, time.UnixMilli(now))
			if res.Result != ResultStale {
				t.Errorf("press = %+v, want stale", res)
			}
			if w := f.writes(); len(w) != 0 {
				t.Errorf("stale press wrote %q", w)
			}
		})
	}
}

// An option's keys are its number, never the text of its label.
func TestOptionTextNeverReachesACommand(t *testing.T) {
	const evil = "$(touch /tmp/pwned); `id` | rm -rf ~ && echo"
	screen := "────\nRun " + evil + "?\n❯ 1. " + evil + "\n  2. 2 " + evil + "\nEsc to cancel\n"
	for i := range 2 {
		f := blockedOn(screen)
		it := items(t, f, now)[0]
		if len(it.Actions) != 5 {
			t.Fatalf("actions = %q, want two options", actionIDs(it.Actions))
		}
		f.inbox().Act(t.Context(), Press{ItemID: it.ID, ActionID: it.Actions[i].ID}, time.UnixMilli(now))
		want := [][]string{{"keys", "--json", "--", "t1", []string{"1", "2"}[i]}}
		if got := f.writes(); !reflect.DeepEqual(got, want) {
			t.Errorf("writes = %q, want %q", got, want)
		}
	}
}

// A screen that cannot be read, including one whose terminal ended since it
// was listed, leaves the card as it is without a picker, and a press on an
// option made before is stale.
func TestBlockedScreenUnreadable(t *testing.T) {
	for _, kind := range []string{"unavailable", herdr.NotFound} {
		t.Run(kind, func(t *testing.T) {
			f := blockedOn(readScreen(t, "screen-claude-code-question.txt"))
			pressed := items(t, f, now)[0]
			f.unreadable["t1"] = kind
			its := items(t, f, now)
			if len(its) != 1 {
				t.Fatalf("got %d items, want the blocked card", len(its))
			}
			if got, want := actionIDs(its[0].Actions), []string{ActJump, ActSnooze, ActSnoozeAgent}; !reflect.DeepEqual(got, want) {
				t.Errorf("actions = %q, want %q", got, want)
			}
			res := f.inbox().Act(t.Context(), Press{ItemID: pressed.ID, ActionID: pressed.Actions[0].ID}, time.UnixMilli(now))
			if res.Result != ResultStale || len(f.writes()) != 0 {
				t.Errorf("press = %+v, writes %q, want stale", res, f.writes())
			}
		})
	}
}

// An option's id and keys carry the number the harness draws, past an
// option that gets no button.
func TestOptionNumberPastOptionWithoutButton(t *testing.T) {
	f := blockedOn("────\nWhich?\n❯ 1. Yes\n  2. Chat about this\n  3. No\nEsc to cancel")
	it := items(t, f, now)[0]
	no := it.Actions[1]
	if no.Label != "No" || !strings.HasPrefix(no.ID, "option-3-") {
		t.Fatalf("second option action = %+v, want No as option 3", no)
	}
	f.inbox().Act(t.Context(), Press{ItemID: it.ID, ActionID: no.ID}, time.UnixMilli(now))
	if got, want := f.writes(), [][]string{{"keys", "--json", "--", "t1", "3"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("writes = %q, want %q", got, want)
	}
}
