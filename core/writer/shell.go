package writer

import (
	"strings"
	"unicode"
)

// shellCommands are the words of each simple command in s, with their quotes
// removed and nothing expanded. Redirections and parentheses stay in the words
// they are in. It is false when a quote is left open, so that where the words
// end can't be told.
func shellCommands(s string) ([][]string, bool) {
	var (
		commands [][]string
		words    []string
		word     strings.Builder
		inWord   bool
		quote    rune
	)
	endWord := func() {
		if inWord {
			words = append(words, word.String())
		}
		word.Reset()
		inWord = false
	}
	endCommand := func() {
		endWord()
		if words != nil {
			commands = append(commands, words)
		}
		words = nil
	}
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case r == '\\' && quote != '\'' && i+1 < len(rs):
			next := rs[i+1]
			if quote == '"' && !strings.ContainsRune("$`\"\\\n", next) {
				word.WriteRune(r)
				continue
			}
			i++
			if next != '\n' {
				word.WriteRune(next)
				inWord = true
			}
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				word.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote, inWord = r, true
		case strings.ContainsRune("\n;&|", r):
			endCommand()
		case unicode.IsSpace(r):
			endWord()
		case r == '#' && !inWord:
			for i+1 < len(rs) && rs[i+1] != '\n' {
				i++
			}
		default:
			word.WriteRune(r)
			inWord = true
		}
	}
	endCommand()
	return commands, quote == 0
}
