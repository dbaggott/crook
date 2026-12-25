> **crook** — an operator inbox for coding agents.

One queue of cards, across your machines, for whenever a coding agent needs you. Answer from [Herdr](https://herdr.dev), your phone, a browser, or the agent's own terminal.

* **Nothing to change:** Use Claude Code, Codex, OpenCode, or Antigravity CLI as you already do, in a terminal, an IDE, or Herdr.
* **Only what needs you:** One card for each agent that needs you, and nothing when an agent is waiting on its own work.
* **Your terminal still works:** Type to an agent directly and its card clears.
* **Your machines only:** No crook account and no central server.

## How it works

```mermaid
flowchart LR
    subgraph M["Each of your machines"]
        Agents["Coding agents"] -- hooks --> Core["crook"]
    end
    Core --> CLI["Terminal"]
    Core --> H["Herdr"]
    Core -- "Tailscale (optional)" --> P["Phone or browser"]
```

Hooks in your coding agents tell `crook` when one needs you, and `crook` makes the card. When you answer on a card, `crook` tells the agent. Each machine keeps its own records and serves only its own agents; Herdr, the web app, and the Android app each gather the cards of several machines into one queue.

[Architecture](ARCHITECTURE.md) has the full design.

## Install

On each machine that runs agents, with Homebrew on macOS:

```bash
brew install dbaggott/tap/crook && crook setup
```

or without it, on macOS or Linux:

```bash
curl -fsSL https://raw.githubusercontent.com/dbaggott/crook/main/install.sh | sh
crook setup
```

`crook setup` asks what you want and prints a `TODO` for anything that is missing. Run it again after fixing one. Cards about pull requests need [`gh`](https://cli.github.com), signed in.

**Phone or browser:** With [Tailscale](https://tailscale.com) on the machine and the device, say yes when setup asks (or run `crook setup --phone` later), then open the address it prints, or install [the Android app](docs/android-app.md). On an iPhone, [add it to the Home Screen](docs/web-app.md) (experimental). The Android app gets notifications only if you [build it with your own Firebase project](docs/android-app.md#firebase-setup-for-push-notifications).

**Several machines:** Once each has phone access, run `crook peer invite` on one to pair it with another. The web app then shows the cards of both, and your phone stays quiet while you are at either Mac.

**Upgrade:** `crook self-upgrade`

## Documentation

| Guide | What it covers |
| :--- | :--- |
| [Using crook](docs/usage.md) | Cards, decisions, merges, and commands |
| [Harnesses and hooks](docs/harnesses.md) | What each coding agent supports, and turning crook off |
| [The Herdr mod](docs/herdr-mod.md) | The queue and banners in Herdr |
| [The web app](docs/web-app.md) | iPhone and browser |
| [The Android app and server](docs/android-app.md) | The app, `crook serve`, pairing, and push notifications |
| [Development and releasing](docs/development.md) | Building, testing, and versions |
| [Architecture](ARCHITECTURE.md) | The design and its principles |
| [The contract](protocol/contract.md) | Making cards from your own workflow |
