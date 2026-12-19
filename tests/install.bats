#!/usr/bin/env bats
#
# Tests for install.sh. Each test copies the installer, with
# the real dock.sh and notifier.sh, into a throwaway repo whose main checkout is
# $R/main, and runs it with go, herdr-app, hc and gh stubbed. The login shell
# is a stub that prints a line of noise before running its command with
# $LOGIN_PATH, as a chatty startup file would. herdr-app records each call in
# $D/herdr and, for layout.clone, writes a layout shaped like Herdr's main one.

SRC="${BATS_TEST_DIRNAME}/.."

bats_require_minimum_version 1.5.0

setup() {
  # Resolved, as git worktree list prints it (/var is a link on macOS).
  T=$(cd "$BATS_TEST_TMPDIR" && pwd -P)
  export D="$T/data" HOME="$T/home"; mkdir -p "$D" "$HOME/Applications/Crook.app"
  export HERDR_APP_HOME="$T/herdr-app" CROOK_HERDR_APP="$T/Herdr.app"
  export CROOK_BIN="$T/bin"
  mkdir -p "$CROOK_HERDR_APP"
  unset XDG_CONFIG_HOME XDG_STATE_HOME GOBIN

  STUB="$T/stub"; mkdir -p "$STUB"
  cat > "$STUB/go" <<'SH'
#!/usr/bin/env bash
echo "$PWD $*" >> "$D/go"
: > "$GOBIN/crook"
SH
  cat > "$STUB/herdr-app" <<'SH'
#!/usr/bin/env bash
echo "$*" >> "$D/herdr"
case "$2" in
  layout.clone)
    as=$(jq -r .as <<<"$3"); mkdir -p "$HERDR_APP_HOME/layouts"
    jq -n '{id: "root", type: "row", children: [
             {id: "tabs", type: "block", content: {mod: "tabs"}},
             {id: "panel", type: "column", children: [{id: "panel-body", type: "stack", children: []}]}]}' \
      > "$HERDR_APP_HOME/layouts/$as.json" ;;
esac
SH
  printf '#!/usr/bin/env bash\n' > "$STUB/hc"
  printf '#!/usr/bin/env bash\n' > "$STUB/gh"
  cat > "$STUB/login-shell" <<'SH'
#!/usr/bin/env bash
echo "welcome from a startup file"
PATH=$LOGIN_PATH exec bash -c "$2"
SH
  # launchctl holds whether the server is loaded in $D/loaded; curl is what a
  # running server refuses a bare request with. tailscale serves $D/status.json
  # and $D/serve.json, and records the calls that change something.
  cat > "$STUB/launchctl" <<'SH'
#!/usr/bin/env bash
echo "$*" >> "$D/launchctl"
case "$1" in
  bootstrap) [ ! -e "$D/no-bootstrap" ] && : > "$D/loaded" ;;
  bootout) [ -e "$D/loaded" ] && rm "$D/loaded" ;;
  print) [ -e "$D/loaded" ] ;;
esac
SH
  cat > "$STUB/curl" <<'SH'
#!/usr/bin/env bash
[ ! -e "$D/loaded" ] || echo '{"version":1,"result":"error","message":"refused"}'
SH
  cat > "$STUB/tailscale" <<'SH'
#!/usr/bin/env bash
case "$*" in
  "status --json") cat "$D/status.json" ;;
  "serve status --json") cat "$D/serve.json" ;;
  *) echo "$*" >> "$D/tailscale" ;;
esac
SH
  cat > "$D/status.json" <<'JSON'
{"Self": {"UserID": 12, "DNSName": "mac.example.ts.net."}, "CertDomains": ["mac.example.ts.net"],
 "User": {"12": {"LoginName": "me@example.com"}}}
JSON
  echo '{}' > "$D/serve.json"
  export CROOK_TAILSCALE_APP="$T/no-tailscale"
  PLIST="$HOME/Library/LaunchAgents/dev.dnbg.crook-server.plist"
  CONFIG="$HOME/.config/crook/config.json"
  chmod +x "$STUB"/*
  # Only the tools the scripts use, so a terminal-notifier installed on this
  # machine is not found and run.
  for tool in jq git; do ln -s "$(command -v "$tool")" "$STUB/$tool"; done
  export SHELL="$STUB/login-shell" PATH="$STUB:/usr/bin:/bin"
  export LOGIN_PATH="$CROOK_BIN:$STUB:/usr/bin:/bin"

  R="$T/repo"
  make_repo "$R/main"
}

# <dir>: a git repo holding the installer and the mod's scripts.
make_repo() {
  mkdir -p "$1/core" "$1/surfaces/herdr-mod"
  cp "$SRC/install.sh" "$1/"
  cp "$SRC/surfaces/herdr-mod/dock.sh" "$SRC/surfaces/herdr-mod/notifier.sh" "$1/surfaces/herdr-mod/"
  touch "$1/core/go.mod"
  git -C "$1" init -q -b main
  git -C "$1" add -A
  git -C "$1" -c user.name=t -c user.email=t@t commit -q -m init
}

link() { readlink "$HERDR_APP_HOME/mods/crook"; }

@test "a bad flag is a usage error" {
  run "$R/main/install.sh" --bogus
  [ "$status" -eq 2 ]
  [[ "$output" == *"usage: install.sh"* ]]
}

@test "without Herdr it installs the core alone" {
  rmdir "$CROOK_HERDR_APP"
  run "$R/main/install.sh"
  [ "$status" -eq 0 ]
  [ -f "$CROOK_BIN/crook" ]
  [[ "$output" == *"Herdr is not installed here"* ]]
  [ ! -e "$HERDR_APP_HOME/mods/crook" ]
}

@test "startup-file output does not hide what is on the login PATH" {
  rmdir "$CROOK_HERDR_APP"
  run "$R/main/install.sh"
  [[ "$output" != *"TODO"* ]]
}

@test "a core folder off the login PATH is a TODO" {
  rmdir "$CROOK_HERDR_APP"
  LOGIN_PATH="$STUB:/usr/bin:/bin" run "$R/main/install.sh"
  [ "$status" -eq 1 ]
  [[ "$output" == *"TODO: $CROOK_BIN is not on your login shell's PATH"* ]]
}

@test "from a worktree it links and docks the main checkout's mod" {
  git -C "$R/main" worktree add -q "$R/wt" -b wt
  run "$R/wt/install.sh"
  [ "$status" -eq 0 ]
  [ "$(link)" = "$R/main/surfaces/herdr-mod" ]
  grep -q "^$R/main/core install" "$D/go"
  jq -e '[.. | objects | select(.content.mod? == "crook")] | length == 2' "$HERDR_APP_HOME/layouts/crook.json"
  # A first link has no stale mod to clear, so only dock.sh's switch runs.
  [ "$(grep -c layout.switch "$D/herdr")" -eq 1 ]
}

@test "docking points a docked panel and button at the mod, once" {
  run "$R/main/install.sh"
  [ "$status" -eq 0 ]
  file="$HERDR_APP_HOME/layouts/crook.json"
  jq '(.. | objects | select(.id? == "inbox" or .id? == "inbox-button") | .content.mod) = "old"' "$file" > "$T/layout" && mv "$T/layout" "$file"
  run "$R/main/install.sh"
  [ "$status" -eq 0 ]
  [[ "$output" == *"docked the crook mod in the layout crook"* ]]
  jq -e '[.. | objects | select(.content.mod? == "crook")] | length == 2' "$file"
  jq -e '[.. | objects | select(.id? == "inbox-button")] | length == 1' "$file"
  run "$R/main/install.sh"
  [[ "$output" == *"the layout crook already shows the crook mod"* ]]
}

@test "--here links the worktree's mod" {
  git -C "$R/main" worktree add -q "$R/wt" -b wt
  run "$R/wt/install.sh" --here
  [ "$status" -eq 0 ]
  [ "$(link)" = "$R/wt/surfaces/herdr-mod" ]
}

@test "a moved link switches away from the layout before docking" {
  mkdir -p "$HERDR_APP_HOME/mods"
  ln -s "$T/gone" "$HERDR_APP_HOME/mods/crook"
  run "$R/main/install.sh"
  [ "$status" -eq 0 ]
  [ "$(link)" = "$R/main/surfaces/herdr-mod" ]
  grep -q 'layout.switch {"name":"main"}' "$D/herdr"
}

@test "a folder at the link path is left alone" {
  mkdir -p "$HERDR_APP_HOME/mods/crook"
  run "$R/main/install.sh"
  [ "$status" -eq 1 ]
  [[ "$output" == *"is not a symlink"* ]]
  [ ! -L "$HERDR_APP_HOME/mods/crook" ]
}

@test "worktrees of a bare repo need --here" {
  git clone -q --bare "$R/main" "$R/bare.git"
  git -C "$R/bare.git" worktree add -q "$R/bwt" main
  run "$R/bwt/install.sh"
  [ "$status" -eq 1 ]
  [[ "$output" == *"run with --here"* ]]
  run "$R/bwt/install.sh" --here
  [ "$status" -eq 0 ]
  [ "$(link)" = "$R/bwt/surfaces/herdr-mod" ]
}

@test "a missing notifier is a TODO naming terminal-notifier" {
  rm -r "$HOME/Applications/Crook.app"
  run "$R/main/install.sh"
  [ "$status" -eq 1 ]
  [[ "$output" == *"brew install terminal-notifier"* ]]
}

@test "without --serve no server is set up" {
  run "$R/main/install.sh"
  [ "$status" -eq 0 ]
  [ ! -e "$PLIST" ]
  [ ! -e "$CONFIG" ]
  [ ! -e "$D/launchctl" ]
  [ ! -e "$D/tailscale" ]
}

@test "--serve records the login, starts the server and publishes it" {
  mkdir -p "$(dirname "$CONFIG")"
  echo '{"other": "/p", "server": {"login": "old"}}' > "$CONFIG"
  LOGIN_PATH="$LOGIN_PATH:/a&b" run "$R/main/install.sh" --serve
  [ "$status" -eq 0 ]
  jq -e '. == {other: "/p", server: {login: "me@example.com", host: "mac.example.ts.net"}}' "$CONFIG"
  grep -q "<string>$CROOK_BIN/crook</string><string>serve</string>" "$PLIST"
  grep -q "<key>PATH</key><string>$LOGIN_PATH:/a&amp;b</string>" "$PLIST"
  grep -q "<key>ExitTimeOut</key><integer>300</integer>" "$PLIST"
  grep -q "^bootstrap gui/$(id -u) $PLIST$" "$D/launchctl"
  [ "$(cat "$D/tailscale")" = "serve --bg --https=8738 http://127.0.0.1:8737" ]
  [[ "$output" == *"published at https://mac.example.ts.net:8738"* ]]
}

@test "--serve replaces a config file that is not a JSON object" {
  mkdir -p "$(dirname "$CONFIG")"
  echo 'oops' > "$CONFIG"
  run "$R/main/install.sh" --serve
  [ "$status" -eq 0 ]
  jq -e '.server.login == "me@example.com"' "$CONFIG"
}

@test "--serve sets the server up without Herdr's app" {
  rmdir "$CROOK_HERDR_APP"
  run "$R/main/install.sh" --serve
  [ "$status" -eq 0 ]
  [ -f "$PLIST" ]
  [ -s "$D/tailscale" ]
}

@test "a later run restarts an installed server with SIGTERM, with or without --serve" {
  "$R/main/install.sh" --serve
  for flag in "" --serve; do
    : > "$D/launchctl"
    # shellcheck disable=SC2086 # no flag is no argument
    run "$R/main/install.sh" $flag
    [ "$status" -eq 0 ]
    # bootout is launchd's SIGTERM, then SIGKILL after ExitTimeOut; kickstart
    # -k would kill.
    [ "$(sed -n 1p "$D/launchctl")" = "bootout gui/$(id -u)/dev.dnbg.crook-server" ]
    [ "$(tail -1 "$D/launchctl")" = "bootstrap gui/$(id -u) $PLIST" ]
    run ! grep -q kickstart "$D/launchctl"
    grep -q "<key>ExitTimeOut</key>" "$PLIST"
  done
}

@test "--serve keeps the other tailscale serve entries" {
  echo '{"TCP": {"443": {"HTTPS": true}}, "Web": {"mac.example.ts.net:443": {"Handlers": {"/": {"Proxy": "http://127.0.0.1:3000"}}}}}' > "$D/serve.json"
  run "$R/main/install.sh" --serve
  [ "$status" -eq 0 ]
  [ "$(cat "$D/tailscale")" = "serve --bg --https=8738 http://127.0.0.1:8737" ]
}

@test "--serve leaves its own entry as it is" {
  echo '{"TCP": {"8738": {"HTTPS": true}}, "Web": {"mac.example.ts.net:8738": {"Handlers": {"/": {"Proxy": "http://127.0.0.1:8737"}}}}}' > "$D/serve.json"
  run "$R/main/install.sh" --serve
  [ "$status" -eq 0 ]
  [ ! -e "$D/tailscale" ]
}

@test "--serve publishes again after the machine is renamed" {
  echo '{"TCP": {"8738": {"HTTPS": true}}, "Web": {"old.example.ts.net:8738": {"Handlers": {"/": {"Proxy": "http://127.0.0.1:8737"}}}}}' > "$D/serve.json"
  run "$R/main/install.sh" --serve
  [ "$status" -eq 0 ]
  [ -s "$D/tailscale" ]
}

@test "another entry on the server's port is a TODO, and is kept" {
  for held in '{"TCP": {"8738": {"TCPForward": "127.0.0.1:5432"}}}' \
    '{"TCP": {"8738": {"HTTPS": true}}, "Web": {"mac.example.ts.net:8738": {"Handlers": {"/": {"Proxy": "http://127.0.0.1:3000"}}}}}' \
    '{"Foreground": {"s1": {"TCP": {"8738": {"HTTPS": true}}}}}'; do
    echo "$held" > "$D/serve.json"
    run "$R/main/install.sh" --serve
    [ "$status" -eq 1 ]
    [[ "$output" == *"TODO: another tailscale serve entry has port 8738"* ]]
    [ ! -e "$D/tailscale" ]
  done
}

@test "certificates not enabled is a TODO, and nothing is published" {
  jq '.CertDomains = null' "$D/status.json" > "$D/s" && mv "$D/s" "$D/status.json"
  run "$R/main/install.sh" --serve
  [ "$status" -eq 1 ]
  [[ "$output" == *"TODO: HTTPS certificates are not enabled"* ]]
  [ ! -e "$D/tailscale" ]
}

@test "no Tailscale, or no login in it, is a TODO, and no server is set up" {
  jq '.Self.Tags = ["tag:server"]' "$D/status.json" > "$D/s" && mv "$D/s" "$D/status.json"
  run "$R/main/install.sh" --serve
  [ "$status" -eq 1 ]
  [[ "$output" == *"TODO: Tailscale gave no login"* ]]
  rm "$STUB/tailscale"
  run "$R/main/install.sh" --serve
  [ "$status" -eq 1 ]
  [[ "$output" == *"TODO: the server needs Tailscale"* ]]
  [ ! -e "$PLIST" ]
}

@test "Tailscale's app stands in for a tailscale off the PATH" {
  mv "$STUB/tailscale" "$CROOK_TAILSCALE_APP"
  run "$R/main/install.sh" --serve
  [ "$status" -eq 0 ]
  [ -s "$D/tailscale" ]
}

@test "a server that does not start is a TODO, and is not published" {
  touch "$D/no-bootstrap"
  run "$R/main/install.sh" --serve
  [ "$status" -eq 1 ]
  [[ "$output" == *"TODO: the server did not start"* ]]
  [ ! -e "$D/tailscale" ]
}
