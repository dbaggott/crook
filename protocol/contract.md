# The inbox contract

An agent tells its operator what it needs from them by writing the `inbox.ask`
label on its Herdr terminal:

```bash
hc label <terminal> inbox.ask=<json>
```

The value is the JSON that [`ask-label.schema.json`](ask-label.schema.json)
describes. This file says when to write it and what to put in it, and then
what goes in the `inbox.prompt` label beside it. Any agent can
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
- **`head`** is optional, on a `merge` ask whose `subject` is a GitHub pull
  request: the 40-character lowercase hex SHA of the PR head the writer judged
  ready to merge. The card offers Merge only on a merge ask that has one, and
  Merge merges that commit and no other.
- **A turn's asks are one card**, which shows them in the label's order and
  sends the operator's answers to them back as one message.
- **`id`** is optional: the writer's own key for the ask, which names it on its
  card, so that an answer typed for it stays with it when the writer rewrites
  the ask's text within a turn. It is 1 to 64 letters, digits, `.`, `_` and
  `-`, and should be shared with no other ask of the label: the inbox keys a
  later ask that repeats an `id` on its content instead.
- **Asks identical in kind, subject, text, command and head are one ask.**

## The prompt label

A writer whose harness shows a prompt of questions one at a time may also
write the `inbox.prompt` label, which
[`prompt-label.schema.json`](prompt-label.schema.json) describes, so that the
inbox can show all the questions on one card and fill the prompt in:

- **Write it just before the harness shows each prompt**, one with a single
  question included, so that the label is always the last prompt's. Nothing
  clears it: the inbox uses it only while the agent is blocked, the label's
  `pid` is the terminal's foreground pid, and the screen shows one of its
  pages.
- **`id`** is required: the harness's id of the tool call that shows the
  prompt, different for every call, so that the same questions asked again are
  a new card. It is 1 to 64 letters, digits, `.`, `_` and `-`. A label without
  one counts as no label.
- **`questions`** are the prompt's questions in order, each with its `text`,
  its `header`, its options' labels, whether it takes several answers, and
  whether any of its options has a preview.

dnbg-workflow writes it from Claude Code's `PreToolUse` hook on
`AskUserQuestion`.
