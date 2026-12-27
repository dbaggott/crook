package process

import (
	"io"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

func start(t *testing.T, script string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command("sh", "-c", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); cmd.Wait() })
	return cmd
}

func TestWithin(t *testing.T) {
	if got := Within(os.Getpid()); len(got) < 2 || got[0] != os.Getpid() || got[1] != os.Getppid() {
		t.Errorf("Within = %v, want this process %d and then its parent %d", got, os.Getpid(), os.Getppid())
	}
}

func TestChildren(t *testing.T) {
	cmd := start(t, "sleep 60 & sleep 60")
	children := func() []int { return Children(cmd.Process.Pid) }
	for deadline := time.Now().Add(5 * time.Second); len(children()) != 2; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("Children = %v, want the two it started", children())
		}
	}
	if !slices.Contains(Children(os.Getpid()), cmd.Process.Pid) || Children(0) != nil {
		t.Error("this process's children lack the one it started, or 0 has some")
	}
}

func TestProcess(t *testing.T) {
	var s System
	self, ok := s.Of(os.Getpid())
	if again, _ := s.Of(os.Getpid()); !ok || self.Start == Unknown || again != self || !s.Runs(self) {
		t.Fatalf("this process is %v, then %v", self, again)
	}
	if s.Runs(Process{self.Pid, self.Start + "1"}) {
		t.Error("another process that had this pid runs")
	}

	cmd := start(t, "sleep 60")
	p, ok := s.Of(cmd.Process.Pid)
	if !ok || !s.Runs(p) {
		t.Fatalf("a running process is %v, %v", p, ok)
	}
	if err := syscall.Kill(-p.Pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	// Before its parent has asked for its result.
	for deadline := time.Now().Add(5 * time.Second); s.Runs(p); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("a killed process still runs")
		}
	}
	cmd.Wait()
	if _, ok := s.Of(p.Pid); ok || s.Runs(p) {
		t.Error("an ended process runs")
	}
	if _, ok := s.Of(0); ok {
		t.Error("there is a process 0")
	}
}

// An agent at the end of a pipeline outlives the program that leads its
// process group, by whose pid it is known.
func TestLeaderEnded(t *testing.T) {
	var s System
	cmd := start(t, "sleep 60 & sleep 0.3")
	led, ok := s.Of(cmd.Process.Pid)
	if !ok || led.Start == Unknown {
		t.Fatalf("the leader is %v, %v", led, ok)
	}
	cmd.Wait()
	if p, ok := s.Of(led.Pid); !ok || p.Start != Unknown || !s.Runs(p) || !s.Runs(led) {
		t.Errorf("once its leader ended the group is %v, %v, and runs as it was named: %v", p, ok, s.Runs(led))
	}
}

func TestArgs(t *testing.T) {
	cmd := exec.Command("sh", "-c", "sleep 60; :", "x", "", "a b")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	want := cmd.Args
	// Until it runs, it is still a copy of this process.
	for deadline := time.Now().Add(5 * time.Second); !slices.Equal(Args(cmd.Process.Pid), want); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%q, want %q", Args(cmd.Process.Pid), want)
		}
	}
	for _, pid := range []int{0, -1, 1 << 30} {
		if got := Args(pid); got != nil {
			t.Errorf("%d: %q", pid, got)
		}
	}
}

// What a process group started counts by when it started, also behind a script
// that leads the group, and in the group once what started it has ended.
func TestStartedSince(t *testing.T) {
	var s System
	since := func(pid int, at time.Time) bool {
		t.Helper()
		started, err := s.StartedSince(pid, at)
		if err != nil {
			t.Fatal(err)
		}
		return started
	}
	for name, script := range map[string]string{
		"in a group of its own":    "sh -c 'set -m; sleep 60 & wait'; :",
		"left behind in the group": "(sleep 60 &); exec sleep 60",
	} {
		t.Run(name, func(t *testing.T) {
			before := time.Now().Add(-time.Second)
			pid := start(t, script).Process.Pid
			for deadline := time.Now().Add(5 * time.Second); !since(pid, before); time.Sleep(10 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("what it started is not seen")
				}
			}
			if since(pid, time.Now().Add(time.Second)) {
				t.Error("what it started counts as started later")
			}
		})
	}
	alone := start(t, "exec sleep 60").Process.Pid
	if since(alone, time.Now().Add(-time.Minute)) {
		t.Error("a process that started none counts itself")
	}
}

func TestGivesCommand(t *testing.T) {
	for arg, want := range map[string]bool{"-c": true, "-ic": true, "-i": false, "-l": false, "--rcfile": false, "/etc/rc": false} {
		if givesCommand(arg) != want {
			t.Errorf("%s gives a command: %v, want %v", arg, !want, want)
		}
	}
}

// A process in no terminal has no shell to leave.
func TestOverShell(t *testing.T) {
	var s System
	if cmd := start(t, "sleep 60"); s.OverShell(cmd.Process.Pid) || s.OverShell(0) || s.OverShell(1<<30) {
		t.Error("one in no terminal, or that does not run, is over a shell")
	}
}

// A shell that stays when what it started ends is told from one that does not,
// each in a terminal of its own.
func TestOverShellInATerminal(t *testing.T) {
	var s System
	for _, c := range []struct {
		name  string
		shell []string
		// typed is given to the shell, and ends in sleep 60 running.
		typed string
		want  bool
	}{
		{"typed at a prompt", []string{"bash", "--norc", "-i"}, "sleep 60\n", true},
		{"suspended", []string{"bash", "--norc", "-i"}, "sleep 60 &\nsleep 0.2; kill -STOP $!\n", false},
		{"in place of the shell", []string{"bash", "--norc", "-i"}, "exec sleep 60\n", false},
		{"by a shell run for it", []string{"bash", "--norc", "-ic", "sleep 60; true"}, "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			terminal := inTerminalOf(t, c.shell, c.typed)
			var pid int
			for deadline := time.Now().Add(10 * time.Second); pid == 0; time.Sleep(20 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("sleep does not run")
				}
				pid = running(terminal, []string{"sleep", "60"})
			}
			// A shell puts what it starts in the foreground just after it runs.
			got := s.OverShell(pid)
			for deadline := time.Now().Add(time.Second); got != c.want && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
				got = s.OverShell(pid)
			}
			if got != c.want {
				t.Errorf("OverShell = %v, want %v", got, c.want)
			}
		})
	}
}

// inTerminalOf runs shell in a new terminal, which script makes, types typed
// there, and returns script's pid.
func inTerminalOf(t *testing.T, shell []string, typed string) int {
	t.Helper()
	args := append([]string{"-q", "/dev/null"}, shell...)
	if runtime.GOOS == "linux" {
		quoted := make([]string, len(shell))
		for i, arg := range shell {
			quoted[i] = "'" + arg + "'"
		}
		args = []string{"-q", "-c", "exec " + strings.Join(quoted, " "), "/dev/null"}
	}
	cmd := exec.Command("script", args...)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, pid := range under(cmd.Process.Pid) {
			syscall.Kill(pid, syscall.SIGKILL)
		}
		in.Close()
		cmd.Process.Kill()
		cmd.Wait()
	})
	if _, err := io.WriteString(in, typed); err != nil {
		t.Fatal(err)
	}
	return cmd.Process.Pid
}

// under are the processes that the one with pid started, and those they did.
func under(pid int) []int {
	var out []int
	for _, child := range Children(pid) {
		out = append(append(out, child), under(child)...)
	}
	return out
}

// running is the process under pid that was started with args, or 0.
func running(pid int, args []string) int {
	for _, p := range under(pid) {
		if slices.Equal(Args(p), args) {
			return p
		}
	}
	return 0
}
