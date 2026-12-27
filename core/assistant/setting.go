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

func (s Setting) allowsMerge(repo string) bool {
	return slices.ContainsFunc(s.MergeRepos, func(r string) bool { return strings.EqualFold(r, repo) })
}

// File is the path of the file that keeps a machine's Setting.
type File string

// Read returns the setting, which is off where none was ever made.
func (f File) Read() (Setting, error) {
	s := Setting{MergeRepos: []string{}}
	err := statefile.Read(string(f), &s)
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	if err != nil {
		return Setting{MergeRepos: []string{}}, err
	}
	return s, nil
}

// Change changes what c has of the setting, now, and returns it as it is kept,
// or an error of ErrInvalid when c makes none that can be.
func (f File) Change(c inbox.AssistantRequest, now time.Time) (s Setting, err error) {
	if err := os.MkdirAll(filepath.Dir(string(f)), 0o700); err != nil {
		return s, err
	}
	// Two changes at once, of this process or another, both hold.
	lock, err := os.OpenFile(string(f)+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return s, err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return s, err
	}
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
	err = s.check()
	// Also while it is off, so that a change made on several machines is refused
	// by all of them or by none.
	if s.Instructions == "" && (s.On || c.Instructions != nil) {
		err = errors.New("say what the assistant may answer for you")
	}
	if err != nil {
		return was, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	if unread == nil && was.same(s) {
		return was, nil
	}
	if !was.sameWords(s) {
		s.ChangedAtMs = now.UnixMilli()
	}
	return s, statefile.Write(string(f), s)
}

// ErrInvalid is that a change makes no setting that can be.
var ErrInvalid = errors.New("the setting was not changed")
