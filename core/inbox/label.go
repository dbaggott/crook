package inbox

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
)

// AskLabelKey is the terminal label a workflow writes its asks to.
const AskLabelKey = "inbox.ask"

// subjectURL is the schema's pattern for an ask's subject.
var subjectURL = regexp.MustCompile(`^https?://[^/]`)

// ParseAskLabel decodes and validates an `inbox.ask` value against
// protocol/ask-label.schema.json; the tests hold the two to the same cases.
func ParseAskLabel(value string) (AskLabel, error) {
	// The pointers tell a missing field from a zero one.
	var wire struct {
		Version *int       `json:"version"`
		Writer  string     `json:"writer"`
		Turn    *uint64    `json:"turn"`
		Asks    []LabelAsk `json:"asks"`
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
	if wire.Version == nil {
		return l, errors.New("version is missing")
	}
	if wire.Turn == nil {
		return l, errors.New("turn is missing")
	}
	l = AskLabel{Version: *wire.Version, Writer: wire.Writer, Turn: *wire.Turn, Asks: wire.Asks}
	if l.Version != ProtocolVersion {
		return l, fmt.Errorf("version %d, want %d", l.Version, ProtocolVersion)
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
