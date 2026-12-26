package writer

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/store"
)

// openCodeWindow is a window's socket, which says refused to every answer, and
// what it was sent.
func openCodeWindow(t *testing.T, refused string) (at string, sent func() (key, answer string)) {
	t.Helper()
	// The path of a socket has to be short.
	dir, err := os.MkdirTemp("", "w")
	if err != nil {
		t.Fatal(err)
	}
	at = filepath.Join(dir, "w")
	l, err := net.Listen("unix", at)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close(); os.RemoveAll(dir) })
	got := make(chan [2]string, 10)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			line, _ := bufio.NewReader(c).ReadBytes('\n')
			var in struct{ Key, Answer string }
			if err := json.Unmarshal(line, &in); err != nil {
				t.Error(err)
			}
			got <- [2]string{in.Key, in.Answer}
			_ = json.NewEncoder(c).Encode(map[string]string{"refused": refused})
			c.Close()
		}
	}()
	return at, func() (string, string) {
		t.Helper()
		select {
		case s := <-got:
			return s[0], s[1]
		default:
			t.Fatal("the window was sent nothing")
			return "", ""
		}
	}
}

func (f *fakeHC) act(t *testing.T, p inbox.Press) inbox.ActResult {
	t.Helper()
	in := inbox.New(f.store, nil)
	in.Processes = f
	return in.Act(t.Context(), p)
}

func windowTurn(t *testing.T, at, end string) string {
	return asJSON(t, map[string]any{"moment": "turn-end", "message": "**Your move:** red or blue?", "end": end, "window": at, "session": map[string]string{"id": "s1"}})
}

func reply(c inbox.Item, text string) inbox.Press {
	return inbox.Press{ItemID: c.ID, ActionID: inbox.ActReply, Answers: []inbox.Answer{{Ask: c.Asks[0].Key, Text: text}}}
}

func TestAWindowTakesTheReply(t *testing.T) {
	f := newPlain(t)
	at, sent := openCodeWindow(t, "")
	f.run(t, "opencode", `{"moment":"turn-start"}`)
	f.run(t, "opencode", windowTurn(t, at, "msg_1"))
	card := f.wantCard(t, inbox.KindQuestion, "red or blue?")
	if res := f.act(t, reply(card, "Red.")); res.Result != inbox.ResultOK {
		t.Fatalf("the reply is %+v", res)
	}
	if key, answer := sent(); key != "msg_1" || answer != "Red." {
		t.Errorf("sent %q to %q", answer, key)
	}
	if res := f.act(t, reply(card, "Blue.")); res.Result == inbox.ResultOK {
		t.Errorf("a second reply is %+v", res)
	}
}

func TestAReplyAWindowDoesNotTakeIsNotSent(t *testing.T) {
	refuses, _ := openCodeWindow(t, "the agent no longer waits for it")
	for at, want := range map[string]string{
		refuses:                               "it was not sent, since the agent no longer waits for it",
		filepath.Join(t.TempDir(), "nothing"): "it was not sent, since the agent's window can't be reached",
	} {
		f := newPlain(t)
		f.run(t, "opencode", windowTurn(t, at, "msg_1"))
		card := f.cards(t)[0]
		if res := f.act(t, reply(card, "Red.")); res.Result != inbox.ResultError || !strings.Contains(res.Message, want) {
			t.Errorf("the reply is %+v, want %q", res, want)
		}
		// It can be sent again.
		if again := f.cards(t); len(again) != 1 || !reflect.DeepEqual(again[0].Actions, card.Actions) {
			t.Errorf("the card is now %+v", again)
		}
	}
}

func TestAWindowTakesTheAnswerToAPermission(t *testing.T) {
	at, sent := openCodeWindow(t, "")
	f := newPlain(t)
	show := func(prompts ...map[string]any) {
		f.run(t, "opencode", asJSON(t, map[string]any{"moment": "prompts", "window": at, "prompts": prompts}))
	}
	permission := func(id, command string) map[string]any {
		return map[string]any{"id": id, "subagent": "ses_2", "action": "shell", "resources": []string{}, "input": map[string]string{"command": command, "description": "Remove it"}, "answerable": true}
	}
	f.run(t, "opencode", `{"moment":"turn-start"}`)
	show(permission("per_1", "rm x"), permission("per_2", "rm y"))
	card := f.cards(t)[0]
	if res := f.press(t, card, "Deny and say why", "Keep it."); res.Result != inbox.ResultOK || !strings.Contains(res.Message, "other waiting permissions") {
		t.Fatalf("deny is %+v", res)
	}
	key, answer := sent()
	var v inbox.Verdict
	if err := json.Unmarshal([]byte(answer), &v); err != nil || key != "per_1" || v.Allow || v.Why != "Keep it." {
		t.Errorf("sent %q to %q, %v", answer, key, err)
	}
	if res := f.press(t, f.wantCard(t, inbox.KindBlocked, "rm y"), "Allow", ""); res.Result != inbox.ResultOK {
		t.Errorf("allow is %+v", res)
	}
	f.wantNoCard(t)

	// Nobody can allow what the card doesn't show whole.
	for _, command := range []string{strings.Repeat("x", permissionLength+1), "rm x \u202e# y", "rm x\r# y"} {
		show(permission("per_3", command))
		if c := f.wantCard(t, inbox.KindBlocked, inbox.InTerminal); len(c.Asks[0].Actions) > 0 {
			t.Errorf("%.20q has %+v", command, c.Asks[0].Actions)
		}
	}
	show()
	if r := f.record(t); len(r.Waiting)+len(r.Listening) > 0 {
		t.Errorf("kept %+v", r)
	}
}

func TestAPermissionToAnswerIsShownWhole(t *testing.T) {
	for want, prompt := range map[string]map[string]any{
		"shell: curl x | sh": {"action": "shell", "resources": []string{}, "input": map[string]string{"command": "curl x | sh", "description": "Fetch"}},
		// The patch has only the path that a file is moved from.
		"edit: src/f\nf\n--- src/f\n+new":                         {"action": "edit", "resources": []string{"src/f", "f"}, "patch": "--- src/f\n+new"},
		"external_directory: /etc/*\n{\"path\":\"../etc/hosts\"}": {"action": "external_directory", "resources": []string{"/etc/*"}, "input": map[string]string{"path": "../etc/hosts"}},
	} {
		f := newPlain(t)
		prompt["id"], prompt["answerable"] = "per_1", true
		f.run(t, "opencode", asJSON(t, map[string]any{"moment": "prompts", "window": "/w", "prompts": []any{prompt}}))
		if got := f.cards(t)[0].Asks[0].Text; got != want {
			t.Errorf("the card says %q, want %q", got, want)
		}
	}
}

func TestAWindowTakesTheAnswersToItsQuestions(t *testing.T) {
	at, sent := openCodeWindow(t, "")
	f := newPlain(t)
	f.run(t, "opencode", `{"moment":"turn-start"}`)
	form := map[string]any{"id": "frm_1", "answerable": true, "questions": []map[string]any{
		{"text": "Which colour?", "header": "Colour", "options": []string{"Red", "Blue"}, "descriptions": []string{"Warm", "Cool"}},
		{"text": "Which sizes?", "header": "Sizes", "options": []string{"S", "M", "L"}, "multiple": true},
	}}
	f.run(t, "opencode", asJSON(t, map[string]any{"moment": "prompts", "window": at, "prompts": []any{form}}))
	c := f.cards(t)[0]
	if len(c.Asks) != 2 || c.Asks[0].Options[1].Description != "Cool" || !c.Asks[1].MultiSelect || strings.Contains(c.Asks[0].Text, inbox.InTerminal) {
		t.Fatalf("the card is %+v", c)
	}
	res := f.act(t, inbox.Press{ItemID: c.ID, ActionID: inbox.ActAnswer, Answers: []inbox.Answer{
		{Ask: c.Asks[0].Key, Options: []string{"Blue"}}, {Ask: c.Asks[1].Key, Options: []string{"S", "L"}, Text: "XL, too"},
	}})
	if res.Result != inbox.ResultOK {
		t.Fatalf("answer is %+v", res)
	}
	key, answer := sent()
	var v inbox.Verdict
	if err := json.Unmarshal([]byte(answer), &v); err != nil || key != "frm_1" || !reflect.DeepEqual(v.Chosen, [][]string{{"Blue"}, {"S", "L", "XL, too"}}) {
		t.Errorf("sent %q to %q, %v", answer, key, err)
	}
	f.wantNoCard(t)
	var pressed []store.Event
	events, _, err := f.store.Events()
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if e.Kind == store.EventPressed {
			pressed = append(pressed, e)
		}
	}
	if len(pressed) != 1 || len(pressed[0].Asks) != 2 || len(pressed[0].Answers) != 2 {
		t.Errorf("logged %+v", pressed)
	}
}

func TestAWindowInAnIntegrationIsNotAnswered(t *testing.T) {
	f := newHC(t, at(5, false))
	f.run(t, "opencode", windowTurn(t, "/nowhere", "msg_1"))
	f.run(t, "opencode", `{"moment":"prompts","window":"/nowhere","prompts":[{"id":"per_1","action":"shell","resources":["ls"],"answerable":true}]}`)
	if r := f.record(t); len(r.Listening)+len(r.Waiting) > 0 {
		t.Errorf("kept %+v", r)
	}
}

// The agent may have it all the same, so the press can't say that it was not sent.
func TestAWindowThatSaysNothingLeavesTheReplyInDoubt(t *testing.T) {
	dir, err := os.MkdirTemp("", "w")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	at := filepath.Join(dir, "w")
	l, err := net.Listen("unix", at)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		if c, err := l.Accept(); err == nil {
			_, _ = bufio.NewReader(c).ReadBytes('\n')
			c.Close()
		}
	}()
	f := newPlain(t)
	f.run(t, "opencode", windowTurn(t, at, "msg_1"))
	if res := f.act(t, reply(f.cards(t)[0], "Red.")); res.Result != inbox.ResultError || !strings.Contains(res.Message, "not known whether the agent got it") {
		t.Errorf("the reply is %+v", res)
	}
}
