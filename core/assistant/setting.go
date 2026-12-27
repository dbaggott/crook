package assistant

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/dbaggott/crook/core/github"
	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/statefile"
)

// maxInstructions bounds the instructions, in bytes, since each card's judging
// reads them all.
const maxInstructions = 8000

// defaultWait is how many seconds a card waits for the assistant until the
// operator says otherwise, and maxWait how many they can say.
const (
	defaultWait = 60
	maxWait     = int(inbox.MaxWait / time.Second)
)

// Setting is what the operator set for the assistant on one machine.
type Setting inbox.AssistantSetting

// check returns why s can't be a setting, or nil.
func (s Setting) check() error {
	if len(s.Instructions) > maxInstructions {
		return fmt.Errorf("the instructions are %d bytes long, and can be %d at most", len(s.Instructions), maxInstructions)
	}
	for _, r := range s.MergeRepos {
		if !github.IsRepo(r) {
			return fmt.Errorf("%q is no repo; write each as owner/name", r)
		}
	}
	if s.WaitSeconds < 0 || s.WaitSeconds > maxWait {
		return fmt.Errorf("a card can wait 0 to %d seconds for the assistant, not %d", maxWait, s.WaitSeconds)
	}
	return nil
}

// same reports whether s and o have the assistant do the same.
func (s Setting) same(o Setting) bool {
	return s.On == o.On && s.sameWords(o)
}

// sameWords reports whether s and o differ at most in being on.
func (s Setting) sameWords(o Setting) bool {
	return s.Instructions == o.Instructions && slices.Equal(s.MergeRepos, o.MergeRepos)
}

// sameStamps reports whether no part of s and o was set at another time.
func (s Setting) sameStamps(o Setting) bool {
	return s.SwitchedAtMs == o.SwitchedAtMs && s.ChangedAtMs == o.ChangedAtMs && s.WaitChangedAtMs == o.WaitChangedAtMs
}

// never reports whether the operator never turned it on or off, nor gave words.
func (s Setting) never() bool { return s.SwitchedAtMs == 0 && s.ChangedAtMs == 0 }

func (s Setting) allowsMerge(repo string) bool {
	return slices.ContainsFunc(s.MergeRepos, func(r string) bool { return strings.EqualFold(r, repo) })
}

// File is the path of the file that keeps a machine's Setting.
type File string

// Read returns the setting, which is off where none was ever made.
func (f File) Read() (Setting, error) {
	s := Setting{MergeRepos: []string{}, WaitSeconds: defaultWait}
	err := statefile.Read(string(f), &s)
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	if err != nil {
		return Setting{MergeRepos: []string{}, WaitSeconds: defaultWait}, err
	}
	return s, nil
}

// Change changes what c has of the setting, now, and returns it as it is kept,
// or an error of ErrInvalid when c makes none that can be.
func (f File) Change(c inbox.AssistantRequest, now time.Time) (s Setting, err error) {
	unlock, err := f.lock()
	if err != nil {
		return s, err
	}
	defer unlock()
	// One that can't be read is as one never made, and is replaced.
	was, unread := f.Read()
	s = was
	if c.On != nil {
		s.On = *c.On
	}
	if c.Instructions != nil {
		s.Instructions = strings.TrimSpace(*c.Instructions)
	}
	if c.MergeRepos != nil {
		s.MergeRepos = append([]string{}, *c.MergeRepos...)
	}
	if c.WaitSeconds != nil {
		s.WaitSeconds = *c.WaitSeconds
	}
	err = s.check()
	// Also while it is off, so that a change made on several machines is refused
	// by all of them or by none.
	if s.Instructions == "" && (s.On || c.Instructions != nil) {
		err = errors.New("say what the assistant may answer for you")
	}
	if err != nil {
		return was, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	// Also when it is as it was, since another machine may differ. Each time is
	// later than the one it replaces, which a machine whose clock is ahead may
	// have given.
	if c.On != nil {
		s.SwitchedAtMs = max(now.UnixMilli(), was.SwitchedAtMs+1)
	}
	if c.Instructions != nil || c.MergeRepos != nil {
		s.ChangedAtMs = max(now.UnixMilli(), was.ChangedAtMs+1)
	}
	if c.WaitSeconds != nil {
		s.WaitChangedAtMs = max(now.UnixMilli(), was.WaitChangedAtMs+1)
	}
	if unread == nil && was.sameStamps(s) {
		return was, nil
	}
	// Turned on here and now, it holds whatever was missed before.
	return s, f.write(was, s, now, c.On != nil && s.On)
}

// write keeps s in place of was, and in the local state, since when it has
// other words, and with heard that nothing is missed any more. It needs the
// lock.
func (f File) write(was, s Setting, now time.Time, heard bool) error {
	if err := statefile.Write(string(f), s); err != nil {
		return err
	}
	l, err := f.local()
	if err != nil {
		l = local{}
	}
	if heard {
		l.RanAtMs, l.MissedAtMs = now.UnixMilli(), 0
	}
	if !was.sameWords(s) {
		l.WordsAtMs = now.UnixMilli()
	}
	return statefile.Write(f.localPath(), l)
}

// lock has two changes at once, of this process or another, both hold.
func (f File) lock() (unlock func(), err error) {
	if err := os.MkdirAll(filepath.Dir(string(f)), 0o700); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(string(f)+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		lock.Close()
		return nil, err
	}
	return func() { lock.Close() }, nil
}

// merge has the setting take what the operator set later in o, another
// machine's: whether it is on, the words with the repos, and how long a card
// waits, each on its own.
// It returns the setting as it is kept, and whether that is another one.
func (f File) merge(o Setting, now time.Time) (s Setting, changed bool, err error) {
	unlock, err := f.lock()
	if err != nil {
		return s, false, err
	}
	defer unlock()
	was, err := f.Read()
	if err != nil {
		return was, false, err
	}
	s = was
	// A setting from before switches had a time has 0 there. Of two such, off
	// holds.
	if o.SwitchedAtMs > s.SwitchedAtMs || (o.SwitchedAtMs == s.SwitchedAtMs && !o.never() && (was.never() || !o.On)) {
		s.On, s.SwitchedAtMs = o.On, o.SwitchedAtMs
	}
	if o.ChangedAtMs > s.ChangedAtMs {
		s.Instructions, s.MergeRepos, s.ChangedAtMs = o.Instructions, append([]string{}, o.MergeRepos...), o.ChangedAtMs
	}
	if o.WaitChangedAtMs > s.WaitChangedAtMs {
		// One out of bounds, as of a crook with others, keeps nothing else back.
		s.WaitSeconds, s.WaitChangedAtMs = min(max(o.WaitSeconds, 0), maxWait), o.WaitChangedAtMs
	}
	if err := s.check(); err != nil {
		return was, false, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	if s.On && s.Instructions == "" {
		return was, false, fmt.Errorf("%w: it is on with no instructions", ErrInvalid)
	}
	if was.same(s) && was.sameStamps(s) {
		return was, false, nil
	}
	return s, true, f.write(was, s, now, false)
}

// ErrInvalid is that a change makes no setting that can be.
var ErrInvalid = errors.New("the setting was not changed")
