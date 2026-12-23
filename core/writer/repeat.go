package writer

import (
	"slices"
	"strings"

	"github.com/dbaggott/crook/core/inbox"
)

// similarWords is the least similarity, in similar's measure, of two texts that
// say the same in other words.
const similarWords = 0.8

// repeats reports whether asks repeat open, the asks of an earlier turn: their
// distinct asks pair up in order, each with the same kind, subject, head,
// method, options and command, and a similar text. A merge ask's command is left out:
// the core composes its own. This is the rule protocol/contract.md states.
func repeats(open, asks []inbox.ReportAsk) bool {
	a, b := inbox.DistinctAsks(open), inbox.DistinctAsks(asks)
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !sameAsk(a[i], b[i]) {
			return false
		}
	}
	return true
}

// sameAsk reports whether b asks what a does, perhaps in other words.
func sameAsk(a, b inbox.ReportAsk) bool {
	return a.Kind == b.Kind && a.Subject == b.Subject && a.Head == b.Head && a.Method == b.Method &&
		slices.Equal(a.Options, b.Options) &&
		(a.Kind == inbox.KindMerge || a.Command == b.Command) &&
		similar(a.Text, b.Text) >= similarWords
}

// similar is how alike two texts are, from 0 to 1, over their words: twice the
// length of their longest common subsequence of words over their total count
// of words.
func similar(a, b string) float64 {
	x, y := strings.Fields(a), strings.Fields(b)
	if len(x)+len(y) == 0 {
		return 1
	}
	// row[j] is the longest common subsequence of the words so far of x and
	// the first j of y.
	row := make([]int, len(y)+1)
	for _, w := range x {
		diagonal := 0
		for j := range y {
			above := row[j+1]
			if w == y[j] {
				row[j+1] = diagonal + 1
			} else {
				row[j+1] = max(row[j+1], row[j])
			}
			diagonal = above
		}
	}
	return 2 * float64(row[len(y)]) / float64(len(x)+len(y))
}
