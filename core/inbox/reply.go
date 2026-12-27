package inbox

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
)

// replyText is what a Reply with answers to a card's asks, or a Merge that
// answers one, types into the agent's terminal: the one ask's answer, as it was
// typed or as the label of the option chosen, and for a card with several asks,
// each answer beneath the whole text of its ask, so that the agent can't take
// it for another's. It says so when the operator's assistant answers. It fails
// without an answer, and on one that does not fit its ask.
func (p Press) replyText(asks []Ask, answers []Answer) (string, error) {
	given, err := askAnswers(asks, answers)
	if err != nil {
		return "", err
	}
	if !slices.ContainsFunc(given, func(a askAnswer) bool { return !a.empty() }) {
		return "", errors.New("Reply needs an answer")
	}
	var b strings.Builder
	whose := "operator's"
	if p.Standing != nil {
		b.WriteString(AssistantIntro)
		whose = "assistant's"
	}
	if len(asks) == 1 {
		return b.String() + given[0].typed(asks[0]), nil
	}
	b.WriteString("These are the " + whose + " answers to what you asked. Each one is beneath your own words, which are quoted with \">\".")
	for i, ask := range asks {
		if given[i].empty() {
			continue
		}
		same := slices.ContainsFunc(slices.Delete(slices.Clone(asks), i, i+1), func(o Ask) bool { return quotable(o.Text) == quotable(ask.Text) })
		fmt.Fprintf(&b, "\n\n%s\n\nThe %s answer:\n%s", quoted(ask, same), whose, given[i].typed(ask))
	}
	return b.String(), nil
}

// typed is the answer a to ask as the operator would type it.
func (a askAnswer) typed(ask Ask) string { return a.joined(ask, "\n") }

// joined is the answer a to ask, with sep between its parts.
func (a askAnswer) joined(ask Ask, sep string) string { return strings.Join(a.parts(ask), sep) }

// parts are the labels of the options that a chooses of ask, and then its text.
func (a askAnswer) parts(ask Ask) []string {
	var parts []string
	for _, n := range a.options {
		parts = append(parts, ask.Options[n-1].Label)
	}
	if a.text != "" {
		parts = append(parts, a.text)
	}
	return parts
}

// quoted is the agent's own ask, quoted and marked as its own. When another
// ask of the card has the same text, same adds what else tells them apart.
func quoted(a Ask, same bool) string {
	text := a.Text
	asked := "You asked:"
	if same {
		asked = "You asked (" + a.Kind + "):"
		for _, o := range a.Options {
			text += "\n- " + o.Label
		}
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
