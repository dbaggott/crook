# The crook contract

An agent tells its operator what it needs from them by writing the `crook`
label on its Herdr terminal:

```bash
hc label <terminal> crook=<json>
```

The value is one JSON document, which [`label.schema.json`](label.schema.json)
describes: the agent's turn, what the turn asks of the operator, and the
prompt of questions its harness showed in the turn, if any. This file says when
to write it and what to put in it. Any agent can be a writer. The reference
writer is crook's own, `crook hook` (`core/writer/`), which agent harnesses run
at their hooks. It reads a turn's asks from the line the agent ends the turn on
([`closing-line.md`](closing-line.md)).

## The version

`version` is the contract's version, and crook reads only the version it knows.
A change to any part of the contract changes it, except one to when a writer
writes that leaves every document as readable as before. A document crook cannot
read, one of another version included, shows the operator neither its asks nor
its prompt. For one of another version, crook says which side to update: the
writer, when its version is older, and crook, when it is newer. It reads
`version` and `writer` alone to tell, so a writer keeps both, as they are, in
every version.

## When to write

A writer keeps its own turn count, `turn`, starting from the label's when the
label is valid, and from 0 otherwise. It does not reset the count when the
agent restarts in the same terminal, so an old dismissal never matches a new
turn.

- **At each turn start**, write the next turn number, `ended: false`, no asks
  and no `prompt`. This includes a turn that something other than the operator
  started, such as a background task's notification. Such a turn also writes
  `open` (see "Requests") when the label it replaces is the writer's own and
  has asks the operator has not answered.
- **At each turn end**, write `ended: true`, the turn's asks, their `request`
  when it is an earlier turn's (see "Requests"), and no `prompt`.
  When the label says turn `N` started, and has the writer's own `pid`, the end
  is turn `N`. When it says a turn has already ended, has another `pid`, or
  there is no valid label, no start was seen: write the next number.
  A turn that the harness ends because the account reached its usage limit
  ends too: its asks are one `limited` ask.
- **At a new or cleared session's start**, write the next turn number,
  `ended: true`, no asks and no `prompt`, so the terminal stops showing the
  previous session's asks. A resumed or compacted session writes nothing then,
  since its turn may still be running.
- **When the terminal moves to another session whose state the writer knows**,
  write that state: a turn started when one is running or ended with nothing
  declared, the last turn's end with its asks, or a new session's start.
- **Just before the harness shows a prompt of questions**, write the label as
  it stands with that prompt as its `prompt`, so that the label always holds
  the turn's last prompt. When the label is not valid or has another `pid`, no
  start was seen: write what a turn start would, with the `prompt`. A writer
  whose harness shows no such prompt never writes one.

A prompt so lasts until its turn ends, and a later turn never holds an earlier
turn's prompt. No write but a turn start's carries `open`, and no write but a
turn end's, or a prompt's write over it, carries `request`.

A write of the prompt reads the label and writes it back whole. That is safe
because **one agent's writes to its terminal never run at once**, which the
contract requires of a writer: each write finishes before the agent goes on to
its next.

## What to write

- **`time`** is when the label was written, in Unix milliseconds, on the
  agent's machine's clock. crook shows it to the operator looking into a card,
  and decides nothing by it.
- **`pid`** is the terminal's foreground pid as Herdr reports it at the write
  (`hc get --json`, `.foreground.pid`): the agent's own process, also while a
  hook or a tool of the agent's runs. A label with any other pid is another
  agent's, which crook reads as no label.
- **`asks`** lists what the turn needs from the operator. An empty list means
  nothing is owed.
- **Each ask has a `kind`**, saying what it asks of the operator:
  - `question`: an answer. `options` lists the answers to choose from, when
    there are set ones.
  - `check`: a look or an action, such as trying a change or running a step,
    after which the agent can go on.
  - `merge`: merging a pull request, named by `subject`.
  - `done`: nothing, but closing the agent's terminal: the task it was given
    is complete and nothing it started still runs. `subject` may name what
    the task made, such as its merged pull request. A task that still owes a
    merge says so with a `merge` ask instead.
  - `limited`: time, or another account: the turn stopped at the account's
    usage limit. `text` says when the limit resets, when the harness says.
- **`text`** says the ask in a line the operator can act on. `subject` is the
  URL the ask is about, and `command` is shown to the operator, never run.
- **`head`** is optional, on a `merge` ask whose `subject` is a GitHub pull
  request: the 40-character lowercase hex SHA of the PR head the writer judged
  ready to merge. With one, Merge merges that commit and no other. Without
  one, it merges the commit that was the PR's head when crook read the PR for
  the card, and the card says so. A writer that was given a commit it cannot
  write here in full does not write a `merge` ask without it.
- **`method`** is optional, on the same asks: how to merge the pull request,
  `squash`, `merge` (a merge commit) or `rebase`. With one, Merge uses that
  method and no other, and merges nothing where the repository or the base
  branch's rules do not allow it. Without one, Merge uses the operator's own
  method on GitHub, and the card's command shows it. A writer that was given
  several methods does not write a `merge` ask without one.
- **A turn's asks are one card**, which shows them in the label's order and
  sends the operator's answers to them back as one message.
- **`id`** is optional: the writer's own key for the ask, which names it on its
  card, so that an answer typed for it stays with it when the writer rewrites
  the ask's text within a turn. It is 1 to 64 letters, digits, `.`, `_` and
  `-`, and should be shared with no other ask of the label: crook keys a
  later ask that repeats an `id` on its content instead.
- **Asks identical in kind, subject, text, options, command, head and method are
  one ask.**

## Requests

A *request* is asks an agent repeats with no word from the operator in between,
named by the turn that first raised them. crook alerts the operator once for a
request, a snooze holds over its repeats, and a dismissal over those whose asks
are identical. A writer that never writes these fields gets a request per turn.

- **`request`**, on an ended label with asks, is the number of the turn that
  first raised them. Absent, it is the label's own `turn`.
- **`open`**, on a started label, is `{request, asks}`: the asks the operator has
  not answered, carried from the label before, with their request. Only the
  writer reads it, at the turn's end.

**At a turn end**, the turn keeps `open`'s `request` when its asks repeat
`open`'s and the operator said nothing in between; otherwise its request is
its own turn. Asks repeat others when the distinct asks of both, in order, pair
up with equal kind, subject, head, method and options, equal command except on a
`merge` ask, whose command crook composes itself, and similar texts: twice the
length of the longest common subsequence of their words, over the count of
words in both, is at least 0.8.

**The operator said something** when they started a turn or typed a message
while the agent's own turn ran, which a writer marks by writing no `open` at
that turn start, or by dropping it, and when crook's terminal labels say so:

- **`crook.hidden`** holds what names the card the operator dismissed. For a
  card of a turn's asks it is `<request>:<digest>`, the card's request,
  `<address>:<pid>:w<turn>`, and a digest of its asks. When that request is
  `open`'s, only asks with that digest keep it.
- **`crook.refused`** holds the id of a turn's card, `<address>:<pid>:w<turn>:turn`,
  on which crook refused a press as stale. When its pid is the
  agent's and its turn is `open`'s request or later, the turn's asks start a
  new request.

Doubt starts a new request too: a turn whose start was not seen, a new or
cleared session, and a label that is not valid or is another pid's.

## The prompt

A writer whose harness shows a prompt of questions one at a time may write it
as the label's `prompt`, so that crook can show all the questions on one card
and fill the prompt in. crook uses it only while the agent is blocked and the
screen shows one of its pages.

- **`id`** is required: the harness's id of the tool call that shows the
  prompt, different for every call, so that the same questions asked again are
  a new card. It is 1 to 64 letters, digits, `.`, `_` and `-`.
- **`questions`** are the prompt's questions in order, each with its `text`,
  its `header`, its options, and whether it takes several answers. An option has
  its `label` and, when its author gave one, its `description`.

crook's writer writes it from Claude Code's `PreToolUse` hook on
`AskUserQuestion`. It writes none for a call whose options have previews:
Claude Code refuses such a call in the terminal.
