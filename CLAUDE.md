# crook

Load `dnbg-practices:coding-practices` before writing or reviewing anything
here.

## Changes follow ARCHITECTURE.md

A change follows `ARCHITECTURE.md`'s principles, and keeps its descriptions and
Departures true: a change that removes a departure deletes its bullet, and one
that changes a part, the decision table, card identity, hiding, the press model
or the performer interface edits it there. Each fact stays in the one home that
document names, and other documents link to it. Changing a principle needs the
operator's sign-off, recorded in the issue or PR that makes it: a change that
can't follow one is a question for the operator, not a principle to edit.

## The contract crosses into dnbg-plugins at a pin

The writer of `protocol/`'s labels is dnbg-workflow, in
https://github.com/dbaggott/dnbg-plugins. Its CI runs
`TestDnbgTurnEndLabels` and `TestDnbgPromptLabel` from a pinned commit of this
repo on its own fixtures. A contract change lands here first; the dnbg-plugins
PR that brings the hooks in line with it moves the pin.
