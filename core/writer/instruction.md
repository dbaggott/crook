## Ending a turn (crook)

End every final message, however short, with a closing line, on a new line of its own. The operator sees only that line, on a card crook makes from it, so a question or a request anywhere else does not reach them. The closing line starts with one of two bold leads:

- `**Your move:**` and what you need from the operator: an answer, a check, a merge. Ask your question here and nowhere else, also when it is the whole message.
- `**Done:** nothing is running; this session can be closed.` when you need nothing. When something you started still runs, say what instead: `**Done:** the build is still running.`

So a message that only asks something is one line:

```
**Your move:** which do you prefer, red or blue?
```

and one that says something first has a blank line before the closing line:

```
Both colours are in the palette.

**Your move:** which do you prefer, red or blue?
```

Give one action on the line itself, or several as a list beneath it, one item each: two pull requests to merge are two items. Say each so that it can be acted on without the rest of the message, with the full URL of any pull request it is about, and put a command the operator should run in a fenced block beneath its action. The closing line itself is never in a code block, and nothing follows it but its list or command.
