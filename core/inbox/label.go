package inbox

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"regexp"
	"strings"
)

// AskLabelKey is the terminal label a workflow writes its asks to.
const AskLabelKey = "inbox.ask"

// maxTurn is the schema's maximum for turn, the largest integer a JSON reader
// that holds numbers as doubles keeps exactly.
const maxTurn = 1<<53 - 1

// maxPid is the schema's maximum for pid, the largest process id Herdr
// reports (a 32-bit signed integer).
const maxPid = 1<<31 - 1

// subjectURL is the schema's pattern for an ask's subject.
var subjectURL = regexp.MustCompile(`^https?://[^/]`)

// labelID is the schemas' pattern for the id a writer gives an ask or a
// prompt. It holds no `:`, which separates the parts of an item id
// (ParseItemID).
var labelID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// headSHA is the ask-label schema's pattern for an ask's head.
var headSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)

// ParseAskLabel decodes and validates an `inbox.ask` value against
// protocol/ask-label.schema.json; the tests hold the two to the same cases.
func ParseAskLabel(value string) (AskLabel, error) {
	// number reads the raw fields; nil tells a missing one.
	var wire struct {
		Version json.RawMessage `json:"version"`
		Writer  string          `json:"writer"`
		Pid     json.RawMessage `json:"pid"`
		Turn    json.RawMessage `json:"turn"`
		Ended   json.RawMessage `json:"ended"`
		Asks    []wireAsk       `json:"asks"`
	}
	var l AskLabel
	if err := decodeLabel(value, &wire); err != nil {
		return l, err
	}
	pid, err := writtenFor(AskLabelVersion, wire.Version, wire.Pid)
	if err != nil {
		return l, err
	}
	turn, err := number("turn", wire.Turn)
	if err != nil {
		return l, err
	}
	if !turn.IsInt() || turn.Sign() < 0 || turn.Cmp(big.NewRat(maxTurn, 1)) > 0 {
		return l, fmt.Errorf("turn %s is not an integer from 0 to %d", wire.Turn, maxTurn)
	}
	if wire.Ended == nil {
		return l, errors.New("ended is missing")
	}
	var ended bool
	if err := json.Unmarshal(wire.Ended, &ended); err != nil || string(wire.Ended) == "null" {
		return l, fmt.Errorf("ended %s is not true or false", wire.Ended)
	}
	l = AskLabel{Version: AskLabelVersion, Writer: wire.Writer, Pid: pid, Turn: turn.Num().Uint64(), Ended: ended}
	if l.Writer == "" {
		return l, errors.New("writer is empty")
	}
	if wire.Asks == nil {
		return l, errors.New("asks is missing")
	}
	l.Asks = make([]LabelAsk, len(wire.Asks))
	for i, w := range wire.Asks {
		a := w.LabelAsk
		if w.ID != nil {
			if err := json.Unmarshal(w.ID, &a.ID); err != nil || string(w.ID) == "null" {
				return l, fmt.Errorf("asks[%d]: id %s is not a string", i, w.ID)
			}
			if !labelID.MatchString(a.ID) {
				return l, fmt.Errorf("asks[%d]: id %q does not match %s", i, a.ID, labelID)
			}
		}
		if w.Head != nil {
			if err := json.Unmarshal(w.Head, &a.Head); err != nil || string(w.Head) == "null" {
				return l, fmt.Errorf("asks[%d]: head %s is not a string", i, w.Head)
			}
			if !headSHA.MatchString(a.Head) {
				return l, fmt.Errorf("asks[%d]: head %q does not match %s", i, a.Head, headSHA)
			}
		}
		l.Asks[i] = a
		switch a.Kind {
		case KindQuestion, KindCheck, KindMerge:
		default:
			return l, fmt.Errorf("asks[%d]: kind %q is not question, check or merge", i, a.Kind)
		}
		if a.Text == "" {
			return l, fmt.Errorf("asks[%d]: text is empty", i)
		}
		if a.Subject != "" && !subjectURL.MatchString(a.Subject) {
			return l, fmt.Errorf("asks[%d]: subject %q is not an http(s) URL", i, a.Subject)
		}
	}
	return l, nil
}

// decodeLabel decodes a label's value into wire, with no field left over.
func decodeLabel(value string, wire any) error {
	dec := json.NewDecoder(strings.NewReader(value))
	dec.DisallowUnknownFields()
	if err := dec.Decode(wire); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("trailing data after the JSON object")
	}
	return nil
}

// writtenFor checks a label's version, which must be want, and returns the pid
// it was written for.
func writtenFor(want int, version, pid json.RawMessage) (int, error) {
	v, err := number("version", version)
	if err != nil {
		return 0, err
	}
	if v.Cmp(big.NewRat(int64(want), 1)) != 0 {
		return 0, fmt.Errorf("version %s, want %d", version, want)
	}
	p, err := number("pid", pid)
	if err != nil {
		return 0, err
	}
	if !p.IsInt() || p.Sign() <= 0 || p.Cmp(big.NewRat(maxPid, 1)) > 0 {
		return 0, fmt.Errorf("pid %s is not an integer from 1 to %d", pid, maxPid)
	}
	return int(p.Num().Int64()), nil
}

// wireAsk is an ask as the label holds it. Its id and head are read raw, so
// that a null or a number is refused rather than read as none.
type wireAsk struct {
	LabelAsk
	ID   json.RawMessage `json:"id"`
	Head json.RawMessage `json:"head"`
}

// number reads the JSON number raw holds by value, as the schema's validator
// does, so that 3, 3.0 and 3e0 are one number.
func number(field string, raw json.RawMessage) (*big.Rat, error) {
	if raw == nil {
		return nil, fmt.Errorf("%s is missing", field)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("%s: %w", field, err)
	}
	n, ok := v.(json.Number)
	if !ok {
		return nil, fmt.Errorf("%s is not a number", field)
	}
	r, ok := new(big.Rat).SetString(n.String())
	if !ok {
		return nil, fmt.Errorf("%s %s is out of range", field, n)
	}
	return r, nil
}
