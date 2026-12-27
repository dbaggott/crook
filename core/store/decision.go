package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Decision is one choice that an agent put to the operator. It belongs to no
// process, and stays when the agent that asked has ended.
type Decision struct {
	// ID names it: when it was asked, in Unix milliseconds, or the next one
	// free.
	ID       string `json:"id"`
	Question string `json:"question"`
	// About is the piece of work it is about, a URL or a few words.
	About   string   `json:"about"`
	Options []string `json:"options,omitempty"`
	// Recommended is the answer the agent recommends, if any, and GoingAhead
	// whether it acts on that until it is told otherwise, rather than wait.
	Recommended string `json:"recommended,omitempty"`
	GoingAhead  bool   `json:"goingAhead,omitempty"`
	// ExpiresAtMs is when it expires unanswered, or 0 for never.
	ExpiresAtMs int64 `json:"expiresAtMs,omitempty"`
	// WaitsUntilMs is when it is shown at the latest, having waited for the
	// operator's assistant, or 0 when it waits no longer.
	WaitsUntilMs int64 `json:"waitsUntilMs,omitempty"`
	// Suggested are the replies that the assistant suggested as it left it,
	// which only OpenDecisions reads.
	Suggested []string `json:"-"`
	Asker     Asker    `json:"asker"`
	// Settlement is empty but for its State while the decision is open.
	Settlement
}

// Asker is the agent that asked, as it was then, with an empty Agent when
// crook does not know it.
type Asker struct {
	Agent       string `json:"agent,omitempty"`
	Pid         int    `json:"pid"`
	Integration string `json:"integration,omitempty"`
	Title       string `json:"title,omitempty"`
	Harness     string `json:"harness,omitempty"`
	Folder      string `json:"folder,omitempty"`
}

// DecisionState is whether a decision is settled, and how.
type DecisionState string

const (
	Unsettled DecisionState = "open"
	Answered  DecisionState = "answered"
	Withdrawn DecisionState = "withdrawn"
	Expired   DecisionState = "expired"
)

// Who settles a decision, besides an agent, which is given by its name.
const (
	ByOperator = "operator"
	ByTime     = "time"
	// ByAssistant is the operator's assistant, which answers while they are
	// away.
	ByAssistant = "assistant"
	// ByUnknownAgent is an agent that crook does not know.
	ByUnknownAgent = "agent"
)

// Settlement is what became of a decision.
type Settlement struct {
	State DecisionState `json:"state"`
	// Answer is the label of an option or other words, of an Answered one.
	Answer    string `json:"answer,omitempty"`
	SettledBy string `json:"settledBy,omitempty"`
	// Why is the assistant's reason, of one it settled.
	Why         string `json:"why,omitempty"`
	SettledAtMs int64  `json:"settledAtMs,omitempty"`
}

// ErrSettled is why a decision that is settled can't be settled again.
var ErrSettled = errors.New("the decision is settled already")

// errNotJSON is why a file that can be read holds nothing crook wrote.
var errNotJSON = errors.New("its file is damaged")

// ErrNoDecision is why an id gives no decision.
var ErrNoDecision = errors.New("there is none, or it was settled long ago")

// settledKept is how long a settled decision stays for an agent to read.
const settledKept = 30 * 24 * time.Hour

// A decision is a file that is written once, and its settlement another, so
// that the first to settle it wins without a lock. A third, a leaving, says that
// it waits for the assistant no longer. No agent's name begins as
// theirs do, so they are no records.
const (
	decisionPrefix = "decision-"
	settledSuffix  = ".settled" + suffix
	leftSuffix     = ".left" + suffix
)

var decisionID = regexp.MustCompile(`^[0-9]{1,18}$`)

func (s *Store) decisionFile(id string) string {
	return filepath.Join(s.dir, decisionPrefix+id+suffix)
}

func (s *Store) settledFile(id string) string {
	return filepath.Join(s.dir, decisionPrefix+id+settledSuffix)
}

func (s *Store) leftFile(id string) string {
	return filepath.Join(s.dir, decisionPrefix+id+leftSuffix)
}

// leaving is what the assistant left of a decision.
type leaving struct {
	Suggested []string `json:"suggested,omitempty"`
}

// EndWait keeps that the decision with id waits for the assistant no longer,
// which suggested these replies to it, and reports whether it waited until now.
func (s *Store) EndWait(id string, suggested []string) (ended bool, err error) {
	err = s.create(s.leftFile(id), leaving{suggested})
	if errors.Is(err, fs.ErrExist) {
		return false, nil
	}
	return err == nil, err
}

// create writes v as the file at path, whole, and fails with fs.ErrExist when
// there is one.
func (s *Store) create(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := s.make(); err != nil {
		return err
	}
	// CreateTemp's file is readable by its user only.
	f, err := os.CreateTemp(s.aside, decisionPrefix+"*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(append(data, '\n'))
	// Synced, so that a power loss leaves no file without its content.
	if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Link(f.Name(), path)
}

// Ask keeps d as an open decision, and returns the id it gives it.
func (s *Store) Ask(d Decision, now time.Time) (string, error) {
	d.Settlement = Settlement{State: Unsettled}
	for n := now.UnixMilli(); ; n++ {
		d.ID = fmt.Sprint(n)
		err := s.create(s.decisionFile(d.ID), d)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err == nil {
			s.Log(d.asked(now))
		}
		return d.ID, err
	}
}

// LogName is what the log of decisions calls the decision with id.
func LogName(id string) string { return decisionPrefix + id }

// asked is d as the log of decisions has it.
func (d Decision) asked(now time.Time) Event {
	return Event{
		TimeMs: now.UnixMilli(), Decision: LogName(d.ID), Kind: EventAsked, From: FromAsk, Asker: &d.Asker,
		Asks: []LoggedAsk{{Kind: "question", Text: d.Question, Options: d.Options, Recommended: d.Recommended, Subject: d.About}},
	}
}

// expired is whether the time of d, if it has one, is up.
func (d Decision) expired(now time.Time) bool {
	return d.ExpiresAtMs != 0 && now.UnixMilli() >= d.ExpiresAtMs
}

// decisionIn returns the id of the decision whose file with the given ending is
// called name, or false for any other file.
func decisionIn(name, ending string) (string, bool) {
	id, ok := strings.CutPrefix(name, decisionPrefix)
	id, ends := strings.CutSuffix(id, ending)
	return id, ok && ends && decisionID.MatchString(id)
}

// Settle settles the decision with id, unless it is settled, which fails with
// ErrSettled.
func (s *Store) Settle(id string, as Settlement, now time.Time) error {
	d, err := s.Decision(id, now)
	if err != nil {
		return err
	}
	if d.State != Unsettled {
		return ErrSettled
	}
	return s.settle(id, as, now)
}

func (s *Store) settle(id string, as Settlement, now time.Time) error {
	as.SettledAtMs = now.UnixMilli()
	err := s.create(s.settledFile(id), as)
	if errors.Is(err, fs.ErrExist) {
		return ErrSettled
	}
	if err == nil {
		s.Log(Event{TimeMs: as.SettledAtMs, Decision: LogName(id), Kind: EventSettled, Settlement: &as})
	}
	return err
}

// Decision returns the decision with id, which it settles as expired once its
// time is up.
func (s *Store) Decision(id string, now time.Time) (Decision, error) {
	var d Decision
	if !decisionID.MatchString(id) {
		return d, fmt.Errorf("%q is not a decision's id", id)
	}
	if err := readJSON(s.decisionFile(id), &d); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			err = ErrNoDecision
		}
		return d, fmt.Errorf("decision %s: %w", id, err)
	}
	err := readJSON(s.settledFile(id), &d.Settlement)
	if errors.Is(err, fs.ErrNotExist) {
		if !d.expired(now) {
			return d, nil
		}
		if err = s.settle(id, Settlement{State: Expired, SettledBy: ByTime}, now); err == nil || errors.Is(err, ErrSettled) {
			err = readJSON(s.settledFile(id), &d.Settlement)
		}
	}
	if err != nil {
		return d, fmt.Errorf("decision %s: %w", id, err)
	}
	return d, nil
}

// OpenDecisions returns the decisions that are open, oldest first, and why any
// other can't be read, but for one whose file holds none: that stays so, and
// only who waits on it is told. The names of the files alone say which are open.
// It settles those whose time is up, and drops those settled long ago.
func (s *Store) OpenDecisions(now time.Time) (open []Decision, unread []error, err error) {
	s.asking.Lock()
	defer s.asking.Unlock()
	entries, err := os.ReadDir(s.dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, nil, err
	}
	settled, left := map[string]fs.DirEntry{}, map[string]bool{}
	for _, e := range entries {
		if id, ok := decisionIn(e.Name(), leftSuffix); ok {
			left[id] = true
		}
		if id, ok := decisionIn(e.Name(), settledSuffix); ok {
			settled[id] = e
		}
	}
	asked := map[string]Decision{}
	for _, e := range entries {
		id, ok := decisionIn(e.Name(), suffix)
		if !ok {
			continue
		}
		if as := settled[id]; as != nil {
			// The settlement last: without it the decision would be open again.
			// What can't be removed is no open decision either way.
			if info, err := as.Info(); err == nil && now.Sub(info.ModTime()) > settledKept && os.Remove(s.decisionFile(id)) == nil {
				_ = os.Remove(s.settledFile(id))
				_ = os.Remove(s.leftFile(id))
			}
			continue
		}
		d, known := s.asked[id]
		if !known {
			err := readJSON(s.decisionFile(id), &d)
			if errors.Is(err, errNotJSON) || errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				unread = append(unread, fmt.Errorf("decision %s: %w", id, err))
				continue
			}
		}
		asked[id] = d
		if d.expired(now) {
			// One that can't be settled is tried again, and is open no longer.
			_ = s.settle(id, Settlement{State: Expired, SettledBy: ByTime}, now)
			continue
		}
		if left[id] {
			d.WaitsUntilMs = 0
			var l leaving
			// Without its suggestions it can be answered all the same.
			_ = readJSON(s.leftFile(id), &l)
			d.Suggested = l.Suggested
		}
		open = append(open, d)
	}
	s.asked = asked
	slices.SortFunc(open, func(a, b Decision) int {
		if len(a.ID) != len(b.ID) {
			return len(a.ID) - len(b.ID)
		}
		return strings.Compare(a.ID, b.ID)
	})
	return open, unread, nil
}

func readJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("%w: %w", errNotJSON, err)
	}
	return nil
}
