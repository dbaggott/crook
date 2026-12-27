package process

import (
	"bytes"
	"fmt"
	"os"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// The fields of /proc/<pid>/stat that follow the program's name.
const (
	state     = 0
	ppid      = 1
	pgrp      = 2
	tty       = 4
	tpgid     = 5
	starttime = 19
)

// stat returns the fields after its name of the process with pid, or false
// when none runs.
func stat(pid int) ([][]byte, bool) {
	line, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return nil, false
	}
	// The name is in parentheses, and can hold both spaces and parentheses.
	fields := bytes.Fields(line[bytes.LastIndexByte(line, ')')+1:])
	// Z is a process that ended and whose parent has not asked for its result.
	if len(fields) <= starttime || fields[state][0] == 'Z' || fields[state][0] == 'X' {
		return nil, false
	}
	return fields, true
}

// started returns when the process with pid started, in clock ticks since the
// machine did, or false when none runs.
func started(pid int) (string, bool) {
	fields, ok := stat(pid)
	if !ok {
		return "", false
	}
	return string(fields[starttime]), true
}

// ticks is how many clock ticks /proc counts in a second, which Linux has fixed
// for programs.
const ticks = 100

func startedAt(pid int) (time.Time, bool) {
	fields, ok := stat(pid)
	if !ok {
		return time.Time{}, false
	}
	started, err := strconv.ParseFloat(string(fields[starttime]), 64)
	if err != nil {
		return time.Time{}, false
	}
	// Not /proc/uptime, which a container can have count from its own start.
	var up unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_BOOTTIME, &up); err != nil {
		return time.Time{}, false
	}
	return time.Now().Add(-time.Duration(up.Nano() - int64(started*float64(time.Second)/ticks))), true
}

// sameTerminal reports whether the processes with pids a and b run in one
// terminal.
func sameTerminal(a, b int) bool {
	fa, okA := stat(a)
	fb, okB := stat(b)
	return okA && okB && string(fa[tty]) != "0" && bytes.Equal(fa[tty], fb[tty])
}

// ownedBy reports whether the process with pid acts as the user uid.
func ownedBy(pid, uid int) bool {
	var s syscall.Stat_t
	err := syscall.Stat(fmt.Sprintf("/proc/%d", pid), &s)
	return err == nil && int(s.Uid) == uid
}

// having returns the processes that run whose field, an index of stat's, is n.
func having(field, n int) ([]int, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	var out []int
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		if fields, ok := stat(pid); ok && string(fields[field]) == strconv.Itoa(n) {
			out = append(out, pid)
		}
	}
	return out, nil
}

// members returns the processes of group that run.
func members(group int) ([]int, error) { return having(pgrp, group) }

func children(pid int) ([]int, error) { return having(ppid, pid) }

// parent returns the process that started the one with pid.
func parent(pid int) (int, bool) {
	fields, ok := stat(pid)
	if !ok {
		return 0, false
	}
	up, err := strconv.Atoi(string(fields[ppid]))
	return up, err == nil
}

func inTerminal(pid int) bool {
	fields, ok := stat(pid)
	return ok && string(fields[tty]) != "0"
}

func foreground(pid int) (int, bool) {
	fields, ok := stat(pid)
	if !ok {
		return 0, false
	}
	group, err := strconv.Atoi(string(fields[tpgid]))
	return group, err == nil
}

func arguments(pid int) []string {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil || len(data) == 0 {
		return nil
	}
	return split(data)
}
