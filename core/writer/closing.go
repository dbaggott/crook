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

	// phraseEnd is where what a merge phrase says of the merge ends: with its
	// clause, or where the clause goes on.
	phraseEnd = `(?:$|[\n.,;:!?)(–—]|` + space + `(?:-` + space + `|(?:and|or|then|now|when|whenever|once|if|after|as|at|into|please|yourself|today)` + wordEnd + `))`

	// method is a merge method as a text names it, and methods one or several.
	method  = `(?:squash|rebas)(?:e|ing)?(?:[ -]merg(?:e|ing))?|merge[ -]commit`
	methods = `[-*_` + tick + `]*(?:` + method + `)[*_` + tick + `]*(?:(?:,|/|` + space + `+(?:or|and))` + space + `*(?:a` + space + `+)?[-*_` + tick + `]*(?:` + method + `)[*_` + tick + `]*)*`
)

var (
	lead    = regexp.MustCompile(`^\*\*(Your move|Done):\*\*` + space + `*`)
	nothing = regexp.MustCompile(`(?i)^(nothing|none)[\p{P}\p{S}]*` + space + `*$`)
	closed  = regexp.MustCompile(`(?i)^nothing is running; this session can be closed` + wordEnd)

	fence    = regexp.MustCompile("^[ \t]*(```|~~~)")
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

	// mergeWord finds "merge", its group, where it tells the operator to:
	// opening a clause, or after "is ready to".
	mergeWord = regexp.MustCompile(`(?im)(?:^|[\p{P}\p{S}]` + space + `+|(?:^|` + space + `)(?:and|then|now|please|(?:is|are)(?: now)? ready(?: for you)? to)` + space + `+)[*_]*((?:squash[ -])?merge)(?:[^\p{L}\p{M}\p{Nd}\p{Pc}-]|$)`)
	// clauseEnd ends the clause before it, and unasked is in a clause that
	// asks for no merge now: "don't", "check whether", "tell me when".
	clauseEnd = regexp.MustCompile(`[.;:,!?–—]` + space + `|\n`)
	unasked   = regexp.MustCompile(`(?i)(?:^|[^\p{L}])(?:not|[a-z]+n['’]t|never|whether|if|when|once|until|unless|before)` + wordEnd)
	// What follows "merge" says what to merge. objectURL is a pull request's
	// URL or link, its group, objectNumber a pull request's number, its group,
	// and noObject the pull request already spoken of: "it", "the PR", or
	// nothing before the clause ends or goes on. Anything else is another
	// thing to merge, such as a branch.
	objectURL    = regexp.MustCompile(`(?i)^(?:` + space + `|[][()<>*_:#]|it|the|this|pr|pull request|[0-9]+)*(` + prURL + `)`)
	objectNumber = regexp.MustCompile(`(?i)^[*_]*` + space + `+(?:the` + space + `+)?(?:(?:pr|pull request)` + space + `*#?|#)([1-9][0-9]*)` + wordEnd)
	noObject     = regexp.MustCompile(`(?i)^[*_]*(?:` + space + `+it` + wordEnd +
		`|(?:` + space + `+(?:this|that|(?:(?:the|this|that)` + space + `+)?(?:pr|pull request)))?[*_]*` + space + `*` + phraseEnd + `)`)

	// A method is part of the merge phrase in one of two places. methodVerb is
	// one joined to "merge", which ends the text it is matched on: its groups
	// are an article before it, which makes it a noun ("after the rebase and
	// merge"), and the method. methodAfter is one or several just after the
	// merge's object, its groups: after "with", "by", "using" or "as", or
	// alone in parentheses.
	methodVerb  = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{M}\p{Nd}\p{Pc}-])(?:(the|an?|this|that|its|my|your|our)` + space + `+)?(squash|rebase)[*_` + tick + `]*(?:[ -]|` + space + `+(?:and|&)` + space + `+)[*_]*merge$`)
	methodAfter = regexp.MustCompile(`(?i)^[\p{L}\p{Nd}/#_-]*[])>*_` + tick + `]*,?` + space + `*(?:` +
		`(?:(?:with|by|using|as)` + space + `+(?:a` + space + `+)?|using` + space + `+the` + space + `+)(` + methods + `)(?:` + space + `+(?:it|method|strategy|option)` + wordEnd + `)?(?:` + phraseEnd + `|` + space + `(?:to|so|for|onto|because|since)` + wordEnd + `)` +
		`|\((` + methods + `)\))`)
	methodName = regexp.MustCompile(`(?i)` + method)
	// objectWord is the pull request already spoken of, as the merge's object,
	// or nothing, and spokenOf is one that the clause may go on from.
	objectWord = regexp.MustCompile(`(?i)^[*_]*(?:` + space + `+(?:(?:(?:the|this|that)` + space + `+)?(?:pr|pull request)|it|this|that))?`)
	spokenOf   = regexp.MustCompile(`(?i)^[*_]*` + space + `+(?:it|(?:(?:the|this|that)` + space + `+)?(?:pr|pull request))(?:$|[*_.,;:!?)(–—]|` + space + `)`)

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
	call, called := readMerge(a.Command, a.Text)
	if !called {
		var spans []string
		for _, m := range mergeSpan.FindAllStringSubmatch(a.Text, -1) {
			spans = append(spans, strings.ReplaceAll(m[1], "\n", " "))
		}
		call, called = readMerge(strings.Join(spans, "\n"), a.Text)
	}
	phrases := mergePhrases(a.Text)
	pr := askedMerge(phrases)
	if (called || pr != "") && call.head == "" && !call.unread {
		call.head, call.unread = namedCommit(a.Text)
	}
	subject := pr
	if call.url != "" || call.number != "" {
		subject = call.url
	}
	if (called || pr != "") && call.method == "" && !call.unread {
		call.method, call.unread = namedMethod(phrases, subject)
	}
	a.Subject = pullRequest.FindString(a.Text)
	switch {
	case call.unread:
		// Merge could be of another commit or pull request than the agent named,
		// or by another method.
		a.Kind = inbox.KindCheck
	case called || pr != "":
		a.Kind, a.Subject, a.Head, a.Method = inbox.KindMerge, subject, call.head, call.method
	case questionMark.MatchString(a.Text) || questionVerb.MatchString(a.Text):
		a.Kind = inbox.KindQuestion
	default:
		a.Kind = inbox.KindCheck
	}
	return a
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

// readMerge reads the first `gh pr merge` in the shell text s, together with
// every later one for the same pull request, and whether there is one. A number
// alone is that of the pull request text names with it.
func readMerge(s, text string) (mergeCall, bool) {
	commands, ok := shellCommands(s)
	if !ok {
		called := mergeCommand.MatchString(s)
		return mergeCall{unread: called}, called
	}
	var calls []mergeArgs
	for _, words := range commands {
		for i := range words {
			if len(words) >= i+3 && slices.Equal(words[i:i+3], []string{"gh", "pr", "merge"}) {
				c := readMergeArgs(words[i+3:])
				if c.url == "" && c.number != "" {
					c.url = numberedPR(text, c.number)
				}
				calls = append(calls, c)
				break
			}
		}
	}
	if len(calls) == 0 {
		return mergeCall{}, false
	}
	call := mergeCall{mergeTarget: calls[0].mergeTarget}
	var heads, methods []string
	for _, c := range calls {
		if c.same(call.mergeTarget) {
			heads, methods = append(heads, c.heads...), append(methods, c.methods...)
			call.unread = call.unread || c.unread
		}
	}
	var severalHeads, severalMethods bool
	call.head, severalHeads = onlyName(heads)
	call.method, severalMethods = onlyName(methods)
	call.unread = call.unread || severalHeads || severalMethods
	return call, true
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

// numberedPR is the pull request with number that text names, or "".
func numberedPR(text, number string) string {
	for _, pr := range pullRequest.FindAllString(text, -1) {
		if strings.HasSuffix(pr, "/pull/"+number) {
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

// mergePhrase is a place where a text tells the operator to merge.
type mergePhrase struct {
	// pr is the pull request it asks to merge, "" when it leaves open which,
	// and number the pull request's number, when it gives that.
	pr, number string
	// methods are those it names.
	methods []string
}

// mergePhrases are the merge phrases of text that ask for the merge of a pull
// request now.
func mergePhrases(text string) []mergePhrase {
	var out []mergePhrase
	for _, at := range mergeWord.FindAllStringSubmatchIndex(text, -1) {
		before, after := text[:at[2]], text[at[3]:]
		clause := before
		if ends := clauseEnd.FindAllStringIndex(clause, -1); ends != nil {
			clause = clause[ends[len(ends)-1][1]:]
		}
		if unasked.MatchString(clause) {
			continue
		}
		var p mergePhrase
		object := len(objectWord.FindString(after))
		if m := objectURL.FindStringSubmatchIndex(after); m != nil {
			p.pr, object = after[m[2]:m[3]], m[3]
		} else if m := objectNumber.FindStringSubmatchIndex(after); m != nil {
			p.number, object = after[m[2]:m[3]], m[3]
			p.pr = numberedPR(text, p.number)
		} else if noObject.MatchString(after) {
			if only := onlyPR(text); strings.Contains(before, only) {
				p.pr = only
			}
		} else if !spokenOf.MatchString(after) && !methodAfter.MatchString(after[object:]) {
			// Something else is merged, such as a branch.
			continue
		}
		if m := methodVerb.FindStringSubmatch(text[:at[3]]); m != nil && m[1] == "" {
			p.methods = append(p.methods, methodsIn(m[2])...)
		}
		if m := methodAfter.FindStringSubmatch(after[object:]); m != nil {
			p.methods = append(p.methods, methodsIn(m[1]+m[2])...)
		}
		out = append(out, p)
	}
	return out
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

// askedMerge is the pull request that phrases ask to merge, or "" when they
// ask for no merge, or leave open of which pull request.
func askedMerge(phrases []mergePhrase) string {
	for _, p := range phrases {
		if p.pr != "" {
			return p.pr
		}
	}
	return ""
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
func limitedAsk(message string) inbox.LabelAsk {
	text := strings.TrimSpace(message)
	if text == "" {
		text = "The account reached its usage limit."
	}
	return inbox.LabelAsk{Kind: inbox.KindLimited, Text: text}
}
