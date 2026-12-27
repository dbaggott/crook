package process

import (
	"os"
	"os/exec"
	"slices"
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
