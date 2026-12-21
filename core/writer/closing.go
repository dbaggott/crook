package writer

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/dbaggott/crook/core/inbox"
)

// The grammar these patterns and functions apply is
// protocol/closing-line.md's. Space, punctuation and word characters are
// Unicode's, where the regexp package's \s and \b are ASCII's.
const (
	space   = `[\s\v\x{85}\p{Z}]`
	wordEnd = `(?:[^\p{L}\p{M}\p{Nd}\p{Pc}]|$)`
	prURL   = `https?://[^\s\v\x{85}\p{Z}/]+/[^\s\v\x{85}\p{Z}/]+/[^\s\v\x{85}\p{Z}/]+/pull/[0-9]+`
	tick    = "`"
)

var (
	lead    = regexp.MustCompile(`^\*\*(Your move|Done):\*\*` + space + `*`)
	nothing = regexp.MustCompile(`(?i)^(nothing|none)[\p{P}\p{S}]*` + space + `*$`)
	closed  = regexp.MustCompile(`(?i)^nothing is running; this session can be closed` + wordEnd)

	fence    = regexp.MustCompile("^[ \t]*(```|~~~)")
	listItem = regexp.MustCompile(`^` + space + `*([-*+]|[0-9]+[.)])` + space + `+`)
	gap      = regexp.MustCompile(`\n{3,}`)

	mergeCommand = regexp.MustCompile(`(^|` + space + `)gh pr merge(` + space + `|$)`)
	mergeSpan    = regexp.MustCompile(tick + `gh pr merge(` + space + `|` + tick + `)`)
	mergedPR     = regexp.MustCompile(`(?:^|` + space + `|` + tick + `)gh pr merge ([1-9][0-9]*) --repo ([A-Za-z0-9_-]+/[A-Za-z0-9._-]+)(?:` + space + `|` + tick + `|$)`)
	mergedHead   = regexp.MustCompile(`(?:^|` + space + `)--match-head-commit` + space + `+([0-9a-f]{40})(?:` + space + `|$)`)
	questionMark = regexp.MustCompile(`\?($|` + space + `|[)*_` + tick + `"])`)
	questionVerb = regexp.MustCompile(`(?i)^[*_]*(answer|approve|confirm|choose|decide|pick|reply|say|sign off|tell me)` + wordEnd)
	pullRequest  = regexp.MustCompile(prURL)
)

// line is one line of a message.
type line struct {
	text string
	// fenced is whether it belongs to a fenced block, and delimiter whether
	// it opens or closes one.
	fenced, delimiter bool
}

func (l line) blank() bool { return strings.TrimSpace(l.text) == "" }

func (l line) indent() int { return len(l.text) - len(strings.TrimLeft(l.text, " \t")) }

// startsItem reports whether it opens a list item indented by indent.
func (l line) startsItem(indent int) bool {
	return !l.fenced && l.indent() == indent && listItem.MatchString(l.text)
}

// closingAsks are the asks of a turn whose final message is message. It is
// false when the message's closing line leads with an action and gives none,
// which declares neither that something is owed nor that nothing is.
func closingAsks(message string) ([]inbox.LabelAsk, bool) {
	lines := split(message)
	at := -1
	for i, l := range lines {
		if !l.fenced && lead.MatchString(l.text) {
			at = i
		}
	}
	if at < 0 {
		return nil, true
	}
	match := lead.FindStringSubmatch(lines[at].text)
	rest := lines[at].text[len(match[0]):]
	if match[1] == "Done" {
		return doneAsks(strings.TrimSpace(rest)), true
	}
	if nothing.MatchString(rest) {
		return nil, true
	}
	body := lines[at+1:]
	if rest != "" {
		body = append([]line{{text: rest}}, body...)
	} else {
		for len(body) > 0 && body[0].blank() {
			body = body[1:]
		}
	}
	if len(body) == 0 {
		return nil, false
	}
	actions := [][]line{paragraph(body)}
	if body[0].startsItem(body[0].indent()) {
		actions = items(body)
	}
	var asks []inbox.LabelAsk
	for _, a := range actions {
		if ask := actionAsk(a); ask.Text != "" {
			asks = append(asks, ask)
		}
	}
	return asks, true
}

// doneAsks are the asks of a Done line that says text.
func doneAsks(text string) []inbox.LabelAsk {
	if !closed.MatchString(text) {
		return nil
	}
	return []inbox.LabelAsk{{Kind: inbox.KindDone, Text: text, Subject: pullRequest.FindString(text)}}
}

// split is message's lines. A fenced block closes only on the delimiter that
// opened it.
func split(message string) []line {
	var lines []line
	open := ""
	for text := range strings.SplitSeq(message, "\n") {
		l := line{text: text, fenced: open != ""}
		if m := fence.FindStringSubmatch(text); m != nil && (open == "" || open == m[1]) {
			l.fenced, l.delimiter = true, true
			if open == "" {
				open = m[1]
			} else {
				open = ""
			}
		}
		lines = append(lines, l)
	}
	return lines
}

// items are the lines of each item of the list that body opens with, up to
// the first line outside the list.
func items(body []line) [][]line {
	indent := body[0].indent()
	var out [][]line
	for _, l := range body {
		switch {
		case l.startsItem(indent):
			out = append(out, []line{l})
		case !l.fenced && !l.blank() && l.indent() <= indent:
			return out
		default:
			out[len(out)-1] = append(out[len(out)-1], l)
		}
	}
	return out
}

// paragraph is the paragraph body opens with, and the fenced block beneath it
// if one follows.
func paragraph(body []line) []line {
	end := 0
	for end < len(body) && !body[end].fenced && !body[end].blank() {
		end++
	}
	out := append([]line{}, body[:end]...)
	next := end
	for next < len(body) && body[next].blank() {
		next++
	}
	if next == len(body) || !body[next].delimiter {
		return out
	}
	for i, l := range body[next:] {
		out = append(out, l)
		if i > 0 && l.delimiter {
			break
		}
	}
	return out
}

// command is the text of the first fenced block in lines, without the
// indentation of its opening delimiter.
func command(lines []line) string {
	var out []string
	inside, indent := false, 0
	for _, l := range lines {
		switch {
		case l.delimiter && inside:
			return strings.Join(out, "\n")
		case l.delimiter:
			inside, indent = true, l.indent()
		case inside:
			out = append(out, l.text[min(indent, l.indent()):])
		}
	}
	return strings.Join(out, "\n")
}

// actionAsk is the ask that one action's lines make.
func actionAsk(lines []line) inbox.LabelAsk {
	lines[0].text = listItem.ReplaceAllString(lines[0].text, "")
	var prose []string
	for _, l := range lines {
		if !l.fenced {
			prose = append(prose, strings.TrimRightFunc(l.text, unicode.IsSpace))
		}
	}
	a := inbox.LabelAsk{Command: command(lines)}
	a.Text = strings.TrimSpace(gap.ReplaceAllString(strings.Join(prose, "\n"), "\n\n"))
	if a.Text == "" {
		a.Text = a.Command
	}
	switch {
	case mergeCommand.MatchString(a.Command) || mergeSpan.MatchString(a.Text):
		a.Kind = inbox.KindMerge
	case questionMark.MatchString(a.Text) || questionVerb.MatchString(a.Text):
		a.Kind = inbox.KindQuestion
	default:
		a.Kind = inbox.KindCheck
	}
	a.Subject = pullRequest.FindString(a.Text)
	if a.Kind != inbox.KindMerge {
		return a
	}
	for _, s := range []string{a.Command, a.Text} {
		if m := mergedPR.FindStringSubmatch(s); m != nil {
			a.Subject = "https://github.com/" + m[2] + "/pull/" + m[1]
			break
		}
	}
	if m := mergedHead.FindStringSubmatch(a.Command); m != nil {
		a.Head = m[1]
	}
	return a
}

// limitedAsk is the ask of a turn that stopped at the account's usage limit,
// with the harness's message.
func limitedAsk(message string) inbox.LabelAsk {
	text := strings.TrimSpace(message)
	if text == "" {
		text = "The account reached its usage limit."
	}
	return inbox.LabelAsk{Kind: inbox.KindLimited, Text: text}
}
