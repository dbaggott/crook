package notify

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// A record is a group's file: the id of its notification, and the pid of the
// copy that posted it and acts for it. The pid tells two copies apart where
// the id does not: a post that replaces a group's notification gets the same
// id back.
type record struct {
	id  uint32
	pid int
}

// lock holds Dir's lock until the returned func is called, so that a copy's
// check that the file still names it and its delete of it are one step
// against another copy's write.
func lock(dir string) (func(), error) {
	f, err := os.OpenFile(filepath.Join(dir, ".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}

func readRecord(dir, group string) (record, bool) {
	b, err := os.ReadFile(filepath.Join(dir, group))
	if err != nil {
		return record{}, false
	}
	var r record
	if _, err := fmt.Sscanf(string(b), "%d %d\n", &r.id, &r.pid); err != nil {
		return record{}, false
	}
	return r, true
}

// writeRecord replaces the group's file, writing beside it first so that a
// reader never sees it half written.
func writeRecord(dir, group string, r record) error {
	unlock, err := lock(dir)
	if err != nil {
		return err
	}
	defer unlock()
	tmp, err := os.CreateTemp(dir, ".record-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := fmt.Fprintf(tmp, "%d %d\n", r.id, r.pid); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, group))
}

// deleteRecord deletes the group's file: only while it is still `only`'s,
// when that is given.
func deleteRecord(dir, group string, only *record) error {
	unlock, err := lock(dir)
	if err != nil {
		return err
	}
	defer unlock()
	if only != nil {
		if r, ok := readRecord(dir, group); !ok || r != *only {
			return nil
		}
	}
	if err := os.Remove(filepath.Join(dir, group)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
