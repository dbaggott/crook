package store

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
)

// EventKind is what an Event says of its decision.
type EventKind string

const (
	// EventAsked is that an agent put the decision to the operator, who may never
	// see it when their assistant settles it.
	EventAsked EventKind = "asked"
	// EventPressed is a button of its card that did what it does.
	EventPressed EventKind = "pressed"
	// EventAnswered is the answers a harness says its prompt got.
	EventAnswered EventKind = "answered"
	// EventSaid is that the operator said something to the agent while the
	// decision waited, which may or may not be about it.
	EventSaid EventKind = "said"
	// EventSettled is what became of a decision that `crook ask` put.
	EventSettled EventKind = "settled"
	// EventLeft is that the agent no longer asks it, with nothing said to it.
	EventLeft EventKind = "left"
	// EventReacted is a reaction of the operator to its card, which says
	// nothing of how it was decided.
	EventReacted EventKind = "reacted"
	// EventHeld is that the operator's assistant left the decision to them.
	EventHeld EventKind = "held"
)

// HeldFor is what had the assistant leave a decision to the operator.
type HeldFor string

const (
	// HeldByJudgment is that it is the operator's by their setting.
	HeldByJudgment HeldFor = "judgment"
	// HeldByFailure is that the assistant could not judge it yet.
	HeldByFailure HeldFor = "failure"
	// HeldHalfSent is that the agent may have got an answer, or not all of it.
	HeldHalfSent HeldFor = "half-sent"
)

// How a decision reached the operator.
const (
	FromTurn       = "turn"
	FromPrompt     = "prompt"
	FromPermission = "permission"
	FromAsk        = "crook ask"
	// FromStop is a turn that ended without saying what it needs, if anything.
	FromStop = "stop"
	// FromScreen is a prompt that crook knows only from a press on its card.
	FromScreen = "screen"
	// FromReaction is a card that the log knows only from a reaction to it.
	FromReaction = "reaction"
)

// LoggedAsk is one thing asked, as it was asked.
type LoggedAsk struct {
	Kind        string   `json:"kind"`
	Text        string   `json:"text"`
	Options     []string `json:"options,omitempty"`
	Recommended string   `json:"recommended,omitempty"`
	Subject     string   `json:"subject,omitempty"`
	Command     string   `json:"command,omitempty"`
}

// LoggedAnswer is the answer to the ask with the text Ask.
type LoggedAnswer struct {
	Ask  string `json:"ask"`
	Text string `json:"text"`
}

// Event is one thing crook saw of a decision that reached the operator. It
// holds only what was seen: what that makes of the decision is the reader's.
type Event struct {
	TimeMs int64 `json:"timeMs"`
	// Decision names the decision that the event is of.
	Decision string    `json:"decision"`
	Kind     EventKind `json:"event"`
	// From, Asker, Asks and Message are those of what was asked. Message is
	// what the agent said as it asked.
	From    string      `json:"from,omitempty"`
	Asker   *Asker      `json:"asker,omitempty"`
	Asks    []LoggedAsk `json:"asks,omitempty"`
	Message string      `json:"message,omitempty"`
	// Button is the pressed one's label, Result what the press said, and Merged
	// the URL of the pull request it merged.
	Button string `json:"button,omitempty"`
	Result string `json:"result,omitempty"`
	Merged string `json:"merged,omitempty"`
	// Sent is the text the press had for the agent, which its harness then
	// reports as Said once it came through.
	Sent string `json:"sent,omitempty"`
	// Answers are those given, and Said the operator's message, empty when the
	// writer did not tell it.
	Answers []LoggedAnswer `json:"answers,omitempty"`
	Said    string         `json:"said,omitempty"`
	// Card is the id of the card of a decision FromScreen, and of the card
	// reacted to. For what the assistant did, it is what the card is dismissed
	// as.
	Card string `json:"card,omitempty"`
	// Reaction is the id of one, and On whether it was set or taken back.
	Reaction string `json:"reaction,omitempty"`
	On       bool   `json:"on,omitempty"`
	// By is ByAssistant when the operator's assistant did this, and Why its
	// reason.
	By  string `json:"by,omitempty"`
	Why string `json:"why,omitempty"`
	// Held is why the assistant left the decision, for EventHeld.
	Held HeldFor `json:"held,omitempty"`
	// Suggested are the replies that its card then showed as the assistant's.
	Suggested []LoggedAnswer `json:"suggested,omitempty"`
	// Settlement is that of a settled one.
	Settlement *Settlement `json:"settlement,omitempty"`
}

// LogFile is the log of decisions, beside the records' folder, so that a line
// in it is no change of a record. Nothing drops a line of it.
func (s *Store) LogFile() string { return filepath.Join(filepath.Dir(s.dir), "decisions.jsonl") }

// Log adds events to the log of decisions. What asked or answered goes on
// whether or not that works, so a failure is only told to the program's log.
func (s *Store) Log(events ...Event) {
	if len(events) == 0 {
		return
	}
	if err := s.Append(events...); err != nil {
		slog.Warn("could not log a decision, which crook decisions will lack", "error", err)
	}
}

// Append adds events to the log of decisions, for a caller to whom it matters
// that they are kept.
func (s *Store) Append(events ...Event) error {
	var lines []byte
	for _, e := range events {
		line, err := json.Marshal(e)
		if err != nil {
			return err
		}
		lines = append(append(lines, line...), '\n')
	}
	if err := s.make(); err != nil {
		return err
	}
	f, err := os.OpenFile(s.LogFile(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	// One write, so that lines of other processes come before or after these.
	_, err = f.Write(lines)
	return errors.Join(err, f.Close())
}

// Events returns the log of decisions, in the order it was written, and how
// many of its lines can't be read.
func (s *Store) Events() (events []Event, damaged int, err error) {
	f, err := os.Open(s.LogFile())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	r := bufio.NewReader(f)
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 {
			var e Event
			if json.Unmarshal(line, &e) == nil && e.Decision != "" {
				events = append(events, e)
			} else {
				damaged++
			}
		}
		if errors.Is(err, io.EOF) {
			return events, damaged, nil
		}
		if err != nil {
			return nil, 0, err
		}
	}
}
