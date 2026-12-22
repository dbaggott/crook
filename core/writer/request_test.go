package writer

import (
	"strings"
	"testing"

	"github.com/dbaggott/crook/core/inbox"
)

// Claude Code's hook inputs at the moments a request turns on.
const (
	byOperator = `{"hook_event_name":"UserPromptSubmit","session_id":"s1","prompt":"go on"}`
	byTask     = `{"hook_event_name":"UserPromptSubmit","session_id":"s1","prompt":"<task-notification>\n<task-id>b1</task-id>\n<status>completed</status>\n</task-notification>"}`
	cleared    = `{"hook_event_name":"SessionStart","session_id":"s1","source":"clear"}`
	prompted   = `{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"AskUserQuestion","tool_use_id":"toolu_01","tool_input":{"questions":[{"question":"Which?","header":"H","options":[{"label":"A"},{"label":"B"}],"multiSelect":false}]}}`

	asked    = "**Your move:** which colour should the new banner use on the settings page, red or blue?"
	reworded = "**Your move:** which colour should the new banner on the settings page use, red or blue?"
	another  = "**Your move:** may I deploy the build to staging now?"
)

// agentSession runs Claude Code's hooks one after another on one terminal,
// whose label each write replaces.
type agentSession struct {
	t *testing.T
	f *fakeHC
}

func newSession(t *testing.T) *agentSession { return &agentSession{t, newHC("")} }

// hook runs one hook and returns the label it wrote.
func (s *agentSession) hook(input string) inbox.Label {
	s.t.Helper()
	s.f.wrote = nil
	s.f.run(s.t, "claude", input)
	l := s.f.written(s.t)
	s.f.label = strings.TrimPrefix(s.f.wrote[0], "t3 crook=")
	return l
}

func (s *agentSession) end(message string) inbox.Label {
	s.t.Helper()
	return s.hook(drivers(s.t)[0].end(s.t, message))
}

// wantRequest checks an ended label's request: of turn want, or its own turn
// when want is 0.
func wantRequest(t *testing.T, l inbox.Label, want uint64) {
	t.Helper()
	if want == 0 {
		want = l.Turn
	}
	if l.RequestTurn() != want || l.Request != nil && *l.Request == l.Turn {
		t.Errorf("turn %d: request %v, want %d, written only when it is not the label's own turn", l.Turn, l.Request, want)
	}
}

func TestAnOperatorsTurnCarriesNoAsksForward(t *testing.T) {
	s := newSession(t)
	first := s.end(asked)
	if l := s.hook(byOperator); l.Open != nil {
		t.Errorf("open = %+v, want none", l.Open)
	}
	wantRequest(t, s.end(asked), 0)
	if first.Request != nil {
		t.Errorf("a first ask has request %v", *first.Request)
	}
}

func TestATaskNotificationsTurnCarriesTheUnansweredAsks(t *testing.T) {
	s := newSession(t)
	first := s.end(asked)
	l := s.hook(byTask)
	if l.Open == nil || l.Open.Request != first.Turn || !repeats(l.Open.Asks, first.Asks) {
		t.Fatalf("open = %+v, want turn %d's asks", l.Open, first.Turn)
	}
	wantRequest(t, s.end(reworded), first.Turn)
}

func TestThreeTaskTurnsInARowKeepTheRequest(t *testing.T) {
	s := newSession(t)
	first := s.end(asked)
	for i, message := range []string{reworded, asked, asked} {
		if l := s.hook(byTask); l.Open == nil || l.Open.Request != first.Turn {
			t.Fatalf("repeat %d: open = %+v, want request %d", i+1, l.Open, first.Turn)
		}
		wantRequest(t, s.end(message), first.Turn)
	}
}

func TestOtherAsksStartANewRequest(t *testing.T) {
	s := newSession(t)
	s.end(asked)
	s.hook(byTask)
	wantRequest(t, s.end(another), 0)
	s.hook(byTask)
	two := s.end("**Your move:**\n- may I deploy the build to staging now?\n- should the docs say so?")
	if len(two.Asks) != 2 {
		t.Fatalf("asks = %+v, want two", two.Asks)
	}
	wantRequest(t, two, 0)
}

func TestTheOperatorsWordDropsTheOpenAsks(t *testing.T) {
	t.Run("a message typed while the agent's own turn runs", func(t *testing.T) {
		s := newSession(t)
		s.end(asked)
		s.hook(byTask)
		if l := s.hook(byOperator); l.Open != nil {
			t.Errorf("open = %+v, want none", l.Open)
		}
		wantRequest(t, s.end(asked), 0)
	})
	t.Run("a prompt of questions", func(t *testing.T) {
		s := newSession(t)
		s.end(asked)
		s.hook(byTask)
		if l := s.hook(prompted); l.Open != nil || l.Prompt == nil {
			t.Errorf("open = %+v, prompt %+v, want the prompt and no open", l.Open, l.Prompt)
		}
		wantRequest(t, s.end(asked), 0)
	})
}

func TestDoubtStartsANewRequest(t *testing.T) {
	t.Run("an unseen start", func(t *testing.T) {
		s := newSession(t)
		s.end(asked)
		wantRequest(t, s.end(asked), 0)
	})
	t.Run("a cleared session", func(t *testing.T) {
		s := newSession(t)
		s.end(asked)
		s.hook(byTask)
		s.hook(cleared)
		if l := s.hook(byTask); l.Open != nil {
			t.Errorf("open = %+v, want none", l.Open)
		}
		wantRequest(t, s.end(asked), 0)
	})
	t.Run("another pid's label", func(t *testing.T) {
		s := newSession(t)
		s.end(asked)
		s.f.label = strings.Replace(s.f.label, `"pid":4242`, `"pid":99`, 1)
		if l := s.hook(byTask); l.Open != nil {
			t.Errorf("open = %+v, want none", l.Open)
		}
		wantRequest(t, s.end(asked), 0)
	})
	t.Run("a label that is not valid", func(t *testing.T) {
		s := newSession(t)
		s.f.label = "{"
		if l := s.hook(byTask); l.Open != nil {
			t.Errorf("open = %+v, want none", l.Open)
		}
	})
	t.Run("a harness that does not say who started the turn", func(t *testing.T) {
		s := newSession(t)
		s.end(asked)
		s.f.wrote = nil
		s.f.run(t, "codex", read(t, "testdata/codex-prompt.json"))
		if l := s.f.written(t); l.Open != nil {
			t.Errorf("open = %+v, want none", l.Open)
		}
	})
}

// A press the operator made, on whichever surface, is their word on the
// request: the terminal records it, and the writer reads it at the turn's end.
func TestThePressesRecordedOnTheTerminal(t *testing.T) {
	// repeatAfter ends a task's turn on message, with others set on the
	// terminal as that turn ends, after a first turn that asked.
	repeatAfter := func(t *testing.T, message string, others func(first inbox.Label) map[string]string) (inbox.Label, inbox.Label) {
		t.Helper()
		s := newSession(t)
		first := s.end(asked)
		s.hook(byTask)
		s.f.others = others(first)
		return first, s.end(message)
	}
	refused := func(pid int, turn uint64) func(inbox.Label) map[string]string {
		return func(inbox.Label) map[string]string {
			return map[string]string{inbox.RefusedKey: inbox.ItemID("t3", pid, inbox.WriterTurn(turn), "turn")}
		}
	}
	dismissed := func(request uint64, message string) func(inbox.Label) map[string]string {
		return func(first inbox.Label) map[string]string {
			asks, _ := closingAsks(message)
			return map[string]string{inbox.HiddenKey: inbox.RequestID("t3", group, request) + ":" + inbox.AsksDigest(asks)}
		}
	}

	t.Run("a press refused on the request's card makes the repeat a new request", func(t *testing.T) {
		first, l := repeatAfter(t, asked, func(first inbox.Label) map[string]string { return refused(group, first.Turn)(first) })
		wantRequest(t, l, 0)
		if l.Turn == first.Turn {
			t.Fatal("no new turn")
		}
	})
	t.Run("so does one refused on a later card of the request", func(t *testing.T) {
		_, l := repeatAfter(t, asked, func(first inbox.Label) map[string]string { return refused(group, first.Turn+1)(first) })
		wantRequest(t, l, 0)
	})
	t.Run("one refused on a card before the request changes nothing", func(t *testing.T) {
		first, l := repeatAfter(t, asked, func(first inbox.Label) map[string]string { return refused(group, first.Turn-1)(first) })
		wantRequest(t, l, first.Turn)
	})
	t.Run("one of another agent's changes nothing", func(t *testing.T) {
		first, l := repeatAfter(t, asked, func(first inbox.Label) map[string]string { return refused(99, first.Turn)(first) })
		wantRequest(t, l, first.Turn)
	})
	t.Run("identical asks keep a dismissed request, which keeps them hidden", func(t *testing.T) {
		first, l := repeatAfter(t, asked, func(first inbox.Label) map[string]string { return dismissed(first.Turn, asked)(first) })
		wantRequest(t, l, first.Turn)
	})
	t.Run("asks other than the dismissed ones start a new request", func(t *testing.T) {
		_, l := repeatAfter(t, reworded, func(first inbox.Label) map[string]string { return dismissed(first.Turn, asked)(first) })
		wantRequest(t, l, 0)
	})
	t.Run("a dismissal of an earlier request changes nothing", func(t *testing.T) {
		first, l := repeatAfter(t, reworded, func(first inbox.Label) map[string]string { return dismissed(first.Turn-1, asked)(first) })
		wantRequest(t, l, first.Turn)
	})
}
