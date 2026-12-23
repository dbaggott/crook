package decisions

import (
	"fmt"
	"io"
	"strings"
	"time"
	"unicode"

	"github.com/dbaggott/crook/core/store"
)

// lineLength is how many characters of a text a list shows.
const lineLength = 100

// List prints ds, two lines each.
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
		fmt.Fprintf(w, "%s  %s  %s\n", d.ID, clock(d.AskedAtMs), line(d.about()))
		fmt.Fprintf(w, "         %s\n", line(asked))
		fmt.Fprintf(w, "         %s%s\n\n", d.waited(), line(d.Outcome))
	}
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
	field("Asked", clock(d.AskedAtMs)+", "+asked[d.From])
	field("Work", or(d.Asker.Title, "not known"))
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
		if d.From != store.FromPermission && d.From != store.FromScreen {
			field("Recommended", or(a.Recommended, "not said apart from the text"))
		}
	}
	fmt.Fprintln(w)
	field("Outcome", d.waited()+d.Outcome)
	for _, u := range d.MergesUnread {
		field("", "GitHub could not be asked about "+u)
	}
	field("Why you", "not stated"+map[bool]string{true: "; the agent's own words are below"}[d.Message != ""])
	if len(d.Events)+len(d.Merges) > 0 {
		fmt.Fprintln(w)
	}
	for _, e := range d.Events {
		what := "the agent no longer asked"
		if e.Kind != store.EventLeft {
			what = outcome(e)
		}
		field(time.UnixMilli(e.TimeMs).Format("15:04:05"), what)
	}
	for _, m := range d.Merges {
		field("", fmt.Sprintf("%s was merged by %s, %s", m.URL, m.By, clock(m.AtMs)))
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
	store.FromScreen:     "in a prompt that crook knows only from its card",
}

// waited is how long d waited, to go before its outcome, or empty when that is
// not known.
func (d Decision) waited() string {
	if d.SettledAtMs == 0 {
		return ""
	}
	if d.SettledAtMs < d.AskedAtMs {
		return "before it was asked, "
	}
	took := time.Duration(d.SettledAtMs-d.AskedAtMs) * time.Millisecond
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

// line is s on one line, shortened.
func line(s string) string {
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
