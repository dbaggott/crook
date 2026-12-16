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
 (dnbg = reference writer)                                                                      (Herdr mod, Android app)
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
  asks of the operator, an empty list included. Each write carries the pid it
  was written for.
- **Herdr** runs the agents' terminals. It owns each agent's status
  (`working`, `blocked`, `done`, `idle`, `error`) and its message, its own turn
  count, the terminal's foreground pid, which is the agent's process, the
  terminal's labels, its screen, and the keys and text sent to it.
- **The core**, `core/`, is the `dnbg-inbox` command on the machine the agents
  run on. It owns whether an agent gets cards and which, each card's id and
  buttons, the facts about a card's subject, hiding, the stale check, and every
  effect a press has. It keeps no state of its own: what it needs between runs
  is in Herdr's labels.
- **The server**, `dnbg-inbox serve` (`core/serve/`), gives a surface on
  another device what `ls` and `act` give one on this machine, over HTTP. It
  is the core's own functions behind two requests, so it decides nothing about
  cards. It owns who may ask, when the list it holds is recomputed, and which
  cards have a press that list does not reflect yet. The list is a copy it can
  lose.
- **The merge performer** is a directory of two scripts the core runs for a
  pull request. It owns the merge command for the PR as GitHub's state stands,
  and making that merge. dnbg-workflow's `scripts/` is the one this project
  uses.
- **The surfaces** draw the cards: `surfaces/herdr-mod/` in Herdr, and
  `surfaces/android/` on a phone, from the server of each machine.
  A surface owns the drawing, the badge, the notifications that a card
  arrived, when to list again, and the navigate actions, such as Jump and
  Open. It decides no card and runs no effect.
  For half a second after a button appears or moves other than by scrolling, a
  surface ignores presses on it, so that a list change does not put another
  button under a press.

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

A label whose `pid` is not the terminal's foreground pid is another agent's, so
it counts as missing, and a new agent in a terminal inherits neither the
previous agent's asks nor its hiding (D14).

Herdr's turn does not reset when a new agent starts in a terminal another agent
ran a turn in. So an agent without the contract, just started in such a
terminal, gets the fallback card before its first turn ends, which dismissing
it hides until then. In a new terminal it gets none.

The cards, with the ask kind each carries:

- **An ask's card**, `question`, `check` or `merge` as the ask says, shows the
  ask. A subject a provider claims, such as a GitHub PR, adds its facts.
- **The blocked card**, `blocked`, shows Herdr's status message. When the harness has a
  picker reader and the screen shows a picker, it carries the picker's question
  and one button per option that answers it. An option that types an answer,
  such as Claude Code's "Type something else", is one whose button takes text,
  in each harness where a live run has shown that to work (the `box` readers in
  `core/inbox/picker.go`), and has no button elsewhere or while its open box
  holds a draft. One that leaves the picker unanswered, "Chat about this", has none.
  When the question says in how long the harness will answer it, the card says
  "soon" for the time, which would be out of date.
- **The error card**, `error`, shows Herdr's status message, or "The agent reported an
  error" when there is none. It replaces any asks the label has.
- **The fallback card**, `stopped`, says the agent stopped without declaring next steps,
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

A card's id is `<address>:<pid>:<turn>:<key>`.

- The pid is the terminal's foreground pid, so a new agent in the terminal
  starts with new cards (D14).
- The turn is the label's turn when the agent has a valid label of its own pid,
  and Herdr's turn otherwise. The label's turn carries a `w` prefix, so the two never
  match.
- An ask's key is the `id` its writer gave it, or otherwise a short hash of its
  kind, subject, text and command. An ask that repeats an earlier ask's `id`
  keys on the hash, so every ask gets a card. Identical asks are one card.
- A status card's key is its kind and a short hash of what it shows: its text,
  and for a blocked card with a picker, the picker's digest. A countdown on the
  screen counts for neither, so the card and its buttons stay the same while the
  number changes, and once it stops.

A key names what the card is, never where it sits in the label, so a writer
that rewrites or reorders its label within a turn moves no dismissal onto a card
the operator has not seen (D6). A writer's `id` takes the hash's place, so a
card keeps its dismissal through an edit of its text for as long as its writer
keeps the `id` on that ask. The turn stays in the id because the writer
re-raises an outstanding ask at every turn end, and a re-raise means it is still
needed (D7).

Hiding lives in one label per agent, `inbox.hidden`, as JSON:

```json
{"pid": 48810, "dismissed": {"<key>": "<turn>"}, "snoozed": {"<key>": 1800000000000}, "blocked": 1800000000000, "agent": 1800000000000}
```

It holds:

- the foreground pid it was written for. Entries written for another pid hide
  nothing, and the next write drops them (D14). While the agent hands the
  terminal to a child in a process group of its own, Herdr reports the child's
  pid, so a press then drops the agent's entries. An editor the agent opens runs
  in the agent's own group and changes nothing;
- the dismissed cards' keys, each with the turn it was dismissed in. A
  dismissal hides its card for that turn only (D7);
- the snoozed cards' keys, each with its deadline in Unix milliseconds, and an
  agent snooze with its deadline. A snooze hides its card, or every card of the
  agent, until its deadline, across turns, since an agent waiting on its
  subagents ends a turn at every notification (D12);
- the latest deadline of the snoozes of the agent's blocked cards. A blocked card
  whose screen could not be read has another key than the prompt's, and is hidden
  until then. The deadline is kept apart because a key does not say what kind of
  card it is: a writer's `id` can look like a status card's key.

Each write drops dismissals from turns other than the agent's current one, and
snoozes past their deadline, so the label stays bounded although keys are not
(D8).

## The press model

```bash
dnbg-inbox ls [--json]
dnbg-inbox act <item-id> <action-id> [--text <text>] [--for <duration>]
dnbg-inbox serve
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
  before either performer script runs. Text typed into a terminal is the
  operator's own, and a picker option's key is its number.
- **A picker option's press goes by whether a text box is open on the screen**,
  since an open box takes a number as text. With none open, it presses the
  option's number. With one open, a plain option's press first leaves it, with
  the harness's key for that, and the press of the option whose box it is
  presses no number. A typed option's text is sent only once the screen shows
  the same picker with that option's box open and empty. When the screen does
  not show what the press waits for within `redrawTimeout` (2 s), the press is
  an error and sends nothing more. That text is the only one sent to a blocked agent: Reply is
  left for `hc` to refuse there, since it would answer the agent's dialog. Two
  option presses in one process take turns, so the second goes by the screen
  the first left. Two `act` commands at once do not.
- **`serve`** answers `GET /v1/cards` with the last list it computed, without
  waiting on GitHub, and runs the press in a `POST /v1/act` as `act` does. It
  recomputes the list when Herdr reports a change to an agent's status, turn
  or labels or the end of a terminal, after every press, soon after a
  recompute that failed, and once a minute for GitHub's facts. When the last
  recompute failed, it answers an error rather than an old list.
- **The list `serve` answers names the cards whose press it does not reflect
  yet**, as `pressed`: from a press's start until a recompute that began after
  the press ended has succeeded. The second after a Reply or a picker option
  counts as part of the press, since the agent takes a moment to start its
  turn. An agent action's press names every card of the agent. A surface keeps
  those cards' buttons disabled.
- **A press on `serve` runs to its end**, whether or not its client is still
  there, unless it hangs for minutes. Told to stop, the server takes no new press and finishes the running
  ones first.
- **`serve` answers only the operator's own app.** It listens on localhost, and
  `tailscale serve` publishes it on the tailnet. A request needs all of: the
  operator's login in `Tailscale-User-Login`, which Tailscale sets and strips
  from what a caller on the tailnet sent; this machine's tailnet name as its `Host`; and a `Dnbg-Inbox-Client`
  header, with any value. A web page in the operator's browser carries their
  login too, but cannot add the header without a permission the server never
  gives. A program on the agents' own machine can reach the localhost port and
  forge all three, so every local user and process is trusted.

What `ls` prints and `act` returns are `protocol/item-list.schema.json` and
`protocol/act-result.schema.json`. `serve` answers in the same two forms, a
request it refuses or fails included, and takes a press as
`protocol/act-request.schema.json`.

## The merge performer

A merge performer is a directory holding two executable scripts. Anything that
provides it is a performer; the core reads only these parts of their output:

- `merge-command.sh --pr=<URL>`: the `pr=` line's `form=` and `reason=`, and
  the lines under `── command ──`. A merge card shows that command, composed
  when `ls` runs, in place of the ask's own `command`. A `none` form shows its
  reason as a `merge` fact, with no command and no Merge, and so does a
  composition that fails or runs out of time, with its error, or that finds
  no performer installed.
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

- **P4.** When neither `$DNBG_INBOX_WORKFLOW_SCRIPTS` nor setup's record names
  a performer, the core looks for dnbg-workflow's scripts in Claude Code's
  plugin cache (`newestCached`, `core/workflow/merge.go`), which the parent's
  C5 keeps as the last route. Removed by
  https://github.com/dbaggott/dnbg-plugins/issues/289.
