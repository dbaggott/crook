# The inbox contract

An agent tells its operator what it needs from them by writing the `inbox.ask`
label on its Herdr terminal:

```bash
hc label <terminal> inbox.ask=<json>
```

The value is the JSON that [`ask-label.schema.json`](ask-label.schema.json)
describes. This file says when to write it and what to put in it. Any agent can
be a writer. dnbg-workflow's Claude Code hooks are the reference writer.

## When to write

A writer keeps its own turn count, `turn`, starting from the label's when the
label is valid, and from 0 otherwise. It does not reset the count when the
agent restarts in the same terminal, so an old dismissal never matches a new
turn.

- **At each turn start**, write the next turn number, `ended: false`, and no
  asks. This includes a turn that something other than the operator started,
  such as a background task's notification.
- **At each turn end**, write `ended: true` and the turn's asks. When the label
  says turn `N` started, and has the writer's own `pid`, the end is turn `N`.
  When it says a turn has already ended, has another `pid`, or there is no
  valid label, no start was seen: write the next number.
- **At a new or cleared session's start**, write the next turn number,
  `ended: true`, and no asks, so the terminal stops showing the previous
  session's asks. A resumed or compacted session writes nothing then, since its
  turn may still be running.

## What to write

- **`pid`** is the terminal's foreground pid as Herdr reports it at the write
  (`hc get --json`, `.foreground.pid`): the agent's own process, also while a
  hook or a tool of the agent's runs. A label with any other pid is another
  agent's, which the inbox reads as no label.
- **`asks`** lists what the turn needs from the operator. An empty list means
  nothing is owed.
- **Each ask has a `kind`**, saying what it asks of the operator:
  - `question`: an answer. `options` lists the answers to choose from, when
    there are set ones.
  - `check`: a look or an action, such as trying a change or running a step,
    after which the agent can go on.
  - `merge`: merging a pull request, named by `subject`.
- **`text`** says the ask in a line the operator can act on. `subject` is the
  URL the ask is about, and `command` is shown to the operator, never run.
- **`id`** is optional: the writer's own key for the ask, so that its card
  stays the same card when the writer rewrites the ask's text within a turn.
  It is 1 to 64 letters, digits, `.`, `_` and `-`, and should be shared with
  no other ask of the label: the inbox keys a later ask that repeats an `id` on
  its content instead, so that card does not keep its identity through a
  rewrite.
- **Asks identical in kind, subject, text and command are one ask**, with one
  card.
