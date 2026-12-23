package main

import (
	"cmp"
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/process"
	"github.com/dbaggott/crook/core/store"
)

// exitOpen is the exit code of a wait whose decision is still open.
const exitOpen = 3

// waitPoll is how often wait looks at its decision.
const waitPoll = time.Second

// asking is the agent that runs this command.
func asking(ctx context.Context, in *inbox.Inbox) inbox.Reporter {
	return in.Asking(ctx, process.Within(os.Getppid()))
}

// ask puts a decision to the operator.
func ask(ctx context.Context, in *inbox.Inbox, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("ask", flag.ContinueOnError)
	fs.SetOutput(stderr)
	folder, _ := os.Getwd()
	d := store.Decision{Asker: store.Asker{Pid: os.Getppid(), Folder: folder}}
	fs.StringVar(&d.About, "about", "", "the work it is about, best as a URL")
	fs.Func("option", "an answer to choose from; give it once for each", func(o string) error {
		d.Options = append(d.Options, o)
		return nil
	})
	fs.StringVar(&d.Recommended, "recommend", "", "the answer you recommend, one of the options if there are any")
	fs.BoolVar(&d.GoingAhead, "go-ahead", false, "act on the recommendation until told otherwise")
	expires := fs.Duration("expires", 0, "how long it stays open, such as 48h; without it, until it is settled")
	pos, ok := parse(fs, args)
	if !ok {
		return 2
	}
	if len(pos) != 1 || *expires < 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	d.Question = pos[0]
	now := time.Now()
	if *expires > 0 {
		d.ExpiresAtMs = now.Add(*expires).UnixMilli()
	}
	id, err := in.Ask(ctx, asking(ctx, in), d, now)
	if err != nil {
		fmt.Fprintf(stderr, "crook ask: %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, id)
	return 0
}

// wait prints a decision once it is settled, or once its time to wait is up.
func wait(ctx context.Context, in *inbox.Inbox, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("wait", flag.ContinueOnError)
	fs.SetOutput(stderr)
	timeout := fs.Duration("timeout", -1, "how long to wait at most, 0 to only look; without it, until it is settled")
	pos, ok := parse(fs, args)
	if !ok {
		return 2
	}
	if len(pos) != 1 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	start := time.Now()
	for {
		d, err := in.Store.Decision(pos[0], time.Now())
		if err != nil {
			fmt.Fprintf(stderr, "crook wait: %v\n", err)
			return 1
		}
		if d.State != store.Unsettled {
			return writeJSON(stdout, stderr, d)
		}
		pause := waitPoll
		if *timeout >= 0 {
			left := *timeout - time.Since(start)
			if left <= 0 {
				return cmp.Or(writeJSON(stdout, stderr, d), exitOpen)
			}
			pause = min(pause, left)
		}
		select {
		case <-ctx.Done():
			return 1
		case <-time.After(pause):
		}
	}
}

// withdraw settles a decision that no longer needs an answer.
func withdraw(ctx context.Context, in *inbox.Inbox, args []string, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	if err := in.Withdraw(ctx, asking(ctx, in), args[0], time.Now()); err != nil {
		fmt.Fprintf(stderr, "crook withdraw: %v\n", err)
		return 1
	}
	return 0
}
