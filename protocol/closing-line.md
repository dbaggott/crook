# The closing line

The line an agent ends a turn on, for crook's own contract writer, `crook
hook`, to read what the turn asks of the operator. The writer turns it into the
asks of its report, whose fields and kinds are
[`contract.md`](contract.md)'s. An agent whose workflow makes the report itself
needs none of this.

The examples in [`examples/closing-line/`](examples/closing-line/) are each a
turn's final message, `<case>.md`, and the report it makes, `<case>.json`.

## The two leads

The closing line is the last line of the turn's final message that starts, at
its first character, with one of the two leads, and is not inside a fenced
block:

- **`**Your move:**`**: the operator owes something, which follows.
- **`**Done:**`**: the operator owes nothing.

A message without one declares neither that something is owed nor that nothing
is. The writer makes no report, so the turn stays as its start left it.

A **fenced block** opens on a line that starts, after any spaces and tabs, with
three backticks or three tildes, and closes on the next line that starts with
the same three. The other delimiter inside it is text. A line that starts with
three backticks or more, and has three again after other text, starts with a
code span: it neither opens a block nor closes one.

## `**Done:**`

- Followed by `nothing is running`, in any case, and then by a `.`, `;` or `!`
  with anything after it, or by nothing, it is one `done` ask. Its text is all
  that follows the lead, and its subject the first pull request URL there.
- Followed by anything else, such as what still runs or
  `nothing is running but the review watch`, it has no asks, so that
  no card offers to close a terminal whose work goes on.

## `**Your move:**`

- **`nothing` or `none`** after the lead, in any case, with any punctuation
  after it and no more, has no asks.
- **A lead with nothing after it**, on its line or beneath it, declares
  neither, as a message without a lead does.
- **Otherwise it is one action or several**, each one ask, but for one that
  asks for several merges ("Several merges in one action"). The actions start on
  the lead's own line, or, when that ends at the lead, on the next line that is
  not blank.
  - **A list**, when the actions start on a list item: `-`, `*`, `+`, or a
    number with `.` or `)`, then a space. Each item with the first one's
    indentation is an action, with every line beneath it. The list ends at the
    first line that is no such item, is not blank or in a fenced block, and is
    indented no more than the first item.
  - **A paragraph** otherwise: one action, up to the first blank line or fenced
    block, with the fenced block and the list beneath it, in either order, when
    only blank lines are between. The list ends where a list of actions does. One
    after another paragraph is not part of the action.

## An action's ask

A list beneath an action's first line, or nested in its list item, belongs to
the action. Beneath a paragraph that asks a question with a `?`, and does not end
in `:`, it is the question's choices, and beneath anything else it is part of the
text.

- **`command`** is what its first fenced block holds, less the indentation of
  the block's opening line.
- **`options`** are the items of its first list, when the last paragraph above
  that list, fenced blocks aside, asks a question and does not end in `:`, and the
  ask is a `question` by what the action says without the list. The paragraph asks
  a question when it ends in `?`, or has one before a space, with any `)`, `*` and
  `_` between. At its end, backticks and `"` can also follow the `?` or `:`. Each item is one
  option, in order: its text on one line, without its marker and its fenced
  blocks. An item with no text is none.
- **`text`** is the action without its list marker, its fenced blocks and the
  list that gives its `options`, or the command when nothing else is left. An
  action with neither is no ask. The entries below read this text.
- **`kind`** is the first of these that holds:
  - `check`, when the action asks for a merge, as the next entry says, and
    names a commit that is not a full SHA, or several, or several methods, or
    its `gh pr merge` can't be read: crook could only merge something else, or
    in another way. The card shows the
    agent's command;
  - `merge`, when `gh pr merge` is in the command, or starts a code span in the
    text, or when the text asks for a merge in words, or by one pull request
    and the word "merge", as the entries of those names say;
  - `question`, when the text has a `?` that ends it or comes before a space,
    `)`, `*`, `_`, a backtick or `"`, or when it starts, after any `*` and `_`,
    with one of these, in any case: answer, approve, confirm, choose, decide,
    pick, reply, say, sign off, tell me;
  - `check`.
- **`subject`** is, on a `merge` ask, the pull request that the `gh pr merge`
  in the command, or else in the text's code span, names by its URL, or by its
  number and `--repo` or `-R`. A number alone means the pull request URL in the
  text that ends in it, and when several do, the one of them that the text asks
  in words to merge. When it names neither, as with a branch, it is the one
  the text asks in words to merge. Without a call, or with one that names
  nothing, it can also be the one of "One pull request and the word". An ask
  that leaves open which one has no subject. On any other ask, it is the first pull request URL in the text. Such
  a URL is `https://<host>/<owner>/<repo>/pull/<number>`.
- **`head`** is, on a `merge` ask, the commit that `--match-head-commit <sha>`
  names there, or else the one the text names, as 40 hex digits. In the text, a
  commit is a word of 7 hex digits or more that has both a letter and a digit,
  or that follows "commit", "head" or "sha". An ask needs none:
  [`contract.md`](contract.md) says what Merge does without one.

- **`method`** is, on a `merge` ask, the one that `--squash` or `-s`, `--merge`
  or `-m`, or `--rebase` or `-r` names there, or else the one the text names as
  part of asking for the merge, in any case:
  - joined to "merge", as in "squash-merge", "squash and merge" and "rebase and
    merge", unless an article or the like comes before it, as in "after the
    rebase and merge";
  - or just after the pull request: "with", "by", "using" or "as", and then
    "squash", "rebase", "merge commit", "squashing" or "rebasing"; or one of
    these alone in parentheses. What the text says of the method ends there:
    "with rebase conflicts resolved" names none.

  Any other "squash" or "rebase" in the text names none, as in "the rebase is
  pushed: merge <url>", and neither does one that asks for the merge of another
  pull request. An ask needs none: [`contract.md`](contract.md) says what Merge
  does without one.

**Several merges in one action** are one ask for each pull request, all with
the action's `text` and `command`, and each with the `kind`, `subject`, `head`
and `method` of its own merge. They are the pull requests that the `gh pr merge`
calls in the command name, in order, and then, when the text asks in words to
merge several, those of them that no call names. In code spans, only the first
call's pull request counts. Calls that leave open which pull request they merge
are one ask with no subject at most. An ask is a `check` when the text names a
commit and no call names one for its pull request, since the commit may be
another's, and when a call names a commit or method that could be for any of
several.

**A `gh pr merge` is read as a shell reads it**, by its quotes, backslashes and
comments, up to the end of its line or an unquoted `;`, `&` or `|`. The value of
a flag, such as `--body`, names no pull request. Those for the same pull request count together: the ask's commit
and method are what any of them names, and different ones are several. One with a
quote left open, or with more than one argument besides its flags, can't be
read.

**A text asks for a merge in words** when all of these hold:

- "merge" or "squash-merge", in any case, opens a line, or comes after
  punctuation and a space, or after "and", "then", "now", "please" or "is ready
  to";
- its clause, up to the word, has no "not", "don't" or the like, "never",
  "whether", "if", "when", "once", "until", "unless" or "before", and
  doesn't make the merge the agent's own, by "I'll", "we will", "I'm going to" or
  the like with no "you", "please" or "ready" after it;
- what follows it is a pull request: its URL or link; "PR" or "#" and its
  number, when the text has its URL; or "it", "this", "the PR" or the like, or
  nothing before the clause ends or goes on, as in "ready to merge when you
  are", when the text names only one pull request, and before the word.

  Another object, as in "merge main into" or "merge conflicts", is no such ask.

**One pull request and the word** are enough for a merge where the text asks for
none in the words above, since the operator has to press Merge and the card
shows what it merges. So a text that asks for no merge now, as in "hold the
merge until the name is settled: <url>", is a `merge` too. All of these hold:

- the text names one pull request in all, by its URL, and none by another
  number, as in "PR 12" or "#12", which may also be an issue's;
- it has "merge", "squash-merge" or "rebase-merge" as a word of its own, not as
  in "auto-merge", "merged" or "merge.go", and not in "merge conflict" or
  `gh pr merge`;
- neither counts in a code span, which may be something to paste, but for a URL
  alone in one;
- the action has a `gh pr merge` that names no other pull request or branch, or
  else no `command`, which Merge's would replace on the card, and no `?` as a
  `question` has it.

Its `method` is one joined to a "merge" in the text, or one in the forms above
later in that sentence: after "it" or "the PR", with up to six words for a name,
as the object of that "merge", or after the URL, a comma or a parenthesis.

One "merge" can ask for several pull requests, each by its URL, link or number,
joined by a comma, "and", "then", "&" or "+": "merge <url>, <url> and <url>".
Only the first is asked for when any later one goes on in words that may make it
the subject of a clause of its own, as in "merge <url>, and <url> is in review".
That is any word but those that crook knows to go on from a merge: a
conjunction, a preposition such as "with", "from", "for" or "to", or "too",
"first", "together" and the like. A method named before the first or
after the last is for each that has none of its own. Only the first such
"merge" in the text counts: a later one may be a fallback, or the agent's own to
do. An agent that asks for more puts each in a list item, or its call in the
command.

A turn the harness ended at the account's usage limit has no closing line: its
`limited` ask is the harness's own message.

## Changing it

Agents are told this format by crook's own instruction
(`core/writer/instruction.md`) and by workflows with skills that end on such a
line, dnbg-workflow in https://github.com/dbaggott/dnbg-plugins among them. A
change to the grammar keeps the meaning of every line that was valid, or its
pull request names the workflows that write such lines and what each has to
change.
