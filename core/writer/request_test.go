package writer

import (
	"testing"

	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/store"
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

// agentSession runs Claude Code's hooks one after another for one agent.
type agentSession struct {
	t *testing.T
	f *fakeHC
}

func newSession(t *testing.T) *agentSession { return &agentSession{t, newHC(t, "")} }

// hook runs one hook and returns the report it made.
func (s *agentSession) hook(input string) inbox.Report {
	s.t.Helper()
	s.f.had = s.f.record(s.t).Reports
	s.f.run(s.t, "claude", input)
	return s.f.written(s.t)
}

func (s *agentSession) end(message string) inbox.Report {
	s.t.Helper()
	return s.hook(drivers(s.t)[0].end(s.t, message))
}

// wantRequest checks an ended report's request: of turn want, or its own turn
// when want is 0.
func wantRequest(t *testing.T, l inbox.Report, want uint64) {
	t.Helper()
	if want == 0 {
		want = l.Turn
	}
	if l.RequestTurn() != want || l.Request != nil && *l.Request == l.Turn {
		t.Errorf("turn %d: request %v, want %d, written only when it is not the report's own turn", l.Turn, l.Request, want)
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
	t.Run("a report that is not valid", func(t *testing.T) {
		s := newSession(t)
		s.f.set(t, func(r *store.Record) { r.Report = "{" })
		if l := s.hook(byTask); l.Open != nil {
			t.Errorf("open = %+v, want none", l.Open)
		}
	})
	t.Run("a harness that does not say who started the turn", func(t *testing.T) {
		s := newSession(t)
		s.end(asked)
		s.f.had = s.f.record(t).Reports
		s.f.run(t, "codex", read(t, "testdata/codex-prompt.json"))
		if l := s.f.written(t); l.Open != nil {
			t.Errorf("open = %+v, want none", l.Open)
		}
	})
}

// A press the operator made, on whichever surface, is their word on the
// request: the agent's record keeps it, and the writer reads it at the turn's end.
func TestThePressesTheRecordKeeps(t *testing.T) {
	// repeatAfter ends a task's turn on message, with press made in the
	// record as that turn ends, after a first turn that asked.
	repeatAfter := func(t *testing.T, message string, press func(first inbox.Report, r *store.Record)) (inbox.Report, inbox.Report) {
		t.Helper()
		s := newSession(t)
		first := s.end(asked)
		s.hook(byTask)
		s.f.set(t, func(r *store.Record) { press(first, r) })
		return first, s.end(message)
	}
	refused := func(later int64) func(inbox.Report, *store.Record) {
		return func(first inbox.Report, r *store.Record) {
			r.Refused = inbox.ItemID(agent.String(), inbox.WriterTurn(uint64(int64(first.Turn)+later)), "turn")
		}
	}
	dismissed := func(earlier uint64) func(inbox.Report, *store.Record) {
		return func(first inbox.Report, r *store.Record) {
			asks, _ := closingAsks(asked)
			r.Dismissed = inbox.RequestID(agent.String(), first.Turn-earlier) + ":" + inbox.AsksDigest(asks)
		}
	}

	t.Run("a press refused on the request's card makes the repeat a new request", func(t *testing.T) {
		first, l := repeatAfter(t, asked, refused(0))
		wantRequest(t, l, 0)
		if l.Turn == first.Turn {
			t.Fatal("no new turn")
		}
	})
	t.Run("so does one refused on a later card of the request", func(t *testing.T) {
		_, l := repeatAfter(t, asked, refused(1))
		wantRequest(t, l, 0)
	})
	t.Run("one refused on a card before the request changes nothing", func(t *testing.T) {
		first, l := repeatAfter(t, asked, refused(-1))
		wantRequest(t, l, first.Turn)
	})
	t.Run("identical asks keep a dismissed request, which keeps them hidden", func(t *testing.T) {
		first, l := repeatAfter(t, asked, dismissed(0))
		wantRequest(t, l, first.Turn)
	})
	t.Run("asks other than the dismissed ones start a new request", func(t *testing.T) {
		_, l := repeatAfter(t, reworded, dismissed(0))
		wantRequest(t, l, 0)
	})
	t.Run("a dismissal of an earlier request changes nothing", func(t *testing.T) {
		first, l := repeatAfter(t, reworded, dismissed(1))
		wantRequest(t, l, first.Turn)
	})
}
