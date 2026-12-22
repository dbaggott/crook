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

// MaxTurn is the schema's maximum for turn, the largest integer a JSON reader
// that holds numbers as doubles keeps exactly.
const MaxTurn = 1<<53 - 1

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

// maxTime is the schema's maximum for time, as for turn.
const maxTime = 1<<53 - 1

// ParseLabel decodes and validates a `crook` value against
// protocol/label.schema.json; the tests hold the two to the same cases.
// A label of another version is a *VersionError.
func ParseLabel(value string) (Label, error) {
	var l Label
	// Before the fields are held to this version's, which another version's
	// need not have.
	if err := sameVersion(value); err != nil {
		return l, err
	}
	// number reads the raw fields; nil tells a missing one.
	var wire struct {
		Version json.RawMessage `json:"version"`
		Writer  string          `json:"writer"`
		Time    json.RawMessage `json:"time"`
		Pid     json.RawMessage `json:"pid"`
		Turn    json.RawMessage `json:"turn"`
		Ended   json.RawMessage `json:"ended"`
		Asks    []wireAsk       `json:"asks"`
		Prompt  json.RawMessage `json:"prompt"`
		Request json.RawMessage `json:"request"`
		Open    json.RawMessage `json:"open"`
	}
	if err := decode(value, &wire); err != nil {
		return l, err
	}
	pid, err := writtenFor(wire.Version, wire.Pid)
	if err != nil {
		return l, err
	}
	written, err := number("time", wire.Time)
	if err != nil {
		return l, err
	}
	if !written.IsInt() || written.Sign() <= 0 || written.Cmp(big.NewRat(maxTime, 1)) > 0 {
		return l, fmt.Errorf("time %s is not an integer from 1 to %d", wire.Time, maxTime)
	}
	turn, err := turnNumber("turn", wire.Turn)
	if err != nil {
		return l, err
	}
	if wire.Ended == nil {
		return l, errors.New("ended is missing")
	}
	var ended bool
	if err := json.Unmarshal(wire.Ended, &ended); err != nil || string(wire.Ended) == "null" {
		return l, fmt.Errorf("ended %s is not true or false", wire.Ended)
	}
	l = Label{Version: LabelVersion, Writer: wire.Writer, Time: written.Num().Int64(), Pid: pid, Turn: turn, Ended: ended}
	if l.Writer == "" {
		return l, errors.New("writer is empty")
	}
	if wire.Asks == nil {
		return l, errors.New("asks is missing")
	}
	if l.Asks, err = parseAsks("asks", wire.Asks); err != nil {
		return l, err
	}
	if wire.Request != nil {
		if !l.Ended || len(l.Asks) == 0 {
			return l, errors.New("request is on a label that is not ended with asks")
		}
		request, err := turnNumber("request", wire.Request)
		if err != nil {
			return l, err
		}
		l.Request = &request
	}
	if wire.Open != nil {
		if l.Ended {
			return l, errors.New("open is on an ended label")
		}
		open, err := parseOpen(wire.Open)
		if err != nil {
			return l, fmt.Errorf("open: %w", err)
		}
		l.Open = &open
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

// turnNumber reads a turn number, as turn and request hold one.
func turnNumber(field string, raw json.RawMessage) (uint64, error) {
	n, err := number(field, raw)
	if err != nil {
		return 0, err
	}
	if !n.IsInt() || n.Sign() < 0 || n.Cmp(big.NewRat(MaxTurn, 1)) > 0 {
		return 0, fmt.Errorf("%s %s is not an integer from 0 to %d", field, raw, MaxTurn)
	}
	return n.Num().Uint64(), nil
}

// parseAsks validates the asks of field, the label's or its open's.
func parseAsks(field string, wire []wireAsk) ([]LabelAsk, error) {
	asks := make([]LabelAsk, len(wire))
	for i, w := range wire {
		a := w.LabelAsk
		if w.ID != nil {
			if err := json.Unmarshal(w.ID, &a.ID); err != nil || string(w.ID) == "null" {
				return nil, fmt.Errorf("%s[%d]: id %s is not a string", field, i, w.ID)
			}
			if !labelID.MatchString(a.ID) {
				return nil, fmt.Errorf("%s[%d]: id %q does not match %s", field, i, a.ID, labelID)
			}
		}
		if w.Head != nil {
			if err := json.Unmarshal(w.Head, &a.Head); err != nil || string(w.Head) == "null" {
				return nil, fmt.Errorf("%s[%d]: head %s is not a string", field, i, w.Head)
			}
			if !headSHA.MatchString(a.Head) {
				return nil, fmt.Errorf("%s[%d]: head %q does not match %s", field, i, a.Head, headSHA)
			}
		}
		if w.Method != nil {
			if err := json.Unmarshal(w.Method, &a.Method); err != nil || !IsMethod(a.Method) {
				return nil, fmt.Errorf("%s[%d]: method %s is not squash, merge or rebase", field, i, w.Method)
			}
		}
		asks[i] = a
		switch a.Kind {
		case KindQuestion, KindCheck, KindMerge, KindDone, KindLimited:
		default:
			return nil, fmt.Errorf("%s[%d]: kind %q is not question, check, merge, done or limited", field, i, a.Kind)
		}
		if a.Text == "" {
			return nil, fmt.Errorf("%s[%d]: text is empty", field, i)
		}
		if a.Subject != "" && !subjectURL.MatchString(a.Subject) {
			return nil, fmt.Errorf("%s[%d]: subject %q is not an http(s) URL", field, i, a.Subject)
		}
	}
	return asks, nil
}

// parseOpen decodes and validates a started label's open.
func parseOpen(raw json.RawMessage) (Open, error) {
	var wire struct {
		Request json.RawMessage `json:"request"`
		Asks    []wireAsk       `json:"asks"`
	}
	var o Open
	if string(raw) == "null" {
		return o, errors.New("is null")
	}
	if err := decode(string(raw), &wire); err != nil {
		return o, err
	}
	request, err := turnNumber("request", wire.Request)
	if err != nil {
		return o, err
	}
	if len(wire.Asks) == 0 {
		return o, errors.New("asks is missing or empty")
	}
	asks, err := parseAsks("asks", wire.Asks)
	if err != nil {
		return o, err
	}
	return Open{Request: request, Asks: asks}, nil
}

// parsePrompt decodes and validates a label's prompt.
func parsePrompt(raw json.RawMessage) (Prompt, error) {
	// Nil tells a missing field.
	var wire struct {
		ID        string `json:"id"`
		Questions []struct {
			Text        string        `json:"text"`
			Header      *string       `json:"header"`
			Options     []*wireOption `json:"options"`
			MultiSelect *bool         `json:"multiSelect"`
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
		if w.Text == "" || w.Header == nil || w.Options == nil || w.MultiSelect == nil {
			return p, fmt.Errorf("questions[%d]: text, header, options or multiSelect is missing", i)
		}
		q := PromptQuestion{Text: w.Text, Header: *w.Header, Options: []Option{}, MultiSelect: *w.MultiSelect}
		for _, o := range w.Options {
			if o == nil || o.Label == "" {
				return p, fmt.Errorf("questions[%d]: an option has no label", i)
			}
			opt := Option{Label: o.Label}
			if o.Description != nil {
				if err := json.Unmarshal(o.Description, &opt.Description); err != nil || string(o.Description) == "null" {
					return p, fmt.Errorf("questions[%d]: description %s is not a string", i, o.Description)
				}
			}
			q.Options = append(q.Options, opt)
		}
		p.Questions = append(p.Questions, q)
	}
	return p, nil
}

// wireOption is a prompt's option as the label holds it. Its description is
// read raw, so that a null is refused rather than read as none.
type wireOption struct {
	Label       string          `json:"label"`
	Description json.RawMessage `json:"description"`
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

// VersionError is a label written for another version of the contract than
// LabelVersion, the one this crook reads.
type VersionError struct {
	// Version is the label's, and Writer its writer, when it names one.
	Version int64
	Writer  string
}

// Error says which side to update: the writer's hooks when they write an
// older version, and crook when they write a newer one.
func (e *VersionError) Error() string {
	hooks := "Its hooks"
	if e.Writer != "" {
		hooks += " (" + e.Writer + ")"
	}
	if e.Version < LabelVersion {
		return hooks + " write an older version of the crook contract than this crook reads: update them."
	}
	return hooks + " write a newer version of the crook contract than this crook reads: update crook on this machine with crook self-upgrade."
}

// sameVersion checks that value is a label of LabelVersion, as far as its
// version and writer can be read without its other fields. A version that is
// not a whole number is no other version's, and is left for ParseLabel to
// refuse.
func sameVersion(value string) error {
	var head struct {
		Version json.RawMessage `json:"version"`
		Writer  any             `json:"writer"`
	}
	if json.Unmarshal([]byte(value), &head) != nil || head.Version == nil {
		return nil
	}
	v, err := number("version", head.Version)
	if err != nil || !v.IsInt() || !v.Num().IsInt64() || v.Num().Int64() == LabelVersion {
		return nil
	}
	writer, _ := head.Writer.(string)
	return &VersionError{Version: v.Num().Int64(), Writer: writer}
}

// writtenFor checks a label's version, which must be LabelVersion, and
// returns the pid it was written for. A whole version that is not
// LabelVersion was refused already, by sameVersion.
func writtenFor(version, pid json.RawMessage) (int, error) {
	v, err := number("version", version)
	if err != nil {
		return 0, err
	}
	if v.Cmp(big.NewRat(LabelVersion, 1)) != 0 {
		return 0, fmt.Errorf("version %s is not %d", version, LabelVersion)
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

// wireAsk is an ask as the label holds it. Its id, head and method are read
// raw, so that a null or a number is refused rather than read as none.
type wireAsk struct {
	LabelAsk
	ID     json.RawMessage `json:"id"`
	Head   json.RawMessage `json:"head"`
	Method json.RawMessage `json:"method"`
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
