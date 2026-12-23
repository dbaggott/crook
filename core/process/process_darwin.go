package process

import (
	"fmt"
	"slices"

	"golang.org/x/sys/unix"
)

// zombie is SZOMB of <sys/proc.h>, the state of a process that ended and whose
// parent has not asked for its result.
const zombie = 5

// started returns when the process with pid started, in microseconds, or false
// when none runs.
func started(pid int) (string, bool) {
	k, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || int(k.Proc.P_pid) != pid || k.Proc.P_stat == zombie {
		return "", false
	}
	return fmt.Sprintf("%d%06d", k.Proc.P_starttime.Sec, k.Proc.P_starttime.Usec), true
}

// groupRuns reports whether a process of group runs.
func groupRuns(group int) bool {
	members, err := unix.SysctlKinfoProcSlice("kern.proc.pgrp", group)
	return err == nil && slices.ContainsFunc(members, func(k unix.KinfoProc) bool { return k.Proc.P_stat != zombie })
}
