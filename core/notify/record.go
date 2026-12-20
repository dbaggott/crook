package notify

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// A record is a group's file: the id of its notification, and the pid and
// unique bus name of the copy that posted it and acts for it. The pid says
// whether that copy still runs; the bus name, never reused while the bus
// runs, is how to ask it to close the notification.
type record struct {
	id  uint32
	pid int
	bus string
}

// fileName is the group's file in Dir. A group is any text, such as a card
// key naming another machine with a slash, so it is escaped, and a leading dot
// too, which Dir's own files start with.
func fileName(group string) string {
	name := url.PathEscape(group)
	if strings.HasPrefix(name, ".") {
		name = "%2E" + name[1:]
	}
	return name
}

// groupOf is the group whose file is name, false for Dir's own files.
func groupOf(name string) (string, bool) {
	if strings.HasPrefix(name, ".") {
		return "", false
	}
	g, err := url.PathUnescape(name)
	return g, err == nil
}

// lock holds Dir's lock until the returned func is called, so that what a
// copy reads of a group's file and what it writes there are one step against
// the other copies.
func lock(dir string) (func(), error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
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

// readRecord is the group's record, false when there is none, or when its
// copy is no longer running: such a copy's notification can't be told from
// one that has since taken its id, as after the notification service
// restarts.
func readRecord(dir, group string) (record, bool) {
	b, err := os.ReadFile(filepath.Join(dir, fileName(group)))
	if err != nil {
		return record{}, false
	}
	var r record
	if _, err := fmt.Sscanf(string(b), "%d %d %s\n", &r.id, &r.pid, &r.bus); err != nil {
		return record{}, false
	}
	return r, syscall.Kill(r.pid, 0) == nil
}

// writeRecord replaces the group's file, under the lock, writing beside it
// first so that a reader never sees it half written.
func writeRecord(dir, group string, r record) error {
	tmp, err := os.CreateTemp(dir, ".record-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := fmt.Fprintf(tmp, "%d %d %s\n", r.id, r.pid, r.bus); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, fileName(group)))
}

// deleteRecord deletes the group's file, taking the lock: only while it names
// `only`, or, when that is nil, while it names no running copy.
func deleteRecord(dir, group string, only *record) error {
	unlock, err := lock(dir)
	if err != nil {
		return err
	}
	defer unlock()
	r, live := readRecord(dir, group)
	if only == nil && live || only != nil && (!live || r != *only) {
		return nil
	}
	if err := os.Remove(filepath.Join(dir, fileName(group))); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
