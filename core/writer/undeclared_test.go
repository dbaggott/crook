package writer

import (
	"strings"
	"testing"

	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/store"
)

// goneOn is a turn's end with input after a hook had the turn go on.
func goneOn(t *testing.T, input string) string {
	return with(t, input, map[string]any{"stop_hook_active": true})
}

func TestAnAgentThatDeclaresNothingIsAskedOnce(t *testing.T) {
	for i, key := range map[int]string{0: "additionalContext", 1: "reason"} {
		d := drivers(t)[i]
		t.Run(d.name, func(t *testing.T) {
			f := newPlain(t)
			f.run(t, d.name, d.start)
			out := f.run(t, d.name, d.end(t, "Shall I delete them?"))
			if !strings.Contains(out, key) || !strings.Contains(out, "no closing line") {
				t.Fatalf("printed %q, want what asks the agent", out)
			}
			// The turn goes on, so nobody is told yet.
			f.wantNoCard(t)
			if out := f.run(t, d.name, goneOn(t, d.end(t, "Sure."))); out != "" {
				t.Errorf("asked again: %q", out)
			}
			c := f.wantCard(t, inbox.KindStopped, "Shall I delete them?\n\nSure.")
			if in := strings.Contains(c.Asks[0].Text, "in the agent's terminal"); in == offersReply(c) {
				t.Errorf("the card %+v must have Reply or say where to answer", c)
			}
			f.run(t, d.name, d.start)
			if r := f.record(t); r.Final != "" {
				t.Errorf("kept %q for the next turn", r.Final)
			}
		})
	}
}

func TestAnAgentThatSaysItIsDoneWhenAskedAlertsNoOne(t *testing.T) {
	d := drivers(t)[0]
	f := newPlain(t)
	f.run(t, d.name, d.start)
	f.run(t, d.name, d.end(t, "I tidied up."))
	f.run(t, d.name, goneOn(t, d.end(t, "**Done:** the build runs.")))
	f.wantNoCard(t)
	if r := f.record(t); r.Final != "" || r.Turn != store.Stopped {
		t.Errorf("kept %+v", r)
	}
}

// A script reads what its agent prints, so it gets no more turns.
func TestAScriptsAgentIsNotAsked(t *testing.T) {
	d := drivers(t)[0]
	for name, f := range map[string]*fakeHC{"plain": newPlain(t), "in Herdr": newHC(t, "")} {
		f.env = map[string]string{"CLAUDE_CODE_ENTRYPOINT": "sdk-cli"}
		f.run(t, d.name, d.start)
		if out := f.run(t, d.name, d.end(t, "Hi.")); out != "" {
			t.Errorf("%s: printed %q", name, out)
		}
		f.wantNoCard(t)
	}
}

// Herdr can say that the agent stopped before it goes on.
func TestAnAskedAgentInHerdrHasNoCardMeanwhile(t *testing.T) {
	d := drivers(t)[0]
	f := newHC(t, at(7, false))
	f.run(t, d.name, d.end(t, "Shall I?"))
	if !f.record(t).Asked {
		t.Fatal("it is not kept that the agent was asked")
	}
	f.run(t, d.name, `{"hook_event_name":"Interrupt","session_id":"s1"}`)
	if f.record(t).Asked {
		t.Error("an interrupted agent still counts as asked")
	}
	f.run(t, d.name, d.end(t, "Shall I?"))
	f.run(t, d.name, goneOn(t, d.end(t, "**Done:** it runs.")))
	if f.record(t).Asked {
		t.Error("an agent that said it still counts as asked")
	}
}
