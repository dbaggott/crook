package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/dbaggott/crook/core/assistant"
	"github.com/dbaggott/crook/core/config"
	"github.com/dbaggott/crook/core/decisions"
	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/serve"
)

// noRepo is the --merge that takes every repo back.
const noRepo = "none"

// setAssistant shows this machine's assistant, or turns it on or off, which the
// server passes on to the other machines.
func setAssistant(in *inbox.Inbox, args []string, stdout, stderr io.Writer) int {
	failed := func(err error) int {
		fmt.Fprintf(stderr, "crook assistant: %v\n", err)
		return 1
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return failed(err)
	}
	file := assistant.File(config.AssistantPath(os.Getenv, home))
	if len(args) > 0 {
		change, ok := assistantChange(args, stderr)
		if !ok {
			fmt.Fprint(stderr, usage)
			return 2
		}
		if _, err := file.Change(change, time.Now()); err != nil {
			return failed(err)
		}
	}
	// After the change, which no fault in the config may stop.
	c, err := config.Read(config.Path(os.Getenv, home))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return failed(err)
	}
	st, err := assistant.State(file, in.Store, assistant.Judging(c.Assistant))
	if err != nil {
		return failed(err)
	}
	showAssistant(st, stdout)
	if (st.Setting.On || len(args) > 0) && !serverRuns() {
		fmt.Fprintln(stdout, "\ncrook's server does not run here, so it answers nothing here, and your other machines don't learn what you set here. crook setup --phone starts it.")
	}
	return 0
}

// assistantChange is what args, `on` or `off` and what follows, change of a
// setting.
func assistantChange(args []string, stderr io.Writer) (c inbox.AssistantRequest, ok bool) {
	fs := flag.NewFlagSet("assistant "+args[0], flag.ContinueOnError)
	fs.SetOutput(stderr)
	var repos []string
	if args[0] == "on" {
		fs.Func("merge", "a repo, as owner/name, whose pull requests it may merge; give it once for each, or none for no repo", func(r string) error {
			repos = append(repos, r)
			return nil
		})
		fs.Func("wait", "how long a card may wait for it before you see it, such as 90s, or 0", func(v string) error {
			d, err := time.ParseDuration(v)
			if err != nil || d%time.Second != 0 {
				return errors.New("want whole seconds or minutes, such as 90s or 2m, or 0")
			}
			seconds := int(d / time.Second)
			c.WaitSeconds = &seconds
			return nil
		})
	}
	pos, ok := parse(fs, args[1:])
	on := args[0] == "on"
	if !ok || (!on && args[0] != "off") || (on && len(pos) > 1) || (!on && len(pos) > 0) {
		return c, false
	}
	c.On = &on
	if len(pos) == 1 {
		c.Instructions = &pos[0]
	}
	if len(repos) == 1 && repos[0] == noRepo {
		repos = []string{}
	}
	if repos != nil {
		c.MergeRepos = &repos
	}
	return c, true
}

// shownActs is how many of the assistant's acts the command shows.
const shownActs = 10

func showAssistant(st inbox.AssistantState, out io.Writer) {
	is := "off"
	if st.Setting.On {
		is = "on"
	}
	fmt.Fprintf(out, "The assistant is %s on this machine.\n", is)
	if st.Problem != "" {
		fmt.Fprintf(out, "Problem: %s\n", st.Problem)
	}
	if st.Setting.Instructions != "" {
		repos := "no repo"
		if len(st.Setting.MergeRepos) > 0 {
			repos = strings.Join(st.Setting.MergeRepos, ", ")
		}
		fmt.Fprintf(out, "Your instructions: %s\nMay merge in: %s\nA card waits for it for at most: %s\n", st.Setting.Instructions, repos, time.Duration(st.Setting.WaitSeconds)*time.Second)
	}
	for _, a := range st.Acts[:min(len(st.Acts), shownActs)] {
		did := "left for you"
		if a.Did != "" {
			did = "did: " + a.Did
		}
		fmt.Fprintf(out, "\n%s  %s  %s\n  asked: %s\n  %s\n  why: %s\n", a.Decision, time.UnixMilli(a.AtMs).Format("2006-01-02 15:04"), decisions.OneLine(a.About), decisions.OneLine(strings.Join(a.Asked, " / ")), decisions.OneLine(did), decisions.OneLine(a.Why))
	}
	if len(st.Acts) > 0 {
		fmt.Fprintln(out, "\nAll of one: crook decisions <id>. To change one, tell its agent.")
	}
}

// serverRuns reports whether this machine's server listens.
func serverRuns() bool {
	l, err := serve.Listen(serve.Port)
	if err == nil {
		l.Close()
	}
	return err != nil
}
