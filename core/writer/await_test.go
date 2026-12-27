package writer

import (
	"bytes"
	"context"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/integration"
	"github.com/dbaggott/crook/core/store"
)

// waiting is a hook that awaits a reply.
type waiting struct {
	done   chan struct{}
	exit   int
	stderr bytes.Buffer
	// dead is whether its harness was killed, and stop ends the hook itself.
	dead atomic.Bool
	stop context.CancelFunc
}

// await starts the hook that awaits a reply on input, which its harness runs
// beside f's.
func (f *fakeHC) await(t *testing.T, harness, input string) *waiting {
	t.Helper()
	own := *f
	in := inbox.New(own.store, []integration.Integration{integration.NewHerdr(&own)})
	in.Processes = &own
	ctx, stop := context.WithCancel(t.Context())
	w := &waiting{done: make(chan struct{}), stop: stop}
	env := Env{
		In: strings.NewReader(input), Out: io.Discard, Err: &w.stderr,
		Inbox: in, Agent: func(int) int { return group }, Detached: func(int) bool { return own.detached },
		Hosted: !own.unhosted, Limited: own.limited, Getenv: func(k string) string { return own.env[k] }, Args: func(int) []string { return own.args },
		Lives: func(int) func() bool { return func() bool { return !w.dead.Load() } },
	}
	go func() {
		defer close(w.done)
		w.exit = AwaitReply(ctx, env, []string{harness, "1"})
	}()
	t.Cleanup(func() { stop(); <-w.done })
	return w
}

// ended waits until the hook has, and returns its exit code and stderr.
func (w *waiting) ended(t *testing.T) (int, string) {
	t.Helper()
	select {
	case <-w.done:
	case <-time.After(20 * time.Second):
		t.Fatal("the hook goes on")
	}
	return w.exit, w.stderr.String()
}

// waits holds that the hook still waits.
func (w *waiting) waits(t *testing.T) {
	t.Helper()
	select {
	case <-w.done:
		t.Fatalf("the hook ended with %d: %s", w.exit, w.stderr.String())
	case <-time.After(300 * time.Millisecond):
	}
}

func (f *fakeHC) reply(t *testing.T, c inbox.Item, answers ...string) inbox.ActResult {
	t.Helper()
	in := inbox.New(f.store, []integration.Integration{integration.NewHerdr(f)})
	in.Processes = f
	p := inbox.Press{ItemID: c.ID, ActionID: inbox.ActReply}
	for i, a := range answers {
		p.Answers = append(p.Answers, inbox.Answer{Ask: c.Asks[i].Key, Text: a})
	}
	return in.Act(t.Context(), p)
}

func offersReply(c inbox.Item) bool {
	for _, a := range c.Actions {
		if a.ID == inbox.ActReply {
			return true
		}
	}
	return false
}

// claude is the driver of Claude Code, the only harness that takes a reply.
func claude(t *testing.T) (start, notified string, end func(message string) string) {
	d := drivers(t)[0]
	return d.start, with(t, d.start, map[string]any{"prompt": taskNotification + "\n<summary>Stop hook feedback</summary>"}),
		// The agent was asked already, so that the turn ends whatever it says.
		func(message string) string {
			return with(t, d.end(t, message), map[string]any{"stop_hook_active": true})
		}
}

func TestAReplyReachesTheWaitingHook(t *testing.T) {
	start, _, end := claude(t)
	for name, c := range map[string]struct {
		message string
		answers []string
		want    []string
	}{
		"one ask":              {"**Your move:** red or blue?", []string{"blue"}, []string{"\n\nblue\n"}},
		"several":              {"**Your move:**\n- red or blue?\n- merge it.", []string{"blue", "done"}, []string{"> red or blue?", "blue", "> merge it.", "done"}},
		"nothing was declared": {"Shall I go on?", []string{"go on"}, []string{"\n\ngo on\n"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newPlain(t)
			f.run(t, "claude", start)
			// The harness runs the two hooks of a turn's end side by side.
			w := f.await(t, "claude", end(c.message))
			w.waits(t)
			f.run(t, "claude", end(c.message))
			cards := f.cards(t)
			if len(cards) != 1 || !offersReply(cards[0]) {
				t.Fatalf("cards %+v, want one with Reply", cards)
			}
			w.waits(t)
			if res := f.reply(t, cards[0], c.answers...); res.Result != inbox.ResultOK {
				t.Fatalf("the reply is %+v", res)
			}
			exit, said := w.ended(t)
			if exit != ReplyExit || !strings.HasPrefix(said, replyIntro) {
				t.Errorf("exit %d, %q", exit, said)
			}
			for _, want := range c.want {
				if !strings.Contains(said, want) {
					t.Errorf("said %q, want %q in it", said, want)
				}
			}
			if r := f.record(t); r.Listens(r.TurnListener()) || r.Reply() == "" {
				t.Errorf("kept %+v", r)
			}
			if res := f.reply(t, cards[0], c.answers...); res.Result != inbox.ResultStale {
				t.Errorf("a second reply is %+v", res)
			}
		})
	}
}

// The card can be pressed before the hook waits.
func TestAReplyWaitsForTheHook(t *testing.T) {
	start, _, end := claude(t)
	f := newPlain(t)
	f.run(t, "claude", start)
	f.run(t, "claude", end("**Your move:** red or blue?"))
	c := f.wantCard(t, "question", "red or blue?")
	result := make(chan inbox.ActResult)
	go func() {
		own := *f
		result <- own.reply(t, c, "blue")
	}()
	time.Sleep(500 * time.Millisecond)
	w := f.await(t, "claude", end("**Your move:** red or blue?"))
	if res := <-result; res.Result != inbox.ResultOK {
		t.Errorf("the reply is %+v", res)
	}
	if exit, said := w.ended(t); exit != ReplyExit || !strings.Contains(said, "blue") {
		t.Errorf("exit %d, %q", exit, said)
	}
}

func TestTheHookEndsWithNoReply(t *testing.T) {
	start, notified, end := claude(t)
	for name, c := range map[string]struct {
		then func(t *testing.T, f *fakeHC, w *waiting)
		// stays is whether the turn's card does.
		stays bool
	}{
		"a prompt is typed": {func(t *testing.T, f *fakeHC, _ *waiting) { f.run(t, "claude", start) }, false},
		"a task of its own": {func(t *testing.T, f *fakeHC, _ *waiting) { f.run(t, "claude", notified) }, false},
		"the session ends": {func(t *testing.T, f *fakeHC, _ *waiting) {
			f.run(t, "claude", with(t, end(""), map[string]any{"hook_event_name": "SessionEnd"}))
		}, false},
		"the harness is killed": {func(_ *testing.T, _ *fakeHC, w *waiting) { w.dead.Store(true) }, true},
		"the hook is stopped":   {func(_ *testing.T, _ *fakeHC, w *waiting) { w.stop() }, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newPlain(t)
			f.run(t, "claude", start)
			f.run(t, "claude", end("**Your move:** red or blue?"))
			card := f.wantCard(t, "question", "red or blue?")
			w := f.await(t, "claude", end("**Your move:** red or blue?"))
			w.waits(t)
			c.then(t, f, w)
			if exit, said := w.ended(t); exit != 0 || said != "" {
				t.Errorf("exit %d, %q", exit, said)
			}
			cards := f.cards(t)
			if (len(cards) == 1) != c.stays || c.stays && offersReply(cards[0]) {
				t.Errorf("cards %+v", cards)
			}
			if res := f.reply(t, card, "blue"); res.Result != inbox.ResultStale {
				t.Errorf("a reply is %+v", res)
			}
		})
	}
}

// Another hook of the harness can have it go on past a turn's end, with no
// start of a turn.
func TestATurnEndsAgain(t *testing.T) {
	start, _, end := claude(t)
	f := newPlain(t)
	f.run(t, "claude", start)
	f.run(t, "claude", end("**Your move:** red?"))
	first := f.await(t, "claude", end("**Your move:** red?"))
	first.waits(t)
	second := f.await(t, "claude", end("**Your move:** blue?"))
	f.run(t, "claude", end("**Your move:** blue?"))
	second.waits(t)
	if res := f.reply(t, f.wantCard(t, "question", "blue?"), "yes"); res.Result != inbox.ResultOK {
		t.Errorf("the reply is %+v", res)
	}
	a, _ := first.ended(t)
	b, _ := second.ended(t)
	if a+b != ReplyExit {
		t.Errorf("exits %d and %d, want one reply", a, b)
	}
}

func TestNoHookWaitsWhereNoReplyIsTaken(t *testing.T) {
	ds := drivers(t)
	const message = "**Your move:** red or blue?"
	for name, c := range map[string]struct {
		f     *fakeHC
		d     driver
		event string
	}{
		"claude -p": {func() *fakeHC {
			f := newPlain(t)
			f.env = map[string]string{"CLAUDE_CODE_ENTRYPOINT": "sdk-cli"}
			return f
		}(), ds[0], ""},
		"crook is off":     {func() *fakeHC { f := newPlain(t); f.env = map[string]string{OffVariable: "1"}; return f }(), ds[0], ""},
		"crook is limited": {func() *fakeHC { f := newPlain(t); f.limited = true; return f }(), ds[0], ""},
		"in Herdr":         {newHC(t, ""), ds[0], ""},
		"last seen in Herdr": {func() *fakeHC {
			f := newPlain(t)
			f.set(t, func(r *store.Record) { r.Integration = "herdr" })
			return f
		}(), ds[0], ""},
		"a subagent's":        {newPlain(t), ds[0], ds[0].dispatched(t, ds[0].end(t, message))},
		"another event":       {newPlain(t), ds[0], ds[0].start},
		"Codex takes none":    {newPlain(t), ds[1], ""},
		"OpenCode takes none": {newPlain(t), ds[3], ""},
	} {
		t.Run(name, func(t *testing.T) {
			event := c.event
			if event == "" {
				event = c.d.end(t, message)
			}
			c.f.run(t, c.d.name, c.d.start)
			c.f.run(t, c.d.name, event)
			began := time.Now()
			if exit, said := c.f.await(t, c.d.name, event).ended(t); exit != 0 || said != "" {
				t.Errorf("exit %d, %q", exit, said)
			}
			if time.Since(began) > 3*time.Second {
				t.Error("it waited")
			}
			if r := c.f.record(t); len(r.Listening) > 0 {
				t.Errorf("kept %+v", r)
			}
		})
	}
}

func TestAwaitReplyFailsWithACodeOfItsOwn(t *testing.T) {
	var said bytes.Buffer
	for _, args := range [][]string{nil, {"claude"}, {"nothing", "1"}, {"claude", "x"}} {
		if exit := AwaitReply(t.Context(), Env{In: strings.NewReader("{}"), Err: &said}, args); exit != 1 {
			t.Errorf("%q: exit %d", args, exit)
		}
	}
	if exit := AwaitReply(t.Context(), Env{Err: &said}, []string{"claude", "1"}); exit != 1 {
		t.Errorf("a panic exits with %d", exit)
	}
}

// Claude Code marks the turn that a reply starts as the agent's own.
func TestAReplyIsTheOperatorSpeaking(t *testing.T) {
	const message = "**Your move:** red or blue?"
	start, notified, end := claude(t)
	for _, replied := range []bool{true, false} {
		f := newPlain(t)
		f.run(t, "claude", start)
		f.run(t, "claude", end(message))
		first := f.wantCard(t, "question", "red or blue?")
		if replied {
			w := f.await(t, "claude", end(message))
			if res := f.reply(t, first, "which is cheaper?"); res.Result != inbox.ResultOK {
				t.Fatalf("the reply is %+v", res)
			}
			w.ended(t)
		}
		f.set(t, func(r *store.Record) { r.Dismissed = first.Dismissed() })
		f.wantNoCard(t)
		f.run(t, "claude", notified)
		f.run(t, "claude", end(message))
		if !replied {
			f.wantNoCard(t)
			continue
		}
		if again := f.wantCard(t, "question", "red or blue?"); again.Request == first.Request {
			t.Errorf("it is still the request %s", again.Request)
		}
		// A later turn of the agent's own repeats that one.
		request := f.cards(t)[0].Request
		f.run(t, "claude", notified)
		f.run(t, "claude", end(message))
		if again := f.wantCard(t, "question", "red or blue?"); again.Request != request {
			t.Errorf("the repeat is another request, %s", again.Request)
		}
	}
}

func TestTheAssistantsReplyIsNotTheOperators(t *testing.T) {
	f := newPlain(t)
	start, _, end := claude(t)
	f.run(t, "claude", start)
	w := f.await(t, "claude", end("**Your move:** red or blue?"))
	f.run(t, "claude", end("**Your move:** red or blue?"))
	it := f.cards(t)[0]
	in := inbox.New(f.store, []integration.Integration{integration.NewHerdr(f)})
	in.Processes = f
	res := in.Act(t.Context(), inbox.Press{
		ItemID: it.ID, ActionID: inbox.ActReply, Answers: []inbox.Answer{{Ask: it.Asks[0].Key, Text: "red"}},
		Standing: &inbox.Standing{Why: "w", Allows: func(string) error { return nil }},
	})
	if exit, said := w.ended(t); res.Result != inbox.ResultOK || exit != ReplyExit || said != inbox.AssistantIntro+"red\n" {
		t.Errorf("act = %+v, exit %d, said %q", res, exit, said)
	}
}
