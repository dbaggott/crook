package assistant

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"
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
	// askAgain is how often they are asked with no reason to. While something
	// may have been missed they are asked after firstAsk, and then after
	// longer and longer waits up to slowestAsk.
	askAgain   = 5 * time.Minute
	firstAsk   = 2 * time.Second
	slowestAsk = time.Minute
)

// Heard is what another machine said of the setting.
type Heard struct {
	// Setting is the one it has, having taken what was newer in this
	// machine's, and Sure whether it can have missed no change.
	Setting inbox.AssistantSetting
	Sure    bool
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
	// asked holds at most one pending request to ask the others now.
	asked chan struct{}
	// mu guards the file of attention.
	mu sync.Mutex
}

// NewSharing returns the sharing of the setting in f with others.
func NewSharing(f File, others Others, now func() time.Time, log *slog.Logger) *Sharing {
	return &Sharing{setting: f, others: others, now: now, log: log, asked: make(chan struct{}, 1)}
}

// attention is how far a machine kept up with what the operator sets, in a
// file of its own, so that a stopped server counts as one asleep.
type attention struct {
	// RanAtMs is when its server last kept that it runs.
	RanAtMs int64 `json:"ranAtMs"`
	// MissedAtMs is when it was last back from a gap, after which it has not
	// heard yet whether the setting changed meanwhile, or 0.
	MissedAtMs int64 `json:"missedAtMs"`
}

func (f File) attention() (a attention, err error) {
	err = statefile.Read(string(f)+".attention", &a)
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return a, err
}

// covers reports whether s holds although a may have missed a change: the
// operator turned the assistant on after the gap.
func (a attention) covers(s Setting) bool {
	return a.MissedAtMs == 0 || s.SwitchedAtMs >= a.MissedAtMs
}

// waiting is why the assistant does nothing while covers is false.
const waiting = "this machine was asleep or its server was stopped, and it has yet to hear from your other machines whether you changed the setting meanwhile. " +
	"It goes on once one answers, which takes a crook as new as this one there, or once you run crook assistant on here"

// attend keeps that the server runs, and returns whether it may have missed a
// change. It is what notices a gap, so it is asked before anything relies on
// there being none.
func (s *Sharing) attend() (attention, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.attendLocked()
}

func (s *Sharing) attendLocked() (attention, error) {
	a, err := s.setting.attention()
	if err != nil {
		// As one never kept, which is a gap.
		s.log.Warn("could not read when the assistant's server last ran", "error", err)
		a = attention{}
	}
	// By the wall clock, since the other one may stop while a machine sleeps.
	now := s.now().UnixMilli()
	since := time.Duration(now-a.RanAtMs) * time.Millisecond
	switch {
	case since.Abs() > maxGap:
		a.MissedAtMs = now
	case since.Abs() < mark:
		return a, nil
	}
	a.RanAtMs = now
	return a, statefile.Write(string(s.setting)+".attention", a)
}

// holds is why s can't be acted by for now, or nil.
func (s *Sharing) holds(set Setting) error {
	a, err := s.attend()
	if err != nil {
		return fmt.Errorf("whether this machine missed a change of the assistant's setting can't be kept: %w", err)
	}
	if !a.covers(set) {
		return errors.New(waiting)
	}
	return nil
}

// ask gives the others this machine's setting, and takes what is newer in
// theirs. After a gap, one of them that missed nothing is enough to know what
// changed, and so are all of them together.
func (s *Sharing) ask(ctx context.Context) {
	before, err := s.attend()
	if err != nil {
		s.log.Warn("could not keep that the assistant's server runs", "error", err)
		return
	}
	set, err := s.setting.Read()
	if err != nil {
		return // the autopilot logs it, and is off
	}
	ctx, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()
	heard, err := s.others.TellSetting(ctx, inbox.AssistantSetting(set))
	if err != nil {
		s.log.Warn("could not ask the other machines for the assistant's setting", "error", err)
		return
	}
	sure, all := false, true
	for _, h := range heard {
		if h.Err == nil {
			_, h.Err = s.take(h.Setting)
		}
		all = all && h.Err == nil
		sure = sure || (h.Err == nil && h.Sure)
	}
	if before.MissedAtMs == 0 || (!sure && !all) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// Not when it slept again since it asked.
	a, err := s.attendLocked()
	if err != nil || a.MissedAtMs != before.MissedAtMs {
		return
	}
	a.MissedAtMs = 0
	if err := statefile.Write(string(s.setting)+".attention", a); err != nil {
		s.log.Warn("could not keep that the other machines answered", "error", err)
	}
}

// take has this machine's setting take what is newer in o, another machine's.
func (s *Sharing) take(o inbox.AssistantSetting) (Setting, error) {
	set, changed, err := s.setting.merge(Setting(o))
	switch {
	case err != nil:
		s.log.Warn("could not take the assistant's setting from another machine", "error", err)
	case changed:
		s.log.Info("took the assistant's setting from another machine", "on", set.On, "mergeRepos", set.MergeRepos)
	}
	return set, err
}

// Receive takes what is newer in o, the setting of another machine that gives
// it, and returns this machine's, and whether it can have missed no change.
func (s *Sharing) Receive(o inbox.AssistantSetting) (inbox.AssistantSetting, bool, error) {
	set, err := s.take(o)
	if err != nil {
		return inbox.AssistantSetting{}, false, err
	}
	a, err := s.attend()
	if err != nil {
		return inbox.AssistantSetting{}, false, err
	}
	if a.MissedAtMs != 0 {
		// That machine is there to be asked.
		select {
		case s.asked <- struct{}{}:
		default:
		}
	}
	return inbox.AssistantSetting(set), a.MissedAtMs == 0, nil
}

// run asks the others whenever the setting here is another one, after each
// gap until it is known what was missed, and now and then, until ctx ends.
func (s *Sharing) run(ctx context.Context) {
	tick := time.NewTicker(readSetting)
	defer tick.Stop()
	var told Setting
	var missed, next int64
	pause := firstAsk
	for {
		a, _ := s.attend() // ask logs its error
		set, err := s.setting.Read()
		now := s.now().UnixMilli()
		if a.MissedAtMs != missed {
			if missed, pause = a.MissedAtMs, firstAsk; missed != 0 {
				next = now
			}
		}
		if (err == nil && !set.sameStamps(told)) || now >= next {
			s.ask(ctx)
			// What it took from one of them, the others are told next.
			told = set
			next = now + askAgain.Milliseconds()
			if missed != 0 {
				next = now + pause.Milliseconds()
				pause = min(2*pause, slowestAsk)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-s.asked:
			next = 0
		}
	}
}
