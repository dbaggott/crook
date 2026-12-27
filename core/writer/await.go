package writer

import (
	"context"
	"errors"
	"fmt"
	"strings"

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
	intro := replyIntro
	if strings.HasPrefix(reply, inbox.AssistantIntro) {
		intro = ""
	}
	fmt.Fprintf(env.Err, "%s%s\n", intro, reply)
	return ReplyExit
}

func awaitReply(ctx context.Context, env Env, args []string) (string, error) {
	s, unread, err := sessionOn(env, args)
	if err != nil || unread != nil || env.Getenv(OffVariable) != "" {
		return "", errors.Join(err, unread)
	}
	lives := env.Lives(s.pid)
	r, err := s.reporter(ctx)
	if r.Name() == "" || !s.listened(r, r.Record()) {
		return "", err
	}
	return env.Inbox.Listen(ctx, r, func(rec store.Record) string {
		// Another hook tells crook of the turn's end beside this one.
		if id := rec.TurnListener(); rec.Session.ID == s.event.session.ID && rec.Listens(id) {
			return id
		}
		return ""
	}, lives)
}
