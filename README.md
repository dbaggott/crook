# dnbg-inbox

An operator inbox for coding agents running under [Herdr](https://herdr.dev):
a queue of cards, one per thing an agent's current turn asks of the operator,
with buttons that act on it. The design is
https://github.com/dbaggott/dnbg-plugins/issues/214.

It is not a Claude Code plugin, and the marketplace does not list it.

## Layout

- `core/`: the Go module `github.com/dbaggott/dnbg-plugins/dnbg-inbox/core`,
  whose `dnbg-inbox` command runs on the machine the agents run on.
- `protocol/`: JSON Schemas, with example files under `protocol/examples/`,
  for what crosses the boundary between the core and the agents and surfaces
  around it:
  - `item-list.schema.json`: what `dnbg-inbox ls --json` prints.
  - `act-result.schema.json`: what `dnbg-inbox act` prints.
  - `ask-label.schema.json`: the `inbox.ask` label an agent's workflow writes
    on its terminal to say what its turn asks.

## Harnesses

dnbg-workflow writes the inbox contract
([`protocol/contract.md`](protocol/contract.md)) for these harnesses:

- **Claude Code**: writes the contract at turn start, turn end, and a new or
  cleared session's start.
- **Codex**: writes the contract at turn start, turn end, and a new or
  cleared session's start, `/new` included. Codex also runs a hook before it
  shows a question, `PreToolUse` on its question tool with the questions and
  their options, and one before a permission prompt, `PermissionRequest` with
  the tool and its input.
- **OpenCode**: writes nothing. OpenCode has turn-start, turn-end and
  session-start hooks, but they run in dnbg's server plugin. By default that
  server is shared by every OpenCode window on the machine, so it cannot tell
  which terminal a session is in, or which terminal's label to write.
  https://github.com/dbaggott/dnbg-plugins/issues/280 is to write the contract
  from a plugin running in each window's own process. OpenCode has no hook of
  its own for a picker or a permission prompt. A server plugin sees both as the
  `form.created` and `permission.asked` events, and sees each permission check
  through its `evaluate` hook, whose `effect` is `ask` when a prompt is shown.
- **Antigravity CLI**: writes the contract at turn start and turn end. Its
  turn-end hook carries no message, so the contract is written from the
  transcript's final reply; a turn that ended without one keeps its started
  label. Session start writes nothing: Antigravity CLI runs that hook only
  just before a new conversation's first turn starts. It runs no hook when it
  shows a question or a permission prompt. `PreToolUse` on its question tool,
  `ask_question`, carries the questions and their options before the question
  shows.

## Install

On the agent machine, with Go and Herdr's `hc` on `PATH`, and GitHub's `gh`
logged in for the facts on pull requests:

```bash
GOBIN=<dir> go install github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/cmd/dnbg-inbox@<commit>
```

`<commit>` is a commit of this repo: its tags name plugin releases, not Go
module versions. `<dir>` is a folder on the login shell's `PATH`, which
`zsh -lc 'echo $PATH'` (or your shell's equivalent) prints, such as
`~/.local/bin`. Herdr, started from the Dock or Finder, runs programs with
that `PATH`, without what an interactive shell adds to it (a version
manager's `activate`, for example). Go's default install folder is often
added only there.

## Use

```bash
dnbg-inbox ls [--json]
dnbg-inbox act <item-id> <action-id> [--text <text>] [--for <duration>]
```

`ls` computes the items from Herdr's terminals each time it runs; the inbox
keeps no state of its own. A `blocked` agent gets an item that jumps to it.
When its harness is Claude Code, Codex, Antigravity CLI or OpenCode and its
screen shows a single-select picker, the item carries the picker's question
and one `option-<n>-<digest>` action per option, which presses the option's
number in the agent's terminal; an option that types an answer gets none. A
`done`, `idle` or `error` agent gets one item per ask in its `inbox.ask` label
for its current turn, or, with no such label, an item showing the last lines of
its screen. A `done` or `idle` agent with no label that has finished no turn
in its terminal yet, such as one just started, gets no item. A label that
counts turns itself, as dnbg-workflow's does, carries `ended`: while it is
true the agent gets the label's asks even when Herdr reports it `working`, as
Claude Code does after a turn ends while background work it started runs, and
once it is false the agent gets items by Herdr's status again. For a harness it
knows, the screen's lines leave out the harness's own interface below the
agent's output: for Claude Code, the input box, its footer, and the status
lines above it; for Codex, the prompt, its footer, and the blank, `Worked for`
and `└ Tip:` lines above it. Any other harness's lines are shown as they are,
less trailing blank lines.

An ask whose subject is a GitHub pull request URL gets the PR's title, state,
review decision, checks, mergeable state, diff size and the issues it closes,
and an `open` action. `ls` reads each PR once with `gh pr view`, all of them
at the same time, and gives up on any not read within 10 seconds; a card whose
PR could not be read gets an `error` fact instead, and `ls` still succeeds.
`act` reads no facts, so a press never waits on GitHub.

`act` carries out an effect action from an item: `reply` (`--text`), an
option, `dismiss`, `snooze` and `snooze-agent` (`--for`, Go duration syntax
such as `15m` or `4h`, default `1h`). It recomputes the item first and prints
`"result":"stale"` without acting when the item or the action is gone. An
option's id names its picker's question and options, so a press made on a
picker the agent has since replaced is stale. A second press of the same
option before the agent redraws its screen is not, and types the number into
its input.
Dismiss and snooze are labels on the agent's terminal, keyed to its turn, so
the agent's next turn brings its cards back. The turn is Herdr's, or `w` and
the label's own turn number for a label that counts turns itself, in item ids
too. Navigate actions, such as `jump`,
are the surface's to run.

A `merge` ask about a pull request, in a label dnbg-workflow wrote (`writer`
`dnbg`), also gets `merge`. Pressing it runs dnbg-workflow's `merge-pr.sh`
with that PR's URL, under your own `gh` login, and the script merges the PR
only when dnbg would hand you a merge command that works now: a plain merge,
auto-merge turned on, or a stack's merge requested from GitHub. Otherwise it
merges nothing, and the result says why. It merges with the first method the
repository allows, of squash, merge and rebase, so a repository with a merge
convention enforces it in GitHub's allowed merge methods. The script is the newest dnbg-workflow
version installed under `~/.claude/plugins/cache/dnbg/dnbg-workflow/`, or the
one in the scripts folder `DNBG_INBOX_WORKFLOW_SCRIPTS` names.

## The Herdr mod

`surfaces/herdr-mod/` draws the queue in Herdr: one group per agent, with
Jump and Snooze agent on its header, and the agent's cards beneath it, each
with its buttons. Jump focuses the agent's pane, or, for an agent with none,
such as a sub-agent, peeks at it, where Keep gives it a tab. It runs
`dnbg-inbox ls --json` on every machine that has an agent, and each machine's
core reports only its own agents, leaving out those of any machine added to
its Herdr. It runs it again whenever an agent's status, turn or labels change
and once a minute besides, and puts the item count on the Dock icon.

Install the core on every machine with agents, then, on the machine running
Herdr, from a checkout of this repo, link the mod into Herdr's mods folder
and dock it:

```bash
ln -s "$PWD/dnbg-inbox/surfaces/herdr-mod" "${HERDR_APP_HOME:-$HOME/.config/herdr-app}/mods/dnbg-inbox"
dnbg-inbox/surfaces/herdr-mod/dock.sh
```

`dock.sh` puts the inbox at the right edge of the window, where it stays
whichever space or tab is shown. Herdr's own layouts are read-only, so it
works on a personal layout: it clones Herdr's `main` layout as
`herdr-inbox` unless that exists (`dock.sh <name>` names another), adds the
mod as a block once, and switches to it. It needs a running Herdr window and
`jq`. The Dock badge is kept while the inbox is shown, and cleared when it closes.

Herdr does not see changes behind the symlink. After updating the checkout,
`touch -h "${HERDR_APP_HOME:-$HOME/.config/herdr-app}/mods/dnbg-inbox"`
reloads the mod. After pointing the link at a different folder, such as
another worktree, that is not enough: Herdr reports the mod missing until you
switch to another layout and back to the inbox's:

```bash
herdr-app do layout.switch --name main
herdr-app do layout.switch --name herdr-inbox
```

## Develop

```bash
(cd dnbg-inbox/core && go vet ./... && go test ./...)
(cd dnbg-inbox/surfaces/herdr-mod && node --test test/inbox.test.js && herdr-app check .)
```

The core's tests run against a fake `hc` and `gh` and validate the examples
and `ls` output against the schemas. The mod's tests run its item handling,
which imports nothing from Herdr, against the same examples.
