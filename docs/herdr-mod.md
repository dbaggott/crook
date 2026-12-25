# The Herdr mod

`surfaces/herdr-mod/` renders the inbox queue inside [Herdr](https://herdr.dev) on macOS and Linux.

## Queue and cards

* **One card per agent:** Shows **Jump**, **Snooze**, and **Dismiss** beside the agent's name, each ask with its buttons and answer box, **Exit agent** / **Close terminal** when offered, and **Send**. Cards have a category-colored stripe matching the Android app.
* **Jump and Snooze:** **Jump** focuses the agent's pane (or peeks at a subagent with no pane, where **Keep** gives it a tab). **Snooze** hides the card on this machine until its timer expires or the agent asks something new.
* **Agents in and outside Herdr:** Runs `crook ls --json` across this machine and any machine added to Herdr that has agents or open cards (each machine reports only its own agents). Also shows cards for agents running outside Herdr (without **Jump**), watched via `crook outside` so a machine with no changes isn't polled unnecessarily.
* **Stability and sorting:** Hovering over the pane keeps card positions stable as cards come and go ([`ARCHITECTURE.md`](../ARCHITECTURE.md#parts)). New cards go at the end, those of one machine that arrive together by agent.
* **Badge and empty state:** Shows the unread count on Herdr's Dock icon (`9+` past nine) and the mod's version at the bottom right of the pane. When empty, displays `Baa-ram-ewe, baa-ram-ewe` / `There are no messages for you` and notes any unreachable machines.

## Desktop banners

When a card arrives while Herdr is not the active app, the mod posts a desktop notification showing the agent, location, and first line. Clicking it focuses the agent in Herdr (or brings Herdr to front on macOS for agents outside Herdr), and the banner closes automatically when the card leaves the inbox.

No banner is posted for cards arriving while Herdr is focused, cards already open at startup, or repeated asks after an agent's own background work unless you acted on the previous card (answered, dismissed, or snoozed it). Dismissals also persist across unchanged repeats.

* **macOS:** Needs `terminal-notifier` (`brew install terminal-notifier`, installed automatically by `brew install dbaggott/tap/crook`). `crook setup` builds `~/Applications/Crook.app` (a copy of `terminal-notifier` with Herdr's icon) and sends a test banner so macOS asks you to allow notifications under **System Settings → Notifications → Crook**. Re-run `crook setup` after updating `terminal-notifier` or Herdr's icon.
* **Linux:** Uses `crook notify` over the desktop D-Bus notification service with Herdr's icon. Each banner keeps a lightweight `crook` process running until closed so clicks and mod-driven dismissals still work after Herdr restarts. `crook setup` detects Herdr on the login shell's `PATH` or `~/.local/share/herdr-app` (or asks interactively) and posts a test notification.

If the notifier is missing or notifications are blocked, the mod displays why above its cards.

## Layout and reloading

`crook setup` writes the embedded mod to `~/.local/share/crook/herdr-mod/` (under `$XDG_DATA_HOME` when set), links it into Herdr's mods folder, and adds a **Crook** tab/panel beside **Files** and **Changes** (remembered per workspace). The panel opens by itself the first time a new workspace is shown; workspaces that were already there stay as they are.

Because Herdr's built-in layouts are read-only, `crook setup` clones `main` to a personal `crook` layout (or `--layout <name>`), wires up the button and panel, and switches to it when a Herdr window is open. The first setup run needs a Herdr window open to clone `main`. The badge and banners run whenever the layout is active, even if the panel is closed.

When developing the mod via `crook setup --dev <checkout>`, Herdr does not watch behind the symlink:

```bash
# Reload edits in the currently linked checkout:
touch -h "${HERDR_APP_HOME:-$HOME/.config/herdr-app}/mods/crook"

# If the link switched folders (e.g. between worktrees or release/dev), switch layouts:
herdr-app do layout.switch --name main
herdr-app do layout.switch --name crook
```

(`crook setup` performs that switch automatically.)
