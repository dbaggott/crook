package writer

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dbaggott/crook/core/inbox"
	"github.com/dbaggott/crook/core/store"
)

// Each example under protocol/examples/closing-line/ is a final message,
// <case>.md, and the report it makes, <case>.json.
func TestClosingLineExamples(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(examples, "*.md"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no examples: %v", err)
	}
	reports, _ := filepath.Glob(filepath.Join(examples, "*.json"))
	if len(reports) != len(files) {
		t.Errorf("%d messages and %d reports", len(files), len(reports))
	}
	end := drivers(t)[0].end
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			f := newHC(t, "")
			f.run(t, "claude", end(t, read(t, file)))
			wantReport(t, f.written(t), parsed(t, strings.TrimSuffix(file, ".md")+".json"))
		})
	}
}

func TestClosingAsks(t *testing.T) {
	const (
		check, question, merge = inbox.KindCheck, inbox.KindQuestion, inbox.KindMerge
		closed                 = "nothing is running; this session can be closed. Merged https://github.com/o/r/pull/7."
	)
	type asks = []inbox.ReportAsk
	for _, c := range []struct {
		name, message string
		want          asks
	}{
		{"done, with the PR it names", "**Done:** " + closed, asks{{Kind: inbox.KindDone, Text: closed, Subject: "https://github.com/o/r/pull/7"}}},
		{"done, and no more", "**Done:** Nothing is running", asks{{Kind: inbox.KindDone, Text: "Nothing is running"}}},
		{"done, with what was answered", "**Done:** nothing is running. I explained the failure; is there more to discuss or do?",
			asks{{Kind: inbox.KindDone, Text: "nothing is running. I explained the failure; is there more to discuss or do?"}}},
		{"done, with an exception", "**Done:** nothing is running but the review watch.", nil},
		{"done, with an exception after a comma", "**Done:** nothing is running, except the review watch.", nil},
		{"done, with something running", "**Done:** the watcher runs until https://github.com/o/r/pull/7 merges.", nil},

		{"a list after an inline action", "**Your move:** merge https://github.com/a/b/pull/1.\n\nNotes:\n- foo",
			asks{{Kind: merge, Text: "merge https://github.com/a/b/pull/1.", Subject: "https://github.com/a/b/pull/1"}}},
		{"a + list, indented", "**Your move:**\n\n  + do a\n  + do b\n\nThen I will wait.", asks{{Kind: check, Text: "do a"}, {Kind: check, Text: "do b"}}},
		{"a 1) list", "**Your move:**\n1) do a\n2) say which", asks{{Kind: check, Text: "do a"}, {Kind: question, Text: "say which"}}},
		{"a list within an item", "**Your move:**\n- do a\n  - and b\n- do c", asks{{Kind: check, Text: "do a\n  - and b"}, {Kind: check, Text: "do c"}}},
		{"a list that starts on the line", "**Your move:** - do a\n- do b", asks{{Kind: check, Text: "do a"}, {Kind: check, Text: "do b"}}},

		{"choices beneath a question", "**Your move:** which colour?\n- Red\n- Blue\n\nEither works.", asks{{Kind: question, Text: "which colour?", Options: []string{"Red", "Blue"}}}},
		{"choices after a blank line", "**Your move:** which colour?\n\n1. Red\n\n2. Blue\n   or navy\n\nEither works.", asks{{Kind: question, Text: "which colour?", Options: []string{"Red", "Blue or navy"}}}},
		{"choices of a question in bold", "**Your move:** **Which colour?**\n- Red\n- Blue", asks{{Kind: question, Text: "**Which colour?**", Options: []string{"Red", "Blue"}}}},
		{"choices of a question beneath the lead", "**Your move:**\n\nWhich colour?\n- Red\n- Blue", asks{{Kind: question, Text: "Which colour?", Options: []string{"Red", "Blue"}}}},
		{"questions with choices of their own", "**Your move:**\n1. Which colour?\n   - Red\n   - Blue\n2. Which size?\n\n   - Small\n   - Large\n3. do a",
			asks{{Kind: question, Text: "Which colour?", Options: []string{"Red", "Blue"}}, {Kind: question, Text: "Which size?", Options: []string{"Small", "Large"}}, {Kind: check, Text: "do a"}}},
		{"a choice to merge", "**Your move:** what now?\n- Merge https://github.com/o/r/pull/4\n- Wait", asks{{Kind: question, Text: "what now?", Options: []string{"Merge https://github.com/o/r/pull/4", "Wait"}}}},
		{"choices after more text than the question", "**Your move:** which colour? I'd need\nthe hex code.\n- Red\n- Blue", asks{{Kind: question, Text: "which colour? I'd need\nthe hex code.", Options: []string{"Red", "Blue"}}}},
		{"a list beneath a line that ends in : after a question", "**Your move:** is this right? **I changed:**\n- a\n- b", asks{{Kind: question, Text: "is this right? **I changed:**\n- a\n- b"}}},
		{"a list beneath a sentence with no question", "**Your move:** pick a colour.\n- Red\n- Blue", asks{{Kind: question, Text: "pick a colour.\n- Red\n- Blue"}}},
		{"a list beneath a later paragraph than the question", "**Your move:**\n1. Which colour?\n\n   I did this.\n   - a\n   - b\n2. do c",
			asks{{Kind: question, Text: "Which colour?\n\n   I did this.\n   - a\n   - b"}, {Kind: check, Text: "do c"}}},
		{"a list beneath a name with a ?", "**Your move:** try `valid?` in each.\n- a\n- b", asks{{Kind: question, Text: "try `valid?` in each.\n- a\n- b"}}},
		{"choices of a question that ends in a name", "**Your move:** did you mean `valid?`\n- Yes\n- No", asks{{Kind: question, Text: "did you mean `valid?`", Options: []string{"Yes", "No"}}}},
		{"text after the choices", "**Your move:** which colour?\n- Red\n- Blue\nOr name one.", asks{{Kind: question, Text: "which colour?\nOr name one.", Options: []string{"Red", "Blue"}}}},
		{"a command beneath the choices", "**Your move:** did it work?\n- Yes\n- No\n\n```\nmake it\n```", asks{{Kind: question, Text: "did it work?", Command: "make it", Options: []string{"Yes", "No"}}}},
		{"a command above the choices", "**Your move:** did it work?\n\n```\nmake it\n```\n\n- Yes\n- No", asks{{Kind: question, Text: "did it work?", Command: "make it", Options: []string{"Yes", "No"}}}},
		{"a list beneath a question with no ? at its end", "**Your move:** answer these:\n- Which?\n- When?", asks{{Kind: question, Text: "answer these:\n- Which?\n- When?"}}},
		{"the same after a blank line", "**Your move:** answer these:\n\n- Which?\n- When?", asks{{Kind: question, Text: "answer these:\n\n- Which?\n- When?"}}},
		{"a list beneath a check", "**Your move:** try these:\n- a\n- b", asks{{Kind: check, Text: "try these:\n- a\n- b"}}},
		{"the same after a blank line, with a command", "**Your move:** try these:\n\n- a\n- b\n\n```\nmake it\n```", asks{{Kind: check, Text: "try these:\n\n- a\n- b", Command: "make it"}}},
		{"a list beneath a merge", "**Your move:** merge https://github.com/o/r/pull/4:\n- it is green", asks{{Kind: merge, Text: "merge https://github.com/o/r/pull/4:\n- it is green", Subject: "https://github.com/o/r/pull/4"}}},
		{"the same after a blank line and a ?", "**Your move:** ready to merge https://github.com/o/r/pull/4?\n\n- it is green\n\n```\ngh pr merge 4 --repo o/r\n```",
			asks{{Kind: merge, Text: "ready to merge https://github.com/o/r/pull/4?\n\n- it is green", Subject: "https://github.com/o/r/pull/4", Command: "gh pr merge 4 --repo o/r"}}},
		{"a list after another paragraph", "**Your move:** which colour?\n\nWhat I did:\n- a", asks{{Kind: question, Text: "which colour?"}}},

		{"a tilde fence", "**Your move:** merge\n\n~~~\ngh pr merge 1\n~~~", asks{{Kind: merge, Text: "merge", Command: "gh pr merge 1"}}},
		{"a fence closes on its own delimiter", "**Your move:** run it\n\n```\necho ~~~\n```\nlater", asks{{Kind: check, Text: "run it", Command: "echo ~~~"}}},
		{"a code span in a fenced block", "```\n```make test``` passes\n```\n\n**Your move:** may I merge?", asks{{Kind: question, Text: "may I merge?"}}},
		{"a code span beneath the lead", "**Your move:** run:\n```make test```", asks{{Kind: check, Text: "run:\n```make test```"}}},
		{"a fence of four backticks", "**Your move:** run it\n\n````sh\nmake it\n````", asks{{Kind: check, Text: "run it", Command: "make it"}}},
		{"a command alone", "**Your move:**\n```\nmake it\n```", asks{{Kind: check, Text: "make it", Command: "make it"}}},
		{"an indented command", "**Your move:**\n- run\n  ```\n  a\n    b\n  ```", asks{{Kind: check, Text: "run", Command: "a\n  b"}}},
		{"a merge in a code span", "**Your move:** run `gh pr merge`", asks{{Kind: merge, Text: "run `gh pr merge`"}}},

		{"a merge names the PR its command merges", "**Your move:** https://github.com/o/r/pull/4 merged; now merge https://github.com/o/r/pull/5:\n\n```\ngh pr merge 5 --repo o/r --squash\n```",
			asks{{Kind: merge, Text: "https://github.com/o/r/pull/4 merged; now merge https://github.com/o/r/pull/5:", Subject: "https://github.com/o/r/pull/5", Command: "gh pr merge 5 --repo o/r --squash", Method: "squash"}}},
		{"a merge names the PR its code span merges", "**Your move:** after https://github.com/o/r/pull/4, run `gh pr merge 6 --repo o/s.x --auto`",
			asks{{Kind: merge, Text: "after https://github.com/o/r/pull/4, run `gh pr merge 6 --repo o/s.x --auto`", Subject: "https://github.com/o/s.x/pull/6"}}},
		{"a merge command with no --repo", "**Your move:** merge https://github.com/o/r/pull/4\n\n```\ngh pr merge 4 --squash\n```",
			asks{{Kind: merge, Text: "merge https://github.com/o/r/pull/4", Subject: "https://github.com/o/r/pull/4", Command: "gh pr merge 4 --squash", Method: "squash"}}},
		{"another ask names its first PR", "**Your move:** check https://github.com/o/r/pull/4 before gh pr merge 5 --repo o/r",
			asks{{Kind: check, Text: "check https://github.com/o/r/pull/4 before gh pr merge 5 --repo o/r", Subject: "https://github.com/o/r/pull/4"}}},

		{"a merge's head", "**Your move:** merge\n\n```\ngh pr merge 5 --repo o/r --squash --match-head-commit " + sha + "\n```",
			asks{{Kind: merge, Text: "merge", Subject: "https://github.com/o/r/pull/5", Command: "gh pr merge 5 --repo o/r --squash --match-head-commit " + sha, Head: sha, Method: "squash"}}},
		{"a head in the text alone", "**Your move:** run `gh pr merge 5 --repo o/r --match-head-commit " + sha + "`",
			asks{{Kind: merge, Text: "run `gh pr merge 5 --repo o/r --match-head-commit " + sha + "`", Subject: "https://github.com/o/r/pull/5", Head: sha}}},
		{"a head in capitals", "**Your move:** merge\n\n```\ngh pr merge 5 --repo o/r --match-head-commit " + strings.ToUpper(sha) + "\n```",
			asks{{Kind: merge, Text: "merge", Subject: "https://github.com/o/r/pull/5", Command: "gh pr merge 5 --repo o/r --match-head-commit " + strings.ToUpper(sha), Head: sha}}},
		{"a head too long", "**Your move:** merge\n\n```\ngh pr merge 5 --repo o/r --match-head-commit " + sha + "0\n```",
			asks{{Kind: check, Text: "merge", Command: "gh pr merge 5 --repo o/r --match-head-commit " + sha + "0"}}},
		{"a head on another ask", "**Your move:** check it\n\n```\ngit log --match-head-commit " + sha + "\n```",
			asks{{Kind: check, Text: "check it", Command: "git log --match-head-commit " + sha}}},

		{"nothing", "**Your move:** nothing", nil},
		{"none, with a full stop", "**Your move:** None.", nil},
		{"nothing, in capitals", "**Your move:** NOTHING!", nil},
		{"nothing more than", "**Your move:** nothing more than a look at https://github.com/o/r/pull/4",
			asks{{Kind: check, Text: "nothing more than a look at https://github.com/o/r/pull/4", Subject: "https://github.com/o/r/pull/4"}}},

		{"the last line counts", "**Your move:** do a\n\n**Done:** the build runs.", nil},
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
		"Merge [PR 5](" + pr5 + ") when you like.": pr5,

		// A pull request by a name, and one whose URL comes after a condition.
		"Merge [the app PR](" + pr5 + ")":                                        pr5,
		"Merge the `app` PR with a squash.\nIt is " + pr5:                        pr5,
		"Merge the app PR " + pr5 + " with a squash":                             pr5,
		"Merge the app PR once CI passes: " + pr5:                                pr5,
		"Merge the PR when you're ready: **" + pr5 + "**":                        pr5,
		"Review the app PR, and merge it once it's green: " + pr5 + ".":          pr5,
		"Don't merge the app PR yet: " + pr5:                                     pr5,
		"Merge the app PR after " + pr5:                                          pr5,
		"Merge the branch PR " + pr5 + " needs":                                  pr5,
		"Merge the release notes into the PR: " + pr5:                            pr5,
		"Merge this into PR " + pr5:                                              pr5,
		"Merge the release branch once PR " + pr5 + " lands":                     pr5,
		"Merge the changes since PR " + pr5:                                      pr5,
		"Merge this branch into main: " + pr5:                                    pr5,
		"Merge that fix into the release branch, then check the docs: " + pr5:    pr5,
		"Merge it once CI passes: " + pr5:                                        pr5,
		"Merge the infra PR: " + pr5 + ", then the app PR: " + pr4:               "",
		"Review " + pr5 + ", and merge the infra PR":                             pr5,
		"Merge the infra PR. The app PR waits: " + pr5:                           pr5,
		"Merge the app PR once CI passes, then review the follow-up: " + pr5:     pr5,
		"Merge the app PR once CI passes and review the follow-up: " + pr5:       pr5,
		"Review the app PR, and I'll squash and merge it once CI passes: " + pr5: pr5,
		"Approve the app PR and I will review and merge it once you do: " + pr5:  pr5,
		"Hold the app PR, and merge it once I say so: " + pr5:                    pr5,
		"Hold off on the infra change. Merge the app PR once I say so: " + pr5:   pr5,
		"Review " + pr5 + ", and I'll squash and merge it once CI passes":        pr5,
		"Review " + pr5 + ", and we're going to review and merge it":             pr5,
		"I rebased " + pr5 + " and it is ready to merge":                         pr5,
		"I'll clean up after you review and merge " + pr5:                        pr5,
		"I'll wait here and please merge " + pr5:                                 pr5,
		"I'll watch it, merge " + pr5:                                            pr5,
		"Review the app PR, and merge it once the infra PR lands: " + pr5:        pr5,
		"Review the app PR, and merge it once this lands: " + pr5:                pr5,
		"Review the app PR, and merge it once #12 lands: " + pr5:                 "",
		"Review the app PR, and merge it, but not yet: " + pr5:                   pr5,
		"**merge** " + pr5:                           pr5,
		"squash-merge " + pr5:                        pr5,
		"review and merge " + pr5:                    pr5,
		"please merge " + pr5:                        pr5,
		pr5 + " is approved; merge it":               pr5,
		pr5 + " is ready to merge.":                  pr5,
		"PR " + pr5 + " is ready for you to merge.":  pr5,
		"merge " + pr5 + ", or do you want changes?": pr5,
		pr4 + " merged; now merge " + pr5:            pr5,

		pr4 + " is ready to merge. " + pr4 + " has the notes.": pr4,
		"when CI is green, merge " + pr5:                       pr5,
		"don't wait for CI, merge " + pr5:                      pr5,

		pr5 + " is ready to merge into main":                      pr5,
		pr5 + " has two approvals. Merge the PR":                  pr5,
		pr4 + " landed, so please merge PR 5: it follows. " + pr5: pr5,

		// "merge" has another object.
		"merge main into " + pr5 + " and push":          pr5,
		"merge my branch after " + pr4 + " lands":       pr4,
		pr5 + " is behind: merge main":                  pr5,
		pr5 + " is behind: merge this branch":           pr5,
		pr5 + " needs a template: merge the PR's fixes": pr5,
		"look at " + pr4 + ", then merge PR 6":          "",
		"merge it into " + pr5:                          pr5,

		// Which pull request is left open.
		pr4 + " is ready to merge. " + pr5 + " is in review":   "",
		pr4 + " has landed, and " + pr5 + " is ready to merge": "",
		"don't squash and merge " + pr5 + " yet":               pr5,
		"check whether " + pr5 + " is ready to merge":          pr5,
		"tell me when " + pr5 + " is ready to merge":           pr5,
		"look at " + pr5 + ": merge conflicts need your call":  "",
		"look at " + pr5:                             "",
		"merge it":                                   "",
		"check " + pr5 + " before you merge it":      pr5,
		"don't merge " + pr5 + " yet":                pr5,
		pr5 + " is not ready to merge":               pr5,
		"answer whether I should merge " + pr5 + "?": "",
		"resolve the merge conflict in " + pr5:       "",
		"turn on auto-merge for " + pr5:              "",
		"wait: merge-queue is stuck on " + pr5:       "",
		"check that " + pr5 + " merged":              "",

		// One pull request and the word "merge" are enough, but in a question.
		"merge the up-for-grabs ferry form pull request, which has now had two code reviews: " + pr5: pr5,
		"The review is done, so " + pr5 + " can merge":                                               pr5,
		"merge the ferry form PR: `" + pr5 + "`":                                                     pr5,
		"should the ferry form PR get a review before you merge it? " + pr5:                          "",
		"merge the ferry form PR after " + pr4 + ": " + pr5:                                          "",
		"merge the ferry form PR":                                                                    "",

		"Approve and merge the infra PR: " + pr5:                    pr5,
		"The ferry form PR (" + pr5 + ") can merge.":                pr5,
		"Merge the infra PR #12, then review the follow-up: " + pr5: "",
		"If CI passes then merge PR 6, and review " + pr5:           "",
		"You can merge #12 now. Still in review: " + pr5:            "",
		"acme/web#12 can merge before " + pr5:                       "",
		"PRs 12 and 13 can merge before " + pr5:                     "",
		"look at the change to merge.go in " + pr5:                  "",
		"add the `squash-merge` label to " + pr5:                    "",

		// The word in code, or a pull request there, is not the agent's request.
		"paste `take " + pr5 + " to merge` in a new session":                    "",
		"run `review " + pr5 + "` in a new session. I'm watching for the merge": "",
		"check `git merge` still works on " + pr5:                               "",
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

// A commit named in words is the one merged, and one that can't be read in
// full leaves the ask with no Merge.
func TestMergeCommitInWords(t *testing.T) {
	const pr5 = "https://github.com/o/r/pull/5"
	other := strings.Repeat("0a", 20)
	for text, want := range map[string]struct{ kind, head string }{
		"merge " + pr5 + " at `" + sha + "`":                          {inbox.KindMerge, sha},
		"merge " + pr5 + " at commit " + strings.ToUpper(sha) + ".":   {inbox.KindMerge, sha},
		"merge " + pr5 + "/commits/" + sha:                            {inbox.KindMerge, sha},
		"run `gh pr merge 5 -R o/r`, approved at " + sha:              {inbox.KindMerge, sha},
		"merge " + pr5 + " at commit abc1234":                         {inbox.KindCheck, ""},
		"merge the ferry form PR, reviewed at abc1234: " + pr5:        {inbox.KindCheck, ""},
		"merge " + pr5 + " (abc1234)":                                 {inbox.KindCheck, ""},
		"merge " + pr5 + " at commit 1234567":                         {inbox.KindCheck, ""},
		"merge " + pr5 + " at " + sha + " or " + other:                {inbox.KindCheck, ""},
		"merge " + pr5 + ", see https://ci.example/runs/20463718":     {inbox.KindMerge, ""},
		"merge " + pr5 + ", see https://x.example/5e1f2a3b-0c1d-4e5f": {inbox.KindMerge, ""},
	} {
		got, _ := closingAsks("**Your move:** " + text)
		if len(got) != 1 || got[0].Kind != want.kind || got[0].Head != want.head || got[0].Subject != pr5 && want.kind == inbox.KindMerge {
			t.Errorf("%q: got %+v, want %+v", text, got, want)
		}
	}
}

// The pull request and commit come from the agent's command however it is
// written, and a command that leaves one open gets no Merge on a guess.
func TestMergeCommandForms(t *testing.T) {
	const pr4, pr5 = "https://github.com/o/r/pull/4", "https://github.com/o/r/pull/5"
	for _, c := range []struct{ text, command, kind, subject, head string }{
		{"merge it", "gh pr merge " + pr5 + " --squash", inbox.KindMerge, pr5, ""},
		{"after " + pr4 + " lands, run:", "gh pr merge " + pr5 + " --squash", inbox.KindMerge, pr5, ""},
		{"merge it", "gh pr merge --squash -R o/r 5", inbox.KindMerge, pr5, ""},
		{"merge it", "gh pr merge 5 --squash --repo=o/r --match-head-commit=" + sha, inbox.KindMerge, pr5, sha},
		{"merge it", `gh pr merge 5 --repo o/r --match-head-commit "` + sha + `"`, inbox.KindMerge, pr5, sha},
		{"after " + pr4 + ", merge " + pr5, "gh pr merge 5 --squash", inbox.KindMerge, pr5, ""},
		{"after " + pr4 + ", run:", "gh pr merge 5 --squash", inbox.KindMerge, "", ""},
		{"after " + pr4 + " and " + pr5 + ", run:", "gh pr merge --squash", inbox.KindMerge, "", ""},
		{"merge it", "gh pr merge 5 --repo o/r --squash \\\n  --match-head-commit " + sha, inbox.KindMerge, pr5, sha},
		{"merge it", `gh pr merge 5 --repo o/r --subject "a & b" --match-head-commit ` + sha, inbox.KindMerge, pr5, sha},
		{"merge it", `gh pr merge 5 --repo o/r --squash --body "Follows ` + pr4 + `"`, inbox.KindMerge, pr5, ""},
		{"merge it", `gh pr merge --squash --subject "Release 2" 5 --repo o/r`, inbox.KindMerge, pr5, ""},
		{"merge it", `gh pr merge -sdt "Release 2" -Ro/r -b='it'\''s in' 5`, inbox.KindMerge, pr5, ""},
		{"merge it", "# it's approved\ncd r && gh pr merge 5 -R o/r # now", inbox.KindMerge, pr5, ""},
		{"after " + pr4 + " lands, run:", "gh pr merge my-branch --squash", inbox.KindMerge, "", ""},
		{"merge both branches:", "gh pr merge a --squash\ngh pr merge b --rebase", inbox.KindMerge, "", ""},
		{"after " + pr4 + " lands, run:", "gh pr merge --squash", inbox.KindMerge, "", ""},
		{"merge the infra PR: " + pr5, "gh pr merge 6 --squash -R o/r", inbox.KindMerge, "https://github.com/o/r/pull/6", ""},
		{"merge the infra PR: " + pr5, "gh pr merge 6 --squash", inbox.KindMerge, "", ""},
		{"merge the infra PR: " + pr5, "gh pr merge my-branch --squash", inbox.KindMerge, "", ""},
		{"merge " + pr5, "gh pr merge my-branch --squash", inbox.KindMerge, pr5, ""},
		{"once the ferry form PR can merge, " + pr5 + ", run:", "make deploy", inbox.KindCheck, pr5, ""},
		{"merge " + pr5, "gh pr merge $(gh pr view --json number -q .number)", inbox.KindCheck, pr5, ""},
		{"merge " + pr5, `gh pr merge 5 --body "open`, inbox.KindCheck, pr5, ""},
		{"which of these?", `echo "open`, inbox.KindQuestion, "", ""},
		{"check " + pr5, `echo "gh pr merge 5 -R o/r"`, inbox.KindCheck, pr5, ""},
		{"merge " + pr5, "gh pr merge 5 --repo o/r --match-head-commit abc1234", inbox.KindCheck, pr5, ""},
		{"merge " + pr5, "gh pr merge 5 --match-head-commit $(git rev-parse HEAD)", inbox.KindCheck, pr5, ""},
	} {
		got, _ := closingAsks("**Your move:** " + c.text + "\n\n```\n" + c.command + "\n```")
		want := inbox.ReportAsk{Kind: c.kind, Text: c.text, Command: c.command, Subject: c.subject, Head: c.head}
		if c.kind == inbox.KindMerge && (strings.Contains(c.command, "--squash") || strings.Contains(c.command, " -sd")) {
			want.Method = inbox.MethodSquash
		}
		if len(got) != 1 || !reflect.DeepEqual(got[0], want) {
			t.Errorf("%s\n%s: got %+v, want %+v", c.text, c.command, got, want)
		}
	}
}

// A message with no lead, or a lead with no action, declares nothing, so the report stays the started turn's.
func TestAMessageThatDeclaresNothingLeavesTheReport(t *testing.T) {
	for _, message := range []string{"**Your move:**", "**Your move:** \n\n", "All done.", "> **Done:** nothing is running."} {
		f := newHC(t, at(5, false))
		f.run(t, "claude", goneOn(t, drivers(t)[0].end(t, message)))
		f.wantTurn(t, store.Stopped, "")
	}
}

// The method comes from the command's flags, and otherwise from the words that
// ask for the merge. "?" is an ask with no Merge.
func TestMergeMethod(t *testing.T) {
	const pr4, pr5 = "https://github.com/o/r/pull/4", "https://github.com/o/r/pull/5"
	const squash, merge, rebase = inbox.MethodSquash, inbox.MethodMerge, inbox.MethodRebase
	for _, c := range []struct{ text, command, want string }{
		{"merge it", "gh pr merge " + pr5 + " --squash", squash},
		{"merge it", "gh pr merge " + pr5 + " -s", squash},
		{"merge it", "gh pr merge " + pr5 + " --merge", merge},
		{"merge it", "gh pr merge " + pr5 + " -m", merge},
		{"merge it", "gh pr merge --rebase " + pr5, rebase},
		{"merge it", "gh pr merge -r " + pr5, rebase},
		{"merge it", "gh pr merge -dr " + pr5, rebase},
		{"merge it", "gh pr merge " + pr5 + " --rebase=true --squash=false", rebase},
		{"merge it", "gh pr merge " + pr5 + " -s=false", ""},
		{"merge it", "gh pr merge " + pr5, ""},
		{"merge it", "gh pr merge " + pr5 + " -b rebase -trs", ""},
		{"merge it", "gh pr merge " + pr5 + " -s --squash", squash},
		{"merge it", "gh pr merge " + pr5 + " --squash --rebase", "?"},
		{"merge it", "gh pr merge " + pr5 + " -sr", "?"},
		{"rebase and merge " + pr5, "gh pr merge 5 -R o/r --squash", squash},
		{"squash or rebase, then merge " + pr5 + " (squash or rebase)", "gh pr merge 5 -R o/r --merge", merge},
		{"rebase and merge " + pr5, "gh pr merge 5 -R o/r", rebase},
		{"rebase and merge it", "gh pr merge " + pr5, rebase},
		{"merge the PR with a rebase:", "gh pr merge " + pr5, rebase},
		{"rebase and merge " + pr4 + ", then run", "gh pr merge " + pr5, ""},
		{"rebase and merge PR 4, then run", "gh pr merge " + pr5, ""},
		{"run `gh pr merge 5 -R o/r --rebase`", "", rebase},

		{"rebase and merge https://github.com/O/r/pull/5", "gh pr merge " + pr5, rebase},
		{"merge it, either way:", "gh pr merge 5 -R o/r --squash\ngh pr merge 5 -R o/r --rebase", "?"},
		{"merge it, or once its checks pass:", "gh pr merge 5 -R o/r --squash\ngh pr merge 5 -R O/r --auto", squash},
		{"merge it, either way:", "gh pr merge " + pr5 + " --squash\ngh pr merge 5 -R o/r --rebase", "?"},
		{"merge " + pr5 + ", either way:", "gh pr merge 5 --squash\ngh pr merge " + pr5 + " --rebase", "?"},
		{"merge it, either way:", "gh pr merge 5 -R o/r --auto\ngh pr merge 5 -R o/r --squash\ngh pr merge 5 -R o/r --rebase", "?"},
		{"merge it:", "gh pr merge 5 -R o/r\ngh pr merge 5 -R o/r --rebase", rebase},
		{"merge it:", "gh pr merge 5 -R o/r --squash\ngh pr merge 5 -R o/r --match-head-commit abc1234", "?"},
		{"rebase and merge main into the branch, then run", "gh pr merge " + pr5, ""},
		{"rebase and merge the PR for me:", "gh pr merge " + pr5, rebase},

		{"Squash and merge " + pr5, "", squash},
		{"**Rebase** and merge " + pr5, "", rebase},
		{"`rebase` and merge " + pr5, "", rebase},
		{"Merge " + pr5 + " by rebasing it.", "", rebase},
		{"Merge " + pr5 + " with a merge commit to keep its history", "", merge},
		{"Merge " + pr5 + " with a rebase when you like", "", rebase},
		{"Merge " + pr5 + " with rebase conflicts now resolved", "", ""},
		{"Rebase and merge main into the branch, then merge " + pr5, "", ""},
		{"Squash and merge the docs branch, then merge " + pr5, "", ""},
		{"Rebase and merge " + pr5, "", rebase},
		{"**Squash and merge** " + pr5, "", squash},
		{"Squash & merge " + pr5, "", squash},
		{"squash-merge " + pr5, "", squash},
		{"SQUASH MERGE " + pr5, "", squash},
		{"CI is green, please squash and merge " + pr5, "", squash},
		{pr5 + " is approved; rebase and merge it", "", rebase},
		{"Merge " + pr5 + " with a rebase", "", rebase},
		{"Merge " + pr5 + " with a merge commit", "", merge},
		{"Merge " + pr5 + " (rebase)", "", rebase},
		{"Merge " + pr5 + " (`--squash`)", "", squash},
		{"Merge " + pr5 + " by rebasing.", "", rebase},
		{"Merge " + pr5 + " using squash", "", squash},
		{"Merge " + pr5 + " using the squash method", "", squash},
		{"Merge " + pr5 + ", as a squash", "", squash},
		{"Merge [PR 5](" + pr5 + ") by squashing", "", squash},
		{"Merge PR #5 with a rebase: " + pr5, "", rebase},
		{"Merge the app PR: " + pr5 + " with a squash", "", squash},
		{"Merge the app PR (" + pr5 + "), using squash", "", squash},
		{"Review the app PR, and squash and merge it once CI passes: " + pr5, "", squash},
		{"Merge " + pr5 + ". Then squash and merge the app PR once it is green: " + pr4, "", ""},
		{pr5 + " is approved. Merge it with a rebase", "", rebase},

		{"Squash and merge the ferry form PR, now reviewed: " + pr5, "", squash},
		{"Merge the ferry form PR, now reviewed, with a rebase: " + pr5, "", rebase},
		{"Merge the ferry form PR, now reviewed, with a squash or a rebase: " + pr5, "", "?"},
		{"Merge the ferry form PR, whose branch I updated with a rebase: " + pr5, "", ""},
		{"The ferry form PR can merge: " + pr5 + ". I updated it with a rebase.", "", ""},
		{"The ferry form PR can merge, since I updated it with a rebase: " + pr5, "", ""},
		{"Hold the merge until I update the PR with a rebase: " + pr5, "", ""},
		{"The ferry form PR can merge, now that I updated the PR with a rebase: " + pr5, "", ""},
		{"The ferry form PR can merge; the docs PR with a rebase is next. " + pr5, "", ""},
		{"Merge the ferry form PR with a rebase, now reviewed: " + pr5, "", rebase},
		{"**`Squash`** and merge the ferry form PR: " + pr5, "", squash},
		{"Squash and merge the app PR: " + pr5, "gh pr merge 5 -R o/r", squash},
		{"Merge the app PR: " + pr5, "gh pr merge --squash", squash},
		{"The rebase is done, so merge the ferry form PR: " + pr5, "", ""},

		{"Merge " + pr5, "", ""},
		{"The rebase is done and CI is green, please merge " + pr5, "", ""},
		{"After the rebase, merge " + pr5, "", ""},
		{"The rebase is pushed: merge " + pr5, "", ""},
		{"Merge " + pr5 + ", which needed a rebase", "", ""},
		{"Merge " + pr5 + ". Rebase the others", "", ""},
		{"Merge " + pr5 + " as the rebase is done", "", ""},
		{"Check the rebase and merge " + pr5, "", ""},
		{"don't squash and merge " + pr4 + "; merge " + pr5, "", ""},

		{"Merge " + pr5 + ", then rebase and merge " + pr4, "", ""},

		{"Squash and merge " + pr5 + " with a rebase", "", "?"},
		{"Merge " + pr5 + " with a squash or a rebase", "", "?"},
		{"Merge " + pr5 + " (squash/rebase)", "", "?"},
		{"Squash and merge " + pr5 + ", or rebase and merge it", "", "?"},
	} {
		message := "**Your move:** " + c.text
		if c.command != "" {
			message += "\n\n```\n" + c.command + "\n```"
		}
		got, _ := closingAsks(message)
		want := inbox.ReportAsk{Kind: inbox.KindMerge, Text: c.text, Command: c.command, Subject: pr5, Method: c.want}
		if c.want == "?" {
			want.Kind, want.Method = inbox.KindCheck, ""
			if !strings.Contains(c.text, pr5) {
				want.Subject = ""
			}
		}
		if len(got) != 1 || !reflect.DeepEqual(got[0], want) {
			t.Errorf("%s\n%s: got %+v, want %+v", c.text, c.command, got, want)
		}
	}
}

// An action that asks to merge several pull requests is an ask for each, with
// its own commit and method.
func TestSeveralMerges(t *testing.T) {
	const pr4, pr5, pr6 = "https://github.com/o/r/pull/4", "https://github.com/o/r/pull/5", "https://github.com/o/s/pull/6"
	const squash, merge, rebase = inbox.MethodSquash, inbox.MethodMerge, inbox.MethodRebase
	const sibling = "https://github.com/o/s/pull/5"
	other := strings.Repeat("0a", 20)
	type ask struct{ kind, subject, head, method string }
	of := func(subject, method string) ask { return ask{inbox.KindMerge, subject, "", method} }
	unread := func(subject string) ask { return ask{kind: inbox.KindCheck, subject: subject} }
	for _, c := range []struct {
		text, command string
		want          []ask
	}{
		{"merge both:", "gh pr merge 5 -R o/r --squash\ngh pr merge 4 -R o/r --rebase", []ask{of(pr5, squash), of(pr4, rebase)}},
		{"merge " + pr5 + " and its sibling:", "gh pr merge 5 --squash\ngh pr merge 5 -R o/s --rebase", []ask{of(pr5, squash), of(sibling, rebase)}},
		{"merge both:", "gh pr merge 5 -R o/r --match-head-commit " + sha + " && gh pr merge 6 -R o/s --match-head-commit " + other,
			[]ask{{inbox.KindMerge, pr5, sha, ""}, {inbox.KindMerge, pr6, other, ""}}},
		{"merge both:", "gh pr merge 5 -R o/r --match-head-commit abc1234\ngh pr merge 6 -R o/s", []ask{unread(pr5), of(pr6, "")}},
		{"merge both:", "gh pr merge 5 -R o/r\ngh pr merge my-branch", []ask{of(pr5, ""), of("", "")}},
		{"merge " + pr5 + " and " + pr6 + ":", "gh pr merge 5 -R o/r -s", []ask{of(pr5, squash), of(pr6, "")}},
		{"merge " + pr5 + " and " + pr6 + ":", "gh pr merge 5 -R o/r -s\ngh pr merge my-branch -r", []ask{of(pr5, squash), of(pr6, rebase)}},
		{"merge " + pr5 + " and " + pr6 + ":", "gh pr merge --squash", []ask{unread(pr5), unread(pr6)}},
		{"merge " + pr5 + " and " + pr6 + ":", "gh pr merge a\ngh pr merge b --squash", []ask{unread(pr5), unread(pr6)}},
		{"merge " + pr5 + " and " + sibling + ":", "cd r && gh pr merge 5 --match-head-commit " + sha + "\ncd s && gh pr merge 5 --match-head-commit " + other,
			[]ask{unread(pr5), unread(sibling)}},

		{"merge " + pr5 + " and " + pr6 + ", with the commands below", "", []ask{of(pr5, ""), of(pr6, "")}},
		{"merge " + pr4 + ", " + pr5 + ", and " + pr6 + " in either order.", "", []ask{of(pr4, ""), of(pr5, ""), of(pr6, "")}},
		{"merge [PR 5](" + pr5 + ") and then [PR 6](" + pr6 + ")", "", []ask{of(pr5, ""), of(pr6, "")}},
		{"merge PR 5 and PR 6: " + pr5 + " " + pr6, "", []ask{of(pr5, ""), of(pr6, "")}},
		{"merge PR 4 " + pr4 + ", PR 5 (" + pr5 + ") and PR 6 " + pr6, "", []ask{of(pr4, ""), of(pr5, ""), of(pr6, "")}},
		{"merge " + pr5 + " (follows " + pr4 + ") and " + pr6, "", []ask{of(pr5, ""), of(pr6, "")}},
		{"merge " + pr5 + " and https://github.com/O/r/pull/5", "", []ask{of(pr5, "")}},

		{"squash-merge " + pr5 + " and " + pr6, "", []ask{of(pr5, squash), of(pr6, squash)}},
		{"merge " + pr5 + " and " + pr6 + " with a merge commit", "", []ask{of(pr5, merge), of(pr6, merge)}},
		{"merge " + pr5 + " (squash) and " + pr6 + " (rebase)", "", []ask{of(pr5, squash), of(pr6, rebase)}},
		{"merge " + pr5 + " and " + pr6 + ", approved at " + sha, "", []ask{unread(pr5), unread(pr6)}},

		{"merge " + pr5 + " and " + pr6 + " — both are approved", "", []ask{of(pr5, ""), of(pr6, "")}},
		{"merge " + pr5 + " and " + pr6 + " on GitHub, in that order", "", []ask{of(pr5, ""), of(pr6, "")}},
		{"merge " + pr5 + " at " + sha + " and " + pr6 + " at `" + other + "`", "", []ask{unread(pr5), unread(pr6)}},
		{"merge " + pr5 + " using the squash method and " + pr6 + " (its docs)", "", []ask{of(pr5, squash), of(pr6, "")}},
		{"merge PR 5 " + pr5 + " and PR 5 " + sibling, "", []ask{of(pr5, ""), of(sibling, "")}},

		{"merge " + pr5 + " (follows " + sibling + ")", "gh pr merge 5 -s --match-head-commit " + sha, []ask{{inbox.KindMerge, pr5, sha, squash}}},
		{"merge " + pr5 + " (follows " + sibling + ")", "gh pr merge 5 -s --match-head-commit abc1234", []ask{unread(pr5)}},
		{"merge " + pr5 + " and " + pr6 + " (follows " + sibling + ")", "gh pr merge 5 -s", []ask{of(pr5, squash), of(pr6, "")}},
		{"merge " + pr5 + " first, then " + pr6, "", []ask{of(pr5, ""), of(pr6, "")}},
		{"merge " + pr5 + " and " + pr6 + " to finish the rollout", "", []ask{of(pr5, ""), of(pr6, "")}},
		{"merge " + pr5 + " and " + pr6 + " too", "", []ask{of(pr5, ""), of(pr6, "")}},

		// The second is no object of "merge", or not of the first.
		{"merge " + pr4 + ", and " + pr5 + " and " + pr6 + " are in review", "", []ask{of(pr4, "")}},
		{"merge " + pr5 + ", and " + pr6 + " (its docs) is in review", "", []ask{of(pr5, "")}},
		{"merge " + pr5 + ", then I'll rebase and merge " + pr6, "", []ask{of(pr5, "")}},
		{"merge " + pr5 + ". If its deploy fails, merge " + pr6 + " instead", "", []ask{of(pr5, "")}},
		{"run `gh pr merge 5 -R o/r`. Don't run `gh pr merge 6 -R o/s` yet", "", []ask{of(pr5, "")}},
		{"merge " + pr5 + ", and " + pr6 + " is in review", "", []ask{of(pr5, "")}},
		{"merge " + pr5 + ", then look at " + pr6, "", []ask{of(pr5, "")}},
		{"merge " + pr5 + ", which follows " + pr6, "", []ask{of(pr5, "")}},
		{"merge " + pr5 + ". Don't merge " + pr6 + " yet", "", []ask{of(pr5, "")}},
	} {
		message := "**Your move:** " + c.text
		if c.command != "" {
			message += "\n\n```\n" + c.command + "\n```"
		}
		var want []inbox.ReportAsk
		for _, a := range c.want {
			want = append(want, inbox.ReportAsk{Kind: a.kind, Text: c.text, Subject: a.subject, Command: c.command, Head: a.head, Method: a.method})
		}
		if got, _ := closingAsks(message); !reflect.DeepEqual(got, want) {
			t.Errorf("%s\n%s:\n got %+v\nwant %+v", c.text, c.command, got, want)
		}
	}
}
