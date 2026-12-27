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
	"sync"
	"syscall"
	"time"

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

// Waiting is a prompt that an agent in no integration shows the operator.
type Waiting struct {
	ID string `json:"id"`
	// Subagent is the id of the subagent whose prompt it is, or empty.
	Subagent string `json:"subagent,omitempty"`
	// Prompt is the id of the prompt of questions in the agent's report that it
	// is, or empty, and Text what any other asks for.
	Prompt string `json:"prompt,omitempty"`
	Text   string `json:"text,omitempty"`
	// Questions are those of a prompt that the agent's report does not have.
	Questions []Question `json:"questions,omitempty"`
	// Call is what the tool call that shows it does, such as its command, where
	// the harness has no better name for the call.
	Call string `json:"call,omitempty"`
	// Shown is whether it has waited long enough to need a card.
	Shown bool `json:"shown,omitempty"`
}

// Question is one question of a prompt.
type Question struct {
	Text string `json:"text"`
	// Header is the short name the harness draws for the question.
	Header string `json:"header"`
	// Options are the options its author gave.
	Options []Option `json:"options"`
	// MultiSelect is whether it takes several answers.
	MultiSelect bool `json:"multiSelect"`
}

// Option is one of the answers to choose from.
type Option struct {
	Label string `json:"label"`
	// Description is what its author says of it, if anything.
	Description string `json:"description,omitempty"`
}

// Listener is what listens for an answer: a hook of the agent's harness, or the
// harness's window itself.
type Listener struct {
	// ID is that of the prompt it answers, or for the end of a turn,
	// TurnListener's.
	ID string `json:"id"`
	// Answer is the one left for it, which counts until UntilMs, in case who
	// left it is gone, and Taken whether it took it. It then listens no more.
	Answer  string `json:"answer,omitempty"`
	UntilMs int64  `json:"untilMs,omitempty"`
	Taken   bool   `json:"taken,omitempty"`
	// Window is the socket on which a window takes the answer, empty for a hook,
	// and Key what the window calls what it answers.
	Window string `json:"window,omitempty"`
	Key    string `json:"key,omitempty"`
}

// Context is what an agent said as it asked. First is the message that first
// raised its request, and Latest the last one that repeated it, which is often
// only what changed since.
type Context struct {
	First  string `json:"first,omitempty"`
	Latest string `json:"latest,omitempty"`
	// Read is whether crook read all that the agent said, so that an empty First
	// means that it said nothing more.
	Read bool `json:"read,omitempty"`
}

// Prelude is what an agent, or a subagent of its, said before the prompt it last
// showed.
type Prelude struct {
	// Prompt is the prompt's id, and Subagent that of the subagent whose prompt
	// it is, or empty.
	Prompt   string `json:"prompt"`
	Subagent string `json:"subagent,omitempty"`
	Said     string `json:"said,omitempty"`
	// Read is whether crook read all of it, so that an empty Said means that the
	// agent said nothing.
	Read bool `json:"read,omitempty"`
}

// Suggested are replies that the operator's assistant suggested to a card's
// asks.
type Suggested struct {
	// To is what that card is dismissed as, and no other card shows them.
	To string `json:"to"`
	// Replies are those to each ask, by its key.
	Replies map[string][]string `json:"replies"`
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
	// Final is what the agent ended its turn on, when that did not say whether
	// it needs the operator.
	Final string `json:"final,omitempty"`
	// Context is what the agent said around the asks that its report has or
	// carries over.
	Context Context `json:"context,omitzero"`
	// Preludes are of the prompt that the agent last showed, and of each
	// subagent's last, until that waits no longer.
	Preludes []Prelude `json:"preludes,omitempty"`
	// Waiting are the prompts that wait on the operator, and Listening the hooks
	// that take an answer to one or to the turn that ended.
	Waiting   []Waiting  `json:"waiting,omitempty"`
	Listening []Listener `json:"listening,omitempty"`
	// Integration names the integration the agent was last seen in, empty for
	// an agent seen in none.
	Integration string `json:"integration,omitempty"`
	// Turns is how many turns that integration had counted then, kept only
	// while crook refuses the report, which then numbers no turn.
	Turns uint64 `json:"turns,omitempty"`
	// WaitsUntilMs is when the asks of the report are shown at the latest, having
	// waited for the operator's assistant, or 0 when they wait no longer.
	WaitsUntilMs int64 `json:"waitsUntilMs,omitempty"`
	// Suggested are the replies that the assistant suggested to those asks as it
	// left them.
	Suggested Suggested `json:"suggested,omitzero"`
	// Dismissed names the one card the operator dismissed.
	Dismissed string `json:"dismissed,omitempty"`
	// Refused is the id of the turn's card that a press was last refused on
	// as stale: the operator's word on that turn's request.
	Refused string `json:"refused,omitempty"`
	// Former is what the ids of the agent's cards began with before it had a
	// record, while a surface may still know the card it has by such an id.
	Former string `json:"former,omitempty"`
}

// Reported is whether the agent has made any report, also an empty one.
func (r Record) Reported() bool { return r.Report != "" || r.Reports > 0 }

// Shown are the prompts that have waited long enough to need a card.
func (r Record) Shown() []Waiting {
	var out []Waiting
	for _, w := range r.Waiting {
		if w.Shown {
			out = append(out, w)
		}
	}
	return out
}

// Prelude returns that of the agent's own prompt, or nil, and whether a
// subagent has a prompt too.
func (r Record) Prelude() (own *Prelude, others bool) {
	for i, p := range r.Preludes {
		if p.Subagent == "" {
			own = &r.Preludes[i]
		} else {
			others = true
		}
	}
	return own, others
}

// Listener returns the hook that listens at id, or listened there, or nil.
func (r *Record) Listener(id string) *Listener {
	for i := range r.Listening {
		if r.Listening[i].ID == id {
			return &r.Listening[i]
		}
	}
	return nil
}

// Holds reports whether an answer waits for l to take it.
func (l Listener) Holds() bool {
	return !l.Taken && l.Answer != "" && time.Now().UnixMilli() < l.UntilMs
}

// Listens reports whether a hook listens at id.
func (r Record) Listens(id string) bool {
	l := r.Listener(id)
	return l != nil && !l.Taken
}

// TurnListener is where a hook listens for a reply to the turn that the agent's
// last report ended.
func (r Record) TurnListener() string { return "turn-" + strconv.FormatUint(r.Reports, 10) }

// Reply is the reply that the agent took to the turn its last report ended, or
// empty.
func (r Record) Reply() string {
	if l := r.Listener(r.TurnListener()); l != nil && l.Taken {
		return l.Answer
	}
	return ""
}

// StopListening forgets the hook that listens at id.
func (r *Record) StopListening(id string) {
	r.Listening = slices.DeleteFunc(r.Listening, func(l Listener) bool { return l.ID == id })
}

// Settle takes out the prompts that over holds for, and the hooks that listen
// for their answers. One that took an answer stays, for who left it to see.
func (r *Record) Settle(over func(Waiting) bool) {
	r.Preludes = slices.DeleteFunc(r.Preludes, func(p Prelude) bool { return over(Waiting{ID: p.Prompt, Subagent: p.Subagent}) })
	r.Waiting = slices.DeleteFunc(r.Waiting, func(w Waiting) bool {
		if over(w) && r.Listens(w.ID) {
			r.StopListening(w.ID)
		}
		return over(w)
	})
}

// Store is the records in a folder that only this user can read.
type Store struct {
	dir string
	// aside holds the locks and the files not yet in place, apart from the
	// records, so that a change of the folder is a change of a record.
	aside string

	// asked are the open decisions as last listed, by id. What was asked never
	// changes, so one that was read once needs no other read.
	asking sync.Mutex
	asked  map[string]Decision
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
