> **crook** — an operator inbox for coding agents.

One queue of cards across your machines — one for each agent that needs you and one for each open decision — with buttons that answer, choose prompt options, or merge pull requests from any terminal, [Herdr](https://herdr.dev), or your Android phone.

## Why crook?

* **No lost questions, nothing extra:** Each agent that needs you gets at most one card, and each open async decision (`crook ask`) gets one of its own. Agents that finish cleanly or are waiting on background work alert nobody.
* **Works without agent cooperation:** Nothing crook needs relies on an agent following instructions. Hooks notice when an agent stops, fails, or blocks on a prompt; instructions and [the contract](protocol/contract.md) simply make cards richer with structured asks, choices, and merge actions.
* **Your terminal stays primary:** Talking to an agent directly in its terminal always works — you can ignore crook anytime and its cards clear as you type.
* **Any terminal, Herdr, or Android:** Works for Claude Code, Codex, OpenCode, and Antigravity CLI in ordinary terminals and VS Code's Claude Code extension. In [Herdr](https://herdr.dev), cards also jump to panes, exit agents, close terminals, and post desktop banners. The Android app combines every machine's cards into one queue over Tailscale.
* **Safe actions, honest status:** Merge cards never run agent-written commands — crook composes `gh pr merge` from live GitHub state, pinned to one commit and allowed method. Surfaces always show which machines answered so missing cards are never hidden.
* **Local-first across your machines:** No central server or cloud account. Each machine serves its own agents, keeps a local history of what agents asked (`crook decisions`), and peers directly with your other Macs so your phone stays quiet while you're at any of them.

## How it works

1. **Agents notify crook (or hooks notice):** `crook setup` installs hooks or plugins for your coding harnesses (and any workflow can write [the contract](protocol/contract.md) via `crook report`). Agents can also raise non-blocking questions with `crook ask` and keep working.
2. **One queue wherever you look:** Cards show in the Herdr mod on macOS or Linux, in the Android app over Tailscale, or via `crook ls`.
3. **Answer from the card or the terminal:** Reply, pick prompt choices, fill in multi-question prompts, or merge pull requests straight from a card (`crook act`), or type in the terminal as usual.

## Install

crook has three parts: **the core** (`crook`, on every machine running agents), **the Herdr mod** (carried by the core, on machines running Herdr), and **the Android app** (with `crook serve` on each machine your phone reaches).

The core expects `gh` (signed in) on your login shell's `PATH` for pull request facts and merges, and Herdr's `hc` for agents in Herdr.

### 1. Install the core and run setup

On every machine that runs agents — or any Mac you want to keep your phone quiet at:

**With Homebrew (macOS; also installs `terminal-notifier` for Herdr banners):**
```bash
brew install dbaggott/tap/crook && crook setup
```

**With the curl installer (macOS or Linux, arm64 or amd64):**
```bash
curl -fsSL https://raw.githubusercontent.com/dbaggott/crook/main/install.sh | sh
crook setup
```

The curl installer verifies the release checksum and build provenance (when `gh` is signed in) and installs `crook` into `~/.local/bin` (or `$PREFIX/bin`). Set `CROOK_VERSION=<tag>` before `sh` to install a specific release, or use `GOBIN=<dir> go install github.com/dbaggott/crook/core/cmd/crook@latest` for a `dev` build.

`crook setup` checks that `crook` and `gh` are on your login shell's `PATH` (`zsh -lc 'echo $PATH'` or equivalent, which GUI apps like Herdr use), installs and docks the Herdr mod if Herdr is installed, asks whether to install agent hooks (`--hooks`/`--no-hooks`) and the phone server (`--phone`/`--no-phone`), remembers both answers, and prints `crook status`. Run `crook status` anytime to check your setup without changing anything.

> **Codex users:** Codex runs hooks in a shared background daemon by default, where crook cannot tell which terminal a session is in. Start sessions with `codex --no-daemon` and trust new hooks when Codex asks (see [Harnesses and hooks](docs/harnesses.md)).

### 2. Connect your phone (optional)

Reaching your machines from Android requires [Tailscale](https://tailscale.com) on each machine and on your phone in the same tailnet:

1. **Enable HTTPS certificates** on the [DNS page](https://login.tailscale.com/admin/dns) of your Tailscale admin console (this publishes your machines' tailnet names in public certificate logs).
2. **Start the server** on each machine by answering yes in `crook setup`, or running:
   ```bash
   crook setup --phone
   ```
   This registers your Tailscale login as the only allowed user and runs `crook serve` as a launchd or systemd service on `https://<machine-tailnet-name>:8738`. On Linux, also run once:
   ```bash
   sudo loginctl enable-linger $USER
   sudo tailscale set --operator=$USER
   ```
   If `gh` uses a desktop keyring on Linux that locks when logged out, run `gh auth login --insecure-storage`.
3. **Install the Android app** (Android 12+, signed into your tailnet): download `crook.apk` from the [latest release](https://github.com/dbaggott/crook/releases/latest) (or track releases with [Obtainium](https://obtainium.imranr.dev)). Open the app and add each machine's full Tailscale name (such as `mac.tail1234.ts.net`).

The app fetches live lists whenever opened, after a press, and on pull-to-refresh. Background push notifications use Google's Firebase Cloud Messaging and require your own Firebase project and app build; see [Android app and notifications](docs/android-app.md#notifications).

### 3. Peer your machines (optional)

To keep your phone quiet while you are actively using *any* of your Macs — whichever machine's agent sent a card — introduce each pair of machines once over Tailscale (even a laptop with no agents or no Firebase key, as long as `crook setup --phone` is enabled on it):

```bash
# On machine A:
crook peer invite

# On machine B, within 10 minutes:
crook peer add '<invite>'
```

Each server signs and shares its presence directly with its peers, and every card event carries the latest presence from each peer. Manage peers with `crook peer ls` and `crook peer remove <id>` (removes on that machine only; remove on both sides to unpair), or pass `--address <host>` to use an address other than the machine's tailnet name.

### 4. Upgrade

```bash
crook self-upgrade
```

Upgrades `crook` via Homebrew or the curl installer and re-runs `crook setup` so the Herdr mod and phone server match the new binary. Releases with the same major version work together; across a major release, update every machine and the Android app together ([Versions](docs/development.md#versions)).

## Documentation

| Guide | What it covers |
| :--- | :--- |
| [Using crook](docs/usage.md) | Cards, `crook ask`/`wait`/`withdraw`, decision history (`crook decisions`), card reactions, PR merges, and CLI commands. |
| [Harnesses and hooks](docs/harnesses.md) | Claude Code, Codex, OpenCode, and Antigravity CLI behavior, hook locations, outside-Herdr answering, and `CROOK_OFF`. |
| [The Herdr mod](docs/herdr-mod.md) | Card queue in Herdr, Jump/Snooze/Dismiss, `crook outside`, Dock badge, desktop banners on macOS & Linux, and layouts. |
| [The Android app and server](docs/android-app.md) | App installation, swipes & diagnostics, `crook serve` & Linux notes, peering details, and Firebase push notifications. |
| [Development and releasing](docs/development.md) | Repo layout, version compatibility, `dev-install.sh`, `android-dev.sh`, test suites, and releasing. |
| [Architecture](ARCHITECTURE.md) | Design principles, system flows, decision table, card identity & hiding, press model, and merge composition. |
| [The contract](protocol/contract.md) | Report JSON schema, lifecycle rules, and [closing-line grammar](protocol/closing-line.md) for custom workflows. |
