package process

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"time"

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

func startedAt(pid int) (time.Time, bool) {
	k, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || int(k.Proc.P_pid) != pid || k.Proc.P_stat == zombie {
		return time.Time{}, false
	}
	return time.Unix(k.Proc.P_starttime.Unix()), true
}

// sameTerminal reports whether the processes with pids a and b run in one
// terminal.
func sameTerminal(a, b int) bool {
	ka, errA := unix.SysctlKinfoProc("kern.proc.pid", a)
	kb, errB := unix.SysctlKinfoProc("kern.proc.pid", b)
	return errA == nil && errB == nil && int(ka.Proc.P_pid) == a && int(kb.Proc.P_pid) == b &&
		ka.Eproc.Tdev != -1 && ka.Eproc.Tdev == kb.Eproc.Tdev
}

// ownedBy reports whether the process with pid acts as the user uid.
func ownedBy(pid, uid int) bool {
	k, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	return err == nil && int(k.Proc.P_pid) == pid && int(k.Eproc.Ucred.Uid) == uid
}

// members returns the processes of group that run.
func members(group int) ([]int, error) {
	all, err := unix.SysctlKinfoProcSlice("kern.proc.pgrp", group)
	if err != nil {
		return nil, err
	}
	var out []int
	for _, k := range all {
		if k.Proc.P_stat != zombie {
			out = append(out, int(k.Proc.P_pid))
		}
	}
	return out, nil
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
func children(pid int) ([]int, error) {
	mine, err := unix.SysctlKinfoProcSlice("kern.proc.uid", os.Getuid())
	if err != nil {
		return nil, err
	}
	var out []int
	for _, k := range mine {
		if int(k.Eproc.Ppid) == pid && k.Proc.P_stat != zombie {
			out = append(out, int(k.Proc.P_pid))
		}
	}
	return out, nil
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
