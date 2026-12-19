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

// LabelKey is the terminal label an agent's workflow writes the contract to.
const LabelKey = "crook"

// maxTurn is the schema's maximum for turn, the largest integer a JSON reader
// that holds numbers as doubles keeps exactly.
const maxTurn = 1<<53 - 1

// maxPid is the schema's maximum for pid, the largest process id Herdr
// reports (a 32-bit signed integer).
const maxPid = 1<<31 - 1

// subjectURL is the schema's pattern for an ask's subject.
var subjectURL = regexp.MustCompile(`^https?://[^/]`)

// labelID is the schema's pattern for the id a writer gives an ask or a
// prompt. It holds no `:`, which separates the parts of an item id
// (ParseItemID).
var labelID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// headSHA is the schema's pattern for an ask's head.
var headSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)

// ParseLabel decodes and validates a `crook` value against
// protocol/label.schema.json; the tests hold the two to the same cases.
func ParseLabel(value string) (Label, error) {
	// number reads the raw fields; nil tells a missing one.
	var wire struct {
		Version json.RawMessage `json:"version"`
		Writer  string          `json:"writer"`
		Pid     json.RawMessage `json:"pid"`
		Turn    json.RawMessage `json:"turn"`
		Ended   json.RawMessage `json:"ended"`
		Asks    []wireAsk       `json:"asks"`
		Prompt  json.RawMessage `json:"prompt"`
	}
	var l Label
	if err := decode(value, &wire); err != nil {
		return l, err
	}
	pid, err := writtenFor(wire.Version, wire.Pid)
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
	l = Label{Version: LabelVersion, Writer: wire.Writer, Pid: pid, Turn: turn.Num().Uint64(), Ended: ended}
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
		case KindQuestion, KindCheck, KindMerge, KindDone, KindLimited:
		default:
			return l, fmt.Errorf("asks[%d]: kind %q is not question, check, merge, done or limited", i, a.Kind)
		}
		if a.Text == "" {
			return l, fmt.Errorf("asks[%d]: text is empty", i)
		}
		if a.Subject != "" && !subjectURL.MatchString(a.Subject) {
			return l, fmt.Errorf("asks[%d]: subject %q is not an http(s) URL", i, a.Subject)
		}
	}
	if wire.Prompt != nil {
		p, err := parsePrompt(wire.Prompt)
		if err != nil {
			return l, fmt.Errorf("prompt: %w", err)
		}
		l.Prompt = &p
	}
	return l, nil
}

// parsePrompt decodes and validates a label's prompt.
func parsePrompt(raw json.RawMessage) (Prompt, error) {
	// Nil tells a missing field.
	var wire struct {
		ID        string `json:"id"`
		Questions []struct {
			Text        string    `json:"text"`
			Header      *string   `json:"header"`
			Options     []*string `json:"options"`
			MultiSelect *bool     `json:"multiSelect"`
			Preview     *bool     `json:"preview"`
		} `json:"questions"`
	}
	var p Prompt
	if string(raw) == "null" {
		return p, errors.New("is null")
	}
	if err := decode(string(raw), &wire); err != nil {
		return p, err
	}
	if !labelID.MatchString(wire.ID) {
		return p, fmt.Errorf("id %q does not match %s", wire.ID, labelID)
	}
	if len(wire.Questions) == 0 {
		return p, errors.New("questions is missing or empty")
	}
	p.ID = wire.ID
	for i, w := range wire.Questions {
		if w.Text == "" || w.Header == nil || w.Options == nil || w.MultiSelect == nil || w.Preview == nil {
			return p, fmt.Errorf("questions[%d]: text, header, options, multiSelect or preview is missing", i)
		}
		q := PromptQuestion{Text: w.Text, Header: *w.Header, Options: []string{}, MultiSelect: *w.MultiSelect, Preview: *w.Preview}
		for _, o := range w.Options {
			if o == nil || *o == "" {
				return p, fmt.Errorf("questions[%d]: an option is empty", i)
			}
			q.Options = append(q.Options, *o)
		}
		p.Questions = append(p.Questions, q)
	}
	return p, nil
}

// decode decodes a JSON object into wire, with no field left over.
func decode(value string, wire any) error {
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

// writtenFor checks a label's version, which must be LabelVersion, and
// returns the pid it was written for.
func writtenFor(version, pid json.RawMessage) (int, error) {
	v, err := number("version", version)
	if err != nil {
		return 0, err
	}
	if v.Cmp(big.NewRat(LabelVersion, 1)) != 0 {
		return 0, fmt.Errorf("version %s, want %d", version, LabelVersion)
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
