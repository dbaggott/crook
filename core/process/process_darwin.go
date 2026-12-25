package process

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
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

// parent returns the process that started the one with pid.
func parent(pid int) (int, bool) {
	k, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || int(k.Proc.P_pid) != pid {
		return 0, false
	}
	return int(k.Eproc.Ppid), true
}

// children looks among this user's processes.
func children(pid int) []int {
	mine, err := unix.SysctlKinfoProcSlice("kern.proc.uid", os.Getuid())
	if err != nil {
		return nil
	}
	var out []int
	for _, k := range mine {
		if int(k.Eproc.Ppid) == pid && k.Proc.P_stat != zombie {
			out = append(out, int(k.Proc.P_pid))
		}
	}
	return out
}

func inTerminal(pid int) bool {
	k, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	// NODEV of <sys/param.h>, -1, is no terminal.
	return err == nil && int(k.Proc.P_pid) == pid && k.Eproc.Tdev != -1
}

func foreground(pid int) (int, bool) {
	k, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || int(k.Proc.P_pid) != pid || k.Proc.P_stat == zombie {
		return 0, false
	}
	return int(k.Eproc.Tpgid), true
}

// arguments reads KERN_PROCARGS2: how many arguments there are, the program's
// path, padding, the arguments and the environment.
func arguments(pid int) []string {
	data, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil || len(data) < 4 {
		return nil
	}
	count := int(binary.NativeEndian.Uint32(data))
	path := bytes.IndexByte(data[4:], 0)
	if path < 0 {
		return nil
	}
	all := split(bytes.TrimLeft(data[4+path:], "\x00"))
	return all[:min(count, len(all))]
}
