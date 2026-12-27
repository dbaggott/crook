> **crook** — one place to make the decisions your coding agents need from you.

When an agent on any of your machines needs you, crook puts a card in one queue. Decide from your phone, a browser, or [Herdr](https://herdr.dev), and your answer goes back to the agent.

* **Any agent, any workspace:** Cards from Claude Code, Codex, OpenCode, and Antigravity CLI, in a terminal, an IDE, or Herdr. Outside Herdr, [some agents have limits](docs/harnesses.md).
* **Only what needs you:** One card for each agent that needs you, and one for each open decision. Nothing when an agent is waiting on its own work.
* **Away from it all:** Say what is fine without you, and [`crook away`](docs/usage.md#while-you-are-away-crook-away) answers that much until you are back.
* **Your terminal still works:** Type to an agent directly and its card clears.
* **Your machines only:** No crook account and no central server. The phone and web apps connect over your own Tailscale network.

## How it works

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/how-it-works-dark.png">
  <img alt="Agents on a laptop and a remote dev box, peered over Tailscale, report to crook through hooks. What needs attention goes into one queue across the machines, which you see in the Android app, the web app on an iPhone or desktop, or Herdr. Your decision goes back to the agent." src="docs/images/how-it-works-light.png">
</picture>

Hooks in your coding agents tell `crook` when one needs you. Each machine keeps its own records and serves only its own agents; Herdr, the web app, and the Android app each gather the cards of several machines into one queue.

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
| [The assistant](protocol/assistant.md) | Judging cards with your own program while you are away |
