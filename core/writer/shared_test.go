package writer

import (
	"encoding/json"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

// codexStart is what Codex's session-start hook printed: the notice, to the
// operator, and the instruction, to the agent.
func codexStart(t *testing.T, out string) (notice, told string) {
	t.Helper()
	var o struct {
		Message  string `json:"systemMessage"`
		Specific struct {
			Event   string `json:"hookEventName"`
			Context string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(out), &o); err != nil {
		t.Fatalf("printed %q: %v", out, err)
	}
	return o.Message, o.Specific.Context
}

func TestANewSessionInCodexsDaemonTellsTheOperator(t *testing.T) {
	d := drivers(t)[1]
	for _, untold := range []bool{false, true} {
		f := newHC(at(5, false))
		f.detached, f.untold = true, untold
		// Herdr would never know a terminal for it, and it does not wait for one.
		f.late, f.settle = 1<<30, time.Hour
		notice, told := codexStart(t, f.run(t, "codex", d.session("startup")))
		if !strings.Contains(notice, "`codex --no-daemon`") {
			t.Errorf("notice %q, want the fix", notice)
		}
		if want := map[bool]string{false: instruction, true: ""}[untold]; told != want {
			t.Errorf("untold %t: told %q", untold, told)
		}
		f.wantNothing(t)
		if f.lists != 1 {
			t.Errorf("listed Herdr's terminals %d times, want once", f.lists)
		}
	}
}

func TestOnlyANewSessionInASharedProcessIsNoticed(t *testing.T) {
	d := drivers(t)[1]
	for _, c := range []struct {
		name string
		set  func(f *fakeHC)
		// labelled is whether the agent's terminal gets its label.
		labelled bool
	}{
		{name: "--no-daemon in Herdr", set: func(*fakeHC) {}, labelled: true},
		{name: "--no-daemon outside Herdr", set: func(f *fakeHC) { f.foreground = `{"pid":1}` }},
		{name: "hc fails", set: func(f *fakeHC) { f.detached, f.fail = true, "ls" }},
		{name: "no terminal on this machine", set: func(f *fakeHC) { f.detached, f.addresses = true, []string{"m/t3"} }},
	} {
		f := newHC(at(5, false))
		c.set(f)
		if out := f.run(t, "codex", d.session("startup")); !sameOutput(out, d.told) {
			t.Errorf("%s: printed %q", c.name, out)
		}
		if c.labelled {
			f.written(t)
		} else {
			f.wantNothing(t)
		}
	}
	for _, source := range []string{"clear", "resume", "compact", "fork"} {
		f := newHC(at(5, false))
		f.detached, f.late, f.settle = true, 1<<30, time.Hour
		if out := f.run(t, "codex", d.session(source)); !sameOutput(out, d.told) {
			t.Errorf("%s: printed %q", source, out)
		}
		f.wantNothing(t)
	}
	// The instruction goes out without the notice when Herdr does not answer.
	f := newHC(at(5, false))
	f.detached, f.hang = true, "ls"
	defer func(within time.Duration) { herdrAnswersWithin = within }(herdrAnswersWithin)
	herdrAnswersWithin = 10 * time.Millisecond
	if out := f.run(t, "codex", d.session("startup")); !sameOutput(out, d.told) {
		t.Errorf("Herdr hangs: printed %q", out)
	}
	f = newHC(at(5, false))
	f.detached = true
	if out := f.run(t, "codex", d.dispatched(t, d.session("startup"))); out != "" {
		t.Errorf("a subagent's start printed %q", out)
	}
	eachHarness(t, func(t *testing.T, d driver) {
		if d.name == "codex" {
			t.Skip("its hooks can run in a shared process")
		}
		f := newHC(at(5, false))
		f.detached = true
		if out := f.run(t, d.name, d.session("startup")); !sameOutput(out, d.told) {
			t.Errorf("printed %q", out)
		}
	})
}

// A notice its output dropped would leave the operator where they were.
func TestAHarnessThatSharesAProcessShowsTheNotice(t *testing.T) {
	for _, h := range Harnesses {
		if h.sharedFix == "" {
			continue
		}
		var out strings.Builder
		if err := h.output(&out, sessionOutput{notice: "the notice"}); err != nil || !strings.Contains(out.String(), "the notice") {
			t.Errorf("%s printed %q, %v", h.Name, out.String(), err)
		}
	}
}

func TestDetached(t *testing.T) {
	// In a group of its own, it is in no terminal's foreground.
	cmd := exec.Command("sleep", "60")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	if !Detached(pid) {
		t.Errorf("%d is not detached", pid)
	}
	cmd.Process.Kill()
	cmd.Wait()
	for _, pid := range []int{pid, 0, -1} {
		if Detached(pid) {
			t.Errorf("%d is detached, want can't be told", pid)
		}
	}
}
