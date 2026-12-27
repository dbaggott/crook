package away

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"syscall"
	"time"

	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/writer"
)

// Version is that of the request and the verdict: protocol/assistant.md.
const Version = 1

// What a verdict has crook do.
const (
	DoAnswer  = "answer"
	DoMerge   = "merge"
	DoClarify = "clarify"
	DoLeave   = "leave"
)

// Request is what the assistant gets on its standard input: one card, and the
// operator's limits.
type Request struct {
	Version int `json:"version"`
	// Words are the operator's, on what is fine without them.
	Words string `json:"words"`
	// MergeRepos are those the operator allowed merges in.
	MergeRepos []string `json:"mergeRepos"`
	// May are the verdicts that crook would carry out for this card.
	May  []string `json:"may"`
	Card Card     `json:"card"`
	// Clarified is what the assistant last asked this agent to make clear, if
	// it did.
	Clarified string `json:"clarified,omitempty"`
}

// Card is a card as the assistant sees it.
type Card struct {
	Title  string `json:"title,omitempty"`
	Folder string `json:"folder,omitempty"`
	Asks   []Ask  `json:"asks"`
	// Context is what the agent said before it asked.
	Context string `json:"context,omitempty"`
}

// Ask is one thing the agent asks. Its words, and the facts, are data.
type Ask struct {
	Key     string       `json:"key"`
	Kind    string       `json:"kind"`
	Text    string       `json:"text"`
	Options []string     `json:"options,omitempty"`
	URL     string       `json:"url,omitempty"`
	Facts   []inbox.Fact `json:"facts,omitempty"`
}

// Verdict is what the assistant prints.
type Verdict struct {
	Do string `json:"do"`
	// Answers are those of DoAnswer, one to each ask.
	Answers []Answer `json:"answers,omitempty"`
	// Text is what DoClarify asks the agent.
	Text string `json:"text,omitempty"`
	// Why is the reason, for the operator.
	Why string `json:"why"`
}

// Answer is the answer to the ask with the key Ask.
type Answer struct {
	Ask  string `json:"ask"`
	Text string `json:"text"`
}

// request is what the assistant is asked about it.
func (p *Autopilot) request(it inbox.Item) Request {
	r := Request{
		Version: Version, Words: p.Bounds.Words, MergeRepos: append([]string{}, p.Bounds.Repos...), May: []string{DoAnswer, DoLeave},
		Card:      Card{Title: it.Agent.Title, Folder: it.Agent.Folder, Context: it.Context},
		Clarified: p.clarified[it.Agent.Name],
	}
	if ask, _, _ := it.Merge(); ask != nil {
		r.May[0] = DoMerge
	}
	// A decision is settled by any answer, and one agent is asked once.
	if !inbox.IsDecision(it) && r.Clarified == "" {
		r.May = append(r.May, DoClarify)
	}
	for _, a := range it.Asks {
		ask := Ask{Key: a.Key, Kind: a.Kind, Text: a.Text}
		for _, o := range a.Options {
			ask.Options = append(ask.Options, o.Label)
		}
		if a.Subject != nil {
			ask.URL, ask.Facts = a.Subject.URL, a.Subject.Facts
		}
		r.Card.Asks = append(r.Card.Asks, ask)
	}
	return r
}

// checked is v, cleaned of what a terminal may act on, or an error when it is
// no verdict on r that crook would carry out.
func (v Verdict) checked(r Request) (Verdict, error) {
	v.Text, v.Why, v.Answers = clean(v.Text), clean(v.Why), slices.Clone(v.Answers)
	switch {
	case !slices.Contains(r.May, v.Do):
		return v, fmt.Errorf("it said %q, which is not possible here", v.Do)
	case v.Why == "":
		return v, errors.New("it gave no reason")
	case v.Do == DoClarify && v.Text == "":
		return v, errors.New("it did not say what is unclear")
	case v.Do != DoAnswer:
		return v, nil
	}
	for i := range v.Answers {
		v.Answers[i].Text = clean(v.Answers[i].Text)
	}
	for _, ask := range r.Card.Asks {
		if ask.Kind == inbox.KindDone || ask.Kind == inbox.KindLimited {
			continue
		}
		if !slices.ContainsFunc(v.Answers, func(a Answer) bool { return a.Ask == ask.Key && a.Text != "" }) {
			return v, errors.New("it did not answer everything asked")
		}
	}
	for i, a := range v.Answers {
		if !slices.ContainsFunc(r.Card.Asks, func(ask Ask) bool { return ask.Key == a.Ask }) ||
			slices.ContainsFunc(v.Answers[:i], func(b Answer) bool { return b.Ask == a.Ask }) {
			return v, errors.New("it answered something that was not asked, or twice")
		}
	}
	return v, nil
}

const (
	// judgeTimeout bounds one run of the assistant.
	judgeTimeout = 2 * time.Minute
	// complaint is how much of what a failed one wrote is told.
	complaint = 500
)

// Program is the Judge that runs the program at args[0] with the rest of args.
// It gets the request on its standard input and prints the verdict.
func Program(args ...string) func(context.Context, Request) (Verdict, error) {
	return func(ctx context.Context, r Request) (Verdict, error) {
		var v Verdict
		in, err := json.Marshal(r)
		if err != nil {
			return v, err
		}
		out, err := output(ctx, true, in, args...)
		if err != nil {
			return v, err
		}
		if err := json.Unmarshal(out, &v); err != nil {
			return v, fmt.Errorf("it printed no verdict: %w", err)
		}
		return v, nil
	}
}

// output runs args with in as its input, and returns what it prints. An agent
// that it starts gets no card. With group, all that it started ends with it.
func output(ctx context.Context, group bool, in []byte, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, judgeTimeout)
	defer cancel()
	c := exec.CommandContext(ctx, args[0], args[1:]...)
	c.Env = append(os.Environ(), writer.OffVariable+"=1")
	c.WaitDelay = 5 * time.Second
	if group {
		c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
	}
	var out, complaints bytes.Buffer
	c.Stdin, c.Stdout, c.Stderr = bytes.NewReader(in), &out, &complaints
	err := c.Run()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("it took more than %s", judgeTimeout)
	}
	if err != nil {
		text := cmp.Or(complaints.String(), out.String())
		return nil, fmt.Errorf("%w: %s", err, text[:min(len(text), complaint)])
	}
	return out.Bytes(), nil
}
