package assistant

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// claudePrompt tells Claude how to judge a card.
//
//go:embed judge.md
var claudePrompt string

// claudeModel is the one that judges.
const claudeModel = "opus"

// verdictSchema has Claude Code hold Claude to a Verdict's form.
const verdictSchema = `{"type":"object","additionalProperties":false,"required":["do","why"],"properties":{` +
	`"do":{"enum":["answer","merge","clarify","leave"]},` +
	`"answers":{"type":"array","items":{"type":"object","additionalProperties":false,"required":["ask","text"],"properties":{"ask":{"type":"string"},"text":{"type":"string"}}}},` +
	`"suggestions":{"type":"array","items":{"type":"object","additionalProperties":false,"required":["ask","text"],"properties":{"ask":{"type":"string"},"text":{"type":"string"}}}},` +
	`"text":{"type":"string"},"why":{"type":"string"}}}`

// Claude is the assistant that crook ships, `crook judge`: it has Claude
// Code judge the request on in, with no tools and none of the operator's own
// settings, and writes the verdict to out.
func Claude(ctx context.Context, in io.Reader, out io.Writer) error {
	request, err := io.ReadAll(in)
	if err != nil {
		return err
	}
	if !json.Valid(request) {
		return errors.New("standard input is no request")
	}
	printed, err := output(ctx, false, request, "claude", "-p", "--safe-mode", "--tools", "", "--strict-mcp-config", "--no-session-persistence",
		"--model", claudeModel, "--system-prompt", claudePrompt, "--output-format", "json", "--json-schema", verdictSchema)
	var answer struct {
		Failed  bool            `json:"is_error"`
		Result  string          `json:"result"`
		Verdict json.RawMessage `json:"structured_output"`
	}
	unread := json.Unmarshal(printed, &answer)
	switch {
	case unread == nil && answer.Failed:
		// Such as that it is not logged in, or has reached its usage limit.
		return fmt.Errorf("Claude Code says: %s", answer.Result)
	case err != nil:
		return err
	case unread != nil:
		return fmt.Errorf("Claude Code printed something else than its answer: %w", unread)
	case len(answer.Verdict) == 0:
		return fmt.Errorf("Claude gave no verdict: %s", answer.Result)
	}
	_, err = fmt.Fprintf(out, "%s\n", answer.Verdict)
	return err
}
