# Changelog

<!-- releases below -->

## 1.2.0 — 2026-12-20

- The Android app's Settings tab chooses how long without input on a Mac counts as away, "Away after", 2, 5, 10 or 15 minutes, 5 to start with, and opening the app no longer ends the quiet. An app older than this release, paired with a server of this one, counts you away after 2 minutes.

## 1.1.0 — 2026-12-20

- The Herdr mod runs on Linux too, and posts its banners there as desktop notifications through the new `crook notify`; `crook setup` sets it up on either system.

- `crook self-upgrade` upgrades crook the way it was installed, through Homebrew or the curl installer, and then runs the new build's `crook setup`.

## 1.0.0

- crook's first release, one version for the `crook` command, the Herdr mod it carries and the Android app.
- Installs without Go or a checkout, on macOS and Linux, arm64 and amd64: `brew install dbaggott/tap/crook` on a Mac, which brings terminal-notifier, or the curl installer, `curl -fsSL https://raw.githubusercontent.com/dbaggott/crook/main/install.sh | sh`, on either. Then `crook setup` installs the mod, and, on a Mac, `crook setup --serve` the server.
- `crook version` prints the version, and the Android app's Settings tab shows its own.
- The Android app is `crook.apk` on each `v*` release, which installs over the earlier `crook-android-v<n>` releases.
