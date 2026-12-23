package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/dbaggott/crook/core/process"
)

var agent = Agent{Process: process.Process{Pid: 51234, Start: "1766246400000000"}}

func open(t *testing.T) *Store { return Open(filepath.Join(t.TempDir(), "agents")) }

func TestAgentName(t *testing.T) {
	for _, a := range []Agent{agent, {Process: agent.Process, Session: "0193-ab.c_d"}} {
		if got, err := ParseAgent(a.String()); err != nil || got != a {
			t.Errorf("%s reads as %v, %v", a, got, err)
		}
	}
	for _, name := range []string{"", "t8", "51234", "51234-", "-1", "51234-1-", "51234-1-a:b", "51234-1-a/b", "99999999999999999999-1"} {
		if a, err := ParseAgent(name); err == nil {
			t.Errorf("%q reads as %v", name, a)
		}
	}
	if _, err := Name(agent.Process, "a/../b"); err == nil {
		t.Error("a session with a path in it names an agent")
	}
}

func TestStore(t *testing.T) {
	s := open(t)
	if all, err := s.All(); len(all) != 0 || err != nil {
		t.Fatalf("a store with no folder has %v, %v", all, err)
	}
	if _, ok, err := s.Get(agent); ok || err != nil {
		t.Fatalf("an agent with no record has one: %v", err)
	}
	err := s.Update(agent, func(r *Record, exists bool) error {
		if exists {
			t.Error("a new agent has a record")
		}
		r.Report, r.Turn = "{", Stopped
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Update(agent, func(r *Record, exists bool) error { r.Report = "lost"; return errors.New("no") }); err == nil {
		t.Error("a change that failed did not say so")
	}
	other := Agent{Process: agent.Process, Session: "s"}
	if err := s.Update(other, func(r *Record, _ bool) error { r.Title = "t"; return nil }); err != nil {
		t.Fatal(err)
	}
	// Another process opens the same store.
	all, err := Open(s.dir).All()
	if err != nil || len(all) != 2 || all[agent].Report != "{" || all[other].Title != "t" {
		t.Fatalf("the store has %+v, %v", all, err)
	}
	for _, path := range []string{s.dir, s.file(agent)} {
		if fi, err := os.Stat(path); err != nil || fi.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s can be read by others: %v, %v", path, fi.Mode(), err)
		}
	}
	// One that is found to run once its lock is held stays too.
	asked := map[Agent]bool{}
	if err := s.Prune(func(a Agent) bool { first := !asked[a]; asked[a] = true; return first }); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Get(agent); !ok {
		t.Error("the record of an agent that runs was removed")
	}
	if err := s.Prune(only(agent)); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Get(agent); ok {
		t.Error("a removed record is there")
	}
	if _, ok, _ := s.Get(other); !ok {
		t.Error("another agent's record was removed")
	}
	if left := aside(t, s); !slices.Equal(left, []string{other.String() + ".lock"}) {
		t.Errorf("a removed record left %v", left)
	}
}

// only is that a, and no other agent, has ended.
func only(a Agent) func(Agent) bool { return func(b Agent) bool { return a == b } }

// aside are the names of the files s keeps beside its records.
func aside(t *testing.T, s *Store) []string {
	t.Helper()
	entries, err := os.ReadDir(s.aside)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// Nothing stays of an agent that got no record, nor, once it has ended, of one
// whose writer or remover was killed.
func TestNothingIsLeftWithoutARecord(t *testing.T) {
	s := open(t)
	for name, change := range map[string]func(*Record, bool) error{
		"changes nothing": func(*Record, bool) error { return nil },
		"fails":           func(r *Record, _ bool) error { r.Title = "t"; return errors.New("no") },
	} {
		_ = s.Update(agent, change)
		if left := aside(t, s); len(left) != 0 {
			t.Errorf("an update that %s left %q", name, left)
		}
	}
	for _, file := range []string{s.lock(agent), s.next(agent)} {
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Prune(only(agent)); err != nil {
		t.Fatal(err)
	}
	if left := aside(t, s); len(left) != 0 {
		t.Errorf("a killed process left %q", left)
	}
}

func TestBrokenRecord(t *testing.T) {
	s := open(t)
	if err := s.make(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.file(agent), []byte(`{"rep`), 0o600); err != nil {
		t.Fatal(err)
	}
	if all, err := s.All(); err != nil || len(all) != 1 || !reflect.DeepEqual(all[agent], Record{}) {
		t.Errorf("all = %+v, %v, want an empty record, which goes with its agent", all, err)
	}
	if err := s.Update(agent, func(r *Record, exists bool) error { r.Title = "t"; return nil }); err != nil {
		t.Fatal(err)
	}
	if r, ok, err := s.Get(agent); !ok || err != nil || r.Title != "t" {
		t.Errorf("after a write it is %+v, %v, %v", r, ok, err)
	}
}

const (
	writerVar = "CROOK_TEST_STORE_WRITER"
	writers   = 8
	writes    = 50
)

// count adds n to the agent's Reports, one at a time, and removes a record of
// another agent now and then, as a reader of the store does.
func count(s *Store, n int) error {
	other := Agent{Process: process.Process{Pid: 1, Start: "1"}}
	for i := range n {
		if err := s.Update(agent, func(r *Record, _ bool) error { r.Reports++; return nil }); err != nil {
			return err
		}
		if err := s.Update(other, func(r *Record, _ bool) error { r.Reports++; return nil }); err != nil {
			return err
		}
		if i%5 == 0 {
			if err := s.Prune(only(other)); err != nil {
				return err
			}
		}
		if _, err := s.All(); err != nil {
			return err
		}
	}
	return nil
}

// TestWriterProcess is not a test of its own: TestManyWriters runs it as a
// process that writes.
func TestWriterProcess(t *testing.T) {
	dir := os.Getenv(writerVar)
	if dir == "" {
		t.Skip("run by TestManyWriters")
	}
	if err := count(Open(dir), writes); err != nil {
		t.Fatal(err)
	}
}

func TestManyWriters(t *testing.T) {
	check := func(t *testing.T, s *Store, run func() error) {
		var wg sync.WaitGroup
		errs := make([]error, writers)
		for i := range writers {
			wg.Go(func() { errs[i] = run() })
		}
		wg.Wait()
		if err := errors.Join(errs...); err != nil {
			t.Fatal(err)
		}
		if r, _, err := s.Get(agent); err != nil || r.Reports != writers*writes {
			t.Errorf("%d writes left %d, %v", writers*writes, r.Reports, err)
		}
	}
	t.Run("in one process", func(t *testing.T) {
		s := open(t)
		check(t, s, func() error { return count(s, writes) })
	})
	t.Run("in processes of their own", func(t *testing.T) {
		s := open(t)
		check(t, s, func() error {
			cmd := exec.Command(os.Args[0], "-test.run", "^TestWriterProcess$", "-test.count", "1")
			cmd.Env = append(os.Environ(), writerVar+"="+s.dir)
			if out, err := cmd.CombinedOutput(); err != nil {
				return fmt.Errorf("%w: %s", err, out)
			}
			return nil
		})
	})
}

func TestWatch(t *testing.T) {
	s := open(t)
	changes := make(chan struct{}, 1)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	ended := make(chan error, 1)
	go func() {
		ended <- s.Watch(ctx, func() {
			select {
			case changes <- struct{}{}:
			default:
			}
		})
	}()
	seen := func(what string) {
		t.Helper()
		select {
		case <-changes:
		case <-time.After(5 * time.Second):
			t.Fatalf("no change seen after %s", what)
		}
		// One write can be several changes.
		time.Sleep(50 * time.Millisecond)
		select {
		case <-changes:
		default:
		}
	}
	seen("the start")
	for i := range 3 {
		if err := s.Update(agent, func(r *Record, _ bool) error { r.Title = strconv.Itoa(i); return nil }); err != nil {
			t.Fatal(err)
		}
		seen("a write")
	}
	if err := s.Prune(only(agent)); err != nil {
		t.Fatal(err)
	}
	seen("a removal")
	stop()
	if err := <-ended; err != nil {
		t.Error(err)
	}
}
