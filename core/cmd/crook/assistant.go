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
	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/serve"
)

// noRepo is the --merge that takes every repo back.
const noRepo = "none"

// theAssistant is this machine's: where its setting is, and what judges.
func theAssistant(home string, c config.Config) (assistant.File, assistant.Command) {
	return assistant.File(config.AssistantPath(os.Getenv, home)), assistant.Judging(c.Assistant)
}

// setAssistant shows this machine's assistant, or turns it on or off.
func setAssistant(in *inbox.Inbox, args []string, stdout, stderr io.Writer) int {
	failed := func(err error) int {
		fmt.Fprintf(stderr, "crook assistant: %v\n", err)
		return 1
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return failed(err)
	}
	c, err := config.Read(config.Path(os.Getenv, home))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return failed(err)
	}
	file, judging := theAssistant(home, c)
	if len(args) > 0 {
		change, ok := assistantChange(args, stderr)
		if !ok {
			fmt.Fprint(stderr, usage)
			return 2
		}
		s, err := file.Read()
		// What can't be read is no reason to keep it on.
		if err != nil && args[0] != "off" {
			return failed(err)
		}
		change(&s)
		if _, err := file.Write(s, time.Now()); err != nil {
			return failed(err)
		}
	}
	st, err := assistant.State(file, in.Store, judging)
	if err != nil {
		return failed(err)
	}
	showAssistant(st, stdout)
	if st.Setting.On && !serverRuns() {
		fmt.Fprintln(stdout, "\nIt answers nothing yet: it runs in crook's server, which does not run here. crook setup --phone starts it.")
	}
	return 0
}

// assistantChange is what args, `on` or `off` and what follows, change of a
// setting.
func assistantChange(args []string, stderr io.Writer) (func(*assistant.Setting), bool) {
	fs := flag.NewFlagSet("assistant "+args[0], flag.ContinueOnError)
	fs.SetOutput(stderr)
	var repos []string
	if args[0] == "on" {
		fs.Func("merge", "a repo, as owner/name, whose pull requests it may merge; give it once for each, or none for no repo", func(r string) error {
			repos = append(repos, r)
			return nil
		})
	}
	pos, ok := parse(fs, args[1:])
	switch {
	case !ok:
		return nil, false
	case args[0] == "off" && len(pos) == 0:
		return func(s *assistant.Setting) { s.On = false }, true
	case args[0] != "on" || len(pos) > 1:
		return nil, false
	}
	return func(s *assistant.Setting) {
		s.On = true
		if len(pos) == 1 {
			s.Instructions = pos[0]
		}
		if len(repos) == 1 && repos[0] == noRepo {
			s.MergeRepos = nil
		} else if len(repos) > 0 {
			s.MergeRepos = repos
		}
	}, true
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
		fmt.Fprintf(out, "Your instructions: %s\nMay merge in: %s\n", st.Setting.Instructions, repos)
	}
	for _, a := range st.Acts[:min(len(st.Acts), shownActs)] {
		did := "left for you"
		if a.Did != "" {
			did = "did: " + a.Did
		}
		fmt.Fprintf(out, "\n%s  %s  %s\n  asked: %s\n  %s\n  why: %s\n", a.Decision, time.UnixMilli(a.AtMs).Format("2006-01-02 15:04"), oneLine(a.About), oneLine(strings.Join(a.Asked, " / ")), oneLine(did), oneLine(a.Why))
	}
	if len(st.Acts) > 0 {
		fmt.Fprintln(out, "\nAll of one: crook decisions <id>. To change one, tell its agent.")
	}
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// serverRuns reports whether this machine's server listens.
func serverRuns() bool {
	l, err := serve.Listen(serve.Port)
	if err == nil {
		l.Close()
	}
	return err != nil
}
