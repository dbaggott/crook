package writer

import (
	"context"
	"errors"
	"fmt"

	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/store"
)

// ReplyExit is the exit code of `crook await-reply` that says it wrote the
// operator's reply. No other command of crook's exits with it.
const ReplyExit = 10

// replyIntro precedes the operator's reply. The harness gives it to the agent as
// what a hook said.
const replyIntro = "This is the operator's answer, given through crook. Take it as if they had typed it here:\n\n"

// AwaitReply runs the hook of the harness args names that waits, once a turn has
// ended, for the operator's reply to it. It writes that to env's Err and returns
// ReplyExit, or another code when there is none.
func AwaitReply(ctx context.Context, env Env, args []string) (exit int) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(env.Err, "crook await-reply: %v\n", r)
			exit = 1
		}
	}()
	reply, err := awaitReply(ctx, env, args)
	if err != nil {
		fmt.Fprintf(env.Err, "crook await-reply: %v\n", err)
		return 1
	}
	if reply == "" {
		return 0
	}
	fmt.Fprintf(env.Err, "%s%s\n", replyIntro, reply)
	return ReplyExit
}

func awaitReply(ctx context.Context, env Env, args []string) (string, error) {
	s, unread, err := sessionOn(env, args)
	if err != nil || unread != nil || env.Getenv(OffVariable) != "" || !s.event.awaitsReply {
		return "", errors.Join(err, unread)
	}
	lives := env.Lives(s.pid)
	r, err := s.reporter(ctx)
	if r.Name() == "" || !s.takesReply(r, r.Record()) {
		return "", err
	}
	return env.Inbox.AwaitReply(ctx, r, s.event.session.ID, lives)
}

// takesReply reports whether a hook awaits the operator's reply to the turn
// whose end is the session's event: only for an agent that crook serves outside
// an integration, which would take the reply itself. Its agent is r, and last
// what crook has of it.
func (s session) takesReply(r inbox.Reporter, last store.Record) bool {
	return s.event.awaitsReply && s.event.session != nil && !r.Integrated() && last.Integration == "" && s.counts(r)
}
