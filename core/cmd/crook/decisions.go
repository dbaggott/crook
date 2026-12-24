package main

import (
	"context"
	"flag"
	"fmt"
	"io"

	"github.com/dbaggott/crook/core/decisions"
	"github.com/dbaggott/crook/core/inbox"
)

// lastDecisions is how many decisions are shown unasked.
const lastDecisions = 20

// lookBack prints the decisions that reached the operator on this machine: all
// that is known of the one an id names, and otherwise a list.
func lookBack(ctx context.Context, in *inbox.Inbox, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("decisions", flag.ContinueOnError)
	fs.SetOutput(stderr)
	limit := fs.Int("last", lastDecisions, "how many to show, 0 for all")
	asJSON := fs.Bool("json", false, "print them as JSON, with all that is known of each")
	reacted := fs.Bool("reacted", false, "only those whose card you reacted to, with how many got each reaction")
	words, ok := parse(fs, args)
	if !ok || *limit < 0 {
		return 2
	}
	events, damaged, err := in.Store.Events()
	if err != nil {
		fmt.Fprintf(stderr, "crook decisions: %v\n", err)
		return 1
	}
	if damaged > 0 {
		fmt.Fprintf(stderr, "crook decisions: %d lines of the log can't be read, so something is missing\n", damaged)
	}
	all := decisions.From(events)
	found := []decisions.Decision{}
	named := false
	for _, d := range all {
		if len(words) == 1 && d.ID == words[0] {
			found, named = []decisions.Decision{d}, true
			break
		}
		if d.Matches(words) && (!*reacted || len(d.Reactions) > 0) {
			found = append(found, d)
		}
	}
	counts := decisions.Counts(found)
	if *limit > 0 && len(found) > *limit {
		found = found[:*limit]
	}
	decisions.ReadMerges(ctx, in.Merger, found)
	switch {
	case *asJSON:
		return writeJSON(stdout, stderr, found)
	case named:
		decisions.Show(stdout, found[0])
		return 0
	case len(all) == 0:
		fmt.Fprintln(stdout, "No decision has reached you on this machine since crook began to keep them.")
		return 0
	}
	decisions.List(stdout, found)
	if *reacted {
		fmt.Fprint(stdout, counts)
	}
	fmt.Fprintf(stdout, "%d of %d decisions that reached you on this machine since %s. All of one: crook decisions <id>\n",
		len(found), len(all), decisions.Day(all[len(all)-1]))
	return 0
}
