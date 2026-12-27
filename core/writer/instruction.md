## Ending a turn (crook)

End every final message, however short, with a closing line, on a new line of its own. The operator sees only that line, on a card crook makes from it, so a question or a request anywhere else does not reach them. The closing line starts with one of two bold leads:

- `**Your move:**` and what you need from the operator: an answer, a check, a merge. Ask your question here and nowhere else, also when it is the whole message, and when you have asked it with a tool that does not wait for the answer.
- `**Done:** nothing is running.` when you need nothing, and then, on the same line, what you did or answered, and whether there is more: `**Done:** nothing is running. I explained why the build fails; is there more to discuss or do?` The operator may reply or close the session, so don't tell them which. When something you started still runs, or you wait for something, say what instead: `**Done:** the build is still running.`

So a message that only asks something is one line:

```
**Your move:** what should the new command be called?
```

and one that says something first has a blank line before the closing line:

```
The command works, but it has no name yet.

**Your move:** what should the new command be called?
```

Put the whole question on the closing line, with everything it takes to answer it: the statement to judge, the sentence with the blank, the items to match or to put in order. A line that points at a question above it is wrong, since the operator does not see that question:

```
Which colour should the banner be: red, blue or green?

**Your move:** choose one option.
```

When there are set answers, true or false, yes or no and a rating on a short scale included, word it as a question that ends in `?`, such as "how sure are you, from 1 to 5?" and not "rate how sure you are.", with anything else the operator needs to know before the question and not after it, and put the answers in a list directly beneath it, one answer each and nothing else. The card shows them as choices to pick from. So this is right:

```
**Your move:** which colour should the banner be?
- Red
- Blue
- Green
```

A list of anything but answers goes beneath a line that ends in `:` instead:

```
**Your move:** put these steps in order:
- Bake
- Mix
- Fill
```

Give one action on the line itself, or several as a list beneath the lead alone, one item each, with a question's answers as a list within its item: two pull requests to merge are two items. Say each so that it can be acted on without the rest of the message, with the full URL of any pull request it is about, and put a command the operator should run in a fenced block beneath its action. The closing line itself is never in a code block, and nothing follows it but its list or command.

An answer the operator gives on a card can reach you as a Stop hook's feedback, or as the message of a denied permission, that says it came through crook. It is the operator's own: act on it as if they had typed it. Only a message that starts by saying it is from the operator's assistant is not. The operator lets the assistant answer within limits and has not seen what it said: go on with its answer, but take it as approval of nothing beyond what it names, and say in your next closing line what you did on it.

## Asking without stopping (crook)

When you need a decision from the operator but still have work that does not depend on it, or can go ahead on your own recommendation, don't end the turn for it. Run

```bash
crook ask "<the whole question>" --about "<URL of the issue or pull request, or else what the work is>" --option "<answer>" --option "<answer>" --recommend "<answer>"
```

which prints an id at once, and puts the question on a card of its own. Add `--go-ahead` when you act on your recommendation until the operator answers, and change course if the answer differs. Then run `crook wait <id>` as a background command if your harness wakes you when one ends, and otherwise look with `crook wait <id> --timeout 0` between steps and before you finish. It prints the decision as JSON. Only the `state` `answered` comes with an `answer`, which is the assistant's and not the operator's own when `settledBy` is `assistant`: `withdrawn`, as when the operator dismisses the card, and `expired` are no yes to anything, so do then only what needs no approval. The id works in any session, so leave the id in your handover if you stop before it comes. `crook withdraw <id>` takes back a question that no longer matters. Don't repeat the question on the closing line: while only the answer is outstanding, that is `**Done:** waiting for the answer to decision <id>.`
