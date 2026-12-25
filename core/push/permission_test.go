package push

import (
	"strings"
	"testing"

	"github.com/dbaggott/crook/core/inbox"
)

func TestAPermissionThatIsCutHasNoAnswers(t *testing.T) {
	answers := []inbox.Action{{ID: "option-1-x", Label: "Allow", Kind: inbox.ActionEffect}, {ID: "option-2-x", Label: "Deny", Kind: inbox.ActionEffect}}
	for name, c := range map[string]struct {
		length  int
		actions []inbox.Action
		buttons int
	}{
		"whole":            {900, answers, 2},
		"cut":              {1500, answers, 0},
		"for the terminal": {2001, nil, 0},
	} {
		text := "Bash: " + strings.Repeat("y", c.length)
		if c.actions == nil {
			text += "\n\n" + inbox.InTerminal
		}
		it := inbox.Item{Asks: []inbox.Ask{{Key: "k", Kind: inbox.KindBlocked, Text: text, Actions: c.actions}}}
		ask := eventCard(it, extras{buttons: true, options: true}, maxText).Asks[0]
		if len(ask.Actions) != c.buttons || len([]rune(ask.Text)) > maxText {
			t.Errorf("%s: %d buttons over %d characters", name, len(ask.Actions), len([]rune(ask.Text)))
		}
		if (c.actions == nil) != strings.HasSuffix(ask.Text, inbox.InTerminal) {
			t.Errorf("%s ends on %q", name, ask.Text[len(ask.Text)-40:])
		}
	}
}

func TestACardsContextIsNotPushed(t *testing.T) {
	it := inbox.Item{Asks: []inbox.Ask{{Key: "k", Kind: inbox.KindQuestion, Text: "Which?"}}, Context: "Red is louder."}
	if c := eventCard(it, extras{buttons: true, options: true}, maxText); c.Context != "" {
		t.Errorf("pushed the context %q", c.Context)
	}
}
