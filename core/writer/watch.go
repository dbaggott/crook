package writer

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/store"
)

// WatchCommand is the subcommand of crook that watches a prompt, in a process of
// its own, since a silent harness shows the prompt only once its hooks ended.
const WatchCommand = "watch-prompt"

// How long a prompt may take to be answered before it needs a card, and how
// often it is looked at, before that and after.
const (
	promptPatience = 6 * time.Second
	patientPoll    = 500 * time.Millisecond
	waitingPoll    = 2 * time.Second
)

// watched is a prompt that is watched, with the transcript of the agent that
// shows it, and where in that it is.
type watched struct {
	store.Waiting
	transcript, at string
	// ran are the processes that ran the same command before it.
	ran []int
}

// watch has crook watch the prompt w of the session's event.
func (s session) watch(w store.Waiting) error {
	transcript := ""
	if s.event.session != nil {
		transcript = s.event.session.Transcript
	}
	return s.env.Detach(WatchCommand, s.harness.Name, strconv.Itoa(s.pid), w.ID, transcript, s.event.at, strings.Trim(fmt.Sprint(running(s.env, s.pid, w.Call)), "[]"))
}

// WatchPrompt tells crook that a prompt was left waiting, once it was, and that it
// waits no longer, when its harness shows that and no hook says so. It ends with
// the prompt or the harness. args are watch's.
func WatchPrompt(ctx context.Context, env Env, args []string) error {
	return watchPrompt(ctx, env, args, promptPatience, patientPoll, waitingPoll)
}

func watchPrompt(ctx context.Context, env Env, args []string, patience, early, late time.Duration) error {
	if len(args) != 6 {
		return errors.New("want a harness, its pid, a prompt, a transcript, a place in it and what ran before")
	}
	i := slices.IndexFunc(Harnesses, func(h Harness) bool { return h.Name == args[0] && h.silent })
	if i < 0 {
		return fmt.Errorf("no prompt of harness %q is watched", args[0])
	}
	pid, err := strconv.Atoi(args[1])
	if err != nil {
		return fmt.Errorf("the harness's pid: %w", err)
	}
	var ran []int
	for _, p := range strings.Fields(args[5]) {
		before, err := strconv.Atoi(p)
		if err != nil {
			return fmt.Errorf("a process that ran before: %w", err)
		}
		ran = append(ran, before)
	}
	lives := env.Lives(pid)
	r, err := env.Inbox.Reporter(ctx, env.Agent(pid), "")
	if r.Name() == "" {
		return err
	}
	this := func(w store.Waiting) bool { return w.ID == args[2] }
	began := time.Now()
	for poll := early; time.Since(began) < inbox.ListenFor && lives(); time.Sleep(poll) {
		w, there, err := env.Inbox.Prompt(r, args[2])
		if err != nil || !there {
			return err
		}
		if settled := Harnesses[i].settled; settled != nil && settled(env, pid, watched{w, args[3], args[4], ran}) {
			return env.Inbox.PromptsOver(r, this)
		}
		if !w.Shown && time.Since(began) >= patience {
			if err := env.Inbox.PromptsWait(r, this); err != nil {
				return err
			}
			poll = late
		}
	}
	return nil
}
