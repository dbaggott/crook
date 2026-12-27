package integration

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dbaggott/crook/core/process"
)

func TestPaneOf(t *testing.T) {
	for _, c := range []struct{ tmux, pane, want string }{
		{"/tmp/tmux-501/default,12,0", "%3", "/tmp/tmux-501/default,%3"},
		{"/tmp/a,b/s,12,0", "%3", "/tmp/a,b/s,%3"},
		{"", "%3", ""},
		{"/tmp/s,12,0", "", ""},
		{"/tmp/s,12,0", "3; kill-server", ""},
	} {
		if got := PaneOf(func(k string) string { return map[string]string{"TMUX": c.tmux, "TMUX_PANE": c.pane}[k] }); got != c.want {
			t.Errorf("PaneOf(%q, %q) = %q, want %q", c.tmux, c.pane, got, c.want)
		}
	}
}

// server is a tmux server of the test's own.
type server struct {
	t      *testing.T
	socket string
}

func newServer(t *testing.T) server {
	t.Helper()
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed")
	}
	// A socket's path may be no longer than about 100 characters.
	dir, err := os.MkdirTemp("/tmp", "crook-tmux")
	if err != nil {
		t.Fatal(err)
	}
	s := server{t, filepath.Join(dir, "s")}
	t.Cleanup(func() {
		_ = exec.Command("tmux", "-S", s.socket, "kill-server").Run()
		_ = os.RemoveAll(dir)
	})
	s.tmux("-f", "/dev/null", "new-session", "-d", "-x", "80", "-y", "20", "sh")
	return s
}

func (s server) tmux(args ...string) string {
	s.t.Helper()
	out, err := exec.Command("tmux", append([]string{"-S", s.socket}, args...)...).CombinedOutput()
	if err != nil {
		s.t.Fatalf("tmux %q: %v: %s", args, err, out)
	}
	return strings.TrimRight(string(out), "\n")
}

// until waits for the screen of the first pane to have text.
func (s server) until(text string) string {
	s.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		screen := s.tmux("capture-pane", "-p", "-t", "%0")
		if strings.Contains(screen, text) {
			return screen
		}
		if time.Now().After(deadline) {
			s.t.Fatalf("no %q on the screen:\n%s", text, screen)
		}
	}
}

// agent starts cat in the first pane's shell, as an agent that shows what it is
// sent, and returns it as crook knows it.
func (s server) agent(in Tmux) Agent {
	s.t.Helper()
	s.tmux("send-keys", "-t", "%0", "cat -v", "Enter")
	shell, err := strconv.Atoi(s.tmux("display-message", "-p", "-t", "%0", "#{pane_pid}"))
	if err != nil {
		s.t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if pid, ok := process.Foreground(shell); ok && pid != shell {
			if a, ok := in.At(s.t.Context(), s.socket+",%0", pid); ok {
				return a
			}
		}
	}
	s.t.Fatal("no agent in the pane")
	return Agent{}
}

func TestTmuxSendsWhateverModeThePaneIsIn(t *testing.T) {
	for _, mode := range [][]string{nil, {"copy-mode", "-t", "%0"}, {"choose-tree", "-t", "%0"}} {
		s, in := newServer(t), NewTmux()
		a := s.agent(in)
		if mode != nil {
			s.tmux(mode...)
		}
		if err := in.Send(t.Context(), a, "first\x1b[201~\n-second; $x"); err != nil {
			t.Fatalf("in %q: %v", mode, err)
		}
		// The last line is there as typed, and once Enter was pressed, as cat
		// says it.
		if screen := s.until("\n-second; $x"); !strings.Contains(screen, "first[201~") || strings.Contains(screen, "^[") {
			t.Errorf("in %q an escape was sent:\n%s", mode, screen)
		}
		if left := s.tmux("list-buffers"); left != "" {
			t.Errorf("in %q a buffer stayed: %s", mode, left)
		}
	}
}

func TestTmuxTypesNothingOnceTheAgentLeft(t *testing.T) {
	for what, leave := range map[string]func(s server){
		"it exited":                      func(s server) { s.tmux("send-keys", "-t", "%0", "C-d") },
		"it is suspended":                func(s server) { s.tmux("send-keys", "-t", "%0", "C-z") },
		"its pane closed":                func(s server) { s.tmux("split-window", "-d", "-t", "%0", "sh"); s.tmux("kill-pane", "-t", "%0") },
		"its server ended":               func(s server) { s.tmux("kill-server") },
		"its pane takes no input":        func(s server) { s.tmux("select-pane", "-d", "-t", "%0") },
		"its keys go to other panes too": func(s server) { s.tmux("set-option", "-w", "-t", "%0", "synchronize-panes", "on") },
	} {
		s, in := newServer(t), NewTmux()
		a := s.agent(in)
		leave(s)
		time.Sleep(200 * time.Millisecond)
		if _, ok := in.At(t.Context(), a.Address, a.Pid); ok {
			t.Errorf("%s: it is still found", what)
		}
		if err := in.Send(t.Context(), a, "echo ran"); err == nil {
			t.Errorf("%s: it was sent", what)
		}
		if err := in.Keys(t.Context(), a, "1"); err == nil {
			t.Errorf("%s: a key was pressed", what)
		}
		if _, err := in.Screen(t.Context(), a); err == nil {
			t.Errorf("%s: its screen was read", what)
		}
		if strings.Contains(what, "exited") || strings.Contains(what, "suspended") {
			if screen := s.tmux("capture-pane", "-p", "-t", "%0"); strings.Contains(screen, "ran") {
				t.Errorf("%s: the shell got it:\n%s", what, screen)
			}
		}
	}
}

func TestTmuxMarksAPasteAsOneInCopyMode(t *testing.T) {
	s, in := newServer(t), NewTmux()
	// An agent asks for marked pastes.
	s.tmux("send-keys", "-t", "%0", `printf '\033[?2004h'`, "Enter")
	a := s.agent(in)
	s.tmux("copy-mode", "-t", "%0")
	if err := in.Send(t.Context(), a, "marked"); err != nil {
		t.Fatal(err)
	}
	s.until("^[[200~marked^[[201~")
}

func TestTmuxDoesNotSubmitWhatAnAgentThatJustLeftWasSent(t *testing.T) {
	var calls [][]string
	holds := 1
	in := Tmux{
		run: func(_ context.Context, _ string, args ...string) (string, error) {
			calls = append(calls, args[2:])
			return "%0 7 000\n", nil
		},
		holds: func(int, int) bool { holds--; return holds >= 0 },
	}
	err := in.Send(t.Context(), Agent{Address: "s,%0", Pid: 8}, "rm x")
	if err == nil || !strings.Contains(err.Error(), "typed in the agent's tmux pane, but not sent") {
		t.Errorf("Send = %v", err)
	}
	for _, c := range calls {
		if strings.Contains(strings.Join(c, " "), "send-keys") {
			t.Errorf("a key was pressed: %q", c)
		}
	}
}
