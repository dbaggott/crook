package writer

import (
	"regexp"
	"slices"
	"strconv"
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

	// filler may come before a pull request's URL, and tail is what follows the
	// URL's number in the URL or its link.
	filler = `(?:` + space + `|[][()<>*_:#]|it|the|this|pr|pull request|[0-9]+)*`
	tail   = `[\p{L}\p{Nd}/#_-]*[])>*_` + tick + `]*`

	// aside is a parenthesis after a pull request, if any.
	aside = `(?:` + space + `*\([^()\n]*\))?`

	// phraseEnd is where what a merge phrase says of the merge ends: with its
	// clause, or where the clause goes on.
	phraseEnd = `(?:$|[\n.,;:!?)(–—]|` + space + `(?:-` + space + `|(?:and|or|then|now|when|whenever|once|if|after|as|at|into|please|yourself|today)` + wordEnd + `))`

	// method is a merge method as a text names it, and methods one or several.
	method  = `(?:squash|rebas)(?:e|ing)?(?:[ -]merg(?:e|ing))?|merge[ -]commit`
	methods = `[-*_` + tick + `]*(?:` + method + `)[*_` + tick + `]*(?:(?:,|/|` + space + `+(?:or|and))` + space + `*(?:a` + space + `+)?[-*_` + tick + `]*(?:` + method + `)[*_` + tick + `]*)*`

	// withMethod joins methods, its group, to a merge's object.
	withMethod = `(?:(?:with|by|using|as)` + space + `+(?:a` + space + `+)?|using` + space + `+the` + space + `+)(` + methods + `)(?:` + space + `+(?:it|method|strategy|option)\b)?`
)

var (
	lead    = regexp.MustCompile(`^\*\*(Your move|Done):\*\*` + space + `*`)
	nothing = regexp.MustCompile(`(?i)^(nothing|none)[\p{P}\p{S}]*` + space + `*$`)
	idle    = regexp.MustCompile(`(?i)^nothing is running` + space + `*(?:[.;!]|$)`)

	fence    = regexp.MustCompile("^[ \t]*(```|~~~)")
	codeSpan = regexp.MustCompile("^[ \t]*```+[^`].*```")
	listItem = regexp.MustCompile(`^` + space + `*([-*+]|[0-9]+[.)])` + space + `+`)
	gap      = regexp.MustCompile(`\n{3,}`)

	mergeCommand = regexp.MustCompile(`(^|` + space + `)gh pr merge(` + space + `|$)`)
	// mergeSpan is a code span that starts with a merge, its group.
	mergeSpan  = regexp.MustCompile(tick + `(gh pr merge(?:` + space + `[^` + tick + `]*)?)` + tick)
	repoName   = regexp.MustCompile(`^[A-Za-z0-9_-]+/[A-Za-z0-9._-]+$`)
	number     = regexp.MustCompile(`^[1-9][0-9]*$`)
	fullSHA    = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)
	hexWord    = regexp.MustCompile(`^[0-9a-fA-F]{7,}$`)
	commitWord = regexp.MustCompile(`(?i)^(?:commit|head|sha)$`)

	// saysMerge finds the word "merge", its group, anywhere but in a name such
	// as "auto-merge", and noMerge where it is no merge to press for: a command
	// in the text, a file's name, and a conflict, which GitHub can't merge.
	// numberName is a pull request's number, its group; "#12" may be an issue's,
	// which the text doesn't tell. inlineCode is a code
	// span, and spanURL one that holds a pull request's URL alone.
	saysMerge  = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{M}\p{Nd}\p{Pc}/.-])((?:(?:squash|rebase)-)?merge)(?:[^\p{L}\p{M}\p{Nd}\p{Pc}/-]|$)`)
	noMerge    = regexp.MustCompile(`(?i)gh pr merge|merge(?:\.[\p{L}\p{Nd}]|` + space + `+conflict)`)
	numberName = regexp.MustCompile(`(?i)(?:\b(?:pr|pull request)s?` + space + `*#?|#)([1-9][0-9]*)\b`)
	inlineCode = regexp.MustCompile(tick + `[^` + tick + `]+` + tick)
	spanURL    = regexp.MustCompile(`^` + tick + prURL + `[^\s` + tick + `]*` + tick + `$`)

	// mergeWord finds "merge", its group, where it tells the operator to:
	// opening a clause, or after "is ready to".
	mergeWord = regexp.MustCompile(`(?im)(?:^|[\p{P}\p{S}]` + space + `+|(?:^|` + space + `)(?:and|then|now|please|(?:is|are)(?: now)? ready(?: for you)? to)` + space + `+)[*_]*((?:squash[ -])?merge)(?:[^\p{L}\p{M}\p{Nd}\p{Pc}-]|$)`)
	// clauseEnd ends the clause before it, and unasked is in a clause that
	// asks for no merge now: "don't", "check whether", "tell me when".
	clauseEnd = regexp.MustCompile(`[.;:,!?–—]` + space + `|\n`)
	unasked   = regexp.MustCompile(`(?i)(?:^|[^\p{L}])(?:not|[a-z]+n['’]t|never|whether|if|when|once|until|unless|before)` + wordEnd)
	// agentWill is the agent saying what it will do, and operators what makes a
	// merge after that the operator's: "I'll clean up after you review and".
	agentWill = regexp.MustCompile(`(?i)(?:^|[^\p{L}])(?:(?:I|we)(?:['’]ll|` + space + `+will)|(?:I['’]m|I` + space + `+am|we['’]re|we` + space + `+are)` + space + `+going` + space + `+to)` + wordEnd)
	operators = regexp.MustCompile(`(?i)(?:^|[^\p{L}])(?:you|please|ready)` + wordEnd)
	// What follows "merge" says what to merge. objectURL is a pull request's
	// URL or link, its group, objectNumber a pull request's number, its group,
	// and noObject the pull request already spoken of: "it", "the PR", or
	// nothing before the clause ends or goes on. Anything else is another
	// thing to merge, such as a branch.
	objectURL    = regexp.MustCompile(`(?i)^` + filler + `(` + prURL + `)`)
	objectNumber = regexp.MustCompile(`(?i)^[*_]*` + space + `+(?:the` + space + `+)?(?:(?:pr|pull request)` + space + `*#?|#)([1-9][0-9]*)` + wordEnd)
	noObject     = regexp.MustCompile(`(?i)^[*_]*(?:` + space + `+it` + wordEnd +
		`|(?:` + space + `+(?:this|that|(?:(?:the|this|that)` + space + `+)?(?:pr|pull request)))?[*_]*` + space + `*` + phraseEnd + `)`)

	// One "merge" can have several objects. nextObject is what joins one to the
	// next, over what is said of the first alone, a method, a commit or a
	// parenthesis, and the next: its number and URL, or its URL, its groups.
	// lastObject is what may follow an object, where another word would make it
	// the subject of a new clause, as in "merge <url>, and <url> is in review".
	nextObject = regexp.MustCompile(`(?i)^` + tail + `(?:` + space + `+` + withMethod + `|` + space + `+at` + space + `+(?:commit` + space + `+)?` + tick + `?[0-9a-f]{7,40}` + tick + `?)?` + aside + `(?:` + space + `+(?:first|now))?` +
		space + `*(?:,` + space + `*(?:(?:and|then|and` + space + `+then)` + space + `+)?|(?:and` + space + `+then|and|then|&|\+)` + space + `+)` +
		`(?:(?:the` + space + `+)?(?:(?:pr|pull request)` + space + `*#?|#)([1-9][0-9]*)(?:` + space + `+[(<]?(` + prURL + `))?|` + filler + `(` + prURL + `))`)
	lastObject = regexp.MustCompile(`(?i)^` + tail + aside + `(?:` + phraseEnd + `|` + space + `+(?:[&+–—]|(?:with|from|by|using|via|for|so|because|since|before|to|too|first|next|afterwards|together|manually|on` + space + `+github|in` + space + `+(?:either|any|that|this|order|sequence|turn))` + wordEnd + `))`)

	// A method is part of the merge phrase in one of two places. methodVerb is
	// one joined to "merge", which ends the text it is matched on: its groups
	// are an article before it, which makes it a noun ("after the rebase and
	// merge"), and the method. methodAfter is one or several just after the
	// merge's object, its groups: after "with", "by", "using" or "as", or
	// alone in parentheses.
	methodVerb  = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{M}\p{Nd}\p{Pc}-])(?:(the|an?|this|that|its|my|your|our)` + space + `+)?(squash|rebase)[*_` + tick + `]*(?:[ -]|` + space + `+(?:and|&)` + space + `+)[*_]*merge$`)
	methodAfter = regexp.MustCompile(`(?i)^` + tail + `,?` + space + `*(?:` +
		withMethod + `(?:` + phraseEnd + `|` + space + `(?:to|so|for|onto|because|since)` + wordEnd + `)` +
		`|\((` + methods + `)\))`)
	// beforeMethod is what methodAfter may follow where the object is unclear.
	beforeMethod = regexp.MustCompile(`(?i)^` + space + `+(?:it|(?:the|this|that|my|our|your)(?:` + space + `+[\p{L}\p{Nd}._/*` + tick + `-]+){0,6}?` + space + `+(?:pr|pull request))\b|[,)]|` + prURL)
	sentenceEnd  = regexp.MustCompile(`[.;!?]` + space + `|\n`)
	methodName   = regexp.MustCompile(`(?i)` + method)
	// objectWord is the pull request already spoken of, as the merge's object,
	// or nothing, and spokenOf is one that the clause may go on from.
	objectWord = regexp.MustCompile(`(?i)^[*_]*(?:` + space + `+(?:(?:(?:the|this|that)` + space + `+)?(?:pr|pull request)|it|this|that))?`)
	spokenOf   = regexp.MustCompile(`(?i)^[*_]*` + space + `+(?:it|(?:(?:the|this|that)` + space + `+)?(?:pr|pull request))(?:$|[*_.,;:!?)(–—]|` + space + `)`)

	questionMark = regexp.MustCompile(`\?($|` + space + `|[)*_` + tick + `"])`)
	// asksAbove is a question's mark in the text above a list. Before a closing
	// backtick or quote it may be the end of a name or a quotation, so there it
	// counts only at the end of the text.
	asksAbove    = regexp.MustCompile(`\?(?:[)*_]*` + space + `|[)*_` + tick + `"]*$)`)
	colonEnd     = regexp.MustCompile(`:[)*_` + tick + `"]*$`)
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

// whole is what an agent said as it ended a turn on final, earlier being what
// it had ended it on before it was asked for its closing line, or empty.
func whole(earlier, final string) string {
	if strings.Contains(final, earlier) {
		return final
	}
	return earlier + "\n\n" + final
}

// explained is message when it says anything that asks, those of its closing
// line, leave out, and otherwise empty.
func explained(message string, asks []inbox.ReportAsk) string {
	var shown strings.Builder
	for _, a := range asks {
		shown.WriteString(strings.Join(append([]string{a.Text, a.Command}, a.Options...), "\n") + "\n")
	}
	for _, l := range split(message) {
		text := l.text
		if !l.fenced {
			text = listItem.ReplaceAllString(lead.ReplaceAllString(text, ""), "")
		}
		if !l.delimiter && !strings.Contains(shown.String(), strings.TrimSpace(text)) {
			return message
		}
	}
	return ""
}

// closingAsks are the asks of a turn whose final message is message. It is
// false when the message has no closing line, or one that leads with an action
// and gives none: that declares neither that something is owed nor that nothing
// is.
func closingAsks(message string) ([]inbox.ReportAsk, bool) {
	lines := split(message)
	at := -1
	for i, l := range lines {
		if !l.fenced && lead.MatchString(l.text) {
			at = i
		}
	}
	if at < 0 {
		return nil, false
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
	var asks []inbox.ReportAsk
	for _, a := range actions {
		asks = append(asks, actionAsks(a)...)
	}
	return asks, true
}

// doneAsks are the asks of a Done line that says text.
func doneAsks(text string) []inbox.ReportAsk {
	if !idle.MatchString(text) {
		return nil
	}
	return []inbox.ReportAsk{{Kind: inbox.KindDone, Text: text, Subject: pullRequest.FindString(text)}}
}

// split is message's lines. A fenced block closes only on the delimiter that
// opened it.
func split(message string) []line {
	var lines []line
	open := ""
	for text := range strings.SplitSeq(message, "\n") {
		l := line{text: text, fenced: open != ""}
		if m := fence.FindStringSubmatch(text); m != nil && !codeSpan.MatchString(text) && (open == "" || open == m[1]) {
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

// paragraph is the paragraph body opens with, and the fenced block and the list
// beneath it, if they follow.
func paragraph(body []line) []line {
	end := 0
	for end < len(body) && !body[end].fenced && !body[end].blank() {
		end++
	}
	if from, to := listIn(body[:end], body); from < to {
		end = max(end, to)
	}
	next := pastBlank(body, end)
	if next < len(body) && body[next].delimiter {
		end = next + 1
		for end < len(body) && !body[end].delimiter {
			end++
		}
		end = min(end+1, len(body))
		next = pastBlank(body, end)
	}
	if next < len(body) && body[next].startsItem(body[next].indent()) {
		end = next + listLength(body[next:])
	}
	return slices.Clone(body[:end])
}

// pastBlank is the index of the first line of lines from at on that is not
// blank.
func pastBlank(lines []line, at int) int {
	for at < len(lines) && lines[at].blank() {
		at++
	}
	return at
}

// listIn is where the first list that starts beneath the first line of head
// starts and ends in lines, which head opens. The two are the same when there
// is none.
func listIn(head, lines []line) (from, to int) {
	for i := 1; i < len(head); i++ {
		if head[i].startsItem(head[i].indent()) {
			return i, i + listLength(lines[i:])
		}
	}
	return 0, 0
}

// listLength is the number of lines of the list that lines opens with.
func listLength(lines []line) int {
	n := 0
	for _, item := range items(lines) {
		n += len(item)
	}
	return n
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

// actionAsks are the asks that one action's lines make: one for each pull
// request it asks to merge, or else one, and none for an empty action.
func actionAsks(lines []line) []inbox.ReportAsk {
	lines[0].text = listItem.ReplaceAllString(lines[0].text, "")
	cmd := command(lines)
	from, to := listIn(lines, lines)
	paragraphs := strings.Split(prose(lines[:from]), "\n\n")
	if above := paragraphs[len(paragraphs)-1]; asksAbove.MatchString(above) && !colonEnd.MatchString(above) {
		asks := textAsks(prose(slices.Concat(lines[:from], lines[to:])), cmd)
		if options := choices(lines[from:to]); len(options) > 0 && asks[0].Kind == inbox.KindQuestion {
			asks[0].Options = options
			return asks
		}
	}
	return textAsks(prose(lines), cmd)
}

// prose is the text of lines without their fenced blocks.
func prose(lines []line) string {
	var out []string
	for _, l := range lines {
		if !l.fenced {
			out = append(out, strings.TrimRightFunc(l.text, unicode.IsSpace))
		}
	}
	return strings.TrimSpace(gap.ReplaceAllString(strings.Join(out, "\n"), "\n\n"))
}

// choices are the texts of the items of list, each on one line.
func choices(list []line) []string {
	var out []string
	for _, item := range items(list) {
		text := listItem.ReplaceAllString(prose(item), "")
		if text = strings.Join(strings.Fields(text), " "); text != "" {
			out = append(out, text)
		}
	}
	return out
}

// textAsks are the asks of an action that says text, with command cmd.
func textAsks(text, cmd string) []inbox.ReportAsk {
	a := inbox.ReportAsk{Text: text, Command: cmd}
	if a.Text == "" {
		a.Text = a.Command
	}
	if a.Text == "" {
		return nil
	}
	calls := readMerges(a.Command, a.Text)
	if len(calls) == 0 {
		var spans []string
		for _, m := range mergeSpan.FindAllStringSubmatch(a.Text, -1) {
			spans = append(spans, strings.ReplaceAll(m[1], "\n", " "))
		}
		// What the text says between spans, such as "don't run", is not read, so
		// only the first one's pull request is asked for.
		calls = readMerges(strings.Join(spans, "\n"), a.Text)
		calls = calls[:min(1, len(calls))]
	}
	phrases := mergePhrases(a.Text)
	if p, ok := spokenMerge(a, calls, phrases); ok {
		phrases = append(phrases, p)
	}
	merges := askedMerges(calls, phrases)
	if len(merges) == 0 {
		a.Kind, a.Subject = inbox.KindCheck, pullRequest.FindString(a.Text)
		if questionMark.MatchString(a.Text) || questionVerb.MatchString(a.Text) {
			a.Kind = inbox.KindQuestion
		}
		return []inbox.ReportAsk{a}
	}
	var asks []inbox.ReportAsk
	for _, m := range merges {
		if m.head == "" && !m.unread {
			m.head, m.unread = namedCommit(a.Text)
			// The text doesn't say in a way crook reads whose commit it is.
			m.unread = m.unread || m.head != "" && len(merges) > 1
		}
		if m.method == "" && !m.unread {
			m.method, m.unread = namedMethod(phrases, m.url)
		}
		ask := a
		if m.unread {
			// Merge could be of another commit or pull request than the agent
			// named, or by another method.
			ask.Kind, ask.Subject = inbox.KindCheck, m.url
			if len(merges) == 1 {
				ask.Subject = pullRequest.FindString(a.Text)
			}
		} else {
			ask.Kind, ask.Subject, ask.Head, ask.Method = inbox.KindMerge, m.url, m.head, m.method
		}
		asks = append(asks, ask)
	}
	return asks
}

// spokenMerge is the phrase of an ask whose text says "merge" in a way that no
// phrase reads, and names one pull request in all, by its URL. A command that
// is no merge leaves none, since Merge's would replace it on the card. One that
// is adds what the calls leave open, and nothing when they name something that
// may be another pull request.
func spokenMerge(a inbox.ReportAsk, calls []mergeCall, phrases []mergePhrase) (mergePhrase, bool) {
	if len(calls) == 0 && (a.Command != "" || questionMark.MatchString(a.Text)) ||
		slices.ContainsFunc(calls, func(c mergeCall) bool { return c.url == "" && (c.number != "" || c.other != "") }) ||
		slices.ContainsFunc(phrases, func(p mergePhrase) bool { return p.pr != "" || p.number != "" }) {
		return mergePhrase{}, false
	}
	// Blanks of the same length keep the rest at its place in the text.
	blank := func(s string) string { return strings.Repeat(" ", len(s)) }
	uncoded := inlineCode.ReplaceAllStringFunc(a.Text, func(code string) string {
		if spanURL.MatchString(code) {
			return code
		}
		return tick + blank(code[2:]) + tick
	})
	uncoded = noMerge.ReplaceAllStringFunc(uncoded, blank)
	pr, words := onlyPR(uncoded), saysMerge.FindAllStringSubmatchIndex(uncoded, -1)
	if pr == "" || words == nil {
		return mergePhrase{}, false
	}
	for _, m := range numberName.FindAllStringSubmatch(uncoded, -1) {
		if !strings.HasSuffix(pr, "/pull/"+m[1]) {
			return mergePhrase{}, false
		}
	}
	p := mergePhrase{pr: pr, at: words[0][2]}
	for _, w := range words {
		p.methods = append(p.methods, verbMethods(a.Text[:w[3]])...)
		said := sentenceEnd.Split(a.Text[w[3]:], 2)[0]
		for _, m := range beforeMethod.FindAllStringIndex(said, -1) {
			p.methods = append(p.methods, methodsAfter(said[m[1]:])...)
		}
	}
	return p, true
}

// askedMerges are the merges an action asks for, with calls in its command and
// phrases in its text: one for each pull request, and one at most that leaves
// open which. A single pull request in the text gives way to the calls'.
func askedMerges(calls []mergeCall, phrases []mergePhrase) []mergeCall {
	asked := phrasePRs(phrases)
	var out, open []mergeCall
	for _, c := range calls {
		if c.url == "" && c.number != "" {
			// Of the pull requests with its number that the text names, the call
			// is for the one that the text asks to merge.
			c.url = numberedPR(strings.Join(asked, "\n"), c.number)
		}
		if c.url != "" {
			out = append(out, c)
		} else {
			open = append(open, c)
		}
	}
	if len(asked) == 1 && len(out) > 0 {
		asked = nil
	}
	asked = slices.DeleteFunc(asked, func(pr string) bool {
		return slices.ContainsFunc(out, func(c mergeCall) bool { return samePR(c.url, pr) })
	})
	if len(asked) < 2 && len(open) > 0 {
		first := open[0]
		if len(asked) == 1 && first.number == "" {
			first.url = asked[0]
		} else {
			for _, pr := range asked {
				out = append(out, mergeCall{mergeTarget: mergeTarget{url: pr}})
			}
		}
		return append(out, first)
	}
	// Which of several an open call's commit or method is for can't be told.
	unread := slices.ContainsFunc(open, func(c mergeCall) bool { return c.unread || c.head != "" || c.method != "" })
	for _, pr := range asked {
		out = append(out, mergeCall{mergeTarget: mergeTarget{url: pr}, unread: unread})
	}
	return out
}

// mergeTarget is the pull request that a `gh pr merge` names.
type mergeTarget struct {
	// url is the pull request's, "" when the call and the text leave its repo
	// open, and number its number.
	url, number string
	// other is an argument that is neither, such as a branch.
	other string
}

// same reports whether t and o are one pull request. A number alone is that of
// any pull request with it.
func (t mergeTarget) same(o mergeTarget) bool {
	return t.number == o.number && t.other == o.other && (t.url == "" || o.url == "" || samePR(t.url, o.url))
}

// mergeArgs is what the arguments of one `gh pr merge` name.
type mergeArgs struct {
	mergeTarget
	// heads are the commits of --match-head-commit, and methods those its
	// flags name.
	heads, methods []string
	// unread is whether it names a commit that is not a full SHA, or can't be
	// read.
	unread bool
}

// mergeCall is what the `gh pr merge` calls for one pull request name together.
type mergeCall struct {
	mergeTarget
	// head is the commit they name, and method the method.
	head, method string
	// unread is whether they name several commits or methods, or one of them
	// is unread.
	unread bool
}

// mergeValueFlags are the flags of `gh pr merge` that take a value, by their
// one-letter form, or by their name when they have none.
var mergeValueFlags = map[string]string{
	"A": "author-email", "b": "body", "F": "body-file", "t": "subject", "R": "repo",
	"match-head-commit": "match-head-commit",
}

// mergeMethodFlags are the flags of `gh pr merge` that name a method, by their
// one-letter form.
var mergeMethodFlags = map[string]string{
	"s": inbox.MethodSquash, "m": inbox.MethodMerge, "r": inbox.MethodRebase,
}

// readMerges reads the `gh pr merge` calls in the shell text s, those for one
// pull request together. A number alone is that of the pull request text names
// with it.
func readMerges(s, text string) []mergeCall {
	commands, ok := shellCommands(s)
	if !ok {
		if mergeCommand.MatchString(s) {
			return []mergeCall{{unread: true}}
		}
		return nil
	}
	var groups [][]mergeArgs
	for _, words := range commands {
		for i := range words {
			if len(words) >= i+3 && slices.Equal(words[i:i+3], []string{"gh", "pr", "merge"}) {
				c := readMergeArgs(words[i+3:])
				if c.url == "" && c.number != "" {
					c.url = numberedPR(text, c.number)
				}
				at := slices.IndexFunc(groups, func(g []mergeArgs) bool { return c.same(g[0].mergeTarget) })
				if at < 0 {
					groups = append(groups, []mergeArgs{c})
				} else {
					groups[at] = append(groups[at], c)
				}
				break
			}
		}
	}
	var out []mergeCall
	for _, group := range groups {
		call := mergeCall{mergeTarget: group[0].mergeTarget}
		var heads, methods []string
		for _, c := range group {
			heads, methods = append(heads, c.heads...), append(methods, c.methods...)
			call.unread = call.unread || c.unread
		}
		var severalHeads, severalMethods bool
		call.head, severalHeads = onlyName(heads)
		call.method, severalMethods = onlyName(methods)
		call.unread = call.unread || severalHeads || severalMethods
		out = append(out, call)
	}
	return out
}

// readMergeArgs reads the arguments of a `gh pr merge`.
func readMergeArgs(args []string) mergeArgs {
	var positional []string
	flags := map[string]string{}
	var c mergeArgs
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if len(arg) < 2 || arg[0] != '-' {
			positional = append(positional, arg)
			continue
		}
		c.methods = append(c.methods, methodFlags(arg)...)
		name, value, given := valueFlag(arg)
		if name == "" {
			continue
		}
		if !given && i+1 < len(args) {
			i++
			value = args[i]
		}
		flags[name] = value
	}
	if head, named := flags["match-head-commit"]; named {
		c.heads = []string{strings.ToLower(head)}
		c.unread = !fullSHA.MatchString(head)
	}
	switch {
	case len(positional) == 0:
	case len(positional) > 1:
		c.unread = true
	case number.MatchString(positional[0]):
		c.number = positional[0]
		if repo := flags["repo"]; repoName.MatchString(repo) {
			c.url = "https://github.com/" + repo + "/pull/" + c.number
		}
	default:
		if c.url = pullRequest.FindString(positional[0]); c.url == "" {
			c.other = positional[0]
			break
		}
		c.number = c.url[strings.LastIndex(c.url, "/")+1:]
	}
	return c
}

// valueFlag is the name of the flag in arg that takes a value, "" when none
// does, and the value when arg gives it too.
func valueFlag(arg string) (name, value string, given bool) {
	if long, isLong := strings.CutPrefix(arg, "--"); isLong {
		long, value, given = strings.Cut(long, "=")
		for _, name := range mergeValueFlags {
			if name == long {
				return name, value, given
			}
		}
		return "", "", false
	}
	for i := 1; i < len(arg); i++ {
		if name := mergeValueFlags[arg[i:i+1]]; name != "" {
			rest := arg[i+1:]
			return name, strings.TrimPrefix(rest, "="), rest != ""
		}
	}
	return "", "", false
}

// methodFlags are the methods that the flags in arg name. A flag given a false
// value, as in --squash=false, names none.
func methodFlags(arg string) []string {
	flags, value, given := strings.Cut(arg, "=")
	on := true
	if given {
		b, err := strconv.ParseBool(value)
		on = err != nil || b
	}
	if long, isLong := strings.CutPrefix(flags, "--"); isLong {
		if inbox.IsMethod(long) && on {
			return []string{long}
		}
		return nil
	}
	var out []string
	for i := 1; i < len(flags) && mergeValueFlags[flags[i:i+1]] == ""; i++ {
		// A value is the last flag's.
		if method := mergeMethodFlags[flags[i:i+1]]; method != "" && (on || i < len(flags)-1) {
			out = append(out, method)
		}
	}
	return out
}

// onlyName is the one name in named, "" when there is none, and whether there
// are several.
func onlyName(named []string) (name string, several bool) {
	slices.Sort(named)
	switch named = slices.Compact(named); len(named) {
	case 0:
		return "", false
	case 1:
		return named[0], false
	}
	return "", true
}

// namedCommit is the commit text names, and whether it names one that can't
// be read in full, or several. A commit is a word of 7 hex digits or more that
// has both a letter and a digit, or that follows "commit", "head" or "sha".
func namedCommit(text string) (head string, unread bool) {
	words := strings.FieldsFunc(text, func(r rune) bool {
		return r != '-' && r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	for i, w := range words {
		if !hexWord.MatchString(w) {
			continue
		}
		mixed := strings.ContainsAny(w, "0123456789") && strings.ContainsAny(w, "abcdefABCDEF")
		if !mixed && (i == 0 || !commitWord.MatchString(words[i-1])) {
			continue
		}
		w = strings.ToLower(w)
		if !fullSHA.MatchString(w) || head != "" && head != w {
			return "", true
		}
		head = w
	}
	return head, false
}

// numberedPR is the pull request with number that text names, or "" when it
// names none, or several.
func numberedPR(text, number string) string {
	found := ""
	for _, pr := range pullRequest.FindAllString(text, -1) {
		if !strings.HasSuffix(pr, "/pull/"+number) {
			continue
		}
		if found != "" && !samePR(found, pr) {
			return ""
		}
		if found == "" {
			found = pr
		}
	}
	return found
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

// mergePhrase is what a place where a text tells the operator to merge says of
// one pull request.
type mergePhrase struct {
	// pr is the pull request it asks to merge, "" when it leaves open which,
	// and number the pull request's number, when it gives that.
	pr, number string
	// at is where its "merge" is in the text.
	at int
	// methods are those it names.
	methods []string
}

// mergePhrases are the merge phrases of text that ask for the merge of a pull
// request now, one for each pull request that one "merge" has as its object.
func mergePhrases(text string) []mergePhrase {
	var out []mergePhrase
	for _, at := range mergeWord.FindAllStringSubmatchIndex(text, -1) {
		before, after := text[:at[2]], text[at[3]:]
		clause := before
		if ends := clauseEnd.FindAllStringIndex(clause, -1); ends != nil {
			clause = clause[ends[len(ends)-1][1]:]
		}
		if unasked.MatchString(clause) || agentsOwn(clause) {
			continue
		}
		p := mergePhrase{at: at[2]}
		only := onlyPR(text)
		object := len(objectWord.FindString(after))
		if m := objectURL.FindStringSubmatchIndex(after); m != nil {
			p.pr, object = after[m[2]:m[3]], m[3]
		} else if m := objectNumber.FindStringSubmatchIndex(after); m != nil {
			p.number, object = after[m[2]:m[3]], m[3]
			p.pr = numberedPR(text, p.number)
		} else if noObject.MatchString(after) {
			if strings.Contains(before, only) {
				p.pr = only
			}
		} else if !spokenOf.MatchString(after) && !methodAfter.MatchString(after[object:]) {
			// Something else is merged, such as a branch.
			continue
		}
		phrase := []mergePhrase{p}
		phrase[0].methods = methodsAfter(after[object:])
		for p.pr != "" || p.number != "" {
			m := nextObject.FindStringSubmatchIndex(after[object:])
			if m == nil {
				break
			}
			rest := after[object:]
			if !lastObject.MatchString(rest[m[1]:]) {
				// It opens a clause, which those before it may belong to.
				phrase = phrase[:1]
				break
			}
			next := mergePhrase{at: at[2]}
			// The groups are withMethod's, then nextObject's own.
			if m[4] >= 0 {
				next.number = rest[m[4]:m[5]]
				if m[6] >= 0 {
					next.pr = rest[m[6]:m[7]]
				} else {
					next.pr = numberedPR(text, next.number)
				}
			} else {
				next.pr = rest[m[8]:m[9]]
			}
			object += m[1]
			next.methods = methodsAfter(after[object:])
			phrase = append(phrase, next)
		}
		// A method said once, before the first or after the last, is for all.
		verb := verbMethods(text[:at[3]])
		last := phrase[len(phrase)-1].methods
		for _, p := range phrase {
			if len(p.methods) == 0 {
				p.methods = last
			}
			p.methods = slices.Concat(verb, p.methods)
			out = append(out, p)
		}
	}
	return out
}

// agentsOwn reports whether a merge that clause leads to is the agent's own to
// do.
func agentsOwn(clause string) bool {
	will := agentWill.FindStringIndex(clause)
	return will != nil && !operators.MatchString(clause[will[1]-1:])
}

// methodsAfter are the methods named just after a merge's object, which text
// follows.
func methodsAfter(text string) []string {
	m := methodAfter.FindStringSubmatch(text)
	if m == nil {
		return nil
	}
	return methodsIn(m[1] + m[2])
}

// verbMethods are the methods joined to the "merge" that text ends in.
func verbMethods(text string) []string {
	if m := methodVerb.FindStringSubmatch(text); m != nil && m[1] == "" {
		return methodsIn(m[2])
	}
	return nil
}

// methodsIn are the methods that words name.
func methodsIn(words string) []string {
	var out []string
	for _, name := range methodName.FindAllString(words, -1) {
		switch name = strings.ToLower(name); {
		case strings.HasPrefix(name, "squash"):
			out = append(out, inbox.MethodSquash)
		case strings.HasPrefix(name, "rebas"):
			out = append(out, inbox.MethodRebase)
		default:
			out = append(out, inbox.MethodMerge)
		}
	}
	return out
}

// phrasePRs are the pull requests, each once, that the first "merge" in
// phrases with one as its object asks to merge. A later one may be a fallback,
// or the agent's own to do.
func phrasePRs(phrases []mergePhrase) []string {
	first := slices.IndexFunc(phrases, func(p mergePhrase) bool { return p.pr != "" })
	if first < 0 {
		return nil
	}
	var out []string
	for _, p := range phrases[first:] {
		if p.at == phrases[first].at && p.pr != "" && !slices.ContainsFunc(out, func(pr string) bool { return samePR(pr, p.pr) }) {
			out = append(out, p.pr)
		}
	}
	return out
}

// samePR reports whether a and b are URLs of one pull request: GitHub's owner
// and repo names ignore case.
func samePR(a, b string) bool {
	_, a, _ = strings.Cut(a, "://")
	_, b, _ = strings.Cut(b, "://")
	return strings.EqualFold(a, b)
}

// namedMethod is the method that phrases name for the merge of pr, "" when they
// name none, and whether they name several. A phrase about another pull request
// says nothing of this one.
func namedMethod(phrases []mergePhrase, pr string) (method string, several bool) {
	var named []string
	for _, p := range phrases {
		if p.pr != "" && !samePR(p.pr, pr) || p.pr == "" && p.number != "" && !strings.HasSuffix(pr, "/pull/"+p.number) {
			continue
		}
		named = append(named, p.methods...)
	}
	return onlyName(named)
}

// limitedAsk is the ask of a turn that stopped at the account's usage limit,
// with the harness's message.
func limitedAsk(message string) inbox.ReportAsk {
	text := strings.TrimSpace(message)
	if text == "" {
		text = "The account reached its usage limit."
	}
	return inbox.ReportAsk{Kind: inbox.KindLimited, Text: text}
}
