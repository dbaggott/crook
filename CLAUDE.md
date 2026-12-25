# crook

Load `dnbg-practices:coding-practices` before writing or reviewing anything
here.

## Run a branch's crook only through scripts/try.sh

The machine's own crook is usually in use, and any other way of running a build
can change its cards:
[Trying a branch](docs/development.md#trying-a-branch).

## Changes follow ARCHITECTURE.md

A change follows `ARCHITECTURE.md`'s principles, and keeps its descriptions and
Departures true: a change that removes a departure deletes its bullet, and one
that changes a part, the decision table, card identity, hiding, the press model
or the merge edits it there. Each fact stays in the one home that
document names, and other documents link to it.

A principle changes knowingly, never in passing: when the design a change needs
can't follow one, the PR edits the principle and its description says which, and
why. Ask the operator first only when that would go against their intent, or when
their intent isn't clear.

## dnbg-workflow writes closing lines

The skills of dnbg-workflow, in https://github.com/dbaggott/dnbg-plugins, end
turns on lines written to `protocol/closing-line.md`, so a change to that
grammar follows its "Changing it".
