# Development and releasing

## Repository layout

* `core/`: Go module `github.com/dbaggott/crook/core`, providing the `crook` CLI (`core/cmd/crook`), hooks writer (`core/writer/`), store, setup, server, peer client, and GitHub integration.
* `protocol/`: The agent contract ([`contract.md`](../protocol/contract.md)), closing-line grammar ([`closing-line.md`](../protocol/closing-line.md)), peer invite handshake ([`peer-invite.md`](../protocol/peer-invite.md)), and JSON Schemas + examples (`protocol/examples/`):
  * `report.schema.json`: Agent turn/prompt reports piped to `crook report`.
  * `item-list.schema.json`, `act-request.schema.json`, `act-result.schema.json`, `react-request.schema.json`: Card list, button presses, and reactions across CLI and `crook serve`.
  * `register-request.schema.json`, `register-result.schema.json`, `unregister-request.schema.json`, `event.schema.json`: Phone registration and sealed push events.
  * `machine-list.schema.json`, `web-register-request.schema.json`, `web-unregister-request.schema.json`: The web app's machines and browser registration.
  * `peer-introduce-request.schema.json`, `peer-introduce-result.schema.json`, `peer-confirm-request.schema.json`, `peer-presence-request.schema.json`, `peer-assistant-request.schema.json`, `peer-assistant-result.schema.json`: Peer handshake, and what peers share, signed: presence and the assistant's setting.
* `surfaces/`: [`herdr-mod/`](herdr-mod.md), [`web/`](web-app.md), [`android/`](android-app.md), and shared `card-layout/` golden files.

## Versions

crook uses one semver version (`X.Y.Z`) across the core binary, the Herdr mod and web app it embeds, and the Android app, all built from one tagged commit (`vX.Y.Z`).

* `crook version` prints the core version (`dev` for local builds).
* The Android app's **Settings** tab shows its version.
* The Herdr mod shows its stamped version at the bottom right of its pane (and warns if it differs from the `crook` binary beside it).

Parts interoperate while they agree on the protocol version, the report contract version, and the server's `/vN` API path. A change to any of those requires a **major** release (bumped first number); update every machine, the mod, and the Android app together across a major release. Releases sharing the same major version work together.

## Local development install

From a checkout with Go on `PATH`:

```bash
git clone https://github.com/dbaggott/crook
crook/scripts/dev-install.sh
```

This builds `crook` into `~/.local/bin` (or `$CROOK_BIN`) and runs `crook setup --dev <checkout>`, symlinking the checkout's `surfaces/herdr-mod` directly (without a version stamp) so edits show up on reload. By default it links from the repo's main checkout even when run from a worktree so removing a worktree won't break the mod; pass `--here` to install and link the current worktree instead. `--layout <name>` and `--phone` pass through to `crook setup`. Re-run after pulling.

## Trying a branch

On a machine whose own crook is in use, run a branch's build only through `scripts/try.sh` in its worktree. It builds the checkout and runs a command with that `crook`, and with cards and a Herdr of the checkout's own, so the cards and agents in use stay as they are. The trial starts empty and lasts from call to call.

```bash
scripts/try.sh claude                     # starts an agent in the trial's Herdr; prints its address
scripts/try.sh crook ls --json            # the trial's cards, from any terminal
scripts/try.sh crook act <item> dismiss   # a press on one of them
scripts/try.sh hc read t1                 # the agent's screen; hc send t1 <text> types to it
scripts/try.sh --outside claude           # an agent outside Herdr, as the trial's crook sees it
scripts/try.sh --outside hc read t1       # its screen; hc send works too
scripts/try.sh --stop                     # ends the trial's agents and removes its files
```

* **An agent never runs in your own terminal**, since it reports its status to the terminal it is in, and the Herdr in use would show it to the crook in use. `hc attach` passes that status on, so it works only from a terminal outside Herdr.
* **The rest is real.** Merge on a trial's card merges the pull request, and an agent has your login, your files and your crook config.
* **An agent's hooks are the installed ones**, which run the trial's `crook`. Without them ([harnesses.md](harnesses.md)) an agent gets a card only from its status in Herdr, and none outside it. Start Codex with `--no-daemon`, since its daemon's hooks run in the environment of whoever started it.
* **A login shell puts the installed `crook` first again.** It still reads and writes the trial's cards, but it is not the branch's, and it doesn't refuse what a trial does. When an agent is to run `crook` itself, have it check `command -v crook`.
* **Not covered:** `crook setup`, `self-upgrade`, `serve` and `peer`, which a trial refuses because they reach the crook in use or other machines, and so the web app, the phone app and the mod in Herdr's app. Those have their tests, and `scripts/dev-install.sh --here`, which replaces the crook in use.

## Tests and checks

```bash
go vet ./... && go test ./...
(cd surfaces/herdr-mod && node --test 'test/*.test.js' && herdr-app check .)
(cd surfaces/web && node --test)
(cd core/setup/opencode && node --test test/plugin.test.js)
surfaces/android/gradlew -p surfaces/android testDebugUnitTest lintDebug
scripts/android-dev.sh
```

* **Core tests** use fake `hc` and `gh` runners and validate example payloads and `ls` output against `protocol/` schemas; `crook setup` tests run in a temporary home against fake commands.
* **Herdr mod tests** validate item handling and rendering against the shared `protocol/examples/` and `surfaces/card-layout/` golden fixtures.
* **Web app tests** open the real page in a headless Chrome (`CHROME` names another one, and without any they are skipped, but in CI they fail), and hold it to the same golden layouts and to what the other surfaces' tests ask of a press, a card's place and what is typed. Safari, and notifications as macOS shows them, are not covered.
* **Android tests** run on the JVM without an emulator against the same examples. The Android build needs a JDK and the Android SDK (`ANDROID_HOME` or `sdk.dir` in `surfaces/android/local.properties`). [`mise.toml`](../mise.toml) pins both: run `mise install`, then `android sdk install platform-tools` once for `adb`.
* **`scripts/android-dev.sh [<serial>]`** builds the debug app (**Crook Dev**), installs it alongside a release build on a USB/wireless-debugging device, and launches it.

For the full CI check list (`shellcheck`, `actionlint`, `bats`, release scripts), see [`CONTRIBUTING.md`](../CONTRIBUTING.md).

## Releasing

A pull request that changes what users receive adds a changelog fragment under `changelog.d/` ([`changelog.d/README.md`](../changelog.d/README.md)). Releases publish the core binaries, Homebrew formula, and Android APK via [`.github/workflows/release.yml`](../.github/workflows/release.yml).
