package writer

import (
	"regexp"
	"slices"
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
	// mergeArgs are the arguments of a `gh pr merge` in a command or a text.
	mergeArgs = regexp.MustCompile(`(?:^|` + space + `|` + tick + `)gh pr merge([^\n` + tick + `;&|]*)`)
	repoName  = regexp.MustCompile(`^[A-Za-z0-9_-]+/[A-Za-z0-9._-]+$`)
	number    = regexp.MustCompile(`^[1-9][0-9]*$`)
	fullSHA   = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)

	// mergeWord finds "merge", its group, where it tells the operator to:
	// opening a clause, or after "is ready to".
	mergeWord = regexp.MustCompile(`(?im)(?:^|[\p{P}\p{S}]` + space + `+|(?:^|` + space + `)(?:and|then|now|please|(?:is|are)(?: now)? ready(?: for you)? to)` + space + `+)[*_]*((?:squash[ -])?merge)(?:[^\p{L}\p{M}\p{Nd}\p{Pc}-]|$)`)
	// mergeNoun is what follows "merge" where it is no verb.
	mergeNoun = regexp.MustCompile(`(?i)^` + space + `*(?:conflicts?|commits?|queues?|base|is|was|failed)` + wordEnd)
	// clauseEnd ends the clause before it, and unasked is in a clause that
	// asks for no merge now: "don't", "check whether", "tell me when".
	clauseEnd = regexp.MustCompile(`[.;:,!?–—]` + space + `|\n`)
	unasked   = regexp.MustCompile(`(?i)(?:^|[^\p{L}])(?:not|[a-z]+n['’]t|never|whether|if|when|once|until|unless|before)` + wordEnd)
	// mergeObject is the pull request right after "merge", as a URL or a link.
	mergeObject = regexp.MustCompile(`(?i)^(?:` + space + `|[][()<>*_:#]|the|this|pr|pull request|[0-9]+)*(` + prURL + `)`)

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
	merge, commanded := readMerge(a.Command)
	if !commanded {
		merge, _ = readMerge(a.Text)
	}
	pr, asked := askedMerge(a.Text)
	a.Subject = pullRequest.FindString(a.Text)
	switch {
	case merge.unreadHead:
		// Merge would be of another commit than the one the agent named.
		a.Kind = inbox.KindCheck
	case asked || mergeCommand.MatchString(a.Command) || mergeSpan.MatchString(a.Text):
		a.Kind, a.Head = inbox.KindMerge, merge.head
		if a.Subject = merge.subject(a.Text); a.Subject == "" && merge.number == "" {
			a.Subject = pr
		}
	case questionMark.MatchString(a.Text) || questionVerb.MatchString(a.Text):
		a.Kind = inbox.KindQuestion
	default:
		a.Kind = inbox.KindCheck
	}
	return a
}

// mergeCall is what a `gh pr merge` names.
type mergeCall struct {
	// url is the pull request's, when the call gives it or its repo, and
	// number its number, when the call gives that.
	url, number string
	// head is the commit of --match-head-commit, and unreadHead whether the
	// call has one that is not a full SHA.
	head       string
	unreadHead bool
}

// readMerge reads the first `gh pr merge` in s, and whether there is one.
func readMerge(s string) (mergeCall, bool) {
	m := mergeArgs.FindStringSubmatch(s)
	if m == nil {
		return mergeCall{}, false
	}
	var c mergeCall
	repo := ""
	args := strings.Fields(strings.ReplaceAll(m[1], "=", " "))
	for i, arg := range args {
		args[i] = strings.TrimRight(strings.Trim(arg, `"'`), `.,:)"'`)
	}
	for i, arg := range args {
		value := ""
		if i+1 < len(args) {
			value = args[i+1]
		}
		switch {
		case arg == "--match-head-commit":
			if c.unreadHead = !fullSHA.MatchString(value); !c.unreadHead {
				c.head = strings.ToLower(value)
			}
		case arg == "--repo" || arg == "-R":
			repo = value
		case c.number == "" && number.MatchString(arg):
			c.number = arg
		case c.url == "":
			c.url = pullRequest.FindString(arg)
		}
	}
	if c.url == "" && c.number != "" && repoName.MatchString(repo) {
		c.url = "https://github.com/" + repo + "/pull/" + c.number
	}
	return c, true
}

// subject is the pull request the call merges, or "" when neither it nor text,
// which it came with, says which: the one it names, or the one text names with
// its number, or, when it names none, the only one text does.
func (c mergeCall) subject(text string) string {
	if c.url != "" {
		return c.url
	}
	if c.number == "" {
		return onlyPR(text)
	}
	for _, pr := range pullRequest.FindAllString(text, -1) {
		if strings.HasSuffix(pr, "/pull/"+c.number) {
			return pr
		}
	}
	return ""
}

// onlyPR is the pull request text names, or "" when it names none or several.
func onlyPR(text string) string {
	prs := pullRequest.FindAllString(text, -1)
	slices.Sort(prs)
	if prs = slices.Compact(prs); len(prs) != 1 {
		return ""
	}
	return prs[0]
}

// askedMerge is the pull request that text asks in words to merge: the one
// right after the word, or else the only one text names. It is false when text
// asks for no merge, or leaves open of which pull request.
func askedMerge(text string) (string, bool) {
	for _, at := range mergeWord.FindAllStringSubmatchIndex(text, -1) {
		clause, after := text[:at[2]], text[at[3]:]
		if ends := clauseEnd.FindAllStringIndex(clause, -1); ends != nil {
			clause = clause[ends[len(ends)-1][1]:]
		}
		if mergeNoun.MatchString(after) || unasked.MatchString(clause) {
			continue
		}
		if m := mergeObject.FindStringSubmatch(after); m != nil {
			return m[1], true
		}
		pr := onlyPR(text)
		return pr, pr != ""
	}
	return "", false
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
