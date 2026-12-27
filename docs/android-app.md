# The Android app and server

`surfaces/android/` puts every machine running `crook serve` into one inbox queue on Android 12+ over Tailscale.

## Installing and managing machines

1. On a phone with Android 12+ signed into your tailnet, download `crook.apk` from the [latest release](https://github.com/dbaggott/crook/releases/latest) and allow browser installs when prompted.
2. Open the app, enter a machine's full Tailscale name (e.g. `mac.tail1234.ts.net`), and tap **Add**. Allow notifications when Android asks.

The **Settings** tab shows the app's version and, once one of your machines runs a newer crook, has **Update to X.Y.Z** at its top, which downloads that release from GitHub and installs it. Nothing is downloaded until you press it. Android asks you the first time to let Crook install apps, and may ask you to confirm an update. The app closes while an update installs; open it again if Android doesn't. An app that you built yourself can't be updated this way, since its signing key differs.

You can also install a newer `crook.apk` yourself, or have [Obtainium](https://obtainium.imranr.dev) follow `https://github.com/dbaggott/crook`. Every way keeps your configured machines. Update the app and each machine's `crook` together across major releases.

The **Machines** tab shows each machine's crook version and status (green when up, amber if it answers without cards or cannot reach Herdr, grey when unreachable), retry timers, and a help button diagnosing where a connection failed (from phone Tailscale to `crook serve`). Tap any machine to retry immediately.

The **Assistant** tab turns [the assistant](usage.md#the-assistant) on or off for all your machines, holds what it may answer and where it may merge, and shows what it did on each.

## Queue behavior

* **Machine bar and status:** A status line above the cards marks each machine with a checkmark (answered), spinner (connecting), `!` (up, partial read), or empty ring (unreachable). Empty-state text appears only once every machine has answered.
* **Category stripes:** Cards are colored by category — waiting on you (blocked, error, question, check), stopped without declaring next steps, at account usage limit, or done (ready to merge or finished).
* **Swipes and Undo:** Swipe right to snooze (default 20 minutes, configurable in Settings) and swipe left to dismiss (configurable per direction). Swipes offer **Undo** for a few seconds; swiping Dismiss on a card without a Dismiss button (such as a blocked card) snoozes it until the agent moves on or you wake it. Snoozed cards fold under **Snoozed** at the bottom of the queue and can be woken early or snoozed until morning or a custom time.
* **Offline and error recovery:** Unreachable machines keep their last-known cards (buttons disabled, timestamped, minus cards removed by push events). **Jump** opens the Herdr app and tells you which agent to open. Presses are never auto-retried; if a card leaves before your typed answers go through, a copyable notice stays beneath the list until dismissed.

## The server (`crook serve`)

`crook setup --phone` (or answering yes in `crook setup`) configures `crook serve` for Tailscale:

* Records your Tailscale login and tailnet name under `server` in `~/.config/crook/config.json`. (Re-run `crook setup --phone` if either changes.)
* Installs a persistent service running the `crook` on your login shell's `PATH`: launchd `app.dnbg.crook-server` on macOS, or systemd user service `crook-server` (`~/.config/systemd/user/`, or the `XDG_CONFIG_HOME` in `systemctl --user show-environment`) on Linux.
* Publishes `https://<tailnet-name>:8738` via `tailscale serve`, leaving other `tailscale serve` entries intact. The first request can take up to 30 seconds while Tailscale provisions the TLS certificate.
* Logs to `~/Library/Logs/crook-server.log` on macOS and `journalctl --user -u crook-server` on Linux. Set `"log": "debug"` in `~/.config/crook/config.json` and run `crook setup` to log every request and list computation.
* Remove the service and tailnet entry anytime with `crook setup --no-phone`.

For the server's authorization and press rules, see [`ARCHITECTURE.md`](../ARCHITECTURE.md), "The press model".

### Linux server notes

* Run `sudo loginctl enable-linger $USER` so the user service starts at boot and runs while logged out, and `sudo tailscale set --operator=$USER` so your user can run `tailscale serve`.
* If `gh` stores credentials in a desktop keyring that locks when logged out, switch with `gh auth login --insecure-storage`.
* Linux servers do not report local user idle/presence state, though their cards still carry presence reports received from paired Macs.

## Peering

`crook peer` connects pairs of machines once over Tailscale so presence is shared directly between them, and so that the [web app](web-app.md) opened from either shows the cards of both and can answer them (protocol details in [`protocol/peer-invite.md`](../protocol/peer-invite.md)):

```bash
crook peer invite [--address <address>]
crook peer add '<invite>' [--address <address>]
crook peer ls
crook peer remove <id>
```

Invites expire after 10 minutes. `--address` defaults to the tailnet host recorded by `crook setup --phone`. Removing a peer updates only that machine; run `crook peer remove` on the other machine too. A peer whose presence keeps your phone quiet appears on the **Machines** tab under the machine whose card carried it even if that peer is not added in the app.

## Notifications

Each agent has at most one active notification showing its place, ask, up to three action buttons (requiring device unlock), and an inline reply box when there is one question. Repeat asks after background work notify silently unless you acted on the prior card or a press failed. Opening the app clears the notifications of every card it then shows, once their machine answers, so the shade holds what is new since you last looked; one whose press is still running stays. Settling a card anywhere clears its notification too, and one you answered from the notification says so for half a minute. If something you pressed in the app does not go through after you left it, a notification says why.

* **Settings:** Configure per-category alert level (sound, silent, or off) and sound, per-machine alert/sound overrides, swipe actions, snooze duration, and theme (dark by default).
* **"Quiet while I'm at my computer":** Enabled by default; silences card alerts while a paired or listed Mac is unlocked with keyboard/mouse input within **Away after** (default 5 minutes; options 2, 5, 10, 15). Locking the screen or going idle replays the newest silenced alert once and resumes normal sound. Sleeping a Mac without locking or Android Doze can delay the away transition up to 30 minutes. A laptop running no agents still reports presence as long as `crook setup --phone` / `crook serve` runs on it.
* **Caveats:** Because little state is persisted, a server restart can resurface once a notification you swiped away without opening the app. A card settled elsewhere can keep its notification until the phone next wakes or you open the app, because Android holds back the message that clears it while the phone sleeps. If Google drops queued messages after long offline periods, a notification warns that cards may have been missed.

### Firebase setup (for push notifications)

Push notifications are end-to-end encrypted for your phone's key and sent through Google's Firebase Cloud Messaging. Without a Firebase key on a machine, its server still serves live cards to the open app and still shares presence with peers.

The prebuilt APK in GitHub Releases uses this repository's Firebase project, whose sending keys only the repository owner can issue. To get background push notifications from your own machines, build the app against your own Firebase project:

1. Create a project in the [Firebase console](https://console.firebase.google.com) (free plan) and add two Android apps: `app.dnbg.crook` and `app.dnbg.crook.debug`.
2. Download `google-services.json` over `surfaces/android/google-services.json` (not a secret).
3. In Google Cloud, create a service account with a custom role granting only `cloudmessaging.messages.create`.
4. On each machine running `crook serve`, create its own restricted key at `~/.config/crook/firebase-key.json` (under `$XDG_CONFIG_HOME` when set):
   ```bash
   gcloud auth login
   (umask 077 && gcloud iam service-accounts keys create ~/.config/crook/firebase-key.json --iam-account=<email>)
   gcloud auth revoke <Google account>
   crook setup
   ```
   `crook serve` refuses keys readable by other users; registered phones are stored in `~/.local/state/crook/phones.json`.
5. Build and install your APK (see [Development and releasing](development.md)). Uninstall any release APK first, as signing keys differ.
