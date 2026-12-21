# The closing line

The line an agent ends a turn on, for crook's own contract writer, `crook
hook`, to read what the turn asks of the operator. The writer turns it into the
asks of the `crook` label, whose fields and kinds are
[`contract.md`](contract.md)'s. An agent whose workflow writes the label itself
needs none of this.

The examples in [`examples/closing-line/`](examples/closing-line/) are each a
turn's final message, `<case>.md`, and the label it gives, `<case>.json`.

## The two leads

The closing line is the last line of the turn's final message that starts, at
its first character, with one of the two leads, and is not inside a fenced
block:

- **`**Your move:**`**: the operator owes something, which follows.
- **`**Done:**`**: the operator owes nothing.

A message without one gives a turn with no asks.

A **fenced block** opens on a line that starts, after any spaces and tabs, with
three backticks or three tildes, and closes on the next line that starts with
the same three. The other delimiter inside it is text.

## `**Done:**`

- Followed by `nothing is running; this session can be closed`, in any case and
  with anything after it, it is one `done` ask. Its text is all that follows the
  lead, and its subject the first pull request URL there.
- Followed by anything else, such as what still runs, it has no asks, so that
  no card offers to close a terminal whose work goes on.

## `**Your move:**`

- **`nothing` or `none`** after the lead, in any case, with any punctuation
  after it and no more, has no asks.
- **A lead with nothing after it**, on its line or beneath it, declares
  neither that something is owed nor that nothing is. The writer writes no
  label, so the turn stays as its start left it.
- **Otherwise it is one action or several**, each one ask. The actions start on
  the lead's own line, or, when that ends at the lead, on the next line that is
  not blank.
  - **A list**, when the actions start on a list item: `-`, `*`, `+`, or a
    number with `.` or `)`, then a space. Each item with the first one's
    indentation is an action, with every line beneath it. The list ends at the
    first line that is no such item, is not blank or in a fenced block, and is
    indented no more than the first item.
  - **A paragraph** otherwise: one action, up to the first blank line or fenced
    block, and the fenced block beneath it, when only blank lines are between. A
    list further down is not part of it.

## An action's ask

- **`command`** is what its first fenced block holds, less the indentation of
  the block's opening line.
- **`text`** is the action without its list marker and its fenced blocks, or
  the command when nothing else is left. An action with neither is no ask.
- **`kind`** is the first of these that holds:
  - `merge`, when `gh pr merge` is in the command, or starts a code span in the
    text, or when the text names a pull request by its URL and asks for a merge
    in words: "merge" or "squash-merge", in any case, that opens the action or
    a line, or comes after punctuation and a space, or after "and", "then",
    "now", "please" or "is ready to";
  - `question`, when the text has a `?` that ends it or comes before a space,
    `)`, `*`, `_`, a backtick or `"`, or when it starts, after any `*` and `_`,
    with one of these, in any case: answer, approve, confirm, choose, decide,
    pick, reply, say, sign off, tell me;
  - `check`.
- **`subject`** is, on a `merge` ask, the pull request that `gh pr merge
  <number> --repo <owner>/<repo>` names, written in that order, in the command
  or else in a code span or the prose of the text. Failing that, when the text
  asks in words, it is the first pull request URL after the word, or else the
  last before it. Otherwise it is the first pull request URL in the text. Such
  a URL is `https://<host>/<owner>/<repo>/pull/<number>`.
- **`head`** is, on a `merge` ask, the commit that `--match-head-commit <sha>`
  names in the command, or else in the text, as 40 hex digits. An ask needs
  none: [`contract.md`](contract.md) says what Merge does without one.

A turn the harness ended at the account's usage limit has no closing line: its
`limited` ask is the harness's own message.

## Changing it

Agents are told this format by crook's own instruction
(`core/writer/instruction.md`) and by workflows with skills that end on such a
line, dnbg-workflow in https://github.com/dbaggott/dnbg-plugins among them. A
change to the grammar keeps the meaning of every line that was valid, or its
pull request names the workflows that write such lines and what each has to
change.
