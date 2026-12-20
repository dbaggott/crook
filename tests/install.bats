#!/usr/bin/env bats
#
# Tests for install.sh and scripts/dev-install.sh. Each test copies them into a
# throwaway repo whose main checkout is $R/main, and runs them with go stubbed:
# the crook it installs records each call in $D/crook, and exits with the
# number in $D/setup-exit, if any. The login shell is a stub that prints a line
# of noise before running its command with $LOGIN_PATH, as a chatty startup
# file would. What `crook setup` does is the core's own tests'.

SRC="${BATS_TEST_DIRNAME}/.."

bats_require_minimum_version 1.5.0

setup() {
  # Resolved, as git worktree list prints it (/var is a link on macOS).
  T=$(cd "$BATS_TEST_TMPDIR" && pwd -P)
  export D="$T/data" HOME="$T/home"; mkdir -p "$D" "$HOME"
  export CROOK_BIN="$T/bin"
  unset XDG_CONFIG_HOME XDG_STATE_HOME GOBIN

  STUB="$T/stub"; mkdir -p "$STUB"
  cat > "$STUB/go" <<'SH'
#!/usr/bin/env bash
echo "$PWD $*" >> "$D/go"
cat > "$GOBIN/crook" <<'CROOK'
#!/usr/bin/env bash
echo "$*" >> "$D/crook"
exit "$(cat "$D/setup-exit" 2>/dev/null || echo 0)"
CROOK
chmod +x "$GOBIN/crook"
SH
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
  PLIST="$HOME/Library/LaunchAgents/app.dnbg.crook-server.plist"
  CONFIG="$HOME/.config/crook/config.json"
  chmod +x "$STUB"/*
  # Only the tools the scripts use.
  for tool in jq git; do ln -s "$(command -v "$tool")" "$STUB/$tool"; done
  export SHELL="$STUB/login-shell" PATH="$STUB:/usr/bin:/bin"
  export LOGIN_PATH="$CROOK_BIN:$STUB:/usr/bin:/bin"

  R="$T/repo"
  make_repo "$R/main"
}

# <dir>: a git repo holding the installer and dev-install.sh.
make_repo() {
  mkdir -p "$1/scripts"
  cp "$SRC/install.sh" "$1/"
  cp "$SRC/scripts/dev-install.sh" "$1/scripts/"
  touch "$1/go.mod"
  git -C "$1" init -q -b main
  git -C "$1" add -A
  git -C "$1" -c user.name=t -c user.email=t@t commit -q -m init
}

@test "a bad flag is a usage error" {
  run "$R/main/install.sh" --bogus
  [ "$status" -eq 2 ]
  [[ "$output" == *"usage: install.sh"* ]]
  run "$R/main/scripts/dev-install.sh" --bogus
  [ "$status" -eq 2 ]
  [[ "$output" == *"usage: dev-install.sh"* ]]
}

@test "from a worktree it installs the main checkout's core and links its mod" {
  git -C "$R/main" worktree add -q "$R/wt" -b wt
  run "$R/wt/scripts/dev-install.sh"
  [ "$status" -eq 0 ]
  grep -q "^$R/main install ./core/cmd/crook$" "$D/go"
  [ "$(cat "$D/crook")" = "setup --dev $R/main" ]
}

@test "--here installs the worktree's, and --layout reaches setup" {
  git -C "$R/main" worktree add -q "$R/wt" -b wt
  run "$R/wt/scripts/dev-install.sh" --here --layout mine
  [ "$status" -eq 0 ]
  grep -q "^$R/wt install" "$D/go"
  [ "$(cat "$D/crook")" = "setup --dev $R/wt --layout mine" ]
}

@test "worktrees of a bare repo need --here" {
  git clone -q --bare "$R/main" "$R/bare.git"
  git -C "$R/bare.git" worktree add -q "$R/bwt" main
  run "$R/bwt/scripts/dev-install.sh"
  [ "$status" -eq 3 ]
  [[ "$output" == *"run with --here"* ]]
  run "$R/bwt/install.sh" --serve
  [ "$status" -eq 1 ]
  [ ! -e "$PLIST" ]
  run "$R/bwt/scripts/dev-install.sh" --here
  [ "$status" -eq 0 ]
  [ "$(cat "$D/crook")" = "setup --dev $R/bwt" ]
}

@test "a step setup leaves is the exit code of both scripts" {
  echo 1 > "$D/setup-exit"
  run "$R/main/scripts/dev-install.sh"
  [ "$status" -eq 1 ]
  run "$R/main/install.sh"
  [ "$status" -eq 1 ]
}

@test "install.sh installs through dev-install.sh, passing --here and --layout" {
  git -C "$R/main" worktree add -q "$R/wt" -b wt
  run "$R/wt/install.sh" --here --layout mine
  [ "$status" -eq 0 ]
  [ "$(cat "$D/crook")" = "setup --dev $R/wt --layout mine" ]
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

@test "a later run restarts an installed server with SIGTERM, with or without --serve" {
  "$R/main/install.sh" --serve
  for flag in "" --serve; do
    : > "$D/launchctl"
    # shellcheck disable=SC2086 # no flag is no argument
    run "$R/main/install.sh" $flag
    [ "$status" -eq 0 ]
    # bootout is launchd's SIGTERM, then SIGKILL after ExitTimeOut; kickstart
    # -k would kill.
    [ "$(sed -n 1p "$D/launchctl")" = "bootout gui/$(id -u)/app.dnbg.crook-server" ]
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
