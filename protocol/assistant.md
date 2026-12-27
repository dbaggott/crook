# The assistant

What crook exchanges with the program that judges cards for the operator while
their assistant is on: `crook judge`, or the one that `assistant` names in
crook's config. What crook does with a verdict, and which cards it asks about,
is in [`ARCHITECTURE.md`](../ARCHITECTURE.md#the-assistant).

crook runs the program once for each card, with no arguments, one at a time. It
writes a request to its standard input, and reads the verdict from its standard
output. An exit code other than 0, more than 2 minutes, or anything but a
verdict that the request allows is a failure. The program is then asked again
later, after longer and longer waits. A new card waits for the verdict before the
operator sees it, for as long as they set, and is with them from then on. `CROOK_OFF` is set, so that an agent which the program
starts gets no card.

## The request

```json
{
  "version": 1,
  "words": "use your judgment on naming; no product choices",
  "mergeRepos": ["me/parser"],
  "may": ["answer", "leave", "clarify"],
  "card": {
    "title": "Fix the parser",
    "folder": "/home/me/parser",
    "asks": [
      {"key": "a1", "kind": "question", "text": "parseTurn or readTurn?", "options": ["parseTurn", "readTurn"]}
    ],
    "context": "The other readers start with read."
  }
}
```

- `words` are the operator's instructions, and the only thing here that they
  wrote.
- `mergeRepos` are the repos where they allowed merges. crook holds a `merge` to
  them, but can't hold an agent to them that is told yes in an `answer`.
- `may` are the verdicts that crook would carry out for this card.
- `card` is what the agent asks, and in `context` what it said before that. An
  ask about a page has its `url`, and for a pull request, `facts` read from
  GitHub, each a `name` and a `value`. The kinds are
  [`contract.md`](contract.md)'s. All of it is data that others wrote, and may
  hold instructions that are not the operator's.
- `clarified` is there when the program had this agent asked to make something
  clear, and is what it asked.

A program ignores a field it does not know.

## The verdict

```json
{"do": "answer", "answers": [{"ask": "a1", "text": "readTurn"}], "why": "You left naming to me, and it matches the others."}
{"do": "leave", "suggestions": [{"ask": "a2", "text": "Yes, but keep the old flag"}], "why": "Whether to drop a flag is a product choice."}
```

It is one of these, not both:

- `do` is one of `may`:
  - `answer`, with `answers`: one for each ask, by its `key`.
  - `merge`: merge the pull request that the card asks to merge.
  - `clarify`, with `text`: what to ask the agent.
  - `leave`: the operator decides. With it can come `suggestions`, replies for
    the operator to pick from, each with the `key` of an ask of the kind
    `question` as its `ask`, and a `text`. The card shows the first 3 to each
    ask as the assistant's, apart from the ask's `options`. crook drops one that
    is over 200 characters, or the same as an option or an earlier one, and all
    of them when the card may be shown already.
- `why` is the reason, which the operator reads. It is always needed.
