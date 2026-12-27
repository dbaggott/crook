package assistant

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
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

// Check returns why s can't be a setting, or nil.
func (s Setting) Check() error {
	if s.On && strings.TrimSpace(s.Instructions) == "" {
		return errors.New("say what the assistant may answer for you before you turn it on")
	}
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
	return s.On == o.On && s.Instructions == o.Instructions && slices.Equal(s.MergeRepos, o.MergeRepos)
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

// Write makes s the setting, changed now, and returns it as it is kept. One
// that changes nothing keeps its time, as each change has every card judged
// again.
func (f File) Write(s Setting, now time.Time) (Setting, error) {
	s.Instructions = strings.TrimSpace(s.Instructions)
	s.MergeRepos = append([]string{}, s.MergeRepos...)
	if err := s.Check(); err != nil {
		return s, err
	}
	// One that can't be read is replaced.
	if was, err := f.Read(); err == nil && was.same(s) && was.ChangedAtMs != 0 {
		return was, nil
	}
	s.ChangedAtMs = now.UnixMilli()
	return s, statefile.Write(string(f), s)
}
