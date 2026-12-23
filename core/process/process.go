// Package process names a process of this machine for as long as it runs, by
// its pid and when it started, since the system gives an ended process's pid to
// another.
package process

import "strconv"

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
