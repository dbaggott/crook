// Command dnbg-inbox lists what each agent under Herdr asks of the operator,
// and carries out the operator's presses on those asks.
//
//	dnbg-inbox ls [--json]
//	dnbg-inbox act <item-id> <action-id> [--text <text>] [--for <duration>]
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/github"
	"github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/herdr"
	"github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/inbox"
	"github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/workflow"
)

const usage = `usage:
  dnbg-inbox ls [--json]
  dnbg-inbox act <item-id> <action-id> [--text <text>] [--for <duration>]
`

func main() {
	in := newInbox(herdr.ExecRunner{}, github.ExecRunner{}, workflow.NewPerformer(workflow.ExecRunner{}))
	os.Exit(run(context.Background(), in, os.Args[1:], time.Now, os.Stdout, os.Stderr))
}

// newInbox is the inbox with every subject provider registered.
func newInbox(hc herdr.Runner, gh github.Runner, performer inbox.Performer) *inbox.Inbox {
	in := inbox.New(herdr.Client{Runner: hc})
	in.Providers = []inbox.SubjectProvider{github.PRProvider{Runner: gh}}
	in.Performer = performer
	return in
}

// run is the command with its dependencies passed in; it returns the exit
// code: 0 when it did what was asked, or found the item stale; 1 on an
// error; 2 on a usage error.
func run(ctx context.Context, in *inbox.Inbox, args []string, now func() time.Time, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "ls":
		return ls(ctx, in, args[1:], now, stdout, stderr)
	case "act":
		return act(ctx, in, args[1:], now, stdout, stderr)
	case "-h", "--help", "help":
		fmt.Fprint(stdout, usage)
		return 0
	}
	fmt.Fprintf(stderr, "dnbg-inbox: unknown command %q\n%s", args[0], usage)
	return 2
}

func ls(ctx context.Context, in *inbox.Inbox, args []string, now func() time.Time, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("ls", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "print the item list as JSON")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return 2
	}
	items, errs, err := in.Items(ctx, now().UnixMilli())
	if err != nil {
		fmt.Fprintf(stderr, "dnbg-inbox ls: %v\n", err)
		return 1
	}
	for _, e := range errs {
		fmt.Fprintf(stderr, "dnbg-inbox ls: skipped a terminal: %v\n", e)
	}
	if *asJSON {
		return writeJSON(stdout, stderr, inbox.ItemList{Version: inbox.ProtocolVersion, Items: items})
	}
	for _, it := range items {
		first, _, _ := strings.Cut(it.Ask.Text, "\n")
		fmt.Fprintf(stdout, "%s\t%s\t%s\t%s\n", it.ID, it.Agent.Where, it.Ask.Kind, first)
	}
	return 0
}

func act(ctx context.Context, in *inbox.Inbox, args []string, now func() time.Time, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("act", flag.ContinueOnError)
	fs.SetOutput(stderr)
	text := fs.String("text", "", "Reply's text")
	dur := fs.Duration("for", inbox.DefaultSnooze, "how long a snooze lasts, in Go duration syntax (15m, 1h, 4h)")
	// The flags may follow the two positional arguments, which the flag
	// package alone would not parse.
	var pos []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return 2
		}
		if fs.NArg() == 0 {
			break
		}
		pos = append(pos, fs.Arg(0))
		args = fs.Args()[1:]
	}
	if len(pos) != 2 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	res := in.Act(ctx, inbox.Press{ItemID: pos[0], ActionID: pos[1], Text: *text, For: *dur}, now())
	if code := writeJSON(stdout, stderr, res); code != 0 {
		return code
	}
	if res.Result == inbox.ResultError {
		return 1
	}
	return 0
}

func writeJSON(stdout, stderr io.Writer, v any) int {
	enc := json.NewEncoder(stdout)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		fmt.Fprintf(stderr, "dnbg-inbox: %v\n", err)
		return 1
	}
	return 0
}
