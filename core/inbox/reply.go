package inbox

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
)

// replyText is what a Reply with answers to a card's asks, or a Merge that
// answers one, types into the agent's terminal: the one ask's answer as it was typed, and for a card with
// several asks, each answer beneath the whole text of its ask, so that the
// agent can't take it for another's. Blank answers don't count. It fails
// without an answer, on two to one ask, and on an option, which only a prompt's
// asks take.
func replyText(asks []Ask, answers []Answer) (string, error) {
	given := map[string]string{}
	for _, a := range answers {
		if len(a.Options) > 0 {
			return "", errors.New("Reply takes a text for each ask, not an option")
		}
		if strings.TrimSpace(a.Text) == "" {
			continue
		}
		if _, twice := given[a.Ask]; twice {
			return "", fmt.Errorf("two answers to the ask %s", a.Ask)
		}
		given[a.Ask] = a.Text
	}
	if len(given) == 0 {
		return "", errors.New("Reply needs an answer")
	}
	if len(asks) == 1 {
		return given[asks[0].Key], nil
	}
	var b strings.Builder
	b.WriteString("These are the operator's answers to what you asked. Each one is beneath your own words, which are quoted with \">\".")
	for i, ask := range asks {
		answer, ok := given[ask.Key]
		if !ok {
			continue
		}
		same := slices.ContainsFunc(slices.Delete(slices.Clone(asks), i, i+1), func(o Ask) bool { return quotable(o.Text) == quotable(ask.Text) })
		fmt.Fprintf(&b, "\n\n%s\n\nThe operator's answer:\n%s", quoted(ask, same), answer)
	}
	return b.String(), nil
}

// quoted is the agent's own ask, quoted and marked as its own. When another
// ask of the card has the same text, same adds what else tells them apart.
func quoted(a Ask, same bool) string {
	text := a.Text
	asked := "You asked:"
	if same {
		asked = "You asked (" + a.Kind + "):"
		if a.Subject != nil {
			text += "\n" + a.Subject.URL
		}
		if a.Command != "" {
			text += "\n" + a.Command
		}
	}
	return asked + "\n> " + strings.ReplaceAll(quotable(text), "\n", "\n> ")
}

// quotable is agent-written text without the control characters a terminal
// may act on. Only a new line and a tab stay.
func quotable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, s)
}
