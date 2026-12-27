// Package process names a process of this machine for as long as it runs, by
// its pid and when it started, since the system gives an ended process's pid to
// another.
package process

import (
	"bytes"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Process is one process.
type Process struct {
	Pid int
	// Start tells it from every other process that had its pid: digits, or
	// Unknown.
	Start string
}

// Unknown is the Start of the leader of a process group that has ended while
// others of its group run, as the first program of a pipeline does.
const Unknown = "0"

func (p Process) String() string { return strconv.Itoa(p.Pid) + "-" + p.Start }

// Table says what runs.
type Table interface {
	// Of returns the process with pid, or false when neither it nor any of
	// the process group it leads runs.
	Of(pid int) (Process, bool)
	// Runs reports whether p runs, or, once it has ended, any of the process
	// group it led.
	Runs(p Process) bool
	// OverShell reports whether the process group that pid leads is in the
	// foreground of a terminal that stays, with the shell that started it, when
	// the group ends.
	OverShell(pid int) bool
	// StartedSince reports whether a process started after t runs that is in the
	// group that pid leads, or that one of the group started. It fails when it
	// can't tell.
	StartedSince(pid int, t time.Time) (bool, error)
}

// System is this machine's Table.
type System struct{}

func (System) Of(pid int) (Process, bool) {
	if pid <= 0 {
		return Process{}, false
	}
	if start, ok := started(pid); ok {
		return Process{pid, start}, true
	}
	return Process{pid, Unknown}, groupRuns(pid)
}

func (System) Runs(p Process) bool {
	if p.Pid <= 0 {
		return false
	}
	// The system gives no process a pid that a running group is named by.
	if start, ok := started(p.Pid); ok {
		return start == p.Start
	}
	return groupRuns(p.Pid)
}

// OverShell takes a parent of another user for no shell: a terminal's own
// program can be started by login, which runs as root in that terminal and ends
// with it. Nor does it take a shell that was given a command, after which that
// ends.
func (System) OverShell(pid int) bool {
	if group, ok := Foreground(pid); !ok || group != pid {
		return false
	}
	shell, ok := parent(pid)
	if !ok || !sameTerminal(shell, pid) || !ownedBy(shell, os.Getuid()) {
		return false
	}
	args := Args(shell)
	return len(args) > 0 && !slices.ContainsFunc(args[1:], givesCommand)
}

// givesCommand reports whether arg, of a shell, says that a command follows, as
// -c and -ic do.
func givesCommand(arg string) bool {
	return strings.HasPrefix(arg, "-") && !strings.HasPrefix(arg, "--") && strings.Contains(arg, "c")
}

func (System) StartedSince(pid int, t time.Time) (bool, error) {
	group, err := members(pid)
	if err != nil {
		return false, err
	}
	// The leader is the agent itself.
	all := slices.DeleteFunc(slices.Clone(group), func(member int) bool { return member == pid })
	for _, member := range group {
		started, err := children(member)
		if err != nil {
			return false, err
		}
		all = append(all, started...)
	}
	return slices.ContainsFunc(all, func(p int) bool {
		at, ok := startedAt(p)
		return ok && at.After(t)
	}), nil
}

// groupRuns reports whether a process of group runs.
func groupRuns(group int) bool {
	running, err := members(group)
	return err == nil && len(running) > 0
}

// Lives returns what reports whether the process with pid, as it runs now,
// still does, whatever becomes of its group.
func Lives(pid int) func() bool {
	was, ran := started(pid)
	return func() bool {
		now, runs := started(pid)
		return ran && runs && now == was
	}
}

// Within returns the process with pid, the one that started it, and so on up,
// nearest first.
func Within(pid int) []int {
	var out []int
	for pid > 1 && !slices.Contains(out, pid) {
		out = append(out, pid)
		up, ok := parent(pid)
		if !ok {
			break
		}
		pid = up
	}
	return out
}

// Holds reports whether the process group that agent leads is in the foreground
// of the terminal that the process with pid other runs in.
func Holds(agent, other int) bool {
	group, ok := Foreground(agent)
	return ok && group == agent && sameTerminal(agent, other)
}

// InTerminal reports whether the process with pid runs in a terminal.
func InTerminal(pid int) bool { return pid > 0 && inTerminal(pid) }

// Foreground returns the process group in the foreground of the terminal that
// the process with pid is in, which is no group's when it is in none, or false
// when no such process runs.
func Foreground(pid int) (group int, ok bool) {
	if pid <= 0 {
		return 0, false
	}
	return foreground(pid)
}

// Args returns the arguments that the process with pid was started with, its
// name first, or nil when they can't be told.
func Args(pid int) []string {
	if pid <= 0 {
		return nil
	}
	return arguments(pid)
}

// Children returns the processes that the one with pid started and that run.
func Children(pid int) []int {
	if pid <= 0 {
		return nil
	}
	out, _ := children(pid)
	return out
}

// split returns the strings that data holds, each ended by a NUL.
func split(data []byte) []string {
	var out []string
	for part := range bytes.SplitSeq(bytes.TrimSuffix(data, []byte{0}), []byte{0}) {
		out = append(out, string(part))
	}
	return out
}
