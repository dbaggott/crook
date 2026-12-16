# dnbg-inbox

An operator inbox for coding agents running under [Herdr](https://herdr.dev):
a queue of cards, one for each agent that needs the operator, holding
everything its current turn asks, with buttons that act on it and a box to
answer each ask. Its design is
[`ARCHITECTURE.md`](ARCHITECTURE.md).

It is not a Claude Code plugin, and the marketplace does not list it.

## Layout

- `core/`: the Go module `github.com/dbaggott/dnbg-plugins/dnbg-inbox/core`,
  whose `dnbg-inbox` command runs on the machine the agents run on.
- `protocol/`: JSON Schemas, with example files under `protocol/examples/`,
  for what crosses the boundary between the core and the agents and surfaces
  around it:
  - `item-list.schema.json`: what `dnbg-inbox ls --json` prints, and the
    server's list.
  - `act-result.schema.json`: what `dnbg-inbox act` prints, and the server's
    answer to a press or to a request it refuses or fails.
  - `act-request.schema.json`: a press sent to the server.
  - `ask-label.schema.json`: the `inbox.ask` label an agent's workflow writes
    on its terminal to say what its turn asks.
  - `prompt-label.schema.json`: the `inbox.prompt` label it writes before its
    harness shows a prompt, with the prompt's questions.

## Harnesses

dnbg-workflow writes the inbox contract
([`protocol/contract.md`](protocol/contract.md)) for these harnesses. It writes
the label on the Herdr terminal whose foreground process group ran the hook,
and on no terminal when none did, as for a hook run by a server shared
between sessions in a process group of its own:

- **Claude Code**: writes the contract at turn start, turn end, and a new or
  cleared session's start, and the `inbox.prompt` label before each question
  prompt, from `PreToolUse` on `AskUserQuestion`. Claude Code runs `PreToolUse` on its question
  tool, `AskUserQuestion`, before it shows a question, and `PermissionRequest`
  as it shows one, even with permissions bypassed, both with the questions and
  their options; at a permission prompt it runs `PermissionRequest` with the
  tool, its input and suggested permission changes, which are not the prompt's
  choices.
- **Codex**: writes the contract at turn start, turn end, and a new or
  cleared session's start, `/new` included, only when started with
  `codex --no-daemon`. By default Codex runs every session's hooks in one
  shared background daemon, in a process group of its own, so dnbg cannot
  tell which terminal a hook's session is in, and writes nothing.
  `daemon_auto_start = false` in Codex's config does not keep a session out of
  a daemon already running; `--no-daemon` does. Codex also runs a hook before it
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

On each machine, from a checkout of this repo, with Go on `PATH`:

```bash
dnbg-inbox/install-inbox.sh
```

It builds the core into `~/.local/bin`, or the folder `DNBG_INBOX_BIN` names,
and checks that the folder, Herdr's `hc` and `gh` (for the facts on pull
requests) are on the login shell's `PATH`, which `zsh -lc 'echo $PATH'` (or
your shell's equivalent) prints: Herdr, started from the Dock or Finder, runs
programs with that `PATH`, without what an interactive shell adds to it (a
version manager's `activate`, for example). Where Herdr is installed it also
links the [Herdr mod](#the-herdr-mod) into Herdr's mods folder, docks it, and
installs the banner notifier when terminal-notifier is installed and the
notifier is not. It installs from the repo's main checkout even when run from
a worktree, so removing the worktree does not break the mod; `--here`
installs from the checkout the script is in, to try a branch. It names each
step it could not finish. Run it again after pulling. Merge on a card also
needs dnbg-workflow's setup run once on each harness, as below.

### The server

To reach this Mac's cards from another of your devices over
[Tailscale](https://tailscale.com), add `--serve`:

```bash
dnbg-inbox/install-inbox.sh --serve
```

Tailscale must be signed in, and HTTPS certificates enabled for the tailnet
first, on the [DNS page](https://login.tailscale.com/admin/dns) of its admin
console, which puts your machines' names in public certificate logs. The script
records this Mac's Tailscale login as the one that may use the server, with the
Mac's tailnet name, in the `server` key of `~/.config/dnbg-inbox/config.json`.
It installs the launchd agent `dev.dnbg.inbox-server`, which runs
`dnbg-inbox serve` from login on and starts it again if it fails, and publishes
it at `https://<this Mac's tailnet name>:8738`, leaving your other
`tailscale serve` entries as they are. The first request can take half a minute,
while Tailscale gets the certificate. Every later run, with or without
`--serve`, restarts an installed server with the new core, waiting for a
running press to finish. Run it with `--serve` again after the Mac's tailnet
name or login changes. The server logs to
`~/Library/Logs/dnbg-inbox-server.log`. What it answers, and to whom, is in
[`ARCHITECTURE.md`](ARCHITECTURE.md), "The press model".

To remove it:

```bash
tailscale serve --https=8738 off
launchctl bootout "gui/$(id -u)/dev.dnbg.inbox-server"
rm ~/Library/LaunchAgents/dev.dnbg.inbox-server.plist
```

### Without a checkout

On a machine with agents and no checkout, install the core alone:

```bash
GOBIN=<dir> go install github.com/dbaggott/dnbg-plugins/dnbg-inbox/core/cmd/dnbg-inbox@<commit>
```

`<commit>` is a commit of this repo: its tags name plugin releases, not Go
module versions. `<dir>` is a folder on the login shell's `PATH`.

## Use

```bash
dnbg-inbox ls [--json]
dnbg-inbox act <item-id> <action-id> [--ask <key>] [--text <text>] [--answer <key>=<text>]... [--choose <key>=<option>]...
dnbg-inbox serve
```

`ls` prints the cards the agents on this machine have for you, and with
`--json` the item list that
[`protocol/item-list.schema.json`](protocol/item-list.schema.json) describes.
`act` presses a button, named by the item and action ids `ls --json` prints,
and for a button of one ask, that ask's key as `--ask`. `--text` is the text
for a picker's "type your own answer" option. Reply takes an `--answer` for
each ask you answer, and Answer, on a prompt with several questions, an
`--answer` or a `--choose` with one of its options for every question. It prints the result that
[`protocol/act-result.schema.json`](protocol/act-result.schema.json) describes,
`"result":"stale"` when the card, the ask or the button is gone. `serve` runs
[the server](#the-server), which launchd does for you. A surface, such as the
Herdr mod below, runs both for you.

An agent tells the inbox what it needs from you by writing the inbox contract,
[`protocol/contract.md`](protocol/contract.md). Which agents get cards, what
each card shows and which buttons it has, and how cards are named, hidden and
pressed are in [`ARCHITECTURE.md`](ARCHITECTURE.md).

Answering several asks on a card sends the agent one message, in which each
answer follows the whole text of the ask it answers, quoted. A card for a
Claude Code prompt with several questions shows them all, each with its
options to choose from and a box for another answer, and one Send fills in the
whole prompt in the agent's terminal, from whichever question it is at. If
the prompt is not where Send expects, because someone is answering it at the
terminal, Send stops, says which questions it answered, and does not submit.
A prompt with a question that takes several answers or shows previews still
shows one question at a time.

A card whose subject is a GitHub pull request shows the PR's title, state,
review decision, checks, mergeable state, diff size and the issues it closes,
read with your own `gh` login, and its reference opens it in the browser. A
second press of a picker option before the agent redraws its screen types the
option's number into the agent's input.

A `merge` ask about a GitHub pull request, from any agent, offers Merge
whenever a merge performer is installed. When the inbox is listed, the ask
shows the merge command the performer composes from GitHub's state right then,
in place of the one the agent wrote, or, when there is nothing to merge yet,
why. With no performer installed, the card shows no command, and says to
run dnbg-workflow's setup. Pressing Merge runs the performer's `merge-pr.sh` with the PR's URL,
under your own `gh` login, and it merges only when that composed merge works
now; otherwise it merges nothing, and the result says why. What a performer is
is in [`ARCHITECTURE.md`](ARCHITECTURE.md), "The merge performer".

dnbg-workflow's `scripts/` is the performer. The core finds it in the folder
`DNBG_INBOX_WORKFLOW_SCRIPTS` names, else where dnbg-workflow's setup recorded
it, the `performer` key of `~/.config/dnbg-inbox/config.json` (under
`$XDG_CONFIG_HOME` when that is set), else the newest version in Claude Code's
plugin cache. The setup rewrites the record on every run, so run it once on
each harness, and again after updating dnbg-workflow. Its merge script merges with the first method the
repository allows, of squash, merge and rebase, so a repository with a merge
convention enforces it in GitHub's allowed merge methods.

## The Herdr mod

`surfaces/herdr-mod/` draws the queue in Herdr: one card per agent, with
Jump, Snooze and Dismiss beside the agent's name, then each ask with its own
buttons and answer box, then Send. A snooze keeps the card away on this Mac
until its time is up or the agent moves on. Jump focuses the agent's pane, or, for an agent with none,
such as a sub-agent, peeks at it, where Keep gives it a tab. It runs
`dnbg-inbox ls --json` on every machine that has an agent, and each machine's
core reports only its own agents, leaving out those of any machine added to
its Herdr. It runs it again whenever an agent's status, turn or labels change
and once a minute besides, and puts the item count on the Dock icon, as 9+
past nine.

When a card arrives while Herdr is not the active app, the mod posts a macOS
banner: the agent, where it runs, and the card's first line. Clicking it shows
the agent in Herdr, and the banner leaves Notification Center when its card
leaves the inbox. Cards that arrive while Herdr is in front get no banner,
and neither do cards already there when the mod starts or when a machine's
agents first come into view.

[`install-inbox.sh`](#install) links the mod into Herdr's mods folder, runs
`dock.sh` and, the first time, `notifier.sh`; the rest of this section says
what those do, for running them by hand.

Banners go through a notifier installed once per Mac, which needs Homebrew's
`terminal-notifier` (`brew install terminal-notifier`).
`dnbg-inbox/surfaces/herdr-mod/notifier.sh` installs
`~/Applications/Herdr Inbox.app`, a copy of terminal-notifier with Herdr's
icon, and posts a test banner, which makes macOS ask whether to allow
notifications from Herdr Inbox. Allow them. They then have their own entry,
Herdr Inbox, in System Settings → Notifications. Run it again after updating
terminal-notifier or Herdr. Without the notifier, or with its notifications
not allowed, the inbox posts no banners and says why above its cards.

`dock.sh` makes the inbox a panel beside Herdr's Files and Changes, with an
Inbox button after theirs in the tab row that opens and closes it and shows
the card count. As with Files and Changes, each space remembers whether its
panel was open. Herdr's own layouts are read-only, so it works on a personal
layout: it clones Herdr's `main` layout as `herdr-inbox` unless that exists
(`dock.sh <name>` names another), adds the panel and the button once each,
removes the separate inbox column an earlier `dock.sh` added, and switches to
the layout. It needs a running Herdr window and `jq`. The button fetches the
cards, posts the banners and sets the Dock badge, so they work from the moment
the layout shows, whether or not the panel was ever opened; the badge is
cleared when the inbox leaves the layout.

Herdr does not see changes behind the symlink; `install-inbox.sh` reloads
the mod as below. By hand: after updating the checkout,
`touch -h "${HERDR_APP_HOME:-$HOME/.config/herdr-app}/mods/dnbg-inbox"`
reloads the mod. After pointing the link at a different folder, such as
another worktree, that is not enough: Herdr reports the mod missing until you
switch to another layout and back to the inbox's:

```bash
herdr-app do layout.switch --name main
herdr-app do layout.switch --name herdr-inbox
```

## The Android app

`surfaces/android/` shows the cards of every machine that runs
[the server](#the-server) as one queue, drawn as the mod draws them. A snooze
there keeps the card away on the phone alone. While it is open, it asks each
machine for its cards every two seconds, and has their facts read again when
it comes to the front. It does not notify. The app and each machine's inbox
are updated together: when their versions differ, the app says which to
update instead of showing that machine's cards.

To install it, on a phone with Android 12 or later, signed in to your tailnet:

1. In the phone's browser, open
   [the app's releases](https://github.com/dbaggott/dnbg-plugins/releases?q=inbox-android)
   and download `dnbg-inbox.apk` from the newest. Open it, and allow the
   browser to install apps when Android asks.
2. Open the app, type a machine's full Tailscale name, such as
   `mac.tail1234.ts.net`, and press Add. Machines, at the top, adds and
   removes more.

To update it, install the newest release the same way. It installs over the
old one and keeps your machines.

A machine the app can't reach keeps its last cards, with the time they were
read and why the request failed, and with their buttons off. Jump opens the
Herdr app and says which agent to look for, since Herdr has no link to one
agent. The app never sends a press again by itself: when the answer is lost, it
says so, and the card's buttons come back once the machine's list shows that the
press did not settle it. A press that answered the agent takes its card away at
once. When a card goes before your answers on it were sent, or after a press on
it did nothing, a line at the top says so and keeps your answers to copy until
you dismiss it.

## Develop

```bash
(cd dnbg-inbox/core && go vet ./... && go test ./...)
(cd dnbg-inbox/surfaces/herdr-mod && node --test test/inbox.test.js && herdr-app check .)
dnbg-inbox/surfaces/android/gradlew -p dnbg-inbox/surfaces/android testDebugUnitTest lintDebug
dnbg-inbox/surfaces/android/gradlew -p dnbg-inbox/surfaces/android installDebug
```

The core's tests run against a fake `hc` and `gh` and validate the examples
and `ls` output against the schemas. The mod's tests run its item handling,
which imports nothing from Herdr, against the same examples.

The Android app needs a JDK, and the Android SDK in the folder `ANDROID_HOME`
names. Its tests run on the JDK, with no phone or emulator, and read the same
examples. `installDebug` installs it on the phone or emulator `adb devices`
lists, beside a released one. A merge to main that changes the app or the
protocol publishes a release
([`inbox-android-release.yml`](../.github/workflows/inbox-android-release.yml)).
