package inbox

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dbaggott/crook/core/integration"
	"github.com/dbaggott/crook/core/store"
)

// fakePanes is the one tmux pane there is, with what it was sent.
type fakePanes struct {
	screen string
	// gone is whether its agent has left it.
	gone bool
	sent []string
	// next is what it shows after a key.
	next string
}

func (p *fakePanes) At(_ context.Context, address string, pid int) (integration.Agent, bool) {
	return integration.Agent{Address: address, Pid: pid, Can: integration.ReadScreen | integration.SendText | integration.PressKeys}, !p.gone && address == "s,%1"
}

func (p *fakePanes) Screen(context.Context, integration.Agent) (string, error) { return p.screen, nil }

func (p *fakePanes) Send(_ context.Context, _ integration.Agent, text string) error {
	if p.gone {
		return errors.New("gone")
	}
	p.sent = append(p.sent, text)
	return nil
}

func (p *fakePanes) Answer(ctx context.Context, a integration.Agent, text string) error {
	return p.Send(ctx, a, text)
}

func (p *fakePanes) Keys(_ context.Context, _ integration.Agent, keys ...string) error {
	p.sent, p.screen = append(p.sent, keys...), p.next
	return nil
}

const codexPermission = `• I'll run it.

  Would you like to run the following command?

  $ touch x

› 1. Yes, proceed (y)
  2. Yes, and don't ask again for commands that start with ` + "`touch`" + ` (p)
  3. No, and tell Codex what to do differently (esc)

  Press enter to confirm or esc to cancel
`

func questionReport(t *testing.T) string {
	t.Helper()
	return reportJSON(t, Report{Version: ReportVersion, Writer: "test", Turn: 7, Ended: true, Asks: []ReportAsk{{Kind: KindQuestion, Text: "Red?"}}})
}

// paned is an inbox with an agent of harness in no integration that runs in a
// tmux pane, with record r, and that pane.
func paned(t *testing.T, harness string, r store.Record) (*fakeHC, *Inbox, *fakePanes, store.Agent) {
	t.Helper()
	f := newFakeHC(t)
	r.Harness, r.Pane = harness, "s,%1"
	name := f.aloneAt(300, r)
	in, p := f.inbox(), &fakePanes{}
	in.Panes = p
	return f, in, p, name
}

func onlyCard(t *testing.T, in *Inbox) Item {
	t.Helper()
	l, err := in.Items(t.Context())
	if err != nil || len(l.Items) != 1 {
		t.Fatalf("cards = %+v, %v, want one", l.Items, err)
	}
	return l.Items[0]
}

func TestAReplyGoesToTheAgentsPane(t *testing.T) {
	_, in, p, _ := paned(t, "codex", store.Record{Report: questionReport(t), Turn: store.Stopped, Reports: 2})
	it := onlyCard(t, in)
	reply := func() ActResult {
		return in.Act(t.Context(), Press{ItemID: it.ID, ActionID: ActReply, Answers: []Answer{{Ask: it.Asks[0].Key, Text: "one\ntwo"}}})
	}
	if it.Agent.Integration != "" || it.button("", ActJump) != nil || strings.Contains(it.Asks[0].Text, InTerminal) {
		t.Errorf("card = %+v, want one of an agent in no integration that can be answered", it)
	}
	p.screen = codexPermission
	if res := reply(); res.Result != ResultError || !strings.Contains(res.Message, "shows a prompt") {
		t.Errorf("a reply while a prompt shows = %+v", res)
	}
	p.screen, p.gone = "", true
	if res := reply(); res.Result == ResultOK || len(p.sent) > 0 {
		t.Errorf("a reply to an agent that left = %+v, sent %q", res, p.sent)
	}
	if now := onlyCard(t, in); now.ID != it.ID || now.button("", ActReply) != nil || !strings.Contains(now.Asks[0].Text, InTerminal) {
		t.Errorf("the card of an agent that left its pane = %+v", now)
	}
	p.gone = false
	if res := reply(); res.Result != ResultOK || !slices.Equal(p.sent, []string{"one\ntwo"}) {
		t.Errorf("reply = %+v, sent %q", res, p.sent)
	}
}

func TestAHookThatListensComesBeforeThePane(t *testing.T) {
	f, in, p, name := paned(t, "claude-code", store.Record{Report: questionReport(t), Turn: store.Stopped, Reports: 3, Listening: []store.Listener{{ID: "turn-3"}}})
	it := onlyCard(t, in)
	took := hook(t, f, name)
	res := in.Act(t.Context(), Press{ItemID: it.ID, ActionID: ActReply, Answers: []Answer{{Ask: it.Asks[0].Key, Text: "yes"}}})
	if text := took(); res.Result != ResultOK || text != "yes" || len(p.sent) > 0 {
		t.Errorf("reply = %+v, the hook got %q and the pane %q", res, text, p.sent)
	}
}

func TestAPermissionIsAnsweredInTheAgentsPane(t *testing.T) {
	waiting := func(ids ...string) store.Record {
		r := store.Record{Report: writerReport(t, 7, false), Turn: store.Running, Reports: 2}
		for _, id := range ids {
			r.Waiting = append(r.Waiting, store.Waiting{ID: id, Text: "shell: touch x", Call: "touch x", Shown: true})
		}
		return r
	}
	f, in, p, name := paned(t, "codex", waiting("permission-1"))
	unread := onlyCard(t, in)
	if len(unread.Asks[0].Actions) > 0 || !strings.Contains(unread.Asks[0].Text, InTerminal) {
		t.Errorf("the card of a prompt not on the screen = %+v", unread)
	}
	p.screen = codexPermission
	it := onlyCard(t, in)
	if it.ID != unread.ID || len(it.Asks[0].Actions) != 3 || it.Asks[0].Text != "shell: touch x" || strings.Contains(it.Asks[0].Text, InTerminal) {
		t.Fatalf("card = %+v, want the same one with the prompt's options", it)
	}
	f.aloneAt(300, func() store.Record {
		r := waiting("permission-1")
		r.Harness, r.Pane, r.Waiting[0].Text = "codex", "s,%1", "shell: touc…"
		return r
	}())
	if cut := onlyCard(t, in); !strings.Contains(cut.Asks[0].Text, "$ touch x") {
		t.Errorf("the card of a call that the hook cut = %+v, want what the screen shows", cut)
	}
	allow := Press{ItemID: it.ID, Ask: it.Asks[0].Key, ActionID: it.Asks[0].Actions[0].ID}
	p.screen = strings.Replace(codexPermission, "touch x", "rm x", 1)
	if res := in.Act(t.Context(), allow); res.Result != ResultStale || len(p.sent) > 0 {
		t.Errorf("Allow of another prompt = %+v, pressed %q", res, p.sent)
	}
	p.screen, p.next = codexPermission, codexPermission
	if res := in.Act(t.Context(), allow); res.Result != ResultError {
		t.Errorf("Allow that the agent did not take = %+v", res)
	}
	p.sent, p.next = nil, "• Running touch x"
	if res := in.Act(t.Context(), allow); res.Result != ResultOK || !slices.Equal(p.sent, []string{"1"}) {
		t.Errorf("Allow = %+v, pressed %q", res, p.sent)
	}
	if r, _, _ := f.store.Get(name); len(r.Waiting) > 0 {
		t.Errorf("the prompt still waits: %+v", r.Waiting)
	}

	two := waiting("permission-1", "permission-2")
	two.Waiting[0].Call = "ls"
	f, in, p, name = paned(t, "codex", two)
	p.screen, p.next = codexPermission, strings.Replace(codexPermission, "touch x", "ls", 1)
	it = onlyCard(t, in)
	res := in.Act(t.Context(), Press{ItemID: it.ID, Ask: it.Asks[0].Key, ActionID: it.Asks[0].Actions[0].ID})
	if r, _, _ := f.store.Get(name); res.Result != ResultOK || len(r.Waiting) != 1 || r.Waiting[0].ID != "permission-1" {
		t.Errorf("Allow of the second of two = %+v, and %+v wait", res, r.Waiting)
	}
}

func TestAPermissionHasButtonsOnlyWhenThePaneShowsAllOfIt(t *testing.T) {
	for call, want := range map[string]bool{
		"touch x":              true,
		"touch":                false,
		"rm -rf y\ntouch x":    false,
		"touch x\nrm -rf y":    false,
		"":                     false,
		"write_file {\"a\":1}": false,
	} {
		_, in, p, _ := paned(t, "codex", store.Record{Report: writerReport(t, 7, false), Turn: store.Running, Reports: 2, Waiting: []store.Waiting{{ID: "permission-1", Text: call, Call: call, Shown: true}}})
		p.screen = codexPermission
		if got := len(onlyCard(t, in).Asks[0].Actions) > 0; got != want {
			t.Errorf("buttons for %q: %v, want %v", call, got, want)
		}
	}
	question := []string{"Requesting permission for:", "touch a &&", "touch b", "Run this command?"}
	if got := antigravityCall(question); squash(got) != "toucha&&touchb" {
		t.Errorf("antigravityCall = %q", got)
	}
	if got := antigravityCall(question[1:]); got != "" {
		t.Errorf("antigravityCall of a question cut at its top = %q", got)
	}
}

func TestNoTextGoesToAPaneWhileAPromptWaits(t *testing.T) {
	_, in, p, name := paned(t, "opencode", store.Record{Report: writerReport(t, 7, false), Turn: store.Running, Reports: 2, Waiting: []store.Waiting{{ID: "permission-1", Text: "bash: ls"}}})
	p.screen = "Permission required\n Allow once   Allow always   Reject"
	if res := in.Tell(t.Context(), ItemID(name.String(), "w7", askCardKey), "I merged it."); res.Result != ResultError || len(p.sent) > 0 {
		t.Errorf("Tell = %+v, sent %q", res, p.sent)
	}
}

func TestWhatTheAssistantMergedIsNotTypedInAPane(t *testing.T) {
	_, in, p, name := paned(t, "codex", store.Record{Report: questionReport(t), Turn: store.Stopped, Reports: 2})
	if err := in.tell(t.Context(), name, "I merged it.", false); err == nil || len(p.sent) > 0 {
		t.Errorf("tell = %v, sent %q", err, p.sent)
	}
	if err := in.tell(t.Context(), name, "I merged it.", true); err != nil || len(p.sent) != 1 {
		t.Errorf("tell for the operator = %v, sent %q", err, p.sent)
	}
}

func TestAPaneGetsOneReplyToATurnAndNoneOfTheAssistants(t *testing.T) {
	f, in, p, name := paned(t, "codex", store.Record{Report: questionReport(t), Turn: store.Stopped, Reports: 2})
	it := onlyCard(t, in)
	press := Press{ItemID: it.ID, ActionID: ActReply, Answers: []Answer{{Ask: it.Asks[0].Key, Text: "one"}}}
	theirs := press
	theirs.Standing = &Standing{}
	if res := in.Act(t.Context(), theirs); res.Result == ResultOK || len(p.sent) > 0 {
		t.Errorf("the assistant's reply = %+v, sent %q", res, p.sent)
	}
	f.started[name.Pid] = time.Now().Add(time.Hour)
	if res := in.Act(t.Context(), press); res.Result != ResultError || len(p.sent) > 0 {
		t.Errorf("a reply while an editor is open in the agent = %+v, sent %q", res, p.sent)
	}
	delete(f.started, name.Pid)
	first, second := in.Act(t.Context(), press), in.Act(t.Context(), press)
	if first.Result != ResultOK || second.Result != ResultStale || len(p.sent) != 1 {
		t.Errorf("two replies = %+v and %+v, sent %q", first, second, p.sent)
	}
}

func TestAFormIsAnsweredOnlyWhileThePaneShowsIt(t *testing.T) {
	_, in, _, _ := paned(t, "antigravity", store.Record{Report: writerReport(t, 7, false), Turn: store.Running, Reports: 2, Waiting: []store.Waiting{{
		ID: "q", Shown: true, Questions: []store.Question{{Text: "A?", Options: []store.Option{{Label: "x"}}}, {Text: "B?", Options: []store.Option{{Label: "y"}}}},
	}}})
	if it := onlyCard(t, in); it.button("", ActAnswer) != nil {
		t.Errorf("card = %+v, want no Answer", it)
	}
}
