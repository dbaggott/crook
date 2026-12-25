> **crook** — an operator inbox for coding agents.

One queue of cards across your machines whenever your coding agents need you — whether you run them in a plain terminal, an IDE, or [Herdr](https://herdr.dev) — answerable from Herdr, your phone, a browser, or the terminal itself.

## Why crook?

* **It just works out of the box:** Run `crook setup` once and use your agents as you already do. You don't need to train your agents, change your prompts, or adopt a new workflow.
* **Works wherever you run agents:** Supports Claude Code, Codex, OpenCode, and Antigravity CLI across ordinary terminals, IDEs/editor extensions, and [Herdr](https://herdr.dev). None of Herdr, the web app and the Android app is required; each adds extra controls when you use it.
* **No lost questions, nothing extra:** One card for each agent that needs you, and nothing when an agent finishes cleanly or is waiting on its own work.
* **Your terminal stays primary:** Talking to an agent directly in its terminal always works — ignore crook anytime and its cards clear as you type.
* **Safe actions, honest status:** Merge cards never execute agent-written commands, and surfaces always show which machines answered so missing cards are never hidden.
* **Local-first across your machines:** No central server or cloud account. Each machine serves its own agents, keeps a local decision history, and peers directly with your other Macs so your phone stays quiet while you're at any of them.

## How it works

1. **Set up once:** Run `crook setup` on each machine. It connects to your coding agents automatically — no workflow changes or agent training needed.
2. **See what needs you in one queue:** Whenever an agent needs input, blocks on a prompt, or finishes with next steps, a card appears in [Herdr](https://herdr.dev), on your phone or in a browser over Tailscale, or in the CLI.
3. **Answer from anywhere:** Reply, pick prompt choices, or merge pull requests from the card — or just keep typing in the agent's terminal as usual.

```mermaid
flowchart TB
    Agents["Agents anywhere<br/>(terminals, IDEs, Herdr)"]

    subgraph Core["1+ machines — crook core & local records (no central server)"]
        direction LR
        CA["Machine A"] ~~~ CB["Machine B"]
    end

    subgraph Serve["crook serve (over Tailscale)"]
        direction LR
        SA["Machine A"] <-- "crook peer<br/>(presence & web peers)" --> SB["Machine B"]
    end

    Agents -- "hooks / report / ask" --> Core
    Core -. "optional" .-> Serve

    CLI["Terminal / CLI<br/>(crook ls / act)"]
    H["Herdr desktop app<br/>(mod via Herdr exec)"]
    W["Web app<br/>(iPhone, Android,<br/>desktop browser)"]
    AN["Android native app"]
    BP["Browser push<br/>(optional; Apple, Google, etc.)"]
    FCM["Firebase / FCM<br/>(optional)"]

    Core --> CLI
    Core --> H
    Serve -- "Tailscale HTTPS" --> W
    Serve -- "Tailscale HTTPS" --> AN
    Serve -. "encrypted" .-> BP -.-> W
    Serve -. "encrypted" .-> FCM -.-> AN
```

Each machine serves only its own agents, and the Herdr mod talks to `crook` directly over Herdr's exec without `crook serve`. See [Architecture](ARCHITECTURE.md) for flows, authentication, and design details.

## Install

Every part works on its own: install **the core** (`crook`) on any machine running agents, and optionally use **the Herdr mod** or **the web app** for iPhones and browsers (both carried inside the core), or **the Android app** (the last two with `crook serve` on each machine they reach).

The core uses `gh` (signed in) on your login shell's `PATH` for pull request facts and merges, and Herdr's `hc` if you run agents in Herdr.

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

### 2. Connect your phone or browser (optional)

Reaching your machines from a phone or browser requires [Tailscale](https://tailscale.com) on each machine and on that device in the same tailnet:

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
3. **On an iPhone or in a browser**, open `https://<machine-tailnet-name>:8738`. On an iPhone, add it to the Home Screen from Safari's Share menu. It needs no app store or account, and is experimental on iPhone; see [The web app](docs/web-app.md).
4. **On Android, install the app** (Android 12+, signed into your tailnet): download `crook.apk` from the [latest release](https://github.com/dbaggott/crook/releases/latest) (or track releases with [Obtainium](https://obtainium.imranr.dev)). Open the app and add each machine's full Tailscale name (such as `mac.tail1234.ts.net`).

The Android app fetches live lists whenever opened, after a press, and on pull-to-refresh. Its background push notifications use Google's Firebase Cloud Messaging and require your own Firebase project and app build; see [Android app and notifications](docs/android-app.md#notifications).

### 3. Peer your machines (optional)

The web app shows the cards of the machine it is from and of that machine's peers. To keep your phone quiet while you are actively using *any* of your Macs — whichever machine's agent sent a card — introduce each pair of machines once over Tailscale (even a laptop with no agents or no Firebase key, as long as `crook setup --phone` is enabled on it):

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

Upgrades `crook` via Homebrew or the curl installer and re-runs `crook setup` so the Herdr mod, web app and phone server match the new binary. Releases with the same major version work together; across a major release, update every machine and the Android app together ([Versions](docs/development.md#versions)).

## Documentation

| Guide | What it covers |
| :--- | :--- |
| [Using crook](docs/usage.md) | Cards, `crook ask`/`wait`/`withdraw`, decision history (`crook decisions`), card reactions, PR merges, and CLI commands. |
| [Harnesses and hooks](docs/harnesses.md) | Claude Code, Codex, OpenCode, and Antigravity CLI behavior, hook locations, outside-Herdr answering, and `CROOK_OFF`. |
| [The Herdr mod](docs/herdr-mod.md) | Card queue in Herdr, Jump/Snooze/Dismiss, `crook outside`, Dock badge, desktop banners on macOS & Linux, and layouts. |
| [The web app](docs/web-app.md) | iPhone and browser setup, notifications, several machines, and how it differs from the Android app. |
| [The Android app and server](docs/android-app.md) | App installation, swipes & diagnostics, `crook serve` & Linux notes, peering details, and Firebase push notifications. |
| [Development and releasing](docs/development.md) | Repo layout, version compatibility, `dev-install.sh`, `android-dev.sh`, test suites, and releasing. |
| [Architecture](ARCHITECTURE.md) | Design principles, system flows, decision table, card identity & hiding, press model, and merge composition. |
| [The contract](protocol/contract.md) | Report JSON schema, lifecycle rules, and [closing-line grammar](protocol/closing-line.md) for custom workflows. |
