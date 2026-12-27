package assistant

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/statefile"
)

const (
	// maxGap is how long this machine's server may have been still, asleep or
	// not running, and not count as having missed what the operator set. mark
	// is how often it keeps that it runs.
	maxGap = time.Minute
	mark   = 10 * time.Second
	// askTimeout is how long the other machines get to answer.
	askTimeout = 5 * time.Second
	// askAgain is how often they are asked with no reason to. Until all have
	// answered they are asked after firstAsk, and then after longer and longer
	// waits up to slowestAsk.
	askAgain   = 5 * time.Minute
	firstAsk   = 2 * time.Second
	slowestAsk = time.Minute
)

// Heard is what another machine said of the setting.
type Heard struct {
	// Setting is the one it has, having taken what was newer in this machine's.
	Setting inbox.AssistantSetting
	// Err is why it gave no answer, or nil.
	Err error
}

// Others are the operator's other machines.
type Others interface {
	// TellSetting gives s to each of them, and returns what each said.
	TellSetting(ctx context.Context, s inbox.AssistantSetting) ([]Heard, error)
}

// Sharing keeps one machine's setting the same as on the operator's other
// machines, and knows whether it may have missed a change of it.
type Sharing struct {
	setting File
	others  Others
	now     func() time.Time
	log     *slog.Logger
}

// NewSharing returns the sharing of the setting in f with others.
func NewSharing(f File, others Others, now func() time.Time, log *slog.Logger) *Sharing {
	return &Sharing{setting: f, others: others, now: now, log: log}
}

// local is what a machine keeps of its setting for itself, by its own clock,
// in a file beside it, which the setting's lock guards too.
type local struct {
	// RanAtMs is when its server last kept that it runs, so that a stopped one
	// counts as one asleep.
	RanAtMs int64 `json:"ranAtMs"`
	// MissedAtMs is when it was last back from a gap, after which it has not
	// heard from all others yet whether the setting changed meanwhile, or 0.
	MissedAtMs int64 `json:"missedAtMs"`
	// WordsAtMs is since when it has the instructions and repos it has.
	WordsAtMs int64 `json:"wordsAtMs"`
}

// gap reports whether the server has been still for too long by now not to have
// missed what the operator set. It goes by the wall clock, since the other one
// may stop while a machine sleeps.
func (l local) gap(now time.Time) bool {
	return (time.Duration(now.UnixMilli()-l.RanAtMs) * time.Millisecond).Abs() > maxGap
}

func (f File) localPath() string { return string(f) + ".local" }

func (f File) local() (l local, err error) {
	err = statefile.Read(f.localPath(), &l)
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return l, err
}

// attend keeps that the server runs at now, and returns the machine's local
// state. It is what notices a gap, so it is asked before anything relies on
// there being none. It needs the lock.
func (f File) attend(now time.Time) (local, error) {
	l, err := f.local()
	if err != nil {
		// As one never kept, which is a gap.
		l = local{}
	}
	at := now.UnixMilli()
	switch {
	case l.gap(now):
		l.MissedAtMs = at
	case (time.Duration(at-l.RanAtMs) * time.Millisecond).Abs() < mark:
		return l, nil
	}
	l.RanAtMs = at
	return l, statefile.Write(f.localPath(), l)
}

func (s *Sharing) attend() (local, error) {
	unlock, err := s.setting.lock()
	if err != nil {
		return local{}, err
	}
	defer unlock()
	return s.setting.attend(s.now())
}

// waiting is why the assistant does nothing after a gap.
const waiting = "this machine was asleep or its server was stopped, and it has yet to hear from all your other machines whether you changed the setting meanwhile. " +
	"It goes on once they answer, which takes a crook as new as this one there, or once you run crook assistant on here"

// holds is why the setting can't be acted by for now, or nil.
func (s *Sharing) holds() error {
	l, err := s.attend()
	if err != nil {
		return fmt.Errorf("whether this machine missed a change of the assistant's setting can't be kept: %w", err)
	}
	if l.MissedAtMs != 0 {
		return errors.New(waiting)
	}
	return nil
}

// ask gives the others this machine's setting, takes what is newer in theirs,
// and reports whether all of them answered. Then nothing is missed any more.
func (s *Sharing) ask(ctx context.Context) bool {
	before, err := s.attend()
	if err != nil {
		s.log.Warn("could not keep that the assistant's server runs", "error", err)
		return false
	}
	set, err := s.setting.Read()
	if err != nil {
		return false // the autopilot logs it, and is off
	}
	ctx, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()
	heard, err := s.others.TellSetting(ctx, inbox.AssistantSetting(set))
	if err != nil {
		s.log.Warn("could not ask the other machines for the assistant's setting", "error", err)
		return false
	}
	all := true
	for _, h := range heard {
		if h.Err == nil {
			_, h.Err = s.Receive(h.Setting)
		}
		all = all && h.Err == nil
	}
	if all && before.MissedAtMs != 0 {
		if err := s.caughtUp(before); err != nil {
			s.log.Warn("could not keep that the other machines answered", "error", err)
			return false
		}
	}
	return all
}

// caughtUp keeps that nothing is missed any more, unless there was another gap
// since before.
func (s *Sharing) caughtUp(before local) error {
	unlock, err := s.setting.lock()
	if err != nil {
		return err
	}
	defer unlock()
	l, err := s.setting.attend(s.now())
	if err != nil || l.MissedAtMs != before.MissedAtMs {
		return err
	}
	l.MissedAtMs = 0
	return statefile.Write(s.setting.localPath(), l)
}

// Receive takes what is newer in o, the setting of another machine, and returns
// this machine's.
func (s *Sharing) Receive(o inbox.AssistantSetting) (inbox.AssistantSetting, error) {
	set, changed, err := s.setting.merge(Setting(o), s.now())
	switch {
	case err != nil:
		s.log.Warn("could not take the assistant's setting from another machine", "error", err)
	case changed:
		s.log.Info("took the assistant's setting from another machine", "on", set.On, "mergeRepos", set.MergeRepos)
	}
	return inbox.AssistantSetting(set), err
}

// run asks the others at each change of the setting here and after each gap,
// again until all have answered, and now and then, until ctx ends.
func (s *Sharing) run(ctx context.Context) {
	tick := time.NewTicker(readSetting)
	defer tick.Stop()
	var told Setting
	var missed, next int64
	pause := firstAsk
	for {
		l, _ := s.attend() // ask logs its error
		set, err := s.setting.Read()
		if (err == nil && !set.sameStamps(told)) || (l.MissedAtMs != 0 && l.MissedAtMs != missed) {
			next, pause = 0, firstAsk
		}
		if s.now().UnixMilli() >= next {
			// What it takes from one of them, the others are told next.
			told, missed = set, l.MissedAtMs
			wait := askAgain
			if !s.ask(ctx) {
				wait, pause = pause, min(2*pause, slowestAsk)
			}
			next = s.now().Add(wait).UnixMilli()
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
