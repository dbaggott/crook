# The crook contract

An agent tells its operator what it needs from them by giving crook a report:

```bash
crook report <pid> <<< '<json>'
```

The report is one JSON document, which [`report.schema.json`](report.schema.json)
describes: the agent's turn, what the turn asks of the operator, and the
prompt of questions its harness showed in the turn, if any. This file says when
to make one and what to put in it. Any agent can be a writer, wherever it
runs. The reference writer is crook's own, `crook hook` (`core/writer/`), which
agent harnesses run at their hooks. It reads a turn's asks from the line the
agent ends the turn on
([`closing-line.md`](closing-line.md)).

## Which agent

`<pid>` names the agent. In a terminal it is the leader of the agent's process
group, which is the foreground one while the agent is in front, and can be a
script that started the agent. An agent in no terminal, such as one that an
editor runs, is named by its own process. crook keeps the agent's last report
until that process ends. Another process, even one that the system gives the
same pid later, is another agent, with a turn count and requests of its own.

A process that runs several sessions at once is one agent for each: its writer
adds `--session <id>`, the harness's id of the session, 1 to 64 letters,
digits, `.`, `_` and `-`. Any other process is one agent whatever sessions it
shows, and its writer leaves the option out.

`crook report` ends with exit status 0 once crook has the report. When the
report is not valid, or no such process runs, it exits with 1 and prints why. A
report that is not valid replaces the last one all the same, and the agent's
card says that the agent stopped and why its report could not be read.

`crook report --last <pid>` prints what crook has, for the next report to go on
from, as `{"report", "dismissed", "refused"}`: the last report, as the string
that was written, and what "Requests" says of the other two. Each is left out
when there is none.

## The version

`version` is the contract's version, and crook reads only the version it knows.
A change to any part of the contract changes it, except one to when a writer
writes that leaves every report as readable as before. A report crook cannot
read, one of another version included, shows the operator neither its asks nor
its prompt. For one of another version, crook says which side to update: the
writer, when its version is older, and crook, when it is newer. It reads
`version` and `writer` alone to tell, so a writer keeps both, as they are, in
every version.

## When to report

A writer keeps its own turn count, `turn`, starting from the last report's when
that is valid, and from 0 otherwise.

- **At each turn start**, report the next turn number, `ended: false`, no asks
  and no `prompt`. This includes a turn that something other than the operator
  started, such as a background task's notification. Such a turn also has
  `open` (see "Requests") when the report it replaces has asks the operator has
  not answered.
- **At each turn end**, report `ended: true`, the turn's asks, their `request`
  when it is an earlier turn's (see "Requests"), and no `prompt`.
  When the last report says turn `N` started, the end is turn `N`. When it says a
  turn has already ended, or there is no valid one, no start was seen: use the
  next number.
  A turn that the harness ends because the account reached its usage limit
  ends too: its asks are one `limited` ask.
- **At a new or cleared session's start**, report the next turn number,
  `ended: true`, no asks and no `prompt`, so that the agent's card stops showing
  the previous session's asks. A resumed or compacted session reports nothing then,
  since its turn may still be running.
- **At a session's end**, report the same, when the last report is of that
  session: nobody can answer its asks any more. An end can come once the agent
  shows another session, whose report then stays.
- **When the agent moves to another session whose state the writer knows**,
  report that state: a turn started when one is running or ended with nothing
  declared, the last turn's end with its asks, or a new session's start.
- **Just before the harness shows a prompt of questions**, make the last report
  again with that prompt as its `prompt`, so that the last report always holds
  the turn's last prompt. When it is not valid, no start was seen: report what a
  turn start would, with the `prompt`. A writer whose harness shows no such
  prompt never gives one.

A prompt so lasts until its turn ends, and a later turn never holds an earlier
turn's prompt. No report but a turn start's carries `open`, and none but a turn
end's, or a prompt's made over it, carries `request`.

A report that goes on from the last one loses nothing because **one agent's
reports never run at once**, which the contract requires of a writer: each
finishes before the agent goes on to its next.

## What to report

- **`time`** is when the report was made, in Unix milliseconds, on the
  agent's machine's clock. crook shows it to the operator looking into a card,
  and decides nothing by it.
- **`harness`**, **`title`** and **`session`** are optional, and say what the
  agent is where nothing else does: its harness, named as its status names it
  (`claude-code`, `codex`, `antigravity`, `opencode`), what it is about, and the
  harness's session it shows, with its `id` and, when the writer knows them, the
  paths of its `folder` and its `transcript`. crook keeps each from the last
  report that had it. A report with another session's `id` starts afresh: what
  the operator dismissed or was refused was the other session's.
- **`asks`** lists what the turn needs from the operator. An empty list means
  nothing is owed.
- **Each ask has a `kind`**, saying what it asks of the operator:
  - `question`: an answer. `options` lists the answers to choose from, when
    there are set ones.
  - `check`: a look or an action, such as trying a change or running a step,
    after which the agent can go on.
  - `merge`: merging a pull request, named by `subject`.
  - `done`: nothing, but a reply if there is more, or closing the agent's
    terminal: the agent has done or answered what it was asked, and nothing it
    started still runs. `subject` may name what the task made, such as its merged pull request. A task that still owes a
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
- **A turn's asks are one card**, which shows them in the report's order and
  sends the operator's answers to them back as one message.
- **`id`** is optional: the writer's own key for the ask, which names it on its
  card, so that an answer typed for it stays with it when the writer rewrites
  the ask's text within a turn. It is 1 to 64 letters, digits, `.`, `_` and
  `-`, and should be shared with no other ask of the report: crook keys a
  later ask that repeats an `id` on its content instead.
- **Asks identical in kind, subject, text, options, command, head and method are
  one ask.**

## Requests

A *request* is asks an agent repeats with no word from the operator in between,
named by the turn that first raised them. crook alerts the operator once for a
request, a snooze holds over its repeats, and a dismissal over those whose asks
are identical. A writer that never writes these fields gets a request per turn.

- **`request`**, on an ended report with asks, is the number of the turn that
  first raised them. Absent, it is the report's own `turn`.
- **`open`**, on a started report, is `{request, asks}`: the asks the operator has
  not answered, carried from the report before, with their request. Only the
  writer reads it, at the turn's end.

**At a turn end**, the turn keeps `open`'s `request` when its asks repeat
`open`'s and the operator said nothing in between; otherwise its request is
its own turn. Asks repeat others when the distinct asks of both, in order, pair
up with equal kind, subject, head, method and options, equal command except on a
`merge` ask, whose command crook composes itself, and similar texts: twice the
length of the longest common subsequence of their words, over the count of
words in both, is at least 0.8.

**The operator said something** when they started a turn or typed a message
while the agent's own turn ran, which a writer marks by giving no `open` at
that turn start, or by dropping it, and when `crook report --last` says so:

- **`dismissed`** holds what names the card the operator dismissed. For a
  card of a turn's asks it is `<request>:<digest>`, the card's request,
  `<agent>:w<turn>`, and a digest of its asks. When that request is
  `open`'s, only asks with that digest keep it.
- **`refused`** holds the id of a turn's card, `<agent>:w<turn>:turn`, on
  which crook refused a press as stale. When its turn is `open`'s request or
  later, the turn's asks start a new request.

Doubt starts a new request too: a turn whose start was not seen, a new or
cleared session, and a last report that is not valid.

## The prompt

A writer whose harness shows a prompt of questions one at a time may write it
as the report's `prompt`, so that crook can show all the questions on one card
and fill the prompt in. crook uses it only while the agent is blocked and the
screen shows one of its pages.

- **`id`** is required: the harness's id of the tool call that shows the
  prompt, different for every call, so that the same questions asked again are
  a new card. It is 1 to 64 letters, digits, `.`, `_` and `-`.
- **`questions`** are the prompt's questions in order, each with its `text`,
  its `header`, empty where the harness draws none, its options, and whether it
  takes several answers. An option has its `label` and, when its author gave
  one, its `description`.

crook's writer writes it from the `PreToolUse` hook on Claude Code's
`AskUserQuestion` and Antigravity CLI's `ask_question`. It writes none for a
call whose options have previews: Claude Code refuses such a call in the
terminal.
