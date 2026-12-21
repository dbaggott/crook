package writer

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dbaggott/crook/core/inbox"
)

// Each example under protocol/examples/closing-line/ is a final message,
// <case>.md, and the label it gives, <case>.json.
func TestClosingLineExamples(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(examples, "*.md"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no examples: %v", err)
	}
	labels, _ := filepath.Glob(filepath.Join(examples, "*.json"))
	if len(labels) != len(files) {
		t.Errorf("%d messages and %d labels", len(files), len(labels))
	}
	end := drivers(t)[0].end
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			f := newHC("")
			f.run(t, "claude", end(t, read(t, file)))
			wantLabel(t, f.written(t), label(t, strings.TrimSuffix(file, ".md")+".json"))
		})
	}
}

func TestClosingAsks(t *testing.T) {
	const (
		check, question, merge = inbox.KindCheck, inbox.KindQuestion, inbox.KindMerge
		closed                 = "nothing is running; this session can be closed. Merged https://github.com/o/r/pull/7."
	)
	type asks = []inbox.LabelAsk
	for _, c := range []struct {
		name, message string
		want          asks
	}{
		{"done, with the PR it names", "**Done:** " + closed, asks{{Kind: inbox.KindDone, Text: closed, Subject: "https://github.com/o/r/pull/7"}}},
		{"done, with something running", "**Done:** the watcher runs until https://github.com/o/r/pull/7 merges.", nil},

		{"a list after an inline action", "**Your move:** merge https://github.com/a/b/pull/1.\n\nNotes:\n- foo",
			asks{{Kind: merge, Text: "merge https://github.com/a/b/pull/1.", Subject: "https://github.com/a/b/pull/1"}}},
		{"a + list, indented", "**Your move:**\n\n  + do a\n  + do b\n\nThen I will wait.", asks{{Kind: check, Text: "do a"}, {Kind: check, Text: "do b"}}},
		{"a 1) list", "**Your move:**\n1) do a\n2) say which", asks{{Kind: check, Text: "do a"}, {Kind: question, Text: "say which"}}},
		{"a list within an item", "**Your move:**\n- do a\n  - and b\n- do c", asks{{Kind: check, Text: "do a\n  - and b"}, {Kind: check, Text: "do c"}}},
		{"a list that starts on the line", "**Your move:** - do a\n- do b", asks{{Kind: check, Text: "do a"}, {Kind: check, Text: "do b"}}},

		{"a tilde fence", "**Your move:** merge\n\n~~~\ngh pr merge 1\n~~~", asks{{Kind: merge, Text: "merge", Command: "gh pr merge 1"}}},
		{"a fence closes on its own delimiter", "**Your move:** run it\n\n```\necho ~~~\n```\nlater", asks{{Kind: check, Text: "run it", Command: "echo ~~~"}}},
		{"a command alone", "**Your move:**\n```\nmake it\n```", asks{{Kind: check, Text: "make it", Command: "make it"}}},
		{"an indented command", "**Your move:**\n- run\n  ```\n  a\n    b\n  ```", asks{{Kind: check, Text: "run", Command: "a\n  b"}}},
		{"a merge in a code span", "**Your move:** run `gh pr merge`", asks{{Kind: merge, Text: "run `gh pr merge`"}}},

		{"a merge names the PR its command merges", "**Your move:** https://github.com/o/r/pull/4 merged; now merge https://github.com/o/r/pull/5:\n\n```\ngh pr merge 5 --repo o/r --squash\n```",
			asks{{Kind: merge, Text: "https://github.com/o/r/pull/4 merged; now merge https://github.com/o/r/pull/5:", Subject: "https://github.com/o/r/pull/5", Command: "gh pr merge 5 --repo o/r --squash"}}},
		{"a merge names the PR its code span merges", "**Your move:** after https://github.com/o/r/pull/4, run `gh pr merge 6 --repo o/s.x --auto`",
			asks{{Kind: merge, Text: "after https://github.com/o/r/pull/4, run `gh pr merge 6 --repo o/s.x --auto`", Subject: "https://github.com/o/s.x/pull/6"}}},
		{"a merge command with no --repo", "**Your move:** merge https://github.com/o/r/pull/4\n\n```\ngh pr merge 4 --squash\n```",
			asks{{Kind: merge, Text: "merge https://github.com/o/r/pull/4", Subject: "https://github.com/o/r/pull/4", Command: "gh pr merge 4 --squash"}}},
		{"another ask names its first PR", "**Your move:** check https://github.com/o/r/pull/4 before gh pr merge 5 --repo o/r",
			asks{{Kind: check, Text: "check https://github.com/o/r/pull/4 before gh pr merge 5 --repo o/r", Subject: "https://github.com/o/r/pull/4"}}},

		{"a merge's head", "**Your move:** merge\n\n```\ngh pr merge 5 --repo o/r --squash --match-head-commit " + sha + "\n```",
			asks{{Kind: merge, Text: "merge", Subject: "https://github.com/o/r/pull/5", Command: "gh pr merge 5 --repo o/r --squash --match-head-commit " + sha, Head: sha}}},
		{"a head in the text alone", "**Your move:** run `gh pr merge 5 --repo o/r --match-head-commit " + sha + "`",
			asks{{Kind: merge, Text: "run `gh pr merge 5 --repo o/r --match-head-commit " + sha + "`", Subject: "https://github.com/o/r/pull/5", Head: sha}}},
		{"a head in capitals", "**Your move:** merge\n\n```\ngh pr merge 5 --repo o/r --match-head-commit " + strings.ToUpper(sha) + "\n```",
			asks{{Kind: merge, Text: "merge", Subject: "https://github.com/o/r/pull/5", Command: "gh pr merge 5 --repo o/r --match-head-commit " + strings.ToUpper(sha), Head: sha}}},
		{"a head too long", "**Your move:** merge\n\n```\ngh pr merge 5 --repo o/r --match-head-commit " + sha + "0\n```",
			asks{{Kind: merge, Text: "merge", Subject: "https://github.com/o/r/pull/5", Command: "gh pr merge 5 --repo o/r --match-head-commit " + sha + "0"}}},
		{"a head on another ask", "**Your move:** check it\n\n```\ngit log --match-head-commit " + sha + "\n```",
			asks{{Kind: check, Text: "check it", Command: "git log --match-head-commit " + sha}}},

		{"nothing", "**Your move:** nothing", nil},
		{"none, with a full stop", "**Your move:** None.", nil},
		{"nothing, in capitals", "**Your move:** NOTHING!", nil},
		{"nothing more than", "**Your move:** nothing more than a look at https://github.com/o/r/pull/4",
			asks{{Kind: check, Text: "nothing more than a look at https://github.com/o/r/pull/4", Subject: "https://github.com/o/r/pull/4"}}},

		{"the last line counts", "**Your move:** do a\n\n**Done:** the build runs.", nil},
		{"no closing line", "All done.", nil},
		{"a space that is not ASCII's", "**Your move:**\u00a0none\u00a0", nil},
		{"a verb is a whole word", "**Your move:** sayé", asks{{Kind: check, Text: "sayé"}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, ok := closingAsks(c.message)
			if !ok || !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %+v, %t\nwant %+v", got, ok, c.want)
			}
		})
	}
}

// An agent may ask for a merge in its own words, as long as it names the pull
// request. "" is no merge.
func TestMergeInWords(t *testing.T) {
	const pr4, pr5 = "https://github.com/o/r/pull/4", "https://github.com/o/r/pull/5"
	for text, want := range map[string]string{
		"merge " + pr5: pr5,
		"Merge [PR 5](" + pr5 + ") when you like.":             pr5,
		"**merge** " + pr5:                                     pr5,
		"squash-merge " + pr5:                                  pr5,
		"review and merge " + pr5:                              pr5,
		"please merge " + pr5:                                  pr5,
		pr5 + " is approved; merge it":                         pr5,
		pr5 + " is ready to merge.":                            pr5,
		"PR " + pr5 + " is ready for you to merge.":            pr5,
		"merge " + pr5 + ", or do you want changes?":           pr5,
		pr4 + " merged; now merge " + pr5:                      pr5,
		pr4 + " has landed, and " + pr5 + " is ready to merge": pr5,

		"look at " + pr5:                             "",
		"merge it":                                   "",
		"check " + pr5 + " before you merge it":      "",
		"don't merge " + pr5 + " yet":                "",
		pr5 + " is not ready to merge":               "",
		"answer whether I should merge " + pr5 + "?": "",
		"resolve the merge conflict in " + pr5:       "",
		"turn on auto-merge for " + pr5:              "",
		"wait: merge-queue is stuck on " + pr5:       "",
		"check that " + pr5 + " merged":              "",
	} {
		got, ok := closingAsks("**Your move:** " + text)
		if !ok || len(got) != 1 {
			t.Fatalf("%q: asks %+v, %t", text, got, ok)
		}
		if merge := got[0].Kind == inbox.KindMerge; merge != (want != "") || merge && got[0].Subject != want {
			t.Errorf("%q: got %+v, want the merge of %q", text, got[0], want)
		}
	}
}

// A lead with no action declares nothing, so the turn stays as it was.
func TestALeadWithNoActionWritesNothing(t *testing.T) {
	for _, message := range []string{"**Your move:**", "**Your move:** \n\n"} {
		f := newHC(at(5, false))
		f.run(t, "claude", drivers(t)[0].end(t, message))
		f.wantNothing(t)
	}
}
