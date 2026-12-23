package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/dbaggott/crook/core/decisions"
	"github.com/dbaggott/crook/core/store"
)

func TestAskWaitAndAnswer(t *testing.T) {
	hc := &stubHC{}
	code, out, errOut := runCmd(t, hc, "ask", "Which?", "--about", "the cache", "--option", "A", "--option", "B", "--recommend", "A", "--go-ahead")
	if code != 0 {
		t.Fatalf("ask: exit %d, %s", code, errOut)
	}
	id := strings.TrimSpace(out)
	look := func(want int, args ...string) store.Decision {
		t.Helper()
		code, out, errOut := runCmd(t, hc, append([]string{"wait", id}, args...)...)
		var d store.Decision
		if err := json.Unmarshal([]byte(out), &d); code != want || err != nil {
			t.Fatalf("wait: exit %d, want %d, %s%s (%v)", code, want, out, errOut, err)
		}
		return d
	}
	if d := look(exitOpen, "--timeout", "0"); d.State != store.Unsettled || d.Question != "Which?" || !d.GoingAhead {
		t.Errorf("open: %+v", d)
	}
	if code, out, _ := runCmd(t, hc, "act", "0-"+id+":0:decision", "reply", "--choose", "decision=B"); code != 0 || !strings.Contains(out, `"ok"`) {
		t.Fatalf("act: exit %d, %s", code, out)
	}
	if d := look(0); d.State != store.Answered || d.Answer != "B" || d.SettledBy != store.ByOperator {
		t.Errorf("settled: %+v", d)
	}
	if code, _, errOut := runCmd(t, hc, "withdraw", id); code != 1 || !strings.Contains(errOut, "settled already") {
		t.Errorf("withdraw: exit %d, %s", code, errOut)
	}
	if code, _, _ := runCmd(t, hc, "wait", "12"); code != 1 {
		t.Errorf("waiting on no decision: exit %d", code)
	}
}

func TestLookingBackAtADecision(t *testing.T) {
	hc := &stubHC{}
	if _, out, _ := runCmd(t, hc, "decisions"); !strings.Contains(out, "No decision has reached you") {
		t.Errorf("with none: %s", out)
	}
	for _, question := range []string{"Which cache?", "Which name?"} {
		if code, _, errOut := runCmd(t, hc, "ask", question, "--about", "https://example.com/1"); code != 0 {
			t.Fatal(errOut)
		}
	}
	look := func(args ...string) []decisions.Decision {
		t.Helper()
		code, out, errOut := runCmd(t, hc, append([]string{"decisions", "--json"}, args...)...)
		var ds []decisions.Decision
		if err := json.Unmarshal([]byte(out), &ds); code != 0 || err != nil {
			t.Fatalf("exit %d, %s%s (%v)", code, out, errOut, err)
		}
		return ds
	}
	if ds := look(); len(ds) != 2 || ds[0].Asks[0].Text != "Which name?" {
		t.Errorf("all = %+v", ds)
	}
	if ds := look("--last", "1"); len(ds) != 1 {
		t.Errorf("the last = %+v", ds)
	}
	found := look("CACHE")
	if len(found) != 1 {
		t.Fatalf("by a word = %+v", found)
	}
	if code, out, _ := runCmd(t, hc, "decisions", found[0].ID); code != 0 || !strings.Contains(out, "Which cache?") || !strings.Contains(out, "not stated") {
		t.Errorf("one: exit %d, %s", code, out)
	}
	if ds := look("nothing-has-this"); ds == nil || len(ds) != 0 {
		t.Errorf("none = %+v", ds)
	}
}
