package decisions

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/store"
)

// lineLength is how many characters of a text a list shows.
const lineLength = 100

// List prints ds, a few lines each.
func List(w io.Writer, ds []Decision) {
	for _, d := range ds {
		var asks []string
		for _, a := range d.Asks {
			asks = append(asks, a.Text)
		}
		asked := strings.Join(asks, " / ")
		if d.From == store.FromStop {
			asked = "The agent stopped without saying what it needs"
		}
		fmt.Fprintf(w, "%s  %s  %s\n", d.ID, clock(d.AskedAtMs), OneLine(d.about()))
		fmt.Fprintf(w, "         %s\n", OneLine(asked))
		for _, c := range d.Came() {
			fmt.Fprintf(w, "         %s%s\n", d.after(c), OneLine(c.What))
		}
		if len(d.Reactions) > 0 {
			fmt.Fprintf(w, "         your reaction: %s\n", strings.Join(d.reacted(), ", "))
		}
		fmt.Fprintln(w)
	}
}

// Counts says how many of ds got each reaction.
func Counts(ds []Decision) string {
	var b strings.Builder
	for _, r := range inbox.Reactions {
		n := 0
		for _, d := range ds {
			if slices.Contains(d.Reactions, r.ID) {
				n++
			}
		}
		fmt.Fprintf(&b, "%5d  %s\n", n, r.Label)
	}
	return b.String() + "\n"
}

// Show prints all that is known of d.
func Show(w io.Writer, d Decision) {
	field := func(name, value string) {
		fmt.Fprintf(w, "%-13s%s\n", name, strings.ReplaceAll(printable(value), "\n", "\n             "))
	}
	or := func(value, otherwise string) string {
		if value == "" {
			return otherwise
		}
		return value
	}
	field("Decision", d.ID)
	switch d.From {
	case store.FromScreen:
		field("Asked", "not known when: crook knows this prompt only from the press on its card")
	case store.FromReaction:
		field("Asked", "not known when: crook has this card only from your reaction to it on "+clock(d.AskedAtMs))
	default:
		field("Asked", clock(d.AskedAtMs)+", "+asked[d.From])
	}
	field("Work", d.about())
	field("Folder", or(d.Asker.Folder, "not known"))
	field("Agent", or(strings.TrimSpace(d.Asker.Harness+" "+d.Asker.Agent), "not known"))
	for _, a := range d.Asks {
		fmt.Fprintln(w)
		field(strings.ToUpper(a.Kind[:1])+a.Kind[1:], a.Text)
		for _, o := range a.Options {
			field("", "- "+o)
		}
		if a.Subject != "" {
			field("About", a.Subject)
		}
		if a.Command != "" {
			field("Command", a.Command)
		}
		if d.From != store.FromPermission && d.From != store.FromScreen && d.From != store.FromReaction {
			field("Recommended", or(a.Recommended, "not said apart from the text"))
		}
	}
	fmt.Fprintln(w)
	field("Why you", "not stated"+map[bool]string{true: "; the agent's own words are below"}[d.Message != ""])
	for i, c := range d.Came() {
		name := "What came"
		if i > 0 {
			name = ""
		}
		field(name, d.after(c)+c.What)
	}
	if len(d.Reactions) > 0 {
		field("Reactions", strings.Join(d.reacted(), ", "))
	}
	if d.Message != "" {
		fmt.Fprintf(w, "\nWhat the agent said:\n\n%s\n", strings.TrimSpace(printable(d.Message)))
	}
}

// asked says how a decision reached the operator.
var asked = map[string]string{
	store.FromTurn:       "at the end of a turn",
	store.FromPrompt:     "in a question prompt",
	store.FromPermission: "as a permission",
	store.FromAsk:        "with crook ask",
	store.FromStop:       "by a turn that ended without saying what it needs",
}

// after is how long d waited for c, to go before it, or empty when that is not
// known.
func (d Decision) after(c Came) string {
	if c.AtMs == 0 || d.From == store.FromScreen || d.From == store.FromReaction {
		return ""
	}
	if c.AtMs < d.AskedAtMs {
		return "before it was asked, "
	}
	took := time.Duration(c.AtMs-d.AskedAtMs) * time.Millisecond
	switch {
	case took < time.Minute:
		return fmt.Sprintf("after %ds, ", int(took.Seconds()))
	case took < time.Hour:
		return fmt.Sprintf("after %dm, ", int(took.Minutes()))
	case took < 48*time.Hour:
		return fmt.Sprintf("after %dh %dm, ", int(took.Hours()), int(took.Minutes())%60)
	}
	return fmt.Sprintf("after %d days, ", int(took.Hours())/24)
}

func clock(ms int64) string { return time.UnixMilli(ms).Format("2006-01-02 15:04") }

// OneLine is s on one line, shortened, without what a terminal may act on.
func OneLine(s string) string {
	s = strings.Join(strings.Fields(printable(s)), " ")
	if r := []rune(s); len(r) > lineLength {
		return strings.TrimSpace(string(r[:lineLength-1])) + "…"
	}
	return s
}

// printable is s without the control characters a terminal may act on: agents
// wrote most of it.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, s)
}

// Day is the day d was asked.
func Day(d Decision) string { return time.UnixMilli(d.AskedAtMs).Format("2006-01-02") }
