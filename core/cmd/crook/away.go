package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/dbaggott/crook/core/away"
	"github.com/dbaggott/crook/core/github"
	"github.com/dbaggott/crook/core/inbox"
)

// awayFor is how long the operator is away unless they say.
const awayFor = 12 * time.Hour

// goAway answers agents for the operator until they are back.
func goAway(ctx context.Context, in *inbox.Inbox, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("away", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var b away.Bounds
	fs.Func("merge", "a repo, as owner/name, whose pull requests may be merged; give it once for each", func(repo string) error {
		if !github.IsRepo(repo) {
			return errors.New("want owner/name")
		}
		b.Repos = append(b.Repos, repo)
		return nil
	})
	lasts := fs.Duration("for", awayFor, "how long it lasts at most, such as 90m")
	program := fs.String("assistant", "", "a program to judge the cards in place of crook's own, as protocol/assistant.md says")
	pos, ok := parse(fs, args)
	if !ok {
		return 2
	}
	if len(pos) != 1 || pos[0] == "" || *lasts <= 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	failed := func(err error) int {
		fmt.Fprintf(stderr, "crook away: %v\n", err)
		return 1
	}
	judge, err := assistantProgram(*program)
	if err != nil {
		return failed(err)
	}
	unlock, err := lockAway(filepath.Join(filepath.Dir(in.Store.LogFile()), "away.lock"))
	if err != nil {
		return failed(err)
	}
	defer unlock()
	// By the wall clock, which goes on while the machine sleeps.
	b.Words, b.Until = pos[0], time.Now().Round(0).Add(*lasts)
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGTERM, syscall.SIGHUP, os.Interrupt)
	defer stop()
	(&away.Autopilot{Inbox: in, Bounds: b, Judge: away.Program(judge...), Out: stdout, Now: time.Now}).Run(ctx)
	return 0
}

// assistantProgram is the command that judges: the operator's own program, or
// else crook's.
func assistantProgram(own string) ([]string, error) {
	if own != "" {
		path, err := exec.LookPath(own)
		return []string{path}, err
	}
	if _, err := exec.LookPath("claude"); err != nil {
		return nil, fmt.Errorf("crook's own assistant needs Claude Code; name another with --assistant: %w", err)
	}
	exe, err := os.Executable()
	return []string{exe, "assistant"}, err
}

// lockAway holds the file at path until unlock, so that no two answer one card.
func lockAway(path string) (unlock func(), err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			err = errors.New("another crook away runs on this machine; end that one first")
		}
		return nil, err
	}
	return func() { f.Close() }, nil
}
