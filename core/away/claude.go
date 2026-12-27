package away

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
	`"text":{"type":"string"},"why":{"type":"string"}}}`

// Claude is the assistant that crook ships, `crook assistant`: it has Claude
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
	if err != nil {
		return err
	}
	var answer struct {
		Failed  bool            `json:"is_error"`
		Result  string          `json:"result"`
		Verdict json.RawMessage `json:"structured_output"`
	}
	if err := json.Unmarshal(printed, &answer); err != nil {
		return fmt.Errorf("claude printed something else than its answer: %w", err)
	}
	if answer.Failed || len(answer.Verdict) == 0 {
		return fmt.Errorf("claude gave no verdict: %s", answer.Result)
	}
	_, err = fmt.Fprintf(out, "%s\n", answer.Verdict)
	return err
}
