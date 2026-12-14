package inbox

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"regexp"
)

// AskLabelKey is the terminal label a workflow writes its asks to.
const AskLabelKey = "inbox.ask"

// maxTurn is the schema's maximum for turn, the largest integer a JSON reader
// that holds numbers as doubles keeps exactly.
const maxTurn = 1<<53 - 1

// subjectURL is the schema's pattern for an ask's subject.
var subjectURL = regexp.MustCompile(`^https?://[^/]`)

// ParseAskLabel decodes and validates an `inbox.ask` value against
// protocol/ask-label.schema.json; the tests hold the two to the same cases.
func ParseAskLabel(value string) (AskLabel, error) {
	// number reads the raw fields; nil tells a missing one.
	var wire struct {
		Version json.RawMessage `json:"version"`
		Writer  string          `json:"writer"`
		Turn    json.RawMessage `json:"turn"`
		Ended   json.RawMessage `json:"ended"`
		Asks    []LabelAsk      `json:"asks"`
	}
	var l AskLabel
	dec := json.NewDecoder(bytes.NewReader([]byte(value)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&wire); err != nil {
		return l, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return l, errors.New("trailing data after the JSON object")
	}
	version, err := number("version", wire.Version)
	if err != nil {
		return l, err
	}
	if version.Cmp(big.NewRat(ProtocolVersion, 1)) != 0 {
		return l, fmt.Errorf("version %s, want %d", wire.Version, ProtocolVersion)
	}
	turn, err := number("turn", wire.Turn)
	if err != nil {
		return l, err
	}
	if !turn.IsInt() || turn.Sign() < 0 || turn.Cmp(big.NewRat(maxTurn, 1)) > 0 {
		return l, fmt.Errorf("turn %s is not an integer from 0 to %d", wire.Turn, maxTurn)
	}
	l = AskLabel{Version: ProtocolVersion, Writer: wire.Writer, Turn: turn.Num().Uint64(), Asks: wire.Asks}
	if wire.Ended != nil {
		var ended bool
		if err := json.Unmarshal(wire.Ended, &ended); err != nil || string(wire.Ended) == "null" {
			return l, fmt.Errorf("ended %s is not true or false", wire.Ended)
		}
		l.Ended = &ended
	}
	if l.Writer == "" {
		return l, errors.New("writer is empty")
	}
	if l.Asks == nil {
		return l, errors.New("asks is missing")
	}
	for i, a := range l.Asks {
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
