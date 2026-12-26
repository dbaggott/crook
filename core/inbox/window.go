package inbox

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"slices"
	"time"

	"github.com/dbaggott/crook/core/store"
)

// windowAnswer is what a harness's window is sent, as one line of JSON, and
// windowResult what it says back once its harness has taken the answer or
// refused it.
type windowAnswer struct {
	// Key is what the window calls what the answer is to.
	Key string `json:"key"`
	// Answer is the operator's reply, or for a prompt, the Verdict as JSON.
	Answer string `json:"answer"`
}

type windowResult struct {
	// Refused is why the agent did not get the answer, or empty when it did, and
	// Unsure whether the window can't tell.
	Refused string `json:"refused"`
	Unsure  bool   `json:"unsure"`
}

// errUnsure is why a press failed whose answer the window may still give.
var errUnsure = errors.New("it is not known whether the agent got it, so look in its window before you send it again")

// inWindow reports whether a window listens at id for an answer to the agent of r.
func inWindow(r store.Record, id string) bool {
	l := r.Listener(id)
	return l != nil && l.Window != ""
}

// refusedWith reports whether the agent of r, or the same subagent of its, waits
// on another permission than the one with id. OpenCode, the only harness with a
// window that listens, refuses all that one message asks for when it refuses one
// (observed with 2.5.1), and an agent waits on those of one message at a time.
func refusedWith(r store.Record, id string) bool {
	i := slices.IndexFunc(r.Waiting, func(w store.Waiting) bool { return w.ID == id })
	return i >= 0 && slices.ContainsFunc(r.Waiting, func(w store.Waiting) bool {
		return w.ID != id && w.Subagent == r.Waiting[i].Subagent && len(w.Questions) == 0
	})
}

// giveWindow gives answer to the window that l is, and keeps that it listens for
// that no more.
func (in *Inbox) giveWindow(ctx context.Context, name store.Agent, l store.Listener, answer string) error {
	if err := askWindow(ctx, l, answer); err != nil {
		return err
	}
	// The agent has it, whatever becomes of the record: the window's next report
	// puts that right.
	_ = in.Store.Update(name, func(r *store.Record, _ bool) error {
		if now := r.Listener(l.ID); now != nil && now.Key == l.Key {
			r.StopListening(l.ID)
			r.Waiting = without(r.Waiting, l.ID)
		}
		return nil
	})
	return nil
}

// askWindow sends answer to the window that l is, and returns nil once the
// window says that the agent got it.
func askWindow(ctx context.Context, l store.Listener, answer string) error {
	line, err := json.Marshal(windowAnswer{Key: l.Key, Answer: answer})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, takeTimeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", l.Window)
	if err != nil {
		return errors.New("it was not sent, since the agent's window can't be reached; it may be closed")
	}
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })()
	if _, err := conn.Write(append(line, '\n')); err != nil {
		return errUnsure
	}
	said, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		return errUnsure
	}
	var res windowResult
	if err := json.Unmarshal(said, &res); err != nil {
		return errUnsure
	}
	if res.Unsure {
		return errUnsure
	}
	if res.Refused != "" {
		return fmt.Errorf("it was not sent, since %s", res.Refused)
	}
	return nil
}
