package process

import (
	"bytes"
	"fmt"
	"os"
	"strconv"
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

// having returns the processes that run whose field, an index of stat's, is n.
func having(field, n int) []int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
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
	return out
}

// groupRuns reports whether a process of group runs.
func groupRuns(group int) bool { return len(having(pgrp, group)) > 0 }

func children(pid int) []int { return having(ppid, pid) }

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
