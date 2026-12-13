package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/herdr"
	"github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/inbox"
)

// stubHC is one idle agent, t1 at turn 4, carrying an unreadable label.
type stubHC struct{ calls [][]string }

func (s *stubHC) Run(_ context.Context, args ...string) ([]byte, error) {
	s.calls = append(s.calls, args)
	switch args[0] {
	case "ls":
		return []byte(`{"terminals":[{"address":"t1"}]}`), nil
	case "get":
		return []byte(`{"address":"t1","turn":4,"labels":{"inbox.ask":"{oops"},"status":{"app":"codex","state":"idle"}}`), nil
	case "label", "send":
		return []byte(`{}`), nil
	}
	return nil, fmt.Errorf("unexpected %q", args)
}

var clock = func() time.Time { return time.UnixMilli(1_800_000_000_000) }

func runCmd(t *testing.T, hc *stubHC, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut strings.Builder
	code := run(t.Context(), inbox.New(herdr.Client{Runner: hc}), args, clock, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestLsExitsZeroOnBadLabel(t *testing.T) {
	code, out, errOut := runCmd(t, &stubHC{}, "ls", "--json")
	if code != 0 {
		t.Fatalf("exit %d, stderr %s", code, errOut)
	}
	var l inbox.ItemList
	if err := json.Unmarshal([]byte(out), &l); err != nil || len(l.Items) != 1 || l.Items[0].ID != "t1:4:g" {
		t.Errorf("ls --json = %s (%v)", out, err)
	}
}

func TestActFlags(t *testing.T) {
	hc := &stubHC{}
	code, out, errOut := runCmd(t, hc, "act", "t1:4:g", "snooze", "--for", "15m")
	if code != 0 || !strings.Contains(out, `"result":"ok"`) {
		t.Fatalf("exit %d, out %s, stderr %s", code, out, errOut)
	}
	last := hc.calls[len(hc.calls)-1]
	want := fmt.Sprintf("inbox.snoozed.g=4:%d", clock().Add(15*time.Minute).UnixMilli())
	if last[len(last)-1] != want {
		t.Errorf("label argv %q, want %s", last, want)
	}

	hc = &stubHC{}
	runCmd(t, hc, "act", "--text", "hello there", "t1:4:g", "reply")
	last = hc.calls[len(hc.calls)-1]
	if last[0] != "send" || last[len(last)-1] != "hello there" {
		t.Errorf("reply argv %q", last)
	}

	hc = &stubHC{}
	runCmd(t, hc, "act", "t1:4:g", "snooze-agent")
	last = hc.calls[len(hc.calls)-1]
	if want := fmt.Sprintf("inbox.snoozed=4:%d", clock().Add(time.Hour).UnixMilli()); last[len(last)-1] != want {
		t.Errorf("default snooze argv %q, want %s", last, want)
	}
}

func TestActStalePrintsStale(t *testing.T) {
	hc := &stubHC{}
	code, out, _ := runCmd(t, hc, "act", "t1:3:g", "dismiss")
	if code != 0 || !strings.Contains(out, `"result":"stale"`) {
		t.Errorf("exit %d, out %s", code, out)
	}
	for _, c := range hc.calls {
		if c[0] == "label" || c[0] == "send" {
			t.Errorf("stale act wrote %q", c)
		}
	}
}

func TestUsage(t *testing.T) {
	for _, args := range [][]string{{}, {"nope"}, {"act", "t1:4:g"}, {"act", "t1:4:g", "reply", "extra"}, {"ls", "x"}, {"act", "a", "b", "--for", "soon"}} {
		if code, _, _ := runCmd(t, &stubHC{}, args...); code != 2 {
			t.Errorf("%q: exit %d, want 2", args, code)
		}
	}
}
