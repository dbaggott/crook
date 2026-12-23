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
	Asker       Asker `json:"asker"`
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
	// ByUnknownAgent is an agent that crook does not know.
	ByUnknownAgent = "agent"
)

// Settlement is what became of a decision.
type Settlement struct {
	State DecisionState `json:"state"`
	// Answer is the operator's, the label of an option or their own words, of
	// an Answered one.
	Answer      string `json:"answer,omitempty"`
	SettledBy   string `json:"settledBy,omitempty"`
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
// that the first to settle it wins without a lock. No agent's name begins as
// theirs do, so they are no records.
const (
	decisionPrefix = "decision-"
	settledSuffix  = ".settled" + suffix
)

var decisionID = regexp.MustCompile(`^[0-9]{1,18}$`)

func (s *Store) decisionFile(id string) string {
	return filepath.Join(s.dir, decisionPrefix+id+suffix)
}

func (s *Store) settledFile(id string) string {
	return filepath.Join(s.dir, decisionPrefix+id+settledSuffix)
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
		if err := s.create(s.decisionFile(d.ID), d); !errors.Is(err, fs.ErrExist) {
			return d.ID, err
		}
	}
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
		if d.ExpiresAtMs == 0 || now.UnixMilli() < d.ExpiresAtMs {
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

// OpenDecisions returns the decisions that are open, oldest first, and by id,
// why any other can't be read, but for one whose file holds none: that stays
// so, and only who waits on it is told. It settles those whose time is up, and
// drops those settled long ago.
func (s *Store) OpenDecisions(now time.Time) (open []Decision, unread map[string]error, err error) {
	entries, err := os.ReadDir(s.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	unread = map[string]error{}
	for _, e := range entries {
		id, ok := strings.CutPrefix(e.Name(), decisionPrefix)
		id, isFile := strings.CutSuffix(id, suffix)
		if !ok || !isFile || !decisionID.MatchString(id) {
			continue
		}
		d, err := s.Decision(id, now)
		switch {
		case errors.Is(err, errNotJSON), errors.Is(err, ErrNoDecision):
		case err != nil:
			unread[id] = err
		case d.State == Unsettled:
			open = append(open, d)
		case now.Sub(time.UnixMilli(d.SettledAtMs)) > settledKept:
			// The settlement last: without it the decision would be open again.
			// What can't be removed is no open decision either way.
			if os.Remove(s.decisionFile(id)) == nil {
				_ = os.Remove(s.settledFile(id))
			}
		}
	}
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
