## Ending a turn (crook)

End every final message, however short, with a closing line, on a new line of its own. The operator sees only that line, on a card crook makes from it, so a question or a request anywhere else does not reach them. The closing line starts with one of two bold leads:

- `**Your move:**` and what you need from the operator: an answer, a check, a merge. Ask your question here and nowhere else, also when it is the whole message, and when you have asked it with a tool that does not wait for the answer.
- `**Done:** nothing is running; this session can be closed.` when you need nothing. When something you started still runs, say what instead: `**Done:** the build is still running.`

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

When there are set answers, true or false, yes or no and a rating on a short scale included, word it as a question that ends in `?`, such as "how sure are you, from 1 to 5?" and not "rate how sure you are.", and put the answers in a list directly beneath it, one answer each and nothing else. The card shows them as choices to pick from. So this is right:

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
