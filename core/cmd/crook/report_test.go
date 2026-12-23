package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dbaggott/crook/core/herdr"
	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/integration"
	"github.com/dbaggott/crook/core/store"
)

// crook runs the command as a new process of its own would, on the records in
// dir, with no `hc` on the machine.
func crook(t *testing.T, dir, stdin string, args ...string) (int, string, string) {
	t.Helper()
	return crookWith(t, t.TempDir(), dir, stdin, args...)
}

// crookWith is crook with bin as the PATH.
func crookWith(t *testing.T, bin, dir, stdin string, args ...string) (int, string, string) {
	t.Helper()
	t.Setenv("PATH", bin)
	var out, errOut strings.Builder
	in := newInbox(store.Open(dir), []integration.Integration{integration.NewHerdr(herdr.ExecRunner{})}, mergeGH(mergeHead))
	return run(t.Context(), in, args, strings.NewReader(stdin), &out, &errOut), out.String(), errOut.String()
}

func listed(t *testing.T, dir string) inbox.ItemList {
	t.Helper()
	code, out, errOut := crook(t, dir, "", "ls", "--json")
	var l inbox.ItemList
	if err := json.Unmarshal([]byte(out), &l); err != nil || code != 0 {
		t.Fatalf("exit %d, out %s, stderr %s", code, out, errOut)
	}
	if len(l.Unreadable) != 0 || errOut != "" {
		t.Errorf("unreadable %+v, stderr %s, want none where Herdr is not installed", l.Unreadable, errOut)
	}
	return l
}

// Any running process has a card for what it reports, with no Herdr at all,
// until it ends.
func TestReportWithoutHerdr(t *testing.T) {
	dir := t.TempDir()
	cmd := exec.Command("sleep", "60")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	pid := strconv.Itoa(cmd.Process.Pid)

	if code, out, errOut := crook(t, dir, mergeReport, "report", pid); code != 0 || out != "" || errOut != "" {
		t.Fatalf("report: exit %d, out %s, stderr %s", code, out, errOut)
	}
	l := listed(t, dir)
	if len(l.Items) != 1 {
		t.Fatalf("items = %+v, want one", l.Items)
	}
	it := l.Items[0]
	var buttons []string
	for _, a := range append(it.Actions, it.Asks[0].Actions...) {
		buttons = append(buttons, a.ID)
	}
	if !slices.Equal(buttons, []string{"dismiss", "open", "merge"}) || !strings.HasPrefix(it.Agent.Name, pid+"-") {
		t.Errorf("agent %s with the buttons %q, want Dismiss, Open and Merge", it.Agent.Name, buttons)
	}

	if code, _, errOut := crook(t, dir, `{"version":8}`, "report", pid); code != 1 || !strings.Contains(errOut, "missing") {
		t.Errorf("a report that is not valid: exit %d, stderr %s, want 1 and why", code, errOut)
	}
	if l := listed(t, dir); len(l.Items) != 1 || !strings.Contains(l.Items[0].Asks[0].Text, "Its report is not valid") {
		t.Errorf("items = %+v, want the card that says why", l.Items)
	}
	if code, out, errOut := crook(t, dir, "", "report", "--last", pid); code != 0 || out != "{\"report\":\"{\\\"version\\\":8}\"}\n" {
		t.Errorf("the last report: exit %d, out %s, stderr %s", code, out, errOut)
	}

	cmd.Process.Kill()
	cmd.Wait()
	for deadline := time.Now().Add(5 * time.Second); len(listed(t, dir).Items) != 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the card outlives its process")
		}
	}
	if code, _, errOut := crook(t, dir, mergeReport, "report", pid); code != 1 || !strings.Contains(errOut, "no process") {
		t.Errorf("a report of an ended process: exit %d, stderr %s", code, errOut)
	}
}

// A report keeps its record while an `hc` that never answers, and leaves a
// child holding its output, is on the machine.
func TestReportWhileHerdrHangs(t *testing.T) {
	dir, bin := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "hc"), []byte("#!/bin/sh\n/bin/sleep 20\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	pid := strconv.Itoa(os.Getpid())
	began := time.Now()
	code, _, errOut := crookWith(t, bin, dir, mergeReport, "report", pid)
	if took := time.Since(began); code != 0 || errOut != "" || took > 10*time.Second {
		t.Errorf("exit %d after %s, stderr %s", code, took, errOut)
	}
	if code, out, _ := crook(t, dir, "", "report", "--last", pid); code != 0 || !strings.Contains(out, "merge") {
		t.Errorf("the last report: exit %d, %s", code, out)
	}
}
