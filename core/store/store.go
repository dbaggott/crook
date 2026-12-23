// Package store keeps what crook knows of each agent, one record in a file of
// its own. Every command and the server read and write it directly, so that an
// agent never waits on a server.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/dbaggott/crook/core/process"
	"github.com/fsnotify/fsnotify"
)

// Agent names an agent: a process, and, only in a process that runs several
// sessions at once, one session of it.
type Agent struct {
	process.Process
	// Session is the harness's id of the session, or empty.
	Session string
}

// agentName matches an agent's name: its pid, its process's start and its
// session, if it has one. It holds no `:` and no `/`, so that a card's id can
// go on after it and a file can have it as its name.
var agentName = regexp.MustCompile(`^[0-9]+-[0-9]+(-[A-Za-z0-9._-]{1,64})?$`)

func (a Agent) String() string {
	if a.Session == "" {
		return a.Process.String()
	}
	return a.Process.String() + "-" + a.Session
}

// Name returns the agent that is session of p, or p itself when that is empty.
// It fails on a session that no name can hold.
func Name(p process.Process, session string) (Agent, error) {
	a := Agent{Process: p, Session: session}
	if !agentName.MatchString(a.String()) {
		return Agent{}, fmt.Errorf("%q can't name a session: want 1 to 64 letters, digits, dots, underscores or hyphens", session)
	}
	return a, nil
}

// ParseAgent reads a name as String writes it.
func ParseAgent(name string) (Agent, error) {
	if !agentName.MatchString(name) {
		return Agent{}, fmt.Errorf("%q is not an agent's <pid>-<start> or <pid>-<start>-<session>", name)
	}
	parts := append(strings.SplitN(name, "-", 3), "")
	pid, err := strconv.Atoi(parts[0])
	if err != nil {
		return Agent{}, fmt.Errorf("%q: %w", name, err)
	}
	return Agent{Process: process.Process{Pid: pid, Start: parts[1]}, Session: parts[2]}, nil
}

// Turn is whether an agent's turn runs, as crook was told, whatever its report
// declares.
type Turn string

const (
	Running Turn = "running"
	Stopped Turn = "stopped"
	Failed  Turn = "failed"
)

// Session is the harness's session that an agent shows.
type Session struct {
	ID         string `json:"id"`
	Folder     string `json:"folder,omitempty"`
	Transcript string `json:"transcript,omitempty"`
}

// Waiting is a prompt that waits on the operator.
type Waiting struct {
	Text    string   `json:"text"`
	Options []string `json:"options,omitempty"`
}

// Record is what crook keeps of one agent.
type Record struct {
	// Off is whether crook is turned off for the agent, which then has no card.
	Off bool `json:"off,omitempty"`
	// Report is the agent's last report as it was written, also one that
	// crook could not read. It is empty for an agent that has made none.
	Report string `json:"report,omitempty"`
	// Harness, Title and Session are those of the last readable report that
	// gave them.
	Harness string  `json:"harness,omitempty"`
	Title   string  `json:"title,omitempty"`
	Session Session `json:"session,omitzero"`
	// Turn is whether the agent's turn runs, Message what a failed one said,
	// and Reports how many reports the agent has made.
	Turn    Turn   `json:"turn,omitempty"`
	Message string `json:"message,omitempty"`
	Reports uint64 `json:"reports,omitempty"`
	// Waiting are the prompts that wait on the operator.
	Waiting []Waiting `json:"waiting,omitempty"`
	// Integration names the integration the agent was last seen in, empty for
	// an agent seen in none.
	Integration string `json:"integration,omitempty"`
	// Turns is how many turns that integration had counted then, kept only
	// while crook refuses the report, which then numbers no turn.
	Turns uint64 `json:"turns,omitempty"`
	// Dismissed names the one card the operator dismissed.
	Dismissed string `json:"dismissed,omitempty"`
	// Refused is the id of the turn's card that a press was last refused on
	// as stale: the operator's word on that turn's request.
	Refused string `json:"refused,omitempty"`
	// TakesReply is whether a hook of the agent's harness is to take the
	// operator's reply to its last turn, Reply the one left for it, and Replied
	// what Reports was when it last took one.
	TakesReply bool   `json:"takesReply,omitempty"`
	Reply      string `json:"reply,omitempty"`
	Replied    uint64 `json:"replied,omitempty"`
	// Former is what the ids of the agent's cards began with before it had a
	// record, while a surface may still know the card it has by such an id.
	Former string `json:"former,omitempty"`
}

// Answered reports whether the agent has taken a reply of the operator's since
// its last report.
func (r Record) Answered() bool { return r.Replied != 0 && r.Replied == r.Reports }

// Reported is whether the agent has made any report, also an empty one.
func (r Record) Reported() bool { return r.Report != "" || r.Reports > 0 }

// Store is the records in a folder that only this user can read.
type Store struct {
	dir string
	// aside holds the locks and the files not yet in place, apart from the
	// records, so that a change of the folder is a change of a record.
	aside string
}

// Open returns the store in the folder dir, which need not exist yet.
func Open(dir string) *Store { return &Store{dir: dir, aside: filepath.Join(dir, ".aside")} }

const suffix = ".json"

func (s *Store) file(a Agent) string { return filepath.Join(s.dir, a.String()+suffix) }

// next is a's record while it is written.
func (s *Store) next(a Agent) string { return filepath.Join(s.aside, a.String()+suffix) }

// make makes the store's folders.
func (s *Store) make() error { return os.MkdirAll(s.aside, 0o700) }

// Get returns a's record, and whether it has one. A file that holds no record is
// an empty one, which the agent's next report fills: nothing else could put it
// right.
func (s *Store) Get(a Agent) (Record, bool, error) {
	var r Record
	data, err := os.ReadFile(s.file(a))
	if errors.Is(err, fs.ErrNotExist) {
		return r, false, nil
	}
	if err != nil {
		return r, false, fmt.Errorf("the record of agent %s: %w", a, err)
	}
	if json.Unmarshal(data, &r) != nil {
		return Record{}, true, nil
	}
	return r, true, nil
}

// All returns every record that can be read, by agent, and why each other one
// can't.
func (s *Store) All() (map[Agent]Record, error) {
	entries, err := os.ReadDir(s.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	all := map[Agent]Record{}
	var failed error
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), suffix)
		if !ok {
			continue
		}
		a, err := ParseAgent(name)
		if err != nil {
			continue
		}
		r, ok, err := s.Get(a)
		if ok {
			all[a] = r
		}
		failed = errors.Join(failed, err)
	}
	return all, failed
}

// Update has change alter a's record, which is empty when it has none, and
// writes it whole, unless change fails or leaves it as it was. No other Update
// or Prune of the agent runs meanwhile, in any process.
func (s *Store) Update(a Agent, change func(r *Record, exists bool) error) error {
	return s.locked(a, func() error {
		r, exists, err := s.Get(a)
		if err != nil {
			return err
		}
		before, err := json.Marshal(r)
		if err != nil {
			return err
		}
		if err := change(&r, exists); err != nil {
			return err
		}
		after, err := json.Marshal(r)
		if err != nil || slices.Equal(before, after) {
			return err
		}
		// Under the lock no other process has this name, so one that a killed
		// process left is written over.
		if err := os.WriteFile(s.next(a), append(after, '\n'), 0o600); err != nil {
			return err
		}
		return os.Rename(s.next(a), s.file(a))
	})
}

// Prune drops the record of each agent that ended says has, and what a process
// killed while it wrote one left.
func (s *Store) Prune(ended func(Agent) bool) error {
	agents := map[Agent]bool{}
	for _, dir := range []string{s.dir, s.aside} {
		entries, err := os.ReadDir(dir)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		for _, e := range entries {
			name := strings.TrimSuffix(strings.TrimSuffix(e.Name(), suffix), lockSuffix)
			if a, err := ParseAgent(name); err == nil {
				agents[a] = true
			}
		}
	}
	var failed error
	for a := range agents {
		if ended(a) {
			failed = errors.Join(failed, s.remove(a, ended))
		}
	}
	return failed
}

// remove drops what is kept of a, if ended still says so once no other process
// writes it.
func (s *Store) remove(a Agent, ended func(Agent) bool) error {
	return s.locked(a, func() error {
		if !ended(a) {
			return nil
		}
		for _, file := range []string{s.next(a), s.file(a)} {
			if err := os.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
		return nil
	})
}

const lockSuffix = ".lock"

func (s *Store) lock(a Agent) string { return filepath.Join(s.aside, a.String()+lockSuffix) }

// locked runs f while holding a's lock, whose file stays only beside a record.
func (s *Store) locked(a Agent, f func() error) error {
	if err := s.make(); err != nil {
		return err
	}
	for {
		lock, err := os.OpenFile(s.lock(a), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return err
		}
		held, err := hold(lock)
		if err != nil || !held {
			lock.Close()
			if err != nil {
				return err
			}
			continue
		}
		defer lock.Close()
		err = f()
		if _, none := os.Stat(s.file(a)); errors.Is(none, fs.ErrNotExist) {
			// Whoever waits on the lock finds that its file is gone, and makes
			// another.
			err = errors.Join(err, os.Remove(s.lock(a)))
		}
		return err
	}
}

// hold locks the file until it is closed. It reports false for a file that
// its holder took away meanwhile, whose lock another process can't see.
func hold(lock *os.File) (bool, error) {
	for {
		err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EINTR) {
			return false, err
		}
	}
	mine, err := lock.Stat()
	if err != nil {
		return false, err
	}
	now, err := os.Stat(lock.Name())
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil && os.SameFile(mine, now), err
}

// Watch calls changed once it follows the store, and then whenever a record
// may have changed, until ctx ends.
func (s *Store) Watch(ctx context.Context, changed func()) error {
	if err := s.make(); err != nil {
		return err
	}
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	defer w.Close()
	if err := w.Add(s.dir); err != nil {
		return err
	}
	changed()
	for {
		select {
		case <-ctx.Done():
			return nil
		case e := <-w.Events:
			if filepath.Clean(e.Name) == s.dir && e.Has(fsnotify.Remove|fsnotify.Rename) {
				return errors.New("the store's folder was removed")
			}
			changed()
		case err := <-w.Errors:
			return err
		}
	}
}
