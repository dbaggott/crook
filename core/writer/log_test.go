package writer

import (
	"strings"
	"testing"

	"github.com/dbaggott/crook/core/store"
)

const (
	asking     = "Two ways to do it.\n\n**Your move:** which one?\n- A (recommended)\n- B"
	answeredIn = `{"hook_event_name":"PostToolUse","session_id":"s1","tool_name":"AskUserQuestion","tool_use_id":"toolu_01","tool_input":{"questions":[{"question":"Which?"}]},"tool_response":{"answers":{"Which?":"B"}}}`
	permission = `{"hook_event_name":"PermissionRequest","session_id":"s1","agent_id":"sub","tool_name":"Bash","tool_input":{"command":"rm x"}}`
	unreported = `{"hook_event_name":"Stop","stop_hook_active":true,"session_id":"s1","last_assistant_message":"Shall I go on?\n\n**Your move:**"}`
)

// logged runs each input as a hook of Claude Code's, on a running turn, and
// returns what the log of decisions got.
func logged(t *testing.T, inputs ...string) []store.Event {
	t.Helper()
	f := newHC(t, at(7, false))
	for _, input := range inputs {
		f.run(t, "claude", input)
	}
	events, damaged, err := f.store.Events()
	if err != nil || damaged != 0 {
		t.Fatalf("%d damaged, %v", damaged, err)
	}
	return events
}

// wantKinds checks the events' kinds, and that all are of one decision.
func wantKinds(t *testing.T, events []store.Event, kinds ...store.EventKind) {
	t.Helper()
	if len(events) != len(kinds) {
		t.Fatalf("events = %s, want %v", asJSON(t, events), kinds)
	}
	for i, e := range events {
		if e.Kind != kinds[i] || e.Decision != events[0].Decision {
			t.Errorf("event %d = %s, want %s of %s", i, asJSON(t, e), kinds[i], events[0].Decision)
		}
	}
}

func stop(t *testing.T, message string) string {
	return asJSON(t, map[string]string{"hook_event_name": "Stop", "session_id": "s1", "last_assistant_message": message})
}

func typed(t *testing.T, message string) string {
	return asJSON(t, map[string]string{"hook_event_name": "UserPromptSubmit", "session_id": "s1", "prompt": message})
}

func TestATurnsQuestionAndTheNextMessageAreLogged(t *testing.T) {
	events := logged(t, stop(t, asking), typed(t, "B, please"))
	wantKinds(t, events, store.EventAsked, store.EventSaid)
	a := events[0]
	if a.From != store.FromTurn || a.Message != asking || len(a.Asks) != 1 || a.Asks[0].Text != "which one?" || a.Asks[0].Recommended != "A (recommended)" || a.Asker.Harness != "claude-code" {
		t.Errorf("asked = %s", asJSON(t, a))
	}
	if events[1].Said != "B, please" {
		t.Errorf("said = %q", events[1].Said)
	}
}

func TestAnAgentsOwnTurnIsNoAnswer(t *testing.T) {
	task := typed(t, taskNotification+"done")
	t.Run("asked again", func(t *testing.T) {
		wantKinds(t, logged(t, stop(t, asking), task, stop(t, asking), task), store.EventAsked)
	})
	t.Run("asked no more", func(t *testing.T) {
		done := stop(t, "**Done:** nothing is running; this session can be closed.")
		wantKinds(t, logged(t, stop(t, asking), task, done), store.EventAsked, store.EventLeft)
	})
}

func TestATurnThatOwesNothingIsNotLogged(t *testing.T) {
	wantKinds(t, logged(t, stop(t, "**Done:** nothing is running; this session can be closed."), typed(t, "thanks")))
}

func TestATurnThatDoesNotSayWhatItNeedsIsLogged(t *testing.T) {
	events := logged(t, unreported, typed(t, "yes"))
	wantKinds(t, events, store.EventAsked, store.EventSaid)
	if events[0].From != store.FromStop || !strings.HasPrefix(events[0].Message, "Shall I go on?") {
		t.Errorf("asked = %s", asJSON(t, events[0]))
	}
}

func TestATurnThatGoesOnToAskIsAnotherDecision(t *testing.T) {
	events := logged(t, unreported, stop(t, asking))
	if len(events) != 3 || events[1].Kind != store.EventLeft || events[2].Kind != store.EventAsked || events[2].Asks[0].Text != "which one?" {
		t.Errorf("events = %s", asJSON(t, events))
	}
}

func TestATasksEndIsNoMessageOfTheOperators(t *testing.T) {
	wantKinds(t, logged(t, unreported, typed(t, taskNotification+"done")), store.EventAsked, store.EventLeft)
}

func TestAPromptsAnswersAreLogged(t *testing.T) {
	events := logged(t, prompted, answeredIn)
	wantKinds(t, events, store.EventAsked, store.EventAnswered)
	if got := events[1].Answers; len(got) != 1 || got[0] != (store.LoggedAnswer{Ask: "Which?", Text: "B"}) {
		t.Errorf("answers = %+v", got)
	}
}

func TestAPermissionIsLoggedAlsoASubagents(t *testing.T) {
	events := logged(t, permission)
	wantKinds(t, events, store.EventAsked)
	if events[0].From != store.FromPermission || events[0].Asks[0].Text != "Bash: rm x" {
		t.Errorf("asked = %s", asJSON(t, events[0]))
	}
}

// Its own hooks tell of the question prompt.
func TestAQuestionPromptIsNoPermission(t *testing.T) {
	wantKinds(t, logged(t, `{"hook_event_name":"PermissionRequest","session_id":"s1","tool_name":"AskUserQuestion","tool_input":{}}`))
}
