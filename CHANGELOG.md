# Changelog

<!-- releases below -->

## 1.0.0

- crook's first release, one version for the `crook` command, the Herdr mod it carries and the Android app.
- Installs without Go or a checkout, on macOS and Linux, arm64 and amd64: `brew install dbaggott/tap/crook` on a Mac, which brings terminal-notifier, or the curl installer, `curl -fsSL https://raw.githubusercontent.com/dbaggott/crook/main/install.sh | sh`, on either. Then `crook setup` installs the mod, and, on a Mac, `crook setup --serve` the server.
- `crook version` prints the version, and the Android app's Settings tab shows its own.
- The Android app is `crook.apk` on each `v*` release, which installs over the earlier `crook-android-v<n>` releases.
