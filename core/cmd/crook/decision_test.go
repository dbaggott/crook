package main

import (
	"encoding/json"
	"strings"
	"testing"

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
