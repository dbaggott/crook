# Architecture

The inbox shows the operator every place an agent under Herdr needs them, as a
queue of cards with buttons, and nothing else. This document is its design:
who owns each decision, how cards are decided, named, hidden and pressed, and
the principles a change follows. Where the code does not yet follow a
principle, Departures says so, with the issue that removes it. How to install
and use the inbox is in `README.md`. A `D<n>` cited as a reason is a decision
of the inbox-contract project,
https://github.com/dbaggott/dnbg-plugins/issues/266.

## Parts

```
 Agent + contract writer        Herdr                    dnbg-inbox core                        Surfaces
 (dnbg = reference writer)                                                                      (Herdr mod; app later)
 ─────────────────────────      ─────                    ───────────────                        ──────────────────────
 turn start: ended=false  ──▶   stores labels,     ──▶   one decision:                    ──▶   draw cards, badge;
 turn end:   ended=true,        reports status,          status × label → cards or none         Jump / Open;
             asks (empty =      screen, keys             card keys from content                 call ls / act
             nothing owed)                               buttons from ask + subject
                                                         stale check on every press
 no contract ──────────────────────────────────────▶     fallback card
                                                         effects: reply, keys, hide labels,
                                                         merge via the installed performer ◀──▶ GitHub
```

- **The contract writer**: any agent's workflow that writes the `inbox.ask`
  label on its terminal. dnbg-workflow's turn hooks are the reference writer.
  It owns when a turn starts and ends, the turn's number, and what the turn
  asks of the operator, an empty list included.
- **Herdr** runs the agents' terminals. It owns each agent's status
  (`working`, `blocked`, `done`, `idle`, `error`) and its message, its own turn
  count, the terminal's labels, its screen, and the keys and text sent to it.
- **The core**, `core/`, is the `dnbg-inbox` command on the machine the agents
  run on. It owns whether an agent gets cards and which, each card's id and
  buttons, the facts about a card's subject, hiding, the stale check, and every
  effect a press has. It keeps no state of its own: what it needs between runs
  is in Herdr's labels.
- **The merge performer** is a directory of two scripts the core runs for a
  pull request. It owns the merge command for the PR as GitHub's state stands,
  and making that merge. dnbg-workflow's `scripts/` is the one this project
  uses.
- **The surfaces** draw the cards: `surfaces/herdr-mod/` today, an app later.
  A surface owns the drawing, the badge, when to list again, and the navigate
  actions, such as Jump and Open. It decides no card and runs no effect.

## The contract

An agent declares its next steps for the operator by writing the `inbox.ask`
label: it marks each turn started, then ended with its asks, and an empty list
means nothing is owed. The contract is the only thing the core reads about an
agent's intent, so any agent that writes it works with the inbox, and the core
knows nothing of any writer. Its rules, and the schema the core validates the
label against, are in [`protocol/`](protocol/).

## The card decision

One function decides an agent's cards from its Herdr status and the state of
its label for the current turn. `ls` and `act` both use it, and its test has one
case per row.

| Herdr status | Label | Cards |
| --- | --- | --- |
| `blocked` | any | the blocked card |
| `error` | any | the error card |
| any other | ended, with asks | one card per ask |
| any other | ended, no asks | none |
| `done` or `idle` | started, or invalid | the fallback card |
| `done` or `idle` | missing, at a Herdr turn above 0 | the fallback card |
| `done` or `idle` | missing, at Herdr turn 0 | none: no turn has run, as in an agent just started |
| `working` | started, missing, or invalid | none |

The cards:

- **An ask's card** shows the ask. A subject a provider claims, such as a
  GitHub PR, adds its facts.
- **The blocked card** shows Herdr's status message. When the harness has a
  picker reader and the screen shows a picker, it carries the picker's question
  and one button per option.
- **The error card** shows Herdr's status message, or "The agent reported an
  error" when there is none. It replaces any asks the label has.
- **The fallback card** says the agent stopped without declaring next steps,
  plus the label's validation error when the label was invalid. It shows no
  screen text.

One function builds every card's buttons, from its source, its ask kind, its
subject, and whether a merge performer is installed:

- every card: Jump and Snooze agent;
- an ask's card: Reply, Dismiss and Snooze, plus Open for a subject a provider
  claims, plus Merge for a `merge` ask whose subject is a GitHub PR when a
  merge performer is installed;
- the blocked card: Snooze, plus its picker's options. It has no Dismiss, since
  hiding it would leave the agent stuck unseen;
- the error and fallback cards: Dismiss and Snooze.

## Card identity and hiding

A card's id is `<address>:<turn>:<key>`.

- The turn is the label's turn when the agent has a valid label, and Herdr's
  turn otherwise. The label's turn carries a `w` prefix, so the two never
  match.
- An ask's key is the `id` its writer gave it, or otherwise a short hash of its
  kind, subject, text and command. Identical asks are one card.
- A status card's key is its kind and a short hash of what it shows: the status
  message, and for a blocked card with a picker, the picker's digest.

A key names what the card is, never where it sits in the label, so a writer
that rewrites or reorders its label within a turn moves no dismissal onto a card
the operator has not seen (D6). A writer's `id` takes the hash's place, so a
card keeps its dismissal through an edit of its text for as long as its writer
keeps the `id` on that ask. The turn stays in the id because the writer
re-raises an outstanding ask at every turn end, and a re-raise means it is still
needed (D7).

Hiding lives in one label per agent, `inbox.hidden`. It holds:

- the dismissed cards' keys, each with the turn it was dismissed in. A
  dismissal hides its card for that turn only (D7);
- the snoozed cards' keys, each with its deadline, and an agent snooze with its
  deadline. A snooze hides its card, or every card of the agent, until its
  deadline, across turns, since an agent waiting on its subagents ends a turn
  at every notification (D12).

Each write drops dismissals from turns other than the agent's current one, and
snoozes past their deadline, so the label stays bounded although keys are not
(D8).

## The press model

```bash
dnbg-inbox ls [--json]
dnbg-inbox act <item-id> <action-id> [--text <text>] [--for <duration>]
```

- **`ls`** computes every card from Herdr's terminals each time it runs. It
  reads the facts about each subject, and composes each merge card's command,
  all at the same time and within `FactsTimeout` (10 s). A subject it could not
  read in time gets a fact saying so, and `ls` still succeeds.
- **Each button is an action**, either navigate or effect. A surface runs a
  navigate action, such as Jump to a terminal or Open of a URL, itself. An
  effect action goes to `act`: Reply, a picker option, Dismiss, Snooze, Snooze
  agent and Merge.
- **`act`** recomputes the pressed card first (`core/inbox/act.go`), and prints
  `"result":"stale"` without acting when the card or the action is gone. A
  picker option's id carries its picker's digest, so a press on a picker the
  agent has since replaced is stale. `act` reads no facts, so only a Merge
  press waits on GitHub, in the performer.
- **No command runs agent-written text.** Text an agent wrote reaches a command
  only as a merge ask's PR URL, which is checked against the PR URL pattern
  before either performer script runs. Reply sends the operator's own text. A
  picker option sends the keys its harness's reader built from the option's
  number.

What `ls` prints and `act` returns are `protocol/item-list.schema.json` and
`protocol/act-result.schema.json`.

## The merge performer

A merge performer is a directory holding two scripts. Anything that provides it
is a performer; the core reads only these parts of their output:

- `merge-command.sh --pr=<URL>`: the `pr=` line's `form=` and `reason=`, and
  the lines under `── command ──`. A merge card shows that command, composed
  when `ls` runs, in place of the ask's own `command`. A `none` form shows its
  reason and offers no Merge, and so does a composition that fails or runs out
  of time, with its error as a fact.
- `merge-pr.sh --pr=<URL>`: the `result=` line, and on `result=NOT-READY` the
  `pr=` line's `form=` and `reason=`, which say why nothing merged. Pressing
  Merge runs it, under the operator's own `gh` login. It merges only when the
  composed merge works now, and otherwise merges nothing.

## Principles

Each principle keeps its number for good: departures and PRs cite them, so a
retired one leaves a gap.

- **P1. A card is a next step an agent declared, through the contract, for a
  turn its writer says has ended.** Only the agent knows whether its turn needs
  the operator, and Herdr's status cannot tell an agent that stopped from one
  waiting on its own background work (D1).
- **P2. Herdr's status makes a card only where the agent cannot declare: blocked
  at a prompt, failed, or stopped after a turn without the contract.** A blocked
  or failed agent needs the operator whatever its label says, so blocked and
  error override the label (D1, D4).
- **P3. An ended turn with no asks gets no card, whatever Herdr's status.** A
  main session ends turns to wait on its subagents, and only its writer can say
  it owes nothing then (D3).
- **P4. The contract is the interface, and the core knows nothing of any writer
  or workflow.** Any agent that writes the contract works with the inbox, and
  what a press does depends on the subject, not on who asked (D2, D10).
- **P5. Card text never comes from parsing the screen. The screen is read only
  for picker buttons.** A per-harness screen grammar breaks whenever its harness
  changes its look, and the agent's own declaration is exact (D5).
- **P6. One function decides an agent's cards, and one builds every card's
  buttons.** "Does this agent get a card" decided in several places is how the
  card logic grew by patches (D13); one table can be tested row by row.
- **P7. A card's key comes from its content, not its position.** A dismissal
  must never land on a card the operator has not seen (D6).
- **P8. A dismissal lasts its turn, and a snooze lasts until its deadline,
  across turns.** A re-raised ask is still needed, and a snooze is the operator
  choosing a time (D7, D12).
- **P9. Hiding lives in one label per agent, pruned on each write.** Content
  keys are unbounded, so a label per key would pile up on the terminal (D8).
- **P10. Merge runs no agent-written text: the core runs the installed performer
  with the PR URL, and the card shows the command composed when it is listed.**
  An agent's command can be hours stale or carry injected content, and what the
  operator reads should be what runs (D9).
- **P11. Each fact has one home, and every other document links to it.** The
  contract's rules live in `protocol/`; the decision table, card identity and
  hiding, the press model and the performer's interface live here. A copy that
  drifts is a document agents are told to follow (D13).

## Departures

Where the code does not yet follow a principle, each with the issue that
removes it:

- **P1.** The label's `ended` is optional: without it, a label is read for
  Herdr's turn while Herdr reports the agent stopped (`LabelResolver` in
  `core/inbox/items.go`, `protocol/ask-label.schema.json`). Removed by
  https://github.com/dbaggott/dnbg-plugins/issues/268.
- **P11.** The contract's writer rules are not written down; parts of them are
  in the schema's descriptions and in the comments of dnbg's writer
  (`dnbg-workflow/hooks/checks/write-inbox-ask.sh`). Its session-start write is
  in neither, and dnbg's writer does not make it, so a new session shows the
  previous session's asks. Removed by
  https://github.com/dbaggott/dnbg-plugins/issues/268.
- **P3.** dnbg's writer makes an ask of `**Your move:** nothing`
  (`write-inbox-ask.sh`). Removed by
  https://github.com/dbaggott/dnbg-plugins/issues/268.
- **P8.** dnbg's writer raises the turn at turn end, not turn start, so a turn
  that never ends shares the previous turn's number and a dismissal outlives
  its turn (`write-inbox-ask.sh`). Removed by
  https://github.com/dbaggott/dnbg-plugins/issues/268.
- **P6.** The card decision is split across three paths in `TerminalItems`
  (`core/inbox/items.go`): a blocked agent, an ended label, and the resolvers
  for every other stopped agent. A malformed label becomes a card through
  `LabelResolver` but is ignored by `endedLabel`. Removed by
  https://github.com/dbaggott/dnbg-plugins/issues/269.
- **P6.** Buttons are built in four places (`actionsFor`, `optionActions`,
  `claim` and `offersMerge`, `items.go`), and the error and idle cards get
  Reply. Removed by https://github.com/dbaggott/dnbg-plugins/issues/269.
- **P5.** A stopped or failed agent with no label for its turn gets an idle
  card made from its screen, trimmed by per-harness grammars (`GenericResolver`
  in `items.go`; `AgentOutput`, `claudeCodeOutput` and `codexOutput` in
  `core/inbox/screen.go`). The error card shows the screen, not Herdr's status
  message. Removed by https://github.com/dbaggott/dnbg-plugins/issues/269.
- **P2.** An agent in `error` whose label has no `ended` and matches Herdr's
  turn gets the label's asks, not the error card, since `LabelResolver` claims
  it before `GenericResolver` (`items.go`). Removed by
  https://github.com/dbaggott/dnbg-plugins/issues/269.
- **P7.** Card keys are positions: a label's asks by their index, and every
  status card at `g` (`GenericPosition`, `items.go`). Identical asks are two
  cards. Removed by https://github.com/dbaggott/dnbg-plugins/issues/269.
- **P8, P9.** Hiding is one label per position, `inbox.dismissed.<position>`,
  `inbox.snoozed.<position>` and `inbox.snoozed`, and a snooze ends with its
  turn (`core/inbox/hide.go`). Removed by
  https://github.com/dbaggott/dnbg-plugins/issues/269.
- **P11.** `README.md`'s "Use" restates the card decision, card ids, hiding
  and Merge's mechanics, and the README does not link to this document.
  Removed by https://github.com/dbaggott/dnbg-plugins/issues/269.
- **P4.** Merge is offered only on a label whose `writer` is `dnbg`
  (`offersMerge`, `items.go`). The performer is found only in Claude Code's
  plugin cache for dnbg-workflow, or `$DNBG_INBOX_WORKFLOW_SCRIPTS`
  (`FindScripts`, `core/workflow/merge.go`). Removed by
  https://github.com/dbaggott/dnbg-plugins/issues/270.
- **P10.** The merge card shows the ask's own `command`, and `ls` runs no
  `merge-command.sh` (`TerminalItems`, `items.go`). Merge is offered whether
  or not a performer is installed, and the press fails when none is found
  (`offersMerge`, `items.go`). Removed by
  https://github.com/dbaggott/dnbg-plugins/issues/270.
