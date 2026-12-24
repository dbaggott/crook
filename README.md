# crook

Crook is an operator inbox for coding agents: a queue of cards, one for each
agent that needs the operator, holding everything its current turn asks, with
buttons that act on it. The agents can run in any terminal. For those in
[Herdr](https://herdr.dev), a card also has a box to answer each ask and goes
to the agent's terminal. Its design is
[`ARCHITECTURE.md`](ARCHITECTURE.md).

The agents' side of it is a line each turn ends on, saying what the agent needs
from you. `crook setup` installs hooks that tell your agents to write it and
that turn it into the card's asks ([Harnesses](#harnesses)). Any agent whose
workflow keeps to [the contract](protocol/contract.md) itself, by running `crook
report`, gets the same cards, in Herdr or not.

## Layout

- `core/`: the Go module `github.com/dbaggott/crook/core`,
  whose `crook` command runs on the machine the agents run on. Its
  `core/writer/` is `crook hook`, which the agents' harnesses run.
- `protocol/`: the contract an agent's writer keeps to, `contract.md`, the line
  an agent ends a turn on for crook's own writer, `closing-line.md`, and JSON
  Schemas, with example files under `protocol/examples/`,
  for what crosses the boundary between the core and the agents and surfaces
  around it:
  - `item-list.schema.json`: what `crook ls --json` prints, and the server's
    list.
  - `act-result.schema.json`: what `crook act` prints, and the server's answer
    to a press or to a request it refuses or fails.
  - `act-request.schema.json`: a press sent to the server.
  - `report.schema.json`: what an agent's workflow gives `crook report` to say
    what its turn asks, and the prompt its harness shows.
  - `register-request.schema.json` and `unregister-request.schema.json`: a
    phone asking the server for its events, and no longer wanting them.
  - `event.schema.json`: what a push to a phone holds, once opened.

## Harnesses

crook's hooks write the contract
([`protocol/contract.md`](protocol/contract.md)) for the harnesses below, from
the line a turn ends on
([`protocol/closing-line.md`](protocol/closing-line.md)), which they tell the
agent of when its session starts. They report for the agent whose session ran
the hook, in Herdr, in any other terminal, or in Claude Code's extension for
VS Code. For a subagent they only keep the permissions it asks for (`crook decisions`), and outside Herdr
they do nothing for a session that its harness says has no operator: `claude -p`, one of the Claude Agent SDK, `codex exec`, `codex review`
and `agy -p`. Other scripted runs count as sessions with one, `codex exec
--remote` into Codex's shared daemon among them. Outside Herdr, a prompt that
waits in the middle of a turn makes a card only in Claude Code so far
(https://github.com/dbaggott/crook/issues/172).

An agent can end its turn without that line. Claude Code and Codex then have it
go on once, to say whether it needs you. When it still doesn't, or in OpenCode
and Antigravity CLI, which can't be asked, its card says that it stopped without
saying so, with the end of its last message.

Outside Herdr, you can answer Claude Code from its card: Reply, for a day after
the turn ends, and at a prompt Allow, Deny or the question's answers, while its
terminal still shows the prompt too. What can only be answered in the terminal,
such as a subagent's permission and anything Codex asks, says so on its card.
Claude Code doesn't tell crook of a "Yes" in the terminal until the tool is
done, so for that long the card stays.

- **Claude Code**: writes the contract at turn start, turn end, a new or
  cleared session's start, and a session's end, and the report's `prompt` before each question
  prompt, from `PreToolUse` on `AskUserQuestion`. A turn that stops at the
  account's usage limit ends with a `limited` ask. Claude Code runs `PreToolUse`
  on its question tool, `AskUserQuestion`, before it shows a question, and
  `PermissionRequest` as it shows one, even with permissions bypassed, both with
  the questions and their options; at a permission prompt it runs
  `PermissionRequest` with the tool, its input and suggested permission changes,
  which are not the prompt's choices. That, and the answers `PostToolUse` has
  of a question, go in what `crook decisions` shows, a subagent's permissions
  included.
- **Codex**: writes the contract at turn start, turn end, a new or cleared
  session's start, `/new` included, and a session's end, only when started with
  `codex --no-daemon`. By default Codex runs every session's hooks in one
  shared background daemon, in a process group of its own, so crook cannot
  tell which terminal a hook's session is in, and writes nothing. A new
  session in the daemon says so, with the fix.
  `daemon_auto_start = false` in Codex's config does not keep a session out of
  a daemon already running; `--no-daemon` does. Codex also runs a hook before it
  shows a question, `PreToolUse` on its question tool with the questions and
  their options, and one before a permission prompt, `PermissionRequest` with
  the tool and its input.
- **OpenCode**: writes the contract from a plugin of crook's own, which OpenCode
  2.5.1 loads in each of its windows. OpenCode's own hooks run in a server that
  every window shares by default, which cannot tell which terminal a session is
  in. A window's report is that of the last turn of the session it shows: `/new`
  and a switch to another session take the last one's card away, and going back
  brings it back, dismissed or not. Undoing a turn makes the one before it the
  last. A turn that fails or is interrupted keeps its started report. The
  plugin's part in the server tells each session's agent, but not a subagent,
  how to end a turn, `opencode run`'s included, which has no window and so no
  card. OpenCode has no hook of its own for a picker or a
  permission prompt. A server plugin sees both as the `form.created` and
  `permission.asked` events, and sees each permission check through its
  `evaluate` hook, whose `effect` is `ask` when a prompt is shown.
- **Antigravity CLI**: writes the contract at turn start and turn end. Its
  turn-end hook carries no message, so the contract is written from the
  transcript's final reply; a turn that ended without one keeps its started
  report. Session start writes nothing: Antigravity CLI runs that hook only just
  before a new conversation's first turn starts. It runs no hook when it shows a
  question or a permission prompt. `PreToolUse` on its question tool,
  `ask_question`, carries the questions and their options before the question
  shows.

## Install

crook has three parts, each installed on its own:

- **The core**, the `crook` command, on every machine that runs agents, macOS
  or Linux. It needs, on the login shell's `PATH`, `gh`, signed in, for the
  facts on pull requests, and for agents in Herdr, Herdr's `hc`.
- **The Herdr mod**, on the Mac or Linux computer where you use Herdr's app,
  which shows the cards of every machine its Herdr has added. The core carries
  it. For banners, a Mac needs Homebrew's `terminal-notifier`, and Linux a
  desktop with a notification service, as GNOME and KDE Plasma have.
- **The Android app**, on your phone, with **the server** on each machine
  whose cards it shows. The server runs on macOS and Linux and needs
  [Tailscale](https://tailscale.com) on the machine and the phone, in one
  tailnet. Notifications also need a Firebase project of your own
  ([Notifications](#notifications)).

Your agents need a writer of [the contract](protocol/contract.md), which is
crook's own [hooks](#the-hooks) unless their workflow has one. Without one, an agent's card says only that it is waiting for a
prompt, and Reply sends it one.

### The core and the mod

On each machine, install the core. On a Mac, with Homebrew, which also
installs the `terminal-notifier` the mod's banners need:

```bash
brew install dbaggott/tap/crook
```

On a Mac or Linux, arm64 or amd64, with the curl installer:

```bash
curl -fsSL https://raw.githubusercontent.com/dbaggott/crook/main/install.sh | sh
```

It downloads the newest release's `crook`, checks it against the release's
checksums and, when `gh` is installed and signed in, its build provenance, and
installs it in `~/.local/bin`, or the `bin` folder of `PREFIX` when that is
set. With `CROOK_VERSION=<version>` before `sh`, it installs that release
instead. That folder must
be on the login shell's `PATH`, and the installer says when it is not. To
upgrade, run `brew upgrade crook`, or the curl installer again. With Go,
`GOBIN=<dir> go install github.com/dbaggott/crook/core/cmd/crook@latest`
builds a `crook` whose version is `dev`.

Then, on each machine:

```bash
crook setup
```

It checks that `crook` and `gh` are on the login shell's `PATH`,
which `zsh -lc 'echo $PATH'` (or your shell's equivalent) prints: Herdr,
started from the Dock or Finder, runs programs with that `PATH`, without what
an interactive shell adds to it (a version manager's `activate`, for example).
The `crook` it finds there must be the one you ran. Where Herdr's app is
installed, it writes the [Herdr mod](#the-herdr-mod) this `crook` carries to
`~/.local/share/crook/herdr-mod/` (under `$XDG_DATA_HOME` when that is set),
stamped with its version, links it into Herdr's mods folder, docks it, and
sets up [banners](#the-herdr-mod). Without Herdr's app it skips that part.
It asks whether to install [the hooks](#the-hooks) in your coding agents, and
whether to set up [the server](#the-server) your phone reaches, and remembers
both answers. It names each step it could not finish, exits 1 while one is
left, and ends by printing `crook status`. Run it again after upgrading crook.
`crook version` prints the version, `dev` for a build that is not a release,
such as one `go install` makes. Until you rerun it after an upgrade between
releases, the mod says, above its cards, that it and the `crook` beside it are
from different versions; from one `dev` build to another, it cannot tell.

To see what is set up on a machine, and whether it works:

```bash
crook status
```

It reports crook's version, whether Herdr can be read, the Herdr mod, which agents have the hooks, and
whether the phone's server is running, when it starts and where it is
published. It changes nothing, and exits 1 when something needs you. A machine
without Herdr is no fault.

crook keeps its state in `~/.local/state/crook`, or in `$XDG_STATE_HOME/crook`.
An agent's hooks write there as the terminal it was started from sets that
variable, while the server reads the folder of the terminal `crook setup` ran
in, and Herdr's inbox that of Herdr's own environment. `crook setup` and `crook
status` say when either reads another folder than the terminal they run in, and
what to do.

To upgrade to the newest release in one step:

```bash
crook self-upgrade
```

It upgrades `crook` the way it was installed, with `brew upgrade` for a
Homebrew copy, or the newest release's curl installer into the same folder,
and then runs the new build's `crook setup`, the one on the login shell's
`PATH`, exiting as that does. It refuses, before changing anything, a `dev`
build, a copy that is neither Homebrew's nor in a `bin` folder you can write,
and one that is not the `crook` on the login shell's `PATH`.

#### The hooks

`crook setup` asks once whether to install crook's hooks, in each of Claude
Code, Codex, Antigravity CLI and OpenCode it finds: one whose command,
`claude`, `codex`, `agy` or `opencode`, is on the login shell's `PATH`, or that
has run here. Run it on every machine that runs agents. It keeps the answer as
`hooks` in `~/.config/crook/config.json`, and later runs bring the hooks up to
date, add them to a harness installed since, or leave them out, without asking.

```bash
crook setup --hooks      # install them, whatever you answered
crook setup --no-hooks   # take them out
```

They go in each harness's own user-level file, where setup changes only the
entries that run `crook hook`:

| Harness | File |
| --- | --- |
| Claude Code | `~/.claude/settings.json`, or in `$CLAUDE_CONFIG_DIR` |
| Codex | `~/.codex/hooks.json`, or in `$CODEX_HOME` |
| Antigravity CLI | `~/.gemini/config/hooks.json` |

OpenCode gets a plugin instead, in a folder of crook's own,
`~/.config/opencode/plugins/crook`, or in `$OPENCODE_CONFIG_DIR/plugins`.

Codex runs new or changed hooks only once you trust them: its next session
asks, or run `/hooks` in it. One agent must have one writer, so leave crook's
hooks out where a workflow of your agents writes the contract itself.

To turn crook off for one agent, start it with `CROOK_OFF` set to anything, as
in `CROOK_OFF=1 claude`: it is not asked for a closing line and has no card, in
Herdr too. Codex by default runs all its sessions in one shared daemon, which
has the environment it was started with, so there use `CROOK_OFF=1 codex
--no-daemon`. To have crook only for the agents in Herdr, set `"agents":
"integrations"` in `~/.config/crook/config.json`. `"closingLine": "herdr"`, an
older setting, does the same. OpenCode's shared server asks all of its sessions
for a closing line or none, by its own environment: whether it was started with
`CROOK_OFF`, and under that setting, from one of Herdr's terminals. Which windows have
cards goes by each window's.

#### Versions

crook has one version, `X.Y.Z`, shared by the core, the mod it carries and the
Android app. Each release, tagged `vX.Y.Z`, publishes all three, built from one
commit. `crook version` prints the core's, the app's Settings tab shows its own,
and the Herdr mod prints the version `crook setup` stamped on it at the bottom
right of its pane. The parts work together while they agree on the protocol's
version, the report contract's version and the server's `/vN` path. A release
that changes one of those is a major release, its first number going up: update
every machine, the mod and the phone together across it. Releases with the same
first number work together.

From a checkout, for working on crook, with Go on `PATH`:

```bash
git clone https://github.com/dbaggott/crook
crook/scripts/dev-install.sh
```

It builds the core into `~/.local/bin`, or the folder `CROOK_BIN` names, and
runs `crook setup --dev <checkout>`, which links the checkout's mod in place
of the copy the build carries, so that your edits show when the mod reloads,
and stamps no version on it. It installs from the repo's main checkout even
when run from a worktree, so removing the worktree does not break the mod;
`--here` installs from the checkout the script is in, to try a branch.
`--layout <name>` and `--phone` are passed to `crook setup`. Run it again
after pulling.

### The server

To reach this machine's cards from your phone over Tailscale, say yes when
`crook setup` asks, or run:

```bash
crook setup --phone      # set the server up, whatever you answered
crook setup --no-phone   # stop it, and remove its service and tailnet entry
```

Tailscale must be signed in, and HTTPS certificates enabled for the tailnet
first, on the [DNS page](https://login.tailscale.com/admin/dns) of its admin
console, which puts your machines' names in public certificate logs. Setup
records this machine's Tailscale login as the one that may use the server, with
its tailnet name, in the `server` key of `~/.config/crook/config.json`. It runs
`crook serve` as a service, with the `crook` on the login shell's `PATH`, so
that an upgrade does not leave it running a removed version, and starts it again
if it fails: on macOS the launchd agent `app.dnbg.crook-server`, from login on,
and on Linux the systemd user service `crook-server`, under
`~/.config/systemd/user/` (or the `XDG_CONFIG_HOME` that `systemctl --user
show-environment` shows, where systemd looks for it). It publishes it at
`https://<this machine's tailnet name>:8738`, leaving your other `tailscale
serve` entries as they are. The first request can take half a minute, while
Tailscale gets the certificate. Every later `crook setup`, with or without
`--phone`, restarts an installed server with the new core, waiting for a running
press to finish. Run it with `--phone` again after the machine's tailnet name or
login changes. The server logs to `~/Library/Logs/crook-server.log` on macOS,
and to the journal on Linux (`journalctl --user -u crook-server`): each press
and its result, a request it refused, and an agent's report it could not read,
once until its error changes. For more, such as every list it computes and every
request, put `"log": "debug"` in `~/.config/crook/config.json` and run `crook
setup` to restart it. What it answers, and to whom, is in
[`ARCHITECTURE.md`](ARCHITECTURE.md), "The press model".

On Linux, the service needs a systemd user session, and two steps need `sudo`,
which setup names rather than runs:

- `sudo loginctl enable-linger $USER`, so that the server starts at boot and
  keeps running with nobody logged in. Without it, it runs only while you are.
  If `gh` keeps its login in a desktop keyring, the keyring can be locked
  while nobody is logged in; `gh auth login --insecure-storage` keeps it in
  `gh`'s config file instead.
- `sudo tailscale set --operator=$USER`, so that you may publish with
  `tailscale serve`, which Tailscale otherwise lets only root do.

A Linux server does not report whether you are at the machine, so using it
does not keep the phone quiet, though its cards carry what its peers report
([Notifications](#notifications)).

To remove it, run `crook setup --no-phone`.

### The phone

Install [the Android app](#the-android-app) and add each machine that runs the
server. For notifications, each of those machines needs a key to the Firebase
project the app was built with, as [Notifications](#notifications) says.

## Use

An agent that needs a decision from you, but not to stop for it, runs:

```bash
crook ask <question> --about <work> [--option <answer>]... [--recommend <answer>] [--go-ahead] [--expires <duration>]
crook wait <id> [--timeout <duration>]
crook withdraw <id>
```

`ask` prints an id at once, and the decision gets a card of its own, beside the
agent's usual one. The card says what the agent recommends, and whether it waits
for you or goes ahead with that (`--go-ahead`). Reply answers it, and Dismiss
takes it back without an answer. The card stays until then, also when the agent
has ended, unless the agent gave it a time with `--expires`. `wait` ends once the
decision is settled, and prints it as JSON, with its `state` (`answered`,
`withdrawn` or `expired`), the `answer` and `settledBy`. With `--timeout` it ends
sooner, prints the decision as `open` and exits 3. Any agent can wait on an id,
not only the one that asked, for 30 days after it was settled. crook tells the
agents of your harnesses about this at the start of a session.

To look back at what your agents asked of you, and what came of it:

```bash
crook decisions [<words>...] [--last <n>] [--reacted] [--json]
crook decisions <id>
```

The first lists the last 20, newest first, or those with every one of the words:
what was asked, for which work, what came of it and how long it waited. The
second shows all of one, with the options, the recommendation and what the agent
said as it asked. It has the questions, checks and merges that turns end on,
question prompts, `crook ask` and, in Claude Code, permissions, from when crook
was upgraded and `crook setup` run. Where crook can't tell something it says so:
it knows the next message you typed, but not whether that was your answer, and
Claude Code doesn't say how you answered a permission. Another harness's prompts
are there only when you answered them from a card. Each machine has its own:
`ssh <machine> crook decisions` shows another's. They are kept for good, in
`~/.local/state/crook/decisions.jsonl`, which only you can read, and which you
can delete. A permission's command, or the start of what a tool was given, is
kept as it was, with any password or token in it.

To say what was wrong with a card, press React, the face in its corner, in Herdr
or the app, and choose any of "Didn't need me", "Needed more context" and "Card
format could be improved". Only crook gets it, never the agent, and the card
stays as it is. `crook decisions --reacted` shows the decisions whose cards you
reacted to, and how many got each reaction.

The other commands are for surfaces and scripts:

```bash
crook ls [--json]
crook act <item-id> <action-id> [--ask <key>] [--text <text>] [--answer <key>=<text>]... [--choose <key>=<option>]... [--tell-later]
crook tell <item-id> <text>
crook react <request>
crook serve
```

`ls` prints the cards the agents on this machine have for you, and with
`--json` the item list that
[`protocol/item-list.schema.json`](protocol/item-list.schema.json) describes.
`act` presses a button, named by the item and action ids `ls --json` prints,
and for a button of one ask, that ask's key as `--ask`. `--text` is the text
for a picker's "type your own answer" option. Reply takes an answer for
each ask you answer, and Answer, on a prompt's card, one for every question: an
`--answer` with a text, or a `--choose` with one of its options. A question that takes
several answers can have a `--choose` for each, and an `--answer` as well. It prints the result that
[`protocol/act-result.schema.json`](protocol/act-result.schema.json) describes,
`"result":"stale"` when the card, the ask or the button is gone. A Merge with
`--tell-later` returns without telling the agent, and `tell` then tells it what
the result has as `untold`. `serve` runs [the server](#the-server), which
launchd does for you. A surface, such as the
Herdr mod below, runs both for you.

An agent tells crook what it needs from you by writing the contract,
[`protocol/contract.md`](protocol/contract.md). Which agents get cards, what
each card shows and which buttons it has, and how cards are named, hidden and
pressed are in [`ARCHITECTURE.md`](ARCHITECTURE.md).

Answering several asks on a card sends the agent one message, in which each
answer follows the whole text of the ask it answers, quoted. A question that an
agent asked with a list of answers beneath it shows them to choose from, with a
box for another answer. A card for a
Claude Code prompt with several questions shows them all, each with its
options to choose from, their descriptions beneath them, and a box for another
answer, and one Send fills in the whole prompt in the agent's terminal, from whichever question it is at. If
the prompt is not where Send expects, because someone is answering it at the
terminal, Send stops, says which questions it answered, and does not submit.
Where a question takes several answers, you can choose several options and
write your own beside them, also when it is the prompt's only question. That
needs Claude Code 2.1.355 or a version that draws its prompts the same way;
in an older one, the card says what the prompt asks and you answer in the
terminal.

A card whose subject is a GitHub pull request shows the PR's title, state, base,
review decision, checks, mergeable state, diff size and the issues it closes,
read with your own `gh` login, and its reference opens it in the browser. A
second press of a picker option before the agent redraws its screen types the
option's number into the agent's input.

A `merge` ask about a GitHub pull request, from any agent, shows the merge
command the core composes from GitHub's state when the inbox is listed, in place
of the one the agent wrote, or, when there is nothing to merge, why. The agent
need not write a command: "merge" and the pull request's URL are enough. The
command and Merge are pinned to one commit: the one the agent judged ready, when
it names one with `--match-head-commit`, and otherwise the pull request's latest
when the card was read, which the card then says. Pressing Merge reads GitHub
again and, under your own `gh` login, merges that commit only when it is still
the latest and the merge works now; otherwise it merges nothing, and the result
says why. Once the merge has gone through, crook tells the agent in its
terminal, as a Reply does, so the agent goes on and the card goes, with any
other asks on it. A line, over the bottom of the app's list and beneath the cards
in the Herdr inbox, says for a few seconds what came of it: merged, or only
accepted by GitHub, as with auto-merge or a merge queue, whose later landing
crook does not follow. An agent that runs in nothing crook can send to is not
told, and the line says that. If the agent could not be told, the card comes
back and says so, and pressing Merge again tells it, or, for a pull request
waiting in a merge queue, a Reply does. If you merged in the browser, press
Merge to tell the agent. It merges into the base the pull request names,
whichever branch that is, and leaves deleting the merged branch to the
repository's "Automatically delete head branches" setting.

When a card asks for a merge and anything else, another merge or a question,
each merge has a tick instead of a button, on until you take it off or answer
that merge otherwise. Send says how many it merges, makes them in the card's
order, and tells the agent once what came of each, with your other answers. It
stops at the first that GitHub refuses, but not at one that waits on its checks
or in a merge queue, so when the order matters, make those merges separately.
When the first can't be merged, nothing is sent and the card stays.

The command shows the merge method, and Merge uses that one. It is the one the
agent names, as in `--rebase` or "rebase and merge", and otherwise your own on
GitHub for that repository: the one you last used there, or else the
repository's default. When GitHub does not allow yours there, it is the first
allowed of squash, merge and rebase. A method the agent names that the
repository's settings or the base branch's rules do not allow merges nothing,
and the card says `method-not-allowed`. How the merge is chosen is in
[`ARCHITECTURE.md`](ARCHITECTURE.md), "The merge".

A `done` ask says the agent's task is complete and nothing it started still
runs, and a `limited` ask that it stopped at the account's usage limit, with
when the limit resets when its harness says. A card with a `done` ask, and the
card of an agent without the contract that stopped, offer Exit agent and
Close terminal while the agent is stopped. Exit agent ends the agent and leaves
its terminal at the shell you started it from; an agent that is its terminal's
own program has no such button. Close terminal ends the agent and removes its
terminal, once you have held it down for a moment.

## The Herdr mod

`surfaces/herdr-mod/` draws the queue in Herdr: one card per agent, with Jump,
Snooze and Dismiss beside the agent's name, then each ask with its own buttons
and answer box, then Exit agent and Close terminal, when the card offers them,
and Send. Each card's stripe is the color of its category, as in the Android
app. A snooze keeps the card away on this Mac until its time is up or the agent
asks something else. Jump focuses the agent's pane, or, for an agent with none,
such as a sub-agent, peeks at it, where Keep gives it a tab. It runs `crook ls
--json` on every machine that has an agent, or still has cards in the list and
is among Herdr's machines, and each machine's core reports only its own agents,
leaving out those of any machine added to its Herdr. It runs it again whenever
an agent's status or turn or crook's record of it changes and once a minute
besides. It shows the cards of agents outside Herdr too, without Jump, on this
computer and on each of Herdr's machines, and learns of those from `crook
outside`, which it keeps running there. It puts the item count on the Dock icon,
as 9+ past nine. Cards stay in place as others come and go while the pointer is
over the pane, as [Parts](ARCHITECTURE.md#parts) says. Cards found at the same
time, as at a start, are listed this computer's first, then by machine and
agent. The mod's version is at the bottom right of its pane. When no card is
waiting, the pane shows the Android app's icon, `Baa-ram-ewe, baa-ram-ewe` over `There are no messages for you`, and how many of
the machines it read did not answer.

When a card arrives while Herdr is not the active app, the mod posts a banner, a
macOS banner on a Mac and a desktop notification on Linux: the agent, where it
runs, and the card's first line. Clicking it shows the agent in Herdr, or on a
Mac only brings Herdr to the front for an agent outside it, and the banner is
closed when its card leaves the inbox. Cards that arrive while Herdr is in front
get no banner, and neither do cards already there when the mod starts or when a
machine's agents first come into view. When an agent asks the same things again
after its own background work, such as a build it started finishing, its new
card gets no banner unless you acted on the earlier one: answered it, dismissed
it or snoozed it. A dismissal of a card stays over such repeats while the asks
are the same, and a snooze until its time is up.

[`crook setup`](#the-core-and-the-mod) links the mod into Herdr's mods folder,
docks it and sets up banners; the rest of this section says what those steps
do.

On a Mac, banners go through a notifier installed once per Mac, which needs
Homebrew's `terminal-notifier` (`brew install terminal-notifier`). `crook
setup` installs `~/Applications/Crook.app`, a copy of terminal-notifier with
Herdr's icon, and posts a test banner, which makes macOS ask whether to allow
notifications from Crook. Allow them. They then have their own entry, Crook,
in System Settings → Notifications. It makes the copy again when
terminal-notifier or Herdr's icon has changed since, so run it again after
updating either. Without the notifier, or with its notifications not allowed,
the inbox posts no banners and says why above its cards.

On Linux, banners go through `crook notify`, which posts them to the desktop's
notification service over the session bus, with Herdr's icon. Each
notification keeps a `crook` process running until it closes, which runs the
click and lets the mod close the notification later, even after Herdr
restarts. `crook setup` takes Herdr's app to be installed when `herdr-app` is
on the login shell's `PATH` or the app is where its installer puts it,
`~/.local/share/herdr-app`; failing both, run in a terminal, it asks you. It
posts a test notification. With no notification service, the inbox posts no
banners and says why above its cards.

`crook setup` makes the inbox a panel beside Herdr's Files and Changes, with an
Crook button after theirs in the tab row that opens and closes it and shows
the card count. As with Files and Changes, each space remembers whether its
panel was open. Herdr's own layouts are read-only, so it works on a personal
layout: it clones Herdr's `main` layout as `crook` unless that exists
(`crook setup --layout <name>` names another), adds the panel and the button
once each, points both at the mod on every run, and switches to the layout
when a Herdr window is open. The first run, which clones `main`, needs a
running Herdr window. The button fetches the
cards, posts the banners and sets the Dock badge, so they work from the moment
the layout shows, whether or not the panel was ever opened; the badge is
cleared when the inbox leaves the layout.

`crook setup` makes the link anew on every run, which reloads the mod. Herdr
does not see changes behind the link: after editing a checkout linked with
`--dev`, `touch -h "${HERDR_APP_HOME:-$HOME/.config/herdr-app}/mods/crook"`
reloads the mod. After the link moves to a different folder, such as another
worktree, or between `--dev` and the copy the build carries, that is not
enough: Herdr reports the mod missing until the layout is switched away and
back, which `crook setup` does. By hand:

```bash
herdr-app do layout.switch --name main
herdr-app do layout.switch --name crook
```

## The Android app

`surfaces/android/` shows the cards of every machine that runs
[the server](#the-server) as one queue, drawn as the mod draws them. A snooze
there keeps the card away on the phone alone, for a few lengths, until
tomorrow morning or until a time you pick, and folds it into Snoozed at the
bottom of the queue, which says when it comes back and wakes it early. Swiping
a card right snoozes it for the minutes set in Settings, 20 to start, and
swiping it left dismisses it. Settings choose what each direction does. A swipe
offers Undo for a few seconds, and a swiped Dismiss is sent only once that
offer ends. A card with no Dismiss, such as a blocked one, or with its buttons
off, is snoozed by a dismiss swipe instead, until its agent moves on or you wake
it. A line above the cards names each machine: a check when it has answered, a
turning arc while the app is still connecting to it, `!` when it is up but not
all its cards could be read, and an empty ring when it can't be reached. Only
when every machine has a check does an empty inbox say that there are no
messages; until then it shows the machines, each in its color on the Machines
tab's icon. Tap the line for the Machines tab. Each card's stripe is the color of
its category: waiting on you (blocked, an error, a question or a check),
stopped without saying what it needs, at the account's usage limit, or done
(ready to merge, or finished, with its terminal to close). Each card's place ends on its machine, after a dot in the color of how that machine
is doing. It reads each machine's cards when it is opened, with their facts
read again, when a machine says that something changed, after a press, and
when you pull the queue down, which also has the facts read again. While it is
closed, a card that arrives shows [a notification](#notifications). The app and
each machine's crook are updated together: when their versions differ, the app
says which to update instead of showing that machine's cards.

To install it, on a phone with Android 12 or later, signed in to your tailnet:

1. In the phone's browser, open
   [crook's latest release](https://github.com/dbaggott/crook/releases/latest)
   and download its `crook.apk`. Open it, and allow the browser to install
   apps when Android asks. Or add `https://github.com/dbaggott/crook` to
   [Obtainium](https://obtainium.imranr.dev), which installs the latest
   release's `crook.apk` and offers each new one.
2. Open the app, type a machine's full Tailscale name, such as
   `mac.tail1234.ts.net`, and press Add. The Machines tab, at the bottom, adds,
   edits and removes more, and says how each machine is doing: its icon has a
   bar for each machine: green when up, amber when it answers but serves no
   cards, as when nothing is published at the server's port or the server is
   stopped or stuck, amber too when it can't read Herdr, and so shows its cards
   without the buttons that need that, and grey when it can't be reached. The
   tab says when a failing machine is tried again, and its help button lists
   what the machine needs, from Tailscale on the phone to crook's server on the
   machine, marks the likely break, and shows the error. Tap a machine to try it
   now. Allow notifications when Android asks.

To update it, install the latest release the same way, or through Obtainium.
It installs over the old one, the `crook-android-v<n>` releases before 1.0.0
included, and keeps your machines. The Settings tab shows the app's version,
the same as `crook version` prints on a machine of the same release.

A machine the app can't reach keeps its last cards, marked with the time
they were read, and with their buttons off, less those its events say have
gone; the Machines tab says why the
request failed, in the machine's help. Jump, with the Herdr app's icon, opens
the Herdr app and says which agent to look for, since Herdr has no link to one
agent. The app never sends a press again by itself: when the answer is lost, it
says so, and the card's buttons come back once the machine's list shows that the
press did not settle it. A press that answered the agent takes its card away at
once. When a card goes before your answers on it were sent, or after a press on
it did nothing, a line beneath the cards says so and keeps your answers to copy
until you dismiss it.

### Notifications

Each agent has one notification at most, for its card. It shows the agent, its
place and what it asks, which you expand to read beyond its start, with up to
three of the card's buttons, which ask you to unlock the phone. A card with one
question has a reply box. One with several has none, and tapping it opens the
card. A question with more choices than fit, or that takes several answers, has none
of them as buttons. Snooze
lasts the length set in Settings, and the notification comes back with a sound when it is up,
unless the agent has asked something else. An agent that asks the same things
again after its own background work makes no second sound: its notification
shows the new card silently, unless you acted on the earlier one, or a press
you made on it did not go through. Tapping the notification opens the app. It goes
away when the card is settled anywhere. While the app is in front, a card gets
none, unless the app cannot read its machine's list. A reply typed on a
notification that got no answer is kept in the app, which warns that it may
already have reached the agent.

The Settings tab chooses, for each category of card, whether it notifies with a
sound, silently or not at all, and with which sound. Usage-limit and done
cards start silent, and the others with a sound. A machine can change any category's alert, and
its sound, for its own cards, so that one can be silenced or told apart by
ear. It also chooses the app's theme,
which starts dark.

"Quiet while I'm at my computer", on to start with, keeps the phone quiet while
you use a Mac that runs the server: a card that would sound shows silently.
You count as there while the Mac's screen is unlocked and it has had keyboard
or mouse input within "Away after", 5 minutes to start with, which the Settings
tab sets to 2, 5, 10 or 15. When you go idle that long or lock the screen,
the newest silent card that would have sounded sounds once, and new cards sound
again. Turning the switch off sounds it at once. Using the app on the phone
doesn't count as leaving: choose a shorter "Away after" to hear cards sooner.
A Mac that sleeps without locking first can keep the phone quiet for up to 30
minutes, and so can a phone that Android holds in Doze, which can put off the
Mac's word that you left. The Machines tab shows which
machine says you're at it, and until when. Only a Mac reports, and only while
its server runs, so a laptop with no agents needs `crook serve` for this.

For a card from one machine to stay quiet while you are at another, introduce
the two to each other once: run `crook peer invite` on one, and `crook peer
add` with what it printed on the other, within 10 minutes. Each then sends
the other whether you are at it, and every card carries what its machine
heard, so the phone needs no word from the Mac you are at, and a Mac with no
Firebase key of its own still tells its peers. `crook peer ls` lists a machine's peers, and `crook peer
remove` removes one, on that machine only. A peer the app has no machine for
shows on the Machines tab under the machine whose card said you are at it.

Very little is stored, so a notification is now and then wrong: after a server
restarts, one you swiped away comes back once, and a late message can leave the
notification of a settled card, or alert twice. Opening the app puts it right.
After a long time offline, Google can throw waiting messages away, and a
notification then says that some cards may have been missed.

Notifications go through Google's Firebase Cloud Messaging, encrypted so that
only your phone can read them. Each machine that runs the server needs a key to
your Firebase project, in `~/.config/crook/firebase-key.json` (under
`$XDG_CONFIG_HOME` when that is set):

```bash
gcloud auth login
(umask 077 && gcloud iam service-accounts keys create ~/.config/crook/firebase-key.json --iam-account=<email>)
gcloud auth revoke <Google account>
crook setup
```

`<email>` is the project's service account that may send messages. The last
line restarts the server, which reads the key as it starts, and refuses one that
other users of the machine can read. The key is a secret: make each machine its
own rather than copy one, so that a lost machine's can be deleted alone. Without
a key, the server serves the cards, sends nothing, and says so in its log, and
its cards change in the open app only when it is opened, after a press, and
when you pull to refresh. It
keeps the phones that registered in `~/.local/state/crook/phones.json`.

The released app belongs to this repo's Firebase project, whose keys only its
owner can make. To get notifications from your own machines, build the app with
a project of your own:

1. Make a project in the [Firebase console](https://console.firebase.google.com),
   on the free plan, and add two Android apps to it, `app.dnbg.crook` and
   `app.dnbg.crook.debug`.
2. Download its `google-services.json` over
   `surfaces/android/google-services.json`. It is not a secret.
3. In the same Google Cloud project, make a service account whose only right is
   `cloudmessaging.messages.create`, through a custom role, and make each
   machine a key as above.
4. Build and install the app as below. Android installs no update signed with
   another key, so remove a released app first.

## Develop

```bash
go vet ./... && go test ./...
(cd surfaces/herdr-mod && node --test && herdr-app check .)
surfaces/android/gradlew -p surfaces/android testDebugUnitTest lintDebug
scripts/android-dev.sh
```

The core's tests run against a fake `hc` and `gh` and validate the examples
and `ls` output against the schemas; `crook setup`'s run in a temporary home
against fakes of the commands it runs. The mod's tests run its item handling
against the same examples, and draw its options and buttons with stand-ins for
Herdr's modules.

The Android app needs a JDK, and the Android SDK in the folder `ANDROID_HOME`
names, or `sdk.dir` in `surfaces/android/local.properties`.
[`mise.toml`](mise.toml) pins both: run `mise install` in the checkout, then
`android sdk install platform-tools` once for the SDK's `adb`. Gradle
installs the rest of the SDK it needs on the first build.

The app's tests run on the JDK, with no phone or emulator, and read the same
examples.
`scripts/android-dev.sh` builds the debug app, labelled Crook Dev, installs it
beside a released one on the phone connected over USB or wireless debugging,
and opens it. It first checks for the JDK, the SDK, the SDK's
`platform-tools/adb` and a ready device, and names the fix for whichever is
missing: an unauthorized phone, an offline one, or none at all. With several connected, name one:
`scripts/android-dev.sh <serial>`. A pull request that changes what users get
adds a changelog fragment, which the next release publishes, as
[`changelog.d/README.md`](changelog.d/README.md) says; a release publishes the
binaries, the Homebrew formula and the APK
([`release.yml`](.github/workflows/release.yml)).
