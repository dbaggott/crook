#!/usr/bin/env bats
#
# Tests for scripts/try.sh, with go and hc stubbed: the crook that go builds
# prints its arguments and its state folder, and hc records its arguments and
# environment in $D/hc.

bats_require_minimum_version 1.5.0

setup() {
  T=$(cd "$BATS_TEST_TMPDIR" && pwd -P)
  export D="$T/data" HOME="$T/home"; mkdir -p "$D" "$HOME"
  STUB="$T/stub"; mkdir -p "$STUB"
  cat > "$STUB/go" <<'SH'
#!/usr/bin/env bash
[ ! -e "$D/go-fails" ] || exit 1
mkdir -p "$(dirname "$3")"
printf '#!/bin/sh\necho "built $* in $XDG_STATE_HOME"\n' > "$3"
chmod +x "$3"
SH
  cat > "$STUB/hc" <<'SH'
#!/usr/bin/env bash
{ echo "$*"; env | grep -E '^(HC_|XDG_STATE_HOME)'; } >> "$D/hc"
SH
  # The crook in use.
  printf '#!/bin/sh\necho installed\n' > "$STUB/crook"
  chmod +x "$STUB"/*
  export PATH="$STUB:/usr/bin:/bin"
  export HC_TERMINAL_ID=t1 HC_SESSION=mine XDG_STATE_HOME="$T/live"
  mkdir -p "$T/repo/scripts"
  cp "$BATS_TEST_DIRNAME/../scripts/try.sh" "$T/repo/scripts/"
  TRY="$T/repo/scripts/try.sh"
}

@test "no command, or an unknown flag, is a usage error" {
  run "$TRY"; [ "$status" -eq 2 ]
  run "$TRY" --outside; [ "$status" -eq 2 ]
  run "$TRY" --outside crook ls; [ "$status" -eq 2 ]
  run "$TRY" --outside --stop; [ "$status" -eq 2 ]
  run "$TRY" --bogus; [ "$status" -eq 2 ]
  run "$TRY" --stop now; [ "$status" -eq 2 ]
}

@test "crook is the build, with state of the trial's own" {
  run "$TRY" crook ls --json
  [ "$status" -eq 0 ]
  [[ "$output" == "built ls --json in $HOME/.cache/crook-try/"* ]]
}

@test "hc gets the trial's state folder and nothing of the terminal it is run from" {
  "$TRY" hc ls
  [ "$(sed -n 1p "$D/hc")" = ls ]
  grep -q "^XDG_STATE_HOME=$HOME/.cache/crook-try/" "$D/hc"
  run ! grep -q '^HC_' "$D/hc"
}

@test "any other command starts in the trial's Herdr, with the trial's PATH and state folder" {
  "$TRY" claude "a task"
  trial=$(echo "$HOME"/.cache/crook-try/*)
  grep -q "^run --bg env PATH=$trial/bin:.* XDG_STATE_HOME=$trial claude a task$" "$D/hc"
  grep -qx "XDG_STATE_HOME=$trial" "$D/hc"
}

@test "--outside starts it in a second Herdr, with the trial's state folder and no terminal" {
  "$TRY" --outside claude
  trial=$(echo "$HOME"/.cache/crook-try/*)
  grep -q "^run --bg env -u HC_TERMINAL_ID .* XDG_STATE_HOME=$trial claude$" "$D/hc"
  grep -qx "XDG_STATE_HOME=$trial/outside" "$D/hc"
  "$TRY" --outside hc read t1
  [ "$(tail -2 "$D/hc")" = "read t1"$'\n'"XDG_STATE_HOME=$trial/outside" ]
}

@test "in a Herdr terminal, what would show an agent's terminal there is refused" {
  for c in "" attach run; do
    run "$TRY" hc $c
    [ "$status" -eq 2 ]
  done
  run "$TRY" hc --json attach t1
  [ "$status" -eq 2 ]
  [ ! -e "$D/hc" ]
  unset HC_TERMINAL_ID
  "$TRY" hc attach t1
  [ "$(sed -n 1p "$D/hc")" = "attach t1" ]
}

@test "without hc a command runs here" {
  rm "$STUB/hc"
  run "$TRY" sh -c 'crook ls'
  [ "$status" -eq 0 ]
  [[ "$output" == "built ls in "* ]]
}

@test "commands that reach past the trial are refused" {
  for c in setup self-upgrade serve peer; do
    run "$TRY" crook "$c"
    [ "$status" -eq 2 ]
    [[ "$output" != *built* ]]
  done
}

@test "a failed build runs nothing" {
  touch "$D/go-fails"
  run "$TRY" crook ls
  [ "$status" -eq 3 ]
  [[ "$output" != *installed* ]]
}

@test "--stop ends the trial's Herdrs if there are any, and removes the trial" {
  "$TRY" crook ls
  run "$TRY" --stop
  [ "$status" -eq 0 ]
  [ ! -e "$D/hc" ]
  "$TRY" crook ls
  trial=$(echo "$HOME"/.cache/crook-try/*); mkdir -p "$trial/herdr-core" "$trial/outside/herdr-core"
  "$TRY" --stop
  [ "$(sed -n 1p "$D/hc")" = "server stop" ]
  grep -qx "XDG_STATE_HOME=$trial" "$D/hc"
  grep -qx "XDG_STATE_HOME=$trial/outside" "$D/hc"
  [ ! -e "$trial" ]
}
