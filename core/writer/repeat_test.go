package writer

import (
	"testing"

	"github.com/dbaggott/crook/core/inbox"
)

func TestRepeats(t *testing.T) {
	const pr = "https://github.com/o/r/pull/1"
	sha2 := "1111111111111111111111111111111111111111"
	open := []inbox.ReportAsk{
		{Kind: inbox.KindMerge, Text: "Merge the PR once its checks pass", Subject: pr, Head: sha, Command: "gh pr merge 1"},
		{Kind: inbox.KindQuestion, Text: "Which colour should the new banner use, red or blue?", Options: []string{"Red", "Blue"}},
	}
	change := func(i int, edit func(a *inbox.ReportAsk)) []inbox.ReportAsk {
		asks := append([]inbox.ReportAsk(nil), open...)
		edit(&asks[i])
		return asks
	}
	cases := []struct {
		name string
		asks []inbox.ReportAsk
		want bool
	}{
		{"identical asks", open, true},
		{"identical asks, one given twice", append(append([]inbox.ReportAsk(nil), open...), open[1]), true},
		{"reworded asks", change(1, func(a *inbox.ReportAsk) { a.Text = "Which colour should the new banner use now, red or blue?" }), true},
		{"a merge's own command", change(0, func(a *inbox.ReportAsk) { a.Command = "gh pr merge 1 --squash" }), true},
		{"another ask's id", change(1, func(a *inbox.ReportAsk) { a.ID = "colour" }), true},
		{"a different count", open[:1], false},
		{"a different kind", change(1, func(a *inbox.ReportAsk) { a.Kind = inbox.KindCheck }), false},
		{"a different subject", change(0, func(a *inbox.ReportAsk) { a.Subject = pr + "0" }), false},
		{"a different head", change(0, func(a *inbox.ReportAsk) { a.Head = sha2 }), false},
		{"a different method", change(0, func(a *inbox.ReportAsk) { a.Method = inbox.MethodRebase }), false},
		{"different options", change(1, func(a *inbox.ReportAsk) { a.Options = []string{"Red", "Green"} }), false},
		{"a different command", change(1, func(a *inbox.ReportAsk) { a.Command = "make banner" }), false},
		{"other words", change(1, func(a *inbox.ReportAsk) { a.Text = "Should I ship the banner today?" }), false},
		{"the asks in another order", []inbox.ReportAsk{open[1], open[0]}, false},
	}
	for _, c := range cases {
		if got := repeats(open, c.asks); got != c.want {
			t.Errorf("%s: repeats = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestSimilar(t *testing.T) {
	cases := []struct {
		a, b string
		want float64
	}{
		{"merge the PR", "merge the PR", 1},
		{"merge  the\nPR", "merge the PR", 1},
		{"a b c d e", "a b c d f", 0.8},
		{"a b c d", "e f g h", 0},
		{"deploy to staging", "deploy to prod", 2.0 * 2 / 6},
	}
	for _, c := range cases {
		if got := similar(c.a, c.b); got != c.want {
			t.Errorf("similar(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}
